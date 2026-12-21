package api

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests drive packageCommandRunner through an injected exec factory that
// re-runs the test binary as a fake package manager, so they run on Windows
// too (unlike game_dotnet_ubuntu_issue2_test.go).
const (
	dotNetHelperEnv      = "TR_PANEL_DOTNET_COMMAND_HELPER"
	dotNetHelperModeEnv  = "TR_PANEL_DOTNET_COMMAND_HELPER_MODE"
	dotNetHelperDirEnv   = "TR_PANEL_DOTNET_COMMAND_HELPER_DIR"
	dotNetHelperTestName = "TestDotNetPackageCommandHelperProcess"
	fakeManualCommand    = "sudo apt-get install -y dotnet-runtime-9.0"
)

// TestDotNetPackageCommandHelperProcess is only the child process of the tests
// below. Every invocation appends "<command line> | https_proxy=<env>" to the
// calls file in the helper directory.
func TestDotNetPackageCommandHelperProcess(t *testing.T) {
	if os.Getenv(dotNetHelperEnv) != "1" {
		return
	}
	dir := os.Getenv(dotNetHelperDirEnv)
	args := os.Args
	for index, arg := range args {
		if arg == "--" {
			args = args[index+1:]
			break
		}
	}
	mode := os.Getenv(dotNetHelperModeEnv)
	if mode != "grandchild" {
		calls, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err == nil {
			fmt.Fprintf(calls, "%s | https_proxy=%s\n", strings.Join(args, " "), os.Getenv("https_proxy"))
			calls.Close()
		}
	}
	switch mode {
	case "ok":
		os.Exit(0)
	case "slow":
		time.Sleep(400 * time.Millisecond)
		os.Exit(0)
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "orphan":
		// Leave a grandchild holding the output pipe, like a dpkg or apt
		// download method that outlives a killed apt-get.
		grandchild := exec.Command(os.Args[0], "-test.run=^"+dotNetHelperTestName+"$")
		grandchild.Env = append(os.Environ(), dotNetHelperModeEnv+"=grandchild")
		grandchild.Stdout = os.Stdout
		grandchild.Stderr = os.Stderr
		if err := grandchild.Start(); err != nil {
			os.Exit(3)
		}
		_ = os.WriteFile(filepath.Join(dir, "grandchild.pid"), []byte(strconv.Itoa(grandchild.Process.Pid)), 0644)
		time.Sleep(time.Minute)
		os.Exit(0)
	case "grandchild":
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if ticks, err := os.OpenFile(filepath.Join(dir, "grandchild.ticks"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
				ticks.WriteString(".")
				ticks.Close()
			}
		}
		os.Exit(0)
	case "lock":
		fmt.Println("E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 4242 (apt-get)")
		fmt.Println("E: Unable to acquire the dpkg frontend lock (/var/lib/dpkg/lock-frontend), is another process using it?")
		os.Exit(100)
	case "dpkg-interrupted":
		fmt.Println("E: dpkg was interrupted, you must manually run 'dpkg --configure -a' to correct the problem.")
		os.Exit(100)
	case "unmet-dependencies":
		// apt refuses every install while installed packages are broken, for
		// example after a failed mixed Microsoft/Ubuntu .NET install. Updates
		// and add-apt-repository still work, and removing the broken .NET
		// packages clears that state.
		commandLine := strings.Join(args, " ")
		removed := filepath.Join(dir, "broken-packages-removed")
		if strings.HasPrefix(commandLine, "apt-get remove") && strings.Contains(commandLine, "dotnet*") {
			_ = os.WriteFile(removed, nil, 0644)
		}
		if _, err := os.Stat(removed); err != nil && strings.HasPrefix(commandLine, "apt-get install") {
			fmt.Println("You might want to run 'apt --fix-broken install' to correct these.")
			fmt.Println("The following packages have unmet dependencies:")
			fmt.Println(" dotnet-runtime-8.0 : Depends: dotnet-host (>= 8.0.11) but it is not installed")
			fmt.Println("E: Unmet dependencies. Try 'apt --fix-broken install' with no packages (or specify a solution).")
			os.Exit(100)
		}
		os.Exit(0)
	case "update-other-source-fails", "update-other-source-fails-install-fails", "update-dotnet-source-fails", "update-unknown-failure",
		"update-microsoft-source-fails", "update-ubuntu-microsoft-source-fails", "update-other-source-fails-dotnet-warnings",
		"update-other-source-fails-only-in-warnings", "update-unknown-failure-key-warning":
		// Only the strict refresh (Error-Mode=any) fails; apt's default mode
		// turns the same transient fetch failure into a warning and exits 0.
		commandLine := strings.Join(args, " ")
		if strings.Contains(commandLine, "APT::Update::Error-Mode=any") {
			switch mode {
			case "update-dotnet-source-fails":
				fmt.Println("E: Failed to fetch https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/noble/InRelease  Could not connect to ppa.launchpadcontent.net:443 (185.125.190.80), connection timed out")
			case "update-microsoft-source-fails":
				fmt.Println("E: Failed to fetch https://packages.microsoft.com/debian/12/prod/dists/bookworm/InRelease  Could not resolve 'packages.microsoft.com'")
			case "update-ubuntu-microsoft-source-fails":
				// microsoft-prod.list from Microsoft's older .NET instructions; the
				// Ubuntu install does not use it.
				fmt.Println("E: Failed to fetch https://packages.microsoft.com/ubuntu/22.04/prod/dists/jammy/InRelease  Could not resolve 'packages.microsoft.com'")
			case "update-other-source-fails-dotnet-warnings":
				// Harmless warnings about sources that were refreshed, including
				// both .NET sources; only an unrelated source failed.
				for _, source := range []string{
					"https://packages.microsoft.com/repos/code/dists/stable/InRelease",
					"https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/jammy/InRelease",
					"https://packages.microsoft.com/debian/12/prod/dists/bookworm/InRelease",
				} {
					fmt.Printf("W: %s: Key is stored in legacy trusted.gpg keyring (/etc/apt/trusted.gpg), see the DEPRECATION section in apt-key(8) for details.\n", source)
				}
				fmt.Println("E: Failed to fetch https://download.docker.com/linux/ubuntu/dists/jammy/InRelease  Could not connect to download.docker.com:443 (3.162.38.39), connection timed out")
			case "update-unknown-failure":
				// No line names a source, so the cause cannot be told apart.
			case "update-other-source-fails-only-in-warnings":
				// apt without APT::Update::Error-Mode=any: the fetch failure
				// is a warning, only the summary line is an error.
				fmt.Println("W: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  Could not connect to download.docker.com:443 (3.162.38.39), connection timed out")
			case "update-unknown-failure-key-warning":
				// A failing hook names no source; the warning names one that
				// was refreshed.
				fmt.Println("W: https://download.docker.com/linux/ubuntu/dists/noble/InRelease: Key is stored in legacy trusted.gpg keyring (/etc/apt/trusted.gpg), see the DEPRECATION section in apt-key(8) for details.")
				fmt.Println("E: Problem executing scripts APT::Update::Post-Invoke-Success 'if /usr/bin/test -w /var/lib/command-not-found/ ; then fi'")
				fmt.Println("E: Sub-process returned an error code")
			default:
				fmt.Println("E: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  Could not connect to download.docker.com:443 (3.162.38.39), connection timed out")
			}
			fmt.Println("E: Some index files failed to download. They have been ignored, or old ones used instead.")
			os.Exit(100)
		}
		if mode == "update-other-source-fails-install-fails" && strings.Contains(commandLine, "dotnet-runtime-") {
			fmt.Println("E: Unable to locate package dotnet-runtime-9.0")
			os.Exit(100)
		}
		os.Exit(0)
	case "update-other-source-404", "update-other-source-no-release-file", "update-other-source-404-dotnet-fails-lenient",
		"update-other-source-404-unnamed-lenient-failure":
		// A persistent failure of a source: apt's default mode turns a
		// transient fetch failure into a warning, but still exits 100 for a
		// 404 Not Found of an index file or a repository without a Release
		// file. The output of "update-other-source-404" is the one of the
		// v1.5.5 QA run (panel-n1-literal.log), where the install stopped after
		// reporting the sources as ignored.
		commandLine := strings.Join(args, " ")
		if strings.HasPrefix(commandLine, "apt-get update") {
			strict := strings.Contains(commandLine, "APT::Update::Error-Mode=any")
			level := "W:"
			if strict {
				level = "E:"
			}
			fmt.Println(level + " Failed to fetch http://trqa-nonexistent.invalid/ubuntu/dists/stable/InRelease  Could not resolve 'trqa-nonexistent.invalid'")
			switch {
			case mode == "update-other-source-no-release-file":
				fmt.Println("E: The repository 'https://download.example.com/apt stable Release' does not have a Release file.")
				fmt.Println("N: Updating from such a repository can't be done securely, and is therefore disabled by default.")
			case mode == "update-other-source-404-unnamed-lenient-failure" && !strict:
				// A failure that names no source, such as a failing
				// APT::Update::Post-Invoke hook.
				fmt.Println("E: Problem executing scripts APT::Update::Post-Invoke-Success 'if /usr/bin/test -w /var/lib/command-not-found/ ; then fi'")
				fmt.Println("E: Sub-process returned an error code")
			default:
				fmt.Println("E: Failed to fetch https://packages.microsoft.com/repos/trqa-nonexistent/dists/stable/main/binary-amd64/Packages  404  Not Found [IP: 13.107.213.74 443]")
			}
			if mode == "update-other-source-404-dotnet-fails-lenient" && !strict {
				// The .NET source was refreshed by the strict update and fails now.
				fmt.Println("E: Failed to fetch https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/noble/main/binary-amd64/Packages  404  Not Found [IP: 185.125.190.80 443]")
			}
			fmt.Println(level + " Some index files failed to download. They have been ignored, or old ones used instead.")
			os.Exit(100)
		}
		os.Exit(0)
	default:
		os.Exit(2)
	}
}

