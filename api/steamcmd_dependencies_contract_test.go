package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"terraria-panel/config"

	"github.com/gin-gonic/gin"
)

// Issue #2 recheck: a SteamCMD with a ready marker (launcher, runtime and a
// successful +quit), copied to a server without the 32-bit runtime libraries,
// was "ready": the status said deps_installed=false, the page offered the
// one-click setup, and POST /api/steamcmd/install answered "SteamCMD 已安装"
// without doing anything.

// fakeSteamCMDSetup records the setup steps instead of running dpkg, apt-get
// or the SteamCMD download.
type fakeSteamCMDSetup struct {
	mu                 sync.Mutex
	depsInstalled      bool
	installDepsErr     error
	steps              []string
	dependencyInstalls int
	steamCMDInstalls   int
}

func (f *fakeSteamCMDSetup) hooks() steamCMDSetupHooks {
	return steamCMDSetupHooks{
		dependenciesRequired: true,
		dependenciesInstalled: func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.depsInstalled
		},
		installDependencies: func(report func(step, total int, stepName string)) error {
			f.mu.Lock()
			f.dependencyInstalls++
			f.steps = append(f.steps, "install dependencies")
			err := f.installDepsErr
			f.mu.Unlock()
			for step, name := range []string{steamCMDUpdateStep, steamCMDInstallStep} {
				report(step+1, steamCMDDependencyStepCount, name)
			}
			if err != nil {
				return err
			}
			f.mu.Lock()
			f.depsInstalled = true
			f.mu.Unlock()
			return nil
		},
		installSteamCMD: func() error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.steamCMDInstalls++
			f.steps = append(f.steps, "install SteamCMD")
			steamcmdDir, _, _ := getSteamCMDPaths()
			return writeSteamCMDReadyMarkerAt(steamcmdDir)
		},
	}
}

func (f *fakeSteamCMDSetup) snapshot() (steps []string, dependencyInstalls, steamCMDInstalls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.steps), f.dependencyInstalls, f.steamCMDInstalls
}

// useFakeSteamCMDSetup points config.DataDir to a temporary directory,
// writes a SteamCMD launcher and runtime there (and the ready marker when
// ready is set) and replaces the setup steps.
func useFakeSteamCMDSetup(t *testing.T, ready, depsInstalled bool) *fakeSteamCMDSetup {
	t.Helper()
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	fake := &fakeSteamCMDSetup{depsInstalled: depsInstalled}
	oldHooks := currentSteamCMDSetupHooks
	currentSteamCMDSetupHooks = fake.hooks

	steamSetupState.mu.Lock()
	oldSetup := steamCMDSetupState{
		Running: steamSetupState.Running, Step: steamSetupState.Step, Total: steamSetupState.Total,
		StepName: steamSetupState.StepName, Done: steamSetupState.Done, Success: steamSetupState.Success, Error: steamSetupState.Error,
	}
	steamSetupState.Running, steamSetupState.Done, steamSetupState.Success = false, false, false
	steamSetupState.Step, steamSetupState.Total, steamSetupState.StepName, steamSetupState.Error = 0, 0, "", ""
	steamSetupState.mu.Unlock()

	t.Cleanup(func() {
		waitForSteamCMDSetupToFinish(t)
		config.DataDir = oldDataDir
		currentSteamCMDSetupHooks = oldHooks
		steamSetupState.mu.Lock()
		defer steamSetupState.mu.Unlock()
		steamSetupState.Running, steamSetupState.Step, steamSetupState.Total = oldSetup.Running, oldSetup.Step, oldSetup.Total
		steamSetupState.StepName, steamSetupState.Done = oldSetup.StepName, oldSetup.Done
		steamSetupState.Success, steamSetupState.Error = oldSetup.Success, oldSetup.Error
	})

	steamcmdDir, launcherPath, runtimePath := getSteamCMDPaths()
	files := [][2]string{{launcherPath, "launcher"}}
	if runtimePath != launcherPath {
		files = append(files, [2]string{runtimePath, "runtime"})
	}
	for _, file := range files {
		if err := os.MkdirAll(filepath.Dir(file[0]), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file[0], []byte(file[1]), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if ready {
		if err := writeSteamCMDReadyMarkerAt(steamcmdDir); err != nil {
			t.Fatal(err)
		}
	}
	return fake
}

func waitForSteamCMDSetupToFinish(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		steamSetupState.mu.Lock()
		running := steamSetupState.Running
		steamSetupState.mu.Unlock()
		if !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the SteamCMD setup did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func callSteamCMDHandler(t *testing.T, method string, handler gin.HandlerFunc) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, "/api/steamcmd", nil)
	handler(ctx)
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", recorder.Body.String(), err)
	}
	return recorder.Code, body
}

