package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"terraria-panel/db"

	"github.com/gin-gonic/gin"
)

func getPlayerListRows(t *testing.T, target string) map[string]map[string]interface{} {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/players", GetPlayers)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", target, response.Code, response.Body.String())
	}
	var payload struct {
		Success bool                     `json:"success"`
		Data    []map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %s: %v", target, err)
	}
	if !payload.Success {
		t.Fatalf("GET %s failed: %s", target, response.Body.String())
	}
	rows := make(map[string]map[string]interface{})
	for _, row := range payload.Data {
		name, _ := row["name"].(string)
		rows[name] = row
	}
	return rows
}

func playTimeOf(t *testing.T, row map[string]interface{}) float64 {
	t.Helper()
	value, ok := row["playTime"].(float64)
	if !ok {
		t.Fatalf("row %v has no numeric playTime field", row)
	}
	return value
}

// GET /players is the player list page's data source. playTime is seconds:
// the stored total plus the session that is still in progress, under the
// json field name the frontend reads.
func TestGetPlayersPlayTimeIncludesInProgressSession(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "player-list-room")
	// Players are online only in a running (or preparing) room.
	setOnlineCountRoomStatus(t, room.ID, "running")
	now := time.Now()

	active := insertOnlineCountPlayer(t, "Active", "online", room.ID)
	if _, err := db.DB.Exec(`INSERT INTO player_stats (player_id, total_play_time, login_count) VALUES (?, 60, 2)`, active); err != nil {
		t.Fatalf("insert active stats: %v", err)
	}
	leftAt := now.Add(-20 * time.Minute)
	insertOnlineCountSession(t, active, room.ID, now.Add(-21*time.Minute), &leftAt)
	insertOnlineCountSession(t, active, room.ID, now.Add(-5*time.Minute), nil)

	stored := insertOnlineCountPlayer(t, "Stored", "offline", room.ID)
	if _, err := db.DB.Exec(`INSERT INTO player_stats (player_id, total_play_time, login_count) VALUES (?, 180, 1)`, stored); err != nil {
		t.Fatalf("insert stored stats: %v", err)
	}

	all := getPlayerListRows(t, "/players?status=all")
	if len(all) != 2 {
		t.Fatalf("status=all rows=%v, want Active and Stored", all)
	}
	// 60 stored seconds plus about 300 seconds of the open session; the closed
	// session is already part of the stored total and is not added again.
	if got := playTimeOf(t, all["Active"]); got < 359 || got > 370 {
		t.Fatalf("Active playTime=%v, want stored 60 + in-progress ~300 seconds", got)
	}
	if got := playTimeOf(t, all["Stored"]); got != 180 {
		t.Fatalf("Stored playTime=%v, want 180", got)
	}
	if online, _ := all["Active"]["online"].(bool); !online {
		t.Fatalf("Active row=%v, want online=true", all["Active"])
	}
	if _, hasJoinTime := all["Active"]["joinTime"]; !hasJoinTime {
		t.Fatalf("Active row=%v, want the open session's joinTime", all["Active"])
	}

	online := getPlayerListRows(t, "/players")
	if len(online) != 1 {
		t.Fatalf("default (online) rows=%v, want only Active", online)
	}
	if got := playTimeOf(t, online["Active"]); got < 359 || got > 370 {
		t.Fatalf("online Active playTime=%v, want stored 60 + in-progress ~300 seconds", got)
	}
}
