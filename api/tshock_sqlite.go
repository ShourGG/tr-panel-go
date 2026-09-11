package api

import (
	"database/sql"
	"fmt"
	"strings"
)

const tshockSQLiteBusyTimeoutMS = 5000

// tshockSQLiteDataSourceName keeps the connection-scoped busy timeout in the
// DSN so every physical connection opened by database/sql receives the same
// bounded wait. Do not force journal_mode=WAL while opening a TShock database:
// bootstrap inspection runs before every request, and changing journal mode
// requires an exclusive lock. Under a live TShock write transaction that
// would make an otherwise readable database look uninitialized.
func tshockSQLiteDataSourceName(dbPath string) string {
	if strings.HasPrefix(dbPath, ":") {
		return dbPath
	}
	separator := "?"
	if strings.Contains(dbPath, "?") {
		separator = "&"
	}
	return fmt.Sprintf("%s%s_pragma=busy_timeout(%d)", dbPath, separator, tshockSQLiteBusyTimeoutMS)
}

func openTShockSQLite(dbPath string) (*sql.DB, error) {
	database, err := sql.Open("sqlite", tshockSQLiteDataSourceName(dbPath))
	if err != nil {
		return nil, err
	}
	// A request normally performs several reads, while concurrent requests may
	// each hold a short-lived handle. Bound the per-handle pool so a malformed
	// request cannot fan out unbounded SQLite connections.
	database.SetMaxOpenConns(4)
	database.SetMaxIdleConns(2)
	return database, nil
}