func TestSteamCMDStatusReportsMissingDependenciesOfAReadyInstallation(t *testing.T) {
	fake := useFakeSteamCMDSetup(t, true, false)

	code, body := callSteamCMDHandler(t, http.MethodGet, GetSteamCMDStatus)
	data, _ := body["data"].(map[string]any)
	if code != http.StatusOK || data == nil {
		t.Fatalf("status = %d %v", code, body)
	}
	if data["ready"] != true || data["deps_installed"] != false || data["setup_action"] != steamCMDSetupActionDependencies {
		t.Fatalf("ready=%v deps_installed=%v setup_action=%v, want a ready SteamCMD that only needs its dependencies",
			data["ready"], data["deps_installed"], data["setup_action"])
	}
	if message, _ := data["message"].(string); !strings.Contains(message, "32 位运行库") || !strings.Contains(message, "不会重新下载") {
		t.Fatalf("message = %q, want the missing libraries explained", message)
	}
	commands, _ := data["deps_commands"].([]any)
	if fmt.Sprint(commands) != "[sudo apt-get update sudo apt-get install -y lib32gcc-s1 lib32stdc++6]" {
		t.Fatalf("deps_commands = %v, want the manual commands, without adding the i386 architecture", data["deps_commands"])
	}

	code, body = callSteamCMDHandler(t, http.MethodGet, CheckSteamCMD)
	if code != http.StatusOK || body["ready"] != false || body["deps_missing"] != true || body["installed"] != true ||
		body["setup_action"] != steamCMDSetupActionDependencies {
		t.Fatalf("check = %d %v, want installed but not ready because of the dependencies", code, body)
	}

	fake.mu.Lock()
	fake.depsInstalled = true
	fake.mu.Unlock()
	_, body = callSteamCMDHandler(t, http.MethodGet, GetSteamCMDStatus)
	data, _ = body["data"].(map[string]any)
	if data["setup_action"] != steamCMDSetupActionNone || data["deps_installed"] != true || data["deps_commands"] != nil {
		t.Fatalf("complete installation: setup_action=%v deps_installed=%v deps_commands=%v",
			data["setup_action"], data["deps_installed"], data["deps_commands"])
	}
}

func TestSteamCMDSetupOfAReadyInstallationInstallsOnlyTheDependencies(t *testing.T) {
	fake := useFakeSteamCMDSetup(t, true, false)
	_, launcherPath, _ := getSteamCMDPaths()

	code, body := callSteamCMDHandler(t, http.MethodPost, InstallSteamCMDAPI)
	if code != http.StatusAccepted {
		t.Fatalf("install = %d %v, want the setup to start", code, body)
	}
	if message, _ := body["message"].(string); !strings.Contains(message, "32 位运行库") {
		t.Fatalf("start message = %q, want the dependency-only setup", message)
	}
	waitForSteamCMDSetupToFinish(t)

	setup := getSteamCMDSetupStatus()
	if setup["success"] != true || setup["done"] != true || setup["step"] != steamCMDDependenciesOnlySteps || setup["total"] != steamCMDDependenciesOnlySteps {
		t.Fatalf("setup = %v, want a finished %d-step dependency install", setup, steamCMDDependenciesOnlySteps)
	}
	steps, dependencyInstalls, steamCMDInstalls := fake.snapshot()
	if dependencyInstalls != 1 || steamCMDInstalls != 0 {
		t.Fatalf("setup steps = %v, want the dependencies only, without downloading SteamCMD again", steps)
	}
	assertFileContents(t, launcherPath, "launcher")

	_, body = callSteamCMDHandler(t, http.MethodGet, GetSteamCMDStatus)
	if data, _ := body["data"].(map[string]any); data["setup_action"] != steamCMDSetupActionNone || data["deps_installed"] != true {
		t.Fatalf("status after the setup = %v", data)
	}
	code, body = callSteamCMDHandler(t, http.MethodPost, InstallSteamCMDAPI)
	if code != http.StatusOK || body["message"] != "SteamCMD 已安装" {
		t.Fatalf("second install = %d %v, want nothing left to do", code, body)
	}
}

func TestSteamCMDDependencyOnlySetupReportsItsProgressAndFailure(t *testing.T) {
	fake := useFakeSteamCMDSetup(t, true, false)
	var progress []string
	if err := prepareSteamCMDWithHooks(func(step, total int, stepName string) {
		progress = append(progress, fmt.Sprintf("%d/%d %s", step, total, stepName))
	}, fake.hooks()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"1/3 更新软件包列表", "2/3 安装 SteamCMD 32 位运行库",
		"3/3 32 位运行库已补装，SteamCMD 已就绪",
	}
	if !slices.Equal(progress, want) {
		t.Fatalf("progress = %q, want %q", progress, want)
	}

	failing := useFakeSteamCMDSetup(t, true, false)
	failing.installDepsErr = errors.New("安装 SteamCMD 32 位运行库 失败: exit status 100")
	if code, _ := callSteamCMDHandler(t, http.MethodPost, InstallSteamCMDAPI); code != http.StatusAccepted {
		t.Fatalf("install = %d", code)
	}
	waitForSteamCMDSetupToFinish(t)
	setup := getSteamCMDSetupStatus()
	if setup["success"] != false || !strings.Contains(setup["error"].(string), "exit status 100") {
		t.Fatalf("setup = %v, want the dependency failure", setup)
	}
	if _, _, steamCMDInstalls := failing.snapshot(); steamCMDInstalls != 0 {
		t.Fatal("a failed dependency install downloaded SteamCMD")
	}
}

