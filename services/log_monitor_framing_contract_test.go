package services

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"terraria-panel/models"
	"terraria-panel/utils"
)

// parseRoomLogEventForTest reads one room log line the way the monitor does,
// ignoring its class.
func parseRoomLogEventForTest(line, serverType string) logMonitorEvent {
	_, _, content, ok := parseRoomLogLine(line)
	if !ok {
		return logMonitorEvent{}
	}
	return parseLogMonitorEvent(content, serverType)
}

// feed applies room log lines, one millisecond apart from start, and
// returns the time of each line.
func (fixture *logMonitorLineFixture) feed(room *models.Room, start time.Time, lines ...string) []time.Time {
	times := make([]time.Time, len(lines))
	for index, line := range lines {
		times[index] = start.Add(time.Duration(index) * time.Millisecond)
		fixture.monitor.parseRoomLineAt(line, room.ID, room.ServerType, times[index])
	}
	return times
}

type playerStatsRow struct {
	loginCount    int
	totalPlayTime int
}

func (fixture *logMonitorLineFixture) statsOf(t *testing.T, name string) playerStatsRow {
	t.Helper()
	var row playerStatsRow
	if err := fixture.monitor.db.QueryRow(`
		SELECT st.login_count, st.total_play_time FROM player_stats st JOIN players p ON p.id = st.player_id WHERE p.name = ?
	`, name).Scan(&row.loginCount, &row.totalPlayTime); err != nil {
		t.Fatalf("read stats of %q: %v", name, err)
	}
	return row
}

func (fixture *logMonitorLineFixture) sessionsOf(t *testing.T, name string) []loggedSession {
	t.Helper()
	var sessions []loggedSession
	for _, session := range readLoggedSessions(t, fixture) {
		if session.playerName == name {
			sessions = append(sessions, session)
		}
	}
	return sessions
}

func (fixture *logMonitorLineFixture) pending(room *models.Room) []pendingPlayerConnection {
	fixture.monitor.mu.RLock()
	defer fixture.monitor.mu.RUnlock()
	return append([]pendingPlayerConnection(nil), fixture.monitor.pendingPlayerIPs[room.ID]...)
}

func pendingEndpoints(pending []pendingPlayerConnection) []string {
	endpoints := make([]string, 0, len(pending))
	for _, entry := range pending {
		marker := ""
		if entry.uncertain {
			marker = "?"
		}
		endpoints = append(endpoints, entry.endpoint+marker)
	}
	return endpoints
}

// writeRaw appends a complete room log line, prefix included, and records
// its arrival.
func (roomLog *arrivalRoomLog) writeRaw(t *testing.T, line string, arrivedAt time.Time) {
	t.Helper()
	file, err := os.OpenFile(roomLog.path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open room log: %v", err)
	}
	defer file.Close()
	text := line + "\n"
	if _, err := file.WriteString(text); err != nil {
		t.Fatalf("append room log: %v", err)
	}
	roomLog.size += int64(len(text))
	roomLog.arrivals[roomLog.size] = arrivedAt
}

func testBaseTime() time.Time {
	return time.Now().Add(-time.Hour).Truncate(time.Millisecond)
}

// M1, the P7 replay from the v1.5.6 QA host: bob's chat "hi\nzed已加入。" and
// "hi\nalice已离开。" are single console calls, so capture marks both lines
// of each as Part. Neither creates zed nor closes alice.
func TestNewlineChatCannotForgeJoinsOrLeaves(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 1)
	room := fixture.rooms[0]
	fixture.feed(room, testBaseTime(),
		"[STDOUT] 203.0.113.1:1000正在连接……",
		"[STDOUT] alice已加入。",
		"[STDOUT] 203.0.113.2:2000正在连接……",
		"[STDOUT] bob已加入。",
		"[STDOUT+] <bob> hi",
		"[STDOUT+] zed已加入。",
		"[STDOUT+] <bob> hi",
		"[STDOUT+] alice已离开。",
		// A name holding a newline is printed the same way.
		"[STDOUT+] x",
		"[STDOUT+] alice已离开。",
		"[STDOUT+] alice has left.",
		"[STDOUT+] x已加入。",
	)
	want := map[string]logMonitorPlayerRow{
		"alice": online("203.0.113.1"),
		"bob":   online("203.0.113.2"),
	}
	if got := fixture.playerRows(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("players=%+v, want %+v", got, want)
	}
}

