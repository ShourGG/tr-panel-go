package api

import (
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/utils"
)

type finalizedSessionFixture struct {
	playerID  int
	sessionID int
}

func insertExitEvidenceSession(t *testing.T, roomID int, name string, joinedAt time.Time) finalizedSessionFixture {
	t.Helper()
	result, err := db.DB.Exec(`INSERT INTO players (name, room_id, status) VALUES (?, ?, 'online')`, name, roomID)
	if err != nil {
		t.Fatalf("insert player: %v", err)
	}
	playerID, _ := result.LastInsertId()
	if _, err := db.DB.Exec(`INSERT INTO player_stats (player_id, total_play_time, login_count) VALUES (?, 0, 1)`, playerID); err != nil {
		t.Fatalf("insert player stats: %v", err)
	}
	result, err = db.DB.Exec(`INSERT INTO player_sessions (player_id, room_id, join_time) VALUES (?, ?, ?)`, playerID, roomID, joinedAt)
	if err != nil {
		t.Fatalf("insert active session: %v", err)
	}
	sessionID, _ := result.LastInsertId()
	return finalizedSessionFixture{playerID: int(playerID), sessionID: int(sessionID)}
}

func (fixture finalizedSessionFixture) read(t *testing.T) (leaveTime time.Time, duration, totalPlayTime int, lastLogout time.Time) {
	t.Helper()
	var leave, logout sql.NullTime
	if err := db.DB.QueryRow(`
		SELECT s.leave_time, s.duration, st.total_play_time, st.last_logout_time
		FROM player_sessions s JOIN player_stats st ON st.player_id = s.player_id
		WHERE s.id = ?
	`, fixture.sessionID).Scan(&leave, &duration, &totalPlayTime, &logout); err != nil {
		t.Fatalf("read finalized session: %v", err)
	}
	if !leave.Valid || !logout.Valid {
		t.Fatalf("session leave=%v logout=%v, want a closed session with a logout time", leave, logout)
	}
	return leave.Time, duration, totalPlayTime, logout.Time
}

func withinSecond(got, want time.Time) bool {
	difference := got.Sub(want)
	return difference >= -time.Second && difference <= time.Second
}

func stubRoomActivityEvidence(t *testing.T, now time.Time, exits map[int]utils.ProcessExit) {
	t.Helper()
	oldClock := roomPlayerActivityClock
	oldExit := lastRoomProcessExit
	oldProbe := probePersistedRoomProcess
	roomPlayerActivityClock = func() time.Time { return now }
	lastRoomProcessExit = func(roomID int) (utils.ProcessExit, bool) {
		exit, ok := exits[roomID]
		return exit, ok
	}
	probePersistedRoomProcess = func(int) (persistedRoomProcessState, error) {
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() {
		roomPlayerActivityClock = oldClock
		lastRoomProcessExit = oldExit
		probePersistedRoomProcess = oldProbe
	})
}

// A room process that exits at T but is only reconciled at T+1h must close
// its sessions at T, not at the moment the exit was noticed.
func TestCrashedRoomSessionsCloseAtRecordedExitTime(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "crashed-room")
	identity := utils.ProcessIdentity{PID: 515151, Generation: 41}
	if err := updateRoomStatusWithRuntimeIdentity(room.ID, "running", identity.PID, identity.Generation); err != nil {
		t.Fatalf("persist running room: %v", err)
	}
	t.Cleanup(func() { _ = forgetRuntimeFinalization(room.ID) })

	exitedAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	stubRoomActivityEvidence(t, exitedAt.Add(time.Hour), map[int]utils.ProcessExit{
		room.ID: {Identity: identity, ExitedAt: exitedAt},
	})
	session := insertExitEvidenceSession(t, room.ID, "CrashVictim", exitedAt.Add(-30*time.Minute))

	persisted, err := roomStorage.GetByID(room.ID)
	if err != nil || persisted == nil {
		t.Fatalf("load room: room=%#v err=%v", persisted, err)
	}
	if active := syncRoomRuntimeState(persisted); active {
		t.Fatal("crashed room was still reported active")
	}

	leaveTime, duration, totalPlayTime, lastLogout := session.read(t)
	if !withinSecond(leaveTime, exitedAt) || !withinSecond(lastLogout, exitedAt) {
		t.Fatalf("leave=%s logout=%s, want the recorded exit time %s", leaveTime, lastLogout, exitedAt)
	}
	if duration != 1800 || totalPlayTime != 1800 {
		t.Fatalf("duration=%d totalPlayTime=%d, want 1800 (exit - join), not the hour until the sync", duration, totalPlayTime)
	}
	if persisted.Status != "stopped" {
		t.Fatalf("room status=%q after reconciling the crash, want stopped", persisted.Status)
	}
}

