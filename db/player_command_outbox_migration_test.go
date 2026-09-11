package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitMigratesLegacyPlayerCommandOutboxSchema(t *testing.T) {
	oldDB := DB
	legacyPath := filepath.Join(t.TempDir(), "legacy-panel.db")
	legacy, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}
	if _, err := legacy.Exec(`
		CREATE TABLE player_command_outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status TEXT NOT NULL DEFAULT 'applied'
		);
		INSERT INTO player_command_outbox(status) VALUES
			('applied'), ('dispatching'), ('failed'), ('uncertain'),
			('local_persist_failed'), ('completed'), ('sent'), ('pending');
	`); err != nil {
		_ = legacy.Close()
		t.Fatalf("seed legacy outbox: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy database: %v", err)
	}

	if err := Init(legacyPath); err != nil {
		t.Fatalf("init legacy database: %v", err)
	}
	newDB := DB
	t.Cleanup(func() {
		if newDB != nil {
			_ = newDB.Close()
		}
		DB = oldDB
	})

	columns := make(map[string]bool)
	rows, err := DB.Query(`PRAGMA table_info(player_command_outbox)`)
	if err != nil {
		t.Fatalf("inspect migrated outbox: %v", err)
	}
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			t.Fatalf("scan migrated outbox column: %v", err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		t.Fatalf("iterate migrated outbox columns: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close migrated outbox columns: %v", err)
	}
	for _, required := range []string{
		"room_id", "player_id", "room_name_snapshot", "server_type_snapshot",
		"player_name", "action", "command", "reason", "desired_banned",
		"pid", "generation", "written_bytes", "dispatch_outcome", "status", "attempts", "attempt_started_at",
		"sent_at", "resolved_at", "last_error", "reconciliation_status",
		"reconciliation_note", "reconciled_by", "reconciled_at", "retry_of_id",
		"retry_confirmed", "retry_requested_by", "retry_note", "retry_requested_at",
		"created_at", "updated_at",
	} {
		if !columns[required] {
			t.Errorf("migrated outbox is missing column %q", required)
		}
	}
	var status string
	if err := DB.QueryRow(`SELECT status FROM player_command_outbox WHERE id = 1`).Scan(&status); err != nil {
		t.Fatalf("read migrated legacy status: %v", err)
	}
	if status != "completed" {
		t.Fatalf("legacy applied status=%q, want completed", status)
	}

	type expectedRow struct {
		id              int
		status          string
		dispatchOutcome string
		sent            bool
		resolved        bool
	}
	for _, expected := range []expectedRow{
		{id: 1, status: "completed", dispatchOutcome: "sent", sent: true, resolved: true},
		{id: 2, status: "dispatching", dispatchOutcome: "attempting"},
		{id: 3, status: "failed", dispatchOutcome: "known_failure", resolved: true},
		{id: 4, status: "uncertain", dispatchOutcome: "unknown", resolved: true},
		{id: 5, status: "local_persist_failed", dispatchOutcome: "local_persist_failed", sent: true, resolved: true},
		{id: 6, status: "completed", dispatchOutcome: "sent", sent: true, resolved: true},
		{id: 7, status: "sent", dispatchOutcome: "sent", sent: true, resolved: false},
		{id: 8, status: "pending", dispatchOutcome: "not_attempted"},
	} {
		var gotStatus, outcome string
		var sentAt, resolvedAt sql.NullString
		if err := DB.QueryRow(`
			SELECT status, dispatch_outcome, sent_at, resolved_at
			FROM player_command_outbox WHERE id = ?
		`, expected.id).Scan(&gotStatus, &outcome, &sentAt, &resolvedAt); err != nil {
			t.Fatalf("read migrated row %d: %v", expected.id, err)
		}
		if gotStatus != expected.status || outcome != expected.dispatchOutcome || sentAt.Valid != expected.sent || resolvedAt.Valid != expected.resolved {
			t.Errorf("migrated row %d = status=%q outcome=%q sent=%v resolved=%v, want status=%q outcome=%q sent=%v resolved=%v", expected.id, gotStatus, outcome, sentAt.Valid, resolvedAt.Valid, expected.status, expected.dispatchOutcome, expected.sent, expected.resolved)
		}
	}

	if _, err := DB.Exec(`
		INSERT INTO player_command_outbox (
			room_id, player_id, player_name, action, command, status
		) VALUES (NULL, NULL, 'Alice', 'kick', 'kick Alice', 'pending')
	`); err != nil {
		t.Fatalf("insert into migrated outbox: %v", err)
	}
}

