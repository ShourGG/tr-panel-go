package api

import (
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// capturePanelLog collects the panel log; the setup logs from its goroutine,
// hence the lockedLogBuffer.
func capturePanelLog(t *testing.T) *lockedLogBuffer {
	t.Helper()
	logs := &lockedLogBuffer{}
	previous := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	return logs
}

// v1.5.6 QA: the dependency-only setup (SteamCMD ready, 32-bit libraries
// missing) was logged as "SteamCMD 修复完成", a repair it never did.
func TestSteamCMDSetupLogsWhatItDid(t *testing.T) {
	for _, tc := range []struct {
		name          string
		ready         bool
		launcher      bool
		depsInstalled bool
		want          string
	}{
		{name: "dependencies only", ready: true, launcher: true, want: "SteamCMD 32 位运行库补装完成（SteamCMD 已就绪，未重新下载）"},
		{name: "repair", launcher: true, depsInstalled: true, want: "SteamCMD 修复完成"},
		{name: "install", depsInstalled: true, want: "SteamCMD 安装完成"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := useFakeSteamCMDSetup(t, tc.ready, tc.depsInstalled)
			_, launcherPath, runtimePath := getSteamCMDPaths()
			if !tc.launcher {
				if err := os.RemoveAll(filepath.Dir(launcherPath)); err != nil {
					t.Fatal(err)
				}
			}
			hooks := fake.hooks()
			installSteamCMD := hooks.installSteamCMD
			hooks.installSteamCMD = func() error {
				for _, file := range []string{launcherPath, runtimePath} {
					if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
						return err
					}
					if err := os.WriteFile(file, []byte("steamcmd"), 0755); err != nil {
						return err
					}
				}
				return installSteamCMD()
			}
			currentSteamCMDSetupHooks = func() steamCMDSetupHooks { return hooks }
			logs := capturePanelLog(t)

			if code, body := callSteamCMDHandler(t, http.MethodPost, InstallSteamCMDAPI); code != http.StatusAccepted {
				t.Fatalf("install = %d %v", code, body)
			}
			waitForSteamCMDSetupToFinish(t)
			if setup := getSteamCMDSetupStatus(); setup["success"] != true {
				t.Fatalf("setup = %v", setup)
			}
			output := logs.String()
			if !strings.Contains(output, tc.want) {
				t.Fatalf("panel log %q does not say %q", output, tc.want)
			}
			for _, other := range []string{"SteamCMD 32 位运行库补装完成", "SteamCMD 修复完成", "SteamCMD 安装完成"} {
				if !strings.HasPrefix(tc.want, other) && strings.Contains(output, other) {
					t.Fatalf("panel log %q says %q for a %s setup", output, other, tc.name)
				}
			}
		})
	}
}

func useFakeSteamCMDPackageCommands(t *testing.T, run func(args []string) (string, error)) *[]string {
	t.Helper()
	var commands []string
	previousRun, previousDelay := runSteamCMDPackageCommand, steamCMDPackageCommandRetryDelay
	runSteamCMDPackageCommand = func(args []string) (string, error) {
		commands = append(commands, strings.Join(args, " "))
		return run(args)
	}
	steamCMDPackageCommandRetryDelay = 0
	t.Cleanup(func() {
		runSteamCMDPackageCommand, steamCMDPackageCommandRetryDelay = previousRun, previousDelay
	})
	return &commands
}

func assertLogLinesInOrder(t *testing.T, output string, lines []string) {
	t.Helper()
	rest := output
	for _, line := range lines {
		index := strings.Index(rest, line)
		if index < 0 {
			t.Fatalf("panel log %q lacks %q (in this order: %q)", output, line, lines)
		}
		rest = rest[index+len(line):]
	}
}

// v1.5.6 QA: the panel log did not show which dpkg/apt-get commands the
// SteamCMD dependency setup ran; only the chroot's apt history did.
// v1.5.7: lib32gcc-s1, lib32stdc++6 and libc6-i386 are amd64 packages, so the
// setup no longer runs "dpkg --add-architecture i386" (tr.sh never did).
func TestSteamCMDDependencyStepsLogEachPackageCommand(t *testing.T) {
	commands := useFakeSteamCMDPackageCommands(t, func([]string) (string, error) { return "ok", nil })
	logs := capturePanelLog(t)
	var progress []string
	if err := runSteamCMDDependencySteps(func(_, _ int, stepName string) { progress = append(progress, stepName) }); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"apt-get update -qq",
		"apt-get install -y lib32gcc-s1 lib32stdc++6",
	}
	if strings.Join(*commands, "|") != strings.Join(want, "|") {
		t.Fatalf("commands = %q, want %q", *commands, want)
	}
	if strings.Join(progress, "|") != "更新软件包列表|安装 SteamCMD 32 位运行库" {
		t.Fatalf("progress = %q", progress)
	}
	if strings.Contains(logs.String(), "add-architecture") || strings.Contains(logs.String(), "i386 架构") {
		t.Fatalf("the setup added the i386 architecture:\n%s", logs.String())
	}
	assertLogLinesInOrder(t, logs.String(), []string{
		"[SteamCMD] 更新软件包列表：执行 DEBIAN_FRONTEND=noninteractive apt-get update -qq",
		"[SteamCMD] 更新软件包列表：完成（DEBIAN_FRONTEND=noninteractive apt-get update -qq）",
		"[SteamCMD] 安装 SteamCMD 32 位运行库：执行 DEBIAN_FRONTEND=noninteractive apt-get install -y lib32gcc-s1 lib32stdc++6",
		"[SteamCMD] 安装 SteamCMD 32 位运行库：完成（DEBIAN_FRONTEND=noninteractive apt-get install -y lib32gcc-s1 lib32stdc++6）",
	})
}

