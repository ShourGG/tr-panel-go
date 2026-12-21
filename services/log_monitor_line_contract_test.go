package services

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"
)

type logMonitorLineFixture struct {
	monitor *LogMonitor
	rooms   []*models.Room
}

func newLogMonitorLineFixture(t *testing.T, serverType string, roomCount int) *logMonitorLineFixture {
	t.Helper()
	oldDB := db.DB
	if err := db.Init(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatalf("initialize temporary database: %v", err)
	}
	testDB := db.DB
	t.Cleanup(func() {
		_ = testDB.Close()
		db.DB = oldDB
	})

	roomStore := storage.NewSQLiteRoomStorage(testDB)
	fixture := &logMonitorLineFixture{
		monitor: NewLogMonitor(
			testDB,
			roomStore,
			storage.NewSQLitePlayerSessionStorage(testDB),
			storage.NewSQLitePlayerStatsStorage(testDB),
			storage.NewSQLitePlayerDailyStatsStorage(testDB),
		),
	}
	for index := 0; index < roomCount; index++ {
		room := &models.Room{
			Name:       fmt.Sprintf("line-room-%d", index+1),
			ServerType: serverType,
			WorldFile:  fmt.Sprintf("line-room-%d.wld", index+1),
			Port:       17800 + index,
			MaxPlayers: 8,
			Status:     "running",
		}
		if err := roomStore.Create(room); err != nil {
			t.Fatalf("create room: %v", err)
		}
		fixture.rooms = append(fixture.rooms, room)
	}
	return fixture
}

func (fixture *logMonitorLineFixture) playerStatuses(t *testing.T) map[string]string {
	t.Helper()
	rows, err := fixture.monitor.db.Query(`SELECT name, status FROM players`)
	if err != nil {
		t.Fatalf("read players: %v", err)
	}
	defer rows.Close()
	statuses := make(map[string]string)
	for rows.Next() {
		var name, status string
		if err := rows.Scan(&name, &status); err != nil {
			t.Fatalf("scan player: %v", err)
		}
		statuses[name] = status
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate players: %v", err)
	}
	return statuses
}

func (fixture *logMonitorLineFixture) playerPresence(t *testing.T, name string) (status string, roomID int) {
	t.Helper()
	if err := fixture.monitor.db.QueryRow(`SELECT status, room_id FROM players WHERE name = ?`, name).Scan(&status, &roomID); err != nil {
		t.Fatalf("read player %q: %v", name, err)
	}
	return status, roomID
}

