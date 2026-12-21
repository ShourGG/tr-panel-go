package services

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"
)

func TestHandlePlayerJoinRefreshesExistingPlayerIPAndRoom(t *testing.T) {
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
	room := &models.Room{
		Name:       "new-room",
		ServerType: "vanilla",
		WorldFile:  "new-room.wld",
		Port:       17777,
		MaxPlayers: 8,
		Status:     "stopped",
	}
	if err := roomStore.Create(room); err != nil {
		t.Fatalf("create room: %v", err)
	}
	result, err := testDB.Exec(`INSERT INTO players (name, ip, room_id, status) VALUES (?, ?, ?, 'offline')`, "Alice", "198.51.100.10", 0)
	if err != nil {
		t.Fatalf("insert existing player: %v", err)
	}
	playerID, _ := result.LastInsertId()
	if _, err := testDB.Exec(`INSERT INTO player_stats (player_id) VALUES (?)`, playerID); err != nil {
		t.Fatalf("insert player stats: %v", err)
	}

	monitor := NewLogMonitor(
		testDB,
		roomStore,
		storage.NewSQLitePlayerSessionStorage(testDB),
		storage.NewSQLitePlayerStatsStorage(testDB),
		storage.NewSQLitePlayerDailyStatsStorage(testDB),
	)
	monitor.handlePlayerJoin("Alice", "203.0.113.25", room.ID)

	var ip, status string
	var roomID int
	if err := testDB.QueryRow(`SELECT ip, room_id, status FROM players WHERE id = ?`, playerID).Scan(&ip, &roomID, &status); err != nil {
		t.Fatalf("read updated player: %v", err)
	}
	if ip != "203.0.113.25" || roomID != room.ID || status != "online" {
		t.Fatalf("player connection=%q/%d/%q, want refreshed ip/current room/online", ip, roomID, status)
	}

	// Terraria refuses a second player whose name is online, so a join of
	// a player who is still in the room is not that player's connection:
	// the open session and the stored address stay as they are.
	monitor.handlePlayerJoin("Alice", "203.0.113.26", room.ID)
	var sessions int
	var sessionIP string
	if err := testDB.QueryRow(`SELECT ip FROM players WHERE id = ?`, playerID).Scan(&ip); err != nil {
		t.Fatalf("read duplicate join player: %v", err)
	}
	if err := testDB.QueryRow(`
		SELECT COUNT(*), MAX(ip_address) FROM player_sessions WHERE player_id = ?
	`, playerID).Scan(&sessions, &sessionIP); err != nil {
		t.Fatalf("read duplicate join sessions: %v", err)
	}
	if ip != "203.0.113.25" || sessions != 1 || sessionIP != "203.0.113.25" {
		t.Fatalf("duplicate join changed the online player: ip=%q sessions=%d session ip=%q, want 203.0.113.25 and one session", ip, sessions, sessionIP)
	}
}

func TestParseLineRecognizesTerrariaJoinLeaveLogVariantsAndRecordsPlayTime(t *testing.T) {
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
	room := &models.Room{
		Name:       "log-contract-room",
		ServerType: "vanilla",
		WorldFile:  "log-contract-room.wld",
		Port:       17778,
		MaxPlayers: 8,
		Status:     "running",
	}
	if err := roomStore.Create(room); err != nil {
		t.Fatalf("create room: %v", err)
	}
	monitor := NewLogMonitor(
		testDB,
		roomStore,
		storage.NewSQLitePlayerSessionStorage(testDB),
		storage.NewSQLitePlayerStatsStorage(testDB),
		storage.NewSQLitePlayerDailyStatsStorage(testDB),
	)

	monitor.parseLine("[STDOUT] Alice has joined.", room.ID)
	var playerID int
	if err := testDB.QueryRow(`SELECT id FROM players WHERE name = ?`, "Alice").Scan(&playerID); err != nil {
		t.Fatalf("join log did not create Alice: %v", err)
	}
	var sessionID int
	if err := testDB.QueryRow(`SELECT id FROM player_sessions WHERE player_id = ? AND leave_time IS NULL`, playerID).Scan(&sessionID); err != nil {
		t.Fatalf("join log did not create active session: %v", err)
	}
	joinTime := time.Now().Add(-5 * time.Minute)
	if _, err := testDB.Exec(`UPDATE player_sessions SET join_time = ? WHERE id = ?`, joinTime, sessionID); err != nil {
		t.Fatalf("rewind fixture session: %v", err)
	}

	monitor.parseLine("[STDOUT] Alice has left.", room.ID)
	var leaveTime sql.NullTime
	var duration int
	if err := testDB.QueryRow(`SELECT leave_time, duration FROM player_sessions WHERE id = ?`, sessionID).Scan(&leaveTime, &duration); err != nil {
		t.Fatalf("leave log did not close active session: %v", err)
	}
	if !leaveTime.Valid || duration < 299 {
		t.Fatalf("closed session=%v duration=%d, want about five minutes", leaveTime.Valid, duration)
	}
	var totalPlayTime int
	if err := testDB.QueryRow(`SELECT total_play_time FROM player_stats WHERE player_id = ?`, playerID).Scan(&totalPlayTime); err != nil {
		t.Fatalf("read player stats: %v", err)
	}
	if totalPlayTime < 299 {
		t.Fatalf("total play time=%d, want at least 299 seconds", totalPlayTime)
	}

	// No server prints a logger tag or a clock on stdout; such text stays
	// in front of the sentence and turns the line into chat (": ") or into
	// part of the name.
	variants := []struct {
		line     string
		wantKind logMonitorEventKind
		wantName string
	}{
		{"[STDOUT] [17:01:02] [Terraria]: Bob (198.51.100.7:4123) has joined.", logMonitorEventNone, ""},
		{"[STDOUT] Player Carol has joined", logMonitorEventJoin, "Player Carol"},
		{"[STDOUT] Dave已加入。", logMonitorEventJoin, "Dave"},
		{"[STDOUT] QA319Diag(N/A)加入了服务器。", logMonitorEventJoin, "QA319Diag"},
		{"[STDOUT] [17:01:05] [Terraria]: Bob has left.", logMonitorEventNone, ""},
		{"[STDOUT] 17:01:05 Bob has left.", logMonitorEventLeave, "17:01:05 Bob"},
		{"[STDOUT] Player Carol has left", logMonitorEventLeave, "Player Carol"},
		{"[STDOUT] Dave已离开", logMonitorEventLeave, "Dave"},
		{"[STDOUT] QA319Diag离开了游戏。", logMonitorEventLeave, "QA319Diag"},
	}
	for _, variant := range variants {
		event := parseRoomLogEventForTest(variant.line, "vanilla")
		if event.kind != variant.wantKind || event.playerName != variant.wantName {
			t.Fatalf("event of %q = kind %d name %q, want kind %d name %q", variant.line, event.kind, event.playerName, variant.wantKind, variant.wantName)
		}
	}
}