// Stop/Restart/Delete first persist the stopped row (PID 0) and then finalize.
// When the process had crashed long before the operator clicked Stop, the
// reaper's record of that last generation still supplies the leave time.
func TestStopAfterCrashClosesSessionsAtRecordedExitTime(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "stopped-after-crash-room")
	exitedAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	stubRoomActivityEvidence(t, exitedAt.Add(time.Hour), map[int]utils.ProcessExit{
		room.ID: {Identity: utils.ProcessIdentity{PID: 545454, Generation: 3}, ExitedAt: exitedAt},
	})
	played := insertExitEvidenceSession(t, room.ID, "Played", exitedAt.Add(-45*time.Minute))
	// The log monitor reads the log a few seconds late, so a join can be
	// stamped just after the exit; it must close as an empty session.
	lateJoin := exitedAt.Add(3 * time.Second)
	late := insertExitEvidenceSession(t, room.ID, "LateJoin", lateJoin)

	if err := finalizeRoomPlayerActivity(room.ID); err != nil {
		t.Fatalf("finalize stopped room: %v", err)
	}
	if leaveTime, duration, total, _ := played.read(t); !withinSecond(leaveTime, exitedAt) || duration != 2700 || total != 2700 {
		t.Fatalf("played session leave=%s duration=%d total=%d, want %s and 2700 seconds", leaveTime, duration, total, exitedAt)
	}
	if leaveTime, duration, total, _ := late.read(t); !withinSecond(leaveTime, lateJoin) || duration != 0 || total != 0 {
		t.Fatalf("late-join session leave=%s duration=%d total=%d, want an empty session closed at its join time %s", leaveTime, duration, total, lateJoin)
	}
}

// An exit record for a different generation than the one persisted for the
// room is not evidence for this room's sessions.
func TestExitRecordOfAnotherGenerationIsIgnored(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "regenerated-room")
	if err := updateRoomStatusWithRuntimeIdentity(room.ID, "running", 525252, 8); err != nil {
		t.Fatalf("persist running room: %v", err)
	}
	t.Cleanup(func() { _ = forgetRuntimeFinalization(room.ID) })

	finalizeAt := time.Now().Truncate(time.Second)
	stubRoomActivityEvidence(t, finalizeAt, map[int]utils.ProcessExit{
		room.ID: {Identity: utils.ProcessIdentity{PID: 525252, Generation: 7}, ExitedAt: finalizeAt.Add(-time.Hour)},
	})
	session := insertExitEvidenceSession(t, room.ID, "NextGeneration", finalizeAt.Add(-10*time.Minute))

	persisted, err := roomStorage.GetByID(room.ID)
	if err != nil || persisted == nil {
		t.Fatalf("load room: room=%#v err=%v", persisted, err)
	}
	syncRoomRuntimeState(persisted)
	if leaveTime, duration, _, _ := session.read(t); !withinSecond(leaveTime, finalizeAt) || duration != 600 {
		t.Fatalf("leave=%s duration=%d, want the finalize time %s and 600 seconds", leaveTime, duration, finalizeAt)
	}
}

