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
	"terraria-panel/storage"
)

type tshockRoomStorageStub struct {
	storage.RoomStorage
	room *models.Room
}

func (s tshockRoomStorageStub) GetByID(id int) (*models.Room, error) {
	if s.room == nil || s.room.ID != id {
		return nil, nil
	}
	room := *s.room
	return &room, nil
}

func createScopedTShockDatabase(t *testing.T, path, username string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("create TShock database directory: %v", err)
	}
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open TShock database: %v", err)
	}
	defer database.Close()
	_, err = database.Exec(`
		CREATE TABLE Users (ID INTEGER PRIMARY KEY, Username TEXT, Password TEXT, UUID TEXT,
			Usergroup TEXT, Registered TEXT, LastAccessed TEXT, KnownIPs TEXT);
		CREATE TABLE PlayerBans (TicketNumber INTEGER PRIMARY KEY, Identifier TEXT, Reason TEXT,
			BanningUser TEXT, Date INTEGER, Expiration INTEGER);
		CREATE TABLE Regions (ID INTEGER PRIMARY KEY, Name TEXT, X INTEGER, Y INTEGER,
			Width INTEGER, Height INTEGER, Z INTEGER, Owner TEXT, Groups TEXT, Users TEXT, Locked INTEGER);
		CREATE TABLE Warps (ID INTEGER PRIMARY KEY, Name TEXT, X INTEGER, Y INTEGER, WorldID INTEGER);
		CREATE TABLE Logs (ID INTEGER PRIMARY KEY, Username TEXT, IP TEXT, Command TEXT, Date TEXT);
		INSERT INTO Users (ID, Username, Password, UUID, Usergroup, Registered)
		VALUES (1, ?, 'hash', '', 'admin', '2026-08-26T00:00:00');
	`, username)
	if err != nil {
		t.Fatalf("seed TShock database: %v", err)
	}
}

func TestGetTShockUsersHonorsRoomDatabaseScope(t *testing.T) {
	oldServersDir := config.ServersDir
	oldDataDir := config.DataDir
	oldRoomStorage := roomStorage
	t.Cleanup(func() {
		config.ServersDir = oldServersDir
		config.DataDir = oldDataDir
		roomStorage = oldRoomStorage
	})

	root := t.TempDir()
	config.ServersDir = filepath.Join(root, "servers")
	config.DataDir = filepath.Join(root, "data")
	globalTShockDir := filepath.Join(config.ServersDir, "tshock")
	if err := os.MkdirAll(globalTShockDir, 0755); err != nil {
		t.Fatalf("create shared TShock directory: %v", err)
	}
	writeTShockCoreFiles(t, globalTShockDir)
	if err := os.WriteFile(filepath.Join(globalTShockDir, ".tshock_version"), []byte("5.2.4\n"), 0644); err != nil {
		t.Fatalf("write TShock version marker: %v", err)
	}
	if err := os.WriteFile(filepath.Join(globalTShockDir, ".tshock_install_complete"), []byte("5.2.4\n"), 0644); err != nil {
		t.Fatalf("write TShock completion marker: %v", err)
	}
	configJSON := []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`)
	if err := os.WriteFile(filepath.Join(globalTShockDir, "config.json"), configJSON, 0644); err != nil {
		t.Fatalf("write shared TShock config: %v", err)
	}
	globalDBPath := filepath.Join(globalTShockDir, "tshock.sqlite")
	createScopedTShockDatabase(t, globalDBPath, "global-user")

	roomID := 7
	roomTShockDir := filepath.Join(config.DataDir, "rooms", "room-7", "tshock")
	if err := os.MkdirAll(roomTShockDir, 0755); err != nil {
		t.Fatalf("create room TShock directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomTShockDir, "config.json"), configJSON, 0644); err != nil {
		t.Fatalf("write room TShock config: %v", err)
	}
	createScopedTShockDatabase(t, filepath.Join(roomTShockDir, "tshock.sqlite"), "room-user")
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: roomID, ServerType: "tshock"}}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/tshock-db/users", GetTShockUsers)

	roomResponse := httptest.NewRecorder()
	router.ServeHTTP(roomResponse, httptest.NewRequest(http.MethodGet, "/tshock-db/users?roomId=7", nil))
	if roomResponse.Code != http.StatusOK {
		t.Fatalf("room-scoped users status = %d, body = %s", roomResponse.Code, roomResponse.Body.String())
	}
	assertScopedUsersResponse(t, roomResponse, "room-user", roomID, "room")

	globalResponse := httptest.NewRecorder()
	router.ServeHTTP(globalResponse, httptest.NewRequest(http.MethodGet, "/tshock-db/users", nil))
	if globalResponse.Code != http.StatusOK {
		t.Fatalf("global users status = %d, body = %s", globalResponse.Code, globalResponse.Body.String())
	}
	assertScopedUsersResponse(t, globalResponse, "global-user", 0, "plugin-server")
}

func assertScopedUsersResponse(t *testing.T, response *httptest.ResponseRecorder, username string, roomID int, scope string) {
	t.Helper()
	var payload struct {
		Data struct {
			Users []struct {
				Username string `json:"username"`
			} `json:"users"`
			RoomID int    `json:"roomId"`
			Scope  string `json:"scope"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode users response: %v; body=%s", err, response.Body.String())
	}
	if len(payload.Data.Users) != 1 || payload.Data.Users[0].Username != username {
		t.Fatalf("users=%#v, want only %q", payload.Data.Users, username)
	}
	if payload.Data.RoomID != roomID || payload.Data.Scope != scope {
		t.Fatalf("scope=%d/%q, want %d/%q", payload.Data.RoomID, payload.Data.Scope, roomID, scope)
	}
}

func TestTShockUsersRejectsUnknownOrNonTShockRoomScope(t *testing.T) {
	oldRoomStorage := roomStorage
	t.Cleanup(func() { roomStorage = oldRoomStorage })
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: 8, ServerType: "vanilla"}}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/tshock-db/users", GetTShockUsers)

	for _, roomID := range []string{"7", "abc"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/tshock-db/users?roomId="+roomID, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("roomId=%q status=%d, want 400; body=%s", roomID, response.Code, response.Body.String())
		}
	}
}