// M2, C1: alice's leave was printed right after a full write, so it is
// Uncertain and parked. Her Whole rejoin proves it: Terraria refuses a
// second alice, so the first stay ended at the parked leave.
func TestRejoinConfirmsParkedLeave(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 1)
	room := fixture.rooms[0]
	base := testBaseTime()
	joinedAt, leftAt, rejoinedAt := base, base.Add(90*time.Second), base.Add(5*time.Minute)
	fixture.monitor.parseRoomLineAt("[STDOUT] alice已加入。", room.ID, room.ServerType, joinedAt)
	fixture.monitor.parseRoomLineAt("[STDOUT?] alice已离开。", room.ID, room.ServerType, leftAt)
	if rows := fixture.playerRows(t); rows["alice"] != online("") {
		t.Fatalf("an Uncertain leave closed alice: %+v", rows)
	}
	fixture.monitor.parseRoomLineAt("[STDOUT] alice已加入。", room.ID, room.ServerType, rejoinedAt)

	sessions := fixture.sessionsOf(t, "alice")
	if len(sessions) != 2 {
		t.Fatalf("sessions=%+v, want two", sessions)
	}
	first, second := sessions[0], sessions[1]
	if !first.joinTime.Equal(joinedAt) || !first.leaveTime.Valid || !first.leaveTime.Time.Equal(leftAt) ||
		first.duration != models.SessionSeconds(joinedAt, leftAt) {
		t.Fatalf("first session=%+v, want %s-%s", first, joinedAt, leftAt)
	}
	if !second.joinTime.Equal(rejoinedAt) || second.leaveTime.Valid {
		t.Fatalf("second session=%+v, want open from %s", second, rejoinedAt)
	}
	if stats := fixture.statsOf(t, "alice"); stats.loginCount != 2 || stats.totalPlayTime != 90 {
		t.Fatalf("stats=%+v, want 2 logins and 90 s", stats)
	}
	if _, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventLeave, "alice"); parked {
		t.Fatal("the applied parked leave is still parked")
	}
}

// M3, C2: zed's join was Uncertain and parked; his Whole leave proves he was
// in the room, so one session from the parked join to the leave is recorded,
// without an address.
func TestLeaveConfirmsParkedJoin(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 1)
	room := fixture.rooms[0]
	base := testBaseTime()
	joinedAt, leftAt := base, base.Add(2*time.Minute+700*time.Millisecond)
	fixture.monitor.parseRoomLineAt("[STDOUT] 203.0.113.9:5000正在连接……", room.ID, room.ServerType, joinedAt.Add(-time.Second))
	fixture.monitor.parseRoomLineAt("[STDOUT?] zed已加入。", room.ID, room.ServerType, joinedAt)
	if rows := fixture.playerRows(t); len(rows) != 0 {
		t.Fatalf("an Uncertain join created players: %+v", rows)
	}
	fixture.monitor.parseRoomLineAt("[STDOUT] zed已离开。", room.ID, room.ServerType, leftAt)

	sessions := fixture.sessionsOf(t, "zed")
	if len(sessions) != 1 {
		t.Fatalf("sessions=%+v, want one", sessions)
	}
	session := sessions[0]
	wantDuration := models.SessionSeconds(joinedAt, leftAt)
	if !session.joinTime.Equal(joinedAt) || !session.leaveTime.Valid || !session.leaveTime.Time.Equal(leftAt) ||
		session.ip != "" || session.duration != wantDuration {
		t.Fatalf("session=%+v, want %s-%s without address, %d s", session, joinedAt, leftAt, wantDuration)
	}
	if stats := fixture.statsOf(t, "zed"); stats.loginCount != 1 || stats.totalPlayTime != wantDuration {
		t.Fatalf("stats=%+v, want 1 login and %d s", stats, wantDuration)
	}
	if rows := fixture.playerRows(t); rows["zed"] != leftAfterOneSession("") {
		t.Fatalf("players=%+v, want zed offline after one session", rows)
	}
	// A second leave has nothing left to confirm.
	fixture.monitor.parseRoomLineAt("[STDOUT] zed已离开。", room.ID, room.ServerType, leftAt.Add(time.Minute))
	if sessions := fixture.sessionsOf(t, "zed"); len(sessions) != 1 {
		t.Fatalf("sessions after a second leave=%+v, want one", sessions)
	}
}

