package api

import (
	"database/sql"
	"encoding/json"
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

func TestTShockBansHandlesShortAndNullableIdentifiers(t *testing.T) {
	root := t.TempDir()
	oldDataDir, oldServersDir, oldRoomStorage := config.DataDir, config.ServersDir, roomStorage
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: 41, ServerType: "tshock"}}
	t.Cleanup(func() {
		config.DataDir, config.ServersDir, roomStorage = oldDataDir, oldServersDir, oldRoomStorage
	})

	dbPath := writeTShockEdgeDatabase(t, config.DataDir, 41, `
		CREATE TABLE PlayerBans (TicketNumber INTEGER PRIMARY KEY, Identifier TEXT, Reason TEXT,
			BanningUser TEXT, Date INTEGER, Expiration INTEGER);
		INSERT INTO PlayerBans (TicketNumber, Identifier, Reason, BanningUser, Date, Expiration)
		VALUES (1, 'x', NULL, NULL, NULL, NULL);
	`)
	_ = dbPath

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/bans", GetTShockBans)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/bans?roomId=41", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("bans status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Bans []TShockBan `json:"bans"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode bans response: %v; body=%s", err, response.Body.String())
	}
	if !payload.Success || len(payload.Data.Bans) != 1 {
		t.Fatalf("payload=%s, want one nullable ban", response.Body.String())
	}
	ban := payload.Data.Bans[0]
	if ban.BanType != "" || ban.Identifier != "x" || ban.ExpirationStr != "永久" || ban.IsActive {
		t.Fatalf("normalized nullable ban=%+v", ban)
	}
}

func TestTShockListEndpointsRejectInvalidPagination(t *testing.T) {
	root := t.TempDir()
	oldDataDir, oldServersDir, oldRoomStorage := config.DataDir, config.ServersDir, roomStorage
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: 42, ServerType: "tshock"}}
	t.Cleanup(func() {
		config.DataDir, config.ServersDir, roomStorage = oldDataDir, oldServersDir, oldRoomStorage
	})
	writeTShockEdgeDatabase(t, config.DataDir, 42, "")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/users", GetTShockUsers)
	for _, target := range []string{"/users?roomId=42&page=0", "/users?roomId=42&pageSize=-1", "/users?roomId=42&pageSize=501"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("target=%s status=%d body=%s, want 400", target, response.Code, response.Body.String())
		}
	}
}

func TestTShockMissingPlayerBansReturnsExplicitEmptyState(t *testing.T) {
	root := t.TempDir()
	oldDataDir, oldServersDir, oldRoomStorage := config.DataDir, config.ServersDir, roomStorage
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: 43, ServerType: "tshock"}}
	t.Cleanup(func() {
		config.DataDir, config.ServersDir, roomStorage = oldDataDir, oldServersDir, oldRoomStorage
	})
	writeTShockEdgeDatabase(t, config.DataDir, 43, "")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/bans", GetTShockBans)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/bans?roomId=43", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("missing bans status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Success       bool     `json:"success"`
		Message       string   `json:"message"`
		MissingTables []string `json:"missingTables"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Success || payload.Message == "" || len(payload.MissingTables) != 1 || payload.MissingTables[0] != "PlayerBans" {
		t.Fatalf("missing-table payload=%s", response.Body.String())
	}
}

func TestTShockLogsPreserveNullableRows(t *testing.T) {
	root := t.TempDir()
	oldDataDir, oldServersDir, oldRoomStorage := config.DataDir, config.ServersDir, roomStorage
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: 44, ServerType: "tshock"}}
	t.Cleanup(func() {
		config.DataDir, config.ServersDir, roomStorage = oldDataDir, oldServersDir, oldRoomStorage
	})
	writeTShockEdgeDatabase(t, config.DataDir, 44, `
		CREATE TABLE Logs (ID INTEGER PRIMARY KEY, Username TEXT, IP TEXT, Command TEXT, Date INTEGER);
		INSERT INTO Logs (ID, Username, IP, Command, Date) VALUES (7, NULL, NULL, NULL, NULL);
	`)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/logs", GetTShockLogs)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/logs?roomId=44", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("logs status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Data struct {
			Logs []TShockLog `json:"logs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Data.Logs) != 1 || payload.Data.Logs[0].ID != 7 || payload.Data.Logs[0].Username != "" || payload.Data.Logs[0].Date != "" {
		t.Fatalf("nullable log payload=%s", response.Body.String())
	}
}

func writeTShockEdgeDatabase(t *testing.T, dataDir string, roomID int, extraSQL string) string {
	t.Helper()
	roomDir := filepath.Join(dataDir, "rooms", "room-"+itoaForTShockTest(roomID), "tshock")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(roomDir, "tshock.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE Users (ID INTEGER PRIMARY KEY, Username TEXT, Password TEXT, UUID TEXT, Usergroup TEXT, Registered TEXT, LastAccessed TEXT, KnownIPs TEXT);` + extraSQL)
	if err != nil {
		t.Fatal(err)
	}
	return dbPath
}

func itoaForTShockTest(value int) string {
	if value == 0 {
		return "0"
	}
	result := ""
	for value > 0 {
		result = string(rune('0'+value%10)) + result
		value /= 10
	}
	return result
}
