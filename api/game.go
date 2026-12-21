package api

import (
	"archive/tar"
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/storage"
	"terraria-panel/utils"
	"time"
)

type TShockReleaseInfo struct {
	Version         string
	TerrariaVersion string
	DownloadURL     string
	PublishedAt     string
	Prerelease      bool
	RuntimeMajor    string
	DisplayName     string
}

type LinuxDistroInfo struct {
	ID              string
	VersionID       string
	VersionCodename string
}

type GamePackageSpec struct {
	GameType      string
	DownloadURL   string
	TargetDir     string
	LatestVersion string
	VersionCode   string
	UpdateChannel string
	RuntimeMajor  string
}

type VanillaVersionOption struct {
	Code        string `json:"code"`
	Version     string `json:"version"`
	DownloadURL string `json:"downloadUrl"`
	Recommended bool   `json:"recommended"`
}

type TModLoaderReleaseInfo struct {
	Code            string `json:"code"`
	Version         string `json:"version"`
	TagName         string `json:"tagName"`
	TerrariaVersion string `json:"terrariaVersion"`
	DownloadURL     string `json:"downloadUrl"`
	PublishedAt     string `json:"publishedAt"`
	Prerelease      bool   `json:"prerelease"`
	Recommended     bool   `json:"recommended"`
}

type DotNetRuntimeHealth struct {
	Healthy          bool   `json:"healthy"`
	NeedsRepair      bool   `json:"needsRepair"`
	IssueType        string `json:"issueType"`
	Message          string `json:"message"`
	RuntimeVersion   string `json:"runtimeVersion"`
	DetectedDotnet   string `json:"detectedDotnet"`
	DetectedRoot     string `json:"detectedRoot"`
	Runtimes         string `json:"runtimes"`
	RepairSuggestion string `json:"repairSuggestion"`
}

type ActiveGameTask struct {
	GameType  string `json:"gameType"`
	Action    string `json:"action"`
	Progress  int    `json:"progress"`
	Message   string `json:"message"`
	StartedAt string `json:"startedAt"`
	UpdatedAt string `json:"updatedAt"`
}

var numericVersionRegexp = regexp.MustCompile(`\d+`)
var tModLoaderReleaseCacheTTL = 30 * time.Minute

var tModLoaderReleaseCache = struct {
	sync.RWMutex
	options   []TModLoaderReleaseInfo
	fetchedAt time.Time
}{}

var activeGameTasks = struct {
	sync.RWMutex
	tasks map[string]ActiveGameTask
}{
	tasks: make(map[string]ActiveGameTask),
}

func setActiveGameTask(gameType, action, message string, progress int) {
	now := time.Now().Format(time.RFC3339)

	activeGameTasks.Lock()
	defer activeGameTasks.Unlock()

	task, exists := activeGameTasks.tasks[gameType]
	if !exists {
		task = ActiveGameTask{
			GameType:  gameType,
			Action:    action,
			StartedAt: now,
		}
	}

	task.Action = action
	task.Message = message
	task.Progress = progress
	task.UpdatedAt = now
	if task.StartedAt == "" {
		task.StartedAt = now
	}

	activeGameTasks.tasks[gameType] = task
}

func extractTModLoaderTerrariaVersion(name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}
	matches := regexp.MustCompile(`\d+\.\d+\.\d+`).FindAllString(name, -1)
	if len(matches) > 0 {
		return matches[0]
	}
	return ""
}

func clearActiveGameTask(gameType string) {
	activeGameTasks.Lock()
	defer activeGameTasks.Unlock()
	delete(activeGameTasks.tasks, gameType)
}

func getActiveGameTasksSnapshot() map[string]ActiveGameTask {
	activeGameTasks.RLock()
	defer activeGameTasks.RUnlock()

	snapshot := make(map[string]ActiveGameTask, len(activeGameTasks.tasks))
	for key, task := range activeGameTasks.tasks {
		snapshot[key] = task
	}
	return snapshot
}

func normalizeActiveGameTaskType(gameType string) string {
	if gameType == "tshock" {
		return "tshock5"
	}
	return gameType
}

func mapActiveGameTaskStatus(action string) string {
	switch action {
	case "update":
		return "updating"
	case "repair":
		return "repairing"
	default:
		return "installing"
	}
}

func selectActiveGameTask(snapshot map[string]ActiveGameTask, requestedGameType string) (ActiveGameTask, bool) {
	if requestedGameType != "" {
		task, ok := snapshot[requestedGameType]
		return task, ok
	}

	for _, gameType := range []string{"vanilla", "tmodloader", "tshock5", "tshock6"} {
		if task, ok := snapshot[gameType]; ok {
			return task, true
		}
	}

	for _, task := range snapshot {
		return task, true
	}

	return ActiveGameTask{}, false
}

func buildInstallProgressPayload(snapshot map[string]ActiveGameTask, requestedGameType string) gin.H {
	task, ok := selectActiveGameTask(snapshot, requestedGameType)
	if !ok {
		return gin.H{
			"active":      false,
			"gameType":    requestedGameType,
			"action":      "",
			"status":      "idle",
			"progress":    0,
			"message":     "当前没有进行中的游戏安装任务",
			"startedAt":   "",
			"updatedAt":   "",
			"activeCount": len(snapshot),
			"activeTasks": snapshot,
		}
	}

	return gin.H{
		"active":      true,
		"gameType":    task.GameType,
		"action":      task.Action,
		"status":      mapActiveGameTaskStatus(task.Action),
		"progress":    task.Progress,
		"message":     task.Message,
		"startedAt":   task.StartedAt,
		"updatedAt":   task.UpdatedAt,
		"activeCount": len(snapshot),
		"activeTasks": snapshot,
	}
}

func getBlockingGameTaskMessage(requestedGameType string) string {
	activeGameTasks.RLock()
	defer activeGameTasks.RUnlock()

	for _, task := range activeGameTasks.tasks {
		if task.GameType == requestedGameType {
			actionText := mapGameTaskActionText(task.Action)
			return fmt.Sprintf("%s 当前正在%s，请等待任务完成后再操作", requestedGameType, actionText)
		}
	}

	for _, task := range activeGameTasks.tasks {
		actionText := mapGameTaskActionText(task.Action)
		return fmt.Sprintf("%s 正在%s中，请等待当前任务完成后再继续", task.GameType, actionText)
	}

	return ""
}

func mapGameTaskActionText(action string) string {
	switch action {
	case "update":
		return "更新"
	case "repair":
		return "修复"
	default:
		return "安装"
	}
}

func CheckGameInstalled(c *gin.Context) {
	data := gin.H{}
	versions := gin.H{}
	// checkErrors names the server types whose installation could not be
	// determined, with the reason (a TShock whose .NET runtime check timed
	// out), so the room form does not call them "not installed".
	// checkErrorCodes gives each of them a stable code the room form shows a
	// localized explanation for (the reason text is Chinese only).
	checkErrors := gin.H{}
	checkErrorCodes := gin.H{}
	anyInstalled := false
	for _, serverType := range []string{"vanilla", "tmodloader", "tshock"} {
		installed, version, unknown := inspectRoomServerInstallation(serverType)
		data[serverType] = installed
		versions[serverType] = version
		if unknown != "" {
			checkErrors[serverType] = unknown
			checkErrorCodes[serverType] = roomServerCheckRuntimeTimeout
		}
		anyInstalled = anyInstalled || installed
	}
	data["anyInstalled"] = anyInstalled
	data["installedVersions"] = versions
	data["checkErrors"] = checkErrors
	data["checkErrorCodes"] = checkErrorCodes
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

// roomServerCheckRuntimeTimeout is the checkErrorCodes entry of a server type
// whose installation could not be determined because its runtime check timed
// out (inspectRoomServerInstallation's only "unknown" case: TShock's
// dotnet --list-runtimes did not answer in time).
const roomServerCheckRuntimeTimeout = "runtime-check-timeout"

// inspectRoomServerInstallation checks the package usable by a room and reads
// its local version metadata. The version can be unknown even if installed.
// unknown, when set, says why it could not be determined whether the package
// is usable (a TShock whose .NET runtime check timed out); installed is false
// then.
func inspectRoomServerInstallation(serverType string) (installed bool, version string, unknown string) {
	var markerPath string
	switch serverType {
	case "vanilla":
		if !checkVanillaInstalled() {
			return false, "", ""
		}
		markerPath = filepath.Join(config.ServersDir, "vanilla", ".installed_version")
	case "tmodloader":
		if !checkTModLoaderInstalled() {
			return false, "", ""
		}
		markerPath = filepath.Join(config.ServersDir, "tModLoader", ".installed_version")
	case "tshock":
		installation := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
		if installation.State == tshockStateRuntimeCheckTimedOut {
			return false, "", installation.Message
		}
		if !installation.Installed {
			return false, "", ""
		}
		version = trimReleaseVersion(installation.RawVersion)
		if normalizeTShockMajor(version) != installation.Version {
			version = installation.Version
		}
		return true, version, ""
	default:
		return false, "", ""
	}
	version, _ = readTrimmedFile(markerPath)
	return true, version, ""
}

func GetGameInstallInfo(c *gin.Context) {
	osType := runtime.GOOS
	vanillaVersions := vanillaCatalog.current(c.Request.Context())
	vanillaRecommended, _ := vanillaVersions.resolve("")
	tmodRecommended, _ := resolveTModLoaderReleaseOption("")
	tmodVersions := getTModLoaderReleaseOptions()
	tshock5Info := getLatestTShock5ReleaseInfo()
	tshock6Info := getLatestTShock6ReleaseInfo()
	activeTasks := getActiveGameTasksSnapshot()
	tshock5RuntimeHealth := assessDotNetRuntimeHealth("6.0")
	tshock6RuntimeHealth := assessDotNetRuntimeHealth("9.0")
	vanillaInstalled := checkVanillaInstalled()
	tmodInstalled := checkTModLoaderInstalled()
	tshockInstallation := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
	tshock5Installed := tshockInstallation.Installed && tshockInstallation.Version == "5"
	tshock6Installed := tshockInstallation.Installed && tshockInstallation.Version == "6"
	tshock5Installation := tshockInstallationForTarget(tshockInstallation, "5")
	tshock6Installation := tshockInstallationForTarget(tshockInstallation, "6")
	vanillaInstalledVersion, _ := getInstalledGameVersion("vanilla")
	tmodInstalledVersion, _ := getInstalledGameVersion("tmodloader")
	tshock5InstalledVersion, _ := getInstalledGameVersion("tshock5")
	tshock6InstalledVersion, _ := getInstalledGameVersion("tshock6")
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"os":          osType,
			"activeTasks": activeTasks,
			"vanilla": gin.H{
				"name":                   "Terraria 原版服务器",
				"version":                vanillaRecommended.Version,
				"path":                   filepath.Join(config.ServersDir, "vanilla"),
				"downloadUrl":            vanillaRecommended.DownloadURL,
				"size":                   "约 40 MB",
				"installed":              vanillaInstalled,
				"installedVersion":       vanillaInstalledVersion,
				"latestVersion":          vanillaRecommended.Version,
				"updateAvailable":        vanillaInstalled && isVanillaUpdateAvailable(vanillaInstalledVersion, vanillaRecommended.Version),
				"updateSupported":        true,
				"updateChannel":          "vanilla",
				"terrariaVersion":        vanillaRecommended.Version,
				"publishedAt":            "",
				"availableVersions":      vanillaVersions.versions,
				"versionCatalogSource":   vanillaVersions.source,
				"recommendedVersion":     vanillaRecommended.Version,
				"recommendedVersionCode": vanillaRecommended.Code,
			},
			"tmodloader": gin.H{
				"name":                   "tModLoader 服务器",
				"version":                tmodRecommended.Version,
				"path":                   filepath.Join(config.ServersDir, "tModLoader"),
				"downloadUrl":            tmodRecommended.DownloadURL,
				"size":                   "约 50 MB",
				"installed":              tmodInstalled,
				"installedVersion":       tmodInstalledVersion,
				"latestVersion":          tmodRecommended.Version,
				"updateAvailable":        tmodInstalled && isGameUpdateAvailable(tmodInstalledVersion, tmodRecommended.Version),
				"updateSupported":        true,
				"updateChannel":          "tmodloader",
				"requiresNet":            "8.0",
				"terrariaVersion":        tmodRecommended.TerrariaVersion,
				"publishedAt":            tmodRecommended.PublishedAt,
				"prerelease":             tmodRecommended.Prerelease,
				"availableVersions":      tmodVersions,
				"recommendedVersion":     tmodRecommended.Version,
				"recommendedVersionCode": tmodRecommended.TagName,
			},
			"tshock5": gin.H{
				"name":                 "TShock 5 稳定版",
				"version":              tshock5Info.Version,
				"path":                 filepath.Join(config.ServersDir, "tshock"),
				"downloadUrl":          tshock5Info.DownloadURL,
				"size":                 "约 24 MB",
				"installed":            tshock5Installed,
				"installedVersion":     tshock5InstalledVersion,
				"latestVersion":        tshock5Info.Version,
				"updateAvailable":      tshock5Installed && isGameUpdateAvailable(tshock5InstalledVersion, tshock5Info.Version),
				"updateSupported":      true,
				"updateChannel":        "tshock5",
				"requiresNet":          tshock5Info.RuntimeMajor,
				"releaseVersion":       tshock5Info.Version,
				"terrariaVersion":      tshock5Info.TerrariaVersion,
				"publishedAt":          tshock5Info.PublishedAt,
				"prerelease":           tshock5Info.Prerelease,
				"runtimeHealth":        tshock5RuntimeHealth,
				"installationState":    tshock5Installation.State,
				"detectionMessage":     tshock5Installation.Message,
				"detectedVersion":      tshock5Installation.Version,
				"installationComplete": tshock5Installation.Complete,
			},
			"tshock6": gin.H{
				"name":                 "TShock 6 新版稳定版",
				"version":              tshock6Info.Version,
				"path":                 filepath.Join(config.ServersDir, "tshock"),
				"downloadUrl":          tshock6Info.DownloadURL,
				"size":                 "约 25 MB",
				"installed":            tshock6Installed,
				"installedVersion":     tshock6InstalledVersion,
				"latestVersion":        tshock6Info.Version,
				"updateAvailable":      tshock6Installed && isGameUpdateAvailable(tshock6InstalledVersion, tshock6Info.Version),
				"updateSupported":      true,
				"updateChannel":        "tshock6",
				"requiresNet":          tshock6Info.RuntimeMajor,
				"releaseVersion":       tshock6Info.Version,
				"terrariaVersion":      tshock6Info.TerrariaVersion,
				"publishedAt":          tshock6Info.PublishedAt,
				"prerelease":           tshock6Info.Prerelease,
				"runtimeHealth":        tshock6RuntimeHealth,
				"installationState":    tshock6Installation.State,
				"detectionMessage":     tshock6Installation.Message,
				"detectedVersion":      tshock6Installation.Version,
				"installationComplete": tshock6Installation.Complete,
			},
		},
	})
}
func InstallGame(c *gin.Context) {
	var req struct {
		GameType    string `json:"gameType" binding:"required"`
		VersionCode string `json:"versionCode"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}
	validTypes := []string{"vanilla", "tmodloader", "tshock", "tshock5", "tshock6"}
	valid := false
	for _, t := range validTypes {
		if req.GameType == t {
			valid = true
			break
		}
	}
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "不支持的游戏类型",
		})
		return
	}
	if req.GameType == "tshock" {
		req.GameType = "tshock5"
	}
	var vanillaOption VanillaVersionOption
	if req.GameType == "vanilla" {
		var ok bool
		vanillaOption, ok = vanillaCatalog.current(c.Request.Context()).resolve(req.VersionCode)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"message": "无效的原版版本号",
			})
			return
		}
	}
	if req.GameType == "tmodloader" {
		if _, ok := resolveTModLoaderReleaseOption(req.VersionCode); !ok {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"message": "无效的 tModLoader 版本号",
			})
			return
		}
	}
	if blockingMessage := getBlockingGameTaskMessage(req.GameType); blockingMessage != "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": blockingMessage,
		})
		return
	}
	if req.GameType == "vanilla" && checkVanillaInstalled() {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "Terraria 原版服务器已安装",
		})
		return
	}
	if req.GameType == "tmodloader" && checkTModLoaderInstalled() {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "tModLoader 服务器已安装",
		})
		return
	}
	if req.GameType == "tshock5" || req.GameType == "tshock6" {
		installation := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
		target := tshockInstallationForTarget(installation, strings.TrimPrefix(req.GameType, "tshock"))
		if target.State == "conflict" {
			c.JSON(http.StatusOK, gin.H{"success": false, "message": target.Message})
			return
		}
		if installation.Installed {
			c.JSON(http.StatusOK, gin.H{"success": false, "message": "TShock 服务器已安装，请先卸载当前版本"})
			return
		}
		if installation.State == tshockStateRuntimeCheckTimedOut {
			// TShock may well be installed and working; installing over it
			// would also wait on the same stalled dotnet.
			c.JSON(http.StatusOK, gin.H{"success": false, "message": installation.Message})
			return
		}
		targetRuntime := "6.0"
		if req.GameType == "tshock6" {
			targetRuntime = "9.0"
		}
		health := assessDotNetRuntimeHealth(targetRuntime)
		if health.NeedsRepair {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": health.Message,
				"data": gin.H{
					"runtimeHealth": health,
				},
			})
			return
		}
	}
	fmt.Printf("\n========================================\n")
	fmt.Printf("[安装开始] 游戏类型: %s\n", req.GameType)
	if req.GameType == "vanilla" {
		fmt.Printf("[安装开始] 原版版本: %s\n", vanillaOption.Code)
	}
	if req.GameType == "tmodloader" {
		fmt.Printf("[安装开始] tModLoader 版本: %s\n", strings.TrimSpace(req.VersionCode))
	}
	fmt.Printf("时间: %s\n", time.Now().Format("2006-01-02 15:04:05"))
	fmt.Printf("========================================\n\n")
	setActiveGameTask(req.GameType, "install", "准备开始安装...", 0)
	go installGameServer(req.GameType, strings.TrimSpace(req.VersionCode), vanillaOption)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("开始安装 %s 服务器，请稍等...", req.GameType),
	})
}

func RepairGameRuntime(c *gin.Context) {
	var req struct {
		GameType        string `json:"gameType" binding:"required"`
		ContinueInstall bool   `json:"continueInstall"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}

	if req.GameType != "tshock5" && req.GameType != "tshock6" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "仅支持为 TShock 5 或 TShock 6 修复 .NET 环境",
		})
		return
	}

	if blockingMessage := getBlockingGameTaskMessage(req.GameType); blockingMessage != "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": blockingMessage,
		})
		return
	}

	if conflict := tshockInstallConflict(req.GameType); conflict != "" {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": conflict})
		return
	}
	setActiveGameTask(req.GameType, "repair", "准备修复 .NET 运行时环境...", 0)
	go repairGameRuntime(req.GameType, req.ContinueInstall)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "已开始修复 .NET 环境，请等待...",
	})
}

