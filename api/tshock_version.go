package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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

var tshockRuntimeInstalled = isRequiredDotNetRuntimeInstalled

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

func inspectTShockInstallation(tshockPath string) tshockInstallationDetection {
	info, err := os.Stat(tshockPath)
	if err != nil || !info.IsDir() {
		return tshockInstallationDetection{
			State:   "not-installed",
			Version: "unknown",
			Message: "未检测到 TShock 安装目录",
		}
	}

	if !hasInstalledTShockBinary(tshockPath) {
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
	runtimeReady := tshockRuntimeInstalled(requiredRuntime)
	if !runtimeReady {
		return tshockInstallationDetection{
			State:           "runtime-missing",
			Version:         version.Version,
			RawVersion:      version.RawVersion,
			RuntimeReady:    false,
			VersionDetected: true,
			Message:         version.Message + "，但缺少 .NET " + requiredRuntime + " Runtime；安装尚未完成。",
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
	verifiedCore := detection.Installed || detection.State == "runtime-missing"
	if expectedMajor == "" || !verifiedCore || detection.Version == "unknown" || detection.Version == expectedMajor {
		return detection
	}

	return tshockInstallationDetection{
		State:           "conflict",
		Version:         detection.Version,
		RawVersion:      detection.RawVersion,
		RuntimeReady:    detection.RuntimeReady,
		VersionDetected: detection.VersionDetected,
		Message:         "当前检测到 TShock " + detection.Version + "，此卡片对应 TShock " + expectedMajor + "；两个版本共享同一目录，只能安装一个，请先卸载当前版本。",
	}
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
