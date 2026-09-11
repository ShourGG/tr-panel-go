package db

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

func TestInitMigratesLegacyPlayerSessionsWithoutLosingHistory(t *testing.T) {
	oldDB := DB
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}
	if _, err := legacy.Exec(`
		CREATE TABLE rooms (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			server_type TEXT NOT NULL,
			world_file TEXT NOT NULL,
			port INTEGER NOT NULL,
			status TEXT DEFAULT 'stopped',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE players (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			room_id INTEGER DEFAULT 0,
			status TEXT DEFAULT 'offline',
			last_seen DATETIME DEFAULT CURRENT_TIMESTAMP,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE player_sessions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			player_id INTEGER NOT NULL,
			room_id INTEGER NOT NULL,
			join_time DATETIME NOT NULL,
			leave_time DATETIME,
			duration INTEGER DEFAULT 0,
			ip_address TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (player_id) REFERENCES players(id) ON DELETE CASCADE,
			FOREIGN KEY (room_id) REFERENCES rooms(id) ON DELETE CASCADE
		);
		INSERT INTO rooms (id, name, server_type, world_file, port)
		VALUES (7, 'Legacy Room', 'tshock', 'legacy.wld', 17777);
		INSERT INTO players (id, name) VALUES (11, 'Legacy Player');
		INSERT INTO player_sessions (
			id, player_id, room_id, join_time, leave_time, duration, ip_address, created_at
		) VALUES (
			13, 11, 7, '2026-01-02 03:04:05', '2026-01-02 03:14:05', 600,
			'203.0.113.7', '2026-01-02 03:04:05'
		);
	`); err != nil {
		_ = legacy.Close()
		t.Fatalf("seed legacy database: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy database: %v", err)
	}

	if err := Init(path); err != nil {
		t.Fatalf("migrate legacy database: %v", err)
	}
	t.Cleanup(func() {
		if DB != nil {
			_ = DB.Close()
		}
		DB = oldDB
	})

	var roomIDNotNull int
	if err := DB.QueryRow(`
		SELECT "notnull"
		FROM pragma_table_info('player_sessions')
		WHERE name = 'room_id'
	`).Scan(&roomIDNotNull); err != nil {
		t.Fatalf("read migrated room_id constraint: %v", err)
	}
	if roomIDNotNull != 0 {
		t.Fatalf("migrated room_id notnull=%d, want nullable", roomIDNotNull)
	}

	var generationColumnCount int
	if err := DB.QueryRow(`
		SELECT COUNT(*)
		FROM pragma_table_info('rooms')
		WHERE lower(name) = 'process_generation'
	`).Scan(&generationColumnCount); err != nil {
		t.Fatalf("read migrated process_generation column: %v", err)
	}
	if generationColumnCount != 1 {
		t.Fatalf("process_generation column count=%d, want 1", generationColumnCount)
	}
	var generation int64
	if err := DB.QueryRow(`SELECT process_generation FROM rooms WHERE id = 7`).Scan(&generation); err != nil {
		t.Fatalf("read migrated room generation: %v", err)
	}
	if generation != 0 {
		t.Fatalf("migrated room process_generation=%d, want 0", generation)
	}
	if _, err := DB.Exec(`UPDATE rooms SET process_generation = 17 WHERE id = 7`); err != nil {
		t.Fatalf("write migrated room generation: %v", err)
	}
	if err := ensureRoomProcessGenerationSchema(); err != nil {
		t.Fatalf("repeat process_generation migration: %v", err)
	}
	if err := DB.QueryRow(`SELECT process_generation FROM rooms WHERE id = 7`).Scan(&generation); err != nil {
		t.Fatalf("re-read migrated room generation: %v", err)
	}
	if generation != 17 {
		t.Fatalf("repeat migration changed process_generation=%d, want 17", generation)
	}

	var roomID, duration int
	var roomName, serverType, ipAddress string
	if err := DB.QueryRow(`
		SELECT room_id, room_name_snapshot, server_type_snapshot, duration, ip_address
		FROM player_sessions
		WHERE id = 13
	`).Scan(&roomID, &roomName, &serverType, &duration, &ipAddress); err != nil {
		t.Fatalf("read migrated session: %v", err)
	}
	if roomID != 7 || roomName != "Legacy Room" || serverType != "tshock" || duration != 600 || ipAddress != "203.0.113.7" {
		t.Fatalf(
			"migrated session = room %d name %q type %q duration %d ip %q",
			roomID, roomName, serverType, duration, ipAddress,
		)
	}

	for _, index := range []string{
		"idx_player_sessions_player_id",
		"idx_player_sessions_room_id",
		"idx_player_sessions_join_time",
		"idx_player_sessions_player_time",
		"idx_player_sessions_room_time",
	} {
		var count int
		if err := DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name = ?`, index).Scan(&count); err != nil {
			t.Fatalf("read index %s: %v", index, err)
		}
		if count != 1 {
			t.Fatalf("migrated index %s count=%d", index, count)
		}
	}
}