func UpdateGame(c *gin.Context) {
	startGameUpdate(c, updateGameServer)
}

func startGameUpdate(c *gin.Context, update func(string, bool, GamePackageSpec)) {
	var req struct {
		GameType     string  `json:"gameType" binding:"required"`
		CreateBackup bool    `json:"createBackup"`
		VersionCode  *string `json:"versionCode"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}

	validTypes := map[string]bool{
		"vanilla":    true,
		"tmodloader": true,
		"tshock5":    true,
		"tshock6":    true,
	}
	if !validTypes[req.GameType] {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "不支持的更新类型",
		})
		return
	}

	if installed, unknown := isGameInstalledForType(req.GameType); !installed {
		message := "该服务端尚未安装，无法更新"
		status := http.StatusBadRequest
		if unknown != "" {
			message, status = unknown, http.StatusServiceUnavailable
		}
		c.JSON(status, gin.H{
			"success": false,
			"message": message,
		})
		return
	}

	running, message := isGameTypeRunning(req.GameType)
	if running {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": message,
		})
		return
	}
	if blockingMessage := getBlockingGameTaskMessage(req.GameType); blockingMessage != "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": blockingMessage,
		})
		return
	}

	var spec GamePackageSpec
	if req.GameType == "vanilla" {
		var err error
		spec, err = resolveGamePackageSpec(c.Request.Context(), req.GameType)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
			return
		}
		if req.VersionCode != nil && strings.TrimSpace(*req.VersionCode) != spec.VersionCode {
			c.JSON(http.StatusConflict, gin.H{
				"success": false,
				"code":    "VANILLA_UPDATE_VERSION_CHANGED",
				"message": "原版推荐版本已更新，请刷新后重试",
			})
			return
		}
		installedVersion, _ := getInstalledGameVersion(req.GameType)
		if !isVanillaUpdateAvailable(installedVersion, spec.LatestVersion) {
			c.JSON(http.StatusConflict, gin.H{
				"success": false,
				"code":    "VANILLA_UPDATE_NOT_AVAILABLE",
				"message": vanillaUpdateNotAvailableMessage,
			})
			return
		}
	}

	fmt.Printf("\n========================================\n")
	fmt.Printf("[更新开始] 游戏类型: %s\n", req.GameType)
	fmt.Printf("[更新开始] 备份: %v\n", req.CreateBackup)
	fmt.Printf("时间: %s\n", time.Now().Format("2006-01-02 15:04:05"))
	fmt.Printf("========================================\n\n")

	setActiveGameTask(req.GameType, "update", "准备开始更新...", 0)
	go update(req.GameType, req.CreateBackup, spec)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("开始更新 %s 服务器，请稍等...", req.GameType),
	})
}
func GetInstallProgress(c *gin.Context) {
	requestedGameType := normalizeActiveGameTaskType(strings.TrimSpace(c.Query("gameType")))
	activeTasks := getActiveGameTasksSnapshot()

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    buildInstallProgressPayload(activeTasks, requestedGameType),
	})
}
func checkVanillaInstalled() bool {
	vanillaDir := filepath.Join(config.ServersDir, "vanilla")
	if serverPath, err := findVanillaServerBinary(vanillaDir); err == nil {
		fmt.Printf("[检测] Vanilla已安装，服务端程序: %s\n", serverPath)
		return true
	}
	fmt.Printf("[检测] Vanilla未安装\n")
	return false
}
func checkTModLoaderInstalled() bool {
	tmodDir := filepath.Join(config.ServersDir, "tModLoader")
	if info, err := os.Stat(tmodDir); err == nil && info.IsDir() {
		for _, name := range []string{"tModLoader.dll", "tModLoaderServer.exe"} {
			corePath := filepath.Join(tmodDir, name)
			if coreInfo, statErr := os.Stat(corePath); statErr == nil && !coreInfo.IsDir() && coreInfo.Size() > 0 {
				fmt.Printf("[检测] tModLoader已安装，核心文件: %s\n", corePath)
				return true
			}
		}
	}
	fmt.Printf("[检测] tModLoader未安装\n")
	return false
}
func checkTShockInstalled() bool {
	detection := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
	fmt.Printf("[检测] TShock 状态: %s (%s)\n", detection.State, detection.Message)
	return detection.Installed
}
func isTShock6() bool {
	detection := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
	return detection.Installed && detection.Version == "6"
}
func sendInstallProgress(gameType string, message string, progress int) {
	setActiveGameTask(gameType, "install", message, progress)
	status := map[string]interface{}{
		"type":     "install_progress",
		"gameType": gameType,
		"message":  message,
		"progress": progress,
	}
	jsonData, err := json.Marshal(status)
	if err == nil {
		BroadcastMessage(jsonData)
	}
	fmt.Printf("[%s] %s (%d%%)\n", gameType, message, progress)
}
func sendInstallError(gameType string, message string) {
	status := map[string]interface{}{
		"type":     "install_error",
		"gameType": gameType,
		"message":  message,
	}
	jsonData, err := json.Marshal(status)
	if err == nil {
		BroadcastMessage(jsonData)
	}
	clearActiveGameTask(gameType)
	fmt.Printf("[%s] 错误: %s\n", gameType, message)
}

func sendUpdateProgress(gameType string, message string, progress int) {
	setActiveGameTask(gameType, "update", message, progress)
	status := map[string]interface{}{
		"type":     "update_progress",
		"gameType": gameType,
		"message":  message,
		"progress": progress,
	}
	jsonData, err := json.Marshal(status)
	if err == nil {
		BroadcastMessage(jsonData)
	}
	fmt.Printf("[更新:%s] %s (%d%%)\n", gameType, message, progress)
}

func sendUpdateError(gameType string, message string) {
	status := map[string]interface{}{
		"type":     "update_error",
		"gameType": gameType,
		"message":  message,
	}
	jsonData, err := json.Marshal(status)
	if err == nil {
		BroadcastMessage(jsonData)
	}
	clearActiveGameTask(gameType)
	fmt.Printf("[更新:%s] 错误: %s\n", gameType, message)
}

func sendUpdateComplete(gameType string, message string) {
	status := map[string]interface{}{
		"type":     "update_complete",
		"gameType": gameType,
		"message":  message,
	}
	jsonData, err := json.Marshal(status)
	if err == nil {
		BroadcastMessage(jsonData)
	}
	clearActiveGameTask(gameType)
	fmt.Printf("[更新:%s] 完成: %s\n", gameType, message)
}

func sendRepairProgress(gameType string, message string, progress int) {
	setActiveGameTask(gameType, "repair", message, progress)
	status := map[string]interface{}{
		"type":     "runtime_repair_progress",
		"gameType": gameType,
		"message":  message,
		"progress": progress,
	}
	jsonData, err := json.Marshal(status)
	if err == nil {
		BroadcastMessage(jsonData)
	}
	fmt.Printf("[修复:%s] %s (%d%%)\n", gameType, message, progress)
}

func sendRepairError(gameType string, message string) {
	status := map[string]interface{}{
		"type":     "runtime_repair_error",
		"gameType": gameType,
		"message":  message,
	}
	jsonData, err := json.Marshal(status)
	if err == nil {
		BroadcastMessage(jsonData)
	}
	clearActiveGameTask(gameType)
	fmt.Printf("[修复:%s] 错误: %s\n", gameType, message)
}

func sendRepairComplete(gameType string, message string, continueInstall bool) {
	status := map[string]interface{}{
		"type":            "runtime_repair_complete",
		"gameType":        gameType,
		"message":         message,
		"continueInstall": continueInstall,
	}
	jsonData, err := json.Marshal(status)
	if err == nil {
		BroadcastMessage(jsonData)
	}
	if !continueInstall {
		clearActiveGameTask(gameType)
	}
	fmt.Printf("[修复:%s] 完成: %s\n", gameType, message)
}
func installGameServer(gameType string, selectedVersionCode string, vanillaOption VanillaVersionOption) {
	var downloadUrl string
	var targetDir string
	var resolvedVersion string
	var resolvedVersionCode string
	sendProgress := func(message string, progress int) {
		sendInstallProgress(gameType, message, progress)
	}
	sendError := func(message string) {
		sendInstallError(gameType, message)
	}
	if gameType == "tshock5" || gameType == "tshock6" {
		if conflict := tshockInstallConflict(gameType); conflict != "" {
			sendError(conflict)
			return
		}
	}
	sendProgress("开始准备安装", 0)
	if gameType == "vanilla" {
		downloadUrl = vanillaOption.DownloadURL
		resolvedVersion = vanillaOption.Version
		resolvedVersionCode = vanillaOption.Code
		targetDir = filepath.Join(config.ServersDir, "vanilla")
		fmt.Printf("准备安装 Terraria 原版 %s (%s)\n", resolvedVersion, resolvedVersionCode)
	} else if gameType == "tmodloader" {
		release, ok := resolveTModLoaderReleaseOption(selectedVersionCode)
		if !ok {
			sendError("无效的 tModLoader 版本号")
			return
		}
		downloadUrl = release.DownloadURL
		resolvedVersion = release.Version
		fmt.Printf("准备安装 tModLoader %s (Terraria %s)\n", release.Version, release.TerrariaVersion)
		targetDir = filepath.Join(config.ServersDir, "tModLoader")
	} else if gameType == "tshock5" {
		release := getLatestTShock5ReleaseInfo()
		downloadUrl = release.DownloadURL
		resolvedVersion = release.Version
		fmt.Printf("准备安装 TShock %s (稳定版 - .NET %s)\n", release.Version, release.RuntimeMajor)
		targetDir = filepath.Join(config.ServersDir, "tshock")
	} else if gameType == "tshock6" {
		release := getLatestTShock6ReleaseInfo()
		downloadUrl = release.DownloadURL
		resolvedVersion = release.Version
		fmt.Printf("准备安装 TShock %s (新版稳定版 - .NET %s)\n", release.Version, release.RuntimeMajor)
		targetDir = filepath.Join(config.ServersDir, "tshock")
	} else {
		fmt.Printf("不支持的游戏类型: %s\n", gameType)
		return
	}
	if gameType == "tshock5" || gameType == "tshock6" {
		if err := installTShockServerAtomically(gameType, downloadUrl, resolvedVersion, targetDir, sendProgress); err != nil {
			sendError(err.Error())
			return
		}
		sendProgress("安装完成", 100)
		fmt.Printf("%s 安装完成\n", gameType)
		completeMsg := map[string]interface{}{
			"type":     "install_complete",
			"gameType": gameType,
			"message":  "安装成功完成",
		}
		if jsonData, err := json.Marshal(completeMsg); err == nil {
			BroadcastMessage(jsonData)
		}
		clearActiveGameTask(gameType)
		return
	}
	sendProgress("创建目录", 5)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		sendError(fmt.Sprintf("创建目录失败: %v", err))
		return
	}
	tempFile := filepath.Join(targetDir, "download.tmp")
	sendProgress("开始下载游戏文件", 10)
	fmt.Printf("[下载] URL: %s\n", downloadUrl)
	fmt.Printf("[下载] 临时文件: %s\n", tempFile)
	cfg := config.Load()
	downloadOpts := utils.GetDownloadConfig(cfg, downloadUrl, tempFile, func(percent int) {
		actualProgress := 10 + (percent * 50 / 100)
		msg := fmt.Sprintf("正在下载游戏文件... %d%%", percent)
		sendProgress(msg, actualProgress)
	})
	err := utils.DownloadWithRetry(downloadOpts)
	if err != nil {
		sendError(fmt.Sprintf("下载失败: %v", err))
		return
	}
	sendProgress("下载完成，检测文件格式", 60)
	file, err := os.Open(tempFile)
	if err != nil {
		sendError(fmt.Sprintf("打开文件失败: %v", err))
		return
	}
	header := make([]byte, 512)
	n, _ := file.Read(header)
	file.Close()
	isZip := false
	isTar := false
	if n >= 4 {
		isZip = header[0] == 0x50 && header[1] == 0x4B && header[2] == 0x03 && header[3] == 0x04
	}
	if n >= 262 {
		tarMagic := string(header[257:262])
		isTar = tarMagic == "ustar"
		fmt.Printf("[检测] TAR标记位置257-262: %q (期望: \"ustar\")\n", tarMagic)
	}
	if !isZip && !isTar {
		fmt.Println("[检测] 无法通过文件头识别，检查目录中的文件...")
		files, _ := os.ReadDir(targetDir)
		for _, f := range files {
			name := strings.ToLower(f.Name())
			fmt.Printf("[检测] 找到文件: %s\n", f.Name())
			if strings.HasSuffix(name, ".tar") {
				isTar = true
				fmt.Println("[检测] 根据文件名判断为TAR")
				break
			}
			if strings.HasSuffix(name, ".zip") {
				isZip = true
				fmt.Println("[检测] 根据文件名判断为ZIP")
				break
			}
		}
	}
	fmt.Printf("[检测] 读取字节数: %d\n", n)
	fmt.Printf("[检测] 文件头(hex): % X\n", header[:16])
	fmt.Printf("[检测] 文件头(ascii): %q\n", string(header[:16]))
	fmt.Printf("[检测] 最终判断 - ZIP: %v, TAR: %v\n", isZip, isTar)
	extractStart, extractDone, nestedExtract := 65, 80, 82
	if gameType == "tmodloader" && runtime.GOOS == "linux" {
		// The DLL used to detect installation becomes visible during extraction.
		// Require the runtime before creating it in the live directory.
		sendProgress("检查并安装 .NET 8.0 运行时", 90)
		if err := installDotNet8(gameType); err != nil {
			_ = os.Remove(tempFile)
			sendError(fmt.Sprintf(".NET 8.0 自动安装失败: %v", err))
			return
		}
		extractStart, extractDone, nestedExtract = 95, 96, 97
	}
	var downloadFile string
	if isZip {
		downloadFile = filepath.Join(targetDir, "download.zip")
		os.Rename(tempFile, downloadFile)
		fmt.Println("[格式] 检测为 ZIP 文件")
	} else if isTar {
		downloadFile = filepath.Join(targetDir, "download.tar")
		os.Rename(tempFile, downloadFile)
		fmt.Println("[格式] 检测为 TAR 文件")
	} else {
		downloadFile = filepath.Join(targetDir, "download.zip")
		os.Rename(tempFile, downloadFile)
		fmt.Println("[格式] 未知格式，尝试作为 ZIP 处理")
	}
	sendProgress("开始解压文件", extractStart)
	if isZip {
		fmt.Println("[解压] 使用 ZIP 解压")
		if err := unzipFile(downloadFile, targetDir); err != nil {
			sendError(fmt.Sprintf("ZIP解压失败: %v", err))
			return
		}
	} else if isTar {
		fmt.Println("[解压] 使用 TAR 解压")
		if err := extractTarFile(downloadFile, targetDir); err != nil {
			sendError(fmt.Sprintf("TAR解压失败: %v", err))
			return
		}
	} else {
		if err := unzipFile(downloadFile, targetDir); err != nil {
			fmt.Println("[解压] ZIP失败，尝试 TAR")
			if err2 := extractTarFile(downloadFile, targetDir); err2 != nil {
				sendError(fmt.Sprintf("解压失败，ZIP错误: %v, TAR错误: %v", err, err2))
				return
			}
		}
	}
	sendProgress("解压完成", extractDone)
	fmt.Println("[验证] 检查解压后的文件...")
	extractedFiles, err := os.ReadDir(targetDir)
	if err == nil {
		fmt.Printf("[验证] 目录中有 %d 个文件/目录\n", len(extractedFiles))
		var nestedArchive string
		for _, f := range extractedFiles {
			name := strings.ToLower(f.Name())
			fmt.Printf("[验证]   - %s (是目录: %v)\n", f.Name(), f.IsDir())
			if strings.HasPrefix(name, "download.") {
				continue
			}
			if strings.HasSuffix(name, ".tar") || strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".zip") {
				nestedArchive = filepath.Join(targetDir, f.Name())
				fmt.Printf("[验证] 发现嵌套压缩包: %s\n", f.Name())
				break
			}
		}
		if nestedArchive != "" {
			sendProgress("发现嵌套压缩包，继续解压", nestedExtract)
			fmt.Printf("[嵌套解压] 解压文件: %s\n", nestedArchive)
			if strings.HasSuffix(strings.ToLower(nestedArchive), ".tar") {
				if err := extractTarFile(nestedArchive, targetDir); err != nil {
					sendError(fmt.Sprintf("嵌套TAR解压失败: %v", err))
					return
				}
				fmt.Println("[嵌套解压] TAR解压完成")
			} else if strings.HasSuffix(strings.ToLower(nestedArchive), ".zip") {
				if err := unzipFile(nestedArchive, targetDir); err != nil {
					sendError(fmt.Sprintf("嵌套ZIP解压失败: %v", err))
					return
				}
				fmt.Println("[嵌套解压] ZIP解压完成")
			}
			os.Remove(nestedArchive)
			fmt.Println("[验证] 最终检查解压结果...")
			finalFiles, _ := os.ReadDir(targetDir)
			fmt.Printf("[验证] 最终有 %d 个文件/目录\n", len(finalFiles))
			for i, f := range finalFiles {
				if i < 15 && !strings.HasPrefix(strings.ToLower(f.Name()), "download.") {
					fmt.Printf("[验证]   - %s\n", f.Name())
				}
			}
		}
	}
	os.Remove(downloadFile)
	if gameType == "vanilla" {
		sendProgress("整理文件结构", 85)
		versionFolder := resolvedVersionCode
		linuxDir := filepath.Join(targetDir, versionFolder, "Linux")
		windowsDir := filepath.Join(targetDir, versionFolder, "Windows")
		sourceDir := ""
		if runtime.GOOS == "linux" {
			sourceDir = linuxDir
		} else {
			sourceDir = windowsDir
		}
		if _, err := os.Stat(sourceDir); err == nil {
			if err := moveFiles(sourceDir, targetDir); err != nil {
				sendError(fmt.Sprintf("整理原版服务端文件失败: %v", err))
				return
			}
			if err := os.RemoveAll(filepath.Join(targetDir, versionFolder)); err != nil {
				sendError(fmt.Sprintf("清理原版版本目录失败: %v", err))
				return
			}
		}
		terrariaServer, err := findVanillaServerBinary(targetDir)
		if err != nil {
			sendError(err.Error())
			return
		}
		if runtime.GOOS == "linux" {
			if err := os.Chmod(terrariaServer, 0755); err != nil {
				sendError(fmt.Sprintf("设置原版服务端执行权限失败: %v", err))
				return
			}
		}
		if err := writeInstalledVersionMarker(gameType, targetDir, resolvedVersion); err != nil {
			sendError(fmt.Sprintf("写入版本标记失败: %v", err))
			return
		}
	} else if gameType == "tmodloader" {
		if runtime.GOOS == "linux" {
			sendProgress("配置 tModLoader", 98)
			startScript := filepath.Join(targetDir, "start-tModLoaderServer.sh")
			os.Chmod(startScript, 0755)
		} else {
			sendProgress("配置 tModLoader", 90)
		}
		if err := writeInstalledVersionMarker(gameType, targetDir, resolvedVersion); err != nil {
			sendError(fmt.Sprintf("写入版本标记失败: %v", err))
			return
		}
	} else if gameType == "tshock5" || gameType == "tshock6" {
		sendProgress("配置 TShock", 90)
		if runtime.GOOS == "linux" {
			tshockServer := filepath.Join(targetDir, "TShock.Server")
			if _, err := os.Stat(tshockServer); err == nil {
				os.Chmod(tshockServer, 0755)
			}
			tshockDll := filepath.Join(targetDir, "TShock.Server.dll")
			if _, err := os.Stat(tshockDll); err == nil {
				os.Chmod(tshockDll, 0755)
			}
			if gameType == "tshock6" {
				sendProgress("检查并安装 .NET 9.0 运行时", 91)
				if err := installDotNet9(gameType); err != nil {
					fmt.Printf("[.NET安装] 自动安装 .NET 9.0 失败: %v\n", err)
					sendError(fmt.Sprintf(".NET 9.0 自动安装失败: %v", err))
					return
				}
				if resolvedVersion == "" {
					resolvedVersion = "6"
				}
				if err := writeInstalledVersionMarker(gameType, targetDir, resolvedVersion); err != nil {
					sendError(fmt.Sprintf("写入版本标记失败: %v", err))
					return
				}
				fmt.Printf("[版本标记] 已创建 TShock 6 版本标记文件\n")
			} else {
				sendProgress("检查并安装 .NET 6.0 运行时", 91)
				if err := installDotNet6(gameType); err != nil {
					fmt.Printf("[.NET安装] 自动安装 .NET 6.0 失败: %v\n", err)
					sendError(fmt.Sprintf(".NET 6.0 自动安装失败: %v", err))
					return
				}
				if resolvedVersion == "" {
					resolvedVersion = "5"
				}
				if err := writeInstalledVersionMarker(gameType, targetDir, resolvedVersion); err != nil {
					sendError(fmt.Sprintf("写入版本标记失败: %v", err))
					return
				}
				fmt.Printf("[版本标记] 已创建 TShock 5 版本标记文件\n")
			}
		}
	}
	sendProgress("安装完成", 100)
	fmt.Printf("%s 安装完成\n", gameType)
	completeMsg := map[string]interface{}{
		"type":     "install_complete",
		"gameType": gameType,
		"message":  "安装成功完成",
	}
	jsonData, err := json.Marshal(completeMsg)
	if err != nil {
		fmt.Printf("[WebSocket] JSON序列化失败: %v\n", err)
	} else {
		fmt.Printf("[WebSocket] 发送完成消息: %s\n", string(jsonData))
		BroadcastMessage(jsonData)
		fmt.Println("[WebSocket] 完成消息已广播")
	}
	clearActiveGameTask(gameType)
}

// tshockInstallHooks keeps the installation transaction testable without
// weakening the production path. The default wrapper below always supplies
// the real downloader, finalizer, validators, marker writers, and directory
// publisher. Disposable QA can replace individual stages to deterministically
// exercise incomplete packages and replacement failures.
type tshockInstallHooks struct {
	downloadAndExtract  func(string, string, string, func(string, int)) error
	finalizePrepared    func(string, string, string, string, func(string, int)) error
	validateStaged      func(string, string) error
	writeVersionMarker  func(string, string, string) error
	writeCompleteMarker func(string, string) error
	replaceDirectory    func(string, string) error
}

func installTShockServerAtomically(gameType, downloadURL, resolvedVersion, targetDir string, sendProgress func(string, int)) error {
	return installTShockServerAtomicallyWithHooks(gameType, downloadURL, resolvedVersion, targetDir, sendProgress, tshockInstallHooks{
		downloadAndExtract:  downloadAndExtractGamePackage,
		finalizePrepared:    finalizePreparedGameFiles,
		validateStaged:      validateStagedTShockInstallation,
		writeVersionMarker:  writeInstalledVersionMarker,
		writeCompleteMarker: writeTShockInstallCompleteMarker,
		replaceDirectory:    replaceTShockInstallationDirectory,
	})
}

func installTShockServerAtomicallyWithHooks(gameType, downloadURL, resolvedVersion, targetDir string, sendProgress func(string, int), hooks tshockInstallHooks) error {
	if gameType != "tshock5" && gameType != "tshock6" {
		return fmt.Errorf("无效的 TShock 安装类型: %s", gameType)
	}
	if hooks.downloadAndExtract == nil || hooks.finalizePrepared == nil || hooks.validateStaged == nil ||
		hooks.writeVersionMarker == nil || hooks.writeCompleteMarker == nil || hooks.replaceDirectory == nil {
		return fmt.Errorf("TShock 安装流程缺少必要的事务步骤")
	}
	if err := os.MkdirAll(filepath.Dir(targetDir), 0755); err != nil {
		return fmt.Errorf("创建 TShock 服务端目录失败: %w", err)
	}

	stageDir, err := createTShockStageDirectory(filepath.Dir(targetDir), ".tshock-stage-")
	if err != nil {
		return fmt.Errorf("创建 TShock 隔离安装目录失败: %w", err)
	}
	defer os.RemoveAll(stageDir)

	sendProgress("创建 TShock 隔离安装目录", 5)
	if err := hooks.downloadAndExtract(gameType, downloadURL, stageDir, sendProgress); err != nil {
		return fmt.Errorf("下载或解压 TShock 安装包失败: %w", err)
	}

	// Only user data from an incomplete prior attempt is brought into the
	// staged directory. Program files are always sourced from the new package.
	if err := copyTShockUserData(targetDir, stageDir); err != nil {
		return fmt.Errorf("保留已有 TShock 用户数据失败: %w", err)
	}

	if err := hooks.finalizePrepared(gameType, stageDir, "", resolvedVersion, sendProgress); err != nil {
		return fmt.Errorf("配置 TShock 运行环境失败: %w", err)
	}
	if err := hooks.writeVersionMarker(gameType, stageDir, resolvedVersion); err != nil {
		return fmt.Errorf("写入 TShock 版本标记失败: %w", err)
	}

	expectedMajor := "5"
	if gameType == "tshock6" {
		expectedMajor = "6"
	}
	if err := hooks.validateStaged(stageDir, expectedMajor); err != nil {
		return err
	}
	if err := hooks.writeCompleteMarker(stageDir, resolvedVersion); err != nil {
		return fmt.Errorf("写入 TShock 安装完成标记失败: %w", err)
	}

	sendProgress("验证完成，原子替换 TShock 安装目录", 96)
	if err := hooks.replaceDirectory(stageDir, targetDir); err != nil {
		return fmt.Errorf("替换 TShock 安装目录失败: %w", err)
	}
	return nil
}

// tshockDirectoryMode is the mode of servers/tshock: the panel creates it with
// 0755 at startup (config.EnsureDirs), like every other server directory.
const tshockDirectoryMode = publishedDirectoryMode

// createTShockStageDirectory creates the directory in which an install,
// update or keep-data uninstall prepares the new servers/tshock, which is then
// renamed onto it (see createStageDirectory).
func createTShockStageDirectory(parentDir, pattern string) (string, error) {
	return createStageDirectory(parentDir, pattern, tshockDirectoryMode)
}

func validateStagedTShockInstallation(stageDir, expectedMajor string) error {
	if !hasInstalledTShockBinary(stageDir) {
		return fmt.Errorf("TShock 安装包不完整：未找到 TShock.Server 核心文件")
	}
	if err := validateTShockCoreFiles(stageDir); err != nil {
		return err
	}

	detection := detectInstalledTShockVersion(stageDir)
	if !detection.Detected || detection.Version != expectedMajor {
		return fmt.Errorf("TShock 版本验证失败：期望 TShock %s，实际检测为 %s（%s）", expectedMajor, detection.Version, detection.Message)
	}

	if runtime.GOOS == "linux" {
		requiredRuntime := getRequiredDotNetRuntime(expectedMajor)
		health := assessDotNetRuntimeHealth(requiredRuntime)
		if !health.Healthy {
			return fmt.Errorf("TShock %s 安装未完成：.NET %s Runtime 验证失败：%s", expectedMajor, requiredRuntime, health.Message)
		}
	}
	return nil
}

func copyTShockUserData(existingDir, stageDir string) error {
	info, err := os.Stat(existingDir)
	if err != nil || !info.IsDir() {
		return nil
	}

	if err := mergeTShockPlugins(filepath.Join(existingDir, "ServerPlugins"), filepath.Join(stageDir, "ServerPlugins"), true); err != nil {
		return err
	}

	for _, name := range tshockUserDataDirectories {
		src := filepath.Join(existingDir, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyRecursive(src, filepath.Join(stageDir, name)); err != nil {
			return err
		}
	}

	entries, err := os.ReadDir(existingDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		// The plugin server's config.json, sscconfig.json and tshock.sqlite live
		// here (it runs TShock with -configpath servers/tshock), next to root
		// world files and plugin configs.
		if isTShockRootDataFile(name) {
			if err := copyRecursive(filepath.Join(existingDir, name), filepath.Join(stageDir, name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// mergeTShockPlugins preserves custom plugins without replacing any files from
// the staged archive. The API assembly and its sidecars belong to the official
// package even when the new archive leaves one out.
func mergeTShockPlugins(srcDir, dstDir string, pluginRoot bool) error {
	entries, err := os.ReadDir(srcDir)
	if pluginRoot && os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return err
	}
	for _, entry := range entries {
		if pluginRoot && isOfficialTShockPluginFile(entry.Name()) {
			continue
		}

		srcPath := filepath.Join(srcDir, entry.Name())
		dstPath := filepath.Join(dstDir, entry.Name())
		dstInfo, err := os.Lstat(dstPath)
		switch {
		case os.IsNotExist(err):
			if err := copyRecursive(srcPath, dstPath); err != nil {
				return err
			}
		case err != nil:
			return err
		case entry.IsDir() && dstInfo.IsDir():
			if err := mergeTShockPlugins(srcPath, dstPath, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func replaceTShockInstallationDirectory(stageDir, targetDir string) error {
	return replaceTShockInstallationDirectoryWithOps(stageDir, targetDir, os.Rename, os.RemoveAll)
}

func replaceTShockInstallationDirectoryWithOps(stageDir, targetDir string, rename func(string, string) error, removeAll func(string) error) error {
	if rename == nil || removeAll == nil {
		return fmt.Errorf("TShock 安装替换缺少文件系统操作")
	}
	previousDir := ""
	if info, err := os.Stat(targetDir); err == nil && info.IsDir() {
		previousDir = filepath.Join(filepath.Dir(targetDir), fmt.Sprintf(".tshock-previous-%d", time.Now().UnixNano()))
		if err := rename(targetDir, previousDir); err != nil {
			return fmt.Errorf("移动旧安装目录失败: %w", err)
		}
	}

	if err := rename(stageDir, targetDir); err != nil {
		if previousDir != "" {
			if rollbackErr := rename(previousDir, targetDir); rollbackErr != nil {
				return fmt.Errorf("写入新安装目录失败: %v；回滚旧目录也失败: %v", err, rollbackErr)
			}
		}
		return err
	}

	if previousDir != "" {
		if err := removeAll(previousDir); err != nil {
			log.Printf("[WARN] 无法清理已替换的 TShock 旧目录 %s: %v", previousDir, err)
		}
	}
	return nil
}

func updateGameServer(gameType string, createBackup bool, spec GamePackageSpec) {
	sendProgress := func(message string, progress int) {
		sendUpdateProgress(gameType, message, progress)
	}
	sendError := func(message string) {
		sendUpdateError(gameType, message)
	}

	if gameType != "vanilla" {
		var err error
		spec, err = resolveGamePackageSpec(context.Background(), gameType)
		if err != nil {
			sendError(err.Error())
			return
		}
	}

	targetDir := spec.TargetDir
	installedVersion, _ := getInstalledGameVersion(gameType)
	if gameType == "vanilla" && !isVanillaUpdateAvailable(installedVersion, spec.LatestVersion) {
		sendError(vanillaUpdateNotAvailableMessage)
		return
	}
	fromVersion := installedVersion
	if fromVersion == "" {
		fromVersion = "unknown"
	}

	sendProgress("开始准备更新", 0)
	if createBackup {
		sendProgress("正在创建更新前备份", 5)
		if _, err := createGameUpdateBackup(gameType, targetDir, fromVersion); err != nil {
			sendError(fmt.Sprintf("创建更新备份失败: %v", err))
			return
		}
	}

	tempRoot := filepath.Join(config.DataDir, "tmp", "game-updates", fmt.Sprintf("%s-%d", gameType, time.Now().UnixNano()))
	extractDir := filepath.Join(tempRoot, "payload")
	defer os.RemoveAll(tempRoot)

	if err := os.MkdirAll(extractDir, 0755); err != nil {
		sendError(fmt.Sprintf("创建临时目录失败: %v", err))
		return
	}

	if err := downloadAndExtractGamePackage(gameType, spec.DownloadURL, extractDir, sendProgress); err != nil {
		sendError(err.Error())
		return
	}

	if err := finalizePreparedGameFiles(gameType, extractDir, spec.VersionCode, spec.LatestVersion, sendProgress); err != nil {
		sendError(err.Error())
		return
	}

	if gameType == "vanilla" {
		installedVersion, _ := getInstalledGameVersion(gameType)
		if !isVanillaUpdateAvailable(installedVersion, spec.LatestVersion) {
			sendError(vanillaUpdateNotAvailableMessage)
			return
		}
	}

	sendProgress("正在替换旧版本程序文件", 94)
	switch gameType {
	case "tshock5", "tshock6":
		if err := uninstallTShockKeepData(targetDir); err != nil {
			sendError(fmt.Sprintf("准备插件服更新目录失败: %v", err))
			return
		}
	default:
		if err := os.RemoveAll(targetDir); err != nil {
			sendError(fmt.Sprintf("清理旧版本目录失败: %v", err))
			return
		}
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			sendError(fmt.Sprintf("重建目标目录失败: %v", err))
			return
		}
	}

	if err := copyDirContents(extractDir, targetDir); err != nil {
		sendError(fmt.Sprintf("写入新版本文件失败: %v", err))
		return
	}

	if err := writeInstalledVersionMarker(gameType, targetDir, spec.LatestVersion); err != nil {
		sendError(fmt.Sprintf("写入更新版本标记失败: %v", err))
		return
	}

	sendProgress("更新完成", 100)
	sendUpdateComplete(gameType, "更新成功完成")
}

func repairGameRuntime(gameType string, continueInstall bool) {
	sendProgress := func(message string, progress int) {
		sendRepairProgress(gameType, message, progress)
	}
	sendError := func(message string) {
		sendRepairError(gameType, message)
	}

	targetRuntime := "6.0"
	if gameType == "tshock6" {
		targetRuntime = "9.0"
	}

	health := assessDotNetRuntimeHealth(targetRuntime)
	info, repoName, repoErr := detectSupportedDotNetRepo()
	if repoName == debianDotNetRepo && !health.Healthy {
		runner, err := newDotNetPackageCommandRunner(gameType, "repair", buildManualDotNetInstallCommand(targetRuntime, repoName))
		if err == nil {
			err = installDebianDotNetRuntime(runner, "repair", targetRuntime)
		}
		if err != nil {
			sendError(err.Error())
			return
		}
		sendRepairComplete(gameType, fmt.Sprintf(".NET %s 环境修复成功", targetRuntime), continueInstall)
		if continueInstall {
			installGameServer(gameType, "", VanillaVersionOption{})
		}
		return
	}
	if !health.NeedsRepair {
		sendProgress(fmt.Sprintf(".NET %s 环境正常，不需要修复", targetRuntime), 100)
		sendRepairComplete(gameType, "当前 .NET 环境正常，不需要修复", continueInstall)
		if continueInstall {
			installGameServer(gameType, "", VanillaVersionOption{})
		}
		return
	}

	if repoErr != nil {
		sendError(fmt.Sprintf("当前系统暂不支持自动修复：%v", repoErr))
		return
	}

	runner, err := newDotNetPackageCommandRunner(gameType, "repair", buildManualDotNetInstallCommand(targetRuntime, repoName))
	if err != nil {
		sendError(err.Error())
		return
	}
	systemLabel := fmt.Sprintf("%s %s", strings.ToLower(info.ID), info.VersionID)
	sendProgress(fmt.Sprintf("检测到 %s，开始修复 .NET 环境", systemLabel), 5)

	if err := runUbuntuDotNetRepairSteps(runner, repoName); err != nil {
		sendError(err.Error())
		return
	}

	sendProgress("验证修复结果", 90)
	health = assessDotNetRuntimeHealth(targetRuntime)
	if health.NeedsRepair || !health.Healthy {
		sendError(fmt.Sprintf("修复后仍未通过验证：%s", health.Message))
		return
	}

	sendProgress(fmt.Sprintf(".NET %s 环境修复完成", targetRuntime), 100)
	sendRepairComplete(gameType, fmt.Sprintf(".NET %s 环境修复成功", targetRuntime), continueInstall)
	if continueInstall {
		installGameServer(gameType, "", VanillaVersionOption{})
	}
}
func downloadFileFromURL(filepath string, url string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	out, err := os.Create(filepath)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, resp.Body)
	return err
}
func downloadFileWithProgress(filepath string, url string, onProgress func(int)) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	totalSize := resp.ContentLength
	if totalSize > 0 {
		fmt.Printf("文件大小: %.2f MB\n", float64(totalSize)/1024/1024)
	}
	out, err := os.Create(filepath)
	if err != nil {
		return err
	}
	defer out.Close()
	var downloaded int64
	buf := make([]byte, 128*1024)
	lastPercent := -1
	lastReportTime := time.Now()
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			_, writeErr := out.Write(buf[:n])
			if writeErr != nil {
				return writeErr
			}
			downloaded += int64(n)
			if totalSize > 0 {
				percent := int(downloaded * 100 / totalSize)
				if percent != lastPercent || time.Since(lastReportTime) > time.Second {
					lastPercent = percent
					lastReportTime = time.Now()
					if onProgress != nil {
						onProgress(percent)
					}
					fmt.Printf("下载进度: %d%% (%.2f/%.2f MB)\n",
						percent,
						float64(downloaded)/1024/1024,
						float64(totalSize)/1024/1024)
				}
			} else {
				if downloaded%(1024*1024) == 0 {
					if onProgress != nil {
						virtualPercent := int(downloaded / (1024 * 1024))
						if virtualPercent > 99 {
							virtualPercent = 99
						}
						onProgress(virtualPercent)
					}
					fmt.Printf("已下载: %.2f MB\n", float64(downloaded)/1024/1024)
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if onProgress != nil {
		onProgress(100)
	}
	fmt.Printf("下载完成: %.2f MB\n", float64(downloaded)/1024/1024)
	return nil
}
func unzipFile(src string, dest string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		fpath := filepath.Join(dest, f.Name)
		if !strings.HasPrefix(fpath, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("非法的文件路径: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(fpath, os.ModePerm)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(fpath), os.ModePerm); err != nil {
			return err
		}
		outFile, err := os.OpenFile(fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		_, err = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
func moveFiles(src, dst string) error {
	files, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, file := range files {
		srcPath := filepath.Join(src, file.Name())
		dstPath := filepath.Join(dst, file.Name())
		if err := os.Rename(srcPath, dstPath); err != nil {
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
			os.Remove(srcPath)
		}
	}
	return nil
}
func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()
	destFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destFile.Close()
	_, err = io.Copy(destFile, sourceFile)
	if err != nil {
		return err
	}
	sourceInfo, _ := os.Stat(src)
	return os.Chmod(dst, sourceInfo.Mode())
}
func checkDotNetVersion() (bool, string, error) {
	dotnetPath, err := exec.LookPath("dotnet")
	if err != nil {
		return false, "", fmt.Errorf("dotnet command not found")
	}
	cmd := exec.Command(dotnetPath, "--list-runtimes")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return false, "", fmt.Errorf("failed to execute dotnet --list-runtimes: %v", err)
	}
	outputStr := string(output)
	fmt.Printf("[.NET检测] 已安装的运行时:\n%s\n", outputStr)
	hasNet8 := strings.Contains(outputStr, "Microsoft.NETCore.App 8.0")
	return hasNet8, outputStr, nil
}
func installDotNet8(gameType string) error {
	return installDotNetRuntime(gameType, "8.0")
}

func resolveGamePackageSpec(ctx context.Context, gameType string) (GamePackageSpec, error) {
	switch gameType {
	case "vanilla":
		option, ok := vanillaCatalog.current(ctx).resolve("")
		if !ok {
			return GamePackageSpec{}, fmt.Errorf("无法解析原版推荐版本")
		}
		return GamePackageSpec{
			GameType:      gameType,
			DownloadURL:   option.DownloadURL,
			TargetDir:     filepath.Join(config.ServersDir, "vanilla"),
			LatestVersion: option.Version,
			VersionCode:   option.Code,
			UpdateChannel: "vanilla",
		}, nil
	case "tmodloader":
		downloadURL, latestVersion := getLatestTModLoaderRelease()
		return GamePackageSpec{
			GameType:      gameType,
			DownloadURL:   downloadURL,
			TargetDir:     filepath.Join(config.ServersDir, "tModLoader"),
			LatestVersion: latestVersion,
			UpdateChannel: "tmodloader",
		}, nil
	case "tshock5":
		info := getLatestTShock5ReleaseInfo()
		return GamePackageSpec{
			GameType:      gameType,
			DownloadURL:   info.DownloadURL,
			TargetDir:     filepath.Join(config.ServersDir, "tshock"),
			LatestVersion: info.Version,
			UpdateChannel: "tshock5",
			RuntimeMajor:  info.RuntimeMajor,
		}, nil
	case "tshock6":
		info := getLatestTShock6ReleaseInfo()
		return GamePackageSpec{
			GameType:      gameType,
			DownloadURL:   info.DownloadURL,
			TargetDir:     filepath.Join(config.ServersDir, "tshock"),
			LatestVersion: info.Version,
			UpdateChannel: "tshock6",
			RuntimeMajor:  info.RuntimeMajor,
		}, nil
	default:
		return GamePackageSpec{}, fmt.Errorf("不支持的游戏类型: %s", gameType)
	}
}

func getVersionMarkerPath(gameType, targetDir string) string {
	if gameType == "tshock5" || gameType == "tshock6" {
		return filepath.Join(targetDir, ".tshock_version")
	}
	return filepath.Join(targetDir, ".installed_version")
}

func writeInstalledVersionMarker(gameType, targetDir, version string) error {
	if version == "" {
		return nil
	}
	return os.WriteFile(getVersionMarkerPath(gameType, targetDir), []byte(version), 0644)
}

func readTShockVersionMarker() string {
	versionFile := filepath.Join(config.ServersDir, "tshock", ".tshock_version")
	if data, err := os.ReadFile(versionFile); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}

func getInstalledGameVersion(gameType string) (string, bool) {
	switch gameType {
	case "vanilla", "tmodloader":
		installed, version, _ := inspectRoomServerInstallation(gameType)
		return version, installed && version != ""
	case "tshock5", "tshock6":
		detection := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
		return installedTShockVersion(detection, strings.TrimPrefix(gameType, "tshock"))
	default:
		return "", false
	}
}

// installedTShockVersion returns the full version (5.2.4) of an installed
// TShock of the given major ("5" or "6").
func installedTShockVersion(detection tshockInstallationDetection, major string) (string, bool) {
	if !detection.Installed || detection.Version != major {
		return "", false
	}
	version := detection.RawVersion
	if version == "" || version == major || !strings.HasPrefix(version, major+".") {
		return "", false
	}
	return version, true
}

func vanillaServerBinaryNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"TerrariaServer.exe", "TerrariaServer"}
	}
	return []string{"TerrariaServer.bin.x86_64", "TerrariaServer"}
}

func hasVanillaServerBinary(dir string) bool {
	for _, name := range vanillaServerBinaryNames() {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func findVanillaPlatformDir(targetDir, versionCode string) (string, error) {
	platform := "Linux"
	if runtime.GOOS == "windows" {
		platform = "Windows"
	}

	candidates := make([]string, 0, len(supportedVanillaVersionCodes)+2)
	addCandidate := func(path string) {
		for _, existing := range candidates {
			if existing == path {
				return
			}
		}
		candidates = append(candidates, path)
	}
	if strings.TrimSpace(versionCode) != "" {
		addCandidate(filepath.Join(targetDir, strings.TrimSpace(versionCode), platform))
	}
	for _, code := range supportedVanillaVersionCodes {
		addCandidate(filepath.Join(targetDir, code, platform))
	}
	addCandidate(filepath.Join(targetDir, platform))

	for _, candidate := range candidates {
		if hasVanillaServerBinary(candidate) {
			return candidate, nil
		}
	}

	var found string
	err := filepath.Walk(targetDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && strings.EqualFold(info.Name(), platform) && hasVanillaServerBinary(path) {
			found = path
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("未找到原版 %s 服务端文件，请检查下载包是否完整", platform)
	}
	return found, nil
}

func findVanillaServerBinary(targetDir string) (string, error) {
	for _, name := range vanillaServerBinaryNames() {
		path := filepath.Join(targetDir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}

	platformDir, err := findVanillaPlatformDir(targetDir, "")
	if err != nil {
		return "", err
	}
	for _, name := range vanillaServerBinaryNames() {
		path := filepath.Join(platformDir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", fmt.Errorf("未找到原版服务端程序")
}

func isVanillaVersionDir(dir, targetDir, versionCode string) bool {
	if dir == targetDir {
		return false
	}
	base := filepath.Base(dir)
	if strings.TrimSpace(versionCode) != "" && base == strings.TrimSpace(versionCode) {
		return true
	}
	return len(base) == 4 && strings.Trim(base, "0123456789") == ""
}

// isGameInstalledForType reports whether gameType is installed. unknown, when
// set, says why that could not be determined.
func isGameInstalledForType(gameType string) (installed bool, unknown string) {
	switch gameType {
	case "vanilla":
		return checkVanillaInstalled(), ""
	case "tmodloader":
		return checkTModLoaderInstalled(), ""
	case "tshock5", "tshock6":
		detection := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
		if detection.State == tshockStateRuntimeCheckTimedOut {
			return false, detection.Message
		}
		return detection.Installed && detection.Version == strings.TrimPrefix(gameType, "tshock"), ""
	default:
		return false, ""
	}
}

func isGameUpdateAvailable(installedVersion, latestVersion string) bool {
	if latestVersion == "" {
		return false
	}
	if strings.TrimSpace(installedVersion) == "" {
		return true
	}
	return compareVersionStrings(installedVersion, latestVersion) < 0
}

func compareVersionStrings(a, b string) int {
	aNums := numericVersionRegexp.FindAllString(a, -1)
	bNums := numericVersionRegexp.FindAllString(b, -1)
	maxLen := len(aNums)
	if len(bNums) > maxLen {
		maxLen = len(bNums)
	}
	for i := 0; i < maxLen; i++ {
		aVal := 0
		bVal := 0
		if i < len(aNums) {
			fmt.Sscanf(aNums[i], "%d", &aVal)
		}
		if i < len(bNums) {
			fmt.Sscanf(bNums[i], "%d", &bVal)
		}
		if aVal < bVal {
			return -1
		}
		if aVal > bVal {
			return 1
		}
	}
	return 0
}

func isGameTypeRunning(gameType string) (bool, string) {
	if gameType == "tshock5" || gameType == "tshock6" {
		if p, exists := utils.GetProcess(0); exists && p.IsRunning() {
			return true, "插件服正在运行，请先停止后再更新"
		}
		return false, ""
	}

	roomStorage := storage.NewSQLiteRoomStorage(db.DB)
	rooms, err := roomStorage.GetAll()
	if err != nil {
		fmt.Printf("[更新检测] 读取房间列表失败: %v\n", err)
		return false, ""
	}

	expectedType := gameType
	for _, room := range rooms {
		if room.ServerType != expectedType {
			continue
		}
		if room.Status == "running" {
			if p, exists := utils.GetProcess(room.ID); !exists || p.IsRunning() {
				return true, fmt.Sprintf("房间 %s 正在运行，请先停止后再更新", room.Name)
			}
		}
		if p, exists := utils.GetProcess(room.ID); exists && p.IsRunning() {
			return true, fmt.Sprintf("房间 %s 正在运行，请先停止后再更新", room.Name)
		}
	}

	return false, ""
}

func createGameUpdateBackup(gameType, sourceDir, fromVersion string) (string, error) {
	if _, err := os.Stat(sourceDir); err != nil {
		return "", fmt.Errorf("更新源目录不存在: %v", err)
	}

	backupDir := filepath.Join(config.BackupDir, "game-updates")
	if err := os.MkdirAll(backupDir, 0755); err != nil {
		return "", err
	}

	safeVersion := regexp.MustCompile(`[^0-9A-Za-z._-]+`).ReplaceAllString(fromVersion, "_")
	if safeVersion == "" {
		safeVersion = "unknown"
	}

	fileName := fmt.Sprintf("%s_%s_%s.zip", gameType, safeVersion, time.Now().Format("20060102_150405"))
	backupPath := filepath.Join(backupDir, fileName)

	zipFile, err := os.Create(backupPath)
	if err != nil {
		return "", err
	}
	defer zipFile.Close()

	zipWriter := zip.NewWriter(zipFile)
	defer zipWriter.Close()

	if err := utils.AddDirToZip(zipWriter, sourceDir, filepath.Base(sourceDir)); err != nil {
		return "", err
	}

	return backupPath, nil
}

func downloadAndExtractGamePackage(gameType, downloadURL, targetDir string, sendProgress func(string, int)) error {
	tempFile := filepath.Join(targetDir, "download.tmp")
	sendProgress("开始下载更新包", 10)

	cfg := config.Load()
	downloadOpts := utils.GetDownloadConfig(cfg, downloadURL, tempFile, func(percent int) {
		actualProgress := 10 + (percent * 45 / 100)
		sendProgress(fmt.Sprintf("正在下载更新包... %d%%", percent), actualProgress)
	})
	if err := utils.DownloadWithRetry(downloadOpts); err != nil {
		return fmt.Errorf("下载更新包失败: %v", err)
	}

	sendProgress("下载完成，检测文件格式", 58)
	file, err := os.Open(tempFile)
	if err != nil {
		return fmt.Errorf("打开更新包失败: %v", err)
	}
	header := make([]byte, 512)
	n, _ := file.Read(header)
	file.Close()

	isZip := n >= 4 && header[0] == 0x50 && header[1] == 0x4B && header[2] == 0x03 && header[3] == 0x04
	isTar := n >= 262 && string(header[257:262]) == "ustar"

	var downloadFile string
	if isZip {
		downloadFile = filepath.Join(targetDir, "download.zip")
	} else if isTar {
		downloadFile = filepath.Join(targetDir, "download.tar")
	} else {
		downloadFile = filepath.Join(targetDir, "download.zip")
	}
	if err := os.Rename(tempFile, downloadFile); err != nil {
		return fmt.Errorf("整理更新包失败: %v", err)
	}

	sendProgress("开始解压更新包", 62)
	if isZip {
		if err := unzipFile(downloadFile, targetDir); err != nil {
			return fmt.Errorf("ZIP 解压失败: %v", err)
		}
	} else if isTar {
		if err := extractTarFile(downloadFile, targetDir); err != nil {
			return fmt.Errorf("TAR 解压失败: %v", err)
		}
	} else {
		if err := unzipFile(downloadFile, targetDir); err != nil {
			if err2 := extractTarFile(downloadFile, targetDir); err2 != nil {
				return fmt.Errorf("解压失败，ZIP错误: %v, TAR错误: %v", err, err2)
			}
		}
	}

	files, err := os.ReadDir(targetDir)
	if err == nil {
		for _, f := range files {
			name := strings.ToLower(f.Name())
			if strings.HasPrefix(name, "download.") {
				continue
			}
			if strings.HasSuffix(name, ".tar") || strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".zip") {
				nestedArchive := filepath.Join(targetDir, f.Name())
				sendProgress("发现嵌套压缩包，继续解压", 66)
				if strings.HasSuffix(name, ".tar") {
					if err := extractTarFile(nestedArchive, targetDir); err != nil {
						return fmt.Errorf("嵌套 TAR 解压失败: %v", err)
					}
				} else {
					if err := unzipFile(nestedArchive, targetDir); err != nil {
						return fmt.Errorf("嵌套 ZIP 解压失败: %v", err)
					}
				}
				_ = os.Remove(nestedArchive)
				break
			}
		}
	}

	_ = os.Remove(downloadFile)
	return nil
}

func finalizePreparedGameFiles(gameType, targetDir, versionCode, resolvedVersion string, sendProgress func(string, int)) error {
	switch gameType {
	case "vanilla":
		sendProgress("整理原版服务端文件", 78)
		sourceDir, sourceErr := findVanillaPlatformDir(targetDir, versionCode)
		if sourceErr == nil {
			if err := moveFiles(sourceDir, targetDir); err != nil {
				return fmt.Errorf("整理原版服务端文件失败: %v", err)
			}
			versionDir := filepath.Dir(sourceDir)
			if isVanillaVersionDir(versionDir, targetDir, versionCode) {
				if err := os.RemoveAll(versionDir); err != nil {
					return fmt.Errorf("清理原版版本目录失败: %v", err)
				}
			}
		}
		serverPath, err := findVanillaServerBinary(targetDir)
		if err != nil {
			if sourceErr != nil {
				return sourceErr
			}
			return err
		}
		if runtime.GOOS == "linux" {
			if err := os.Chmod(serverPath, 0755); err != nil {
				return fmt.Errorf("设置原版服务端执行权限失败: %v", err)
			}
		}
	case "tmodloader":
		sendProgress("配置 tModLoader 运行环境", 82)
		if runtime.GOOS == "linux" {
			_ = os.Chmod(filepath.Join(targetDir, "start-tModLoaderServer.sh"), 0755)
			sendProgress("检查并安装 .NET 8.0 运行时", 88)
			if err := installDotNetRuntimeForAction(gameType, "update", "8.0"); err != nil {
				return fmt.Errorf(".NET 8.0 自动安装失败: %w", err)
			}
		}
	case "tshock5", "tshock6":
		sendProgress("配置 TShock 运行环境", 82)
		if runtime.GOOS == "linux" {
			if _, err := os.Stat(filepath.Join(targetDir, "TShock.Server")); err == nil {
				_ = os.Chmod(filepath.Join(targetDir, "TShock.Server"), 0755)
			}
			if _, err := os.Stat(filepath.Join(targetDir, "TShock.Server.dll")); err == nil {
				_ = os.Chmod(filepath.Join(targetDir, "TShock.Server.dll"), 0755)
			}
			if gameType == "tshock6" {
				sendProgress("检查并安装 .NET 9.0 运行时", 88)
				if err := installDotNet9(gameType); err != nil {
					return fmt.Errorf(".NET 9.0 自动安装失败: %v", err)
				}
			} else {
				sendProgress("检查并安装 .NET 6.0 运行时", 88)
				if err := installDotNet6(gameType); err != nil {
					return fmt.Errorf(".NET 6.0 自动安装失败: %v", err)
				}
			}
			if err := writeInstalledVersionMarker(gameType, targetDir, resolvedVersion); err != nil {
				return err
			}
		}
	}

	if gameType != "tshock5" && gameType != "tshock6" {
		if err := writeInstalledVersionMarker(gameType, targetDir, resolvedVersion); err != nil {
			return err
		}
	}

	return nil
}

func copyDirContents(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if err := copyRecursive(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func extractTarFile(src string, dest string) error {
	file, err := os.Open(src)
	if err != nil {
		return err
	}
	defer file.Close()
	tarReader := tar.NewReader(file)
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, header.Name)
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("非法的文件路径: %s", header.Name)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			outFile, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(outFile, tarReader); err != nil {
				outFile.Close()
				return err
			}
			outFile.Close()
		}
	}
	return nil
}
func getLatestTModLoaderRelease() (string, string) {
	releases := getTModLoaderReleaseOptions()
	for _, release := range releases {
		if release.Recommended {
			return release.DownloadURL, release.Version
		}
	}
	apiUrl := "https://api.github.com/repos/tModLoader/tModLoader/releases/latest"
	req, err := http.NewRequest("GET", apiUrl, nil)
	if err != nil {
		fmt.Printf("创建请求失败: %v\n", err)
		return "https://github.com/tModLoader/tModLoader/releases/download/v2026.06.3.6/tModLoader.zip", "2026.06.3.6"
	}
	req.Header.Set("User-Agent", "Terraria-Panel")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("请求GitHub API失败: %v\n", err)
		return "https://github.com/tModLoader/tModLoader/releases/download/v2026.06.3.6/tModLoader.zip", "2026.06.3.6"
	}
	defer resp.Body.Close()
	var release struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		fmt.Printf("解析GitHub响应失败: %v\n", err)
		return "https://github.com/tModLoader/tModLoader/releases/download/v2026.06.3.6/tModLoader.zip", "2026.06.3.6"
	}
	for _, asset := range release.Assets {
		name := strings.ToLower(asset.Name)
		if strings.Contains(name, "example") || strings.Contains(name, "source") {
			continue
		}
		if name == "tmodloader.zip" ||
			strings.Contains(name, "tmodloader") && strings.HasSuffix(name, ".zip") ||
			strings.Contains(name, "linux") && strings.HasSuffix(name, ".zip") {
			version := strings.TrimPrefix(release.TagName, "v")
			fmt.Printf("获取到 tModLoader 最新版本: %s (%s)\n", version, asset.Name)
			return asset.BrowserDownloadURL, version
		}
	}
	fmt.Printf("未找到合适的tModLoader文件，使用默认值\n")
	return "https://github.com/tModLoader/tModLoader/releases/download/v2026.06.3.6/tModLoader.zip", "2026.06.3.6"
}

func getTModLoaderReleaseOptions() []TModLoaderReleaseInfo {
	tModLoaderReleaseCache.RLock()
	cachedOptions := append([]TModLoaderReleaseInfo(nil), tModLoaderReleaseCache.options...)
	cachedAt := tModLoaderReleaseCache.fetchedAt
	tModLoaderReleaseCache.RUnlock()

	if len(cachedOptions) > 0 && !cachedAt.IsZero() && time.Since(cachedAt) < tModLoaderReleaseCacheTTL {
		return cachedOptions
	}

	apiURL := "https://api.github.com/repos/tModLoader/tModLoader/releases?per_page=30"
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		if len(cachedOptions) > 0 {
			return cachedOptions
		}
		return []TModLoaderReleaseInfo{
			{
				Code:            "v2026.06.3.6",
				Version:         "2026.06.3.6",
				TagName:         "v2026.06.3.6",
				TerrariaVersion: "1.4.4",
				DownloadURL:     "https://github.com/tModLoader/tModLoader/releases/download/v2026.06.3.6/tModLoader.zip",
				PublishedAt:     "2026-08-13T02:54:26Z",
				Prerelease:      false,
				Recommended:     true,
			},
		}
	}
	req.Header.Set("User-Agent", "Terraria-Panel")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		if len(cachedOptions) > 0 {
			return cachedOptions
		}
		return []TModLoaderReleaseInfo{
			{
				Code:            "v2026.06.3.6",
				Version:         "2026.06.3.6",
				TagName:         "v2026.06.3.6",
				TerrariaVersion: "1.4.4",
				DownloadURL:     "https://github.com/tModLoader/tModLoader/releases/download/v2026.06.3.6/tModLoader.zip",
				PublishedAt:     "2026-08-13T02:54:26Z",
				Prerelease:      false,
				Recommended:     true,
			},
		}
	}
	defer resp.Body.Close()

	var releases []struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		Prerelease  bool   `json:"prerelease"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		if len(cachedOptions) > 0 {
			return cachedOptions
		}
		return []TModLoaderReleaseInfo{
			{
				Code:            "v2026.06.3.6",
				Version:         "2026.06.3.6",
				TagName:         "v2026.06.3.6",
				TerrariaVersion: "1.4.4",
				DownloadURL:     "https://github.com/tModLoader/tModLoader/releases/download/v2026.06.3.6/tModLoader.zip",
				PublishedAt:     "2026-08-13T02:54:26Z",
				Prerelease:      false,
				Recommended:     true,
			},
		}
	}

	options := make([]TModLoaderReleaseInfo, 0, len(releases))
	recommendedAssigned := false
	for _, release := range releases {
		bestAsset := ""
		for _, asset := range release.Assets {
			name := strings.ToLower(asset.Name)
			if strings.Contains(name, "example") || strings.Contains(name, "source") {
				continue
			}
			if name == "tmodloader.zip" ||
				(strings.Contains(name, "tmodloader") && strings.HasSuffix(name, ".zip")) {
				bestAsset = asset.BrowserDownloadURL
				break
			}
		}
		if bestAsset == "" {
			continue
		}

		version := strings.TrimPrefix(release.TagName, "v")
		info := TModLoaderReleaseInfo{
			Code:            release.TagName,
			Version:         version,
			TagName:         release.TagName,
			TerrariaVersion: extractTModLoaderTerrariaVersion(release.Name),
			DownloadURL:     bestAsset,
			PublishedAt:     release.PublishedAt,
			Prerelease:      release.Prerelease,
			Recommended:     false,
		}
		if !release.Prerelease && !recommendedAssigned {
			info.Recommended = true
			recommendedAssigned = true
		}
		options = append(options, info)
	}

	if len(options) == 0 {
		if len(cachedOptions) > 0 {
			return cachedOptions
		}
		return []TModLoaderReleaseInfo{
			{
				Code:            "v2026.06.3.6",
				Version:         "2026.06.3.6",
				TagName:         "v2026.06.3.6",
				TerrariaVersion: "1.4.4",
				DownloadURL:     "https://github.com/tModLoader/tModLoader/releases/download/v2026.06.3.6/tModLoader.zip",
				PublishedAt:     "2026-08-13T02:54:26Z",
				Prerelease:      false,
				Recommended:     true,
			},
		}
	}

	tModLoaderReleaseCache.Lock()
	tModLoaderReleaseCache.options = append([]TModLoaderReleaseInfo(nil), options...)
	tModLoaderReleaseCache.fetchedAt = time.Now()
	tModLoaderReleaseCache.Unlock()

	return append([]TModLoaderReleaseInfo(nil), options...)
}