type recordedProgress struct {
	mu       sync.Mutex
	messages []string
}

func (r *recordedProgress) report(message string, _ int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, message)
}

func (r *recordedProgress) all() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.messages, "\n")
}

// newHelperPackageCommandRunner returns a runner whose commands run the helper
// in mode. Durations are short; the deadline, which also bounds each command,
// is two minutes away unless a test sets it.
func newHelperPackageCommandRunner(t *testing.T, mode string) (*packageCommandRunner, string, *recordedProgress) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(dotNetHelperEnv, "1")
	t.Setenv(dotNetHelperModeEnv, mode)
	t.Setenv(dotNetHelperDirEnv, dir)
	// The helper records https_proxy; a proxy set on the developer machine
	// must not leak into the expectations.
	t.Setenv("https_proxy", "")
	progress := &recordedProgress{}
	runner := &packageCommandRunner{
		commandContext: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			helperArgs := append([]string{"-test.run=^" + dotNetHelperTestName + "$", "--", name}, args...)
			return exec.CommandContext(ctx, os.Args[0], helperArgs...)
		},
		// The host's PATH must not decide which commands run: by default no
		// command is found, so software-properties-common is installed first.
		lookPath: func(name string) (string, error) {
			return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
		},
		now:            time.Now,
		sleep:          func(time.Duration) {},
		report:         progress.report,
		budget:         30 * time.Minute,
		deadline:       time.Now().Add(2 * time.Minute),
		heartbeat:      time.Hour,
		waitDelay:      500 * time.Millisecond,
		lockRetries:    24,
		lockRetryDelay: 5 * time.Second,
		manual:         fakeManualCommand,
	}
	return runner, dir, progress
}

