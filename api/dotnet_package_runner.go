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
// limits the hard failure to the .NET sources.
var aptUpdateArgs = []string{"update", "-qq", "-o", "APT::Update::Error-Mode=any"}

// aptUpdateLenientArgs is apt's default: a source that cannot be fetched is a
// warning, and the lists of every other source are still refreshed.
var aptUpdateLenientArgs = []string{"update", "-qq"}

// dotNetAptSourceMarkers identify the .NET package sources in apt-get update
// output: the Ubuntu backports PPA (current and old Launchpad host) and the
// Microsoft repository used on Debian 12.
var dotNetAptSourceMarkers = []string{
	"ppa.launchpadcontent.net/dotnet/",
	"ppa.launchpad.net/dotnet/",
	"packages.microsoft.com",
}

// refreshDotNetPackageLists runs apt-get update for a .NET install or repair.
//
// The update is strict first, so a .NET source that cannot be fetched fails
// right here with apt's own error lines. A failure that names only other
// sources (a third-party repository that is unreachable from the server, a
// cloud mirror that cannot be reached through TR_PANEL_DOTNET_PROXY) does not
// concern .NET, and v1.5.4 and earlier ignored it on Ubuntu: the lists are then
// refreshed again with apt's default behaviour and the install continues. The
// returned warning names those sources so a later failure can mention them.
// A failure whose output names no source at all stays a failure.
func (r *packageCommandRunner) refreshDotNetPackageLists(progress int, stepLabel string) (warning string, output string, err error) {
	output, err = r.run(progress, stepLabel, "apt-get", aptUpdateArgs...)
	if err == nil {
		return "", output, nil
	}
	if _, ok := asPackageCommandActionError(err); ok {
		return "", output, err
	}
	failures := aptUpdateSourceFailureLines(output)
	if len(failures) == 0 || mentionsDotNetAptSource(output) {
		return "", output, err
	}
	warning = strings.Join(failures, "；")
	log.Printf("[WARN] %s：以下与 .NET 无关的软件源更新失败，已忽略并继续：%s", stepLabel, warning)
	r.report(fmt.Sprintf("%s：部分与 .NET 无关的软件源更新失败，已忽略并继续（%s）", stepLabel, warning), progress)
	lenientOutput, lenientErr := r.run(progress, stepLabel, "apt-get", aptUpdateLenientArgs...)
	if lenientErr != nil {
		return warning, lenientOutput, lenientErr
	}
	return warning, lenientOutput, nil
}

// aptUpdateSourceFailureLines returns the lines of failed apt-get update
// output that name a source by URL ("E: Failed to fetch https://...",
// "Err:3 https://...", "W: ... 'https://...' ..."). Progress lines of
// successful fetches are skipped; with -qq apt does not print them anyway.
func aptUpdateSourceFailureLines(output string) []string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "://") {
			continue
		}
		if strings.HasPrefix(line, "Hit:") || strings.HasPrefix(line, "Get:") || strings.HasPrefix(line, "Ign:") {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

func mentionsDotNetAptSource(output string) bool {
	lower := strings.ToLower(output)
	for _, marker := range dotNetAptSourceMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// dotNetAptUpdateWarningHint is appended to a later step's failure after
// refreshDotNetPackageLists ignored sources that could not be fetched.
func dotNetAptUpdateWarningHint(warning string) string {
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
