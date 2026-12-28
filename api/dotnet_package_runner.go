package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"terraria-panel/config"
)

const (
	// dotNetProxyEnv names an HTTP(S) proxy used only by .NET runtime
	// installation and repair: apt-get, add-apt-repository and the download of
	// the Microsoft repository package for Debian 12.
	dotNetProxyEnv = "TR_PANEL_DOTNET_PROXY"
	// dotNetInstallTimeoutEnv overrides the overall time limit of one .NET
	// install or repair (Go duration such as "45m", or a number of minutes).
	dotNetInstallTimeoutEnv    = "TR_PANEL_DOTNET_INSTALL_TIMEOUT"
	defaultDotNetInstallBudget = 30 * time.Minute
)

// aptUpdateArgs makes apt-get update fail when any source cannot be fetched.
// By default apt only warns, and an unreachable .NET source surfaces later as
// "Unable to locate package dotnet-runtime-X". refreshDotNetPackageLists
// limits the hard failure to the .NET sources. -q (quiet level 1) suppresses
// interactive progress percentages while keeping Err:, W: and E: lines (-qq
// suppresses Err: lines on Ubuntu/Debian apt).
var aptUpdateArgs = []string{"update", "-q", "-o", "APT::Update::Error-Mode=any"}

// aptUpdateLenientArgs is apt's default: a source that cannot be fetched is a
// warning, and the lists of every other source are still refreshed.
var aptUpdateLenientArgs = []string{"update", "-q"}

// ubuntuDotNetAptSources identify the source the Ubuntu install and repair set
// up, the dotnet/backports PPA (current and old Launchpad host), in apt-get
// update output. Microsoft repositories are not among them: the Ubuntu path
// does not install from them, and a host can have several (microsoft-prod from
// Microsoft's older .NET instructions, VS Code, Azure CLI, SQL Server).
var ubuntuDotNetAptSources = []string{
	"ppa.launchpadcontent.net/dotnet/",
	"ppa.launchpad.net/dotnet/",
}

// debianDotNetAptSources identify the Microsoft repository the Debian 12
// install sets up (packages-microsoft-prod.deb lists
// https://packages.microsoft.com/debian/12/prod). Other repositories on
// packages.microsoft.com do not provide .NET for Debian 12.
var debianDotNetAptSources = []string{
	"packages.microsoft.com/debian/12/prod",
}

// dotNetAptSourcesForRepo returns the markers of the .NET source that the
// install or repair for repoName (see dotNetRepoForDistro) refreshes.
func dotNetAptSourcesForRepo(repoName string) []string {
	if repoName == debianDotNetRepo {
		return debianDotNetAptSources
	}
	return ubuntuDotNetAptSources
}

// refreshDotNetPackageLists runs apt-get update for a .NET install or repair.
// dotNetSources are the markers of the .NET source being set up
// (dotNetAptSourcesForRepo).
//
// The update is strict first, so a .NET source that cannot be fetched fails
// right here with apt's own error lines. A failure that names only other
// sources (a third-party repository that is unreachable from the server, a
// cloud mirror that cannot be reached through TR_PANEL_DOTNET_PROXY) does not
// concern .NET, and v1.5.4 and earlier ignored it on Ubuntu: the lists are then
// refreshed again with apt's default behaviour and the install continues, also
// when that refresh fails again only for sources other than .NET (a 404 Not
// Found fails apt's default mode too). The returned warning names those
// sources so a later failure can mention them.
// Only apt's error lines decide whether the .NET source failed; a warning that
// names it (for example "Key is stored in legacy trusted.gpg keyring") does not
// mean it could not be fetched. A failure whose output names no source at all
// stays a failure.
func (r *packageCommandRunner) refreshDotNetPackageLists(progress int, stepLabel string, dotNetSources []string) (warning string, output string, err error) {
	output, err = r.run(progress, stepLabel, "apt-get", aptUpdateArgs...)
	if err == nil {
		return "", output, nil
	}
	if _, ok := asPackageCommandActionError(err); ok {
		return "", output, err
	}
	failures := aptUpdateSourceFailureLines(output)
	if mentionsAptSource(failures, dotNetSources) {
		return "", output, err
	}
	if len(failures) == 0 {
		// With Error-Mode=any apt reports every fetch failure as an error. If a
		// failed update still names its sources only in "Failed to fetch"
		// warnings, keep the behaviour of v1.5.4: those sources do not stop the
		// install. Any other warning that names a source (a legacy keyring
		// notice) does not say that it failed, so it leaves the failure
		// unexplained.
		failures = aptUpdateFetchWarningLines(output)
	}
	if len(failures) == 0 {
		return "", output, err
	}
	warning = strings.Join(failures, "；")
	log.Printf("[WARN] %s：以下与 .NET 无关的软件源更新失败，已忽略并继续：%s", stepLabel, warning)
	r.report(fmt.Sprintf("%s：部分与 .NET 无关的软件源更新失败，已忽略并继续（%s）", stepLabel, warning), progress)
	lenientOutput, lenientErr := r.run(progress, stepLabel, "apt-get", aptUpdateLenientArgs...)
	if lenientErr == nil {
		return warning, lenientOutput, nil
	}
	if _, ok := asPackageCommandActionError(lenientErr); ok {
		return warning, lenientOutput, lenientErr
	}
	// apt's default mode still exits non-zero when a source keeps failing,
	// for example with 404 Not Found for an index file or a repository
	// without a Release file. The lists of every other source are refreshed
	// all the same, so the same rule as above applies: only a failure that
	// names the .NET source, or names no source at all, stops the install.
	lenientFailures := aptUpdateSourceFailureLines(lenientOutput)
	if len(lenientFailures) == 0 || mentionsAptSource(lenientFailures, dotNetSources) {
		return warning, lenientOutput, lenientErr
	}
	log.Printf("[WARN] %s：与 .NET 无关的软件源在 apt 默认模式下仍然更新失败，已忽略并继续：%s", stepLabel, strings.Join(lenientFailures, "；"))
	return warning, lenientOutput, nil
}

