package config

import (
	"os"
	"path/filepath"
	"testing"
)

// tr.sh stores STEAM_API_KEY in $INSTALL_DIR/.env instead of the systemd unit
// and relies on WorkingDirectory=$INSTALL_DIR: Load must read .env from the
// current directory and must never override a variable that already exists in
// the process environment (systemd Environment= and drop-ins take precedence).
func TestLoadReadsSteamAPIKeyFromWorkingDirectoryDotEnv(t *testing.T) {
	// Fake values only, never real secrets: the documented fake key, and a
	// marker that is deliberately not key-shaped (Load does not validate the
	// format).
	const dotEnvKey = "0123456789ABCDEF0123456789ABCDEF"
	const processKey = "process-env-fake-key"

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("STEAM_API_KEY="+dotEnvKey+"\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Chdir(dir)

	t.Run("loads .env from the working directory", func(t *testing.T) {
		// t.Setenv restores the original value after the subtest, including
		// the value godotenv sets below.
		t.Setenv("STEAM_API_KEY", "")
		if err := os.Unsetenv("STEAM_API_KEY"); err != nil {
			t.Fatalf("unset STEAM_API_KEY: %v", err)
		}
		if got := Load().SteamAPIKey; got != dotEnvKey {
			t.Fatalf("SteamAPIKey = %q, want the value from .env", got)
		}
	})

	t.Run("process environment takes precedence over .env", func(t *testing.T) {
		t.Setenv("STEAM_API_KEY", processKey)
		if got := Load().SteamAPIKey; got != processKey {
			t.Fatalf("SteamAPIKey = %q, want the process environment value", got)
		}
	})

	t.Run("an empty process value still shadows .env", func(t *testing.T) {
		// This is why tr.sh also removes Environment="STEAM_API_KEY=" lines.
		t.Setenv("STEAM_API_KEY", "")
		if got := Load().SteamAPIKey; got != "" {
			t.Fatalf("SteamAPIKey = %q, want empty (an existing variable is never overridden)", got)
		}
	})
}
