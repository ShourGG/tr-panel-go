package api

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"terraria-panel/config"
	"terraria-panel/models"
	"time"

	"github.com/gin-gonic/gin"
)

// ---------- 依赖安装后台任务 ----------

type depsInstallState struct {
	mu       sync.Mutex
	Running  bool   `json:"running"`
	Step     int    `json:"step"`     // 当前步骤 (1-based)
	Total    int    `json:"total"`    // 总步骤数
	StepName string `json:"stepName"` // 当前步骤描述
	Done     bool   `json:"done"`
	Success  bool   `json:"success"`
	Error    string `json:"error"`
}

var depsState = &depsInstallState{}

type steamCMDSetupState struct {
	mu       sync.Mutex
	Running  bool   `json:"running"`
	Step     int    `json:"step"`
	Total    int    `json:"total"`
	StepName string `json:"stepName"`
	Done     bool   `json:"done"`
	Success  bool   `json:"success"`
	Error    string `json:"error"`
}

var steamSetupState = &steamCMDSetupState{}
var steamCMDPrepareMu sync.Mutex

// steamCMDSetupHooks are the steps of the one-click SteamCMD setup.
type steamCMDSetupHooks struct {
	// dependenciesRequired: SteamCMD needs the 32-bit runtime libraries (Linux).
	dependenciesRequired  bool
	dependenciesInstalled func() bool
	installDependencies   func(report func(step, total int, stepName string)) error
	installSteamCMD       func() error
}

func defaultSteamCMDSetupHooks() steamCMDSetupHooks {
	return steamCMDSetupHooks{
		dependenciesRequired:  runtime.GOOS == "linux",
		dependenciesInstalled: steamCMDDependenciesInstalled,
		installDependencies:   installSteamCMDDependencies,
		installSteamCMD:       installSteamCMD,
	}
}

// currentSteamCMDSetupHooks is replaceable in tests, which must not run dpkg
// or apt-get or download SteamCMD.
var currentSteamCMDSetupHooks = defaultSteamCMDSetupHooks

// setup_action of GET /api/steamcmd/status: what the one-click setup
// (POST /api/steamcmd/install) does next.
const (
	steamCMDSetupActionNone         = "none"
	steamCMDSetupActionDependencies = "dependencies"
	steamCMDSetupActionInstall      = "install"
	steamCMDSetupActionRepair       = "repair"
)

// steamCMDDependenciesOnlyMessage describes a SteamCMD that finished its
// initialization (ready marker present) on a server without the 32-bit
// runtime libraries, for example a steamcmd directory copied from another
// server. The setup then installs only the libraries.
const steamCMDDependenciesOnlyMessage = "SteamCMD 已安装，但缺少 32 位运行库（lib32gcc-s1、lib32stdc++6），一键准备只会补装这些依赖，不会重新下载 SteamCMD"

var steamCMDDependencyCommands = []string{
	"sudo dpkg --add-architecture i386",
	"sudo apt-get update",
	"sudo apt-get install -y lib32gcc-s1 lib32stdc++6",
}

// steamCMDSetupAction tells what the setup still has to do. filesReady is the
// ready state of getSteamCMDState (launcher, runtime and ready marker).
func steamCMDSetupAction(launcherExists, filesReady, dependenciesInstalled bool) string {
	switch {
	case filesReady && dependenciesInstalled:
		return steamCMDSetupActionNone
	case filesReady:
		return steamCMDSetupActionDependencies
	case launcherExists:
		return steamCMDSetupActionRepair
	default:
		return steamCMDSetupActionInstall
	}
}

func GetDepsInstallStatus(c *gin.Context) {
	depsState.mu.Lock()
	defer depsState.mu.Unlock()
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"running":  depsState.Running,
		"step":     depsState.Step,
		"total":    depsState.Total,
		"stepName": depsState.StepName,
		"done":     depsState.Done,
		"success":  depsState.Success,
		"error":    depsState.Error,
	}))
}

func getSteamCMDSetupStatus() gin.H {
	steamSetupState.mu.Lock()
	defer steamSetupState.mu.Unlock()
	return gin.H{
		"running":  steamSetupState.Running,
		"step":     steamSetupState.Step,
		"total":    steamSetupState.Total,
		"stepName": steamSetupState.StepName,
		"done":     steamSetupState.Done,
		"success":  steamSetupState.Success,
		"error":    steamSetupState.Error,
	}
}