// aptUpdateSourceFailureLines returns the error lines of failed apt-get update
// output that name a source by URL ("E: Failed to fetch https://...",
// "E: The repository 'https://...' ...", "Err:3 https://..."). Warnings
// ("W: ...") are not failures; progress lines of successful fetches ("Hit:",
// "Get:", "Ign:") do not match E: or Err:.
func aptUpdateSourceFailureLines(output string) []string {
	return aptUpdateSourceLines(output, "E:", "Err:")
}

// aptFetchFailureMarkers start apt's "Failed to fetch %s  %s" message, in
// English and in apt's zh_CN translation.
var aptFetchFailureMarkers = []string{"Failed to fetch ", "无法下载 "}

// aptUpdateFetchWarningLines returns the "W:" lines in which apt reports that
// it could not fetch a source ("W: Failed to fetch https://...  Could not
// resolve ..."). In apt's default mode that is how a transient failure (a
// timeout, a DNS failure) ends: apt keeps the lists it already has, and the
// update still exits 0. Other warnings that name a source ("W: https://...:
// Key is stored in legacy trusted.gpg keyring") do not mean it failed.
func aptUpdateFetchWarningLines(output string) []string {
	var lines []string
	for _, line := range aptUpdateSourceLines(output, "W:") {
		for _, marker := range aptFetchFailureMarkers {
			if strings.Contains(line, marker) {
				lines = append(lines, line)
				break
			}
		}
	}
	return lines
}

func aptUpdateSourceLines(output string, prefixes ...string) []string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "://") {
			continue
		}
		for _, prefix := range prefixes {
			if strings.HasPrefix(line, prefix) {
				lines = append(lines, line)
				break
			}
		}
	}
	return lines
}

// mentionsAptSource reports whether one of lines names one of the sources.
func mentionsAptSource(lines []string, sources []string) bool {
	for _, line := range lines {
		lower := strings.ToLower(line)
		for _, source := range sources {
			if strings.Contains(lower, source) {
				return true
			}
		}
	}
	return false
}

// aptUpdateWarningHint is appended to a later step's failure after
// refreshDotNetPackageLists or refreshSteamCMDPackageLists went on although
// sources could not be fetched.
func aptUpdateWarningHint(warning string) string {
	if warning == "" {
		return ""
	}
	return "（更新软件包列表时以下软件源无法更新，已忽略：" + warning + "）"
}

// packageCommandActionError is a failure the user has to resolve on the server
// or in the panel configuration before retrying. Its message says what to do
// and is shown as is, without the raw command output.
type packageCommandActionError struct {
	message string
}

func (e *packageCommandActionError) Error() string {
	return e.message
}

func asPackageCommandActionError(err error) (*packageCommandActionError, bool) {
	var actionErr *packageCommandActionError
	ok := errors.As(err, &actionErr)
	return actionErr, ok
}

// packageCommandRunner runs the package-manager commands of one .NET install
// or repair. All commands share one deadline, so a slow mirror fails after the
// budget instead of after every step's own timeout. There is no separate
// per-command limit: one slow download may use the whole budget, and raising
// the budget is the single knob that gives it more time.
type packageCommandRunner struct {
	commandContext func(context.Context, string, ...string) *exec.Cmd
	lookPath       func(string) (string, error) // exec.LookPath when nil
	now            func() time.Time
	sleep          func(time.Duration)
	report         func(message string, progress int)

	budget    time.Duration
	deadline  time.Time
	heartbeat time.Duration
	// waitDelay bounds Wait after a kill: a grandchild that inherited the
	// output pipe would otherwise keep CombinedOutput blocked.
	waitDelay      time.Duration
	lockRetries    int
	lockRetryDelay time.Duration

	proxy string
	// manual is the command line a user can run instead of the panel.
	manual string
}

