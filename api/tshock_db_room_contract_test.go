package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
	_ "github.com/glebarez/go-sqlite"
)

func TestTShockUsersSupportsRoomScopedSQLiteWithoutFallingBackToGlobal(t *testing.T) {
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
	roomPath := filepath.Join(roomDir, "room-relative.sqlite")
	seedTShockUsersDatabase(t, globalPath, "global-user")
	seedTShockUsersDatabase(t, roomPath, "room-user")
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"room-relative.sqlite"}}`), 0644); err != nil {
		t.Fatalf("write room TShock config: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/users", GetTShockUsers)

	global := performTShockDBRoomRequest(t, router, "/users")
	if global.Code != http.StatusOK {
		t.Fatalf("global users status=%d body=%s", global.Code, global.Body.String())
	}
	if got := decodeTShockUsernames(t, global); len(got) != 1 || got[0] != "global-user" {
		t.Fatalf("global users=%v, want [global-user]", got)
	}

	room := performTShockDBRoomRequest(t, router, "/users?roomId=7")
	if room.Code != http.StatusOK {
		t.Fatalf("room users status=%d body=%s", room.Code, room.Body.String())
	}
	if got := decodeTShockUsernames(t, room); len(got) != 1 || got[0] != "room-user" {
		t.Fatalf("room users=%v, want [room-user]", got)
	}

	invalid := performTShockDBRoomRequest(t, router, "/users?roomId=not-a-number")
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid roomId status=%d body=%s", invalid.Code, invalid.Body.String())
	}
}

func TestTShockStatsUsesTheSameRoomScopedDatabaseAsUsers(t *testing.T) {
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

	globalPath := filepath.Join(config.ServersDir, "tshock", "tshock.sqlite")
	roomPath := filepath.Join(config.DataDir, "rooms", "room-8", "tshock", "tshock.sqlite")
	seedTShockUsersDatabase(t, globalPath, "global-user")
	seedTShockUsersDatabase(t, roomPath, "room-user-a", "room-user-b")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/stats", GetTShockStats)
	response := performTShockDBRoomRequest(t, router, "/stats?roomId=8")
	if response.Code != http.StatusOK {
		t.Fatalf("room stats status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			UserCount int `json:"userCount"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode room stats: %v", err)
	}
	if !payload.Success || payload.Data.UserCount != 2 {
		t.Fatalf("room stats payload=%s, want userCount=2", response.Body.String())
	}
}

func seedTShockUsersDatabase(t *testing.T, path string, usernames ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("create TShock DB directory: %v", err)
	}
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open TShock fixture DB: %v", err)
	}
	defer database.Close()
	_, err = database.Exec(`
		CREATE TABLE Users (
			ID INTEGER PRIMARY KEY,
			Username TEXT,
			Password TEXT,
			UUID TEXT,
			Usergroup TEXT,
			Registered TEXT,
			LastAccessed TEXT,
			KnownIPs TEXT
		)
	`)
	if err != nil {
		t.Fatalf("create TShock Users table: %v", err)
	}
	for i, username := range usernames {
		if _, err := database.Exec(`INSERT INTO Users (ID, Username, Password, UUID, Usergroup, Registered, LastAccessed, KnownIPs) VALUES (?, ?, '', '', 'admin', '', '', '')`, i+1, username); err != nil {
			t.Fatalf("seed TShock user %q: %v", username, err)
		}
	}
}

func performTShockDBRoomRequest(t *testing.T, router http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
	return response
}

func decodeTShockUsernames(t *testing.T, response *httptest.ResponseRecorder) []string {
	t.Helper()
	var payload struct {
		Data struct {
			Users []struct {
				Username string `json:"username"`
			} `json:"users"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode TShock users: %v", err)
	}
	usernames := make([]string, 0, len(payload.Data.Users))
	for _, user := range payload.Data.Users {
		usernames = append(usernames, user.Username)
	}
	return usernames
}

type tshockRoomContractStorage struct {
	rooms map[int]models.Room
}

func (s *tshockRoomContractStorage) GetAll() ([]models.Room, error) { return nil, nil }
func (s *tshockRoomContractStorage) GetByID(id int) (*models.Room, error) {
	room, ok := s.rooms[id]
	if !ok {
		return nil, nil
	}
	copy := room
	return &copy, nil
}
func (s *tshockRoomContractStorage) Create(*models.Room) error           { return nil }
func (s *tshockRoomContractStorage) Update(*models.Room) error           { return nil }
func (s *tshockRoomContractStorage) Delete(int) error                    { return nil }
func (s *tshockRoomContractStorage) UpdateStatus(int, string, int) error { return nil }
func (s *tshockRoomContractStorage) UpdateAdminToken(int, string) error  { return nil }
