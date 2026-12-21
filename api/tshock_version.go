package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"terraria-panel/config"

	"github.com/gin-gonic/gin"
)

type tshockVersionDetection struct {
	Version    string
	RawVersion string
	Detected   bool
	Message    string
}

const tshockInstallCompleteMarker = ".tshock_install_complete"

var tshockRequiredCoreFiles = []string{
	"ServerPlugins/TShockAPI.dll",
	"ServerPlugins/TShockAPI.deps.json",
}

// tshockRuntimeInstalled checks the .NET runtime of an installed TShock; see
// checkRequiredDotNetRuntime. Tests replace it.
var tshockRuntimeInstalled = checkRequiredDotNetRuntime

// tshockStateRuntimeCheckTimedOut is the installation state of a verified
// TShock core whose .NET runtime could not be checked because dotnet did not
// answer in time. Like "runtime-missing" it is not installed, but it does not
// claim that the runtime is missing.
const tshockStateRuntimeCheckTimedOut = "runtime-check-timeout"

type tshockInstallationDetection struct {
	State           string
	Version         string
	RawVersion      string
	Installed       bool
	Complete        bool
	RuntimeReady    bool
	VersionDetected bool
	Message         string
}

func DetectTShockVersion(c *gin.Context) {
	installation := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"version":           installation.Version,
			"detected":          installation.VersionDetected,
			"message":           installation.Message,
			"installationState": installation.State,
			"installed":         installation.Installed,
			"complete":          installation.Complete,
			"runtimeReady":      installation.RuntimeReady,
		},
	})
}

// inspectTShockInstallation inspects the TShock installation for an action
// or a page that is not polled: the .NET runtime is checked by running dotnet
// now (dotnetRuntimeCheckNow).
func inspectTShockInstallation(tshockPath string) tshockInstallationDetection {
	return inspectTShockInstallationWith(tshockPath, dotnetRuntimeCheckNow)
}

