package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/utils"
)

// errTModLoaderLaunchCaptured stops StartRoom right at the process boundary.
// Every pre-launch step (world pairing, mod directory, config generation) has
// run by then, so the captured arguments and the generated file are exactly
// what a real tModLoader server would receive.
var errTModLoaderLaunchCaptured = errors.New("tModLoader launch captured by contract test")

const tModLoaderConfigContractWorld = "tml-config-contract"

type tModLoaderLaunchCapture struct {
	calls   int
	command string
	args    []string
}

func installTModLoaderLaunchCapture(t *testing.T) *tModLoaderLaunchCapture {
	t.Helper()
	capture := &tModLoaderLaunchCapture{}
	oldStart := startRoomProcess
	startRoomProcess = func(_ int, command string, args []string, _ string, _ map[string]string, _ io.Writer, _ string) (*utils.Process, error) {
		capture.calls++
		capture.command = command
		capture.args = append([]string(nil), args...)
		return nil, errTModLoaderLaunchCaptured
	}
	t.Cleanup(func() { startRoomProcess = oldStart })
	return capture
}

func newTModLoaderConfigFixture(t *testing.T, configure func(*models.Room)) *roomDeletionAPIFixture {
	t.Helper()
	fixture := newRoomDeletionAPIFixture(t, "tmodloader")
	isolateRoomGameServers(t)
	writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", "tModLoader core")
	oldSharedWorldsDir := config.SharedWorldsDir
	config.SharedWorldsDir = filepath.Join(config.DataDir, "shared-worlds")
	t.Cleanup(func() { config.SharedWorldsDir = oldSharedWorldsDir })
	// The shared deletion fixture pre-seeds every generated config; start from
	// a clean slate so each test observes only what StartRoom generates.
	if err := os.Remove(tModLoaderRoomConfigPath(fixture.room.ID)); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove pre-seeded tModLoader config: %v", err)
	}

	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load fixture room: room=%#v err=%v", room, err)
	}
	room.WorldFile = tModLoaderConfigContractWorld + ".twld"
	configure(room)
	if err := fixture.store.Update(room); err != nil {
		t.Fatalf("update fixture room: %v", err)
	}
	fixture.room = room
	return fixture
}

func (fixture *roomDeletionAPIFixture) tModLoaderWorldPath() string {
	return filepath.Join(fixture.roomDir, "Worlds", tModLoaderConfigContractWorld+".wld")
}

func startTModLoaderConfigFixture(t *testing.T, fixture *roomDeletionAPIFixture, capture *tModLoaderLaunchCapture) map[string]string {
	t.Helper()
	response := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/start", fixture.room.ID))
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), errTModLoaderLaunchCaptured.Error()) {
		t.Fatalf("START did not reach the process boundary: status=%d body=%s", response.Code, response.Body.String())
	}
	if capture.calls != 1 || capture.command != "dotnet" {
		t.Fatalf("launch capture calls=%d command=%q, want one dotnet launch", capture.calls, capture.command)
	}

	configPath := tModLoaderRoomConfigPath(fixture.room.ID)
	assertTModLoaderLaunchArgs(t, capture.args, configPath, fixture.roomDir)
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read generated tModLoader config: %v", err)
	}
	return parseTModLoaderServerConfig(t, string(content))
}

func assertTModLoaderLaunchArgs(t *testing.T, args []string, configPath string, roomDir string) {
	t.Helper()
	if len(args) < 2 || args[0] != filepath.Join(config.ServersDir, "tModLoader", "tModLoader.dll") || args[1] != "-server" {
		t.Fatalf("launch args do not start with the tModLoader dll and -server: %#v", args)
	}
	wantValues := map[string]string{
		"-config":           configPath,
		"-modpath":          filepath.Join(roomDir, "Mods"),
		"-tmlsavedirectory": roomDir,
	}
	seen := map[string]int{}
	for index, arg := range args {
		seen[arg]++
		if want, ok := wantValues[arg]; ok {
			if index+1 >= len(args) || args[index+1] != want {
				t.Fatalf("launch arg %s value mismatch in %#v, want %q", arg, args, want)
			}
		}
	}
	for _, flag := range []string{"-config", "-modpath", "-tmlsavedirectory", "-nosteam"} {
		if seen[flag] != 1 {
			t.Fatalf("launch arg %s appears %d times in %#v, want exactly once", flag, seen[flag], args)
		}
	}
	// -difficulty/-worldevil are not tModLoader launch parameters, and the
	// remaining flags would be overridden by (or override) the -config file.
	for _, flag := range []string{"-difficulty", "-worldevil", "-seed", "-world", "-autocreate", "-worldname", "-port", "-maxplayers", "-password"} {
		if seen[flag] != 0 {
			t.Fatalf("launch args still contain %s: %#v", flag, args)
		}
	}
}