// After a panel restart the exit record is gone. The startup pass closes the
// sessions the dead generation left open at its last heartbeat, moved forward
// to the room log's last write when the server printed something afterwards.
func TestStartupSyncClosesLeftoverSessionsWithHeartbeatEvidence(t *testing.T) {
	heartbeatAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	finalizeAt := heartbeatAt.Add(time.Hour)
	identity := utils.ProcessIdentity{PID: 535353, Generation: 12}
	testCases := []struct {
		name      string
		heartbeat *utils.ProcessIdentity
		logWrite  time.Time
		wantLeave time.Time
	}{
		{
			name:      "last heartbeat",
			heartbeat: &identity,
			logWrite:  heartbeatAt.Add(-10 * time.Minute),
			wantLeave: heartbeatAt,
		},
		{
			name:      "log written after the last heartbeat",
			heartbeat: &identity,
			logWrite:  heartbeatAt.Add(2 * time.Minute),
			wantLeave: heartbeatAt.Add(2 * time.Minute),
		},
		{
			name:      "heartbeat of another generation",
			heartbeat: &utils.ProcessIdentity{PID: identity.PID, Generation: identity.Generation - 1},
			logWrite:  heartbeatAt,
			wantLeave: finalizeAt,
		},
		{
			name:      "no heartbeat",
			logWrite:  heartbeatAt,
			wantLeave: finalizeAt,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			setupLivePlayerStatsContractDB(t)
			oldLogsDir := config.LogsDir
			config.LogsDir = t.TempDir()
			t.Cleanup(func() { config.LogsDir = oldLogsDir })

			room := createLivePlayerStatsRoom(t, "restarted-panel-room")
			if err := updateRoomStatusWithRuntimeIdentity(room.ID, "running", identity.PID, identity.Generation); err != nil {
				t.Fatalf("persist running room: %v", err)
			}
			t.Cleanup(func() { _ = forgetRuntimeFinalization(room.ID) })
			stubRoomActivityEvidence(t, finalizeAt, nil)

			if testCase.heartbeat != nil {
				if err := recordRoomRuntimeHeartbeat(room.ID, *testCase.heartbeat, heartbeatAt); err != nil {
					t.Fatalf("record heartbeat: %v", err)
				}
			}
			logPath := config.RoomLogFile(room.ID)
			if err := os.WriteFile(logPath, []byte("[STDOUT] : Saving world...\n"), 0644); err != nil {
				t.Fatalf("write room log: %v", err)
			}
			if err := os.Chtimes(logPath, testCase.logWrite, testCase.logWrite); err != nil {
				t.Fatalf("set room log time: %v", err)
			}
			joinedAt := heartbeatAt.Add(-30 * time.Minute)
			session := insertExitEvidenceSession(t, room.ID, "Survivor", joinedAt)

			syncActiveRoomRuntimeStates()

			leaveTime, duration, totalPlayTime, _ := session.read(t)
			wantDuration := models.SessionSeconds(joinedAt, testCase.wantLeave)
			if !withinSecond(leaveTime, testCase.wantLeave) || duration != wantDuration || totalPlayTime != wantDuration {
				t.Fatalf("leave=%s duration=%d total=%d, want leave %s and %d seconds", leaveTime, duration, totalPlayTime, testCase.wantLeave, wantDuration)
			}
			reloaded, err := roomStorage.GetByID(room.ID)
			if err != nil || reloaded == nil || reloaded.Status != "stopped" {
				t.Fatalf("room after startup sync=%#v err=%v, want stopped", reloaded, err)
			}
		})
	}
}

func insertRuntimeEvidenceRoomWithID(t *testing.T, roomID int, name string) {
	t.Helper()
	// A fixed, otherwise unused room ID keeps the reaper's global per-room exit
	// record of this test's real child process away from other tests' rooms.
	if _, err := db.DB.Exec(`
		INSERT INTO rooms (id, name, server_type, world_file, port, max_players, password, mod_profile, status)
		VALUES (?, ?, 'vanilla', ?, ?, 8, '', '', 'stopped')
	`, roomID, name, name+".wld", 18000+roomID%1000); err != nil {
		t.Fatalf("insert room %d: %v", roomID, err)
	}
}

func startRuntimeEvidenceHelper(t *testing.T, roomID int) *utils.Process {
	t.Helper()
	process, err := utils.StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=^TestRoomRuntimePIDMismatchHelper$", "--"},
		"",
		map[string]string{roomRuntimePIDMismatchHelperEnv: "1"},
		io.Discard,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start room helper process: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(roomID); exists && current == process {
			_ = utils.StopProcess(roomID)
		}
		_ = forgetRuntimeFinalization(roomID)
	})
	if err := updateRoomStatusWithRuntimeIdentity(roomID, "running", process.GetPID(), process.Generation()); err != nil {
		t.Fatalf("persist running room: %v", err)
	}
	return process
}

