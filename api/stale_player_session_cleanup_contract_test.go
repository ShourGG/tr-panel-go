package api

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/utils"
)

type staleSessionState struct {
	open          bool
	leaveTime     time.Time
	duration      int
	totalPlayTime int
	lastLogout    sql.NullTime
}

func readStaleSessionState(t *testing.T, sessionID int) staleSessionState {
	t.Helper()
	var leave, logout sql.NullTime
	var state staleSessionState
	if err := db.DB.QueryRow(`
		SELECT s.leave_time, COALESCE(s.duration, 0), COALESCE(st.total_play_time, 0), st.last_logout_time
		FROM player_sessions s LEFT JOIN player_stats st ON st.player_id = s.player_id
		WHERE s.id = ?
	`, sessionID).Scan(&leave, &state.duration, &state.totalPlayTime, &logout); err != nil {
		t.Fatalf("read session %d: %v", sessionID, err)
	}
	state.open = !leave.Valid
	state.leaveTime = leave.Time
	state.lastLogout = logout
	return state
}

func insertStaleSessionStats(t *testing.T, playerID, totalPlayTime int, lastLogout *time.Time) {
	t.Helper()
	var logout interface{}
	if lastLogout != nil {
		logout = *lastLogout
	}
	if _, err := db.DB.Exec(`
		INSERT INTO player_stats (player_id, total_play_time, login_count, last_logout_time) VALUES (?, ?, 1, ?)
	`, playerID, totalPlayTime, logout); err != nil {
		t.Fatalf("insert stats for player %d: %v", playerID, err)
	}
}

func writeStaleRoomLog(t *testing.T, roomID int, modTime time.Time) {
	t.Helper()
	logPath := config.RoomLogFile(roomID)
	if err := os.WriteFile(logPath, []byte("[STDOUT] Leftover has joined.\n"), 0644); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	if err := os.Chtimes(logPath, modTime, modTime); err != nil {
		t.Fatalf("set room log time: %v", err)
	}
}

func useStaleSessionLogsDir(t *testing.T) {
	t.Helper()
	oldLogsDir := config.LogsDir
	config.LogsDir = t.TempDir()
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
}