func resolveTModLoaderReleaseOption(versionOrTag string) (TModLoaderReleaseInfo, bool) {
	normalized := strings.TrimSpace(versionOrTag)
	options := getTModLoaderReleaseOptions()
	if normalized == "" {
		for _, option := range options {
			if option.Recommended {
				return option, true
			}
		}
		if len(options) > 0 {
			return options[0], true
		}
		return TModLoaderReleaseInfo{}, false
	}

	for _, option := range options {
		if option.Version == normalized || option.TagName == normalized {
			return option, true
		}
	}
	return TModLoaderReleaseInfo{}, false
}
func getLatestTShockRelease() (string, string) {
	info := getLatestTShock5ReleaseInfo()
	return info.DownloadURL, info.Version
}

func getLatestTShock6Release() (string, string) {
	info := getLatestTShock6ReleaseInfo()
	return info.DownloadURL, info.Version
}

func getLatestTShock5ReleaseInfo() TShockReleaseInfo {
	return getLatestTShockReleaseInfoForMajor("5", TShockReleaseInfo{
		Version:         "5.2.4",
		TerrariaVersion: "1.4.4.9",
		DownloadURL:     "https://github.com/Pryaxis/TShock/releases/download/v5.2.4/TShock-5.2.4-for-Terraria-1.4.4.9-linux-amd64-Release.zip",
		PublishedAt:     "2025-05-09T09:23:08Z",
		Prerelease:      false,
		RuntimeMajor:    "6.0",
		DisplayName:     "TShock 5 稳定版",
	})
}