func TestParseLineRecognizesTShockChineseJoinLeaveLogVariants(t *testing.T) {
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
	room := &models.Room{
		Name:       "tshock-log-variant-room",
		ServerType: "tshock",
		WorldFile:  "tshock-log-variant-room.wld",
		Port:       17779,
		MaxPlayers: 8,
		Status:     "running",
	}
	if err := roomStore.Create(room); err != nil {
		t.Fatalf("create room: %v", err)
	}
	monitor := NewLogMonitor(
		testDB,
		roomStore,
		storage.NewSQLitePlayerSessionStorage(testDB),
		storage.NewSQLitePlayerStatsStorage(testDB),
		storage.NewSQLitePlayerDailyStatsStorage(testDB),
	)

	monitor.parseLine("[STDOUT] 127.0.0.1:4124正在连接……", room.ID)
	monitor.parseLine("[STDOUT] QA319Diag(N/A)加入了服务器。", room.ID)

	var playerID int
	if err := testDB.QueryRow(`SELECT id FROM players WHERE name = ?`, "QA319Diag").Scan(&playerID); err != nil {
		t.Fatalf("TShock join log did not create player: %v", err)
	}
	var status, ip string
	if err := testDB.QueryRow(`SELECT status, ip FROM players WHERE id = ?`, playerID).Scan(&status, &ip); err != nil {
		t.Fatalf("read TShock player connection: %v", err)
	}
	if status != "online" || ip != "127.0.0.1" {
		t.Fatalf("TShock player connection=%q/%q, want online/127.0.0.1", status, ip)
	}

	monitor.parseLine("[STDOUT] QA319Diag离开了游戏。", room.ID)
	var leaveTime sql.NullTime
	var duration int
	if err := testDB.QueryRow(`
		SELECT leave_time, duration
		FROM player_sessions
		WHERE player_id = ?
		ORDER BY id DESC LIMIT 1
	`, playerID).Scan(&leaveTime, &duration); err != nil {
		t.Fatalf("TShock leave log did not close session: %v", err)
	}
	if !leaveTime.Valid || duration < 0 {
		t.Fatalf("TShock session leave=%v duration=%d, want closed non-negative session", leaveTime.Valid, duration)
	}
	if err := testDB.QueryRow(`SELECT status FROM players WHERE id = ?`, playerID).Scan(&status); err != nil {
		t.Fatalf("read offline TShock player: %v", err)
	}
	if status != "offline" {
		t.Fatalf("TShock player status=%q, want offline", status)
	}
}

// L5: the parser removes the panel prefix at byte 0 and nothing else. ANSI
// sequences and prefix-like text are server text; a line that does not start
// with the panel prefix is not server output at all.
func TestRoomLogLineKeepsAnsiAndPrefixLikeText(t *testing.T) {
	if _, _, _, ok := parseRoomLogLine("\x1b[32m[STDOUT] [01:02:03] [Info]: Player Alice has joined.\x1b[0m"); ok {
		t.Fatal("a line starting with an ANSI sequence was read as server output")
	}
	_, _, content, ok := parseRoomLogLine("[STDOUT] \x1b[32mPlayer Alice has joined.\x1b[0m")
	if !ok || content != "\x1b[32mPlayer Alice has joined.\x1b[0m" {
		t.Fatalf("content=%q ok=%v, want the ANSI sequences kept", content, ok)
	}
	if event := parseLogMonitorEvent(content, "vanilla"); event.kind != logMonitorEventNone {
		t.Fatalf("a line ending in an ANSI sequence was read as event %+v", event)
	}
}
