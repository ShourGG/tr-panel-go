package api

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"terraria-panel/config"
)

// v1.5.4 wrote vanilla and TShock room configs, which contain the room
// password, with mode 0644. A start now rewrites them as 0600, but rooms that
// are not started again after the upgrade must be tightened too.
func TestRestrictRoomServerConfigPermissionsTightensLegacyConfigs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows files have no POSIX permission bits")
	}
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })
	configDir := filepath.Join(config.DataDir, "configs")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, mode os.FileMode) string {
		t.Helper()
		path := filepath.Join(configDir, name)
		if err := os.WriteFile(path, []byte("password=secret\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	legacy := []string{
		write("room-1-config.txt", 0644),
		write("room-1-tshock.properties", 0644),
		write("room-12-tmodloader.txt", 0640),
	}
	already := write("room-2-config.txt", 0600)
	unrelated := write("plugin-server.json", 0644)
	// A symlink with a generated name is not followed: its target is not ours.
	target := filepath.Join(t.TempDir(), "elsewhere.txt")
	if err := os.WriteFile(target, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(configDir, "room-3-config.txt")); err != nil {
		t.Fatal(err)
	}

	tightened, err := RestrictRoomServerConfigPermissions()
	if err != nil || tightened != len(legacy) {
		t.Fatalf("tightened=%d err=%v, want %d", tightened, err, len(legacy))
	}
	mode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	for _, path := range append(legacy, already) {
		if got := mode(path); got != 0600 {
			t.Fatalf("%s mode = %o, want 600", filepath.Base(path), got)
		}
	}
	if got := mode(unrelated); got != 0644 {
		t.Fatalf("unrelated file mode = %o, want it untouched (644)", got)
	}
	if got := mode(target); got != 0644 {
		t.Fatalf("symlink target mode = %o, want it untouched (644)", got)
	}
	if again, err := RestrictRoomServerConfigPermissions(); err != nil || again != 0 {
		t.Fatalf("second run tightened=%d err=%v, want nothing left to do", again, err)
	}
}

func TestRestrictRoomServerConfigPermissionsWithoutConfigDirectory(t *testing.T) {
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })
	if tightened, err := RestrictRoomServerConfigPermissions(); err != nil || tightened != 0 {
		t.Fatalf("tightened=%d err=%v on a fresh install", tightened, err)
	}
}

func TestRoomServerConfigNamesMatchTheGeneratedPaths(t *testing.T) {
	for _, path := range generatedRoomConfigPaths(42) {
		if !matchesRoomServerConfigName(filepath.Base(path)) {
			t.Fatalf("generated config %s is not covered by roomServerConfigPatterns", filepath.Base(path))
		}
	}
	for _, name := range []string{"room-config.txt", "plugin-server.json", "room-1-config.txt.bak"} {
		if matchesRoomServerConfigName(name) {
			t.Fatalf("%s must not be treated as a generated room config", name)
		}
	}
}