func getLatestTShock6ReleaseInfo() TShockReleaseInfo {
	return getLatestTShockReleaseInfoForMajor("6", TShockReleaseInfo{
		Version:         "6.1.0",
		TerrariaVersion: "1.4.5.6",
		DownloadURL:     "https://github.com/Pryaxis/TShock/releases/download/v6.1.0/TShock-6.1.0-for-Terraria-1.4.5.6-linux-x64-Release.zip",
		PublishedAt:     "2026-03-11T18:42:52Z",
		Prerelease:      false,
		RuntimeMajor:    "9.0",
		DisplayName:     "TShock 6 新版稳定版",
	})
}

func getLatestTShockReleaseInfoForMajor(major string, fallback TShockReleaseInfo) TShockReleaseInfo {
	apiUrl := "https://api.github.com/repos/Pryaxis/TShock/releases?per_page=30"
	req, err := http.NewRequest("GET", apiUrl, nil)
	if err != nil {
		fmt.Printf("[TShock %s] 创建请求失败: %v\n", major, err)
		return fallback
	}
	req.Header.Set("User-Agent", "Terraria-Panel")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("[TShock %s] 请求 GitHub API 失败: %v\n", major, err)
		return fallback
	}
	defer resp.Body.Close()

	var releases []struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		Prerelease  bool   `json:"prerelease"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		fmt.Printf("[TShock %s] 解析 GitHub 响应失败: %v\n", major, err)
		return fallback
	}

	for _, release := range releases {
		version := strings.TrimPrefix(release.TagName, "v")
		if !strings.HasPrefix(version, major+".") || release.Prerelease {
			continue
		}

		bestAsset := ""
		for _, asset := range release.Assets {
			name := strings.ToLower(asset.Name)
			if strings.Contains(name, "linux") &&
				(strings.Contains(name, "x64") || strings.Contains(name, "amd64")) &&
				strings.HasSuffix(name, ".zip") {
				bestAsset = asset.BrowserDownloadURL
				break
			}
		}
		if bestAsset == "" {
			continue
		}

		info := fallback
		info.Version = version
		info.DownloadURL = bestAsset
		info.PublishedAt = release.PublishedAt
		info.Prerelease = release.Prerelease
		if major == "6" {
			info.RuntimeMajor = "9.0"
		} else {
			info.RuntimeMajor = "6.0"
		}
		if terrariaVersion := parseTerrariaVersion(release.Name + " " + bestAsset); terrariaVersion != "" {
			info.TerrariaVersion = terrariaVersion
		}
		return info
	}

	fmt.Printf("[TShock %s] 未找到更合适的正式版，使用默认值 %s\n", major, fallback.Version)
	return fallback
}

func parseTerrariaVersion(input string) string {
	re := regexp.MustCompile(`Terraria-([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)`)
	if matches := re.FindStringSubmatch(input); len(matches) > 1 {
		return matches[1]
	}
	re = regexp.MustCompile(`Terraria\s+([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)`)
	if matches := re.FindStringSubmatch(input); len(matches) > 1 {
		return matches[1]
	}
	return ""
}
func UninstallGame(c *gin.Context) {
	var req struct {
		GameType string `json:"gameType"`
		Mode     string `json:"mode"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "请求参数错误",
		})
		return
	}
	if req.Mode == "" {
		req.Mode = "full"
	}
	if req.GameType != "vanilla" && req.GameType != "tmodloader" && req.GameType != "tshock" && req.GameType != "tshock5" && req.GameType != "tshock6" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "无效的游戏类型",
		})
		return
	}
	if strings.HasPrefix(req.GameType, "tshock") {
		// TShock 5 and 6 share servers/tshock: an install, update or repair of
		// either copies the user data out of it and then replaces it.
		activeTasks := getActiveGameTasksSnapshot()
		for _, taskType := range []string{"tshock5", "tshock6"} {
			if task, ok := activeTasks[taskType]; ok {
				c.JSON(http.StatusConflict, gin.H{
					"success": false,
					"message": fmt.Sprintf("%s 当前正在%s，请等待任务完成后再卸载", taskType, mapGameTaskActionText(task.Action)),
				})
				return
			}
		}
	}
	installed := false
	switch req.GameType {
	case "vanilla":
		installed = checkVanillaInstalled()
	case "tmodloader":
		installed = checkTModLoaderInstalled()
	case "tshock":
		tshockDir := filepath.Join(config.ServersDir, "tshock")
		if info, err := os.Stat(tshockDir); err == nil && info.IsDir() {
			installed = true
		}
	case "tshock5", "tshock6":
		tshockDir := filepath.Join(config.ServersDir, "tshock")
		detection := inspectTShockInstallation(tshockDir)
		expectedMajor := strings.TrimPrefix(req.GameType, "tshock")
		if detection.State == "not-installed" {
			break
		}
		if detection.State == "data-kept" {
			// Only data kept by an earlier keep-data uninstall is left; the
			// version cards never delete it.
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "TShock 尚未安装：目录中只有保留的数据（配置、数据库、地图或插件），不会删除。重新安装 TShock 5 或 6 时会继续使用这些数据。",
			})
			return
		}
		// The shared directory only has to belong to this major. A verified core
		// whose .NET runtime is missing is not "installed", but it still blocks
		// the other TShock card until it is removed.
		if detection.Version != expectedMajor {
			message := "无法确认 TShock 目录中的版本，为避免误删，不会按 TShock " + expectedMajor + " 卸载；请使用游戏安装页的「卸载 TShock 残留目录」，或直接重新安装 TShock " + expectedMajor + " 覆盖残留文件。"
			if detection.Version != "unknown" {
				message = "当前检测到的是 TShock " + detection.Version + "，不能按 TShock " + expectedMajor + " 卸载；请在 TShock " + detection.Version + " 卡片上卸载。"
			}
			c.JSON(http.StatusConflict, gin.H{
				"success": false,
				"message": message,
			})
			return
		}
		installed = true
	}
	if !installed {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "该游戏尚未安装",
		})
		return
	}
	var targetDir string
	switch req.GameType {
	case "vanilla":
		targetDir = filepath.Join(config.ServersDir, "vanilla")
	case "tmodloader":
		targetDir = filepath.Join(config.ServersDir, "tModLoader")
	case "tshock", "tshock5", "tshock6":
		targetDir = filepath.Join(config.ServersDir, "tshock")
	}
	fmt.Printf("\n========================================\n")
	fmt.Printf("[卸载开始] 游戏类型: %s, 模式: %s\n", req.GameType, req.Mode)
	fmt.Printf("[卸载] 目标目录: %s\n", targetDir)
	fmt.Printf("========================================\n\n")
	var err error
	if req.Mode == "keep-data" && (req.GameType == "tshock" || req.GameType == "tshock5" || req.GameType == "tshock6") {
		err = uninstallTShockKeepData(targetDir)
	} else {
		err = os.RemoveAll(targetDir)
	}
	if err != nil {
		fmt.Printf("[卸载失败] %v\n", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("卸载失败: %v", err),
		})
		return
	}
	modeDesc := "完全"
	if req.Mode == "keep-data" {
		modeDesc = "保留数据"
	}
	fmt.Printf("[卸载成功] %s 已%s卸载\n", req.GameType, modeDesc)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("%s卸载成功", modeDesc),
	})
}
func uninstallTShockKeepData(targetDir string) error {
	// Prepare the retained data beside the target first. The old directory is
	// untouched until every copy succeeds, so a failed copy cannot destroy the
	// only copy of the user's database/worlds/plugins.
	parentDir := filepath.Dir(targetDir)
	stageDir, err := createTShockStageDirectory(parentDir, ".tshock-keep-data-")
	if err != nil {
		return fmt.Errorf("创建保留数据临时目录失败: %w", err)
	}
	defer os.RemoveAll(stageDir)
	fmt.Printf("[保留数据卸载] 临时目录: %s\n", stageDir)

	if err := copyTShockUserData(targetDir, stageDir); err != nil {
		return fmt.Errorf("备份 TShock 用户数据失败: %w", err)
	}
	for _, dir := range []string{
		filepath.Join(stageDir, "ServerPlugins"),
		filepath.Join(stageDir, "tshock"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("创建保留数据目录失败: %w", err)
		}
	}
	// The version marker describes program files and must not survive a
	// keep-data uninstall. It is intentionally not copied by copyTShockUserData,
	// but remove it from the staged tree defensively if a future data policy
	// starts copying root metadata.
	if err := os.Remove(filepath.Join(stageDir, ".tshock_version")); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("清理旧 TShock 版本标记失败: %w", err)
	}

	previousDir := filepath.Join(parentDir, fmt.Sprintf(".tshock-keep-data-previous-%d", time.Now().UnixNano()))
	if _, statErr := os.Stat(targetDir); statErr == nil {
		if err := os.Rename(targetDir, previousDir); err != nil {
			return fmt.Errorf("移动旧 TShock 目录失败: %w", err)
		}
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("检查旧 TShock 目录失败: %w", statErr)
	}

	if err := os.Rename(stageDir, targetDir); err != nil {
		if _, rollbackErr := os.Stat(previousDir); rollbackErr == nil {
			if restoreErr := os.Rename(previousDir, targetDir); restoreErr != nil {
				return fmt.Errorf("写入保留数据目录失败: %v；回滚旧 TShock 目录也失败: %v", err, restoreErr)
			}
		}
		return fmt.Errorf("写入保留数据目录失败: %w", err)
	}

	if _, statErr := os.Stat(previousDir); statErr == nil {
		if cleanupErr := os.RemoveAll(previousDir); cleanupErr != nil {
			// The new directory is valid; leave the old tree as an explicit
			// rollback artifact instead of turning a cleanup failure into data loss.
			log.Printf("[WARN] 无法清理 TShock 保留数据旧目录 %s: %v", previousDir, cleanupErr)
		}
	}
	fmt.Println("[保留数据卸载] 完成，插件、配置、数据库已保留")
	return nil
}
func copyRecursive(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if srcInfo.IsDir() {
		return copyDir(src, dst)
	} else {
		return copyFile(src, dst)
	}
}
func copyDir(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, srcInfo.Mode()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
		}
	}
	return nil
}
func installDotNet6(gameType string) error {
	return installDotNetRuntime(gameType, "6.0")
}
func installDotNet9(gameType string) error {
	return installDotNetRuntime(gameType, "9.0")
}

