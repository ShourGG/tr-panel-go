package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"terraria-panel/config"
	"terraria-panel/services"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
	_ "github.com/glebarez/go-sqlite"
)

type TShockBootstrapStatus struct {
	Installed     bool     `json:"installed"`
	RuntimeReady  bool     `json:"runtimeReady"`
	ConfigExists  bool     `json:"configExists"`
	StorageType   string   `json:"storageType"`
	DBPath        string   `json:"dbPath"`
	DBExists      bool     `json:"dbExists"`
	SchemaReady   bool     `json:"schemaReady"`
	MissingTables []string `json:"missingTables"`
	ServerRunning bool     `json:"serverRunning"`
	SetupToken    string   `json:"setupToken"`
	SetupStep     string   `json:"setupStep"`
	Hint          string   `json:"hint"`
	TShockVersion string   `json:"tshockVersion"`
	RoomID        int      `json:"roomId"`
	Scope         string   `json:"scope"`
}

type tshockConfigSnapshot struct {
	Settings struct {
		StorageType  string `json:"StorageType"`
		SqliteDBPath string `json:"SqliteDBPath"`
	} `json:"Settings"`
}

var setupTokenRegexp = regexp.MustCompile(`(?i)(/(?:setup|auth)\s+\d+)`)

func GetPluginServerBootstrapStatus(c *gin.Context) {
	// The plugin-server page has always represented the shared TShock
	// installation.  Database pages can opt into a room-owned TShock runtime
	// by passing roomId; never silently fall back to the shared database when a
	// room scope was requested.
	if rawRoomID := strings.TrimSpace(c.Query("roomId")); rawRoomID != "" && rawRoomID != "0" {
		roomID, err := requestedTShockRoomID(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"code":    "TSHOCK_ROOM_ID_INVALID",
				"message": err.Error(),
			})
			return
		}
		status, configErr := getTShockBootstrapStatusForRoom(roomID)
		if configErr != nil {
			c.JSON(http.StatusConflict, gin.H{
				"success": false,
				"code":    "TSHOCK_CONFIG_INVALID",
				"message": "房间 TShock 配置文件解析失败。",
				"data":    status,
			})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    status,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    getTShockBootstrapStatus(),
	})
}

func getTShockBootstrapStatus() TShockBootstrapStatus {
	status := TShockBootstrapStatus{
		Installed:     checkTShockInstalled(),
		StorageType:   "sqlite",
		DBPath:        filepath.Join(services.GetGlobalTShockDir(), "tshock.sqlite"),
		MissingTables: []string{},
		ServerRunning: isPluginServerRunning(),
		TShockVersion: getTShockVersion(),
		Scope:         "plugin-server",
	}

	if status.Installed {
		// A runtime check that timed out counts as not ready.
		status.RuntimeReady, _ = checkRequiredDotNetRuntime(getRequiredDotNetRuntime(status.TShockVersion), dotnetRuntimeCheckNow)
	}

	storageType, dbPath, configExists, configErr := getTShockStorageInfo()
	status.StorageType = storageType
	status.DBPath = dbPath
	status.ConfigExists = configExists

	if storageType == "sqlite" && dbPath != "" {
		status.DBExists = fileExists(dbPath)
	}

	userCount := 0
	if status.StorageType == "sqlite" && status.DBExists {
		status.SchemaReady, status.MissingTables, userCount = inspectSQLiteSchema(dbPath)
	}

	if userCount == 0 {
		status.SetupToken = getLatestSetupToken()
	}

	status.SetupStep, status.Hint = determineBootstrapStep(status, userCount, configErr)
	return status
}

func isPluginServerRunning() bool {
	if p, exists := utils.GetProcess(0); exists && p.IsRunning() {
		return true
	}
	return false
}

func getTShockStorageInfo() (storageType, dbPath string, configExists bool, err error) {
	configPath := filepath.Join(config.ServersDir, "tshock", "config.json")
	defaultDBPath := filepath.Join(services.GetGlobalTShockDir(), "tshock.sqlite")
	return getTShockStorageInfoAt(configPath, defaultDBPath)
}