func inspectTShockInstallationWith(tshockPath string, runtimeCheck dotnetRuntimeCheckMode) tshockInstallationDetection {
	info, err := os.Stat(tshockPath)
	if err != nil || !info.IsDir() {
		return tshockInstallationDetection{
			State:   "not-installed",
			Version: "unknown",
			Message: "未检测到 TShock 安装目录",
		}
	}

	if !hasInstalledTShockBinary(tshockPath) {
		// The panel creates this directory at startup, and a keep-data
		// uninstall leaves the user's data in it. Neither is a leftover of a
		// failed install that should be offered for removal.
		if dataOnly, hasData := inspectTShockDataOnlyDirectory(tshockPath); dataOnly {
			if !hasData {
				return tshockInstallationDetection{
					State:   "not-installed",
					Version: "unknown",
					Message: "未检测到 TShock 安装：目录中没有 TShock 程序文件",
				}
			}
			return tshockInstallationDetection{
				State:   "data-kept",
				Version: "unknown",
				Message: "检测到保留的 TShock 数据（配置、数据库、地图或插件），没有 TShock 程序文件；安装 TShock 5 或 6 时会继续使用这些数据。",
			}
		}
		return tshockInstallationDetection{
			State:   "incomplete",
			Version: "unknown",
			Message: "检测到 TShock 目录残留，但缺少可启动的 TShock.Server 核心文件。可以重新安装或卸载残留目录。",
		}
	}

	version := detectInstalledTShockVersion(tshockPath)
	if missing := missingTShockCoreFiles(tshockPath); len(missing) > 0 {
		versionLabel := version.Version
		if !version.Detected {
			versionLabel = "unknown"
		}
		return tshockInstallationDetection{
			State:           "incomplete",
			Version:         versionLabel,
			RawVersion:      version.RawVersion,
			VersionDetected: version.Detected,
			Message:         fmt.Sprintf("检测到 TShock 目录残留，但缺少或无效的核心文件：%s。请重新安装或卸载残留目录。", strings.Join(missing, ", ")),
		}
	}

	if !version.Detected || version.Version == "unknown" {
		return tshockInstallationDetection{
			State:   "unverified",
			Version: "unknown",
			Message: version.Message + "。请重新安装或先卸载残留目录。",
		}
	}

	requiredRuntime := getRequiredDotNetRuntime(version.Version)
	runtimeReady, runtimeErr := tshockRuntimeInstalled(requiredRuntime, runtimeCheck)
	if errors.Is(runtimeErr, errStatusCommandTimedOut) {
		return tshockInstallationDetection{
			State:           tshockStateRuntimeCheckTimedOut,
			Version:         version.Version,
			RawVersion:      version.RawVersion,
			RuntimeReady:    false,
			VersionDetected: true,
			Message:         version.Message + "，但 .NET " + requiredRuntime + " Runtime 检查超时：dotnet --list-runtimes 没有及时返回，暂时无法确认运行时是否就绪（这不表示缺少运行时）。请稍后重试；如果一直超时，请检查 dotnet 安装，例如是否位于无响应的网络挂载上。",
		}
	}
	if !runtimeReady {
		return tshockInstallationDetection{
			State:           "runtime-missing",
			Version:         version.Version,
			RawVersion:      version.RawVersion,
			RuntimeReady:    false,
			VersionDetected: true,
			Message:         version.Message + "，但缺少 .NET " + requiredRuntime + " Runtime，安装尚未完成。可以在「游戏安装」页重新安装 TShock " + version.Version + " 补装运行时，或卸载 TShock " + version.Version + " 后改装其他版本。",
		}
	}

	if tshockInstallCompleteMarkerMatches(tshockPath, version.RawVersion) {
		return tshockInstallationDetection{
			State:           "installed",
			Version:         version.Version,
			RawVersion:      version.RawVersion,
			Installed:       true,
			Complete:        true,
			RuntimeReady:    true,
			VersionDetected: true,
			Message:         version.Message + "，核心文件、版本标记和所需 Runtime 已验证。",
		}
	}

	// Existing installations from earlier panel versions did not have the
	// completion marker. They remain usable once the core, version and runtime
	// are all verified, but the UI can distinguish them from a staged install.
	return tshockInstallationDetection{
		State:           "legacy-installed",
		Version:         version.Version,
		RawVersion:      version.RawVersion,
		Installed:       true,
		RuntimeReady:    true,
		VersionDetected: true,
		Message:         version.Message + "，核心文件和 Runtime 已验证；本面板的完成标记缺失或与当前版本不一致。",
	}
}

// A single shared directory can contain only one TShock major version. Keep
// the installation result scoped to the card/request being rendered so a
// detected TShock 6 install cannot make the TShock 5 card look installed.
func tshockInstallationForTarget(detection tshockInstallationDetection, expectedMajor string) tshockInstallationDetection {
	verifiedCore := detection.Installed || detection.State == "runtime-missing" || detection.State == tshockStateRuntimeCheckTimedOut
	if expectedMajor == "" || !verifiedCore || detection.Version == "unknown" || detection.Version == expectedMajor {
		return detection
	}

	message := "当前检测到 TShock " + detection.Version + "，此卡片对应 TShock " + expectedMajor + "；两个版本共享同一目录，只能安装一个，请先在 TShock " + detection.Version + " 卡片上卸载。"
	if detection.State == tshockStateRuntimeCheckTimedOut {
		// That card cannot offer an uninstall until the check answers.
		message = "当前检测到 TShock " + detection.Version + "，此卡片对应 TShock " + expectedMajor + "；两个版本共享同一目录，只能安装一个。TShock " + detection.Version + " 的 .NET 运行时检查暂时超时，请稍后刷新页面；检查恢复后可在 TShock " + detection.Version + " 卡片上卸载。"
	}
	return tshockInstallationDetection{
		State:           "conflict",
		Version:         detection.Version,
		RawVersion:      detection.RawVersion,
		RuntimeReady:    detection.RuntimeReady,
		VersionDetected: detection.VersionDetected,
		Message:         message,
	}
}

