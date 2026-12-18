package api

import (
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"terraria-panel/db"
)

func TestFinalizeRoomPlayerActivityDoesNotDoubleCountAlreadyClosedSession(t *testing.T) {
	oldDB := db.DB
	if err := db.Init(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatalf("initialize temporary database: %v", err)
	}
	isolateRoomProcessExitRecords(t)
	testDB := db.DB
	t.Cleanup(func() {
		_ = db.Close()
		db.DB = oldDB
	})

	roomResult, err := testDB.Exec(`
		INSERT INTO rooms (name, server_type, world_file, port, max_players, status)
		VALUES ('finalizer-room', 'vanilla', 'finalizer.wld', 18901, 8, 'stopped')
	`)
	if err != nil {
		t.Fatalf("insert room: %v", err)
	}
	roomID64, _ := roomResult.LastInsertId()
	roomID := int(roomID64)
	playerResult, err := testDB.Exec(`
		INSERT INTO players (name, room_id, status) VALUES ('FinalizerPlayer', ?, 'online')
	`, roomID)
	if err != nil {
		t.Fatalf("insert player: %v", err)
	}
	playerID, _ := playerResult.LastInsertId()
	if _, err := testDB.Exec(`INSERT INTO player_stats (player_id, total_play_time) VALUES (?, 0)`, playerID); err != nil {
		t.Fatalf("insert player stats: %v", err)
	}
	joinTime := time.Now().Add(-5 * time.Minute)
	if _, err := testDB.Exec(`
		INSERT INTO player_sessions (player_id, room_id, join_time, ip_address)
		VALUES (?, ?, ?, '127.0.0.1')
	`, playerID, roomID, joinTime); err != nil {
		t.Fatalf("insert active session: %v", err)
	}

	if err := finalizeRoomPlayerActivity(roomID); err != nil {
		t.Fatalf("first room finalization: %v", err)
	}
	if err := finalizeRoomPlayerActivity(roomID); err != nil {
		t.Fatalf("second room finalization: %v", err)
	}

	var sessionCount, duration, totalPlayTime int
	if err := testDB.QueryRow(`SELECT COUNT(*), COALESCE(MAX(duration), 0), (SELECT total_play_time FROM player_stats WHERE player_id = ?) FROM player_sessions WHERE player_id = ?`, playerID, playerID).Scan(&sessionCount, &duration, &totalPlayTime); err != nil {
		t.Fatalf("read finalization result: %v", err)
	}
	if sessionCount != 1 || duration < 295 || totalPlayTime != duration {
		t.Fatalf("sessionCount=%d duration=%d totalPlayTime=%d, want one closed session and one matching stat increment", sessionCount, duration, totalPlayTime)
	}
}

func TestConcurrentRoomFinalizersEventuallyCountEachSessionOnce(t *testing.T) {
	oldDB := db.DB
	if err := db.Init(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatalf("initialize temporary database: %v", err)
	}
	isolateRoomProcessExitRecords(t)
	testDB := db.DB
	t.Cleanup(func() {
		_ = db.Close()
		db.DB = oldDB
	})

	roomResult, err := testDB.Exec(`
		INSERT INTO rooms (name, server_type, world_file, port, max_players, status)
		VALUES ('concurrent-finalizer-room', 'vanilla', 'concurrent.wld', 18902, 8, 'stopped')
	`)
	if err != nil {
		t.Fatalf("insert room: %v", err)
	}
	roomID64, _ := roomResult.LastInsertId()
	roomID := int(roomID64)
	playerResult, err := testDB.Exec(`INSERT INTO players (name, room_id, status) VALUES ('ConcurrentFinalizer', ?, 'online')`, roomID)
	if err != nil {
		t.Fatalf("insert player: %v", err)
	}
	playerID, _ := playerResult.LastInsertId()
	if _, err := testDB.Exec(`INSERT INTO player_stats (player_id, total_play_time) VALUES (?, 0)`, playerID); err != nil {
		t.Fatalf("insert player stats: %v", err)
	}
	if _, err := testDB.Exec(`INSERT INTO player_sessions (player_id, room_id, join_time) VALUES (?, ?, ?)`, playerID, roomID, time.Now().Add(-2*time.Minute)); err != nil {
		t.Fatalf("insert active session: %v", err)
	}

	const workers = 2
	start := make(chan struct{})
	results := make(chan error, workers)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			var lastErr error
			for attempt := 0; attempt < 20; attempt++ {
				lastErr = finalizeRoomPlayerActivity(roomID)
				if lastErr == nil {
					return
				}
				// SQLite can transiently reject the competing writer. Retry so
				// the assertion observes both finalizers after the lock clears.
				if !errors.Is(lastErr, sql.ErrTxDone) {
					time.Sleep(5 * time.Millisecond)
				}
			}
			results <- lastErr
		}()
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		t.Fatalf("concurrent finalizer did not converge: %v", err)
	}

	var duration, totalPlayTime int
	if err := testDB.QueryRow(`SELECT duration, (SELECT total_play_time FROM player_stats WHERE player_id = ?) FROM player_sessions WHERE player_id = ?`, playerID, playerID).Scan(&duration, &totalPlayTime); err != nil {
		t.Fatalf("read concurrent finalization result: %v", err)
	}
	if duration < 115 || totalPlayTime != duration {
		t.Fatalf("concurrent finalizer duration=%d totalPlayTime=%d, want one increment", duration, totalPlayTime)
	}
}