// A SteamCMD that is not ready still gets the full setup: dependencies first,
// then the download and initialization.
func TestSteamCMDSetupOfAMissingInstallationStillRunsEveryStep(t *testing.T) {
	for _, tc := range []struct {
		name          string
		depsInstalled bool
		action        string
	}{
		{name: "dependencies missing", depsInstalled: false, action: steamCMDSetupActionRepair},
		{name: "dependencies installed", depsInstalled: true, action: steamCMDSetupActionRepair},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := useFakeSteamCMDSetup(t, false, tc.depsInstalled)
			_, body := callSteamCMDHandler(t, http.MethodGet, GetSteamCMDStatus)
			if data, _ := body["data"].(map[string]any); data["setup_action"] != tc.action {
				t.Fatalf("setup_action = %v, want %s", data["setup_action"], tc.action)
			}
			var progress []string
			if err := prepareSteamCMDWithHooks(func(step, total int, stepName string) {
				progress = append(progress, fmt.Sprintf("%d/%d %s", step, total, stepName))
			}, fake.hooks()); err != nil {
				t.Fatal(err)
			}
			steps, _, _ := fake.snapshot()
			if !slices.Equal(steps, []string{"install dependencies", "install SteamCMD"}) {
				t.Fatalf("setup steps = %v", steps)
			}
			want := []string{
				"1/4 更新软件包列表", "2/4 安装 SteamCMD 32 位运行库",
				"3/4 下载并初始化 SteamCMD", "4/4 SteamCMD 和 Workshop 组件已准备完成",
			}
			if !slices.Equal(progress, want) {
				t.Fatalf("progress = %q, want %q", progress, want)
			}
		})
	}
}

func TestSteamCMDSetupAction(t *testing.T) {
	for _, tc := range []struct {
		launcher, ready, deps bool
		want                  string
	}{
		{launcher: true, ready: true, deps: true, want: steamCMDSetupActionNone},
		{launcher: true, ready: true, deps: false, want: steamCMDSetupActionDependencies},
		{launcher: true, ready: false, deps: true, want: steamCMDSetupActionRepair},
		{launcher: true, ready: false, deps: false, want: steamCMDSetupActionRepair},
		{launcher: false, ready: false, deps: false, want: steamCMDSetupActionInstall},
		{launcher: false, ready: false, deps: true, want: steamCMDSetupActionInstall},
	} {
		if got := steamCMDSetupAction(tc.launcher, tc.ready, tc.deps); got != tc.want {
			t.Errorf("steamCMDSetupAction(launcher=%v, ready=%v, deps=%v) = %s, want %s", tc.launcher, tc.ready, tc.deps, got, tc.want)
		}
	}
}

// dpkg's ${Status} is "want flag state". The check required the text
// "install ok installed", so a held lib32 package ("hold ok installed")
// counted as missing: the status said deps_installed=false, the Workshop was
// blocked, and the dependency-only setup failed after apt-get because the
// same check still said missing. Only the state counts, as in tr.sh.
func TestSteamCMDDependencyCheckReadsOnlyThePackageState(t *testing.T) {
	for status, want := range map[string]bool{
		"install ok installed":      true,
		"hold ok installed":         true,
		"deinstall ok installed":    true,
		"install ok installed\n":    true,
		"deinstall ok config-files": false,
		"unknown ok not-installed":  false,
		"install ok half-installed": false,
		"install ok unpacked":       false,
		"":                          false,
	} {
		if got := dpkgStatusIsInstalled(status); got != want {
			t.Errorf("dpkgStatusIsInstalled(%q) = %v, want %v", status, got, want)
		}
	}

	statuses := map[string]string{"lib32gcc-s1": "install ok installed", "lib32stdc++6": "hold ok installed"}
	var queried []string
	query := func(pkg string) (string, error) {
		queried = append(queried, pkg)
		status, ok := statuses[pkg]
		if !ok {
			return "", errors.New("dpkg-query: no packages found matching " + pkg)
		}
		return status, nil
	}
	if !steamCMDDependencyPackagesInstalled(query) {
		t.Fatalf("held lib32stdc++6 counted as missing")
	}
	if !slices.Equal(queried, []string{"lib32gcc-s1", "lib32stdc++6"}) {
		t.Fatalf("queried %v, want both lib32 packages", queried)
	}
	statuses["lib32stdc++6"] = "deinstall ok config-files"
	if steamCMDDependencyPackagesInstalled(query) {
		t.Fatalf("removed lib32stdc++6 (config files only) counted as installed")
	}
	delete(statuses, "lib32gcc-s1")
	if steamCMDDependencyPackagesInstalled(query) {
		t.Fatalf("unknown lib32gcc-s1 counted as installed")
	}
}