func TestInitPlayerCommandOutboxMigrationIsIdempotent(t *testing.T) {
	oldDB := DB
	path := filepath.Join(t.TempDir(), "idempotent-panel.db")
	if err := Init(path); err != nil {
		t.Fatalf("first init: %v", err)
	}
	firstDB := DB
	if err := Init(path); err != nil {
		t.Fatalf("second init: %v", err)
	}
	secondDB := DB
	t.Cleanup(func() {
		if secondDB != nil {
			_ = secondDB.Close()
		}
		if firstDB != nil && firstDB != secondDB {
			_ = firstDB.Close()
		}
		DB = oldDB
	})

	var count int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox`).Scan(&count); err != nil {
		t.Fatalf("count outbox after repeated init: %v", err)
	}
	if count != 0 {
		t.Fatalf("repeated init unexpectedly created outbox rows: %d", count)
	}
	var indexCount int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_player_command_outbox_status'`).Scan(&indexCount); err != nil {
		t.Fatalf("inspect outbox index after repeated init: %v", err)
	}
	if indexCount != 1 {
		t.Fatalf("outbox status index count=%d, want 1", indexCount)
	}
	var retryIndexCount int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_player_command_outbox_retry_parent'`).Scan(&retryIndexCount); err != nil {
		t.Fatalf("inspect outbox retry index after repeated init: %v", err)
	}
	if retryIndexCount != 1 {
		t.Fatalf("outbox retry index count=%d, want 1", retryIndexCount)
	}
}