// getTShockStorageInfoAt resolves a TShock config/database pair for either
// the shared plugin-server instance or a room-scoped instance. TShock stores
// relative SqliteDBPath values beside the config file, so resolving against
// the selected config directory prevents room requests from falling back to
// the shared database accidentally.
func getTShockStorageInfoAt(configPath, defaultDBPath string) (storageType, dbPath string, configExists bool, err error) {
	return getTShockStorageInfoAtWithRoot(configPath, defaultDBPath, "")
}

// getTShockStorageInfoAtWithRoot is the room-scoped variant of
// getTShockStorageInfoAt. A TShock room must not be able to redirect its
// SQLite connection to the shared plugin-server database or an arbitrary
// filesystem path. The global plugin-server path intentionally remains
// unrestricted for backwards compatibility with existing installations.
func getTShockStorageInfoAtWithRoot(configPath, defaultDBPath, rootDir string) (storageType, dbPath string, configExists bool, err error) {
	if rootDir != "" {
		rootInfo, rootErr := os.Lstat(rootDir)
		if rootErr == nil && rootInfo.Mode()&os.ModeSymlink != 0 {
			return "sqlite", "", fileExists(configPath), fmt.Errorf("TShock 房间目录不能是符号链接")
		}
		if rootErr != nil && !os.IsNotExist(rootErr) {
			return "sqlite", "", fileExists(configPath), rootErr
		}
	}

	configExists = fileExists(configPath)
	if !configExists {
		if rootDir == "" {
			return "sqlite", defaultDBPath, false, nil
		}
		if _, rootErr := os.Lstat(rootDir); os.IsNotExist(rootErr) {
			// A not-yet-created room directory cannot contain a redirecting path.
			return "sqlite", defaultDBPath, false, nil
		}
		canonicalPath, validationErr := validateTShockRoomSQLitePath(rootDir, defaultDBPath)
		if validationErr != nil {
			return "sqlite", "", false, fmt.Errorf("TShock SqliteDBPath 无效: %w", validationErr)
		}
		return "sqlite", canonicalPath, false, nil
	}

	data, readErr := os.ReadFile(configPath)
	if readErr != nil {
		return "sqlite", defaultDBPath, configExists, readErr
	}

	var snapshot tshockConfigSnapshot
	if unmarshalErr := json.Unmarshal(data, &snapshot); unmarshalErr != nil {
		return "sqlite", defaultDBPath, configExists, unmarshalErr
	}

	storageType = strings.ToLower(strings.TrimSpace(snapshot.Settings.StorageType))
	if storageType == "" {
		storageType = "sqlite"
	}

	if storageType != "sqlite" {
		return storageType, "", true, nil
	}

	dbPath = strings.TrimSpace(snapshot.Settings.SqliteDBPath)
	if dbPath == "" {
		dbPath = "tshock.sqlite"
	}
	if !filepath.IsAbs(dbPath) {
		// TShock resolves a relative SqliteDBPath beside the config file.
		// Keep this tied to configPath rather than the caller's fallback DB
		// path so the helper remains correct when those directories differ.
		dbPath = filepath.Join(filepath.Dir(configPath), dbPath)
	}
	if rootDir != "" {
		rootPath, rootErr := filepath.Abs(rootDir)
		resolvedPath, pathErr := filepath.Abs(dbPath)
		if rootErr != nil || pathErr != nil {
			if rootErr != nil {
				return storageType, "", true, fmt.Errorf("无法解析 TShock 房间目录: %w", rootErr)
			}
			return storageType, "", true, fmt.Errorf("无法解析 TShock 数据库路径: %w", pathErr)
		}
		canonicalPath, validationErr := validateTShockRoomSQLitePath(rootPath, resolvedPath)
		if validationErr != nil {
			return storageType, "", true, fmt.Errorf("TShock SqliteDBPath 无效: %w", validationErr)
		}
		dbPath = canonicalPath
	}

	return storageType, dbPath, true, nil
}