func assessDotNetRuntimeHealth(runtimeVersion string) DotNetRuntimeHealth {
	health := DotNetRuntimeHealth{
		Healthy:          true,
		RuntimeVersion:   runtimeVersion,
		RepairSuggestion: "点击面板中的“修复 .NET 环境”即可清理混装并重装运行时。",
	}

	dotnetPath, err := exec.LookPath("dotnet")
	if err != nil {
		health.Healthy = false
		health.IssueType = "missing-dotnet"
		health.Message = fmt.Sprintf("未找到 dotnet 命令，需要先安装 .NET %s", runtimeVersion)
		if _, repo, _ := detectSupportedDotNetRepo(); repo == debianDotNetRepo && isDotNetRuntimePackageInstalled(runtimeVersion) {
			health.NeedsRepair = true
			health.Message = fmt.Sprintf("检测到 .NET %s 包已安装，但未找到 dotnet 命令，请先修复 .NET 环境。", runtimeVersion)
		}
		return health
	}
	health.DetectedDotnet = dotnetPath

	if resolvedPath, resolveErr := filepath.EvalSymlinks(dotnetPath); resolveErr == nil {
		health.DetectedRoot = filepath.Dir(resolvedPath)
	}

	hasRuntime, runtimesOutput, runtimeErr := checkSpecificDotNetRuntime(runtimeVersion)
	if runtimeErr == nil {
		health.Runtimes = strings.TrimSpace(runtimesOutput)
	}

	if hasRuntime {
		return health
	}

	altRoots := []string{"/usr/share/dotnet", "/usr/lib/dotnet"}
	var altRuntimeLocations []string
	for _, root := range altRoots {
		candidate := filepath.Join(root, "shared", "Microsoft.NETCore.App")
		entries, err := os.ReadDir(candidate)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() && matchesDotNetRuntimeVersion(entry.Name(), runtimeVersion) {
				altRuntimeLocations = append(altRuntimeLocations, filepath.Join(candidate, entry.Name()))
			}
		}
	}

	if len(altRuntimeLocations) > 0 || isDotNetRuntimePackageInstalled(runtimeVersion) {
		health.Healthy = false
		health.NeedsRepair = true
		health.IssueType = "mixed-packages"
		health.Message = fmt.Sprintf("检测到 .NET %s 包已安装，但当前 dotnet 无法识别，系统可能存在 .NET 源混装。", runtimeVersion)
		if len(altRuntimeLocations) > 0 {
			health.Message += fmt.Sprintf(" 发现运行时目录：%s", strings.Join(altRuntimeLocations, ", "))
		}
		return health
	}

	health.Healthy = false
	health.NeedsRepair = false
	health.IssueType = "missing-runtime"
	health.Message = fmt.Sprintf("当前未检测到 .NET %s 运行时。", runtimeVersion)
	return health
}