func newDotNetPackageCommandRunner(gameType, action, manual string) (*packageCommandRunner, error) {
	// Pick up a proxy or time limit added to .env after the panel started, so
	// the retry suggested by budgetExceeded works without a restart.
	config.ReloadDotEnv()
	proxy, err := parseDotNetProxy(os.Getenv(dotNetProxyEnv))
	if err != nil {
		return nil, err
	}
	runner := &packageCommandRunner{
		commandContext: exec.CommandContext,
		lookPath:       exec.LookPath,
		now:            time.Now,
		sleep:          time.Sleep,
		report: func(message string, progress int) {
			sendGameRuntimeProgress(gameType, action, message, progress)
		},
		budget:         dotNetInstallBudgetFromEnv(),
		heartbeat:      10 * time.Second,
		waitDelay:      10 * time.Second,
		lockRetries:    24,
		lockRetryDelay: 5 * time.Second,
		proxy:          proxy,
		manual:         manual,
	}
	runner.deadline = runner.now().Add(runner.budget)
	return runner, nil
}

func parseDotNetProxy(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		// The value may contain a password, so it is never echoed.
		return "", &packageCommandActionError{message: dotNetProxyEnv + " 格式无效，应为 http://主机:端口 或 https://主机:端口（可带 用户名:密码@）。请修改面板 .env 后重启面板再试。"}
	}
	return raw, nil
}

func dotNetInstallBudgetFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv(dotNetInstallTimeoutEnv))
	if raw == "" {
		return defaultDotNetInstallBudget
	}
	if budget, err := time.ParseDuration(raw); err == nil && budget > 0 {
		return budget
	}
	if minutes, err := strconv.Atoi(raw); err == nil && minutes > 0 {
		return time.Duration(minutes) * time.Minute
	}
	log.Printf("[WARN] %s=%q 无效，使用默认值 %s", dotNetInstallTimeoutEnv, raw, defaultDotNetInstallBudget)
	return defaultDotNetInstallBudget
}

func formatInstallDuration(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%d 分钟", int(d/time.Minute))
	}
	if d >= time.Second {
		d = d.Round(time.Second)
	}
	return d.String()
}

// suggestedDotNetInstallBudget is the TR_PANEL_DOTNET_INSTALL_TIMEOUT value
// offered after the budget ran out: twice the current budget, in whole minutes.
func suggestedDotNetInstallBudget(budget time.Duration) string {
	minutes := (2*budget + time.Minute - 1) / time.Minute
	if minutes < 1 {
		minutes = 1
	}
	return fmt.Sprintf("%dm", minutes)
}

// budgetExceeded tells the user how to get past a .NET source that is too slow
// or unreachable from the server.
func (r *packageCommandRunner) budgetExceeded(stepLabel string) error {
	message := fmt.Sprintf("%s 未能在 .NET 安装总时限 %s 内完成，已停止。", stepLabel, formatInstallDuration(r.budget)) +
		"这通常是服务器访问 .NET 软件源（ppa.launchpadcontent.net 或 packages.microsoft.com）过慢或不通。" +
		"可以在面板的 .env（脚本安装为 /opt/tr-panel/.env）中设置 " + dotNetProxyEnv + "=http://代理主机:端口 让 .NET 安装走代理，" +
		"或设置 " + dotNetInstallTimeoutEnv + "=" + suggestedDotNetInstallBudget(r.budget) + " 延长总时限（每条命令都可以用满总时限），保存后直接重试。" +
		"新添加的设置不需要重启面板；修改或删除面板已经读取过的设置，要重启面板才生效（重启会停止运行中的房间）"
	if r.manual != "" {
		message += "；也可以先在服务器上手动安装：" + r.manual + "，装好后面板会跳过这一步"
	}
	return &packageCommandActionError{message: message + "。"}
}

func (r *packageCommandRunner) remaining() time.Duration {
	return r.deadline.Sub(r.now())
}