func readHelperCalls(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func requireActionError(t *testing.T, err error, wants ...string) string {
	t.Helper()
	actionErr, ok := asPackageCommandActionError(err)
	if !ok {
		t.Fatalf("error = %v (%T), want an error that says what to do", err, err)
	}
	for _, want := range wants {
		if !strings.Contains(actionErr.Error(), want) {
			t.Fatalf("error %q does not contain %q", actionErr.Error(), want)
		}
	}
	return actionErr.Error()
}

func TestDotNetPackageRunnerTimeoutKillsTheCommandAndSaysWhatToDo(t *testing.T) {
	runner, _, _ := newHelperPackageCommandRunner(t, "hang")
	runner.deadline = time.Now().Add(300 * time.Millisecond)

	started := time.Now()
	_, err := runner.run(93, "安装 .NET 9.0 Runtime", "apt-get", "install", "-y", "dotnet-runtime-9.0")
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("the remaining budget did not cap the command: returned after %s", elapsed)
	}
	requireActionError(t, err, "安装 .NET 9.0 Runtime 未能在 .NET 安装总时限 30 分钟 内完成", "已停止",
		dotNetProxyEnv, dotNetInstallTimeoutEnv+"=60m", fakeManualCommand)
}

// Issue #2 P2-11 review: a single slow apt step used to be cut off by a fixed
// 20-minute limit that TR_PANEL_DOTNET_INSTALL_TIMEOUT could not raise, while
// the message told the user to raise exactly that setting.
func TestDotNetPackageRunnerLetsOneCommandUseTheWholeConfiguredBudget(t *testing.T) {
	helper, _, _ := newHelperPackageCommandRunner(t, "ok")
	t.Setenv(dotNetInstallTimeoutEnv, "60m")
	t.Setenv(dotNetProxyEnv, "")
	runner, err := newDotNetPackageCommandRunner("tshock6", "install", fakeManualCommand)
	if err != nil {
		t.Fatal(err)
	}
	runner.report = func(string, int) {}
	var commandDeadline time.Time
	runner.commandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		commandDeadline, _ = ctx.Deadline()
		return helper.commandContext(ctx, name, args...)
	}

	started := time.Now()
	if _, err := runner.run(93, "安装 .NET 9.0 Runtime", "apt-get", "install", "-y", "dotnet-runtime-9.0"); err != nil {
		t.Fatal(err)
	}
	if limit := commandDeadline.Sub(started); limit < 59*time.Minute {
		t.Fatalf("one command may run for %s, want the whole %s=60m budget", limit, dotNetInstallTimeoutEnv)
	}
}

