package storage

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

func TestSQLiteRoomStorageDeleteCleansRoomAssociations(t *testing.T) {
	database := newSQLiteRoomDeleteTestDB(t)
	seedSQLiteRoomDeleteFixture(t, database)

	if err := NewSQLiteRoomStorage(database).Delete(1); err != nil {
		t.Fatalf("delete room: %v", err)
	}

	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM rooms WHERE id = 1`, 0)
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM rooms WHERE id = 2`, 1)
	assertSQLitePlayerState(t, database, 11, 0, "offline", true)
	assertSQLitePlayerState(t, database, 12, 2, "online", false)
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM player_sessions WHERE room_id IS NULL AND room_name_snapshot = 'target' AND server_type_snapshot = 'tshock'`, 1)
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM player_sessions WHERE room_id = 2`, 1)
	assertSQLiteActivityRoom(t, database, 31, sql.NullInt64{})
	assertSQLiteActivityRoom(t, database, 32, sql.NullInt64{Int64: 2, Valid: true})
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM backup_records WHERE room_id = 1`, 1)
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM backup_records WHERE room_id = 2`, 1)
}

func TestSQLiteRoomStorageDeleteRollsBackOnAssociationFailure(t *testing.T) {
	database := newSQLiteRoomDeleteTestDB(t)
	seedSQLiteRoomDeleteFixture(t, database)
	if _, err := database.Exec(`
		CREATE TRIGGER fail_room_session_delete
		BEFORE UPDATE OF room_id ON player_sessions
		WHEN OLD.room_id = 1 AND NEW.room_id IS NULL
		BEGIN
			SELECT RAISE(ABORT, 'injected player session detach failure');
		END;
	`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}

	err := NewSQLiteRoomStorage(database).Delete(1)
	if err == nil || !strings.Contains(err.Error(), "injected player session detach failure") {
		t.Fatalf("delete error = %v, want injected SQL failure", err)
	}

	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM rooms WHERE id = 1`, 1)
	assertSQLitePlayerState(t, database, 11, 1, "online", false)
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM player_sessions WHERE room_id = 1`, 1)
	assertSQLiteActivityRoom(t, database, 31, sql.NullInt64{Int64: 1, Valid: true})
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM backup_records WHERE room_id = 1`, 1)
}

func TestSQLiteRoomStorageDeleteRequiresExactlyOneRoom(t *testing.T) {
	database := newSQLiteRoomDeleteTestDB(t)
	if _, err := database.Exec(`
		INSERT INTO players (id, room_id, status, last_seen)
		VALUES (41, 999, 'online', '2000-01-01 00:00:00');
		INSERT INTO player_sessions (id, room_id) VALUES (42, 999);
		INSERT INTO activity_logs (id, room_id) VALUES (43, 999);
		INSERT INTO backup_records (id, room_id) VALUES ('backup-orphan', 999);
	`); err != nil {
		t.Fatalf("seed orphan associations: %v", err)
	}

	err := NewSQLiteRoomStorage(database).Delete(999)
	if err == nil || !strings.Contains(err.Error(), "affected 0 rows; expected exactly 1") {
		t.Fatalf("delete error = %v, want exact RowsAffected failure", err)
	}

	assertSQLitePlayerState(t, database, 41, 999, "online", false)
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM player_sessions WHERE room_id = 999`, 1)
	assertSQLiteActivityRoom(t, database, 43, sql.NullInt64{Int64: 999, Valid: true})
	assertSQLiteCount(t, database, `SELECT COUNT(*) FROM backup_records WHERE room_id = 999`, 1)
}

func newSQLiteRoomDeleteTestDB(t *testing.T) *sql.DB {
	t.Helper()

	databasePath := filepath.Join(t.TempDir(), "room-delete.db")
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })

	if _, err := database.Exec(`
		CREATE TABLE rooms (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			server_type TEXT NOT NULL
		);
		CREATE TABLE players (
			id INTEGER PRIMARY KEY,
			room_id INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL,
			last_seen DATETIME NOT NULL
		);
		CREATE TABLE player_sessions (
			id INTEGER PRIMARY KEY,
			room_id INTEGER,
			room_name_snapshot TEXT DEFAULT '',
			server_type_snapshot TEXT DEFAULT ''
		);
		CREATE TABLE activity_logs (
			id INTEGER PRIMARY KEY,
			room_id INTEGER
		);
		CREATE TABLE backup_records (
			id TEXT PRIMARY KEY,
			room_id INTEGER NOT NULL
		);
	`); err != nil {
		t.Fatalf("create room delete schema: %v", err)
	}
	return database
}

func seedSQLiteRoomDeleteFixture(t *testing.T, database *sql.DB) {
	t.Helper()

	if _, err := database.Exec(`
		INSERT INTO rooms (id, name, server_type) VALUES (1, 'target', 'tshock'), (2, 'other', 'vanilla');
		INSERT INTO players (id, room_id, status, last_seen) VALUES
			(11, 1, 'online', '2000-01-01 00:00:00'),
			(12, 2, 'online', '2000-01-01 00:00:00');
		INSERT INTO player_sessions (id, room_id) VALUES (21, 1), (22, 2);
		INSERT INTO activity_logs (id, room_id) VALUES (31, 1), (32, 2);
		INSERT INTO backup_records (id, room_id) VALUES ('backup-target', 1), ('backup-other', 2);
	`); err != nil {
		t.Fatalf("seed room delete fixture: %v", err)
	}
}

func assertSQLiteCount(t *testing.T, database *sql.DB, query string, want int) {
	t.Helper()

	var got int
	if err := database.QueryRow(query).Scan(&got); err != nil {
		t.Fatalf("query count %q: %v", query, err)
	}
	if got != want {
		t.Fatalf("query count %q = %d, want %d", query, got, want)
	}
}

func assertSQLitePlayerState(t *testing.T, database *sql.DB, playerID, wantRoomID int, wantStatus string, wantLastSeenChanged bool) {
	t.Helper()

	var roomID int
	var status string
	var lastSeenChanged int
	if err := database.QueryRow(`
		SELECT room_id, status, last_seen <> '2000-01-01 00:00:00'
		FROM players
		WHERE id = ?
	`, playerID).Scan(&roomID, &status, &lastSeenChanged); err != nil {
		t.Fatalf("read player %d: %v", playerID, err)
	}
	if roomID != wantRoomID || status != wantStatus || (lastSeenChanged != 0) != wantLastSeenChanged {
		t.Fatalf(
			"player %d state = room %d, status %q, last_seen changed %t; want room %d, status %q, changed %t",
			playerID, roomID, status, lastSeenChanged != 0, wantRoomID, wantStatus, wantLastSeenChanged,
		)
	}
}

func assertSQLiteActivityRoom(t *testing.T, database *sql.DB, activityID int, want sql.NullInt64) {
	t.Helper()

	var got sql.NullInt64
	if err := database.QueryRow(`SELECT room_id FROM activity_logs WHERE id = ?`, activityID).Scan(&got); err != nil {
		t.Fatalf("read activity %d: %v", activityID, err)
	}
	if got != want {
		t.Fatalf("activity %d room = %#v, want %#v", activityID, got, want)
	}
}