// run executes one command. It retries while apt/dpkg is locked by another
// process, but never past the overall deadline.
func (r *packageCommandRunner) run(progress int, stepLabel, name string, args ...string) (string, error) {
	for attempt := 1; ; attempt++ {
		remaining := r.remaining()
		if remaining <= 0 {
			return "", r.budgetExceeded(stepLabel)
		}

		output, timedOut, err := r.runOnce(progress, stepLabel, remaining, name, args...)
		if timedOut {
			return output, r.budgetExceeded(stepLabel)
		}
		if err == nil {
			return output, nil
		}
		if isDpkgInterruptedError(output) {
			return output, &packageCommandActionError{message: stepLabel + " 失败：dpkg 上次运行被中断，系统软件包处于未完成状态。" +
				"请先在服务器终端执行 sudo dpkg --configure -a（root 用户可省略 sudo），完成后再重试。"}
		}
		if isAptUnmetDependenciesError(output) {
			return output, &packageCommandActionError{message: stepLabel + " 失败：系统中已有软件包的依赖关系未满足（apt 提示 Unmet dependencies），" +
				"修好之前 apt 不会再安装或卸载任何软件包。请先在服务器终端执行 sudo apt --fix-broken install（root 用户可省略 sudo）并按提示确认，完成后再重试。" +
				"如果这条命令因为 .NET 软件包互相冲突而失败（例如提示 trying to overwrite … dotnet），" +
				"可以先执行 sudo apt-get remove 'dotnet*' 'aspnet*' 'netstandard*' 卸载全部 .NET 软件包（使用 .NET 的房间在重新安装前无法启动），" +
				"再回到面板重试，面板会重新安装需要的 .NET 运行时。"}
		}
		if !isPackageManagerLockError(output) || attempt >= r.lockRetries {
			return output, err
		}
		if r.remaining() <= r.lockRetryDelay {
			return output, r.budgetExceeded(stepLabel)
		}
		r.report(fmt.Sprintf("%s：检测到 apt 正在被占用，等待后重试（%d/%d）", stepLabel, attempt, r.lockRetries), progress)
		log.Printf("[包管理器锁] %s 被占用，%s %v，%s 后重试（%d/%d）", stepLabel, name, args, r.lockRetryDelay, attempt, r.lockRetries)
		r.sleep(r.lockRetryDelay)
	}
}

func (r *packageCommandRunner) runOnce(progress int, stepLabel string, timeout time.Duration, name string, args ...string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := r.commandContext(ctx, name, args...)
	cmd.Env = r.commandEnv(name)
	cmd.WaitDelay = r.waitDelay
	configurePackageManagerCommand(cmd)

	type commandResult struct {
		output []byte
		err    error
	}
	resultCh := make(chan commandResult, 1)
	startedAt := r.now()
	go func() {
		output, err := cmd.CombinedOutput()
		resultCh <- commandResult{output: output, err: err}
	}()

	ticker := time.NewTicker(r.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case result := <-resultCh:
			timedOut := result.err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)
			return string(result.output), timedOut, result.err
		case <-ticker.C:
			r.report(fmt.Sprintf("%s 正在执行，已等待 %s（.NET 安装总时限剩余 %s）", stepLabel,
				r.now().Sub(startedAt).Round(time.Second), r.remaining().Round(time.Second)), progress)
		}
	}
}

func (r *packageCommandRunner) commandEnv(name string) []string {
	if r.proxy == "" && name != "apt-get" {
		return nil
	}
	env := os.Environ()
	if name == "apt-get" {
		env = append(env, "DEBIAN_FRONTEND=noninteractive")
	}
	if r.proxy != "" {
		// The proxy goes through the environment, not "-o Acquire::...", so a
		// password in it is not visible in the process list. apt uses these
		// variables unless /etc/apt configures Acquire::http(s)::Proxy itself;
		// add-apt-repository reads them to fetch the PPA key from Launchpad.
		env = append(env, "http_proxy="+r.proxy, "https_proxy="+r.proxy, "HTTP_PROXY="+r.proxy, "HTTPS_PROXY="+r.proxy)
	}
	return env
}

// isDpkgInterruptedError matches apt's "dpkg was interrupted, you must manually
// run 'dpkg --configure -a'" in English and in translated locales, which keep
// the command itself untranslated.
func isDpkgInterruptedError(output string) bool {
	return strings.Contains(output, "dpkg was interrupted") || strings.Contains(output, "dpkg --configure -a")
}

// isAptUnmetDependenciesError matches apt's refusal to change anything while
// installed packages have unmet dependencies: "E: Unmet dependencies. Try 'apt
// --fix-broken install' with no packages (or specify a solution)." (older apt:
// 'apt-get -f install'). Translated locales keep the command untranslated. A
// request that merely cannot be resolved ("you have held broken packages") is
// a different failure and keeps apt's own output.
func isAptUnmetDependenciesError(output string) bool {
	return strings.Contains(output, "--fix-broken install") || strings.Contains(output, "apt-get -f install")
}

// hasCommand reports whether name is found on PATH.
func (r *packageCommandRunner) hasCommand(name string) bool {
	lookPath := r.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	_, err := lookPath(name)
	return err == nil
}
