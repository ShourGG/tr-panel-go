package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"terraria-panel/config"
	"terraria-panel/models"
	"time"
	"unicode"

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

// steamCMDDependencyCommands install the 32-bit runtime libraries by hand.
// They need no i386 architecture (see runSteamCMDDependencySteps).
var steamCMDDependencyCommands = []string{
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
	depsState.Total = steamCMDDependencyStepCount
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
	total, startMessage := steamCMDSetupSteps, "已开始一键准备 SteamCMD、32 位依赖和创意工坊组件"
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

	go func() {
		action, err := runSteamCMDSetup(func(step, total int, stepName string) {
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
			log.Print(steamCMDSetupFailureLogMessage(err))
			return
		}
		steamSetupState.Step = steamSetupState.Total
		steamSetupState.StepName = "SteamCMD 已准备完成"
		steamSetupState.Error = ""
		log.Print(steamCMDSetupCompletedMessage(action))
	}()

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

// steamCMDSetupSteps is the step count of the full setup: the steps of the
// 32-bit runtime libraries, the download and initialization of SteamCMD, and
// the check.
const steamCMDSetupSteps = steamCMDDependencyStepCount + 2

// steamCMDDependenciesOnlySteps is the step count of a setup that only
// installs the 32-bit runtime libraries: their steps and the check.
const steamCMDDependenciesOnlySteps = steamCMDDependencyStepCount + 1

func prepareSteamCMD(report func(step, total int, stepName string)) error {
	return prepareSteamCMDWithHooks(report, currentSteamCMDSetupHooks())
}

func prepareSteamCMDWithHooks(report func(step, total int, stepName string), hooks steamCMDSetupHooks) error {
	_, err := runSteamCMDSetup(report, hooks)
	return err
}

// runSteamCMDSetup prepares SteamCMD and returns the setup action it carried
// out (steamCMDSetupAction*), decided under the preparation lock.
func runSteamCMDSetup(report func(step, total int, stepName string), hooks steamCMDSetupHooks) (string, error) {
	steamCMDPrepareMu.Lock()
	defer steamCMDPrepareMu.Unlock()

	launcherExists, ready, _, _, _ := getSteamCMDState()
	if ready {
		if hooks.dependenciesInstalled() {
			report(steamCMDSetupSteps, steamCMDSetupSteps, "SteamCMD 已就绪")
			return steamCMDSetupActionNone, nil
		}
		// SteamCMD itself is ready; downloading and initializing it again
		// would not bring the missing libraries.
		if err := hooks.installDependencies(func(step, _ int, stepName string) {
			report(step, steamCMDDependenciesOnlySteps, stepName)
		}); err != nil {
			return steamCMDSetupActionDependencies, err
		}
		if !hooks.dependenciesInstalled() {
			return steamCMDSetupActionDependencies, fmt.Errorf("32 位运行库安装后仍未检测到 lib32gcc-s1 和 lib32stdc++6")
		}
		report(steamCMDDependenciesOnlySteps, steamCMDDependenciesOnlySteps, "32 位运行库已补装，SteamCMD 已就绪")
		return steamCMDSetupActionDependencies, nil
	}

	action := steamCMDSetupActionInstall
	if launcherExists {
		action = steamCMDSetupActionRepair
	}
	if hooks.dependenciesRequired {
		if err := hooks.installDependencies(func(step, total int, stepName string) {
			report(step, steamCMDSetupSteps, stepName)
		}); err != nil {
			return action, err
		}
	} else {
		report(steamCMDDependencyStepCount, steamCMDSetupSteps, "当前系统不需要 32 位 Linux 依赖")
	}

	report(steamCMDSetupSteps-1, steamCMDSetupSteps, "下载并初始化 SteamCMD")
	if err := hooks.installSteamCMD(); err != nil {
		return action, err
	}

	if _, ready, _, _, stateMessage := getSteamCMDState(); !ready {
		return action, fmt.Errorf("SteamCMD 初始化后仍未就绪: %s", stateMessage)
	}

	report(steamCMDSetupSteps, steamCMDSetupSteps, "SteamCMD 和 Workshop 组件已准备完成")
	return action, nil
}

// steamCMDSetupCompletedMessage is the panel log line of a finished one-click
// setup, saying what it did.
func steamCMDSetupCompletedMessage(action string) string {
	switch action {
	case steamCMDSetupActionNone:
		return "SteamCMD 已就绪，无需准备"
	case steamCMDSetupActionDependencies:
		return "SteamCMD 32 位运行库补装完成（SteamCMD 已就绪，未重新下载）"
	case steamCMDSetupActionRepair:
		return "SteamCMD 修复完成"
	default:
		return "SteamCMD 安装完成"
	}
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
		report(steamCMDDependencyStepCount, steamCMDDependencyStepCount, "32 位运行库已安装")
		return nil
	}

	if err := runSteamCMDDependencySteps(report); err != nil {
		return err
	}

	if !steamCMDDependenciesInstalled() {
		return fmt.Errorf("32 位运行库安装后仍未检测到 lib32gcc-s1 和 lib32stdc++6")
	}
	return nil
}

// The steps that install the 32-bit runtime libraries (the commands of
// steamCMDDependencyCommands, run as root).
const (
	steamCMDUpdateStep          = "更新软件包列表"
	steamCMDInstallStep         = "安装 SteamCMD 32 位运行库"
	steamCMDDependencyStepCount = 2
)

// runSteamCMDDependencySteps installs lib32gcc-s1 and lib32stdc++6. Up to
// v1.5.6 it ran "dpkg --add-architecture i386" first, which they do not need:
// they and libc6-i386, which they depend on, are Architecture: amd64 packages
// of the 64-bit system with their libraries in /usr/lib32 (only the steamcmd
// package of Ubuntu multiverse and Debian non-free is an i386 package), and
// tr.sh --steamcmd-deps has always installed them without it. The i386
// architecture only made apt fetch the i386 index files of every source,
// which an amd64-only mirror answers with 404 Not Found. A server set up by
// v1.5.6 keeps the architecture; refreshSteamCMDPackageLists does not stop
// at those index files, but they keep apt from refreshing the archive
// (steamCMDI386ArchitectureHint).
func runSteamCMDDependencySteps(report func(step, total int, stepName string)) error {
	report(1, steamCMDDependencyStepCount, steamCMDUpdateStep)
	installHint, err := refreshSteamCMDPackageLists(func(stepName string) {
		report(1, steamCMDDependencyStepCount, stepName)
	})
	if err != nil {
		return err
	}

	report(2, steamCMDDependencyStepCount, steamCMDInstallStep)
	if output, err := runSteamCMDCommandWithRetry(steamCMDInstallStep, "apt-get", "install", "-y", "lib32gcc-s1", "lib32stdc++6"); err != nil {
		return &steamCMDPackageCommandError{stepName: steamCMDInstallStep, err: err, output: output, hint: installHint}
	}
	return nil
}

// steamCMDArchiveStaleNote says on the page that the update went on although
// a suite of the distribution's archive was not refreshed.
const steamCMDArchiveStaleNote = "系统自带的软件源这次没有更新成功，沿用已有的软件包列表继续"

// steamCMDI386ArchitectureHint follows a failure of a binary-i386 index of the
// distribution's archive (mentionsDistroArchiveAptI386Index). apt fetches it
// only where the i386 architecture was added, as the SteamCMD setup of v1.5.6
// did; an amd64-only mirror whose Release file still lists i386 answers 404
// Not Found, and apt then keeps the old lists of the whole suite on every
// update.
const steamCMDI386ArchitectureHint = "i386 索引下载失败时 apt 不会更新整个套件；面板已不再需要 i386 架构，服务器上没有其他软件使用 i386 时，执行 sudo dpkg --remove-architecture i386 后系统软件源即可重新更新"

// refreshSteamCMDPackageLists runs apt-get update for the 32-bit runtime
// libraries, once and in apt's default mode like the "apt-get update -y" of
// v1.5.6, and decides from its result. lib32gcc-s1 and lib32stdc++6 come only
// from the distribution's own archive:
//   - An update that fails with an error line naming a file of the archive
//     that the install needs (mentionsDistroArchiveAptSource: 404 Not Found,
//     no Release file, not signed, hash sum mismatch of the suite's InRelease
//     or Release file or of the amd64 package index of main), or with error
//     lines that name no source, stops the setup.
//   - Any other failure goes on to the install; up to v1.5.6 a failed update
//     stopped the setup. That is a source other than the archive (a
//     third-party repository answering 404 Not Found, one without a Release
//     file or not signed), a source that apt only warns about (in apt's
//     default mode a connection timeout or a DNS failure is a warning and apt
//     exits 0, as in v1.5.6), and another file of an archive suite (the i386
//     index of an amd64-only mirror, a translation).
//
// A suite of the archive that failed in any way is not refreshed: apt keeps
// the lists it already had of the whole suite (see
// mentionsDistroArchiveAptSuite), and the install goes on with them. The
// panel log and the page say so for those suites (the archive group), and
// call only the other sources unrelated to the 32-bit libraries.
//
// There is no strict update first as in refreshDotNetPackageLists: with
// APT::Update::Error-Mode=any a transient failure of the archive would stop a
// setup that v1.5.6 completed, and apt would wait out each connection timeout
// twice. The returned installHint lists the sources that failed for a failed
// install. report replaces the step name shown on the page.
func refreshSteamCMDPackageLists(report func(stepName string)) (installHint string, err error) {
	output, err := runSteamCMDCommandWithRetry(steamCMDUpdateStep, append([]string{"apt-get"}, aptUpdateLenientArgs...)...)
	codename := steamCMDDistroCodename()
	fetchWarnings := aptUpdateFetchWarningLines(output)
	var failures []string
	if err != nil {
		failures = aptUpdateSourceFailureLines(output)
		if len(failures) == 0 || mentionsDistroArchiveAptSource(failures, codename) {
			return "", &steamCMDPackageCommandError{stepName: steamCMDUpdateStep, err: err, output: output,
				hint: steamCMDAptUpdateFailureHint(output, codename, failures, fetchWarnings)}
		}
	}
	failed := append(failures, fetchWarnings...)
	if len(failed) == 0 {
		return "", nil
	}

	var archive, unrelated []string
	for _, line := range failed {
		if mentionsDistroArchiveAptSuite([]string{line}, codename) {
			archive = append(archive, line)
		} else {
			unrelated = append(unrelated, line)
		}
	}
	i386 := mentionsDistroArchiveAptI386Index(archive, codename)
	var notes []string
	if len(archive) > 0 {
		message := fmt.Sprintf("[WARN] [SteamCMD] %s：系统自带的 Ubuntu/Debian 软件源或其镜像这次没有更新成功，沿用已有的软件包列表继续安装：%s", steamCMDUpdateStep, strings.Join(archive, "；"))
		if i386 {
			message += "。" + steamCMDI386ArchitectureHint
		}
		log.Print(message)
		notes = append(notes, steamCMDArchiveStaleNote)
	}
	if len(unrelated) > 0 {
		log.Printf("[WARN] [SteamCMD] %s：以下与 SteamCMD 32 位运行库无关的软件源更新失败，已忽略并继续：%s", steamCMDUpdateStep, strings.Join(unrelated, "；"))
		notes = append(notes, "部分与 32 位运行库无关的软件源更新失败，已忽略并继续")
	}
	report(steamCMDUpdateStep + "：" + strings.Join(notes, "；") + "（软件源见面板日志）")
	return steamCMDInstallFailureHint(archive, unrelated, i386), nil
}

// steamCMDInstallFailureHint lists, for a failed install, the suites of the
// distribution's archive whose old lists the install used (archive, with
// steamCMDI386ArchitectureHint when i386) and the other sources that failed
// (unrelated).
func steamCMDInstallFailureHint(archive, unrelated []string, i386 bool) string {
	if len(archive) == 0 {
		return aptUpdateWarningHint(strings.Join(unrelated, "；"))
	}
	hint := "（更新软件包列表时系统自带的软件源没有更新成功，安装沿用了已有的软件包列表：" + strings.Join(archive, "；")
	if i386 {
		hint += "。" + steamCMDI386ArchitectureHint
	}
	if len(unrelated) > 0 {
		hint += "。另外以下软件源无法更新，已忽略：" + strings.Join(unrelated, "；")
	}
	return hint + "）"
}

// steamCMDAptUpdateFailureHint says why refreshSteamCMDPackageLists stopped
// at the failed update with output. failures are its error lines that name a
// source; when there are any, some name a file of the distribution's archive
// that the install needs, and only those are listed as the cause.
// fetchWarnings are the sources apt only warned about.
func steamCMDAptUpdateFailureHint(output, codename string, failures, fetchWarnings []string) string {
	if len(failures) > 0 {
		var archive, others []string
		for _, line := range failures {
			if mentionsDistroArchiveAptSource([]string{line}, codename) {
				archive = append(archive, line)
			} else {
				others = append(others, line)
			}
		}
		others = append(others, fetchWarnings...)
		hint := "（系统自带的 Ubuntu/Debian 软件源或其镜像无法更新，32 位运行库要从这里安装，请确认服务器能访问它后重试。无法更新的软件源：" +
			strings.Join(archive, "；")
		if len(others) > 0 {
			hint += "。另外以下软件源也没有更新成功：" + strings.Join(others, "；")
		}
		return hint + "）"
	}
	if strings.TrimSpace(output) == "" {
		// apt-get did not run, the error says why.
		return ""
	}
	hint := "（apt 没有指明是哪个软件源出错，请按 apt 输出中的 E: 行修复后重试"
	if len(fetchWarnings) > 0 {
		hint += "；另外以下软件源这次也没有更新成功：" + strings.Join(fetchWarnings, "；")
	}
	return hint + "）"
}

// steamCMDDistroCodename returns the codename of the running release (noble,
// bookworm) from /etc/os-release, "" when it does not say; replaceable in
// tests.
var steamCMDDistroCodename = func() string {
	info, _ := detectLinuxDistroInfo()
	return info.VersionCodename
}

// distroArchiveAptPaths are the first path segment of the Ubuntu and Debian
// archives (security archive and ports included) and of their mirrors.
var distroArchiveAptPaths = []string{"ubuntu", "ubuntu-ports", "debian", "debian-security"}

// distroArchiveAptPockets follow the codename in the suites that lib32gcc-s1,
// lib32stdc++6 and libc6-i386 are installed from.
var distroArchiveAptPockets = []string{"", "-updates", "-security"}

// distroArchiveAptComponent is the component of the archive that lib32gcc-s1,
// lib32stdc++6 and libc6-i386 are in, on Ubuntu and on Debian.
const distroArchiveAptComponent = "main"

// distroArchiveAptReleaseFiles are the files of a whole suite (lower case, as
// the archive's files are compared): when they fail, apt has no index of the
// suite at all.
var distroArchiveAptReleaseFiles = []string{"inrelease", "release", "release.gpg"}

// distroArchiveAptIndexes are the index directories of the main component
// that the install reads. lib32gcc-s1, lib32stdc++6 and libc6-i386 are
// Architecture: amd64 packages (the 64-bit system's packages of the 32-bit
// libraries, installed to /usr/lib32), listed in binary-amd64; binary-all
// lists the Architecture: all packages of the component. apt-get install does
// not read the other index files of main: binary-i386 (fetched only because
// the i386 architecture was added, as the SteamCMD setup of v1.5.6 did, and
// missing from amd64-only mirrors), the translations (i18n), the AppStream
// (dep11) and command-not-found (cnf) metadata, the Contents files and the
// source index. apt still fetches each of them that the suite's Release file
// lists, and when one fails it keeps the old lists of the whole suite (see
// mentionsDistroArchiveAptSuite).
var distroArchiveAptIndexes = []string{"binary-amd64", "binary-all"}

// aptMessagePunctuation may follow a URL or a suite in an apt message.
const aptMessagePunctuation = "/.,;:：)）"

// mentionsDistroArchiveAptSource reports whether one of lines names a file of
// the distribution's own archive that the install of lib32gcc-s1 and
// lib32stdc++6 needs: a failure of such a file stops the setup. They come
// only from there (Ubuntu main, Debian main); no third-party repository
// provides them.
//
// The archive is recognized by its layout (see distroArchiveAptFile). Of a
// suite of the archive, a failure of the whole suite counts (its InRelease or
// Release file, ".../dists/noble/InRelease", "'http://archive.ubuntu.com/ubuntu
// noble Release'"), and one of the main component's index files in
// distroArchiveAptIndexes (".../dists/noble-updates/main/binary-amd64/Packages",
// "http://archive.ubuntu.com/ubuntu noble/main amd64 Packages" in apt's Err:
// lines): the mirror then cannot serve what the install needs. A failure of
// any other file of the suite does not stop the setup: one of another
// component (".../dists/noble/universe/binary-amd64/Packages"), and one of
// main that the install does not read (".../dists/noble/main/binary-i386/Packages"
// of an amd64-only mirror whose Release file still lists i386, main/i18n,
// main/dep11, main/cnf, main/source, Contents files). apt does not skip such
// a file, though: it keeps the old lists of the whole suite
// (mentionsDistroArchiveAptSuite), so the install goes on with those, as
// after a transient failure of the archive.
func mentionsDistroArchiveAptSource(lines []string, codename string) bool {
	return mentionsDistroArchiveAptFile(lines, codename, distroArchiveAptSuiteFileNeeded)
}

// mentionsDistroArchiveAptSuite reports whether one of lines names any file of
// a suite of the distribution's own archive (see distroArchiveAptFile). When
// any file that the suite's InRelease or Release file lists cannot be
// fetched, apt cancels the update of the whole suite (pkgAcqIndex::Failed
// aborts the transaction of the suite's InRelease unless the file is optional
// and not listed): it keeps the old lists of the suite, the amd64 index of
// main included, or has none if it never fetched them. Such a failure that
// does not stop the setup (mentionsDistroArchiveAptSource) still means that
// the archive was not refreshed, not that an unrelated source failed.
func mentionsDistroArchiveAptSuite(lines []string, codename string) bool {
	return mentionsDistroArchiveAptFile(lines, codename, func([]string) bool { return true })
}

// mentionsDistroArchiveAptI386Index reports whether one of lines names a
// binary-i386 index of a suite of the distribution's own archive
// (".../dists/noble-updates/main/binary-i386/Packages", "noble/main i386
// Packages"), see steamCMDI386ArchitectureHint.
func mentionsDistroArchiveAptI386Index(lines []string, codename string) bool {
	return mentionsDistroArchiveAptFile(lines, codename, func(parts []string) bool {
		return len(parts) >= 2 && parts[1] == "binary-i386"
	})
}

// mentionsDistroArchiveAptFile reports whether one of lines names a file of a
// suite of the distribution's archive for codename (distroArchiveAptFile)
// whose path after dists/<suite>/ matches.
func mentionsDistroArchiveAptFile(lines []string, codename string, matches func(parts []string) bool) bool {
	codename = strings.ToLower(codename)
	for _, line := range lines {
		fields := strings.FieldsFunc(strings.ToLower(line), isAptMessageURLSeparator)
		for index, field := range fields {
			if parts, ok := distroArchiveAptFile(field, fields[index+1:], codename); ok && matches(parts) {
				return true
			}
		}
	}
	return false
}

// isAptMessageURLSeparator ends a URL in an apt message: at a space, or at the
// quotes of "The repository 'URL suite Release' ..." (curly quotes in
// translated messages).
func isAptMessageURLSeparator(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("'\"‘’“”", r)
}

// distroArchiveAptFile reports whether field of an apt message (lower case),
// followed by the fields after, is a URL of a suite of the distribution's
// archive for codename, and returns the path of the file below
// dists/<suite>/ as parts (none for the suite itself).
//
// The archive is recognized by its layout: the path of the URL starts with
// ubuntu, ubuntu-ports, debian or debian-security, and the suite is the
// running release (codename, see steamCMDDistroCodename) or its -updates or
// -security suite. That is the layout of the archive itself
// (http://archive.ubuntu.com/ubuntu, http://security.ubuntu.com/ubuntu,
// http://deb.debian.org/debian, http://security.debian.org/debian-security)
// and of the cloud and campus mirrors servers are set up with
// (http://mirrors.tencentyun.com/ubuntu, https://mirrors.aliyun.com/debian).
// -updates and -security count because libc6-i386, which lib32gcc-s1 depends
// on, must have the version of the installed libc6, which usually comes from
// there; -backports and -proposed do not provide any of these packages.
// Third-party repositories put the distribution's name deeper in the path
// (https://download.docker.com/linux/ubuntu,
// https://ppa.launchpadcontent.net/dotnet/backports/ubuntu,
// https://packages.microsoft.com/ubuntu/24.04/prod) or use suites of their
// own ("http://trqa-nonexistent.invalid/ubuntu stable").
//
// The suite and the file are either in the URL
// (".../ubuntu/dists/noble-updates/InRelease",
// ".../dists/noble-updates/main/binary-amd64/Packages") or in the fields after
// it, as in "http://archive.ubuntu.com/ubuntu noble-updates Release" and
// "http://archive.ubuntu.com/ubuntu noble-updates/main amd64 Packages"; apt's
// description of a Packages index becomes main/binary-amd64, any other index
// file of a component (Translation-en, c-n-f Metadata) a second part that
// names no index directory.
//
// The layout is all there is to go by, so it errs both ways. A mirror below a
// longer path (http://mirror.example/pub/ubuntu) is not recognized: its
// failure is ignored like that of a third-party source, and a failed install
// still lists it (steamCMDInstallFailureHint). A third-party repository with
// the archive's layout and suites (https://apt.kitware.com/ubuntu noble main,
// http://archive.canonical.com/ubuntu noble partner) counts as the archive:
// a persistent failure of the whole suite stops the setup, and the error
// names it; a failure of its other files is reported as the archive's.
// Without a codename every suite of the archive layout counts.
func distroArchiveAptFile(field string, after []string, codename string) (parts []string, ok bool) {
	_, rest, ok := strings.Cut(field, "://")
	if !ok {
		return nil, false
	}
	_, path, ok := strings.Cut(rest, "/")
	if !ok {
		return nil, false
	}
	segments := strings.Split(strings.Trim(path, aptMessagePunctuation), "/")
	if !slices.Contains(distroArchiveAptPaths, segments[0]) {
		return nil, false
	}
	var suite string
	switch {
	case len(segments) == 1:
		// The suite follows the URL, the whole suite ("noble Release") or
		// an index file of a component ("noble/main amd64 Packages").
		var description string
		if len(after) > 0 {
			description = strings.Trim(after[0], aptMessagePunctuation)
		}
		var component string
		var indexFile bool
		suite, component, indexFile = strings.Cut(description, "/")
		if indexFile {
			parts = []string{component, aptIndexDirectory(after[1:])}
		}
	case len(segments) >= 3 && segments[1] == "dists":
		suite, parts = segments[2], segments[3:]
	default:
		return nil, false
	}
	if codename == "" {
		return parts, true
	}
	for _, pocket := range distroArchiveAptPockets {
		if suite == codename+pocket {
			return parts, true
		}
	}
	return nil, false
}

// aptIndexDirectory returns the index directory of the file that apt
// describes with words after "suite/component" in its Err: lines:
// binary-amd64 for "amd64 Packages", binary-i386 for "i386 Packages", and ""
// for any other file ("Translation-en", "amd64 c-n-f Metadata", "Sources").
func aptIndexDirectory(words []string) string {
	if len(words) >= 2 && strings.Trim(words[1], aptMessagePunctuation) == "packages" {
		return "binary-" + words[0]
	}
	return ""
}

// distroArchiveAptSuiteFileNeeded reports whether the install needs the file
// of a suite whose path after dists/<suite>/ is parts: the suite itself, its
// InRelease or Release file, or an index of main in distroArchiveAptIndexes
// (main/binary-amd64/Packages.xz, main/binary-amd64/by-hash/SHA256/...).
func distroArchiveAptSuiteFileNeeded(parts []string) bool {
	switch len(parts) {
	case 0:
		return true
	case 1:
		return slices.Contains(distroArchiveAptReleaseFiles, parts[0])
	}
	return parts[0] == distroArchiveAptComponent && slices.Contains(distroArchiveAptIndexes, parts[1])
}

// steamCMDPackageCommandError is a failed package command. Its message holds
// the command's output for the setup status; runSteamCMDCommandWithRetry has
// already written that output to the panel log. hint, when set, says which
// package sources failed.
type steamCMDPackageCommandError struct {
	stepName string
	err      error
	output   string
	hint     string
}

func (e *steamCMDPackageCommandError) Error() string {
	return fmt.Sprintf("%s 失败: %v%s%s", e.stepName, e.err, e.hint, formatSteamCMDCommandOutput(e.output))
}

func (e *steamCMDPackageCommandError) Unwrap() error {
	return e.err
}

// steamCMDSetupFailureLogMessage is the panel log line of a failed one-click
// setup. The output of a failed package command is in the log line just
// before it, so it is not written a second time.
func steamCMDSetupFailureLogMessage(err error) string {
	var commandErr *steamCMDPackageCommandError
	if errors.As(err, &commandErr) && formatSteamCMDCommandOutput(commandErr.output) != "" {
		return fmt.Sprintf("SteamCMD 准备失败: %s 失败: %v%s（命令输出见上方 [SteamCMD] 日志）", commandErr.stepName, commandErr.err, commandErr.hint)
	}
	return fmt.Sprintf("SteamCMD 准备失败: %v", err)
}

// steamCMDPackageCommandRetryDelay is how long a package command waits for
// another apt/dpkg run to release its lock; replaceable in tests.
var steamCMDPackageCommandRetryDelay = 5 * time.Second

// runSteamCMDPackageCommand runs one package command and returns its
// combined output; replaceable in tests, which must not run dpkg or apt-get.
var runSteamCMDPackageCommand = func(args []string) (string, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), steamCMDPackageCommandEnv(args)...)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func steamCMDPackageCommandEnv(args []string) []string {
	if args[0] == "apt-get" {
		return []string{"DEBIAN_FRONTEND=noninteractive"}
	}
	return nil
}