func getSteamCMDPaths() (string, string, string) {
	steamcmdDir := filepath.Join(config.DataDir, "steamcmd")
	launcherPath := filepath.Join(steamcmdDir, "steamcmd.sh")
	runtimePath := filepath.Join(steamcmdDir, "linux32", "steamcmd")
	if runtime.GOOS == "windows" {
		launcherPath = filepath.Join(steamcmdDir, "steamcmd.exe")
		runtimePath = launcherPath
	}
	return steamcmdDir, launcherPath, runtimePath
}

// getSteamCMDWorkshopContentDirs returns every place SteamCMD can legitimately
// leave tModLoader Workshop content. SteamCMD's Linux default is $HOME/Steam,
// not necessarily the panel-owned steamcmd directory.
func getSteamCMDWorkshopContentDirs() []string {
	steamcmdDir, _, _ := getSteamCMDPaths()
	homeDir, err := os.UserHomeDir()
	if err != nil {
		homeDir = ""
	}
	return steamCMDWorkshopContentDirsForRuntime(runtime.GOOS, steamcmdDir, homeDir)
}

func steamCMDWorkshopContentDirsForRuntime(goos, steamcmdDir, homeDir string) []string {
	dirs := make([]string, 0, 7)
	seen := make(map[string]struct{})
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		path = filepath.Clean(path)
		if _, exists := seen[path]; exists {
			return
		}
		seen[path] = struct{}{}
		dirs = append(dirs, path)
	}
	addContentDir := func(steamRoot string) {
		add(filepath.Join(steamRoot, "steamapps", "workshop", "content", TMODLOADER_APPID))
	}

	addContentDir(steamcmdDir)
	if goos == "windows" {
		// Preserve the local Steam client locations the installer previously
		// searched when SteamCMD's own directory did not contain the item.
		addContentDir(filepath.FromSlash("C:/Program Files (x86)/Steam"))
		addContentDir(filepath.FromSlash("D:/Steam"))
		addContentDir(filepath.FromSlash("E:/Steam"))
		return dirs
	}

	addContentDir("/root/Steam")
	if homeDir != "" {
		addContentDir(filepath.Join(homeDir, "Steam"))
		addContentDir(filepath.Join(homeDir, ".steam", "steam"))
	}
	return dirs
}

func countSteamCMDDownloadedMods(workshopContentDirs []string) int {
	workshopIDs := make(map[string]struct{})
	for _, workshopContentDir := range workshopContentDirs {
		entries, err := os.ReadDir(workshopContentDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() && isValidWorkshopID(entry.Name()) {
				workshopIDs[entry.Name()] = struct{}{}
			}
		}
	}
	return len(workshopIDs)
}

const steamCMDReadyMarkerName = ".ready"

func getSteamCMDReadyMarkerPath() string {
	steamcmdDir, _, _ := getSteamCMDPaths()
	return filepath.Join(steamcmdDir, steamCMDReadyMarkerName)
}

func steamCMDReadyMarkerExists() bool {
	info, err := os.Stat(getSteamCMDReadyMarkerPath())
	return err == nil && !info.IsDir()
}

func markSteamCMDReady() error {
	steamcmdDir, _, _ := getSteamCMDPaths()
	return writeSteamCMDReadyMarkerAt(steamcmdDir)
}

func getSteamCMDState() (bool, bool, string, string, string) {
	_, launcherPath, runtimePath := getSteamCMDPaths()

	launcherExists := false
	if info, err := os.Stat(launcherPath); err == nil && !info.IsDir() {
		launcherExists = true
	}

	runtimeExists := false
	if info, err := os.Stat(runtimePath); err == nil && !info.IsDir() {
		runtimeExists = true
	}

	installed := launcherExists
	readyMarkerExists := steamCMDReadyMarkerExists()
	ready := launcherExists && runtimeExists && readyMarkerExists

	if ready {
		return installed, ready, launcherPath, runtimePath, "SteamCMD 已安装"
	}
	if installed {
		if !runtimeExists {
			return installed, ready, launcherPath, runtimePath, fmt.Sprintf("SteamCMD 安装不完整，缺少运行文件: %s", runtimePath)
		}
		if !readyMarkerExists {
			return installed, ready, launcherPath, runtimePath, "SteamCMD 尚未完成首次初始化，请等待 +quit 成功后重试"
		}
		return installed, ready, launcherPath, runtimePath, "SteamCMD 就绪标记无效，请重新初始化"
	}
	return installed, ready, launcherPath, runtimePath, "SteamCMD 未安装，可以自动安装"
}

