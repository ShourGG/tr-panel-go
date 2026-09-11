package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
	_ "github.com/glebarez/go-sqlite"
)

func TestTShockStatsReportsOptionalMissingTablesWithoutPanicking(t *testing.T) {
	oldDataDir := config.DataDir
	oldServersDir := config.ServersDir
	oldRoomStorage := roomStorage
	config.DataDir = t.TempDir()
	config.ServersDir = filepath.Join(config.DataDir, "servers")
	roomStorage = &tshockRoomContractStorage{rooms: map[int]models.Room{8: {ID: 8, ServerType: "tshock"}}}
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.ServersDir = oldServersDir
		roomStorage = oldRoomStorage
	})

	roomDir := filepath.Join(config.DataDir, "rooms", "room-8", "tshock")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatalf("create room TShock directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`), 0644); err != nil {
		t.Fatalf("write room config: %v", err)
	}
	seedTShockUsersDatabase(t, filepath.Join(roomDir, "tshock.sqlite"), "room-user")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/stats", GetTShockStats)
	response := performTShockDBRoomRequest(t, router, "/stats?roomId=8")
	if response.Code != http.StatusOK {
		t.Fatalf("stats status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			UserCount     int      `json:"userCount"`
			MissingTables []string `json:"missingTables"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode stats response: %v; body=%s", err, response.Body.String())
	}
	if !payload.Success || payload.Data.UserCount != 1 {
		t.Fatalf("stats payload=%s, want success and one user", response.Body.String())
	}
	for _, table := range []string{"PlayerBans", "Regions", "Warps", "Logs"} {
		if !containsString(payload.Data.MissingTables, table) {
			t.Fatalf("missingTables=%v, want %s", payload.Data.MissingTables, table)
		}
	}
}

func TestTShockRoomScopedUserCRUDDoesNotTouchGlobalDatabase(t *testing.T) {
	oldDataDir := config.DataDir
	oldServersDir := config.ServersDir
	oldRoomStorage := roomStorage
	config.DataDir = t.TempDir()
	config.ServersDir = filepath.Join(config.DataDir, "servers")
	roomStorage = &tshockRoomContractStorage{rooms: map[int]models.Room{7: {ID: 7, ServerType: "tshock"}}}
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.ServersDir = oldServersDir
		roomStorage = oldRoomStorage
	})

	globalPath := filepath.Join(config.ServersDir, "tshock", "tshock.sqlite")
	roomDir := filepath.Join(config.DataDir, "rooms", "room-7", "tshock")
	roomPath := filepath.Join(roomDir, "tshock.sqlite")
	seedTShockUsersDatabase(t, globalPath, "global-user")
	seedTShockUsersDatabase(t, roomPath, "room-existing")
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite","MinimumPasswordLength":6}}`), 0644); err != nil {
		t.Fatalf("write room config: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/users", CreateTShockUser)
	router.PUT("/users", UpdateTShockUser)
	router.DELETE("/users/:id", DeleteTShockUser)

	createResponse := performJSONRequest(t, router, http.MethodPost, "/users?roomId=7", `{"username":"room-created","password":"123456","uuid":"room-uuid","usergroup":"admin"}`)
	if createResponse.Code != http.StatusOK {
		t.Fatalf("room create status=%d body=%s", createResponse.Code, createResponse.Body.String())
	}
	assertUserExists(t, roomPath, "room-created", true)
	assertUserExists(t, globalPath, "room-created", false)

	roomUserID := lookupUserID(t, roomPath, "room-created")
	updateResponse := performJSONRequest(t, router, http.MethodPut, "/users?roomId=7", fmt.Sprintf(`{"id":%d,"uuid":"updated-uuid","usergroup":"trusted"}`, roomUserID))
	if updateResponse.Code != http.StatusOK {
		t.Fatalf("room update status=%d body=%s", updateResponse.Code, updateResponse.Body.String())
	}
	var uuid, group string
	if err := openAndQueryUser(roomPath, roomUserID, &uuid, &group); err != nil {
		t.Fatalf("read updated room user: %v", err)
	}
	if uuid != "updated-uuid" || group != "trusted" {
		t.Fatalf("updated room user=%q/%q, want updated-uuid/trusted", uuid, group)
	}

	deleteResponse := performJSONRequest(t, router, http.MethodDelete, fmt.Sprintf("/users/%d?roomId=7", roomUserID), "")
	if deleteResponse.Code != http.StatusOK {
		t.Fatalf("room delete status=%d body=%s", deleteResponse.Code, deleteResponse.Body.String())
	}
	assertUserExists(t, roomPath, "room-created", false)
	assertUserExists(t, globalPath, "global-user", true)
}

func performJSONRequest(t *testing.T, router http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func assertUserExists(t *testing.T, path, username string, want bool) {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open user DB: %v", err)
	}
	defer database.Close()
	var count int
	if err := database.QueryRow("SELECT COUNT(*) FROM Users WHERE Username = ?", username).Scan(&count); err != nil {
		t.Fatalf("query user %q: %v", username, err)
	}
	if (count > 0) != want {
		t.Fatalf("user %q exists=%v, want %v", username, count > 0, want)
	}
}

func lookupUserID(t *testing.T, path, username string) int {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open user DB: %v", err)
	}
	defer database.Close()
	var id int
	if err := database.QueryRow("SELECT ID FROM Users WHERE Username = ?", username).Scan(&id); err != nil {
		t.Fatalf("lookup user %q: %v", username, err)
	}
	return id
}

func openAndQueryUser(path string, id int, uuid, group *string) error {
	database, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer database.Close()
	return database.QueryRow("SELECT UUID, Usergroup FROM Users WHERE ID = ?", id).Scan(uuid, group)
}
