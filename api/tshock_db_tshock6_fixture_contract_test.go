package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/glebarez/go-sqlite"
	"terraria-panel/config"
	"terraria-panel/models"
)

// TestTShock6FixtureDeepSchemaBrowserPayload exercises the current API against
// the SQLite file produced by the disposable TShock 6.1.0 package. The source
// fixture is copied to a temp root before adding deterministic, non-sensitive
// rows, so this test never mutates the package or any server-owned database.
//
// Run with:
//
//	TSHOCK6_FIXTURE_DB=/path/to/tshock.sqlite go test ./api -run TShock6FixtureDeepSchemaBrowserPayload
func TestTShock6FixtureDeepSchemaBrowserPayload(t *testing.T) {
	fixturePath := strings.TrimSpace(os.Getenv("TSHOCK6_FIXTURE_DB"))
	if fixturePath == "" {
		fixturePath = `D:\CodexData\terraria-tshock6-qa-20260826\runtime\tshock\tshock.sqlite`
	}
	if _, err := os.Stat(fixturePath); err != nil {
		t.Skipf("TShock 6 fixture is not available at %q: %v", fixturePath, err)
	}

	oldDataDir, oldServersDir, oldRoomStorage := config.DataDir, config.ServersDir, roomStorage
	root := t.TempDir()
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomID := 61
	roomStorage = &tshockRoomContractStorage{rooms: map[int]models.Room{
		roomID: {ID: roomID, ServerType: "tshock"},
	}}
	t.Cleanup(func() {
		config.DataDir, config.ServersDir, roomStorage = oldDataDir, oldServersDir, oldRoomStorage
	})

	globalDir := filepath.Join(config.ServersDir, "tshock")
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock")
	roomDBPath := filepath.Join(roomDir, "nested", "room.sqlite")
	if err := os.MkdirAll(globalDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(roomDBPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := copyTShockFixtureDatabase(fixturePath, filepath.Join(globalDir, "tshock.sqlite")); err != nil {
		t.Fatalf("copy global fixture: %v", err)
	}
	if err := copyTShockFixtureDatabase(fixturePath, roomDBPath); err != nil {
		t.Fatalf("copy room fixture: %v", err)
	}
	globalConfig := `{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite","MinimumPasswordLength":6,"BCryptWorkFactor":4}}`
	roomConfig := `{"Settings":{"StorageType":"sqlite","SqliteDBPath":"nested/room.sqlite","MinimumPasswordLength":6,"BCryptWorkFactor":4}}`
	if err := os.WriteFile(filepath.Join(globalDir, "config.json"), []byte(globalConfig), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(roomConfig), 0644); err != nil {
		t.Fatal(err)
	}

	seedTShock6FixtureRows(t, roomDBPath, false)
	seedTShock6FixtureRows(t, filepath.Join(globalDir, "tshock.sqlite"), true)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/users", GetTShockUsers)
	router.POST("/users", CreateTShockUser)
	router.PUT("/users", UpdateTShockUser)
	router.DELETE("/users/:id", DeleteTShockUser)
	router.GET("/bans", GetTShockBans)
	router.POST("/bans", AddTShockBan)
	router.DELETE("/bans/:ticketNumber", RemoveTShockBan)
	router.GET("/regions", GetTShockRegions)
	router.GET("/warps", GetTShockWarps)
	router.GET("/logs", GetTShockLogs)
	router.GET("/stats", GetTShockStats)

	roomUsers := doTShock6Request(t, router, http.MethodGet, "/users?roomId=61&page=1&pageSize=20", "")
	assertTShock6HTTP(t, roomUsers, http.StatusOK)
	var usersPayload struct {
		Success bool `json:"success"`
		Data    struct {
			Users  []map[string]any `json:"users"`
			Total  int              `json:"total"`
			RoomID int              `json:"roomId"`
			Scope  string           `json:"scope"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, roomUsers, &usersPayload)
	if !usersPayload.Success || usersPayload.Data.Total != 1 || len(usersPayload.Data.Users) != 1 || usersPayload.Data.RoomID != roomID || usersPayload.Data.Scope != "room" {
		t.Fatalf("room users payload=%s", roomUsers.Body.String())
	}
	if _, leaked := usersPayload.Data.Users[0]["password"]; leaked {
		t.Fatalf("browser payload leaked password field: %s", roomUsers.Body.String())
	}
	if usersPayload.Data.Users[0]["username"] != "fixture-room-user" {
		t.Fatalf("room user=%v", usersPayload.Data.Users[0])
	}

	activeBans := doTShock6Request(t, router, http.MethodGet, "/bans?roomId=61&activeOnly=true&banType=ip", "")
	assertTShock6HTTP(t, activeBans, http.StatusOK)
	var bansPayload struct {
		Success bool `json:"success"`
		Data    struct {
			Bans  []TShockBan `json:"bans"`
			Total int         `json:"total"`
			Scope string      `json:"scope"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, activeBans, &bansPayload)
	if !bansPayload.Success || bansPayload.Data.Total != 1 || len(bansPayload.Data.Bans) != 1 || bansPayload.Data.Scope != "room" {
		t.Fatalf("active bans payload=%s", activeBans.Body.String())
	}
	activeBan := bansPayload.Data.Bans[0]
	if activeBan.Identifier != "ip:203.0.113.61" || activeBan.BanType != "ip" || !activeBan.IsActive || activeBan.DateStr == "" || activeBan.ExpirationStr == "永久" {
		t.Fatalf("active ban=%+v", activeBan)
	}
	allBans := doTShock6Request(t, router, http.MethodGet, "/bans?roomId=61&activeOnly=false&pageSize=20", "")
	assertTShock6HTTP(t, allBans, http.StatusOK)
	var allBansPayload struct {
		Data struct {
			Bans  []TShockBan `json:"bans"`
			Total int         `json:"total"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, allBans, &allBansPayload)
	if allBansPayload.Data.Total != 2 || len(allBansPayload.Data.Bans) != 2 {
		t.Fatalf("all bans payload=%s", allBans.Body.String())
	}
	var permanentSeen bool
	for _, ban := range allBansPayload.Data.Bans {
		if ban.Identifier == "name:permanent" {
			permanentSeen = ban.ExpirationStr == "永久" && ban.Expiration > 0
		}
	}
	if !permanentSeen {
		t.Fatalf("permanent ban normalization failed: %s", allBans.Body.String())
	}

	regions := doTShock6Request(t, router, http.MethodGet, "/regions?roomId=61", "")
	assertTShock6HTTP(t, regions, http.StatusOK)
	var regionsPayload struct {
		Success bool `json:"success"`
		Data    struct {
			Regions []TShockRegion `json:"regions"`
			Total   int            `json:"total"`
			Scope   string         `json:"scope"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, regions, &regionsPayload)
	if !regionsPayload.Success || regionsPayload.Data.Total != 1 || len(regionsPayload.Data.Regions) != 1 || regionsPayload.Data.Scope != "room" {
		t.Fatalf("regions payload=%s", regions.Body.String())
	}
	region := regionsPayload.Data.Regions[0]
	if region.Name != "spawn" || region.X != 10 || region.Y != 20 || region.Width != 30 || region.Height != 40 || fmt.Sprint(region.WorldID) != "world-guid-61" || region.Users != "fixture-user" || region.Locked != 1 {
		t.Fatalf("modern region=%+v (worldID type %T)", region, region.WorldID)
	}

	warps := doTShock6Request(t, router, http.MethodGet, "/warps?roomId=61", "")
	assertTShock6HTTP(t, warps, http.StatusOK)
	var warpsPayload struct {
		Success bool `json:"success"`
		Data    struct {
			Warps []TShockWarp `json:"warps"`
			Total int          `json:"total"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, warps, &warpsPayload)
	if !warpsPayload.Success || warpsPayload.Data.Total != 1 || len(warpsPayload.Data.Warps) != 1 {
		t.Fatalf("warps payload=%s", warps.Body.String())
	}
	warp := warpsPayload.Data.Warps[0]
	if warp.Name != "home" || warp.X != 100 || warp.Y != 200 || fmt.Sprint(warp.WorldID) != "world-guid-61" {
		t.Fatalf("modern warp=%+v (worldID type %T)", warp, warp.WorldID)
	}

	logs := doTShock6Request(t, router, http.MethodGet, "/logs?roomId=61&pageSize=20", "")
	assertTShock6HTTP(t, logs, http.StatusOK)
	var logsPayload struct {
		Success bool `json:"success"`
		Data    struct {
			Logs  []TShockLog `json:"logs"`
			Total int         `json:"total"`
			Scope string      `json:"scope"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, logs, &logsPayload)
	if !logsPayload.Success || logsPayload.Data.Total != 2 || len(logsPayload.Data.Logs) != 2 || logsPayload.Data.Scope != "room" {
		t.Fatalf("logs payload=%s", logs.Body.String())
	}
	var logUserSeen, nullableLogSeen bool
	for _, row := range logsPayload.Data.Logs {
		if row.Username == "fixture-room-user" && row.Command == "/version" {
			logUserSeen = true
		}
		if row.Username == "" && row.Date == "" {
			nullableLogSeen = true
		}
	}
	if !logUserSeen || !nullableLogSeen {
		t.Fatalf("logs rows=%+v", logsPayload.Data.Logs)
	}
	filteredLogs := doTShock6Request(t, router, http.MethodGet, "/logs?roomId=61&pageSize=20&username=fixture", "")
	assertTShock6HTTP(t, filteredLogs, http.StatusOK)
	var filteredLogsPayload struct {
		Data struct {
			Logs  []TShockLog `json:"logs"`
			Total int         `json:"total"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, filteredLogs, &filteredLogsPayload)
	if filteredLogsPayload.Data.Total != 1 || len(filteredLogsPayload.Data.Logs) != 1 || filteredLogsPayload.Data.Logs[0].Username != "fixture-room-user" {
		t.Fatalf("filtered logs payload=%s", filteredLogs.Body.String())
	}
	nullableLogs := doTShock6Request(t, router, http.MethodGet, "/logs?roomId=61&pageSize=20&username=fixture-room-user", "")
	assertTShock6HTTP(t, nullableLogs, http.StatusOK)
	var nullableLogsPayload struct {
		Data struct {
			Logs []TShockLog `json:"logs"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, nullableLogs, &nullableLogsPayload)
	if len(nullableLogsPayload.Data.Logs) != 1 || nullableLogsPayload.Data.Logs[0].Username != "fixture-room-user" {
		t.Fatalf("filtered log row=%s", nullableLogs.Body.String())
	}

	stats := doTShock6Request(t, router, http.MethodGet, "/stats?roomId=61", "")
	assertTShock6HTTP(t, stats, http.StatusOK)
	var statsPayload struct {
		Success bool `json:"success"`
		Data    struct {
			UserCount      int      `json:"userCount"`
			ActiveBanCount int      `json:"activeBanCount"`
			TotalBanCount  int      `json:"totalBanCount"`
			RegionCount    int      `json:"regionCount"`
			WarpCount      int      `json:"warpCount"`
			MissingTables  []string `json:"missingTables"`
			RoomID         int      `json:"roomId"`
			Scope          string   `json:"scope"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, stats, &statsPayload)
	if !statsPayload.Success || statsPayload.Data.UserCount != 1 || statsPayload.Data.ActiveBanCount != 2 || statsPayload.Data.TotalBanCount != 2 || statsPayload.Data.RegionCount != 1 || statsPayload.Data.WarpCount != 1 || statsPayload.Data.RoomID != roomID || statsPayload.Data.Scope != "room" || len(statsPayload.Data.MissingTables) != 0 || !strings.Contains(stats.Body.String(), `"missingTables":[]`) {
		t.Fatalf("stats payload=%s", stats.Body.String())
	}

	// Exercise browser writes against the same modern fixture schema.
	created := doTShock6Request(t, router, http.MethodPost, "/users?roomId=61", `{"username":"browser-created","password":"fixture-pass","uuid":"uuid-created","usergroup":"admin"}`)
	assertTShock6HTTP(t, created, http.StatusOK)
	var createdPayload struct {
		Success bool `json:"success"`
		Data    struct {
			FirstUser bool `json:"firstUser"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, created, &createdPayload)
	if !createdPayload.Success || createdPayload.Data.FirstUser {
		t.Fatalf("create user payload=%s", created.Body.String())
	}
	createdID := queryFixtureUserID(t, roomDBPath, "browser-created")
	updated := doTShock6Request(t, router, http.MethodPut, "/users?roomId=61", fmt.Sprintf(`{"id":%d,"uuid":"uuid-updated","usergroup":"trusted"}`, createdID))
	assertTShock6HTTP(t, updated, http.StatusOK)
	deleted := doTShock6Request(t, router, http.MethodDelete, fmt.Sprintf("/users/%d?roomId=61", createdID), "")
	assertTShock6HTTP(t, deleted, http.StatusOK)
	if queryFixtureUserCount(t, roomDBPath, "browser-created") != 0 {
		t.Fatal("room user delete did not remove browser-created row")
	}

	addedBan := doTShock6Request(t, router, http.MethodPost, "/bans?roomId=61", `{"identifier":"uuid:browser-ban","reason":"fixture test","banningUser":"QA","duration":5}`)
	assertTShock6HTTP(t, addedBan, http.StatusOK)
	newTicket := queryFixtureBanTicket(t, roomDBPath, "uuid:browser-ban")
	beforeRemoval := currentTShockTicks()
	removedBan := doTShock6Request(t, router, http.MethodDelete, fmt.Sprintf("/bans/%d?roomId=61", newTicket), "")
	assertTShock6HTTP(t, removedBan, http.StatusOK)
	afterRemoval := currentTShockTicks()
	if expiration := queryFixtureBanExpiration(t, roomDBPath, newTicket); expiration < beforeRemoval || expiration > afterRemoval {
		t.Fatalf("removed ban expiration=%d was outside removal window [%d,%d]", expiration, beforeRemoval, afterRemoval)
	}

	globalUsers := doTShock6Request(t, router, http.MethodGet, "/users?page=1&pageSize=20", "")
	assertTShock6HTTP(t, globalUsers, http.StatusOK)
	var globalPayload struct {
		Data struct {
			Users []struct {
				Username string `json:"username"`
			}
			Scope  string `json:"scope"`
			RoomID int    `json:"roomId"`
		} `json:"data"`
	}
	decodeTShock6JSON(t, globalUsers, &globalPayload)
	if len(globalPayload.Data.Users) != 1 || globalPayload.Data.Users[0].Username != "fixture-global-user" || globalPayload.Data.Scope != "plugin-server" || globalPayload.Data.RoomID != 0 {
		t.Fatalf("global isolation payload=%s", globalUsers.Body.String())
	}
}

func copyTShockFixtureDatabase(src, dst string) error {
	input, err := os.Open(src)
	if err != nil {
		return err
	}
	defer input.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	output, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		return err
	}
	return output.Close()
}

func seedTShock6FixtureRows(t *testing.T, path string, global bool) {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	username := "fixture-room-user"
	worldID := "world-guid-61"
	if global {
		username = "fixture-global-user"
		worldID = "world-guid-global"
	}
	if _, err := database.Exec(`INSERT INTO Users (Username, Password, UUID, Usergroup, Registered, LastAccessed, KnownIPs) VALUES (?, 'fixture-hash', ?, 'admin', '2026-08-26T00:00:00', '2026-08-26T00:01:00', '203.0.113.61')`, username, "uuid-"+username); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}
	if global {
		return
	}
	now := currentTShockTicks()
	if _, err := database.Exec(`INSERT INTO PlayerBans (Identifier, Reason, BanningUser, Date, Expiration) VALUES ('ip:203.0.113.61', 'fixture active', 'QA', ?, ?), ('name:permanent', 'fixture permanent', 'QA', ?, ?)`, now-10000000, now+3600*10000000, now-20000000, permanentTShockFixtureTicks()); err != nil {
		t.Fatalf("insert fixture bans: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO Regions (X1, Y1, width, height, RegionName, WorldID, UserIds, Protected, Groups, Owner, Z) VALUES (10, 20, 30, 40, 'spawn', ?, 'fixture-user', 1, 'admin', 'fixture-owner', 2)`, worldID); err != nil {
		t.Fatalf("insert fixture region: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO Warps (WarpName, X, Y, WorldID, Private) VALUES ('home', 100, 200, ?, 'False')`, worldID); err != nil {
		t.Fatalf("insert fixture warp: %v", err)
	}
	if _, err := database.Exec(`CREATE TABLE Logs (ID INTEGER PRIMARY KEY AUTOINCREMENT, Username TEXT, IP TEXT, Command TEXT, Date TEXT); INSERT INTO Logs (Username, IP, Command, Date) VALUES (?, '203.0.113.61', '/version', '2026-08-26T00:02:00'), (NULL, NULL, NULL, NULL)`, username); err != nil {
		t.Fatalf("insert fixture logs: %v", err)
	}
}

func permanentTShockFixtureTicks() int64 {
	return time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC).Unix()*10000000 + tshockTicksOffset
}

func queryFixtureUserID(t *testing.T, path, username string) int {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var id int
	if err := database.QueryRow("SELECT ID FROM Users WHERE Username = ?", username).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func queryFixtureUserCount(t *testing.T, path, username string) int {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var count int
	if err := database.QueryRow("SELECT COUNT(*) FROM Users WHERE Username = ?", username).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func queryFixtureBanTicket(t *testing.T, path, identifier string) int {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var ticket int
	if err := database.QueryRow("SELECT TicketNumber FROM PlayerBans WHERE Identifier = ?", identifier).Scan(&ticket); err != nil {
		t.Fatal(err)
	}
	return ticket
}

func queryFixtureBanExpiration(t *testing.T, path string, ticket int) int64 {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var expiration int64
	if err := database.QueryRow("SELECT Expiration FROM PlayerBans WHERE TicketNumber = ?", ticket).Scan(&expiration); err != nil {
		t.Fatal(err)
	}
	return expiration
}

func doTShock6Request(t *testing.T, router http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func assertTShock6HTTP(t *testing.T, response *httptest.ResponseRecorder, want int) {
	t.Helper()
	if response.Code != want {
		t.Fatalf("HTTP=%d want=%d body=%s", response.Code, want, response.Body.String())
	}
}

func decodeTShock6JSON(t *testing.T, response *httptest.ResponseRecorder, destination any) {
	t.Helper()
	if err := json.Unmarshal(response.Body.Bytes(), destination); err != nil {
		t.Fatalf("decode JSON: %v body=%s", err, response.Body.String())
	}
}