func TestDotNetPackageRunnerTimeoutDoesNotWaitForProcessesHoldingThePipe(t *testing.T) {
	runner, dir, _ := newHelperPackageCommandRunner(t, "orphan")
	// Long enough for the helper to start its grandchild before the kill.
	runner.deadline = time.Now().Add(3 * time.Second)
	t.Cleanup(func() {
		// Without process groups the grandchild outlives the kill. On Linux it
		// is already gone and its PID must not be signalled again.
		if runtime.GOOS == "linux" {
			return
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "grandchild.pid")); err == nil {
			if pid, err := strconv.Atoi(string(raw)); err == nil {
				if process, err := os.FindProcess(pid); err == nil {
					// Wait so the temp directory is no longer in use when it is removed.
					if process.Kill() == nil {
						_, _ = process.Wait()
					}
				}
			}
		}
	})

	started := time.Now()
	_, err := runner.run(92, "更新软件包列表", "apt-get", aptUpdateArgs...)
	elapsed := time.Since(started)
	requireActionError(t, err, "总时限")
	if _, statErr := os.Stat(filepath.Join(dir, "grandchild.pid")); statErr != nil {
		t.Fatalf("the helper did not start its grandchild before the timeout: %v", statErr)
	}
	// The grandchild lives for a minute; returning early proves Wait did not
	// block on the inherited pipe (WaitDelay, or the process-group kill on Linux).
	if elapsed > 20*time.Second {
		t.Fatalf("run blocked for %s on a grandchild holding the output pipe", elapsed)
	}
	if runtime.GOOS == "linux" {
		ticks := filepath.Join(dir, "grandchild.ticks")
		time.Sleep(300 * time.Millisecond)
		before, _ := os.Stat(ticks)
		time.Sleep(700 * time.Millisecond)
		after, _ := os.Stat(ticks)
		if before != nil && after != nil && after.Size() != before.Size() {
			t.Fatal("the grandchild survived the timeout; the process group was not killed")
		}
	}
}