func isDotNetRuntimePackageInstalled(runtimeVersion string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	output, err := runCommandWithOutput("dpkg-query", "-W", "-f=${Status}", "dotnet-runtime-"+runtimeVersion)
	return err == nil && strings.TrimSpace(output) == "install ok installed"
}

func installDotNetRuntime(gameType, runtimeVersion string) error {
	return installDotNetRuntimeForAction(gameType, "install", runtimeVersion)
}

func installDotNetRuntimeForAction(gameType, action, runtimeVersion string) error {
	sendProgress := func(message string, progress int) {
		sendGameRuntimeProgress(gameType, action, message, progress)
	}
	fmt.Printf("[.NET %s] 开始检测...\n", runtimeVersion)
	health := assessDotNetRuntimeHealth(runtimeVersion)
	if health.NeedsRepair {
		return fmt.Errorf("%s | repair=required", health.Message)
	}
	if health.Healthy {
		fmt.Printf("[.NET %s] 已安装，跳过\n", runtimeVersion)
		sendProgress(fmt.Sprintf("已安装 .NET %s", runtimeVersion), 93)
		return nil
	}

	fmt.Printf("[.NET %s] %s\n", runtimeVersion, health.Message)

	info, repoName, err := detectSupportedDotNetRepo()
	if err != nil {
		errMsg := fmt.Sprintf("当前系统暂不支持自动安装 .NET %s: %v", runtimeVersion, err)
		sendProgress(errMsg, 93)
		return fmt.Errorf("%s | 手动安装：%s", errMsg, buildManualDotNetInstallCommand(runtimeVersion, ""))
	}

	runner, err := newDotNetPackageCommandRunner(gameType, action, buildManualDotNetInstallCommand(runtimeVersion, repoName))
	if err != nil {
		return err
	}
	if repoName == debianDotNetRepo {
		return installDebianDotNetRuntime(runner, action, runtimeVersion)
	}

	systemLabel := fmt.Sprintf("%s %s", strings.ToLower(info.ID), info.VersionID)
	fmt.Printf("[.NET %s] 检测到系统: %s, 使用源: %s\n", runtimeVersion, systemLabel, repoName)
	if err := runUbuntuDotNetInstallSteps(runner, systemLabel, repoName, runtimeVersion); err != nil {
		return err
	}

	hasRuntime, runtimesOutput, err := checkSpecificDotNetRuntime(runtimeVersion)
	if err != nil {
		return fmt.Errorf("安装后验证 .NET %s 失败 | system=%s | repo=%s | err=%v | manual=%s",
			runtimeVersion, systemLabel, repoName, err, buildManualDotNetInstallCommand(runtimeVersion, repoName))
	}
	if !hasRuntime {
		return fmt.Errorf("安装后仍未检测到 .NET %s | system=%s | repo=%s | runtimes=%s | manual=%s",
			runtimeVersion, systemLabel, repoName, strings.TrimSpace(runtimesOutput), buildManualDotNetInstallCommand(runtimeVersion, repoName))
	}

	fmt.Printf("[.NET %s] 安装成功\n", runtimeVersion)
	sendProgress(fmt.Sprintf(".NET %s 安装成功", runtimeVersion), 93)
	return nil
}