// tshockUnavailableResponse returns the HTTP status and the error message
// for refusing an action that needs a usable TShock installation. A runtime
// check that timed out is a temporary failure, not an unfinished install.
func tshockUnavailableResponse(installation tshockInstallationDetection) (int, string) {
	if installation.State == tshockStateRuntimeCheckTimedOut {
		return http.StatusServiceUnavailable, installation.Message
	}
	return http.StatusConflict, "TShock 安装尚未完成：" + installation.Message
}

func tshockInstallConflict(gameType string) string {
	detection := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
	target := tshockInstallationForTarget(detection, strings.TrimPrefix(gameType, "tshock"))
	if target.State == "conflict" {
		return target.Message
	}
	return ""
}

func tshockInstallCompleteMarkerMatches(tshockPath, expectedVersion string) bool {
	raw, ok := readTrimmedFile(filepath.Join(tshockPath, tshockInstallCompleteMarker))
	return ok && trimReleaseVersion(raw) == trimReleaseVersion(expectedVersion)
}

func writeTShockInstallCompleteMarker(tshockPath, version string) error {
	if normalizeTShockMajor(version) == "unknown" {
		return os.ErrInvalid
	}
	return os.WriteFile(filepath.Join(tshockPath, tshockInstallCompleteMarker), []byte(strings.TrimSpace(version)+"\n"), 0644)
}

func detectInstalledTShockVersion(tshockPath string) tshockVersionDetection {
	panelVersion, _ := readTrimmedFile(filepath.Join(tshockPath, ".tshock_version"))
	officialVersion, _ := readTrimmedFile(filepath.Join(tshockPath, "TShock.version.txt"))
	manifestVersion, manifestConflict := readTShockManifestVersion(tshockPath)
	officialMajor := normalizeTShockMajor(officialVersion)
	manifestMajor := normalizeTShockMajor(manifestVersion)
	if manifestConflict || (officialMajor != "unknown" && manifestMajor != "unknown" && officialMajor != manifestMajor) {
		return tshockVersionDetection{
			Version: "unknown",
			Message: "TShock 程序包的版本信息互相冲突，无法可靠区分 TShock 5 / 6",
		}
	}

	// On-disk package metadata describes the actual installed binaries. An
	// older panel marker can survive a manual copy or an interrupted upgrade.
	if manifestMajor != "unknown" {
		return detectedTShockVersion(manifestVersion, "官方程序包 ServerPlugins/TShockAPI.deps.json")
	}
	if officialMajor != "unknown" {
		return detectedTShockVersion(officialVersion, "官方版本文件 TShock.version.txt")
	}
	if isUsableTShockFile(filepath.Join(tshockPath, "TShock.Compatibility.dll")) {
		if normalizeTShockMajor(panelVersion) == "6" {
			return detectedTShockVersion(panelVersion, "官方兼容组件 TShock.Compatibility.dll 与版本标记文件")
		}
		return detectedTShockVersion("6", "官方兼容组件 TShock.Compatibility.dll")
	}

	if panelMajor := normalizeTShockMajor(panelVersion); panelMajor != "unknown" {
		if completion, ok := readTrimmedFile(filepath.Join(tshockPath, tshockInstallCompleteMarker)); ok {
			completionMajor := normalizeTShockMajor(completion)
			if completionMajor != "unknown" && completionMajor != panelMajor {
				return tshockVersionDetection{
					Version: "unknown",
					Message: "TShock 版本标记与安装完成标记互相冲突，无法可靠区分 TShock 5 / 6",
				}
			}
		}
		return detectedTShockVersion(panelVersion, "版本标记文件 .tshock_version")
	}
	if hasInstalledTShockBinary(tshockPath) {
		return tshockVersionDetection{
			Version: "unknown",
			Message: "检测到 TShock 程序文件，但缺少官方版本标记，无法可靠区分 TShock 5 / 6",
		}
	}
	return tshockVersionDetection{Version: "unknown", Message: "未检测到 TShock 安装或官方版本标记"}
}

func detectedTShockVersion(raw, source string) tshockVersionDetection {
	major := normalizeTShockMajor(raw)
	return tshockVersionDetection{
		Version:    major,
		RawVersion: raw,
		Detected:   true,
		Message:    formatDetectedVersionMessage(major, raw, source),
	}
}