// M4: a parked leave is only evidence for C1. It does not close the session,
// and stopping the room forgets it; the room-stop finalizer closes the
// session with the room's exit evidence instead (see the api tests).
func TestParkedLeaveAloneKeepsTheSessionOpen(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 1)
	room := fixture.rooms[0]
	fixture.feed(room, testBaseTime(), "[STDOUT] alice已加入。", "[STDOUT?] alice已离开。")
	if rows := fixture.playerRows(t); rows["alice"] != online("") {
		t.Fatalf("players=%+v, want alice still online", rows)
	}
	fixture.monitor.clearRoomReadState(room.ID)
	if _, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventLeave, "alice"); parked {
		t.Fatal("stopping the room kept the parked leave")
	}
}

// M5, the duplicate-join guard: a Whole join of a player who is online keeps
// the open session and its address, uses up no pending connection and is
// not remembered for a TShock address line.
func TestDuplicateJoinNeverTouchesTheOnlinePlayer(t *testing.T) {
	testCases := []struct {
		name       string
		serverType string
		tshock     tshockJoinAnnouncements
		lines      []string
	}{
		{
			name:       "vanilla",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 203.0.113.25:1正在连接……",
				"[STDOUT] alice已加入。",
				"[STDOUT] 203.0.113.26:1正在连接……",
				"[STDOUT] alice已加入。",
			},
		},
		{
			name:       "TShock with its address line",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.25:1 is connecting...",
				"[STDOUT] alice has joined.",
				"[STDOUT] alice has joined. IP: 203.0.113.25",
				"[STDOUT] 203.0.113.26:1 is connecting...",
				"[STDOUT] alice has joined.",
				"[STDOUT] alice has joined. IP: 1.2.3.4",
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newLogMonitorLineFixture(t, testCase.serverType, 1)
			room := fixture.rooms[0]
			writeRoomTShockConfig(t, room.ID, testCase.tshock)
			fixture.feed(room, testBaseTime(), testCase.lines...)
			if got, want := fixture.playerRows(t), map[string]logMonitorPlayerRow{"alice": online("203.0.113.25")}; !reflect.DeepEqual(got, want) {
				t.Fatalf("players=%+v, want %+v", got, want)
			}
			if ip := fixture.openSessionIP(t, "alice"); ip != "203.0.113.25" {
				t.Fatalf("open session address=%q, want 203.0.113.25", ip)
			}
			if got := pendingEndpoints(fixture.pending(room)); !reflect.DeepEqual(got, []string{"203.0.113.26:1"}) {
				t.Fatalf("pending=%v, want the .26 connection kept", got)
			}
		})
	}
}

// M6: parked events only confirm within the player's own stay.
func TestParkedEventsOutsideTheStayAreNotApplied(t *testing.T) {
	t.Run("a parked join older than the last leave", func(t *testing.T) {
		fixture := newLogMonitorLineFixture(t, "vanilla", 1)
		room := fixture.rooms[0]
		fixture.feed(room, testBaseTime(),
			"[STDOUT] zed已加入。",
			"[STDOUT?] zed已加入。", // injected while zed is online
			"[STDOUT] zed已离开。",
			"[STDOUT] zed已离开。",
		)
		if sessions := fixture.sessionsOf(t, "zed"); len(sessions) != 1 {
			t.Fatalf("sessions=%+v, want only zed's real stay", sessions)
		}
		if stats := fixture.statsOf(t, "zed"); stats.loginCount != 1 {
			t.Fatalf("stats=%+v, want one login", stats)
		}
	})
	t.Run("a parked leave older than the open session", func(t *testing.T) {
		fixture := newLogMonitorLineFixture(t, "vanilla", 1)
		room := fixture.rooms[0]
		times := fixture.feed(room, testBaseTime(),
			"[STDOUT?] alice已离开。", // injected while alice is offline
			"[STDOUT] alice已加入。",
			"[STDOUT] alice已加入。",
		)
		sessions := fixture.sessionsOf(t, "alice")
		if len(sessions) != 1 || sessions[0].leaveTime.Valid || !sessions[0].joinTime.Equal(times[1]) {
			t.Fatalf("sessions=%+v, want alice's session open from %s", sessions, times[1])
		}
	})
}