func runUbuntuDotNetInstallSteps(runner *packageCommandRunner, systemLabel, repoName, runtimeVersion string) error {
	stepFailure := func(stepErr error, failure, output string) error {
		if actionErr, ok := asPackageCommandActionError(stepErr); ok {
			return actionErr
		}
		return fmt.Errorf("%s | system=%s | repo=%s | output=%s | manual=%s",
			failure, systemLabel, repoName, strings.TrimSpace(output), runner.manual)
	}

	runner.report(fmt.Sprintf("检测到系统 %s，准备安装 .NET %s", systemLabel, runtimeVersion), 91)
	if output, err := ensureAddAptRepository(runner, 91); err != nil {
		return stepFailure(err, "安装 software-properties-common 失败", output)
	}

	runner.report("正在添加 Ubuntu .NET backports 源", 91)
	if output, err := runner.run(91, "添加 Ubuntu .NET backports 源", "add-apt-repository", "-y", "--no-update", repoName); err != nil {
		return stepFailure(err, "添加 Ubuntu .NET backports 源失败", output)
	}

	runner.report(fmt.Sprintf("已添加 %s 源，更新软件包列表...", repoName), 92)
	updateWarning, output, err := runner.refreshDotNetPackageLists(92, "更新软件包列表", dotNetAptSourcesForRepo(repoName))
	if err != nil {
		return stepFailure(err, dotNetAptUpdateFailure, output)
	}

	runner.report(fmt.Sprintf("正在安装 .NET %s Runtime...", runtimeVersion), 93)
	if output, err := runner.run(93, fmt.Sprintf("安装 .NET %s Runtime", runtimeVersion), "apt-get", "install", "-y", "dotnet-runtime-"+runtimeVersion); err != nil {
		return stepFailure(err, fmt.Sprintf("安装 .NET %s 失败", runtimeVersion)+aptUpdateWarningHint(updateWarning), output)
	}
	return nil
}

