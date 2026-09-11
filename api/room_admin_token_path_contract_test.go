package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"

	"github.com/gin-gonic/gin"
)

func createTokenPathFixture(t *testing.T) (*models.Room, func()) {
	t.Helper()
	cleanup := setupRoomWorldFileTest(t)
	room := &models.Room{
		Name:       "display-name-that-is-not-a-directory",
		ServerType: "tshock",
		WorldFile:  "world.wld",
		Port:       7777,
		MaxPlayers: 8,
		Status:     "stopped",
	}
	roomStore := storage.NewSQLiteRoomStorage(db.DB)
	if err := roomStore.Create(room); err != nil {
		cleanup()
		t.Fatalf("create room fixture: %v", err)
	}
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID), "tshock")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		cleanup()
		t.Fatalf("create room TShock directory: %v", err)
	}
	legacyDir := filepath.Join(config.DataDir, "rooms", room.Name, "tshock")
	if err := os.MkdirAll(legacyDir, 0755); err != nil {
		cleanup()
		t.Fatalf("create legacy-name directory: %v", err)
	}
	return room, cleanup
}

func TestDeleteAdminTokenUsesRoomIDDirectory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	room, cleanup := createTokenPathFixture(t)
	defer cleanup()

	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID), "tshock")
	legacyDir := filepath.Join(config.DataDir, "rooms", room.Name, "tshock")
	for _, name := range []string{"setup-code.txt", "authcode.txt"} {
		if err := os.WriteFile(filepath.Join(roomDir, name), []byte("secret"), 0600); err != nil {
			t.Fatalf("write room token %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(legacyDir, name), []byte("legacy-secret"), 0600); err != nil {
			t.Fatalf("write legacy token %s: %v", name, err)
		}
	}

	router := gin.New()
	router.DELETE("/rooms/:id/admin-token", DeleteAdminToken)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/rooms/%d/admin-token", room.ID), nil))
	if response.Code != http.StatusOK {
		t.Fatalf("DeleteAdminToken status=%d body=%s", response.Code, response.Body.String())
	}
	for _, name := range []string{"setup-code.txt", "authcode.txt"} {
		if _, err := os.Stat(filepath.Join(roomDir, name)); !os.IsNotExist(err) {
			t.Fatalf("room-ID token %s still exists, stat err=%v", name, err)
		}
		if _, err := os.Stat(filepath.Join(legacyDir, name)); err != nil {
			t.Fatalf("legacy-name token %s was touched or removed: %v", name, err)
		}
	}
}

func TestRegenerateAdminTokenUsesRoomIDDirectory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	room, cleanup := createTokenPathFixture(t)
	defer cleanup()

	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID), "tshock")
	legacyDir := filepath.Join(config.DataDir, "rooms", room.Name, "tshock")
	if err := os.WriteFile(filepath.Join(roomDir, "setup-code.txt"), []byte("secret"), 0600); err != nil {
		t.Fatalf("write room token: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "setup-code.txt"), []byte("legacy-secret"), 0600); err != nil {
		t.Fatalf("write legacy token: %v", err)
	}

	router := gin.New()
	router.POST("/rooms/:id/admin-token/regenerate", RegenerateAdminToken)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/rooms/%d/admin-token/regenerate", room.ID), nil))
	if response.Code != http.StatusOK {
		t.Fatalf("RegenerateAdminToken status=%d body=%s", response.Code, response.Body.String())
	}
	if _, err := os.Stat(filepath.Join(roomDir, "setup-code.txt")); !os.IsNotExist(err) {
		t.Fatalf("room-ID token still exists, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(legacyDir, "setup-code.txt")); err != nil {
		t.Fatalf("legacy-name token was touched or removed: %v", err)
	}
}