func TestDotNetPackageRunnerStopsAtTheOverallBudget(t *testing.T) {
	t.Run("exhausted-before-the-step", func(t *testing.T) {
		runner, dir, _ := newHelperPackageCommandRunner(t, "ok")
		start := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
		runner.deadline = start.Add(runner.budget)
		runner.now = func() time.Time { return start.Add(31 * time.Minute) }

		_, err := runner.run(92, "更新软件包列表", "apt-get", aptUpdateArgs...)
		requireActionError(t, err, "更新软件包列表 未能在 .NET 安装总时限 30 分钟 内完成", dotNetProxyEnv, dotNetInstallTimeoutEnv, fakeManualCommand)
		if calls := readHelperCalls(t, dir); len(calls) != 0 {
			t.Fatalf("a step ran after the budget was spent: %q", calls)
		}
	})

	t.Run("suggests-a-longer-budget", func(t *testing.T) {
		runner, _, _ := newHelperPackageCommandRunner(t, "ok")
		runner.budget = 45 * time.Minute
		runner.deadline = time.Now().Add(-time.Second)

		_, err := runner.run(92, "更新软件包列表", "apt-get", aptUpdateArgs...)
		requireActionError(t, err, "总时限 45 分钟", dotNetInstallTimeoutEnv+"=90m")
		for budget, want := range map[time.Duration]string{30 * time.Minute: "60m", 2 * time.Hour: "240m", 20 * time.Second: "1m"} {
			if got := suggestedDotNetInstallBudget(budget); got != want {
				t.Errorf("suggestedDotNetInstallBudget(%s) = %q, want %q", budget, got, want)
			}
		}
	})

	t.Run("bounds-lock-retries", func(t *testing.T) {
		runner, dir, progress := newHelperPackageCommandRunner(t, "lock")
		current := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
		runner.deadline = current.Add(runner.budget)
		runner.now = func() time.Time { return current }
		// Each wait for the lock costs five fake minutes.
		runner.lockRetryDelay = 5 * time.Minute
		runner.sleep = func(delay time.Duration) { current = current.Add(delay) }

		_, err := runner.run(93, "安装 .NET 9.0 Runtime", "apt-get", "install", "-y", "dotnet-runtime-9.0")
		requireActionError(t, err, "总时限")
		if calls := readHelperCalls(t, dir); len(calls) != 6 {
			t.Fatalf("lock retries = %d, want 6 within a 30 minute budget", len(calls))
		}
		if !strings.Contains(progress.all(), "检测到 apt 正在被占用") {
			t.Fatalf("lock waits were not reported: %q", progress.all())
		}
	})
}

func TestDotNetPackageRunnerExplainsInterruptedDpkg(t *testing.T) {
	runner, dir, _ := newHelperPackageCommandRunner(t, "dpkg-interrupted")
	_, err := runner.run(91, "安装 software-properties-common", "apt-get", "install", "-y", "software-properties-common")
	message := requireActionError(t, err, "dpkg 上次运行被中断", "dpkg --configure -a")
	if strings.Contains(message, dotNetProxyEnv) {
		t.Fatalf("an interrupted dpkg is not a network problem: %q", message)
	}
	if calls := readHelperCalls(t, dir); len(calls) != 1 {
		t.Fatalf("interrupted dpkg was retried: %q", calls)
	}

	for _, output := range []string{
		"E: dpkg was interrupted, you must manually run 'dpkg --configure -a' to correct the problem.",
		"E: dpkg 被中断，您必须手工运行 'sudo dpkg --configure -a' 解决此问题。",
	} {
		if !isDpkgInterruptedError(output) {
			t.Errorf("not detected: %q", output)
		}
	}
	if isDpkgInterruptedError("E: Unable to locate package dotnet-runtime-9.0") || isDpkgInterruptedError("dpkg: error processing package x (--configure):") {
		t.Error("unrelated dpkg output detected as an interrupted dpkg")
	}
}

func TestDotNetPackageRunnerReportsHeartbeatWithRemainingBudget(t *testing.T) {
	runner, _, progress := newHelperPackageCommandRunner(t, "slow")
	runner.heartbeat = 50 * time.Millisecond
	if _, err := runner.run(92, "更新软件包列表", "apt-get", aptUpdateArgs...); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(progress.all(), "更新软件包列表 正在执行，已等待") || !strings.Contains(progress.all(), "总时限剩余") {
		t.Fatalf("heartbeat = %q", progress.all())
	}
}