func CheckSteamCMD(c *gin.Context) {
	installed, ready, steamcmdPath, runtimePath, stateMessage := getSteamCMDState()
	depsInstalled := currentSteamCMDSetupHooks().dependenciesInstalled()
	setupAction := steamCMDSetupAction(installed, ready, depsInstalled)
	if setupAction == steamCMDSetupActionNone {
		c.JSON(http.StatusOK, gin.H{
			"installed": true,
			"ready":     true,
			"path":      steamcmdPath,
			"message":   "SteamCMD 已安装",
		})
		return
	}
	if !depsInstalled {
		message := "缺少32位库依赖"
		if setupAction == steamCMDSetupActionDependencies {
			message = steamCMDDependenciesOnlyMessage
		}
		c.JSON(http.StatusOK, gin.H{
			"installed":     ready,
			"ready":         false,
			"deps_missing":  true,
			"deps_commands": steamCMDDependencyCommands,
			"setup_action":  setupAction,
			"message":       message,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"installed":    installed,
		"ready":        false,
		"path":         steamcmdPath,
		"runtime_path": runtimePath,
		"needs_repair": installed,
		"can_install":  true,
		"setup_action": setupAction,
		"message":      stateMessage,
	})
}
func InstallDepsAPI(c *gin.Context) {
	if runtime.GOOS != "linux" {
		c.JSON(http.StatusOK, models.MessageResponse("非 Linux 系统，不需要安装依赖"))
		return
	}

	depsState.mu.Lock()
	if depsState.Running {
		depsState.mu.Unlock()
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "安装已在进行中", "running": true})
		return
	}
	depsState.Running = true
	depsState.Step = 0
	depsState.Total = 3
	depsState.StepName = "准备中..."
	depsState.Done = false
	depsState.Success = false
	depsState.Error = ""
	depsState.mu.Unlock()

	go func() {
		err := installSteamCMDDependencies(func(step, total int, stepName string) {
			depsState.mu.Lock()
			depsState.Step = step
			depsState.Total = total
			depsState.StepName = stepName
			depsState.mu.Unlock()
		})

		depsState.mu.Lock()
		defer depsState.mu.Unlock()
		depsState.Running = false
		depsState.Done = true
		depsState.Success = err == nil
		if err != nil {
			depsState.Error = err.Error()
			return
		}
		depsState.Step = depsState.Total
		depsState.StepName = "依赖安装完成"
		depsState.Error = ""
	}()

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "开始安装依赖...", "running": true})
}

