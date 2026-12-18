package config

import (
	"os"
	"path/filepath"
	"testing"
)

// tr.sh menu [14] tells the user when a saved or cleared STEAM_API_KEY takes
// effect if the panel is not restarted (running_panel_steam_api_key_state).
// Those messages rely on this behaviour of a running panel: every Load re-reads
// .env but only adds variables the process does not have yet. A key written to
// .env while the process has no STEAM_API_KEY is picked up by the next Load (the
// next online search) without a restart; once the variable exists, even with an
// empty value, replacing or removing it in .env has no effect until a restart.
// If this changes, update the tr.sh messages and tools/test-tr-steam-api-key.sh.
func TestLoadPicksUpNewDotEnvKeyButNeverReplacesALoadedOne(t *testing.T) {
	// Fake values only: the documented fake key and non-key-shaped markers.
	const firstKey = "0123456789ABCDEF0123456789ABCDEF"
	const secondKey = "replaced-fake-key"

	dir := t.TempDir()
	dotEnv := filepath.Join(dir, ".env")
	writeDotEnv := func(t *testing.T, content string) {
		t.Helper()
		if err := os.WriteFile(dotEnv, []byte(content), 0o600); err != nil {
			t.Fatalf("write .env: %v", err)
		}
	}
	t.Chdir(dir)
	// t.Setenv restores the original environment after the test, including the
	// values godotenv sets below; unset so the process starts without the key.
	t.Setenv("STEAM_API_KEY", "")
	if err := os.Unsetenv("STEAM_API_KEY"); err != nil {
		t.Fatalf("unset STEAM_API_KEY: %v", err)
	}

	writeDotEnv(t, "OTHER_SETTING=1\n")
	if got := Load().SteamAPIKey; got != "" {
		t.Fatalf("startup without a key: SteamAPIKey = %q, want empty", got)
	}

	writeDotEnv(t, "OTHER_SETTING=1\nSTEAM_API_KEY="+firstKey+"\n")
	if got := Load().SteamAPIKey; got != firstKey {
		t.Fatalf("first key written while running: SteamAPIKey = %q, want it without a restart", got)
	}

	writeDotEnv(t, "OTHER_SETTING=1\nSTEAM_API_KEY="+secondKey+"\n")
	if got := Load().SteamAPIKey; got != firstKey {
		t.Fatalf("replaced key while running: SteamAPIKey = %q, want the key read first until a restart", got)
	}

	writeDotEnv(t, "OTHER_SETTING=1\n")
	if got := Load().SteamAPIKey; got != firstKey {
		t.Fatalf("cleared key while running: SteamAPIKey = %q, want the key read first until a restart", got)
	}

	t.Run("an empty value read from .env also blocks a later key", func(t *testing.T) {
		t.Setenv("STEAM_API_KEY", "")
		if err := os.Unsetenv("STEAM_API_KEY"); err != nil {
			t.Fatalf("unset STEAM_API_KEY: %v", err)
		}
		writeDotEnv(t, "STEAM_API_KEY=\n")
		if got := Load().SteamAPIKey; got != "" {
			t.Fatalf("empty .env value: SteamAPIKey = %q, want empty", got)
		}
		writeDotEnv(t, "STEAM_API_KEY="+firstKey+"\n")
		if got := Load().SteamAPIKey; got != "" {
			t.Fatalf("key written after an empty value was read: SteamAPIKey = %q, want empty until a restart", got)
		}
	})
}
