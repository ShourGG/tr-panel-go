package api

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

func TestOpenTShockSQLiteAppliesBusyTimeoutToEachPhysicalConnection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tshock.sqlite")
	seed, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open seed database: %v", err)
	}
	if _, err := seed.Exec(`CREATE TABLE probe (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		seed.Close()
		t.Fatalf("create seed table: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatalf("close seed database: %v", err)
	}

	database, err := openTShockSQLite(path)
	if err != nil {
		t.Fatalf("open TShock database: %v", err)
	}
	defer database.Close()

	ctx := context.Background()
	connections := make([]*sql.Conn, 0, 4)
	for i := 0; i < 4; i++ {
		connection, connErr := database.Conn(ctx)
		if connErr != nil {
			for _, opened := range connections {
				_ = opened.Close()
			}
			t.Fatalf("pin TShock SQLite connection %d: %v", i, connErr)
		}
		connections = append(connections, connection)
	}
	defer func() {
		for _, connection := range connections {
			_ = connection.Close()
		}
	}()

	for i, connection := range connections {
		var busyTimeout int
		if err := connection.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
			t.Fatalf("read busy timeout on connection %d: %v", i, err)
		}
		if busyTimeout != tshockSQLiteBusyTimeoutMS {
			t.Fatalf("connection %d busy timeout=%dms, want %dms", i, busyTimeout, tshockSQLiteBusyTimeoutMS)
		}
	}
}

func TestTShockSQLiteDataSourceNameLeavesMemoryDatabaseUnmodified(t *testing.T) {
	if got := tshockSQLiteDataSourceName(":memory:"); got != ":memory:" {
		t.Fatalf("memory data source=%q, want :memory:", got)
	}
}

func TestTShockSQLiteConcurrentWritesDoNotLoseRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tshock.sqlite")
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open seed database: %v", err)
	}
	if _, err := database.Exec(`CREATE TABLE probe (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		database.Close()
		t.Fatalf("create probe: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close seed database: %v", err)
	}

	tshockDB, err := openTShockSQLite(path)
	if err != nil {
		t.Fatalf("open TShock database: %v", err)
	}
	defer tshockDB.Close()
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
			if _, err := tshockDB.Exec("INSERT INTO probe (id, value) VALUES (?, ?)", i+1, fmt.Sprintf("value-%d", i)); err != nil {
				errors <- err
			}
		}()
	}
	close(start)
	group.Wait()
	close(errors)
	for err := range errors {
		t.Fatalf("concurrent TShock write failed: %v", err)
	}
	var count int
	if err := tshockDB.QueryRow("SELECT COUNT(*) FROM probe").Scan(&count); err != nil {
		t.Fatalf("count concurrent TShock writes: %v", err)
	}
	if count != writers {
		t.Fatalf("concurrent TShock write count=%d, want %d", count, writers)
	}
}

func TestTShockSQLiteReaderCompletesDuringLongWriterTransaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tshock.sqlite")
	seed, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open seed database: %v", err)
	}
	if _, err := seed.Exec(`CREATE TABLE probe (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		seed.Close()
		t.Fatalf("create probe: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatalf("close seed database: %v", err)
	}

	writer, err := openTShockSQLite(path)
	if err != nil {
		t.Fatalf("open writer database: %v", err)
	}
	defer writer.Close()
	reader, err := openTShockSQLite(path)
	if err != nil {
		t.Fatalf("open reader database: %v", err)
	}
	defer reader.Close()

	writerConn, err := writer.Conn(context.Background())
	if err != nil {
		t.Fatalf("pin writer connection: %v", err)
	}
	defer writerConn.Close()
	if _, err := writerConn.ExecContext(context.Background(), "BEGIN"); err != nil {
		t.Fatalf("begin long TShock writer transaction: %v", err)
	}
	rollback := true
	defer func() {
		if rollback {
			_, _ = writerConn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	if _, err := writerConn.ExecContext(context.Background(), `INSERT INTO probe (id, value) VALUES (1, 'uncommitted')`); err != nil {
		t.Fatalf("insert in long transaction: %v", err)
	}

	readDone := make(chan error, 1)
	go func() {
		var count int
		readDone <- reader.QueryRow("SELECT COUNT(*) FROM probe").Scan(&count)
	}()
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("TShock reader failed during writer transaction: %v", err)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatal("TShock reader did not complete during long writer transaction")
	}
	if _, err := writerConn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatalf("rollback long TShock writer transaction: %v", err)
	}
	rollback = false
}