// TestParseRoomLineOnlyTreatsRealJoinLeaveLinesAsEvents drives complete room
// log lines (including the panel's "[STDOUT] " capture prefix) through the
// entry point processRoomLog uses and checks the resulting player rows.
func TestParseRoomLineOnlyTreatsRealJoinLeaveLinesAsEvents(t *testing.T) {
	testCases := []struct {
		name       string
		serverType string
		before     []string
		line       string
		want       map[string]string
	}{
		{
			name:       "vanilla chat cannot fake a join",
			serverType: "vanilla",
			line:       "[STDOUT] <bob> alice has joined.",
			want:       map[string]string{},
		},
		{
			name:       "vanilla chat behind the console prompt cannot fake a join",
			serverType: "vanilla",
			line:       "[STDOUT] : <bob> alice has joined.",
			want:       map[string]string{},
		},
		{
			name:       "vanilla chat containing a bracket cannot fake a leave",
			serverType: "vanilla",
			before:     []string{"[STDOUT] alice has joined."},
			line:       "[STDOUT] <bob> [x] alice has left.",
			want:       map[string]string{"alice": "online"},
		},
		{
			name:       "tModLoader chat containing a logger tag cannot fake a join",
			serverType: "tmodloader",
			line:       "[STDOUT] <bob> [Terraria]: alice has joined.",
			want:       map[string]string{},
		},
		{
			name:       "TShock chat cannot fake a join",
			serverType: "tshock",
			line:       "[STDOUT] bob: alice has joined.",
			want:       map[string]string{},
		},
		{
			name:       "TShock chat with a group prefix cannot fake a leave",
			serverType: "tshock",
			before:     []string{"[STDOUT] alice has joined."},
			line:       "[STDOUT] [VIP] bob: [x] alice has left.",
			want:       map[string]string{"alice": "online"},
		},
		{
			name:       "TShock chat by a player named like a logger tag cannot fake a join",
			serverType: "tshock",
			line:       "[STDOUT] [Terraria]: alice has joined.",
			want:       map[string]string{},
		},
		{
			name:       "TShock chat by a player named like a clock cannot fake a join",
			serverType: "tshock",
			line:       "[STDOUT] [12:34:56] [Info]: alice has joined.",
			want:       map[string]string{},
		},
		{
			name:       "Chinese chat cannot fake a join",
			serverType: "vanilla",
			line:       "[STDOUT] <bob> alice已加入。",
			want:       map[string]string{},
		},
		{
			name:       "Chinese TShock chat cannot fake a leave",
			serverType: "tshock",
			before:     []string{"[STDOUT] alice加入了服务器。"},
			line:       "[STDOUT] bob: alice离开了游戏。",
			want:       map[string]string{"alice": "online"},
		},
		{
			name:       "name ending with a bracket joins",
			serverType: "vanilla",
			line:       "[STDOUT] x[2] has joined.",
			want:       map[string]string{"x[2]": "online"},
		},
		{
			name:       "name ending with a bracket leaves",
			serverType: "tshock",
			before:     []string{"[STDOUT] x[2] has joined."},
			line:       "[STDOUT] x[2] has left.",
			want:       map[string]string{"x[2]": "offline"},
		},
		{
			name:       "bracketed name prefix is kept",
			serverType: "vanilla",
			line:       "[STDOUT] [VIP]x has joined.",
			want:       map[string]string{"[VIP]x": "online"},
		},
		{
			name:       "bracketed name prefix with a space is kept",
			serverType: "tshock",
			line:       "[STDOUT] [VIP] Alice has joined.",
			want:       map[string]string{"[VIP] Alice": "online"},
		},
		{
			name:       "Chinese name in the English format",
			serverType: "vanilla",
			line:       "[STDOUT] 张三 has joined.",
			want:       map[string]string{"张三": "online"},
		},
		{
			name:       "Chinese name in the vanilla Chinese format",
			serverType: "vanilla",
			line:       "[STDOUT] 李四已加入。",
			want:       map[string]string{"李四": "online"},
		},
		{
			name:       "Chinese name in the TShock Chinese formats",
			serverType: "tshock",
			before:     []string{"[STDOUT] 王五(N/A)加入了服务器。"},
			line:       "[STDOUT] 王五离开了游戏。",
			want:       map[string]string{"王五": "offline"},
		},
		{
			name:       "name with spaces joins",
			serverType: "tshock",
			line:       "[STDOUT] Alice Smith has joined.",
			want:       map[string]string{"Alice Smith": "online"},
		},
		{
			name:       "name with spaces leaves behind the console prompt",
			serverType: "vanilla",
			before:     []string{"[STDOUT] Alice Smith has joined."},
			line:       "[STDOUT] : Alice Smith has left.",
			want:       map[string]string{"Alice Smith": "offline"},
		},
		{
			name:       "TShock join of a name ending with an address",
			serverType: "tshock",
			line:       "[STDOUT] Bob (198.51.100.7:4123) has joined.",
			want:       map[string]string{"Bob (198.51.100.7:4123)": "online"},
		},
		{
			name:       "TShock leave",
			serverType: "tshock",
			before:     []string{"[STDOUT] Bob has joined."},
			line:       "[STDOUT] Bob has left.",
			want:       map[string]string{"Bob": "offline"},
		},
		{
			name:       "vanilla join behind the console prompt",
			serverType: "vanilla",
			line:       "[STDOUT] : Carol has joined.",
			want:       map[string]string{"Carol": "online"},
		},
		{
			name:       "tModLoader logger prefixes",
			serverType: "tmodloader",
			line:       "[STDOUT] [12:34:56.789] [Main Thread/INFO] [tML]: Dave has joined.",
			want:       map[string]string{"Dave": "online"},
		},
		{
			name:       "server thread logger prefixes",
			serverType: "vanilla",
			line:       "[STDOUT] [12:34:56] [Server thread/INFO] [Terraria]: Erin has joined.",
			want:       map[string]string{"Erin": "online"},
		},
		{
			name:       "logger tag without a clock",
			serverType: "vanilla",
			line:       "[STDOUT] [Terraria]: Gina has joined.",
			want:       map[string]string{"Gina": "online"},
		},
		{
			name:       "bare clock prefix",
			serverType: "vanilla",
			line:       "[STDOUT] 12:34:56 | Frank has joined.",
			want:       map[string]string{"Frank": "online"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newLogMonitorLineFixture(t, testCase.serverType, 1)
			room := fixture.rooms[0]
			for _, line := range testCase.before {
				fixture.monitor.parseRoomLine(line, room.ID, room.ServerType)
			}
			fixture.monitor.parseRoomLine(testCase.line, room.ID, room.ServerType)
			if got := fixture.playerStatuses(t); !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("%s players after %q = %v, want %v", testCase.serverType, testCase.line, got, testCase.want)
			}
		})
	}
}