// M7: parked events live as long as the generation and are bounded.
func TestParkedEventsAreClearedAndBounded(t *testing.T) {
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	var generation uint64 = 1
	fixture.monitor.roomRuntimeGeneration = func(*models.Room) uint64 { return generation }
	base := testBaseTime()
	roomLog.writeRaw(t, "[STDOUT?] zed已加入。", base)
	roomLog.writeRaw(t, "[STDOUT?] alice已离开。", base.Add(time.Second))
	fixture.monitor.processRoomLog(room)
	if _, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventJoin, "zed"); !parked {
		t.Fatal("the Uncertain join was not parked")
	}
	generation = 2
	roomLog.writeRaw(t, "[STDOUT] zed已离开。", base.Add(2*time.Second))
	fixture.monitor.processRoomLog(room)
	if _, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventJoin, "zed"); parked {
		t.Fatal("a new generation kept the parked join")
	}
	if _, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventLeave, "alice"); parked {
		t.Fatal("a new generation kept the parked leave")
	}
	if rows := fixture.playerRows(t); len(rows) != 0 {
		t.Fatalf("players=%+v, want none", rows)
	}

	fixture.monitor.parseRoomLineAt("[STDOUT?] carol已加入。", room.ID, room.ServerType, base)
	fixture.monitor.clearRoomReadState(room.ID)
	if _, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventJoin, "carol"); parked {
		t.Fatal("clearRoomReadState kept the parked join")
	}

	for index := 0; index <= roomParkedEventLimit; index++ {
		fixture.monitor.parseRoomLineAt(fmt.Sprintf("[STDOUT?] p%03d已离开。", index), room.ID, room.ServerType, base.Add(time.Duration(index)*time.Second))
	}
	fixture.monitor.mu.RLock()
	parked := len(fixture.monitor.roomEvidence[room.ID].parkedLeaves)
	fixture.monitor.mu.RUnlock()
	if parked != roomParkedEventLimit {
		t.Fatalf("parked leaves=%d, want the limit %d", parked, roomParkedEventLimit)
	}
	if _, kept := fixture.monitor.parkedEvent(room.ID, logMonitorEventLeave, "p000"); kept {
		t.Fatal("the oldest parked leave was not evicted")
	}
	if _, kept := fixture.monitor.parkedEvent(room.ID, logMonitorEventLeave, fmt.Sprintf("p%03d", roomParkedEventLimit)); !kept {
		t.Fatal("the newest parked leave was evicted")
	}
}

// M8: an Uncertain connection line only adds an uncertain entry, an
// Uncertain close or boot line removes nothing, and a Part line does neither.
func TestUncertainConnectionLinesOnlyAddEvidence(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 1)
	room := fixture.rooms[0]
	fixture.feed(room, testBaseTime(),
		"[STDOUT] 198.51.100.1:1正在连接……",
		"[STDOUT?] 6.6.6.6:1正在连接……",
		"[STDOUT?] 198.51.100.1:1断开了连接……",
		"[STDOUT?] 198.51.100.1:1已被踢出：x",
		"[STDOUT+] 7.7.7.7:1正在连接……",
		"[STDOUT+] 198.51.100.1:1断开了连接……",
	)
	if got, want := pendingEndpoints(fixture.pending(room)), []string{"198.51.100.1:1", "6.6.6.6:1?"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pending=%v, want %v", got, want)
	}
}

