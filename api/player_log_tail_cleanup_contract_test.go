package api

import (
	"os"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/utils"
)

func writeRoomLogWithLastWrite(t *testing.T, roomID int, lastWrite time.Time, lines ...string) {
	t.Helper()
	logPath := config.RoomLogFile(roomID)
	content := "[STDOUT] " + strings.Join(lines, "\n[STDOUT] ") + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0644); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	if err := os.Chtimes(logPath, lastWrite, lastWrite); err != nil {
		t.Fatalf("set room log time: %v", err)
	}
}

// L7: a player left at T, the room's process died at T+5m and the panel only
// cleans up at T+1h. The leave line the log monitor never applied wins over
// the room's last heartbeat; a player whose last line is a join stays until
// the heartbeat.
func TestStaleSessionsHonorLeaveLinesInRoomLogTail(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	useStaleSessionLogsDir(t)
	now := time.Now().Truncate(time.Second)
	leftAt := now.Add(-time.Hour)
	crashedAt := leftAt.Add(5 * time.Minute)

	room := createLivePlayerStatsRoom(t, "tail-stopped-room")
	if err := recordRoomRuntimeHeartbeat(room.ID, utils.ProcessIdentity{PID: 4343, Generation: 7}, crashedAt); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	writeRoomLogWithLastWrite(t, room.ID, leftAt,
		"203.0.113.9:5000正在连接……",
		"Crash(1)已加入。",
		"203.0.113.10:5001正在连接……",
		"Stayer已加入。",
		"Crash(1)已离开。",
	)
	leaver := insertExitEvidenceSession(t, room.ID, "Crash(1)", leftAt.Add(-30*time.Minute))
	stayer := insertExitEvidenceSession(t, room.ID, "Stayer", leftAt.Add(-20*time.Minute))

	if err := closeStalePlayerSessions(now); err != nil {
		t.Fatalf("close stale sessions: %v", err)
	}

	leaveTime, duration, total, lastLogout := leaver.read(t)
	if !withinSecond(leaveTime, leftAt) || duration != 1800 || total != 1800 || !withinSecond(lastLogout, leftAt) {
		t.Fatalf("Crash(1) leave=%s duration=%d total=%d logout=%s, want the leave line at %s and 1800s",
			leaveTime, duration, total, lastLogout, leftAt)
	}
	leaveTime, duration, total, _ = stayer.read(t)
	if !withinSecond(leaveTime, crashedAt) || duration != 1500 || total != 1500 {
		t.Fatalf("Stayer leave=%s duration=%d total=%d, want the heartbeat at %s and 1500s", leaveTime, duration, total, crashedAt)
	}
}

// L7 for a room still marked running: the exit record of the crashed
// generation is later than the leave line, so the leave line wins.
func TestCrashedRoomHonorsLeaveLineBeforeRecordedExit(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	useStaleSessionLogsDir(t)
	room := createLivePlayerStatsRoom(t, "tail-crashed-room")
	identity := utils.ProcessIdentity{PID: 525252, Generation: 42}
	if err := updateRoomStatusWithRuntimeIdentity(room.ID, "running", identity.PID, identity.Generation); err != nil {
		t.Fatalf("persist running room: %v", err)
	}
	t.Cleanup(func() { _ = forgetRuntimeFinalization(room.ID) })

	leftAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	exitedAt := leftAt.Add(5 * time.Minute)
	stubRoomActivityEvidence(t, leftAt.Add(time.Hour), map[int]utils.ProcessExit{
		room.ID: {Identity: identity, ExitedAt: exitedAt},
	})
	writeRoomLogWithLastWrite(t, room.ID, leftAt, "玩家甲已加入。", "玩家甲已离开。")
	session := insertExitEvidenceSession(t, room.ID, "玩家甲", leftAt.Add(-10*time.Minute))

	persisted, err := roomStorage.GetByID(room.ID)
	if err != nil || persisted == nil {
		t.Fatalf("load room: room=%#v err=%v", persisted, err)
	}
	if active := syncRoomRuntimeState(persisted); active {
		t.Fatal("crashed room was still reported active")
	}

	leaveTime, duration, total, _ := session.read(t)
	if !withinSecond(leaveTime, leftAt) || duration != 600 || total != 600 {
		t.Fatalf("leave=%s duration=%d total=%d, want the leave line at %s, not the exit at %s", leaveTime, duration, total, leftAt, exitedAt)
	}
}

// The log tail is only evidence for an earlier end: a leave line can never
// move a session past the room's exit evidence or before its own join.
func TestRoomLogTailLeaveNeverExtendsOrInvertsASession(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	useStaleSessionLogsDir(t)
	now := time.Now().Truncate(time.Second)
	heartbeatAt := now.Add(-2 * time.Hour)
	lastWrite := now.Add(-time.Hour)

	room := createLivePlayerStatsRoom(t, "tail-bounded-room")
	if err := recordRoomRuntimeHeartbeat(room.ID, utils.ProcessIdentity{PID: 4444, Generation: 8}, heartbeatAt); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	// The log was written after the heartbeat (the heartbeat is older than
	// the last write), so the log's time is the room's end evidence itself.
	writeRoomLogWithLastWrite(t, room.ID, lastWrite, "Late已加入。", "Late已离开。", "Early已加入。", "Early已离开。")
	late := insertExitEvidenceSession(t, room.ID, "Late", lastWrite.Add(10*time.Second))
	early := insertExitEvidenceSession(t, room.ID, "Early", lastWrite.Add(-time.Minute))

	if err := closeStalePlayerSessions(now); err != nil {
		t.Fatalf("close stale sessions: %v", err)
	}
	leaveTime, duration, _, _ := late.read(t)
	if !withinSecond(leaveTime, lastWrite.Add(10*time.Second)) || duration != 0 {
		t.Fatalf("Late leave=%s duration=%d, want an empty session at its join", leaveTime, duration)
	}
	leaveTime, duration, _, _ = early.read(t)
	if !withinSecond(leaveTime, lastWrite) || duration != 60 {
		t.Fatalf("Early leave=%s duration=%d, want the log's last write and 60s", leaveTime, duration)
	}
}
