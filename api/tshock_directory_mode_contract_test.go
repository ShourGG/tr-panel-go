package api

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// v1.5.5 QA: after a keep-data uninstall servers/tshock was 0700 instead of
// the 0755 the panel creates it with. The staging directory came from
// os.MkdirTemp (0700) and was renamed onto servers/tshock; an install or
// update through the same staging did the same.

type recordedTShockChmod struct {
	path string
	mode os.FileMode
}

// recordTShockStageChmods records every chmod of a staging directory and
// still applies it, or fails it with failWith.
func recordTShockStageChmods(t *testing.T, failWith error) *[]recordedTShockChmod {
	t.Helper()
	var calls []recordedTShockChmod
	previous := chmodStageDirectory
	chmodStageDirectory = func(path string, mode os.FileMode) error {
		calls = append(calls, recordedTShockChmod{path: path, mode: mode})
		if failWith != nil {
			return failWith
		}
		return os.Chmod(path, mode)
	}
	t.Cleanup(func() { chmodStageDirectory = previous })
	return &calls
}

func writeKeptTShockData(t *testing.T, targetDir string) {
	t.Helper()
	writeTShockTree(t, targetDir, map[string]string{
		"config.json":              `{"Settings":{}}`,
		"tshock.sqlite":            "database",
		"Worlds/kept.wld":          "world",
		"ServerPlugins/Custom.dll": "custom plugin",
		"tshock/motd.txt":          "welcome",
	})
	writeTShockTree(t, targetDir, tshockRootProgramFiles)
}

func installTShock6ForModeTest(t *testing.T, targetDir string) error {
	t.Helper()
	archiveFiles := map[string]string{
		"TShock.Server":                     "new host",
		"TShock.version.txt":                "6.2.1",
		"ServerPlugins/TShockAPI.dll":       "new API",
		"ServerPlugins/TShockAPI.deps.json": issue2TShockManifest("6.2.1"),
	}
	return installTShockServerAtomicallyWithHooks("tshock6", "unused", "6.2.1", targetDir, func(string, int) {}, tshockInstallHooks{
		downloadAndExtract: func(_, _, dir string, _ func(string, int)) error {
			writeTShockTree(t, dir, archiveFiles)
			return nil
		},
		finalizePrepared:    tshockContractFinalize,
		validateStaged:      validateTShockStageWithoutRuntime,
		writeVersionMarker:  writeInstalledVersionMarker,
		writeCompleteMarker: writeTShockInstallCompleteMarker,
		replaceDirectory:    replaceTShockInstallationDirectory,
	})
}

// The mode is chosen and applied the same way on every platform; Windows has
// no POSIX modes to check on disk, so the chmod itself is checked.
func TestTShockStagingDirectoriesGetTheServerDirectoryMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prefix string
		run    func(t *testing.T, targetDir string) error
	}{
		{name: "keep-data uninstall", prefix: ".tshock-keep-data-", run: func(_ *testing.T, targetDir string) error {
			return uninstallTShockKeepData(targetDir)
		}},
		{name: "install", prefix: ".tshock-stage-", run: installTShock6ForModeTest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			targetDir := filepath.Join(t.TempDir(), "tshock")
			writeKeptTShockData(t, targetDir)
			calls := recordTShockStageChmods(t, nil)
			if err := tc.run(t, targetDir); err != nil {
				t.Fatal(err)
			}
			if len(*calls) != 1 {
				t.Fatalf("staging chmods = %+v, want one", *calls)
			}
			call := (*calls)[0]
			if filepath.Dir(call.path) != filepath.Dir(targetDir) || !strings.HasPrefix(filepath.Base(call.path), tc.prefix) {
				t.Fatalf("chmod of %q, want the %s* staging directory beside %q", call.path, tc.prefix, targetDir)
			}
			if call.mode != 0755 {
				t.Fatalf("staging directory mode = %o, want 755", call.mode)
			}
			assertTShockFileContent(t, filepath.Join(targetDir, "tshock.sqlite"), "database")
		})
	}
}

// A staging directory whose mode cannot be set is not used: nothing is
// published and the old directory stays as it was.
func TestTShockKeepDataUninstallStopsWhenTheStagingModeCannotBeSet(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "tshock")
	writeKeptTShockData(t, targetDir)
	recordTShockStageChmods(t, errors.New("injected chmod failure"))

	if err := uninstallTShockKeepData(targetDir); err == nil || !strings.Contains(err.Error(), "injected chmod failure") {
		t.Fatalf("keep-data uninstall error = %v, want the chmod failure", err)
	}
	assertTShockFileContent(t, filepath.Join(targetDir, "TShock.Server"), "program")
	assertTShockFileContent(t, filepath.Join(targetDir, "tshock.sqlite"), "database")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "tshock" {
			t.Fatalf("staging directory %s was left behind", entry.Name())
		}
	}
}

func tshockModeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestTShockKeepDataUninstallKeepsTheFreshInstallModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows files have no POSIX permission bits")
	}
	root := t.TempDir()
	targetDir := filepath.Join(root, "tshock")

	// A fresh install: servers/tshock as the panel creates it, then TShock.
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(targetDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := installTShock6ForModeTest(t, targetDir); err != nil {
		t.Fatalf("install: %v", err)
	}
	if got := tshockModeOf(t, targetDir); got != 0755 {
		t.Fatalf("servers/tshock after an install = %o, want 755", got)
	}

	// Data TShock and the plugin server write while running.
	writeKeptTShockData(t, targetDir)
	modes := map[string]os.FileMode{
		"config.json":              0644,
		"tshock.sqlite":            0600,
		"Worlds/kept.wld":          0644,
		"ServerPlugins/Custom.dll": 0644,
		"tshock/motd.txt":          0640,
		"Worlds":                   0755,
		"ServerPlugins":            0755,
		"tshock":                   0755,
	}
	for relativePath, mode := range modes {
		if err := os.Chmod(filepath.Join(targetDir, filepath.FromSlash(relativePath)), mode); err != nil {
			t.Fatal(err)
		}
	}

	if err := uninstallTShockKeepData(targetDir); err != nil {
		t.Fatalf("keep-data uninstall: %v", err)
	}
	if got := tshockModeOf(t, targetDir); got != 0755 {
		t.Fatalf("servers/tshock after a keep-data uninstall = %o, want 755 like a fresh install", got)
	}
	for relativePath, want := range modes {
		if got := tshockModeOf(t, filepath.Join(targetDir, filepath.FromSlash(relativePath))); got != want {
			t.Errorf("kept %s mode = %o, want %o", relativePath, got, want)
		}
	}

	// Installing again over the kept data publishes 0755 too, also over a
	// directory left 0700 by v1.5.5.
	if err := os.Chmod(targetDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := installTShock6ForModeTest(t, targetDir); err != nil {
		t.Fatalf("reinstall over kept data: %v", err)
	}
	if got := tshockModeOf(t, targetDir); got != 0755 {
		t.Fatalf("servers/tshock after reinstalling over kept data = %o, want 755", got)
	}
	if got := tshockModeOf(t, filepath.Join(targetDir, "tshock.sqlite")); got != 0600 {
		t.Fatalf("kept database mode after reinstall = %o, want 600", got)
	}
}