func readTShockManifestVersion(tshockPath string) (version string, conflict bool) {
	data, err := os.ReadFile(filepath.Join(tshockPath, "ServerPlugins", "TShockAPI.deps.json"))
	if err != nil {
		return "", false
	}
	var manifest struct {
		Libraries map[string]struct {
			Type string
		}
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", false
	}
	for library, info := range manifest.Libraries {
		candidate, match := strings.CutPrefix(library, "TShockAPI/")
		if !match || info.Type != "project" || normalizeTShockMajor(candidate) == "unknown" {
			continue
		}
		if version != "" && version != candidate {
			return "", true
		}
		version = candidate
	}
	return version, false
}

func normalizeTShockMajor(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "v")
	raw = strings.TrimPrefix(raw, "V")

	switch {
	case raw == "5", strings.HasPrefix(raw, "5."):
		return "5"
	case raw == "6", strings.HasPrefix(raw, "6."):
		return "6"
	default:
		return "unknown"
	}
}

func formatDetectedVersionMessage(version, raw, source string) string {
	if raw == "" {
		return "检测到 TShock " + version + "（通过" + source + "）"
	}

	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "v")
	raw = strings.TrimPrefix(raw, "V")
	if raw == version {
		return "检测到 TShock " + version + "（通过" + source + "）"
	}
	return "检测到 TShock " + version + "（版本 " + raw + "，通过" + source + "）"
}

func readTrimmedFile(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	value := strings.TrimSpace(string(data))
	if value == "" {
		return "", false
	}
	return value, true
}

func hasInstalledTShockBinary(tshockPath string) bool {
	candidates := []string{
		"TShock.Server.exe",
		"TShock.Server",
		"TShock.Server.dll",
	}

	for _, candidate := range candidates {
		if isUsableTShockFile(filepath.Join(tshockPath, candidate)) {
			return true
		}
	}

	return false
}

// tshockUserDataDirectories hold user data inside the shared TShock directory.
// copyTShockUserData carries them, custom plugins and the root data files
// (isTShockRootDataFile) over to a new install or a keep-data uninstall.
// backups is where TShock's backup manager writes world backups.
var tshockUserDataDirectories = []string{"tshock", "Worlds", "backups"}

// tshockRootDataFileNames are the files TShockAPI keeps in its save path
// (TShock.SavePath, set by -configpath). The plugin server starts TShock with
// "-configpath servers/tshock", so they sit in the root of that directory.
var tshockRootDataFileNames = []string{
	"config.json", "sscconfig.json", "motd.txt", "rules.txt", "whitelist.txt", "setup.lock", "setup-code.txt",
}

// isTShockRootDataFile reports whether a file in the root of a TShock
// directory is user data: a world file, one of TShockAPI's own save-path files,
// a SQLite database (tshock.sqlite or a custom SqliteDBPath) with its journal
// files, or a plugin's JSON config, which plugins conventionally write next to
// config.json. The official packages put only program files in that root
// (TShock.Server, TShock.Installer, GeoIP.dat, TShock.version.txt and, on
// Windows, assemblies with their .deps.json and .runtimeconfig.json files),
// and none of them match.
func isTShockRootDataFile(name string) bool {
	lower := strings.ToLower(name)
	if isTShockWorldFile(lower) || slices.Contains(tshockRootDataFileNames, lower) {
		return true
	}
	for _, suffix := range []string{".sqlite", ".sqlite-journal", ".sqlite-wal", ".sqlite-shm"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	if strings.HasSuffix(lower, ".deps.json") || strings.Contains(lower, ".runtimeconfig.") {
		return false
	}
	return strings.HasSuffix(lower, ".json") && !strings.HasPrefix(lower, ".")
}

// isTShockDataOnlyDirectory reports whether a top-level folder may exist in a
// TShock directory without program files: the user data folders, ServerPlugins
// (custom plugins), and logs and backups, which the panel creates at startup
// together with ServerPlugins.
func isTShockDataOnlyDirectory(name string) bool {
	switch name {
	case "ServerPlugins", "logs", "backups":
		return true
	}
	return slices.Contains(tshockUserDataDirectories, name)
}

// inspectTShockDataOnlyDirectory reports whether a TShock directory holds
// nothing but those folders and root data files (isTShockRootDataFile), which
// is what the panel creates at startup and what a keep-data uninstall leaves,
// and whether any of them contains a file other than a panel log. Anything
// else, such as a version marker or the official TShockAPI plugin, is a
// program file of a partial install.
func inspectTShockDataOnlyDirectory(tshockPath string) (dataOnly, hasData bool) {
	entries, err := os.ReadDir(tshockPath)
	if err != nil {
		return false, false
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && isTShockRootDataFile(name) {
			hasData = true
			continue
		}
		path := filepath.Join(tshockPath, name)
		// Stat follows a symlinked data folder, e.g. Worlds on another disk.
		if info, err := os.Stat(path); err != nil || !info.IsDir() || !isTShockDataOnlyDirectory(name) {
			return false, false
		}
		if name == "ServerPlugins" && hasOfficialTShockPluginFiles(path) {
			return false, false
		}
		if name != "logs" && directoryHasFiles(path) {
			hasData = true
		}
	}
	return true, hasData
}

func isTShockWorldFile(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".wld") || strings.HasSuffix(lower, ".twld")
}