// M9: a Part line between a TShock join and an address line breaks the pair,
// as any other line does.
func TestPartLineBreaksTheTShockAddressPair(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "tshock", 1)
	room := fixture.rooms[0]
	writeRoomTShockConfig(t, room.ID, tshockAddress)
	fixture.feed(room, testBaseTime(),
		"[STDOUT] 203.0.113.9:5000 is connecting...",
		"[STDOUT] Bob has joined.",
		"[STDOUT+] x",
		"[STDOUT] Bob has joined. IP: 1.2.3.4",
	)
	if got, want := fixture.playerRows(t), map[string]logMonitorPlayerRow{"Bob": online("203.0.113.9")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("players=%+v, want %+v", got, want)
	}
}

// L5 N1-N5 and L6 G1-G3: text that looks like a panel prefix, a prompt, an
// ANSI sequence, a logger tag or a clock is server text. It never makes a
// line about another player an event about alice or Bob.
func TestPrefixLikeTextNeverNamesAnotherPlayer(t *testing.T) {
	testCases := []struct {
		name       string
		serverType string
		lines      []string
		want       map[string]logMonitorPlayerRow
	}{
		{
			name:       "N1 TShock player named [STDOUT] types a leave",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 203.0.113.25:1 is connecting...",
				"[STDOUT] alice has joined.",
				"[STDOUT] [STDOUT]: alice has left.",
			},
			want: map[string]logMonitorPlayerRow{"alice": online("203.0.113.25")},
		},
		{
			// Every line about ": alice" holds ": ", so it reads as chat and
			// that player is not tracked; alice is untouched.
			name:       "N2 vanilla player named : alice",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 203.0.113.25:1正在连接……",
				"[STDOUT] alice已加入。",
				"[STDOUT] 198.51.100.66:1正在连接……",
				"[STDOUT] : alice已加入。",
				"[STDOUT] : alice已离开。",
			},
			want: map[string]logMonitorPlayerRow{"alice": online("203.0.113.25")},
		},
		{
			name:       "N3-N5 vanilla Bob online, prefixed leaves of other names",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] Bob has joined.",
				"[STDOUT] [STDERR]Bob has left.",
				"[STDOUT] \x1b[0mBob has left.",
				"[STDOUT] > Bob has left.",
				"[STDOUT] [STDOUT] Bob has left.",
				"[STDOUT] [STDOUT?] Bob has left.",
			},
			want: map[string]logMonitorPlayerRow{"Bob": online("")},
		},
		{
			name:       "N3-N5 the players named like that are their own players",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] Bob has joined.",
				"[STDOUT] [STDERR]Bob has joined.",
				"[STDOUT] \x1b[0mBob has joined.",
				"[STDOUT] > Bob has joined.",
				"[STDOUT] [STDERR]Bob has left.",
			},
			want: map[string]logMonitorPlayerRow{
				"Bob":         online(""),
				"[STDERR]Bob": leftAfterOneSession(""),
				"\x1b[0mBob":  online(""),
				"> Bob":       online(""),
			},
		},
		{
			name:       "G1 vanilla logger tag is part of the name",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] Bob has joined.", "[STDOUT] [Info] Bob has joined."},
			want: map[string]logMonitorPlayerRow{
				"Bob":        online(""),
				"[Info] Bob": online(""),
			},
		},
		{
			name:       "G2 vanilla clock is part of the name",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] Bob has joined.", "[STDOUT] 12:34:56 Bob has left."},
			want:       map[string]logMonitorPlayerRow{"Bob": online("")},
		},
		{
			name:       "G3 tModLoader logger layout makes the line chat, a bare clock is part of the name",
			serverType: "tmodloader",
			lines: []string{
				"[STDOUT] [12:34:56.789] [Main Thread/INFO] [tML]: Dave has joined.",
				"[STDOUT] 12:34:56 | Frank has joined.",
			},
			want: map[string]logMonitorPlayerRow{"12:34:56 | Frank": online("")},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newLogMonitorLineFixture(t, testCase.serverType, 1)
			room := fixture.rooms[0]
			writeRoomTShockConfig(t, room.ID, tshockJoinAnnouncements{})
			fixture.feed(room, testBaseTime(), testCase.lines...)
			if got := fixture.playerRows(t); !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("players=%+v, want %+v", got, testCase.want)
			}
		})
	}
}

