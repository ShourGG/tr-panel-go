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
	"time"

	"terraria-panel/config"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
	_ "github.com/glebarez/go-sqlite"
)

func TestAddTShockBanDurationBoundary(t *testing.T) {
	databasePath := setupTShockBanContractRoom(t, 73)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/bans", AddTShockBan)

	negative := performJSONRequest(t, router, http.MethodPost, "/bans?roomId=73",
		`{"identifier":"uuid:negative-duration","reason":"negative duration","banningUser":"QA","duration":-1}`)
	assertInvalidTShockBanDuration(t, negative)
	if got := countTShockBans(t, databasePath); got != 0 {
		t.Fatalf("PlayerBans count=%d want=0 after rejected negative duration", got)
	}

	permanent := performJSONRequest(t, router, http.MethodPost, "/bans?roomId=73",
		`{"identifier":"uuid:permanent-duration","reason":"permanent duration","banningUser":"QA","duration":0}`)
	if permanent.Code != http.StatusOK {
		t.Fatalf("permanent duration status=%d body=%s", permanent.Code, permanent.Body.String())
	}
	_, permanentExpiration := queryTShockBanTimes(t, databasePath, "uuid:permanent-duration")
	wantPermanentExpiration := timeToTShockTicks(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC))
	if permanentExpiration != wantPermanentExpiration {
		t.Fatalf("permanent expiration=%d want=%d", permanentExpiration, wantPermanentExpiration)
	}

	const largestWholeMinuteInTimeDuration int64 = (1<<63 - 1) / int64(time.Minute)
	before := currentTShockTicks()
	accepted := performJSONRequest(t, router, http.MethodPost, "/bans?roomId=73", fmt.Sprintf(
		`{"identifier":"uuid:max-duration","reason":"duration boundary","banningUser":"QA","duration":%d}`,
		largestWholeMinuteInTimeDuration,
	))
	after := currentTShockTicks()
	if accepted.Code != http.StatusOK {
		t.Fatalf("maximum safe duration status=%d body=%s", accepted.Code, accepted.Body.String())
	}
	dateTicks, expirationTicks := queryTShockBanTimes(t, databasePath, "uuid:max-duration")
	if dateTicks < before || dateTicks > after {
		t.Fatalf("ban date=%d outside request window [%d,%d]", dateTicks, before, after)
	}
	const ticksPerMinute int64 = 60 * 10_000_000
	if expirationTicks-dateTicks != largestWholeMinuteInTimeDuration*ticksPerMinute {
		t.Fatalf("expiration delta=%d ticks, want %d", expirationTicks-dateTicks, largestWholeMinuteInTimeDuration*ticksPerMinute)
	}

	rejected := performJSONRequest(t, router, http.MethodPost, "/bans?roomId=73", fmt.Sprintf(
		`{"identifier":"uuid:overflow-duration","reason":"duration overflow","banningUser":"QA","duration":%d}`,
		largestWholeMinuteInTimeDuration+1,
	))
	assertInvalidTShockBanDuration(t, rejected)
	if got := countTShockBans(t, databasePath); got != 2 {
		t.Fatalf("PlayerBans count=%d want=2 after rejected overflow", got)
	}
}

func assertInvalidTShockBanDuration(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid duration status=%d want=%d body=%s", response.Code, http.StatusBadRequest, response.Body.String())
	}
	var payload struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode invalid duration response: %v body=%s", err, response.Body.String())
	}
	if payload.Success || payload.Code != "TSHOCK_BAN_DURATION_INVALID" {
		t.Fatalf("invalid duration payload=%s", response.Body.String())
	}
}

func TestAddTShockBanWaitsForConcurrentTShockWriter(t *testing.T) {
	databasePath := setupTShockBanContractRoom(t, 74)

	lockDatabase, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer lockDatabase.Close()
	lockDatabase.SetMaxOpenConns(1)
	transaction, err := lockDatabase.Begin()
	if err != nil {
		t.Fatalf("begin lock transaction: %v", err)
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec(`INSERT INTO PlayerBans (Identifier, Reason, BanningUser, Date, Expiration) VALUES ('uuid:lock-holder', 'lock holder', 'QA', 1, 2)`); err != nil {
		t.Fatalf("acquire SQLite write lock: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/bans", AddTShockBan)
	responseChannel := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		responseChannel <- performJSONRequest(t, router, http.MethodPost, "/bans?roomId=74", `{"identifier":"uuid:waiter","reason":"lock wait","banningUser":"QA","duration":5}`)
	}()

	var earlyResponse *httptest.ResponseRecorder
	select {
	case earlyResponse = <-responseChannel:
	case <-time.After(time.Second):
	}
	if err := transaction.Commit(); err != nil {
		t.Fatalf("release SQLite write lock: %v", err)
	}
	if earlyResponse != nil {
		t.Fatalf("request returned before lock release: status=%d body=%s", earlyResponse.Code, earlyResponse.Body.String())
	}

	select {
	case response := <-responseChannel:
		if response.Code != http.StatusOK {
			t.Fatalf("request after lock release status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request did not complete after SQLite lock release")
	}
	if got := countTShockBans(t, databasePath); got != 2 {
		t.Fatalf("PlayerBans count=%d want=2 after lock holder and waiter", got)
	}
}

func setupTShockBanContractRoom(t *testing.T, roomID int) string {
	t.Helper()
	oldDataDir, oldServersDir, oldRoomStorage := config.DataDir, config.ServersDir, roomStorage
	root := t.TempDir()
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	roomStorage = &tshockRoomContractStorage{rooms: map[int]models.Room{
		roomID: {ID: roomID, ServerType: "tshock"},
	}}
	t.Cleanup(func() {
		config.DataDir, config.ServersDir, roomStorage = oldDataDir, oldServersDir, oldRoomStorage
	})

	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock")
	databasePath := filepath.Join(roomDir, "tshock.sqlite")
	seedTShockUsersDatabase(t, databasePath, "ban-contract-user")
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`), 0644); err != nil {
		t.Fatalf("write room config: %v", err)
	}
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatalf("open ban fixture: %v", err)
	}
	if _, err := database.Exec(`CREATE TABLE PlayerBans (
		TicketNumber INTEGER PRIMARY KEY AUTOINCREMENT,
		Identifier TEXT,
		Reason TEXT,
		BanningUser TEXT,
		Date INTEGER,
		Expiration INTEGER
	)`); err != nil {
		database.Close()
		t.Fatalf("create PlayerBans: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close ban fixture: %v", err)
	}
	return databasePath
}

func queryTShockBanTimes(t *testing.T, databasePath, identifier string) (dateTicks, expirationTicks int64) {
	t.Helper()
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.QueryRow("SELECT Date, Expiration FROM PlayerBans WHERE Identifier = ?", identifier).Scan(&dateTicks, &expirationTicks); err != nil {
		t.Fatalf("query ban %q: %v", identifier, err)
	}
	return dateTicks, expirationTicks
}

func countTShockBans(t *testing.T, databasePath string) int {
	t.Helper()
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var count int
	if err := database.QueryRow("SELECT COUNT(*) FROM PlayerBans").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}