func TestInitRejectsMalformedPlayerCommandOutboxStateAtomically(t *testing.T) {
	tests := []struct {
		name          string
		status        any
		dispatch      any
		wantErrorText string
	}{
		{name: "null status", status: nil, dispatch: "not_attempted", wantErrorText: "status 为空或 NULL"},
		{name: "empty status", status: "", dispatch: "not_attempted", wantErrorText: "status 为空或 NULL"},
		{name: "unknown status", status: "mystery", dispatch: "not_attempted", wantErrorText: "未知 status"},
		{name: "null outcome", status: "pending", dispatch: nil, wantErrorText: "dispatch_outcome 为空或 NULL"},
		{name: "empty outcome", status: "pending", dispatch: "", wantErrorText: "dispatch_outcome 为空或 NULL"},
		{name: "unknown outcome", status: "pending", dispatch: "maybe", wantErrorText: "矛盾"},
		{name: "contradictory outcome", status: "failed", dispatch: "sent", wantErrorText: "矛盾"},
	}
	oldDB := DB
	t.Cleanup(func() { DB = oldDB })
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "malformed-outbox.db")
			legacy, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatalf("open malformed legacy database: %v", err)
			}
			if _, err := legacy.Exec(`
				CREATE TABLE player_command_outbox (
					id INTEGER PRIMARY KEY AUTOINCREMENT,
					status TEXT,
					dispatch_outcome TEXT
				);
				INSERT INTO player_command_outbox(status, dispatch_outcome) VALUES (?, ?);
			`, test.status, test.dispatch); err != nil {
				_ = legacy.Close()
				t.Fatalf("seed malformed legacy database: %v", err)
			}
			if err := legacy.Close(); err != nil {
				t.Fatalf("close malformed legacy database: %v", err)
			}

			if err := Init(path); err == nil || !strings.Contains(err.Error(), test.wantErrorText) {
				t.Fatalf("malformed outbox init error=%v, want text %q", err, test.wantErrorText)
			}
			if DB != nil {
				t.Fatalf("failed outbox migration left global DB open")
			}

			// The migration is transactional: adding columns or normalizing a
			// different row must not partially rewrite a database that needs
			// operator intervention.
			check, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatalf("reopen malformed database: %v", err)
			}
			defer check.Close()
			var status sql.NullString
			var dispatch sql.NullString
			if err := check.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE id = 1`).Scan(&status, &dispatch); err != nil {
				t.Fatalf("read original malformed row: %v", err)
			}
			if status.Valid != (test.status != nil) || (status.Valid && status.String != test.status) {
				t.Fatalf("status changed after rejected migration: valid=%v value=%q want=%#v", status.Valid, status.String, test.status)
			}
			if dispatch.Valid != (test.dispatch != nil) || (dispatch.Valid && dispatch.String != test.dispatch) {
				t.Fatalf("dispatch outcome changed after rejected migration: valid=%v value=%q want=%#v", dispatch.Valid, dispatch.String, test.dispatch)
			}
		})
	}
}

func TestInitRejectsInvalidPlayerCommandOutboxNumericValuesAtomically(t *testing.T) {
	tests := []struct {
		name      string
		column    string
		value     any
		wantType  string
		wantValue string
	}{
		{name: "negative room id", column: "room_id", value: int64(-1), wantType: "integer", wantValue: "-1"},
		{name: "negative player id", column: "player_id", value: int64(-2), wantType: "integer", wantValue: "-2"},
		{name: "negative pid", column: "pid", value: int64(-3), wantType: "integer", wantValue: "-3"},
		{name: "negative generation", column: "generation", value: int64(-4), wantType: "integer", wantValue: "-4"},
		{name: "negative written bytes", column: "written_bytes", value: int64(-5), wantType: "integer", wantValue: "-5"},
		{name: "negative attempts", column: "attempts", value: int64(-6), wantType: "integer", wantValue: "-6"},
		{name: "text pid", column: "pid", value: "corrupt-pid", wantType: "text", wantValue: "corrupt-pid"},
	}
	oldDB := DB
	t.Cleanup(func() {
		if DB != nil && DB != oldDB {
			_ = DB.Close()
		}
		DB = oldDB
	})

	columns := []string{"room_id", "player_id", "pid", "generation", "written_bytes", "attempts"}
	columnIndex := make(map[string]int, len(columns))
	for index, column := range columns {
		columnIndex[column] = index
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid-numeric-outbox.db")
			legacy, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatalf("open legacy database: %v", err)
			}
			if _, err := legacy.Exec(`
				CREATE TABLE player_command_outbox (
					id INTEGER PRIMARY KEY AUTOINCREMENT,
					status TEXT NOT NULL DEFAULT 'pending',
					room_id,
					player_id,
					pid,
					generation,
					written_bytes,
					attempts
				);
			`); err != nil {
				_ = legacy.Close()
				t.Fatalf("create legacy outbox: %v", err)
			}
			values := make([]any, len(columns))
			values[columnIndex[test.column]] = test.value
			if _, err := legacy.Exec(`
				INSERT INTO player_command_outbox (
					status, room_id, player_id, pid, generation, written_bytes, attempts
				) VALUES ('pending', ?, ?, ?, ?, ?, ?)
			`, values...); err != nil {
				_ = legacy.Close()
				t.Fatalf("seed invalid numeric outbox: %v", err)
			}
			if err := legacy.Close(); err != nil {
				t.Fatalf("close legacy database: %v", err)
			}

			if err := Init(path); err == nil || !strings.Contains(err.Error(), "player_command_outbox."+test.column) {
				t.Fatalf("invalid %s init error=%v, want field-specific error", test.column, err)
			}
			if DB != nil {
				t.Fatalf("failed numeric migration left global DB open")
			}

			// ALTER TABLE and index creation are in the same transaction as the
			// validation, so a rejected row must leave the legacy schema intact.
			check, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatalf("reopen invalid numeric database: %v", err)
			}
			defer check.Close()
			var gotType, gotValue string
			query := fmt.Sprintf("SELECT typeof(%s), CAST(%s AS TEXT) FROM player_command_outbox WHERE id = 1", test.column, test.column)
			if err := check.QueryRow(query).Scan(&gotType, &gotValue); err != nil {
				t.Fatalf("read original %s value: %v", test.column, err)
			}
			if gotType != test.wantType || gotValue != test.wantValue {
				t.Fatalf("%s changed after rejected migration: type=%q value=%q, want type=%q value=%q", test.column, gotType, gotValue, test.wantType, test.wantValue)
			}
			var dispatchColumnCount, statusIndexCount int
			if err := check.QueryRow(`
				SELECT COUNT(*) FROM pragma_table_info('player_command_outbox')
				WHERE lower(name) = 'dispatch_outcome'
			`).Scan(&dispatchColumnCount); err != nil {
				t.Fatalf("inspect rolled-back dispatch_outcome column: %v", err)
			}
			if dispatchColumnCount != 0 {
				t.Fatalf("rejected migration left dispatch_outcome column behind")
			}
			if err := check.QueryRow(`
				SELECT COUNT(*) FROM sqlite_master
				WHERE type = 'index' AND name = 'idx_player_command_outbox_status'
			`).Scan(&statusIndexCount); err != nil {
				t.Fatalf("inspect rolled-back outbox index: %v", err)
			}
			if statusIndexCount != 0 {
				t.Fatalf("rejected migration left status index behind")
			}
		})
	}
}

func TestInitRejectsInvalidPlayerCommandOutboxRetryRelationsAtomically(t *testing.T) {
	tests := []struct {
		name      string
		seed      string
		wantError string
	}{
		{
			name:      "negative parent",
			seed:      `INSERT INTO player_command_outbox(id, status, retry_of_id) VALUES (1, 'pending', -1);`,
			wantError: "retry_of_id",
		},
		{
			name:      "zero parent",
			seed:      `INSERT INTO player_command_outbox(id, status, retry_of_id) VALUES (1, 'pending', 0);`,
			wantError: "retry_of_id",
		},
		{
			name:      "self parent",
			seed:      `INSERT INTO player_command_outbox(id, status, retry_of_id) VALUES (1, 'pending', 1);`,
			wantError: "retry_of_id",
		},
		{
			name: "dangling parent",
			seed: `
				INSERT INTO player_command_outbox(id, status, retry_of_id) VALUES (1, 'pending', 99);
			`,
			wantError: "悬空 parent",
		},
		{
			name: "duplicate parent",
			seed: `
				INSERT INTO player_command_outbox(id, status) VALUES (1, 'pending');
				INSERT INTO player_command_outbox(id, status, retry_of_id) VALUES (2, 'pending', 1);
				INSERT INTO player_command_outbox(id, status, retry_of_id) VALUES (3, 'pending', 1);
			`,
			wantError: "索引",
		},
	}
	oldDB := DB
	t.Cleanup(func() {
		if DB != nil && DB != oldDB {
			_ = DB.Close()
		}
		DB = oldDB
	})
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid-retry-relation.db")
			legacy, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatalf("open legacy database: %v", err)
			}
			if _, err := legacy.Exec(`
				CREATE TABLE player_command_outbox (
					id INTEGER PRIMARY KEY,
					status TEXT NOT NULL DEFAULT 'pending',
					retry_of_id INTEGER
				);
			`); err != nil {
				_ = legacy.Close()
				t.Fatalf("create legacy outbox: %v", err)
			}
			if _, err := legacy.Exec(test.seed); err != nil {
				_ = legacy.Close()
				t.Fatalf("seed retry relation: %v", err)
			}
			if err := legacy.Close(); err != nil {
				t.Fatalf("close legacy database: %v", err)
			}
			if err := Init(path); err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("retry relation migration error=%v, want text %q", err, test.wantError)
			}
			if DB != nil {
				t.Fatalf("failed retry relation migration left global DB open")
			}
			check, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatalf("reopen retry relation database: %v", err)
			}
			defer check.Close()
			var columnCount, indexCount int
			if err := check.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('player_command_outbox') WHERE lower(name) = 'command'`).Scan(&columnCount); err != nil {
				t.Fatalf("inspect rolled-back command column: %v", err)
			}
			if columnCount != 0 {
				t.Fatalf("rejected retry relation migration left ALTER columns behind")
			}
			if err := check.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_player_command_outbox_retry_parent'`).Scan(&indexCount); err != nil {
				t.Fatalf("inspect rolled-back retry index: %v", err)
			}
			if indexCount != 0 {
				t.Fatalf("rejected retry relation migration left unique index behind")
			}
		})
	}
}