// captureLogOutput collects what the standard logger prints during a test.
func captureLogOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	oldWriter, oldFlags := log.Writer(), log.Flags()
	log.SetOutput(&output)
	t.Cleanup(func() {
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
	})
	return &output
}

// Without trusted framing (byte-stream capture, or packet capture whose
// trust dropped) every prefixed line is handled as Whole, as before the
// classes existed, and the mode is logged once per generation.
func TestUntrustedCaptureReadsEveryLineAsWhole(t *testing.T) {
	testCases := []struct {
		name    string
		trust   utils.CaptureTrust
		level   string
		classed bool
	}{
		{name: "verified framing", trust: utils.CaptureTrustVerified, classed: true},
		{name: "unverified framing", trust: utils.CaptureTrustUnverified, classed: true},
		{name: "untrusted framing", trust: utils.CaptureTrustUntrusted, level: "[ERROR]"},
		{name: "byte-stream capture", trust: utils.CaptureTrustLegacy, level: "[WARN]"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			output := captureLogOutput(t)
			fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
			var generation uint64 = 1
			fixture.monitor.roomRuntimeGeneration = func(*models.Room) uint64 { return generation }
			fixture.monitor.roomRuntimeCaptureTrust = func(*models.Room) (utils.CaptureTrustState, bool) {
				return utils.CaptureTrustState{Trust: testCase.trust}, true
			}
			base := testBaseTime()
			roomLog.writeRaw(t, "[STDOUT+] zed已加入。", base)
			fixture.monitor.processRoomLog(room)
			roomLog.writeRaw(t, "[STDOUT?] carol已加入。", base.Add(time.Second))
			fixture.monitor.processRoomLog(room)

			rows := fixture.playerRows(t)
			if testCase.classed && len(rows) != 0 {
				t.Fatalf("framed mode applied Part/Uncertain joins: %+v", rows)
			}
			if !testCase.classed && (rows["zed"] != online("") || rows["carol"] != online("")) {
				t.Fatalf("legacy mode players=%+v, want zed and carol online", rows)
			}
			logged := strings.Count(output.String(), "mode=legacy")
			if testCase.classed && logged != 0 {
				t.Fatalf("framed mode logged a legacy mode line:\n%s", output.String())
			}
			if !testCase.classed && (logged != 1 || !strings.Contains(output.String(), testCase.level)) {
				t.Fatalf("legacy mode lines=%d, want one %s line:\n%s", logged, testCase.level, output.String())
			}
			// A new generation is logged again.
			generation = 2
			roomLog.writeRaw(t, "[STDOUT] dave已加入。", base.Add(2*time.Second))
			fixture.monitor.processRoomLog(room)
			if !testCase.classed && strings.Count(output.String(), "mode=legacy") != 2 {
				t.Fatalf("the second generation did not log its mode:\n%s", output.String())
			}
		})
	}
}

// The trust can drop while the process runs (a read held more than one
// packet, the banner self-test failed); the monitor switches at the next poll
// and stays in legacy mode for the rest of the generation.
func TestCaptureTrustDropSwitchesToLegacyMode(t *testing.T) {
	output := captureLogOutput(t)
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	trust := utils.CaptureTrustUnverified
	fixture.monitor.roomRuntimeCaptureTrust = func(*models.Room) (utils.CaptureTrustState, bool) {
		return utils.CaptureTrustState{Trust: trust}, true
	}
	base := testBaseTime()
	roomLog.writeRaw(t, "[STDOUT?] zed已加入。", base)
	fixture.monitor.processRoomLog(room)
	if rows := fixture.playerRows(t); len(rows) != 0 {
		t.Fatalf("players=%+v before the trust dropped, want none", rows)
	}
	trust = utils.CaptureTrustUntrusted
	roomLog.writeRaw(t, "[STDOUT?] carol已加入。", base.Add(time.Second))
	fixture.monitor.processRoomLog(room)
	trust = utils.CaptureTrustUnverified
	roomLog.writeRaw(t, "[STDOUT?] dave已加入。", base.Add(2*time.Second))
	fixture.monitor.processRoomLog(room)
	rows := fixture.playerRows(t)
	if _, created := rows["zed"]; created || rows["carol"] != online("") || rows["dave"] != online("") {
		t.Fatalf("players=%+v, want carol and dave from legacy mode only", rows)
	}
	if logged := strings.Count(output.String(), "mode=legacy"); logged != 1 {
		t.Fatalf("legacy mode lines=%d, want one:\n%s", logged, output.String())
	}
}

