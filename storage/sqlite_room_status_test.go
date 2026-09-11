package storage

import (
	"database/sql"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"terraria-panel/models"
)

func TestSQLiteRoomStorageUpdateStatusRequiresExistingRoom(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })

	if _, err := database.Exec(`
		CREATE TABLE rooms (
			id INTEGER PRIMARY KEY,
			status TEXT NOT NULL,
			pid INTEGER NOT NULL DEFAULT 0,
			start_time DATETIME,
			updated_at DATETIME
		);
		INSERT INTO rooms (id, status, pid) VALUES (7, 'stopped', 0);
	`); err != nil {
		t.Fatalf("create room status fixture: %v", err)
	}

	store := NewSQLiteRoomStorage(database)
	if err := store.UpdateStatus(7, "running", 1234); err != nil {
		t.Fatalf("update existing room status: %v", err)
	}
	var status string
	var pid int
	if err := database.QueryRow(`SELECT status, pid FROM rooms WHERE id = 7`).Scan(&status, &pid); err != nil {
		t.Fatalf("read updated room: %v", err)
	}
	if status != "running" || pid != 1234 {
		t.Fatalf("room status=%q pid=%d, want running/1234", status, pid)
	}

	err = store.UpdateStatus(999, "stopped", 0)
	if err == nil || !strings.Contains(err.Error(), "affected 0 rows; expected exactly 1") {
		t.Fatalf("missing-room status update error=%v, want strict RowsAffected failure", err)
	}
}

func TestSQLiteRoomStorageUpdateStatusIfCurrentUsesRuntimeCompareAndSwap(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`
		CREATE TABLE rooms (
			id INTEGER PRIMARY KEY,
			status TEXT NOT NULL,
			pid INTEGER NOT NULL DEFAULT 0,
			start_time DATETIME,
			updated_at DATETIME
		);
		INSERT INTO rooms (id, status, pid) VALUES (7, 'running', 1234);
	`); err != nil {
		t.Fatalf("create room status fixture: %v", err)
	}

	store := NewSQLiteRoomStorage(database)
	updated, err := store.UpdateStatusIfCurrent(7, "running", 1234, "stopped", 0)
	if err != nil || !updated {
		t.Fatalf("matching conditional update=(%v, %v), want (true, nil)", updated, err)
	}
	var status string
	var pid int
	if err := database.QueryRow(`SELECT status, pid FROM rooms WHERE id = 7`).Scan(&status, &pid); err != nil {
		t.Fatalf("read conditionally updated room: %v", err)
	}
	if status != "stopped" || pid != 0 {
		t.Fatalf("room status=%q pid=%d, want stopped/0", status, pid)
	}

	updated, err = store.UpdateStatusIfCurrent(7, "running", 1234, "stopped", 0)
	if err != nil {
		t.Fatalf("mismatched conditional update returned error: %v", err)
	}
	if updated {
		t.Fatal("mismatched conditional update reported success")
	}
	if err := database.QueryRow(`SELECT status, pid FROM rooms WHERE id = 7`).Scan(&status, &pid); err != nil {
		t.Fatalf("re-read room after mismatch: %v", err)
	}
	if status != "stopped" || pid != 0 {
		t.Fatalf("mismatched conditional update changed room to status=%q pid=%d", status, pid)
	}
}

func TestSQLiteRoomStorageGenerationAwareStatusRejectsSamePIDDifferentGeneration(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`
		CREATE TABLE rooms (
			id INTEGER PRIMARY KEY,
			status TEXT NOT NULL,
			pid INTEGER NOT NULL DEFAULT 0,
			process_generation INTEGER NOT NULL DEFAULT 0,
			start_time DATETIME,
			updated_at DATETIME
		);
		INSERT INTO rooms (id, status, pid, process_generation)
		VALUES (7, 'running', 4242, 9);
	`); err != nil {
		t.Fatalf("create generation fixture: %v", err)
	}

	store := NewSQLiteRoomStorage(database)
	updated, err := store.UpdateStatusIfCurrentWithGeneration(7, "running", 4242, 8, "stopped", 0, 0)
	if err != nil {
		t.Fatalf("stale generation CAS returned error: %v", err)
	}
	if updated {
		t.Fatal("stale same-PID generation CAS reported success")
	}
	var status string
	var pid int
	var generation int64
	if err := database.QueryRow(`SELECT status, pid, process_generation FROM rooms WHERE id = 7`).Scan(&status, &pid, &generation); err != nil {
		t.Fatalf("read room after stale CAS: %v", err)
	}
	if status != "running" || pid != 4242 || generation != 9 {
		t.Fatalf("stale CAS changed room to status=%q pid=%d generation=%d", status, pid, generation)
	}

	updated, err = store.UpdateStatusIfCurrentWithGeneration(7, "running", 4242, 9, "stopped", 0, 0)
	if err != nil || !updated {
		t.Fatalf("matching generation CAS=(%v, %v), want (true, nil)", updated, err)
	}
	if err := database.QueryRow(`SELECT status, pid, process_generation FROM rooms WHERE id = 7`).Scan(&status, &pid, &generation); err != nil {
		t.Fatalf("read room after matching CAS: %v", err)
	}
	if status != "stopped" || pid != 0 || generation != 0 {
		t.Fatalf("matching CAS left room status=%q pid=%d generation=%d", status, pid, generation)
	}
}

