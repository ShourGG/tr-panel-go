package db_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"

	_ "github.com/glebarez/go-sqlite"
)

// v154RoomsTable is the rooms table exactly as v1.5.4 created it.
const v154RoomsTable = `
	CREATE TABLE rooms (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		server_type TEXT NOT NULL,
		world_file TEXT NOT NULL,
		port INTEGER NOT NULL,
		max_players INTEGER DEFAULT 8,
		password TEXT,
		mod_profile TEXT,
		world_size TEXT DEFAULT 'medium',
		difficulty TEXT DEFAULT 'normal',
		evil_type TEXT DEFAULT 'corruption',
		seed TEXT DEFAULT '',
		status TEXT DEFAULT 'stopped',
		pid INTEGER DEFAULT 0,
		process_generation INTEGER NOT NULL DEFAULT 0,
		start_time DATETIME,
		admin_token TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
`

func initRoomWorldSourceTestDB(t *testing.T, path string) {
	t.Helper()
	oldDB := db.DB
	if err := db.Init(path); err != nil {
		t.Fatalf("init database: %v", err)
	}
	t.Cleanup(func() {
		if db.DB != nil {
			_ = db.DB.Close()
		}
		db.DB = oldDB
	})
}

// assertV155RoomSchema checks what v1.5.5 needs from the database: the
// rooms.world_source column (read and written by the room storage) and the
// room_runtime_heartbeats table (written by the room runtime monitor).
func assertV155RoomSchema(t *testing.T) {
	t.Helper()
	var worldSourceDefault sql.NullString
	if err := db.DB.QueryRow(`SELECT dflt_value FROM pragma_table_info('rooms') WHERE name = 'world_source'`).Scan(&worldSourceDefault); err != nil {
		t.Fatalf("rooms.world_source missing: %v", err)
	}
	if worldSourceDefault.String != "''" {
		t.Fatalf("rooms.world_source default = %q, want ''", worldSourceDefault.String)
	}
	seenAt := time.Date(2026, 12, 18, 1, 2, 3, 0, time.UTC)
	if _, err := db.DB.Exec(`INSERT INTO room_runtime_heartbeats (room_id, pid, generation, seen_at) VALUES (1, 42, 7, ?)
		ON CONFLICT(room_id) DO UPDATE SET pid = excluded.pid, generation = excluded.generation, seen_at = excluded.seen_at`, seenAt); err != nil {
		t.Fatalf("write room_runtime_heartbeats: %v", err)
	}

	rooms := storage.NewSQLiteRoomStorage(db.DB)
	created := &models.Room{Name: "new world", ServerType: "tshock", WorldFile: "Fresh.wld", Port: 7778, MaxPlayers: 8, Status: "stopped", WorldSource: "new"}
	if err := rooms.Create(created); err != nil {
		t.Fatalf("create room with a world source: %v", err)
	}
	stored, err := rooms.GetByID(created.ID)
	if err != nil || stored == nil || stored.WorldSource != "new" || stored.EvilType != "random" {
		t.Fatalf("stored room = %+v, err = %v; want worldSource new and evilType random", stored, err)
	}
}

func TestInitUpgradesV154RoomsForWorldSourceAndHeartbeats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v154.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open v1.5.4 database: %v", err)
	}
	if _, err := legacy.Exec(v154RoomsTable + `
		INSERT INTO rooms (id, name, server_type, world_file, port, password, mod_profile, evil_type)
		VALUES (1, 'Old Room', 'vanilla', 'Old.wld', 7777, '', '', 'crimson');
		INSERT INTO rooms (id, name, server_type, world_file, port, password, mod_profile)
		VALUES (2, 'Default Evil', 'tshock', 'Default.wld', 7779, '', '');
	`); err != nil {
		_ = legacy.Close()
		t.Fatalf("seed v1.5.4 database: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close v1.5.4 database: %v", err)
	}

	initRoomWorldSourceTestDB(t, path)
	assertV155RoomSchema(t)

	// Existing rooms keep the legacy world lookup ("" source) and their evil.
	rooms := storage.NewSQLiteRoomStorage(db.DB)
	for id, wantEvil := range map[int]string{1: "crimson", 2: "corruption"} {
		room, err := rooms.GetByID(id)
		if err != nil || room == nil || room.WorldSource != "" || room.EvilType != wantEvil {
			t.Fatalf("upgraded room %d = %+v, err = %v; want worldSource \"\" and evilType %q", id, room, err, wantEvil)
		}
	}

	// A second start on the upgraded database is a no-op.
	if err := db.DB.Close(); err != nil {
		t.Fatalf("close upgraded database: %v", err)
	}
	db.DB = nil
	if err := db.Init(path); err != nil {
		t.Fatalf("reopen upgraded database: %v", err)
	}
	var heartbeats int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM room_runtime_heartbeats`).Scan(&heartbeats); err != nil || heartbeats != 1 {
		t.Fatalf("heartbeats after restart = %d, err = %v; want the recorded heartbeat kept", heartbeats, err)
	}
}

func TestInitFreshDatabaseHasWorldSourceHeartbeatsAndRandomEvil(t *testing.T) {
	initRoomWorldSourceTestDB(t, filepath.Join(t.TempDir(), "fresh.db"))
	assertV155RoomSchema(t)

	if _, err := db.DB.Exec(`INSERT INTO rooms (id, name, server_type, world_file, port) VALUES (50, 'Raw', 'tshock', 'Raw.wld', 7780)`); err != nil {
		t.Fatalf("insert room: %v", err)
	}
	var evilType, worldSource string
	if err := db.DB.QueryRow(`SELECT evil_type, world_source FROM rooms WHERE id = 50`).Scan(&evilType, &worldSource); err != nil {
		t.Fatalf("read room: %v", err)
	}
	if evilType != "random" || worldSource != "" {
		t.Fatalf("fresh defaults evil_type=%q world_source=%q, want random and empty", evilType, worldSource)
	}
}
