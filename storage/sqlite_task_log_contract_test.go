package storage

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	_ "github.com/glebarez/go-sqlite"
	"terraria-panel/models"
)

func TestSQLiteTaskExecutionLogFinalizesStableIdentity(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`
		CREATE TABLE task_execution_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id INTEGER NOT NULL,
			status TEXT NOT NULL,
			started_at DATETIME NOT NULL,
			finished_at DATETIME,
			duration INTEGER,
			error_message TEXT,
			output TEXT
		);
	`); err != nil {
		t.Fatalf("create task log fixture: %v", err)
	}

	store := &SQLiteTaskStorage{db: database}
	startedAt := time.Now().Add(-time.Second)
	entry := &models.TaskExecutionLog{TaskID: 7, Status: "running", StartedAt: startedAt}
	if err := store.CreateLog(entry); err != nil {
		t.Fatalf("create running task log: %v", err)
	}
	createdID := entry.ID
	finishedAt := time.Now()
	entry.Status = "success"
	entry.FinishedAt = &finishedAt
	entry.Duration = 1000
	entry.Output = "complete"
	if err := store.UpdateLog(entry); err != nil {
		t.Fatalf("finalize task log: %v", err)
	}

	logs, err := store.GetLogs(7, 10)
	if err != nil {
		t.Fatalf("get task logs: %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("task logs=%d, want one stable row", len(logs))
	}
	if logs[0].ID != createdID || logs[0].Status != "success" || logs[0].FinishedAt == nil || logs[0].Output != "complete" {
		t.Fatalf("task log was not finalized in place: %+v", logs[0])
	}

	entry.ID = createdID + 1000
	err = store.UpdateLog(entry)
	if err == nil || !strings.Contains(err.Error(), "affected 0 rows; expected exactly 1") {
		t.Fatalf("missing task log update error=%v, want strict RowsAffected failure", err)
	}
}