func TestSteamCMDPackageCommandLogsLockRetriesAndFailures(t *testing.T) {
	updates := 0
	useFakeSteamCMDPackageCommands(t, func(args []string) (string, error) {
		if args[1] == "update" {
			updates++
		}
		switch {
		case args[1] == "update" && updates == 1:
			return "E: Could not get lock /var/lib/apt/lists/lock. It is held by process 42", errors.New("exit status 100")
		case args[1] == "install":
			return "E: Unable to locate package lib32gcc-s1", errors.New("exit status 100")
		default:
			return "", nil
		}
	})
	logs := capturePanelLog(t)
	err := runSteamCMDDependencySteps(func(int, int, string) {})
	if err == nil || !strings.Contains(err.Error(), "安装 SteamCMD 32 位运行库 失败: exit status 100") {
		t.Fatalf("error = %v, want the failed install", err)
	}
	assertLogLinesInOrder(t, logs.String(), []string{
		"[SteamCMD] 更新软件包列表：执行 DEBIAN_FRONTEND=noninteractive apt-get update -qq",
		"[SteamCMD] 更新软件包列表 遇到 apt/dpkg 锁，0 秒后重试（1/24）",
		"[SteamCMD] 更新软件包列表：完成（DEBIAN_FRONTEND=noninteractive apt-get update -qq）",
		"[SteamCMD] 安装 SteamCMD 32 位运行库：执行 DEBIAN_FRONTEND=noninteractive apt-get install -y lib32gcc-s1 lib32stdc++6",
		"[SteamCMD] 安装 SteamCMD 32 位运行库：失败（DEBIAN_FRONTEND=noninteractive apt-get install -y lib32gcc-s1 lib32stdc++6）: exit status 100\nE: Unable to locate package lib32gcc-s1",
	})
}

// The failed package command logs its output; the one-click setup's own
// failure line used to repeat that output, up to 1000 characters a time.
// The setup status keeps the output for the page.
func TestSteamCMDSetupLogsAFailedPackageCommandOutputOnce(t *testing.T) {
	const output = "E: Unable to locate package lib32gcc-s1"
	useFakeSteamCMDPackageCommands(t, func(args []string) (string, error) {
		if args[1] == "install" {
			return output, errors.New("exit status 100")
		}
		return "", nil
	})
	fake := useFakeSteamCMDSetup(t, true, false)
	hooks := fake.hooks()
	hooks.installDependencies = runSteamCMDDependencySteps
	currentSteamCMDSetupHooks = func() steamCMDSetupHooks { return hooks }
	logs := capturePanelLog(t)

	if code, body := callSteamCMDHandler(t, http.MethodPost, InstallSteamCMDAPI); code != http.StatusAccepted {
		t.Fatalf("install = %d %v", code, body)
	}
	waitForSteamCMDSetupToFinish(t)
	setup := getSteamCMDSetupStatus()
	if setup["success"] != false {
		t.Fatalf("setup = %v, want a failure", setup)
	}
	if message, _ := setup["error"].(string); message != "安装 SteamCMD 32 位运行库 失败: exit status 100\n"+output {
		t.Fatalf("setup error = %q, want the failed step with its output", message)
	}
	logged := logs.String()
	if count := strings.Count(logged, output); count != 1 {
		t.Fatalf("panel log holds the command output %d times, want once:\n%s", count, logged)
	}
	assertLogLinesInOrder(t, logged, []string{
		"[SteamCMD] 安装 SteamCMD 32 位运行库：失败（DEBIAN_FRONTEND=noninteractive apt-get install -y lib32gcc-s1 lib32stdc++6）: exit status 100\n" + output,
		"SteamCMD 准备失败: 安装 SteamCMD 32 位运行库 失败: exit status 100（命令输出见上方 [SteamCMD] 日志）",
	})
}

// A setup failure that did not come from a package command, or a package
// command that printed nothing, is logged in full.
func TestSteamCMDSetupFailureLogMessage(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "package command with output",
			err:  &steamCMDPackageCommandError{stepName: "更新软件包列表", err: errors.New("exit status 100"), output: "E: x\n"},
			want: "SteamCMD 准备失败: 更新软件包列表 失败: exit status 100（命令输出见上方 [SteamCMD] 日志）",
		},
		{
			name: "package command without output",
			err:  &steamCMDPackageCommandError{stepName: "更新软件包列表", err: errors.New("exit status 100"), output: " \n"},
			want: "SteamCMD 准备失败: 更新软件包列表 失败: exit status 100",
		},
		{
			name: "other failure",
			err:  errors.New("SteamCMD 初始化后仍未就绪: x"),
			want: "SteamCMD 准备失败: SteamCMD 初始化后仍未就绪: x",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := steamCMDSetupFailureLogMessage(tc.err); got != tc.want {
				t.Fatalf("message = %q, want %q", got, tc.want)
			}
		})
	}
}