func parseTModLoaderServerConfig(t *testing.T, content string) map[string]string {
	t.Helper()
	if strings.Contains(content, "\r") {
		t.Fatalf("generated config contains a carriage return: %q", content)
	}
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(content, "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("generated config line without key: %q in %q", line, content)
		}
		// On tModLoader 1.4.4 a world= line replaces Main.ActiveWorldFileData,
		// discarding any difficulty= applied before it, so world= must be the
		// first key in every generated config.
		if len(values) == 0 && key != "world" {
			t.Fatalf("generated config starts with key %q, want world= before all other keys: %q", key, content)
		}
		if _, duplicate := values[key]; duplicate {
			t.Fatalf("generated config repeats key %q: %q", key, content)
		}
		values[key] = value
	}
	return values
}

func assertTModLoaderConfigValues(t *testing.T, got map[string]string, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("generated config keys = %#v, want %#v", got, want)
	}
	for key, wantValue := range want {
		if gotValue, ok := got[key]; !ok || gotValue != wantValue {
			t.Fatalf("generated config %s = %q (present=%v), want %q; config=%#v", key, gotValue, ok, wantValue, got)
		}
	}
}

func TestStartTModLoaderNewLargeMasterWorldUsesConfigFile(t *testing.T) {
	fixture := newTModLoaderConfigFixture(t, func(room *models.Room) {
		room.WorldSize = "large"
		room.Difficulty = "master"
		room.EvilType = "crimson"
		room.Seed = " 05162020 "
	})
	capture := installTModLoaderLaunchCapture(t)

	values := startTModLoaderConfigFixture(t, fixture, capture)
	assertTModLoaderConfigValues(t, values, map[string]string{
		"world":      fixture.tModLoaderWorldPath(),
		"port":       "19876",
		"maxplayers": "8",
		"password":   "fixture-password",
		"autocreate": "3",
		"worldname":  tModLoaderConfigContractWorld,
		"difficulty": "2",
		"seed":       "05162020",
	})
}

func TestStartTModLoaderNewSmallJourneyWorldUsesConfigFile(t *testing.T) {
	fixture := newTModLoaderConfigFixture(t, func(room *models.Room) {
		room.WorldSize = "small"
		room.Difficulty = "journey"
		room.EvilType = "corruption"
		room.Seed = ""
		room.Password = ""
	})
	capture := installTModLoaderLaunchCapture(t)

	values := startTModLoaderConfigFixture(t, fixture, capture)
	assertTModLoaderConfigValues(t, values, map[string]string{
		"world":      fixture.tModLoaderWorldPath(),
		"port":       "19876",
		"maxplayers": "8",
		"autocreate": "1",
		"worldname":  tModLoaderConfigContractWorld,
		"difficulty": "3",
		"seed":       "",
	})
}

func TestStartTModLoaderExistingWorldNeverAutocreates(t *testing.T) {
	fixture := newTModLoaderConfigFixture(t, func(room *models.Room) {
		room.WorldSize = "large"
		room.Difficulty = "master"
		room.Seed = "must-not-regenerate"
	})
	worldPath := fixture.tModLoaderWorldPath()
	if err := os.MkdirAll(filepath.Dir(worldPath), 0755); err != nil {
		t.Fatalf("create Worlds directory: %v", err)
	}
	if err := os.WriteFile(worldPath, []byte("existing world"), 0644); err != nil {
		t.Fatalf("write existing world: %v", err)
	}
	capture := installTModLoaderLaunchCapture(t)

	values := startTModLoaderConfigFixture(t, fixture, capture)
	// The world header supplies name and game mode on load, so only the load
	// target and autocreate=0 are written for an existing world.
	assertTModLoaderConfigValues(t, values, map[string]string{
		"world":      worldPath,
		"port":       "19876",
		"maxplayers": "8",
		"password":   "fixture-password",
		"autocreate": "0",
	})
	if content, err := os.ReadFile(worldPath); err != nil || string(content) != "existing world" {
		t.Fatalf("existing world changed: content=%q err=%v", content, err)
	}
}

