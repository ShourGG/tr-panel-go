package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

func insertOnlineCountPlayer(t *testing.T, name, status string, roomID int) int {
	t.Helper()
	result, err := db.DB.Exec(`INSERT INTO players (name, room_id, status) VALUES (?, ?, ?)`, name, roomID, status)
	if err != nil {
		t.Fatalf("insert player %s: %v", name, err)
	}
	id, _ := result.LastInsertId()
	return int(id)
}

func insertOnlineCountSession(t *testing.T, playerID, roomID int, joinTime time.Time, leaveTime *time.Time) int {
	t.Helper()
	var leave interface{}
	if leaveTime != nil {
		leave = *leaveTime
	}
	result, err := db.DB.Exec(`
		INSERT INTO player_sessions (player_id, room_id, join_time, leave_time)
		VALUES (?, ?, ?, ?)
	`, playerID, roomID, joinTime, leave)
	if err != nil {
		t.Fatalf("insert session for player %d in room %d: %v", playerID, roomID, err)
	}
	id, _ := result.LastInsertId()
	return int(id)
}

// insertDetachedOnlineCountSession inserts an open session whose room was
// deleted: room deletion detaches sessions by setting room_id to NULL.
func insertDetachedOnlineCountSession(t *testing.T, playerID int, joinTime time.Time) int {
	t.Helper()
	result, err := db.DB.Exec(`
		INSERT INTO player_sessions (player_id, room_id, join_time) VALUES (?, NULL, ?)
	`, playerID, joinTime)
	if err != nil {
		t.Fatalf("insert detached session for player %d: %v", playerID, err)
	}
	id, _ := result.LastInsertId()
	return int(id)
}

// setOnlineCountRoomStatus marks a room running without a process. GET /rooms
// would reconcile such a row to stopped, so tests of live rooms read
// getRoomOnlinePlayerCounts directly.
func setOnlineCountRoomStatus(t *testing.T, roomID int, status string) {
	t.Helper()
	if _, err := db.DB.Exec(`UPDATE rooms SET status = ? WHERE id = ?`, status, roomID); err != nil {
		t.Fatalf("set room %d status %s: %v", roomID, status, err)
	}
}

func readOnlineCounts(t *testing.T) map[int]int {
	t.Helper()
	counts, err := getRoomOnlinePlayerCounts()
	if err != nil {
		t.Fatalf("read room online counts: %v", err)
	}
	return counts
}

func readOnlineCountPresence(t *testing.T, playerID int) (status string, roomID int) {
	t.Helper()
	if err := db.DB.QueryRow(`SELECT status, room_id FROM players WHERE id = ?`, playerID).Scan(&status, &roomID); err != nil {
		t.Fatalf("read player %d: %v", playerID, err)
	}
	return status, roomID
}