func validateTShockRoomSQLitePath(rootPath, targetPath string) (string, error) {
	rootPath = filepath.Clean(rootPath)
	rootInfo, err := os.Lstat(rootPath)
	if err != nil {
		return "", err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("TShock 房间目录不能是符号链接")
	}
	if !tshockPathWithinRoot(rootPath, targetPath) {
		return "", fmt.Errorf("TShock SQLite 路径越出房间目录")
	}

	canonicalTarget, ok := canonicalTShockPath(targetPath)
	if !ok {
		return "", fmt.Errorf("无法解析 TShock SQLite 路径")
	}
	if _, err := os.Stat(canonicalTarget); err == nil {
		linkCount, supported, linkErr := tshockFileLinkCount(canonicalTarget)
		if linkErr != nil {
			return "", fmt.Errorf("无法检查 TShock SQLite 文件链接数: %w", linkErr)
		}
		if supported && linkCount != 1 {
			return "", fmt.Errorf("TShock SQLite 文件不能是硬链接")
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return canonicalTarget, nil
}

// tshockPathWithinRoot checks both the lexical path and the canonical path.
// Lexical checks reject ../ and absolute escapes, while canonical resolution
// closes the symlink/junction escape that would otherwise let a room open the
// shared database through a path that appears to be inside its directory.
// The target database may not exist yet, so the nearest existing ancestor is
// resolved and the missing suffix is appended without creating anything.
func tshockPathWithinRoot(rootPath, targetPath string) bool {
	rootPath = filepath.Clean(rootPath)
	targetPath = filepath.Clean(targetPath)
	if relativePath, err := filepath.Rel(rootPath, targetPath); err != nil || relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) || filepath.IsAbs(relativePath) {
		return false
	}

	canonicalRoot, ok := canonicalTShockPath(rootPath)
	if !ok {
		return false
	}
	canonicalTarget, ok := canonicalTShockPath(targetPath)
	if !ok {
		return false
	}
	relativePath, err := filepath.Rel(canonicalRoot, canonicalTarget)
	return err == nil && relativePath != ".." && !strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) && !filepath.IsAbs(relativePath)
}

func canonicalTShockPath(path string) (string, bool) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	absPath = filepath.Clean(absPath)
	current := absPath
	missingSuffix := make([]string, 0, 4)
	for {
		if _, statErr := os.Lstat(current); statErr == nil {
			resolved, evalErr := filepath.EvalSymlinks(current)
			if evalErr != nil {
				return "", false
			}
			resolved, absErr := filepath.Abs(resolved)
			if absErr != nil {
				return "", false
			}
			for index := len(missingSuffix) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, missingSuffix[index])
			}
			return filepath.Clean(resolved), true
		} else if !os.IsNotExist(statErr) {
			return "", false
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", false
		}
		missingSuffix = append(missingSuffix, filepath.Base(current))
		current = parent
	}
}

func getTShockBootstrapStatusForRoom(roomID int) (TShockBootstrapStatus, error) {
	status := getTShockBootstrapStatus()
	status.RoomID = roomID
	status.Scope = "room"
	roomTShockDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock")
	configPath := filepath.Join(roomTShockDir, "config.json")
	defaultDBPath := filepath.Join(roomTShockDir, "tshock.sqlite")
	storageType, dbPath, configExists, configErr := getTShockStorageInfoAtWithRoot(configPath, defaultDBPath, roomTShockDir)

	status.StorageType = storageType
	status.DBPath = dbPath
	status.ConfigExists = configExists
	status.DBExists = storageType == "sqlite" && fileExists(dbPath)
	status.ServerRunning = false
	if process, exists := utils.GetProcess(roomID); exists && process.IsRunning() {
		status.ServerRunning = true
	}
	status.MissingTables = []string{}
	userCount := 0
	if status.DBExists {
		status.SchemaReady, status.MissingTables, userCount = inspectSQLiteSchema(dbPath)
	} else {
		status.SchemaReady = false
	}
	// Setup tokens are emitted by each room's log. Do not reuse the shared
	// plugin-server token when a room-scoped request is being served.
	status.SetupToken = ""
	status.SetupStep, status.Hint = determineBootstrapStep(status, userCount, configErr)
	return status, configErr
}