// Sessions left open in rooms that were already stopped or deleted when the
// panel starts are closed once, at the best evidence of when their room was
// last active and never at the startup time. Sessions of active rooms are
// left to the runtime sync.
func TestStartupClosesLeftoverSessionsOfStoppedAndDeletedRooms(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	useStaleSessionLogsDir(t)
	now := time.Now().Truncate(time.Second)

	stoppedRoom := createLivePlayerStatsRoom(t, "stale-stopped-room")
	quietRoom := createLivePlayerStatsRoom(t, "stale-quiet-room")
	heartbeatRoom := createLivePlayerStatsRoom(t, "stale-heartbeat-room")
	liveRoom := createLivePlayerStatsRoom(t, "stale-live-room")
	setOnlineCountRoomStatus(t, liveRoom.ID, "running")
	const deletedRoomID = 9393

	// The stopped room last wrote its log at lastWrite.
	lastWrite := now.Add(-48 * time.Hour)
	writeStaleRoomLog(t, stoppedRoom.ID, lastWrite)
	leftover := insertOnlineCountPlayer(t, "Leftover", "online", stoppedRoom.ID)
	insertStaleSessionStats(t, leftover, 100, nil)
	leftoverSession := insertOnlineCountSession(t, leftover, stoppedRoom.ID, lastWrite.Add(-time.Hour), nil)
	// A join read just after the room stopped closes empty.
	lateJoin := lastWrite.Add(5 * time.Second)
	late := insertOnlineCountPlayer(t, "LateJoin", "offline", stoppedRoom.ID)
	lateSession := insertOnlineCountSession(t, late, stoppedRoom.ID, lateJoin, nil)

	// No heartbeat and no log: nothing shows how long the player stayed. The
	// session closes empty, and an older leave time never moves the player's
	// later logout back.
	longAgo := now.Add(-90 * 24 * time.Hour)
	recentLogout := now.Add(-24 * time.Hour)
	quiet := insertOnlineCountPlayer(t, "Quiet", "offline", quietRoom.ID)
	insertStaleSessionStats(t, quiet, 500, &recentLogout)
	quietSession := insertOnlineCountSession(t, quiet, quietRoom.ID, longAgo, nil)

	// The last heartbeat of a run whose finalizer failed bounds its sessions.
	heartbeatAt := now.Add(-6 * time.Hour)
	if err := recordRoomRuntimeHeartbeat(heartbeatRoom.ID, utils.ProcessIdentity{PID: 4242, Generation: 9}, heartbeatAt); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	writeStaleRoomLog(t, heartbeatRoom.ID, heartbeatAt.Add(-10*time.Minute))
	beat := insertOnlineCountPlayer(t, "Heartbeat", "online", heartbeatRoom.ID)
	beatSession := insertOnlineCountSession(t, beat, heartbeatRoom.ID, heartbeatAt.Add(-30*time.Minute), nil)

	// Deleted rooms: a dangling ID (deleted before sessions were detached)
	// and a detached session.
	dangling := insertOnlineCountPlayer(t, "Dangling", "online", deletedRoomID)
	danglingSession := insertOnlineCountSession(t, dangling, deletedRoomID, longAgo, nil)
	detached := insertOnlineCountPlayer(t, "Detached", "offline", 0)
	detachedSession := insertDetachedOnlineCountSession(t, detached, longAgo)

	// A same-named player's live session in a running room stays open and
	// becomes the player's presence once the leftover is gone.
	switcher := insertOnlineCountPlayer(t, "Switcher", "online", stoppedRoom.ID)
	switcherStale := insertOnlineCountSession(t, switcher, stoppedRoom.ID, lastWrite.Add(-2*time.Hour), nil)
	switcherLive := insertOnlineCountSession(t, switcher, liveRoom.ID, now.Add(-10*time.Minute), nil)

	if err := closeStalePlayerSessions(now); err != nil {
		t.Fatalf("close stale sessions: %v", err)
	}

	for _, expected := range []struct {
		name      string
		sessionID int
		leave     time.Time
		duration  int
		total     int
	}{
		{"Leftover", leftoverSession, lastWrite, 3600, 3700},
		{"LateJoin", lateSession, lateJoin, 0, 0},
		{"Quiet", quietSession, longAgo, 0, 500},
		{"Heartbeat", beatSession, heartbeatAt, 1800, 1800},
		{"Dangling", danglingSession, longAgo, 0, 0},
		{"Detached", detachedSession, longAgo, 0, 0},
		{"Switcher", switcherStale, lastWrite, 7200, 7200},
	} {
		state := readStaleSessionState(t, expected.sessionID)
		if state.open || !withinSecond(state.leaveTime, expected.leave) ||
			state.duration != expected.duration || state.totalPlayTime != expected.total {
			t.Fatalf("%s session open=%v leave=%s duration=%d total=%d, want closed at %s with duration %d and total %d",
				expected.name, state.open, state.leaveTime, state.duration, state.totalPlayTime,
				expected.leave, expected.duration, expected.total)
		}
	}
	if state := readStaleSessionState(t, leftoverSession); !state.lastLogout.Valid || !withinSecond(state.lastLogout.Time, lastWrite) {
		t.Fatalf("Leftover last logout=%v, want %s", state.lastLogout, lastWrite)
	}
	if state := readStaleSessionState(t, quietSession); !state.lastLogout.Valid || !withinSecond(state.lastLogout.Time, recentLogout) {
		t.Fatalf("Quiet last logout=%v, want the later existing logout %s kept", state.lastLogout, recentLogout)
	}
	if state := readStaleSessionState(t, switcherLive); !state.open {
		t.Fatal("the live session of a running room was closed by the startup cleanup")
	}

	for _, expected := range []struct {
		name     string
		playerID int
		status   string
		roomID   int
	}{
		{"Leftover", leftover, "offline", stoppedRoom.ID},
		{"Heartbeat", beat, "offline", heartbeatRoom.ID},
		{"Dangling", dangling, "offline", deletedRoomID},
		{"Switcher", switcher, "online", liveRoom.ID},
	} {
		if status, roomID := readOnlineCountPresence(t, expected.playerID); status != expected.status || roomID != expected.roomID {
			t.Fatalf("%s presence=%q/room %d, want %q/room %d", expected.name, status, roomID, expected.status, expected.roomID)
		}
	}

	// Starting the stopped room again must not bring its old players back.
	setOnlineCountRoomStatus(t, stoppedRoom.ID, "running")
	if counts := readOnlineCounts(t); counts[stoppedRoom.ID] != 0 || counts[liveRoom.ID] != 1 {
		t.Fatalf("online counts after restarting the stopped room=%v, want it at 0 and the live room at 1", counts)
	}
}

// The runtime monitor runs the cleanup once when the panel starts.
func TestRoomRuntimeMonitorClosesLeftoverSessionsAtStartup(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	useStaleSessionLogsDir(t)
	room := createLivePlayerStatsRoom(t, "stale-monitor-room")
	lastWrite := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	writeStaleRoomLog(t, room.ID, lastWrite)
	player := insertOnlineCountPlayer(t, "MonitorLeftover", "online", room.ID)
	session := insertOnlineCountSession(t, player, room.ID, lastWrite.Add(-20*time.Minute), nil)

	stop := StartRoomRuntimeMonitor()
	stop()

	state := readStaleSessionState(t, session)
	if state.open || !withinSecond(state.leaveTime, lastWrite) || state.duration != 1200 {
		t.Fatalf("session open=%v leave=%s duration=%d, want closed at %s after 1200 seconds", state.open, state.leaveTime, state.duration, lastWrite)
	}
	if status, _ := readOnlineCountPresence(t, player); status != "offline" {
		t.Fatalf("player status=%q, want offline", status)
	}
}
