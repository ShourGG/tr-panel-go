package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	_ "github.com/glebarez/go-sqlite"
	"terraria-panel/config"
	"terraria-panel/models"
)

func TestTShockRelativeSQLitePathResolvesBesideConfig(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "room", "tshock")
	defaultDir := filepath.Join(root, "shared")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(defaultDir, 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(configDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"nested/tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	storageType, dbPath, exists, err := getTShockStorageInfoAt(configPath, filepath.Join(defaultDir, "tshock.sqlite"))
	if err != nil || !exists || storageType != "sqlite" {
		t.Fatalf("storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
	want := filepath.Join(configDir, "nested", "tshock.sqlite")
	if dbPath != want {
		t.Fatalf("relative path=%q, want %q", dbPath, want)
	}
}

func TestTShockRoomSQLitePathRejectsTraversalOutsideRoom(t *testing.T) {
	root := t.TempDir()
	roomDir := filepath.Join(root, "data", "rooms", "room-12", "tshock")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(roomDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"../../../../shared/tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	storageType, dbPath, exists, err := getTShockStorageInfoAtWithRoot(configPath, filepath.Join(roomDir, "tshock.sqlite"), roomDir)
	if err == nil || !exists || storageType != "sqlite" || dbPath != "" {
		t.Fatalf("traversal path accepted: storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
}

func TestTShockRoomSQLitePathRejectsAbsoluteOutsideRoom(t *testing.T) {
	root := t.TempDir()
	roomDir := filepath.Join(root, "data", "rooms", "room-12", "tshock")
	externalPath := filepath.Join(root, "shared", "tshock.sqlite")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(roomDir, "config.json")
	configJSON := fmt.Sprintf(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":%q}}`, externalPath)
	if err := os.WriteFile(configPath, []byte(configJSON), 0644); err != nil {
		t.Fatal(err)
	}

	storageType, dbPath, exists, err := getTShockStorageInfoAtWithRoot(configPath, filepath.Join(roomDir, "tshock.sqlite"), roomDir)
	if err == nil || !exists || storageType != "sqlite" || dbPath != "" {
		t.Fatalf("absolute external path accepted: storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
}

func TestTShockRoomSQLitePathAllowsAbsolutePathInsideRoom(t *testing.T) {
	root := t.TempDir()
	roomDir := filepath.Join(root, "data", "rooms", "room-12", "tshock")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(roomDir, "config.json")
	databasePath := filepath.Join(roomDir, "nested", "tshock.sqlite")
	configJSON := fmt.Sprintf(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":%q}}`, databasePath)
	if err := os.WriteFile(configPath, []byte(configJSON), 0644); err != nil {
		t.Fatal(err)
	}

	storageType, dbPath, exists, err := getTShockStorageInfoAtWithRoot(configPath, filepath.Join(roomDir, "tshock.sqlite"), roomDir)
	if err != nil || !exists || storageType != "sqlite" || dbPath != databasePath {
		t.Fatalf("absolute in-room path rejected: storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
}

func TestTShockRoomSQLitePathRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	roomDir := filepath.Join(root, "data", "rooms", "room-12", "tshock")
	externalDir := filepath.Join(root, "shared")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(externalDir, 0755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(roomDir, "linked")
	if err := os.Symlink(externalDir, linkPath); err != nil {
		t.Skipf("symlinks are not available in this test environment: %v", err)
	}
	configPath := filepath.Join(roomDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"linked/tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	storageType, dbPath, exists, err := getTShockStorageInfoAtWithRoot(configPath, filepath.Join(roomDir, "tshock.sqlite"), roomDir)
	if err == nil || !exists || storageType != "sqlite" || dbPath != "" {
		t.Fatalf("symlink escape accepted: storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
}

func TestTShockRoomSQLitePathRejectsHardlinkEscape(t *testing.T) {
	root := t.TempDir()
	roomDir := filepath.Join(root, "data", "rooms", "room-12", "tshock")
	externalDir := filepath.Join(root, "shared")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(externalDir, 0755); err != nil {
		t.Fatal(err)
	}
	externalPath := filepath.Join(externalDir, "tshock.sqlite")
	if err := os.WriteFile(externalPath, []byte("external"), 0644); err != nil {
		t.Fatal(err)
	}
	hardlinkPath := filepath.Join(roomDir, "tshock.sqlite")
	if err := os.Link(externalPath, hardlinkPath); err != nil {
		t.Skipf("hardlinks are not available in this test environment: %v", err)
	}
	configPath := filepath.Join(roomDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	storageType, dbPath, exists, err := getTShockStorageInfoAtWithRoot(configPath, hardlinkPath, roomDir)
	if err == nil || !exists || storageType != "sqlite" || dbPath != "" {
		t.Fatalf("hardlink escape accepted: storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
}

func TestTShockRoomSQLitePathRejectsDefaultHardlinkEscapeWithoutConfig(t *testing.T) {
	root := t.TempDir()
	roomDir := filepath.Join(root, "data", "rooms", "room-12", "tshock")
	externalDir := filepath.Join(root, "shared")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(externalDir, 0755); err != nil {
		t.Fatal(err)
	}
	externalPath := filepath.Join(externalDir, "tshock.sqlite")
	if err := os.WriteFile(externalPath, []byte("external"), 0644); err != nil {
		t.Fatal(err)
	}
	defaultPath := filepath.Join(roomDir, "tshock.sqlite")
	if err := os.Link(externalPath, defaultPath); err != nil {
		t.Skipf("hardlinks are not available in this test environment: %v", err)
	}

	storageType, dbPath, exists, err := getTShockStorageInfoAtWithRoot(filepath.Join(roomDir, "config.json"), defaultPath, roomDir)
	if err == nil || exists || storageType != "sqlite" || dbPath != "" {
		t.Fatalf("default hardlink escape accepted without config: storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
}

func TestTShockRoomSQLitePathPinsValidatedSymlinkTarget(t *testing.T) {
	root := t.TempDir()
	roomDir := filepath.Join(root, "data", "rooms", "room-12", "tshock")
	insideDir := filepath.Join(roomDir, "inside")
	externalDir := filepath.Join(root, "shared")
	if err := os.MkdirAll(insideDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(externalDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(insideDir, "tshock.sqlite"), []byte("inside"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(externalDir, "tshock.sqlite"), []byte("external"), 0644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(roomDir, "linked")
	if err := os.Symlink(insideDir, linkPath); err != nil {
		t.Skipf("symlinks are not available in this test environment: %v", err)
	}
	configPath := filepath.Join(roomDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"linked/tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	storageType, dbPath, exists, err := getTShockStorageInfoAtWithRoot(configPath, filepath.Join(roomDir, "tshock.sqlite"), roomDir)
	if err != nil || !exists || storageType != "sqlite" {
		t.Fatalf("initial in-room symlink rejected: storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
	if err := os.Remove(linkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalDir, linkPath); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read validated database path: %v", err)
	}
	if string(contents) != "inside" {
		t.Fatalf("validated path followed retargeted symlink: path=%q contents=%q", dbPath, contents)
	}
}

func TestTShockRoomSQLitePathRejectsSymlinkRoot(t *testing.T) {
	root := t.TempDir()
	roomParent := filepath.Join(root, "data", "rooms", "room-12")
	externalDir := filepath.Join(root, "shared")
	if err := os.MkdirAll(roomParent, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(externalDir, 0755); err != nil {
		t.Fatal(err)
	}
	roomDir := filepath.Join(roomParent, "tshock")
	if err := os.Symlink(externalDir, roomDir); err != nil {
		t.Skipf("symlinks are not available in this test environment: %v", err)
	}
	configPath := filepath.Join(roomDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(externalDir, "tshock.sqlite"), []byte("external"), 0644); err != nil {
		t.Fatal(err)
	}

	storageType, dbPath, exists, err := getTShockStorageInfoAtWithRoot(configPath, filepath.Join(roomDir, "tshock.sqlite"), roomDir)
	if err == nil || !exists || storageType != "sqlite" || dbPath != "" {
		t.Fatalf("symlink room root accepted: storage=%q path=%q exists=%v err=%v", storageType, dbPath, exists, err)
	}
}

func TestTShockLogsMissingTableReturnsExplicitEmptyState(t *testing.T) {
	oldDataDir, oldServersDir := config.DataDir, config.ServersDir
	oldRoomStorage := roomStorage
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.ServersDir = oldServersDir
		roomStorage = oldRoomStorage
	})

	root := t.TempDir()
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomID := 12
	roomDir := filepath.Join(config.DataDir, "rooms", "room-12", "tshock")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	database, err := sql.Open("sqlite", filepath.Join(roomDir, "tshock.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`CREATE TABLE Users (ID INTEGER PRIMARY KEY, Username TEXT, Password TEXT, UUID TEXT, Usergroup TEXT, Registered TEXT, LastAccessed TEXT, KnownIPs TEXT);`)
	if err != nil {
		database.Close()
		t.Fatal(err)
	}
	database.Close()
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: roomID, ServerType: "tshock"}}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/logs", GetTShockLogs)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/logs?roomId=12", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("logs status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			Logs  []TShockLog `json:"logs"`
			Total int         `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Success || payload.Data.Total != 0 || len(payload.Data.Logs) != 0 || payload.Message == "" {
		t.Fatalf("missing Logs response=%s", response.Body.String())
	}
}
