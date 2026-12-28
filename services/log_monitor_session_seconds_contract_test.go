package services

import (
	"testing"
	"time"

	"terraria-panel/models"
)

// Test case 56: a session's duration and the play time it adds are its exact
// length rounded half up, not truncated.
func TestLogMonitorRoundsSessionDurationHalfUp(t *testing.T) {
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	joinedAt := time.Now().Add(-time.Hour).Truncate(time.Second).Add(123 * time.Millisecond)
	leftAt := joinedAt.Add(2997 * time.Millisecond)
	roomLog.write(t, "203.0.113.9:5000正在连接……", joinedAt.Add(-time.Second))
	roomLog.write(t, "玩家甲已加入。", joinedAt)
	roomLog.write(t, "玩家甲已离开。", leftAt)

	fixture.monitor.processRoomLog(room)

	sessions := readLoggedSessions(t, fixture)
	if len(sessions) != 1 || !sessions[0].leaveTime.Valid {
		t.Fatalf("sessions=%+v, want one closed session", sessions)
	}
	if sessions[0].duration != 3 || sessions[0].duration != models.SessionSeconds(joinedAt, leftAt) {
		t.Fatalf("duration=%d, want 3 (2.997 s rounded)", sessions[0].duration)
	}
	var totalPlayTime int
	if err := fixture.monitor.db.QueryRow(`
		SELECT st.total_play_time FROM player_stats st JOIN players p ON p.id = st.player_id WHERE p.name = ?
	`, "玩家甲").Scan(&totalPlayTime); err != nil {
		t.Fatalf("read player stats: %v", err)
	}
	if totalPlayTime != 3 {
		t.Fatalf("total_play_time=%d, want the session's 3 seconds", totalPlayTime)
	}
}

// After each poll the monitor tells the process which lines it has read, so
// the arrival journal only keeps the unread ones.
func TestLogMonitorReleasesReadLinesFromTheArrivalJournal(t *testing.T) {
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	var released []int64
	fixture.monitor.roomRuntimeReleaseLines = func(*models.Room) func(int64) {
		return func(end int64) { released = append(released, end) }
	}
	at := time.Now().Add(-time.Minute)
	roomLog.write(t, "玩家甲已加入。", at)
	fixture.monitor.processRoomLog(room)
	firstEnd := roomLog.size
	roomLog.write(t, "玩家甲已离开。", at.Add(time.Second))
	fixture.monitor.processRoomLog(room)
	if len(released) != 2 || released[0] != firstEnd || released[1] != roomLog.size {
		t.Fatalf("released=%v, want [%d %d]", released, firstEnd, roomLog.size)
	}
	// A poll that finds nothing new releases nothing.
	fixture.monitor.processRoomLog(room)
	if len(released) != 2 {
		t.Fatalf("released=%v after an empty poll", released)
	}
}
