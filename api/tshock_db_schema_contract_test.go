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

func TestTShock6RegionsAndWarpsUseModernSchema(t *testing.T) {
	oldDataDir, oldServersDir, oldRoomStorage := config.DataDir, config.ServersDir, roomStorage
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.ServersDir = oldServersDir
		roomStorage = oldRoomStorage
	})

	root := t.TempDir()
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomID := 17
	roomDir := filepath.Join(config.DataDir, "rooms", "room-17", "tshock")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatalf("create room directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`), 0644); err != nil {
		t.Fatalf("write room config: %v", err)
	}

	database, err := sql.Open("sqlite", filepath.Join(roomDir, "tshock.sqlite"))
	if err != nil {
		t.Fatalf("open room database: %v", err)
	}
	_, err = database.Exec(`
		CREATE TABLE Users (ID INTEGER PRIMARY KEY, Username TEXT, Password TEXT, UUID TEXT,
			Usergroup TEXT, Registered TEXT, LastAccessed TEXT, KnownIPs TEXT);
		CREATE TABLE PlayerBans (TicketNumber INTEGER PRIMARY KEY, Identifier TEXT, Reason TEXT,
			BanningUser TEXT, Date INTEGER, Expiration INTEGER);
		CREATE TABLE Regions (
			Id INTEGER PRIMARY KEY, X1 INTEGER, Y1 INTEGER, width INTEGER, height INTEGER,
			RegionName TEXT, WorldID INTEGER, UserIds TEXT, Protected INTEGER,
			Groups TEXT, Owner TEXT, Z INTEGER
		);
		CREATE TABLE Warps (Id INTEGER PRIMARY KEY, WarpName TEXT, X INTEGER, Y INTEGER, WorldID INTEGER, Private INTEGER);
		INSERT INTO Users (ID, Username, Usergroup) VALUES (1, 'qa-admin', 'superadmin');
		INSERT INTO Regions (Id, X1, Y1, width, height, RegionName, WorldID, UserIds, Protected, Groups, Owner, Z)
		VALUES (9, 10, 20, 30, 40, 'spawn', 1, 'qa-admin', 1, 'admin', 'qa-admin', 0);
		INSERT INTO Warps (Id, WarpName, X, Y, WorldID, Private)
		VALUES (4, 'home', 100, 200, 1, 0);
	`)
	if err != nil {
		database.Close()
		t.Fatalf("seed modern TShock schema: %v", err)
	}
	database.Close()
	roomStorage = tshockRoomStorageStub{room: &models.Room{ID: roomID, ServerType: "tshock"}}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/regions", GetTShockRegions)
	router.GET("/warps", GetTShockWarps)

	regionsResponse := httptest.NewRecorder()
	router.ServeHTTP(regionsResponse, httptest.NewRequest(http.MethodGet, "/regions?roomId=17", nil))
	if regionsResponse.Code != http.StatusOK {
		t.Fatalf("regions status=%d body=%s", regionsResponse.Code, regionsResponse.Body.String())
	}
	var regionsPayload struct {
		Data struct {
			Regions []TShockRegion `json:"regions"`
			Total   int            `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(regionsResponse.Body.Bytes(), &regionsPayload); err != nil {
		t.Fatalf("decode regions response: %v; body=%s", err, regionsResponse.Body.String())
	}
	if regionsPayload.Data.Total != 1 || len(regionsPayload.Data.Regions) != 1 {
		t.Fatalf("regions payload=%s, want one region", regionsResponse.Body.String())
	}
	region := regionsPayload.Data.Regions[0]
	if region.ID != 9 || region.Name != "spawn" || region.X != 10 || region.Y != 20 || region.Width != 30 || region.Height != 40 || region.Users != "qa-admin" || region.Locked != 1 {
		t.Fatalf("modern region=%+v, want normalized TShock 6 fields", region)
	}

	warpsResponse := httptest.NewRecorder()
	router.ServeHTTP(warpsResponse, httptest.NewRequest(http.MethodGet, "/warps?roomId=17", nil))
	if warpsResponse.Code != http.StatusOK {
		t.Fatalf("warps status=%d body=%s", warpsResponse.Code, warpsResponse.Body.String())
	}
	var warpsPayload struct {
		Data struct {
			Warps []TShockWarp `json:"warps"`
			Total int          `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(warpsResponse.Body.Bytes(), &warpsPayload); err != nil {
		t.Fatalf("decode warps response: %v; body=%s", err, warpsResponse.Body.String())
	}
	if warpsPayload.Data.Total != 1 || len(warpsPayload.Data.Warps) != 1 {
		t.Fatalf("warps payload=%s, want one warp", warpsResponse.Body.String())
	}
	warp := warpsPayload.Data.Warps[0]
	if warp.ID != 4 || warp.Name != "home" || warp.X != 100 || warp.Y != 200 || fmt.Sprint(warp.WorldID) != "1" {
		t.Fatalf("modern warp=%+v (worldID type %T), want normalized TShock 6 fields", warp, warp.WorldID)
	}
}
