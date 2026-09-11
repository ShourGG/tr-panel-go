package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestInitAddsPlayerTShockBanTicketDatabaseIdentityIdempotently(t *testing.T) {
	oldDB := DB
	path := filepath.Join(t.TempDir(), "legacy-tshock-ticket.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open legacy TShock ticket database: %v", err)
	}
	if _, err := legacy.Exec(`
		CREATE TABLE player_tshock_ban_tickets (
			room_id INTEGER NOT NULL,
			player_id INTEGER,
			ticket_number INTEGER NOT NULL,
			identifier TEXT NOT NULL,
			reason TEXT NOT NULL DEFAULT '',
			banning_user TEXT NOT NULL DEFAULT '',
			ban_date INTEGER NOT NULL DEFAULT 0,
			captured_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			resolved_at DATETIME,
			PRIMARY KEY (room_id, ticket_number)
		);
		INSERT INTO player_tshock_ban_tickets (
			room_id, player_id, ticket_number, identifier, reason, banning_user, ban_date
		) VALUES (7, 9, 42, 'ip:127.0.0.1', 'legacy', 'QA', 123);
	`); err != nil {
		_ = legacy.Close()
		t.Fatalf("seed legacy TShock ticket table: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy TShock ticket database: %v", err)
	}
	if err := Init(path); err != nil {
		t.Fatalf("first TShock ticket migration: %v", err)
	}
	firstDB := DB
	if err := Init(path); err != nil {
		t.Fatalf("second TShock ticket migration: %v", err)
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
	var columnCount int
	if err := DB.QueryRow(`
		SELECT COUNT(*) FROM pragma_table_info('player_tshock_ban_tickets')
		WHERE lower(name) = 'database_identity'
	`).Scan(&columnCount); err != nil {
		t.Fatalf("inspect database_identity column: %v", err)
	}
	if columnCount != 1 {
		t.Fatalf("database_identity column count=%d, want 1", columnCount)
	}
	var identity string
	if err := DB.QueryRow(`
		SELECT database_identity FROM player_tshock_ban_tickets
		WHERE room_id = 7 AND ticket_number = 42
	`).Scan(&identity); err != nil {
		t.Fatalf("read migrated legacy ticket: %v", err)
	}
	if identity != "" {
		t.Fatalf("legacy ticket database identity=%q, want conservative empty value", identity)
	}
}
