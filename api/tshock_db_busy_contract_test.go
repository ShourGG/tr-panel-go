package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/glebarez/go-sqlite"
)

func TestTShockMutationsLockBeyondDriverDefaultReturnStableServiceUnavailable(t *testing.T) {
	databasePath := setupTShockBanContractRoom(t, 75)
	seedDatabase, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seedDatabase.Exec(`INSERT INTO PlayerBans (Identifier, Reason, BanningUser, Date, Expiration) VALUES ('uuid:removable', 'removable', 'QA', 1, 2)`); err != nil {
		seedDatabase.Close()
		t.Fatalf("seed removable ban: %v", err)
	}
	if err := seedDatabase.Close(); err != nil {
		t.Fatal(err)
	}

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
	if _, err := transaction.Exec(`INSERT INTO PlayerBans (Identifier, Reason, BanningUser, Date, Expiration) VALUES ('uuid:long-lock-holder', 'long lock holder', 'QA', 1, 2)`); err != nil {
		t.Fatalf("acquire SQLite write lock: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/users", CreateTShockUser)
	router.PUT("/users", UpdateTShockUser)
	router.DELETE("/users/:id", DeleteTShockUser)
	router.POST("/bans", AddTShockBan)
	router.DELETE("/bans/:ticketNumber", RemoveTShockBan)

	testCases := []struct {
		name   string
		method string
		target string
		body   string
	}{
		{name: "create-user", method: http.MethodPost, target: "/users?roomId=75", body: `{"username":"busy-created","password":"password","uuid":"","usergroup":"default"}`},
		{name: "update-user", method: http.MethodPut, target: "/users?roomId=75", body: `{"id":1,"uuid":"busy-update","usergroup":"admin"}`},
		{name: "delete-user", method: http.MethodDelete, target: "/users/1?roomId=75"},
		{name: "add-ban", method: http.MethodPost, target: "/bans?roomId=75", body: `{"identifier":"uuid:long-waiter","reason":"long lock wait","banningUser":"QA","duration":5}`},
		{name: "remove-ban", method: http.MethodDelete, target: "/bans/1?roomId=75"},
	}
	type mutationResult struct {
		name     string
		response *httptest.ResponseRecorder
		elapsed  time.Duration
	}
	responseChannel := make(chan mutationResult, len(testCases))
	started := time.Now()
	for _, testCase := range testCases {
		testCase := testCase
		go func() {
			request := httptest.NewRequest(testCase.method, testCase.target, strings.NewReader(testCase.body))
			if testCase.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			responseChannel <- mutationResult{name: testCase.name, response: response, elapsed: time.Since(started)}
		}()
	}

	results := make([]mutationResult, 0, len(testCases))
	deadline := time.After(12 * time.Second)
	for range testCases {
		select {
		case result := <-responseChannel:
			results = append(results, result)
		case <-deadline:
			t.Fatal("mutations did not return after the driver's default busy timeout")
		}
	}
	if err := transaction.Rollback(); err != nil {
		t.Fatalf("release SQLite write lock: %v", err)
	}

	for _, result := range results {
		assertStableTShockBusyResponse(t, result.name, result.response, result.elapsed)
	}
	if got := countTShockBans(t, databasePath); got != 1 {
		t.Fatalf("PlayerBans count=%d want=1 after all busy mutations were rejected", got)
	}
	verificationDatabase, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer verificationDatabase.Close()
	var userCount int
	if err := verificationDatabase.QueryRow(`SELECT COUNT(*) FROM Users`).Scan(&userCount); err != nil {
		t.Fatal(err)
	}
	if userCount != 1 {
		t.Fatalf("Users count=%d want=1 after all busy mutations were rejected", userCount)
	}
	var uuid, usergroup string
	if err := verificationDatabase.QueryRow(`SELECT UUID, Usergroup FROM Users WHERE ID = 1`).Scan(&uuid, &usergroup); err != nil {
		t.Fatal(err)
	}
	if uuid != "" || usergroup != "admin" {
		t.Fatalf("existing user changed after busy update: uuid=%q usergroup=%q", uuid, usergroup)
	}
}

func assertStableTShockBusyResponse(t *testing.T, name string, response *httptest.ResponseRecorder, elapsed time.Duration) {
	t.Helper()
	t.Logf("%s stable busy response: elapsed=%s status=%d retry-after=%q body=%s", name, elapsed, response.Code, response.Header().Get("Retry-After"), response.Body.String())
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("%s busy status=%d want=%d body=%s", name, response.Code, http.StatusServiceUnavailable, response.Body.String())
	}
	if response.Header().Get("Retry-After") != "1" {
		t.Fatalf("%s Retry-After=%q want=1", name, response.Header().Get("Retry-After"))
	}
	var payload struct {
		Success   bool   `json:"success"`
		Code      string `json:"code"`
		Message   string `json:"message"`
		Retryable bool   `json:"retryable"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %s busy response: %v body=%s", name, err, response.Body.String())
	}
	if payload.Success || payload.Code != "TSHOCK_DB_BUSY" || payload.Message == "" || !payload.Retryable {
		t.Fatalf("%s unstable busy payload=%s", name, response.Body.String())
	}
	upperBody := strings.ToUpper(response.Body.String())
	if strings.Contains(upperBody, "SQLITE_BUSY") || strings.Contains(upperBody, "DATABASE IS LOCKED") {
		t.Fatalf("%s busy response exposes driver internals: %s", name, response.Body.String())
	}
	if elapsed < 4*time.Second || elapsed > 8*time.Second {
		t.Fatalf("%s busy timeout elapsed=%s, expected the driver's roughly five-second default", name, elapsed)
	}
}