// A console writer that splits per character fails the banner self-test, so
// the room is read in legacy mode, and its prompt never arrives as the one
// 2-byte write the framer drops. The framer then drops one leading prompt per
// line, as the legacy reader does and v1.5.6 did: a leave printed right after
// a console command (save, broadcast, kick) is applied instead of being read
// as chat because of its ": ".
func TestLegacyModeAfterAFailedSelfTestAppliesEventsBehindThePrompt(t *testing.T) {
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	fixture.monitor.roomRuntimeCaptureTrust = func(*models.Room) (utils.CaptureTrustState, bool) {
		return utils.CaptureTrustState{Trust: utils.CaptureTrustUntrusted}, true
	}
	base := testBaseTime()
	var writes [][]byte
	var times []time.Time
	perCharacter := func(text string, at time.Time) {
		for _, r := range text {
			writes = append(writes, []byte(string(r)))
			times = append(times, at)
		}
	}
	perCharacter("正在侦听端口7777\n", base)
	perCharacter("198.51.100.1:1000正在连接……\n", base.Add(time.Second))
	perCharacter(": alice已加入。\n", base.Add(2*time.Second))
	perCharacter(": alice已离开。\n", base.Add(3*time.Second))
	for _, line := range utils.FrameRoomOutputForTest("vanilla", "STDOUT", 0, writes, times) {
		if strings.Contains(line.Text, ": alice") {
			t.Fatalf("the prompt reached the room log: %q", line.Text)
		}
		roomLog.writeRaw(t, line.Text, line.At)
	}
	fixture.monitor.processRoomLog(room)
	if rows := fixture.playerRows(t); rows["alice"] != leftAfterOneSession("198.51.100.1") {
		t.Fatalf("players=%+v, want alice joined and left behind the prompt", rows)
	}
}

// A trust drop only changes how the lines written after it are read: lines
// the trusted framing classified keep their classes even when the monitor
// reads them in the same poll as the drop. Otherwise a player who could make
// the trust drop would turn the forged lines already waiting into events.
func TestCaptureTrustDropOnlyAppliesToLaterLines(t *testing.T) {
	output := captureLogOutput(t)
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	trust := utils.CaptureTrustState{Trust: utils.CaptureTrustVerified}
	fixture.monitor.roomRuntimeCaptureTrust = func(*models.Room) (utils.CaptureTrustState, bool) { return trust, true }
	base := testBaseTime()
	roomLog.writeRaw(t, "[STDOUT] 198.51.100.1:1000正在连接……", base)
	roomLog.writeRaw(t, "[STDOUT] alice已加入。", base.Add(time.Second))
	fixture.monitor.processRoomLog(room)

	roomLog.writeRaw(t, "[STDOUT+] alice已离开。", base.Add(2*time.Second))
	roomLog.writeRaw(t, "[STDOUT?] alice已离开。", base.Add(3*time.Second))
	roomLog.writeRaw(t, "[STDOUT+] zed已加入。", base.Add(4*time.Second))
	trust = utils.CaptureTrustState{Trust: utils.CaptureTrustUntrusted, From: roomLog.size, FromKnown: true}
	roomLog.writeRaw(t, "[STDOUT?] carol已加入。", base.Add(5*time.Second))
	fixture.monitor.processRoomLog(room)

	rows := fixture.playerRows(t)
	if _, created := rows["zed"]; created || rows["alice"] != online("198.51.100.1") || rows["carol"] != online("") {
		t.Fatalf("players=%+v, want alice still online, no zed, and carol from legacy mode", rows)
	}
	if parkedAt, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventLeave, "alice"); !parked || !parkedAt.Equal(base.Add(3*time.Second)) {
		t.Fatalf("alice's Uncertain leave parked=%v at %s, want parked as framed", parked, parkedAt)
	}
	if logged := strings.Count(output.String(), "mode=legacy"); logged != 1 {
		t.Fatalf("legacy mode lines=%d, want one:\n%s", logged, output.String())
	}
}