func inspectSQLiteSchema(dbPath string) (schemaReady bool, missingTables []string, userCount int) {
	db, err := openTShockSQLite(dbPath)
	if err != nil {
		return false, []string{"Users"}, 0
	}
	defer db.Close()

	requiredTables := []string{"Users", "PlayerBans", "Regions", "Warps", "Logs"}
	missingTables = make([]string, 0, len(requiredTables))

	for _, table := range requiredTables {
		if !sqliteTableExists(db, table) {
			missingTables = append(missingTables, table)
		}
	}

	if len(missingTables) == 0 || !containsString(missingTables, "Users") {
		_ = db.QueryRow("SELECT COUNT(*) FROM Users").Scan(&userCount)
	}

	return !containsString(missingTables, "Users"), missingTables, userCount
}

func sqliteTableExists(db *sql.DB, table string) bool {
	var count int
	err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&count)
	return err == nil && count > 0
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func getLatestSetupToken() string {
	if token := extractSetupToken(utils.GetPluginServerOutputBuffer()); token != "" {
		return token
	}

	logFile := config.PluginServerLogFile()
	if !fileExists(logFile) {
		return ""
	}

	tail, err := readFileTail(logFile, 256*1024)
	if err != nil {
		return ""
	}

	return extractSetupToken(tail)
}

func extractSetupToken(text string) string {
	if text == "" {
		return ""
	}
	if marker := strings.LastIndex(text, "========== 服务器启动 =========="); marker >= 0 {
		text = text[marker:]
	}
	matches := setupTokenRegexp.FindAllString(text, -1)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}

func readFileTail(path string, limit int64) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return "", err
	}

	size := info.Size()
	start := int64(0)
	if size > limit {
		start = size - limit
	}

	buf := make([]byte, size-start)
	if _, err := file.ReadAt(buf, start); err != nil {
		return "", err
	}

	return string(buf), nil
}

func getRequiredDotNetRuntime(version string) string {
	if strings.HasPrefix(strings.TrimSpace(version), "6") {
		return "9.0"
	}
	return "6.0"
}

// dotnetRuntimeListProbe runs dotnet --list-runtimes for the TShock runtime
// checks. GET /api/system/info, which the dashboard polls every 5s, makes
// one for every running TShock room, so a stalled dotnet host (for example
// one installed on an unresponsive network mount) must not hold the request;
// see statusCommandProbe and dotnetRuntimeCheckMode.
var dotnetRuntimeListProbe = newStatusCommandProbe("dotnet --list-runtimes", "期间仪表盘不显示 TShock 版本，启动房间、安装等操作仍会重新检查，超时则提示运行时检查超时；请检查 dotnet 安装，例如是否位于无响应的网络挂载上", runStatusCommandCombined)

// dotnetRuntimeCheckMode says how checkRequiredDotNetRuntime runs dotnet
// --list-runtimes.
type dotnetRuntimeCheckMode int

const (
	// dotnetRuntimeCheckNow runs dotnet now, even right after a run timed
	// out (statusCommandProbe.outputNow). Starting, restarting, installing
	// and uninstalling TShock, world generation and the plugin server use
	// it: one slow dashboard poll must not refuse them.
	dotnetRuntimeCheckNow dotnetRuntimeCheckMode = iota
	// dotnetRuntimeCheckPolled fails at once for the retry delay after a run
	// timed out (statusCommandProbe.output). Only GET /api/system/info, which
	// the dashboard polls every 5s, uses it.
	dotnetRuntimeCheckPolled
)

// checkRequiredDotNetRuntime reports whether the .NET runtime required is
// installed; false when dotnet is missing or fails. errStatusCommandTimedOut
// means dotnet did not answer in time, so it is not known whether the runtime
// is installed.
func checkRequiredDotNetRuntime(required string, mode dotnetRuntimeCheckMode) (bool, error) {
	if required == "" {
		return true, nil
	}

	listRuntimes := dotnetRuntimeListProbe.outputNow
	if mode == dotnetRuntimeCheckPolled {
		listRuntimes = dotnetRuntimeListProbe.output
	}
	// exec resolves dotnet on PATH inside the bounded run; a missing dotnet
	// fails the run like before.
	output, err := listRuntimes("dotnet", "--list-runtimes")
	if errors.Is(err, errStatusCommandTimedOut) {
		return false, err
	}
	if err != nil {
		return false, nil
	}

	return strings.Contains(string(output), "Microsoft.NETCore.App "+required), nil
}