// End to end with a real child: the reaper's exit time, not the later
// runtime sync, becomes the leave time.
func TestRuntimeSyncAfterRealProcessExitUsesReapedExitTime(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	const roomID = 61001
	insertRuntimeEvidenceRoomWithID(t, roomID, "real-exit-room")
	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(int) (persistedRoomProcessState, error) {
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	process := startRuntimeEvidenceHelper(t, roomID)
	joinedAt := time.Now().Add(-30 * time.Minute)
	session := insertExitEvidenceSession(t, roomID, "RealExit", joinedAt)

	if err := process.SendCommand("exit"); err != nil {
		t.Fatalf("ask helper to exit: %v", err)
	}
	waitForRoomRuntimeContract(t, 5*time.Second, func() bool { return !process.IsRunning() }, "helper process exit")
	exitObservedAt := time.Now()
	// The crash is noticed later than it happened.
	time.Sleep(2 * time.Second)

	room, err := roomStorage.GetByID(roomID)
	if err != nil || room == nil {
		t.Fatalf("load room: room=%#v err=%v", room, err)
	}
	if active := syncRoomRuntimeState(room); active {
		t.Fatal("exited room was still reported active")
	}

	leaveTime, duration, _, _ := session.read(t)
	if leaveTime.After(exitObservedAt) {
		t.Fatalf("leave=%s is after the exit was observed at %s; the sync time was used", leaveTime, exitObservedAt)
	}
	if maxDuration := int(exitObservedAt.Sub(joinedAt).Seconds()) + 1; duration > maxDuration {
		t.Fatalf("duration=%d, want at most %d (exit - join)", duration, maxDuration)
	}
}

// Every monitor pass records a heartbeat for live room processes; that is
// the evidence used after a panel restart.
func TestRuntimeMonitorPassRecordsHeartbeatForLiveRoom(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	const roomID = 61002
	insertRuntimeEvidenceRoomWithID(t, roomID, "heartbeat-room")
	process := startRuntimeEvidenceHelper(t, roomID)

	before := time.Now().Add(-time.Second)
	syncActiveRoomRuntimeStates()
	after := time.Now().Add(time.Second)

	tx, err := db.DB.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	heartbeat, ok, err := loadRoomRuntimeHeartbeat(tx, roomID)
	if err != nil || !ok {
		t.Fatalf("heartbeat=%+v ok=%v err=%v, want a recorded heartbeat", heartbeat, ok, err)
	}
	if heartbeat.Identity != process.Identity() {
		t.Fatalf("heartbeat identity=%+v, want %+v", heartbeat.Identity, process.Identity())
	}
	if heartbeat.SeenAt.Before(before) || heartbeat.SeenAt.After(after) {
		t.Fatalf("heartbeat time=%s outside [%s, %s]", heartbeat.SeenAt, before, after)
	}
}

func TestRoomRuntimeHeartbeatTableIsCreatedBySchema(t *testing.T) {
	oldDB := db.DB
	if err := db.Init(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatalf("initialize temporary database: %v", err)
	}
	isolateRoomProcessExitRecords(t)
	t.Cleanup(func() {
		_ = db.Close()
		db.DB = oldDB
	})
	if err := recordRoomRuntimeHeartbeat(7, utils.ProcessIdentity{PID: 70, Generation: 3}, time.Now()); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	if err := recordRoomRuntimeHeartbeat(7, utils.ProcessIdentity{PID: 71, Generation: 4}, time.Now()); err != nil {
		t.Fatalf("replace heartbeat: %v", err)
	}
	var count, pid, generation int
	if err := db.DB.QueryRow(`SELECT COUNT(*), MAX(pid), MAX(generation) FROM room_runtime_heartbeats WHERE room_id = 7`).Scan(&count, &pid, &generation); err != nil {
		t.Fatalf("read heartbeat: %v", err)
	}
	if count != 1 || pid != 71 || generation != 4 {
		t.Fatalf("heartbeat rows=%d pid=%d generation=%d, want one row for the latest generation", count, pid, generation)
	}
}