// ensureAddAptRepository installs software-properties-common, which provides
// add-apt-repository, only when that command is missing. Ubuntu server images
// ship it. Skipping the install matters on a system whose packages have unmet
// dependencies, for example after a failed install of mixed Microsoft and
// Ubuntu .NET packages: apt refuses every install until that is fixed, and
// the repair would stop here, while the steps that follow (adding the PPA,
// refreshing the lists, removing the old .NET packages) still work and the
// removal clears the broken .NET packages. If apt still refuses a step, the
// runner says to run "apt --fix-broken install" (isAptUnmetDependenciesError).
func ensureAddAptRepository(runner *packageCommandRunner, progress int) (string, error) {
	if runner.hasCommand("add-apt-repository") {
		runner.report("已有 add-apt-repository，跳过安装 software-properties-common", progress)
		return "", nil
	}
	runner.report("准备 Ubuntu .NET 软件源，正在安装 software-properties-common", progress)
	return runner.run(progress, "安装 software-properties-common", "apt-get", "install", "-y", "--no-install-recommends", "software-properties-common")
}

// The apt configuration files of the repair are replaceable in tests, which
// must not touch the host's /etc/apt.
var (
	writeDotNetBackportsPreferenceFile = writeDotNetBackportsPreference
	removeMicrosoftDotNetSourceFiles   = func() {
		for _, sourceFile := range []string{
			"/etc/apt/sources.list.d/microsoft-prod.list",
			"/etc/apt/sources.list.d/microsoft-prod.sources",
		} {
			_ = os.Remove(sourceFile)
		}
	}
)

// runUbuntuDotNetRepairSteps reinstalls .NET 6/8/9 from the Ubuntu backports
// PPA in place of packages from the Microsoft repository. Every step that can
// fail because a source is unreachable runs before the installed runtimes are
// removed: the PPA is added and the package lists are refreshed first, so such
// a failure stops the repair while the current runtimes, which rooms of other
// server types may still be using, keep working.
func runUbuntuDotNetRepairSteps(runner *packageCommandRunner, repoName string) error {
	// Errors that already say what to do (time limit, interrupted dpkg, unmet
	// dependencies) are returned as is; other failures keep the command output
	// for diagnosis.
	stepError := func(stepErr error, failure, output string) error {
		if actionErr, ok := asPackageCommandActionError(stepErr); ok {
			return actionErr
		}
		return fmt.Errorf("%s | output=%s", failure, strings.TrimSpace(output))
	}

	runner.report("移除冲突的 Microsoft .NET 源配置", 10)
	if output, stepErr := runner.run(10, "移除 packages-microsoft-prod", "dpkg", "-r", "packages-microsoft-prod"); stepErr != nil {
		if actionErr, ok := asPackageCommandActionError(stepErr); ok {
			return actionErr
		}
		trimmed := strings.TrimSpace(output)
		if trimmed != "" && !strings.Contains(trimmed, "is not installed") && !strings.Contains(trimmed, "没有安装") {
			runner.report("packages-microsoft-prod 未完全移除，继续清理源文件", 12)
		}
	}
	removeMicrosoftDotNetSourceFiles()

	if output, stepErr := ensureAddAptRepository(runner, 18); stepErr != nil {
		return stepError(stepErr, "安装 software-properties-common 失败", output)
	}

	runner.report("添加 Ubuntu .NET backports 源", 24)
	if output, stepErr := runner.run(24, "添加 Ubuntu .NET backports 源", "add-apt-repository", "-y", "--no-update", repoName); stepErr != nil {
		return stepError(stepErr, fmt.Sprintf("添加 %s 失败", repoName), output)
	}

	runner.report("写入 .NET 源保护规则", 30)
	if err := writeDotNetBackportsPreferenceFile(); err != nil {
		return fmt.Errorf("写入 .NET 源保护规则失败: %v", err)
	}

	runner.report("更新软件包列表", 40)
	updateWarning, output, err := runner.refreshDotNetPackageLists(40, "更新软件包列表", dotNetAptSourcesForRepo(repoName))
	if err != nil {
		return stepError(err, dotNetAptUpdateFailure+"。已安装的 .NET 运行时尚未改动", output)
	}

	runner.report("清理旧的 .NET 包", 55)
	if output, stepErr := runner.run(55, "卸载旧 .NET 运行时", "apt-get", "remove", "-y", "dotnet*", "aspnet*", "netstandard*"); stepErr != nil {
		return stepError(stepErr, "卸载旧 .NET 包失败", output)
	}

	runner.report("执行自动清理", 62)
	if output, stepErr := runner.run(62, "清理无用依赖", "apt-get", "autoremove", "-y"); stepErr != nil {
		if actionErr, ok := asPackageCommandActionError(stepErr); ok {
			return actionErr
		}
		log.Printf("[修复] autoremove 警告: %v\n%s", stepErr, output)
	}

	runner.report("重新安装 .NET 6/8/9 运行时", 72)
	if output, stepErr := runner.run(72, "安装 .NET 6/8/9 运行时", "apt-get", "install", "-y", "dotnet-runtime-6.0", "dotnet-runtime-8.0", "dotnet-runtime-9.0"); stepErr != nil {
		return stepError(stepErr, "安装 .NET 运行时失败"+aptUpdateWarningHint(updateWarning), output)
	}
	return nil
}

// dotNetAptUpdateFailure explains a failed refresh: a .NET source (or an
// error that names no source) failed, see refreshDotNetPackageLists.
const dotNetAptUpdateFailure = "apt-get update 失败（.NET 软件源无法更新，或软件源出现了其他错误），请按 output 中的 E: 行修复后重试；.NET 源访问不畅时可设置 " + dotNetProxyEnv

func checkSpecificDotNetRuntime(runtimeVersion string) (bool, string, error) {
	cmd := exec.Command("dotnet", "--list-runtimes")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return false, string(output), err
	}
	outputStr := string(output)
	return hasDotNetRuntime(outputStr, runtimeVersion), outputStr, nil
}

func hasDotNetRuntime(output, runtimeVersion string) bool {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "Microsoft.NETCore.App" && matchesDotNetRuntimeVersion(fields[1], runtimeVersion) {
			return true
		}
	}
	return false
}

func matchesDotNetRuntimeVersion(version, required string) bool {
	return version == required || strings.HasPrefix(version, required+".")
}

func detectSupportedDotNetRepo() (LinuxDistroInfo, string, error) {
	info, err := detectLinuxDistroInfo()
	if err != nil {
		return LinuxDistroInfo{}, "", err
	}

	repo, err := dotNetRepoForDistro(info)
	return info, repo, err
}

func dotNetRepoForDistro(info LinuxDistroInfo) (string, error) {
	switch strings.ToLower(info.ID) {
	case "debian":
		if info.VersionID == "12" {
			return debianDotNetRepo, nil
		}
	case "ubuntu":
		if info.VersionID == "22.04" || info.VersionID == "24.04" {
			return "ppa:dotnet/backports", nil
		}
	}
	return "", fmt.Errorf("仅支持 Debian 12 和 Ubuntu 22.04/24.04，当前系统为 %s %s", info.ID, info.VersionID)
}

func detectLinuxDistroInfo() (LinuxDistroInfo, error) {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return LinuxDistroInfo{}, err
	}

	info := LinuxDistroInfo{}
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		key := parts[0]
		value := strings.Trim(parts[1], `"`)
		switch key {
		case "ID":
			info.ID = value
		case "VERSION_ID":
			info.VersionID = value
		case "VERSION_CODENAME":
			info.VersionCodename = value
		}
	}

	if info.ID == "" || info.VersionID == "" {
		return info, fmt.Errorf("无法从 /etc/os-release 解析系统版本")
	}

	return info, nil
}

func runCommandWithOutput(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func sendGameRuntimeProgress(gameType, action, message string, progress int) {
	switch action {
	case "repair":
		sendRepairProgress(gameType, message, progress)
	case "update":
		sendUpdateProgress(gameType, message, progress)
	default:
		sendInstallProgress(gameType, message, progress)
	}
}

func isPackageManagerLockError(output string) bool {
	lockMarkers := []string{
		"Could not get lock /var/lib/dpkg/lock-frontend",
		"Unable to acquire the dpkg frontend lock",
		"Could not get lock /var/lib/dpkg/lock",
		"Could not get lock /var/lib/apt/lists/lock",
		"Could not get lock /var/cache/apt/archives/lock",
		"Unable to lock the administration directory",
		"Unable to lock directory /var/lib/apt/lists/",
		"Unable to lock directory /var/cache/apt/archives/",
		"Waiting for cache lock",
		"is another process using it?",
	}
	for _, marker := range lockMarkers {
		if strings.Contains(output, marker) {
			return true
		}
	}
	return false
}

func buildManualDotNetInstallCommand(runtimeVersion, repoName string) string {
	if repoName == "" {
		_, repoName, _ = detectSupportedDotNetRepo()
	}
	if repoName == debianDotNetRepo {
		return fmt.Sprintf("按照 https://learn.microsoft.com/dotnet/core/install/linux-debian 添加 Debian 12 Microsoft 软件源，然后执行 sudo apt-get update && sudo apt-get install -y dotnet-runtime-%s", runtimeVersion)
	}
	if repoName == "" {
		return fmt.Sprintf("请按 https://learn.microsoft.com/dotnet/core/install/linux 的发行版说明安装 .NET %s", runtimeVersion)
	}
	return fmt.Sprintf("sudo apt-get install -y software-properties-common && sudo add-apt-repository -y %s && sudo apt-get update && sudo apt-get install -y dotnet-runtime-%s", repoName, runtimeVersion)
}

func writeDotNetBackportsPreference() error {
	preferencePath := "/etc/apt/preferences.d/terraria-panel-dotnet.pref"
	preferenceContent := strings.Join([]string{
		"Package: dotnet* aspnet* netstandard*",
		"Pin: origin packages.microsoft.com",
		"Pin-Priority: -10",
		"",
	}, "\n")
	return os.WriteFile(preferencePath, []byte(preferenceContent), 0644)
}