func getRuntimeInstallHint(version string) string {
	required := getRequiredDotNetRuntime(version)
	return "请先安装对应的 .NET Runtime：" + buildManualDotNetInstallCommand(required, "")
}

func determineBootstrapStep(status TShockBootstrapStatus, userCount int, configErr error) (string, string) {
	if !status.Installed {
		return "install-required", "请先在安装游戏页面安装 TShock 插件服。"
	}

	if !status.RuntimeReady {
		return "runtime-required", getRuntimeInstallHint(status.TShockVersion)
	}

	if configErr != nil {
		return "config-error", "配置文件解析失败，请检查 config.json 是否损坏。"
	}

	if status.StorageType != "sqlite" {
		return "unsupported-storage", fmt.Sprintf("当前数据库类型为 %s，面板暂不支持直接可视化该类型数据库。", status.StorageType)
	}

	if !status.ConfigExists && !status.ServerRunning {
		return "start-required", "请点击“开始初始化”，首次启动后会生成配置和数据库。"
	}

	if status.ServerRunning && !status.DBExists {
		return "creating-database", "插件服正在首次启动，等待 TShock 生成数据库文件。"
	}

	if status.DBExists && !status.SchemaReady {
		return "schema-initializing", "数据库文件已创建，但初始化尚未完成，请等待插件服继续启动。"
	}

	if status.SchemaReady && userCount == 0 && status.SetupToken != "" {
		return "awaiting-admin-binding", "按控制台提示的初始化口令进入游戏完成管理员绑定。"
	}

	if status.SchemaReady && userCount > 0 {
		return "ready", "初始化已完成，现在可以进入数据库管理和插件管理。"
	}

	return "start-required", "请点击“开始初始化”，完成插件服首次启动。"
}

func respondTShockDBStateError(c *gin.Context, httpStatus int, code, message string, status TShockBootstrapStatus) {
	c.JSON(httpStatus, gin.H{
		"success": false,
		"code":    code,
		"message": message,
		"data": gin.H{
			"bootstrap": status,
		},
	})
}

func openReadyTShockSQLite(c *gin.Context) (*sql.DB, TShockBootstrapStatus, bool) {
	status := getTShockBootstrapStatus()
	if rawRoomID := strings.TrimSpace(c.Query("roomId")); rawRoomID != "" && rawRoomID != "0" {
		roomID, scopeErr := requestedTShockRoomID(c)
		if scopeErr != nil {
			respondTShockDBStateError(c, http.StatusBadRequest, "TSHOCK_ROOM_ID_INVALID", scopeErr.Error(), status)
			return nil, status, false
		}
		roomStatus, configErr := getTShockBootstrapStatusForRoom(roomID)
		if configErr != nil {
			respondTShockDBStateError(c, http.StatusConflict, "TSHOCK_CONFIG_INVALID", "房间 TShock 配置文件解析失败。", roomStatus)
			return nil, roomStatus, false
		}
		status = roomStatus
	}
	if status.StorageType != "sqlite" {
		respondTShockDBStateError(c, http.StatusConflict, "TSHOCK_DB_UNSUPPORTED_STORAGE", "当前数据库类型不是 SQLite，暂不支持可视化管理。", status)
		return nil, status, false
	}

	if !status.DBExists || !status.SchemaReady {
		respondTShockDBStateError(c, http.StatusConflict, "TSHOCK_DB_NOT_READY", "TShock 数据库尚未初始化完成，请先完成插件服首次启动。", status)
		return nil, status, false
	}

	db, err := openTShockSQLite(status.DBPath)
	if err != nil {
		respondTShockDBStateError(c, http.StatusInternalServerError, "TSHOCK_DB_OPEN_FAILED", "无法打开 TShock 数据库。", status)
		return nil, status, false
	}

	return db, status, true
}
