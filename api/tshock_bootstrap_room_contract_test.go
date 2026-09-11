package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"terraria-panel/config"
	"terraria-panel/models"
)

func TestPluginServerBootstrapStatusHonorsRoomScope(t *testing.T) {
	oldDataDir, oldServersDir, oldRoomStorage := config.DataDir, config.ServersDir, roomStorage
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.ServersDir = oldServersDir
		roomStorage = oldRoomStorage
	})

	root := t.TempDir()
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomID := 12
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: roomID, ServerType: "tshock"}}

	roomTShockDir := filepath.Join(config.DataDir, "rooms", "room-12", "tshock")
	if err := os.MkdirAll(roomTShockDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roomTShockDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"nested/tshock.sqlite"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/bootstrap-status", GetPluginServerBootstrapStatus)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/bootstrap-status?roomId=12", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("bootstrap status=%d body=%s", response.Code, response.Body.String())
	}

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			DBPath string `json:"dbPath"`
			RoomID int    `json:"roomId"`
			Scope  string `json:"scope"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(roomTShockDir, "nested", "tshock.sqlite")
	if !payload.Success || payload.Data.DBPath != wantPath || payload.Data.RoomID != roomID || payload.Data.Scope != "room" {
		t.Fatalf("room bootstrap payload=%s, want dbPath=%q roomId=%d scope=room", response.Body.String(), wantPath, roomID)
	}
}

func TestPluginServerBootstrapStatusRejectsInvalidRoomScope(t *testing.T) {
	oldRoomStorage := roomStorage
	t.Cleanup(func() { roomStorage = oldRoomStorage })
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: 8, ServerType: "vanilla"}}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/bootstrap-status", GetPluginServerBootstrapStatus)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/bootstrap-status?roomId=8", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid room bootstrap status=%d body=%s", response.Code, response.Body.String())
	}
}