// isOfficialTShockPluginFile reports whether a file in the root of
// ServerPlugins belongs to the official TShock package rather than a custom
// plugin.
func isOfficialTShockPluginFile(name string) bool {
	switch strings.ToLower(name) {
	case "tshockapi.dll", "tshockapi.deps.json", "tshockapi.pdb", "tshockapi.xml":
		return true
	}
	return false
}

func hasOfficialTShockPluginFiles(pluginsDir string) bool {
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if isOfficialTShockPluginFile(entry.Name()) {
			return true
		}
	}
	return false
}

// directoryHasFiles reports whether dir contains anything but empty folders.
// Content that cannot be read counts as a file.
func directoryHasFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func missingTShockCoreFiles(tshockPath string) []string {
	missing := make([]string, 0, len(tshockRequiredCoreFiles))
	for _, relativePath := range tshockRequiredCoreFiles {
		if !isUsableTShockFile(filepath.Join(tshockPath, relativePath)) {
			missing = append(missing, relativePath)
		}
	}
	return missing
}

func validateTShockCoreFiles(tshockPath string) error {
	missing := missingTShockCoreFiles(tshockPath)
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("TShock 安装包不完整：缺少或无效的核心插件文件：%s", strings.Join(missing, ", "))
}

func isUsableTShockFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func installedTShockBinaryPath(tshockPath string) string {
	for _, candidate := range []string{
		"TShock.Server.exe",
		"TShock.Server",
		"TShock.Server.dll",
	} {
		if isUsableTShockFile(filepath.Join(tshockPath, candidate)) {
			return filepath.Join(tshockPath, candidate)
		}
	}
	return ""
}

func copyMissingTShockCoreFiles(sourceDir, targetDir string) error {
	sourceBinary := installedTShockBinaryPath(sourceDir)
	if sourceBinary == "" {
		return fmt.Errorf("共享 TShock 目录缺少或无效的 TShock.Server 核心文件")
	}

	relativePaths := []string{filepath.Base(sourceBinary)}
	relativePaths = append(relativePaths, tshockRequiredCoreFiles...)
	for _, relativePath := range relativePaths {
		sourcePath := filepath.Join(sourceDir, relativePath)
		if !isUsableTShockFile(sourcePath) {
			return fmt.Errorf("共享 TShock 目录缺少或无效的核心文件：%s", relativePath)
		}
		targetPath := filepath.Join(targetDir, relativePath)
		if isUsableTShockFile(targetPath) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
			return fmt.Errorf("创建 TShock 核心文件目录失败：%s：%w", relativePath, err)
		}
		if err := copyFile(sourcePath, targetPath); err != nil {
			return fmt.Errorf("补齐 TShock 核心文件失败：%s：%w", relativePath, err)
		}
	}
	return nil
}