// L3: the crash tail reads Whole lines only and dates a leave by its arrival
// when the journal knows it.
func TestRoomLogTailDatesLeavesByArrival(t *testing.T) {
	logPath := t.TempDir() + "/room-9.log"
	lines := []string{
		"[STDOUT] 玩家甲已加入。\n",
		"[STDOUT] 玩家乙已加入。\n",
		"[STDOUT] 玩家丙已加入。\n",
		"[STDOUT] 玩家甲已离开。\n",
		"[STDOUT] 玩家乙已离开。\n",
		"[STDOUT?] 玩家丙已离开。\n",
		"[STDOUT+] 玩家丙已离开。\n",
		"[STDOUT] 正在保存世界数据\n",
	}
	var content strings.Builder
	ends := make([]int64, len(lines))
	for index, line := range lines {
		content.WriteString(line)
		ends[index] = int64(content.Len())
	}
	if err := os.WriteFile(logPath, []byte(content.String()), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	leftAt := testBaseTime()
	lastWrite := leftAt.Add(1500 * time.Millisecond)
	if err := os.Chtimes(logPath, lastWrite, lastWrite); err != nil {
		t.Fatalf("set log time: %v", err)
	}
	var asked []int64
	lineArrival := func(end int64) (time.Time, bool) {
		asked = append(asked, end)
		if end == ends[3] {
			return leftAt, true
		}
		return time.Time{}, false
	}

	for _, window := range []int64{RoomLogTailMaxBytes, int64(content.Len()) - ends[0] - 3} {
		asked = nil
		leaves, err := playerLeavesInLogTail(logPath, "vanilla", tshockJoinAnnouncements{}, window, lineArrival)
		if err != nil {
			t.Fatalf("read tail: %v", err)
		}
		want := map[string]time.Time{"玩家甲": leftAt, "玩家乙": lastWrite}
		if len(leaves) != len(want) {
			t.Fatalf("window %d: leaves=%v, want %v", window, leaves, want)
		}
		for name, at := range want {
			if got, ok := leaves[name]; !ok || !got.Equal(at) {
				t.Fatalf("window %d: leaves=%v, want %v", window, leaves, want)
			}
		}
		for _, end := range asked {
			if end != ends[3] && end != ends[4] {
				t.Fatalf("window %d asked the journal for offset %d, want only the leave line ends %d and %d", window, end, ends[3], ends[4])
			}
		}
	}
}

// Compatibility: a log written before the upgrade can be read by the crash
// tail once, at the first start after it. Its prompt-prefixed and
// unprefixed lines are not recognized; those sessions close with the room's
// exit evidence instead.
func TestRoomLogTailIgnoresPreUpgradePromptLines(t *testing.T) {
	logPath := t.TempDir() + "/room-10.log"
	content := "[STDOUT] : kickme已离开。\n[Terraria]: Player Bob has left.\n[STDOUT] carol已离开。\n"
	if err := os.WriteFile(logPath, []byte(content), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	leaves, err := playerLeavesInLogTail(logPath, "vanilla", tshockJoinAnnouncements{}, RoomLogTailMaxBytes, nil)
	if err != nil {
		t.Fatalf("read tail: %v", err)
	}
	if _, ok := leaves["carol"]; !ok || len(leaves) != 1 {
		t.Fatalf("leaves=%v, want only carol", leaves)
	}
}
