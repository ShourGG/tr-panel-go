package api

import (
	"strings"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/utils"
)

// Test case 57: a session closed by room finalization gets its exact length
// rounded half up as its duration and play time.
func TestFinalizedSessionDurationIsRoundedHalfUp(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "rounded-finalize-room")
	exitedAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	stubRoomActivityEvidence(t, exitedAt.Add(time.Hour), map[int]utils.ProcessExit{
		room.ID: {Identity: utils.ProcessIdentity{PID: 565656, Generation: 5}, ExitedAt: exitedAt},
	})
	joinedAt := exitedAt.Add(-9600 * time.Millisecond)
	session := insertExitEvidenceSession(t, room.ID, "NinePointSix", joinedAt)

	if err := finalizeRoomPlayerActivity(room.ID); err != nil {
		t.Fatalf("finalize room: %v", err)
	}
	leaveTime, duration, totalPlayTime, _ := session.read(t)
	if !leaveTime.Equal(exitedAt) || duration != 10 || totalPlayTime != 10 {
		t.Fatalf("leave=%s duration=%d total=%d, want %s, 10 and 10 (9.6 s rounded)", leaveTime, duration, totalPlayTime, exitedAt)
	}
}

// Test case 58: activity and trend play time add exact durations and round
// once, so short sessions and sessions split across buckets are not each
// truncated.
func TestStatsPlayTimeAddsExactDurationsAndRoundsOnce(t *testing.T) {
	start := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	var sessions []statsSession
	for index := 0; index < 3; index++ {
		joinedAt := start.Add(time.Duration(index) * time.Minute)
		sessions = append(sessions, statsSession{playerID: index + 1, joinTime: joinedAt, leaveTime: joinedAt.Add(1400 * time.Millisecond)})
	}
	if active, seconds := summarizeActivity(sessions, start, end); active != 3 || seconds != 4 {
		t.Fatalf("active=%d play time=%d, want 3 players and 4 s (3 x 1.4 s)", active, seconds)
	}
	_, buckets := summarizeTrendBuckets(sessions, []time.Time{start}, []time.Time{end})
	if len(buckets) != 1 || buckets[0] != 4 {
		t.Fatalf("trend buckets=%v, want [4]", buckets)
	}

	// 2.6 s split 1.3 s / 1.3 s across a bucket edge: the buckets add up to
	// the session's rounded 3 s, and each stays within a second of 1.3 s.
	edge := start.Add(time.Hour)
	split := []statsSession{{playerID: 1, joinTime: edge.Add(-1300 * time.Millisecond), leaveTime: edge.Add(1300 * time.Millisecond)}}
	active, buckets := summarizeTrendBuckets(split, []time.Time{start, edge}, []time.Time{edge, edge.Add(time.Hour)})
	if len(buckets) != 2 || buckets[0]+buckets[1] != 3 || buckets[0] < 1 || buckets[0] > 2 || buckets[1] < 1 || buckets[1] > 2 {
		t.Fatalf("split session buckets=%v, want two buckets of 1-2 s adding up to 3", buckets)
	}
	if active[0] != 1 || active[1] != 1 {
		t.Fatalf("active=%v, want the player in both buckets", active)
	}
	// Many tiny sessions spread over buckets still add up to the exact total.
	var many []statsSession
	var starts, ends []time.Time
	for index := 0; index < 10; index++ {
		bucketStart := start.Add(time.Duration(index) * time.Hour)
		starts = append(starts, bucketStart)
		ends = append(ends, bucketStart.Add(time.Hour))
		many = append(many, statsSession{playerID: 1, joinTime: bucketStart, leaveTime: bucketStart.Add(1400 * time.Millisecond)})
	}
	_, buckets = summarizeTrendBuckets(many, starts, ends)
	total := 0
	for _, seconds := range buckets {
		total += seconds
	}
	if total != 14 {
		t.Fatalf("buckets=%v add up to %d, want 14 (10 x 1.4 s)", buckets, total)
	}
}

// Test case 59: the SQL play time of a session in progress is its exact
// elapsed time rounded half up, whatever form its join_time is stored in.
func TestActiveSessionPlayTimeSQLRoundsElapsedTime(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "rounded-live-room")
	setOnlineCountRoomStatus(t, room.ID, "running")

	// The real expression against SQLite's own clock.
	shanghai := time.FixedZone("CST", 8*60*60)
	livePlayer := insertStatsTimePlayer(t, "LiveRounded", room.ID)
	joinedAt := time.Now().Add(-10600 * time.Millisecond)
	insertRawStatsSession(t, livePlayer, room.ID, joinedAt.In(shanghai).Format("2006-01-02 15:04:05.999999999-07:00"), nil)
	before := time.Now()
	var seconds int
	if err := db.DB.QueryRow(`SELECT `+activeSessionPlayTimeSQL+` FROM players p WHERE p.id = ?`, livePlayer).Scan(&seconds); err != nil {
		t.Fatalf("query live play time: %v", err)
	}
	after := time.Now()
	if low, high := models.SessionSeconds(joinedAt, before), models.SessionSeconds(joinedAt, after); seconds < low || seconds > high {
		t.Fatalf("live play time=%d, want %d..%d (10.6 s rounded)", seconds, low, high)
	}

	// The same expression with 'now' pinned, for exact values.
	pinned := strings.ReplaceAll(activeSessionPlayTimeSQL, "julianday('now')", "julianday(?)")
	if strings.Count(pinned, "julianday(?)") != 2 {
		t.Fatalf("expression no longer reads the clock through julianday('now'): %s", activeSessionPlayTimeSQL)
	}
	for _, testCase := range []struct {
		name     string
		joinTime string
		now      string
		want     int
	}{
		{"driver form with an offset and nanoseconds", "2026-01-02 00:00:00.123456789+08:00", "2026-01-01T16:00:10.723456789Z", 11},
		{"RFC3339 UTC", "2026-01-01T16:00:00.5Z", "2026-01-01T16:00:10.1Z", 10},
		{"CURRENT_TIMESTAMP style UTC", "2026-01-01 16:00:00", "2026-01-01 16:00:07.7", 8},
		{"just under half a second", "2026-01-01 16:00:00", "2026-01-01 16:00:00.4", 0},
		{"join after now", "2026-01-01 16:00:05", "2026-01-01 16:00:00", 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			playerID := insertStatsTimePlayer(t, "Pinned "+testCase.name, room.ID)
			insertRawStatsSession(t, playerID, room.ID, testCase.joinTime, nil)
			var got int
			if err := db.DB.QueryRow(`SELECT `+pinned+` FROM players p WHERE p.id = ?`, testCase.now, testCase.now, playerID).Scan(&got); err != nil {
				t.Fatalf("query pinned play time: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("play time=%d, want %d", got, testCase.want)
			}
		})
	}
}