func TestUbuntuDotNetInstallRefreshesWithErrorModeAny(t *testing.T) {
	runner, dir, _ := newHelperPackageCommandRunner(t, "ok")
	if err := runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0"); err != nil {
		t.Fatal(err)
	}
	calls := readHelperCalls(t, dir)
	want := []string{
		"apt-get install -y --no-install-recommends software-properties-common | https_proxy=",
		"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
		"apt-get update -qq -o APT::Update::Error-Mode=any | https_proxy=",
		"apt-get install -y dotnet-runtime-9.0 | https_proxy=",
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("Ubuntu .NET commands =\n%s\nwant\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestUbuntuDotNetInstallReturnsActionErrorsUnwrapped(t *testing.T) {
	runner, _, _ := newHelperPackageCommandRunner(t, "dpkg-interrupted")
	err := runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0")
	message := requireActionError(t, err, "dpkg --configure -a")
	if strings.Contains(message, "| output=") {
		t.Fatalf("the instruction is buried in raw output: %q", message)
	}
}

func TestDotNetPackageRunnerAppliesTheProxyWithoutLeakingIt(t *testing.T) {
	const proxy = "http://panel:s3cret@127.0.0.1:7890"
	t.Setenv(dotNetProxyEnv, " "+proxy+" ")
	parsed, err := parseDotNetProxy(os.Getenv(dotNetProxyEnv))
	if err != nil || parsed != proxy {
		t.Fatalf("parseDotNetProxy = %q, %v", parsed, err)
	}

	runner, dir, progress := newHelperPackageCommandRunner(t, "ok")
	runner.proxy = parsed
	runner.heartbeat = time.Millisecond
	if err := runUbuntuDotNetInstallSteps(runner, "ubuntu 22.04", "ppa:dotnet/backports", "6.0"); err != nil {
		t.Fatal(err)
	}
	calls := readHelperCalls(t, dir)
	if len(calls) != 4 {
		t.Fatalf("calls = %q", calls)
	}
	for _, call := range calls {
		if !strings.HasSuffix(call, "| https_proxy="+proxy) {
			t.Errorf("proxy not passed in the environment: %q", call)
		}
		// Command lines are world-readable in the process list.
		if strings.Contains(strings.SplitN(call, " | ", 2)[0], "s3cret") {
			t.Errorf("proxy credentials on the command line: %q", call)
		}
	}
	if strings.Contains(progress.all(), "s3cret") {
		t.Fatalf("progress messages leak the proxy password: %q", progress.all())
	}

	for _, invalid := range []string{"127.0.0.1:7890", "socks5://127.0.0.1:1080", "http://", "ftp://user:s3cret@host"} {
		_, err := parseDotNetProxy(invalid)
		message := requireActionError(t, err, dotNetProxyEnv, "格式无效")
		if strings.Contains(message, "s3cret") || strings.Contains(message, "127.0.0.1") {
			t.Fatalf("invalid proxy error echoes the value: %q", message)
		}
	}
}

func TestDotNetInstallBudgetFromEnv(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"":      defaultDotNetInstallBudget,
		"45m":   45 * time.Minute,
		"1h30m": 90 * time.Minute,
		"90":    90 * time.Minute,
		"-5m":   defaultDotNetInstallBudget,
		"0":     defaultDotNetInstallBudget,
		"soon":  defaultDotNetInstallBudget,
	} {
		t.Setenv(dotNetInstallTimeoutEnv, raw)
		if got := dotNetInstallBudgetFromEnv(); got != want {
			t.Errorf("%s=%q: budget %s, want %s", dotNetInstallTimeoutEnv, raw, got, want)
		}
	}
	if got := formatInstallDuration(30 * time.Minute); got != "30 分钟" {
		t.Errorf("formatInstallDuration(30m) = %q", got)
	}
}

func TestNewDotNetPackageCommandRunnerUsesTheConfiguredLimits(t *testing.T) {
	t.Setenv(dotNetInstallTimeoutEnv, "45m")
	t.Setenv(dotNetProxyEnv, "")
	before := time.Now()
	runner, err := newDotNetPackageCommandRunner("tshock6", "install", fakeManualCommand)
	if err != nil {
		t.Fatal(err)
	}
	if runner.budget != 45*time.Minute || runner.deadline.Before(before.Add(45*time.Minute)) || runner.deadline.After(time.Now().Add(45*time.Minute)) {
		t.Fatalf("budget %s, deadline %s", runner.budget, runner.deadline)
	}
	if runner.waitDelay <= 0 {
		t.Fatalf("waitDelay %s", runner.waitDelay)
	}

	t.Setenv(dotNetProxyEnv, "not a url")
	if _, err := newDotNetPackageCommandRunner("tshock6", "install", fakeManualCommand); err == nil {
		t.Fatal("an invalid proxy was accepted")
	}
}