func InstallSteamCMDAPI(c *gin.Context) {
	installed, ready, _, _, _ := getSteamCMDState()
	hooks := currentSteamCMDSetupHooks()
	setupAction := steamCMDSetupAction(installed, ready, hooks.dependenciesInstalled())
	if setupAction == steamCMDSetupActionNone {
		c.JSON(http.StatusOK, models.MessageResponse("SteamCMD 已安装"))
		return
	}
	total, startMessage := 5, "已开始一键准备 SteamCMD、32 位依赖和创意工坊组件"
	if setupAction == steamCMDSetupActionDependencies {
		total, startMessage = steamCMDDependenciesOnlySteps, "已开始补装 SteamCMD 所需的 32 位运行库（不会重新下载 SteamCMD）"
	}

	steamSetupState.mu.Lock()
	if steamSetupState.Running {
		steamSetupState.mu.Unlock()
		c.JSON(http.StatusAccepted, gin.H{
			"success": true,
			"message": "SteamCMD 正在准备中，请查看当前进度",
			"data":    getSteamCMDSetupStatus(),
		})
		return
	}
	steamSetupState.Running = true
	steamSetupState.Step = 0
	steamSetupState.Total = total
	steamSetupState.StepName = "准备 SteamCMD 环境"
	steamSetupState.Done = false
	steamSetupState.Success = false
	steamSetupState.Error = ""
	steamSetupState.mu.Unlock()

	go func(wasInstalled bool) {
		err := prepareSteamCMDWithHooks(func(step, total int, stepName string) {
			steamSetupState.mu.Lock()
			steamSetupState.Step = step
			steamSetupState.Total = total
			steamSetupState.StepName = stepName
			steamSetupState.mu.Unlock()
		}, hooks)

		steamSetupState.mu.Lock()
		defer steamSetupState.mu.Unlock()
		steamSetupState.Running = false
		steamSetupState.Done = true
		steamSetupState.Success = err == nil
		if err != nil {
			steamSetupState.Error = err.Error()
			steamSetupState.StepName = "SteamCMD 准备失败"
			log.Printf("SteamCMD 准备失败: %v", err)
			return
		}
		steamSetupState.Step = steamSetupState.Total
		steamSetupState.StepName = "SteamCMD 已准备完成"
		steamSetupState.Error = ""
		if wasInstalled {
			log.Printf("SteamCMD 修复完成")
		} else {
			log.Printf("SteamCMD 安装完成")
		}
	}(installed)

	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"message": startMessage,
		"data":    getSteamCMDSetupStatus(),
	})
}
func GetSteamCMDStatus(c *gin.Context) {
	steamcmdDir, steamcmdPath, runtimePath := getSteamCMDPaths()
	installed, ready, _, _, stateMessage := getSteamCMDState()
	status := gin.H{
		"os": runtime.GOOS,
	}
	status["installed"] = ready
	status["launcher_exists"] = installed
	status["ready"] = ready
	status["path"] = steamcmdPath
	status["runtime_path"] = runtimePath
	status["message"] = stateMessage
	status["needs_repair"] = installed && !ready
	status["setup"] = getSteamCMDSetupStatus()
	if installed {
		if info, err := os.Stat(steamcmdDir); err == nil {
			status["install_time"] = info.ModTime()
		}
		var totalSize int64
		filepath.Walk(steamcmdDir, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				totalSize += info.Size()
			}
			return nil
		})
		status["size_mb"] = totalSize / 1024 / 1024
	}
	// The same check as the setup's own (both packages fully installed), so
	// the status never says ready while the setup would install something.
	depsInstalled := currentSteamCMDSetupHooks().dependenciesInstalled()
	status["deps_installed"] = depsInstalled
	if !depsInstalled {
		status["deps_commands"] = steamCMDDependencyCommands
	}
	setupAction := steamCMDSetupAction(installed, ready, depsInstalled)
	status["setup_action"] = setupAction
	if setupAction == steamCMDSetupActionDependencies {
		status["message"] = steamCMDDependenciesOnlyMessage
	}
	status["downloaded_mods"] = countSteamCMDDownloadedMods(getSteamCMDWorkshopContentDirs())
	c.JSON(http.StatusOK, models.SuccessResponse(status))
}

// steamCMDDependenciesOnlySteps is the step count of a setup that only
// installs the 32-bit runtime libraries: their three steps and the check.
const steamCMDDependenciesOnlySteps = 4

func prepareSteamCMD(report func(step, total int, stepName string)) error {
	return prepareSteamCMDWithHooks(report, currentSteamCMDSetupHooks())
}

func prepareSteamCMDWithHooks(report func(step, total int, stepName string), hooks steamCMDSetupHooks) error {
	steamCMDPrepareMu.Lock()
	defer steamCMDPrepareMu.Unlock()

	_, ready, _, _, _ := getSteamCMDState()
	if ready {
		if hooks.dependenciesInstalled() {
			report(5, 5, "SteamCMD 已就绪")
			return nil
		}
		// SteamCMD itself is ready; downloading and initializing it again
		// would not bring the missing libraries.
		if err := hooks.installDependencies(func(step, _ int, stepName string) {
			report(step, steamCMDDependenciesOnlySteps, stepName)
		}); err != nil {
			return err
		}
		if !hooks.dependenciesInstalled() {
			return fmt.Errorf("32 位运行库安装后仍未检测到 lib32gcc-s1 和 lib32stdc++6")
		}
		report(steamCMDDependenciesOnlySteps, steamCMDDependenciesOnlySteps, "32 位运行库已补装，SteamCMD 已就绪")
		return nil
	}

	if hooks.dependenciesRequired {
		if err := hooks.installDependencies(func(step, total int, stepName string) {
			report(step, 5, stepName)
		}); err != nil {
			return err
		}
	} else {
		report(3, 5, "当前系统不需要 32 位 Linux 依赖")
	}

	report(4, 5, "下载并初始化 SteamCMD")
	if err := hooks.installSteamCMD(); err != nil {
		return err
	}

	if _, ready, _, _, stateMessage := getSteamCMDState(); !ready {
		return fmt.Errorf("SteamCMD 初始化后仍未就绪: %s", stateMessage)
	}

	report(5, 5, "SteamCMD 和 Workshop 组件已准备完成")
	return nil
}