func TestNormalizeLogMonitorLineStripsOnlyKnownLeadingPrefixes(t *testing.T) {
	testCases := []struct {
		serverType string
		line       string
		want       string
	}{
		{"vanilla", "[STDOUT] [VIP]x has joined.", "[VIP]x has joined."},
		{"vanilla", "[STDOUT] [Info]x has joined.", "[Info]x has joined."},
		{"vanilla", "[STDOUT] x[2] has left.", "x[2] has left."},
		{"vanilla", "[STDOUT] <bob> [x] alice has left.", "<bob> [x] alice has left."},
		{"vanilla", "[STDERR] : Alice has left.", "Alice has left."},
		{"vanilla", "[STDOUT] [01:02:03] [Info]: Player Alice has joined.", "Player Alice has joined."},
		{"tmodloader", "[STDOUT] [12:34:56] [Server thread/INFO] [Terraria]: Bob has left.", "Bob has left."},
		{"vanilla", "[STDOUT] 12:34:56 - Carol has joined.", "Carol has joined."},
		{"vanilla", "[STDOUT] 127.0.0.1:4124正在连接……", "127.0.0.1:4124正在连接……"},
		{"tshock", "[STDOUT] [Terraria]: alice has joined.", "[Terraria]: alice has joined."},
		{"tshock", "[STDOUT] 12:34:56 alice has joined.", "12:34:56 alice has joined."},
		{"tshock", "[STDOUT] [VIP] bob: hi", "[VIP] bob: hi"},
	}
	for _, testCase := range testCases {
		if got := normalizeLogMonitorLineForServer(testCase.line, testCase.serverType); got != testCase.want {
			t.Errorf("normalizeLogMonitorLineForServer(%q, %q) = %q, want %q", testCase.line, testCase.serverType, got, testCase.want)
		}
	}
}

// A player who switches rooms is often seen joining the new room before the
// old room's leave line is read (each room log is polled separately). The
// late leave must not mark the player offline while the new session is open.
func TestLeaveFromPreviousRoomKeepsPlayerOnlineInCurrentRoom(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 2)
	firstRoom, secondRoom := fixture.rooms[0].ID, fixture.rooms[1].ID

	fixture.monitor.parseLine("[STDOUT] Alice has joined.", secondRoom)
	fixture.monitor.parseLine("[STDOUT] Alice has joined.", firstRoom)
	fixture.monitor.parseLine("[STDOUT] Alice has left.", secondRoom)

	if status, roomID := fixture.playerPresence(t, "Alice"); status != "online" || roomID != firstRoom {
		t.Fatalf("Alice presence=%q/room %d after the late leave of room %d, want online/room %d", status, roomID, secondRoom, firstRoom)
	}
	var openSessions int
	if err := fixture.monitor.db.QueryRow(`
		SELECT COUNT(*) FROM player_sessions WHERE room_id = ? AND leave_time IS NULL
	`, firstRoom).Scan(&openSessions); err != nil {
		t.Fatalf("count open sessions: %v", err)
	}
	if openSessions != 1 {
		t.Fatalf("room %d open sessions=%d, want 1", firstRoom, openSessions)
	}

	fixture.monitor.parseLine("[STDOUT] Alice has left.", firstRoom)
	if status, roomID := fixture.playerPresence(t, "Alice"); status != "offline" || roomID != firstRoom {
		t.Fatalf("Alice presence=%q/room %d after leaving every room, want offline/room %d", status, roomID, firstRoom)
	}
}