func TestSQLiteRoomStorageGenerationAwareStatusFailsClosedWithoutColumn(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`
		CREATE TABLE rooms (
			id INTEGER PRIMARY KEY,
			status TEXT NOT NULL,
			pid INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO rooms (id, status, pid) VALUES (7, 'running', 4242);
	`); err != nil {
		t.Fatalf("create legacy generation fixture: %v", err)
	}

	store := NewSQLiteRoomStorage(database)
	if err := store.UpdateStatusWithGeneration(7, "running", 4242, 1); err == nil || !strings.Contains(err.Error(), "process_generation column unavailable") {
		t.Fatalf("missing-column generation write error=%v, want fail-closed error", err)
	}
	updated, err := store.UpdateStatusIfCurrentWithGeneration(7, "running", 4242, 1, "stopped", 0, 0)
	if err == nil || !strings.Contains(err.Error(), "process_generation column unavailable") {
		t.Fatalf("missing-column generation CAS=(%v, %v), want fail-closed error", updated, err)
	}
}

func TestSQLiteRoomStorageProcessGenerationHonorsSignedInt64Limit(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`
		CREATE TABLE rooms (
			id INTEGER PRIMARY KEY,
			status TEXT NOT NULL,
			pid INTEGER NOT NULL DEFAULT 0,
			process_generation INTEGER NOT NULL DEFAULT 0,
			start_time DATETIME,
			updated_at DATETIME
		);
		INSERT INTO rooms (id, status, pid, process_generation)
		VALUES (7, 'stopped', 0, 0);
	`); err != nil {
		t.Fatalf("create generation limit fixture: %v", err)
	}

	store := NewSQLiteRoomStorage(database)
	maxGeneration := models.MaxPersistedProcessGeneration
	if err := store.UpdateStatusWithGeneration(7, "running", 4242, maxGeneration); err != nil {
		t.Fatalf("maximum signed SQLite generation was rejected: %v", err)
	}
	var storedGeneration int64
	if err := database.QueryRow(`SELECT process_generation FROM rooms WHERE id = 7`).Scan(&storedGeneration); err != nil {
		t.Fatalf("read maximum generation: %v", err)
	}
	if storedGeneration != int64(maxGeneration) {
		t.Fatalf("stored generation=%d, want %d", storedGeneration, maxGeneration)
	}

	if err := store.UpdateStatusWithGeneration(7, "running", 4242, maxGeneration+1); err == nil || !strings.Contains(err.Error(), "exceeds SQLite integer range") {
		t.Fatalf("generation above SQLite limit error=%v, want explicit range failure", err)
	}
	if err := database.QueryRow(`SELECT process_generation FROM rooms WHERE id = 7`).Scan(&storedGeneration); err != nil {
		t.Fatalf("read generation after rejected write: %v", err)
	}
	if storedGeneration != int64(maxGeneration) {
		t.Fatalf("rejected write changed stored generation to %d", storedGeneration)
	}

	updated, err := store.UpdateStatusIfCurrentWithGeneration(
		7, "running", 4242, maxGeneration, "running", 4243, maxGeneration+1,
	)
	if err == nil || updated || !strings.Contains(err.Error(), "exceeds SQLite integer range") {
		t.Fatalf("CAS above SQLite limit=(%v, %v), want explicit range failure", updated, err)
	}
	updated, err = store.UpdateStatusIfCurrentWithGeneration(
		7, "running", 4242, maxGeneration, "stopped", 0, 0,
	)
	if err != nil || !updated {
		t.Fatalf("maximum-generation CAS=(%v, %v), want (true, nil)", updated, err)
	}
}

func TestSQLiteRoomStorageCreateRejectsGenerationAboveSignedInt64Limit(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`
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
	`); err != nil {
		t.Fatalf("create room fixture: %v", err)
	}

	store := NewSQLiteRoomStorage(database)
	valid := &models.Room{
		Name: "max-generation", ServerType: "vanilla", WorldFile: "world.wld",
		Port: 17777, Status: "stopped", ProcessGeneration: models.MaxPersistedProcessGeneration,
	}
	if err := store.Create(valid); err != nil {
		t.Fatalf("Create rejected maximum signed SQLite generation: %v", err)
	}
	invalid := &models.Room{
		Name: "too-large", ServerType: "vanilla", WorldFile: "world.wld",
		Port: 17778, Status: "stopped", ProcessGeneration: models.MaxPersistedProcessGeneration + 1,
	}
	if err := store.Create(invalid); err == nil || !strings.Contains(err.Error(), "exceeds SQLite integer range") {
		t.Fatalf("Create above SQLite limit error=%v, want explicit range failure", err)
	}
	var roomCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM rooms`).Scan(&roomCount); err != nil {
		t.Fatalf("count rooms after rejected Create: %v", err)
	}
	if roomCount != 1 {
		t.Fatalf("rejected Create inserted %d rooms, want 1 valid room", roomCount)
	}
}
