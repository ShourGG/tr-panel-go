package services

import (
	"database/sql"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

func TestPluginServerUpdatesRequireExactlyOneRecord(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		rowCount  int
		wantError bool
	}{
		{name: "missing", rowCount: 0, wantError: true},
		{name: "single", rowCount: 1, wantError: false},
		{name: "duplicate", rowCount: 2, wantError: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			database := openPluginServerContractDB(t, testCase.rowCount)
			service := NewPluginServerService(database)

			statusErr := service.UpdatePluginServerStatus("stopped", 0)
			configErr := service.UpdatePluginServerConfig(
				7778, 8, "", "contract-world", 1, 0, "", "random", "Contract", false,
			)
			if testCase.wantError {
				if statusErr == nil || !strings.Contains(statusErr.Error(), "exactly 1") {
					t.Fatalf("status update error=%v, want exact-row-count failure", statusErr)
				}
				if configErr == nil || !strings.Contains(configErr.Error(), "exactly 1") {
					t.Fatalf("config update error=%v, want exact-row-count failure", configErr)
				}
				return
			}
			if statusErr != nil {
				t.Fatalf("single-row status update failed: %v", statusErr)
			}
			if configErr != nil {
				t.Fatalf("single-row config update failed: %v", configErr)
			}
		})
	}
}

func openPluginServerContractDB(t *testing.T, rowCount int) *sql.DB {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite contract database: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	_, err = database.Exec(`
		CREATE TABLE plugin_server (
			id INTEGER,
			name TEXT,
			port INTEGER,
			max_players INTEGER,
			password TEXT,
			world_file TEXT,
			status TEXT,
			pid INTEGER,
			start_time DATETIME,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			world_size INTEGER,
			world_name TEXT,
			difficulty INTEGER,
			seed TEXT,
			world_evil TEXT,
			server_name TEXT
		)`)
	if err != nil {
		t.Fatalf("create plugin_server contract table: %v", err)
	}
	for index := 0; index < rowCount; index++ {
		if _, err := database.Exec(`
			INSERT INTO plugin_server (
				id, name, port, max_players, password, world_file, status, pid,
				world_size, world_name, difficulty, seed, world_evil, server_name
			) VALUES (1, 'Plugin', 7778, 8, '', 'world.wld', 'stopped', 0, 1, 'world', 0, '', 'random', 'Plugin')`); err != nil {
			t.Fatalf("insert plugin_server row %d: %v", index, err)
		}
	}
	return database
}