// Player rows are keyed by name. Two people using the same name in two rooms
// share a row; one of them leaving must not take the other offline.
func TestSameNamedPlayersInTwoRoomsStayOnlineUntilBothLeave(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 2)
	firstRoom, secondRoom := fixture.rooms[0].ID, fixture.rooms[1].ID

	fixture.monitor.parseLine("[STDOUT] Alice has joined.", firstRoom)
	fixture.monitor.parseLine("[STDOUT] Alice has joined.", secondRoom)
	fixture.monitor.parseLine("[STDOUT] Alice has left.", secondRoom)

	if status, roomID := fixture.playerPresence(t, "Alice"); status != "online" || roomID != firstRoom {
		t.Fatalf("Alice presence=%q/room %d, want online/room %d", status, roomID, firstRoom)
	}
	fixture.monitor.parseLine("[STDOUT] Alice has left.", firstRoom)
	if status, _ := fixture.playerPresence(t, "Alice"); status != "offline" {
		t.Fatalf("Alice status=%q after both sessions closed, want offline", status)
	}
}

// insertLeftoverSession stores an open session the way older versions left
// them behind; roomID nil is a session detached from a deleted room.
func (fixture *logMonitorLineFixture) insertLeftoverSession(t *testing.T, name string, roomID interface{}, joinedAt time.Time) {
	t.Helper()
	playerID := fixture.monitor.getOrCreatePlayerID(name, "", 0)
	if playerID == 0 {
		t.Fatalf("create player %q", name)
	}
	if _, err := fixture.monitor.db.Exec(`
		INSERT INTO player_sessions (player_id, room_id, join_time, ip_address) VALUES (?, ?, ?, '')
	`, playerID, roomID, joinedAt); err != nil {
		t.Fatalf("insert leftover session for %q: %v", name, err)
	}
}

// Only a live session (open, in a room that exists and is running or
// preparing) elsewhere keeps a player online after a leave. Sessions left
// open in a stopped room (v1.0.0 never closed them on stop), in a deleted
// room, or a second one in the room just left (Terraria rejects duplicate
// names on one server) are leftovers.
func TestLeaveIgnoresLeftoverSessionsWhenDerivingPresence(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 2)
	room, stoppedRoom := fixture.rooms[0].ID, fixture.rooms[1].ID
	if _, err := fixture.monitor.db.Exec(`UPDATE rooms SET status = 'stopped' WHERE id = ?`, stoppedRoom); err != nil {
		t.Fatalf("stop room: %v", err)
	}
	const deletedRoomID = 9292
	longAgo := time.Now().Add(-90 * 24 * time.Hour)

	fixture.insertLeftoverSession(t, "StoppedLeftover", stoppedRoom, longAgo)
	fixture.insertLeftoverSession(t, "DanglingLeftover", deletedRoomID, longAgo)
	fixture.insertLeftoverSession(t, "DetachedLeftover", nil, longAgo)
	fixture.insertLeftoverSession(t, "SameRoomLeftover", room, longAgo)
	fixture.insertLeftoverSession(t, "SameRoomLeftover", room, longAgo.Add(time.Hour))

	for _, name := range []string{"StoppedLeftover", "DanglingLeftover", "DetachedLeftover", "SameRoomLeftover"} {
		fixture.monitor.parseLine("[STDOUT] "+name+" has joined.", room)
		fixture.monitor.parseLine("[STDOUT] "+name+" has left.", room)
		if status, roomID := fixture.playerPresence(t, name); status != "offline" || roomID != room {
			t.Fatalf("%s presence=%q/room %d after leaving room %d, want offline/room %d", name, status, roomID, room, room)
		}
	}
}