// runSteamCMDCommandWithRetry runs a package command, retrying while another
// apt/dpkg run holds the lock. The panel log records each command it runs
// and how it ended: they change the system, and the setup's own status only
// keeps the last error.
func runSteamCMDCommandWithRetry(stepName string, args ...string) (string, error) {
	const maxRetries = 24
	retryDelay := steamCMDPackageCommandRetryDelay
	commandLine := strings.Join(append(steamCMDPackageCommandEnv(args), args...), " ")
	log.Printf("[SteamCMD] %s：执行 %s", stepName, commandLine)

	var lastOutput string
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		lastOutput, lastErr = runSteamCMDPackageCommand(args)
		if lastErr == nil {
			log.Printf("[SteamCMD] %s：完成（%s）", stepName, commandLine)
			return lastOutput, nil
		}
		if !isPackageManagerLockError(lastOutput) || attempt == maxRetries {
			break
		}
		log.Printf("[SteamCMD] %s 遇到 apt/dpkg 锁，%d 秒后重试（%d/%d）", stepName, int(retryDelay.Seconds()), attempt, maxRetries)
		time.Sleep(retryDelay)
	}
	log.Printf("[SteamCMD] %s：失败（%s）: %v%s", stepName, commandLine, lastErr, formatSteamCMDCommandOutput(lastOutput))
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