func getRoomsOnlineCounts(t *testing.T) map[int]int {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/rooms", GetRooms)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/rooms", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GetRooms status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Success bool          `json:"success"`
		Data    []models.Room `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !payload.Success {
		t.Fatalf("unexpected room payload: %s", response.Body.String())
	}
	counts := make(map[int]int)
	for _, room := range payload.Data {
		counts[room.ID] = room.OnlinePlayers
	}
	return counts
}

// Room counts come from live sessions, not from the single per-name presence
// row, which only remembers the room of the latest join or leave.
func TestRoomOnlinePlayerCountsCountDistinctPlayersWithLiveSessions(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	firstRoom := createLivePlayerStatsRoom(t, "count-first-room")
	secondRoom := createLivePlayerStatsRoom(t, "count-second-room")
	setOnlineCountRoomStatus(t, firstRoom.ID, "running")
	setOnlineCountRoomStatus(t, secondRoom.ID, "preparing")
	now := time.Now()
	leftAt := now.Add(-time.Minute)

	// Alice switched from the second room to the first one. The first room's
	// join was read before the second room's leave, which left the presence row
	// at offline/second room.
	alice := insertOnlineCountPlayer(t, "Alice", "offline", secondRoom.ID)
	insertOnlineCountSession(t, alice, secondRoom.ID, now.Add(-10*time.Minute), &leftAt)
	insertOnlineCountSession(t, alice, firstRoom.ID, now.Add(-2*time.Minute), nil)

	// Two different people called Bob play in both rooms at once.
	bob := insertOnlineCountPlayer(t, "Bob", "online", secondRoom.ID)
	insertOnlineCountSession(t, bob, firstRoom.ID, now.Add(-5*time.Minute), nil)
	insertOnlineCountSession(t, bob, secondRoom.ID, now.Add(-4*time.Minute), nil)

	// A duplicated open session must not count Carol twice.
	carol := insertOnlineCountPlayer(t, "Carol", "online", secondRoom.ID)
	insertOnlineCountSession(t, carol, secondRoom.ID, now.Add(-3*time.Minute), nil)
	insertOnlineCountSession(t, carol, secondRoom.ID, now.Add(-1*time.Minute), nil)

	counts := readOnlineCounts(t)
	if counts[firstRoom.ID] != 2 || counts[secondRoom.ID] != 2 {
		t.Fatalf("online player counts=%v, want first room 2 (Alice, Bob) and second room 2 (Bob, Carol)", counts)
	}
}

// Sessions left open in a stopped room (v1.0.0 never closed sessions on stop)
// or in a deleted room are not players of any room. The stopped room's card
// must not show them, and a player whose real presence is elsewhere still
// counts there.
func TestRoomOnlinePlayerCountsIgnoreLeftoverSessionsOfStoppedAndDeletedRooms(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	liveRoom := createLivePlayerStatsRoom(t, "count-live-room")
	stoppedRoom := createLivePlayerStatsRoom(t, "count-stopped-room")
	setOnlineCountRoomStatus(t, liveRoom.ID, "running")
	const deletedRoomID = 9090
	longAgo := time.Now().Add(-90 * 24 * time.Hour)

	// Presence offline; only a leftover session points at the stopped room.
	ghost := insertOnlineCountPlayer(t, "Ghost", "offline", stoppedRoom.ID)
	insertOnlineCountSession(t, ghost, stoppedRoom.ID, longAgo, nil)
	// A presence-only player (no live session) in the running room counts
	// there even though a leftover session points at a deleted room.
	legacy := insertOnlineCountPlayer(t, "Legacy", "online", liveRoom.ID)
	insertOnlineCountSession(t, legacy, deletedRoomID, longAgo, nil)
	insertDetachedOnlineCountSession(t, legacy, longAgo)

	counts := readOnlineCounts(t)
	if counts[stoppedRoom.ID] != 0 || counts[deletedRoomID] != 0 || counts[liveRoom.ID] != 1 {
		t.Fatalf("online player counts=%v, want stopped room 0, deleted room 0 and the live room 1 (Legacy)", counts)
	}

	// The same through GET /rooms for a stopped room, which the runtime sync
	// leaves alone.
	setOnlineCountRoomStatus(t, liveRoom.ID, "stopped")
	if _, err := db.DB.Exec(`UPDATE players SET status = 'offline' WHERE id = ?`, legacy); err != nil {
		t.Fatalf("set Legacy offline: %v", err)
	}
	counts = getRoomsOnlineCounts(t)
	if counts[stoppedRoom.ID] != 0 || counts[liveRoom.ID] != 0 {
		t.Fatalf("GET /rooms counts=%v, want 0 for both stopped rooms", counts)
	}
}

// Finalizing one room closes only that room's sessions. A same-named player
// still playing in another room stays online there and keeps counting.
func TestFinalizeRoomKeepsPlayerOnlineWithLiveSessionInAnotherRoom(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	firstRoom := createLivePlayerStatsRoom(t, "finalize-first-room")
	secondRoom := createLivePlayerStatsRoom(t, "finalize-second-room")
	setOnlineCountRoomStatus(t, firstRoom.ID, "running")
	now := time.Now()

	alice := insertOnlineCountPlayer(t, "Alice", "online", secondRoom.ID)
	insertOnlineCountSession(t, alice, firstRoom.ID, now.Add(-5*time.Minute), nil)
	insertOnlineCountSession(t, alice, secondRoom.ID, now.Add(-4*time.Minute), nil)
	bob := insertOnlineCountPlayer(t, "Bob", "online", secondRoom.ID)
	insertOnlineCountSession(t, bob, secondRoom.ID, now.Add(-3*time.Minute), nil)

	if err := finalizeRoomPlayerActivity(secondRoom.ID); err != nil {
		t.Fatalf("finalize second room: %v", err)
	}

	for _, expected := range []struct {
		playerID int
		status   string
		roomID   int
	}{
		{alice, "online", firstRoom.ID},
		{bob, "offline", secondRoom.ID},
	} {
		if status, roomID := readOnlineCountPresence(t, expected.playerID); status != expected.status || roomID != expected.roomID {
			t.Fatalf("player %d presence=%q/room %d, want %q/room %d", expected.playerID, status, roomID, expected.status, expected.roomID)
		}
	}
	var openFirstRoomSession sql.NullInt64
	if err := db.DB.QueryRow(`
		SELECT id FROM player_sessions WHERE player_id = ? AND room_id = ? AND leave_time IS NULL
	`, alice, firstRoom.ID).Scan(&openFirstRoomSession); err != nil {
		t.Fatalf("Alice's first-room session was closed by the second room's finalizer: %v", err)
	}

	counts := readOnlineCounts(t)
	if counts[firstRoom.ID] != 1 || counts[secondRoom.ID] != 0 {
		t.Fatalf("online player counts=%v, want first room 1 and second room 0", counts)
	}
}

// A leftover open session in a stopped room, a deleted room (dangling ID or
// detached NULL) must not keep a player online when the room they were
// really in is finalized.
func TestFinalizeRoomIgnoresLeftoverSessionsWhenDerivingPresence(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	finalizedRoom := createLivePlayerStatsRoom(t, "finalize-real-room")
	stoppedRoom := createLivePlayerStatsRoom(t, "finalize-stale-room")
	const deletedRoomID = 9191
	now := time.Now()
	longAgo := now.Add(-90 * 24 * time.Hour)

	players := map[string]int{}
	for _, leftover := range []struct {
		name   string
		insert func(playerID int)
	}{
		{"StoppedLeftover", func(playerID int) { insertOnlineCountSession(t, playerID, stoppedRoom.ID, longAgo, nil) }},
		{"DanglingLeftover", func(playerID int) { insertOnlineCountSession(t, playerID, deletedRoomID, longAgo, nil) }},
		{"DetachedLeftover", func(playerID int) { insertDetachedOnlineCountSession(t, playerID, longAgo) }},
	} {
		playerID := insertOnlineCountPlayer(t, leftover.name, "online", finalizedRoom.ID)
		leftover.insert(playerID)
		insertOnlineCountSession(t, playerID, finalizedRoom.ID, now.Add(-5*time.Minute), nil)
		players[leftover.name] = playerID
	}

	if err := finalizeRoomPlayerActivity(finalizedRoom.ID); err != nil {
		t.Fatalf("finalize room: %v", err)
	}
	for name, playerID := range players {
		if status, roomID := readOnlineCountPresence(t, playerID); status != "offline" || roomID != finalizedRoom.ID {
			t.Fatalf("%s presence=%q/room %d, want offline/room %d", name, status, roomID, finalizedRoom.ID)
		}
	}
}
