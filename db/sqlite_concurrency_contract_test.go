package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "github.com/glebarez/go-sqlite"
)

func TestInitConfiguresPanelSQLiteWALAndBusyTimeout(t *testing.T) {
	oldDB := DB
	path := filepath.Join(t.TempDir(), "panel.db")
	if err := Init(path); err != nil {
		t.Fatalf("initialize panel database: %v", err)
	}
	t.Cleanup(func() {
		if DB != nil && DB != oldDB {
			_ = DB.Close()
		}
		DB = oldDB
	})

	var journalMode string
	if err := DB.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("read journal mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal mode=%q, want wal", journalMode)
	}

	var busyTimeout int
	if err := DB.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("read busy timeout: %v", err)
	}
	if busyTimeout != panelSQLiteBusyTimeoutMS {
		t.Fatalf("busy timeout=%dms, want %dms", busyTimeout, panelSQLiteBusyTimeoutMS)
	}
}

func TestPanelSQLiteWALAllowsReadDuringLongWriterTransaction(t *testing.T) {
	oldDB := DB
	path := filepath.Join(t.TempDir(), "panel.db")
	if err := Init(path); err != nil {
		t.Fatalf("initialize panel database: %v", err)
	}
	t.Cleanup(func() {
		if DB != nil && DB != oldDB {
			_ = DB.Close()
		}
		DB = oldDB
	})

	reader, err := sql.Open("sqlite", panelSQLiteDataSourceName(path))
	if err != nil {
		t.Fatalf("open independent reader: %v", err)
	}
	reader.SetMaxOpenConns(1)
	defer reader.Close()

	conn, err := DB.Conn(context.Background())
	if err != nil {
		t.Fatalf("pin writer connection: %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatalf("begin exclusive writer transaction: %v", err)
	}
	rollback := true
	defer func() {
		if rollback {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	if _, err := conn.ExecContext(context.Background(), `
		INSERT INTO rooms (name, server_type, world_file, port)
		VALUES ('wal-long-writer', 'vanilla', 'wal-long-writer.wld', 27831)
	`); err != nil {
		t.Fatalf("write inside long transaction: %v", err)
	}

	readDone := make(chan error, 1)
	go func() {
		var count int
		readDone <- reader.QueryRow("SELECT COUNT(*) FROM rooms").Scan(&count)
	}()
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("reader blocked by WAL writer transaction: %v", err)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatal("reader did not complete while a WAL writer transaction was held")
	}

	if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatalf("rollback long writer transaction: %v", err)
	}
	rollback = false
}

func TestPanelSQLiteConcurrentWritesDoNotLoseRows(t *testing.T) {
	oldDB := DB
	path := filepath.Join(t.TempDir(), "panel.db")
	if err := Init(path); err != nil {
		t.Fatalf("initialize panel database: %v", err)
	}
	t.Cleanup(func() {
		if DB != nil && DB != oldDB {
			_ = DB.Close()
		}
		DB = oldDB
	})

	if _, err := DB.Exec(`CREATE TABLE concurrency_probe (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatalf("create concurrency probe: %v", err)
	}
	const writers = 32
	start := make(chan struct{})
	errors := make(chan error, writers)
	var group sync.WaitGroup
	group.Add(writers)
	for i := 0; i < writers; i++ {
		i := i
		go func() {
			defer group.Done()
			<-start
			if _, err := DB.Exec("INSERT INTO concurrency_probe (id, value) VALUES (?, ?)", i+1, fmt.Sprintf("value-%d", i)); err != nil {
				errors <- err
			}
		}()
	}
	close(start)
	group.Wait()
	close(errors)
	for err := range errors {
		t.Fatalf("concurrent panel write failed: %v", err)
	}

	var count int
	if err := DB.QueryRow("SELECT COUNT(*) FROM concurrency_probe").Scan(&count); err != nil {
		t.Fatalf("count concurrent writes: %v", err)
	}
	if count != writers {
		t.Fatalf("concurrent write count=%d, want %d", count, writers)
	}
}