func TestStartTModLoaderConfigStaysOwnerOnlyAfterWiderMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not enforced on Windows")
	}
	fixture := newTModLoaderConfigFixture(t, func(*models.Room) {})
	configPath := tModLoaderRoomConfigPath(fixture.room.ID)
	// A file-manager save or upload republishes this room-owned path as 0644;
	// os.WriteFile alone would keep that mode and expose the room password.
	if err := os.WriteFile(configPath, []byte("# stale\n"), 0644); err != nil {
		t.Fatalf("seed world-readable tModLoader config: %v", err)
	}
	if err := os.Chmod(configPath, 0644); err != nil {
		t.Fatalf("widen seeded tModLoader config: %v", err)
	}
	capture := installTModLoaderLaunchCapture(t)

	values := startTModLoaderConfigFixture(t, fixture, capture)
	if values["password"] != "fixture-password" {
		t.Fatalf("generated config password=%q, want the room password; config=%#v", values["password"], values)
	}
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat generated tModLoader config: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("generated tModLoader config mode=%#o, want 0600", perm)
	}
}

func TestStartTModLoaderRejectsConfigLineInjection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*models.Room)
		wantField string
	}{
		{name: "seed LF", configure: func(room *models.Room) { room.Seed = "seed\nport=1" }, wantField: "世界种子"},
		{name: "seed CR", configure: func(room *models.Room) { room.Seed = "seed\rworld=/tmp/other.wld" }, wantField: "世界种子"},
		{name: "password CRLF", configure: func(room *models.Room) { room.Password = "secret\r\nautocreate=3" }, wantField: "房间密码"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newTModLoaderConfigFixture(t, tc.configure)
			capture := installTModLoaderLaunchCapture(t)

			response := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/start", fixture.room.ID))
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), tc.wantField) {
				t.Fatalf("START with injected %s status=%d body=%s, want 400 naming the field", tc.name, response.Code, response.Body.String())
			}
			if capture.calls != 0 {
				t.Fatalf("START launched tModLoader despite an injected config value: calls=%d", capture.calls)
			}
			if _, err := os.Stat(tModLoaderRoomConfigPath(fixture.room.ID)); !os.IsNotExist(err) {
				t.Fatalf("rejected START left a generated config: stat err=%v", err)
			}
			room, err := fixture.store.GetByID(fixture.room.ID)
			if err != nil || room == nil || room.Status != "stopped" || room.PID != 0 {
				t.Fatalf("rejected START changed room runtime state: room=%#v err=%v", room, err)
			}
		})
	}
}

func TestBuildTModLoaderServerConfigDifficultyMapping(t *testing.T) {
	for _, tc := range []struct {
		difficulty string
		want       string
	}{
		{difficulty: "", want: "0"},
		{difficulty: "normal", want: "0"},
		{difficulty: "expert", want: "1"},
		{difficulty: "master", want: "2"},
		{difficulty: "journey", want: "3"},
	} {
		t.Run(tc.difficulty, func(t *testing.T) {
			content, err := buildTModLoaderServerConfig(&models.Room{ID: 5, Port: 7777, MaxPlayers: 8, Difficulty: tc.difficulty, EvilType: "crimson"}, "/data/rooms/room-5/Worlds/w.wld", false)
			if err != nil {
				t.Fatalf("build config: %v", err)
			}
			values := parseTModLoaderServerConfig(t, content)
			if values["difficulty"] != tc.want {
				t.Fatalf("difficulty=%q, want %q; config=%q", values["difficulty"], tc.want, content)
			}
			if _, ok := values["worldevil"]; ok {
				t.Fatalf("tModLoader has no worldevil config key, but it was written: %q", content)
			}
		})
	}
}

func TestBuildTModLoaderServerConfigEscapesPasswordAndRejectsLineBreaks(t *testing.T) {
	content, err := buildTModLoaderServerConfig(&models.Room{ID: 6, Port: 7777, MaxPlayers: 8, Password: "100%41 p@ss"}, "/data/rooms/room-6/Worlds/w.wld", true)
	if err != nil {
		t.Fatalf("build config: %v", err)
	}
	// Terraria decodes password= with Uri.UnescapeDataString; %25 restores '%'.
	if values := parseTModLoaderServerConfig(t, content); values["password"] != "100%2541 p@ss" {
		t.Fatalf("password=%q, want percent-escaped value; config=%q", values["password"], content)
	}

	for _, worldPath := range []string{"/data/rooms/room-6/Worlds/a\nport=1.wld", "/data/rooms/room-6/Worlds/a\r.wld"} {
		if _, err := buildTModLoaderServerConfig(&models.Room{ID: 6, Port: 7777, MaxPlayers: 8}, worldPath, false); err == nil || !strings.Contains(err.Error(), "世界文件路径") {
			t.Fatalf("world path %q was not rejected: err=%v", worldPath, err)
		}
	}
}