func steamCMDDependenciesInstalled() bool {
	if runtime.GOOS != "linux" {
		return true
	}
	return steamCMDDependencyPackagesInstalled(queryDpkgPackageStatus)
}

// steamCMDDependencyPackages are the 32-bit libraries SteamCMD needs on Linux
// (tr.sh installs and checks the same ones).
var steamCMDDependencyPackages = []string{"lib32gcc-s1", "lib32stdc++6"}

// queryDpkgPackageStatus returns dpkg's ${Status} of pkg (stdout only, so a
// warning on stderr is not read as part of it).
func queryDpkgPackageStatus(pkg string) (string, error) {
	output, err := exec.Command("dpkg-query", "-W", "-f=${Status}", pkg).Output()
	return string(output), err
}

func steamCMDDependencyPackagesInstalled(queryStatus func(pkg string) (string, error)) bool {
	for _, pkg := range steamCMDDependencyPackages {
		status, err := queryStatus(pkg)
		if err != nil || !dpkgStatusIsInstalled(status) {
			return false
		}
	}
	return true
}

// dpkgStatusIsInstalled reports whether a dpkg ${Status} value ("want flag
// state") says the package is installed. Only the state counts, as tr.sh's
// ${db:Status-Status} check does: a held package ("hold ok installed") or one
// selected for removal ("deinstall ok installed") is still installed, and
// SteamCMD runs with it. Requiring "install ok installed" blocked the
// Workshop for a held lib32 package with no way to clear it from the panel.
func dpkgStatusIsInstalled(status string) bool {
	fields := strings.Fields(status)
	return len(fields) == 3 && fields[2] == "installed"
}

func installSteamCMDDependencies(report func(step, total int, stepName string)) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	if steamCMDDependenciesInstalled() {
		report(3, 3, "32 位运行库已安装")
		return nil
	}

	type step struct {
		name string
		args []string
	}
	steps := []step{
		{name: "添加 i386 架构", args: []string{"dpkg", "--add-architecture", "i386"}},
		{name: "更新软件包列表", args: []string{"apt-get", "update", "-y"}},
		{name: "安装 SteamCMD 32 位运行库", args: []string{"apt-get", "install", "-y", "lib32gcc-s1", "lib32stdc++6"}},
	}

	for index, current := range steps {
		report(index+1, len(steps), current.name)
		if output, err := runSteamCMDCommandWithRetry(current.name, current.args...); err != nil {
			return fmt.Errorf("%s 失败: %v%s", current.name, err, formatSteamCMDCommandOutput(output))
		}
	}

	if !steamCMDDependenciesInstalled() {
		return fmt.Errorf("32 位运行库安装后仍未检测到 lib32gcc-s1 和 lib32stdc++6")
	}
	return nil
}

func runSteamCMDCommandWithRetry(stepName string, args ...string) (string, error) {
	const maxRetries = 24
	const retryDelay = 5 * time.Second

	var lastOutput string
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		cmd := exec.Command(args[0], args[1:]...)
		if args[0] == "apt-get" {
			cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		}
		output, err := cmd.CombinedOutput()
		lastOutput = string(output)
		lastErr = err
		if err == nil {
			return lastOutput, nil
		}
		if !isPackageManagerLockError(lastOutput) || attempt == maxRetries {
			return lastOutput, lastErr
		}
		log.Printf("[SteamCMD] %s 遇到 apt/dpkg 锁，%d 秒后重试（%d/%d）", stepName, int(retryDelay.Seconds()), attempt, maxRetries)
		time.Sleep(retryDelay)
	}
	return lastOutput, lastErr
}

func formatSteamCMDCommandOutput(output string) string {
	output = strings.TrimSpace(output)
	if output == "" {
		return ""
	}
	if len(output) > 1000 {
		output = output[len(output)-1000:]
	}
	return "\n" + output
}
