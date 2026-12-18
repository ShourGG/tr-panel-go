package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
)

// newRoomStartFixture prepares a stopped room of the given server type whose
// START reaches the process boundary (see installTModLoaderLaunchCapture),
// with an installed fixture server, an isolated shared-world directory and no
// pre-seeded generated configs.
func newRoomStartFixture(t *testing.T, serverType string, configure func(*models.Room)) *roomDeletionAPIFixture {
	t.Helper()
	fixture := newRoomDeletionAPIFixture(t, serverType)
	isolateRoomGameServers(t)
	switch serverType {
	case "vanilla":
		writeRoomVanillaCore(t)
	case "tshock":
		writeRoomTShockCore(t, "6.2.1", true)
		// Room starts validate every enabled plugin, including TShockAPI.dll.
		writeRoomGameFixtureFile(t, "tshock/ServerPlugins/TShockAPI.dll", "MZ NETCoreApp,Version=v9.0")
	case "tmodloader":
		writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", "tModLoader core")
	default:
		t.Fatalf("unsupported fixture server type %q", serverType)
	}
	oldSharedWorldsDir := config.SharedWorldsDir
	config.SharedWorldsDir = filepath.Join(config.DataDir, "shared-worlds")
	t.Cleanup(func() { config.SharedWorldsDir = oldSharedWorldsDir })
	for _, path := range generatedRoomConfigPaths(fixture.room.ID) {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove pre-seeded config %s: %v", path, err)
		}
	}

	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load fixture room: room=%#v err=%v", room, err)
	}
	configure(room)
	if err := fixture.store.Update(room); err != nil {
		t.Fatalf("update fixture room: %v", err)
	}
	fixture.room = room
	return fixture
}

// setFixtureRoomWorldSource persists the creation-time world source, which
// the regular Update path intentionally never changes.
func setFixtureRoomWorldSource(t *testing.T, fixture *roomDeletionAPIFixture, source string) {
	t.Helper()
	if _, err := db.DB.Exec(`UPDATE rooms SET world_source = ? WHERE id = ?`, source, fixture.room.ID); err != nil {
		t.Fatalf("set world_source: %v", err)
	}
	fixture.room.WorldSource = source
}

func (fixture *roomDeletionAPIFixture) start() *httptest.ResponseRecorder {
	return fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/start", fixture.room.ID))
}

func startRoomToLaunch(t *testing.T, fixture *roomDeletionAPIFixture, capture *tModLoaderLaunchCapture) {
	t.Helper()
	response := fixture.start()
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), errTModLoaderLaunchCaptured.Error()) {
		t.Fatalf("START did not reach the process boundary: status=%d body=%s", response.Code, response.Body.String())
	}
	if capture.calls != 1 {
		t.Fatalf("launch capture calls=%d, want 1", capture.calls)
	}
}

// readRoomServerConfig parses a generated Terraria "key=value" config.
func readRoomServerConfig(t *testing.T, path string) map[string]string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated config %s: %v", path, err)
	}
	values := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("generated config line without key: %q in %s", line, path)
		}
		values[key] = value
	}
	return values
}

func roomVanillaConfigPath(roomID int) string {
	return generatedRoomConfigPaths(roomID)[0]
}

func roomTShockConfigPath(roomID int) string {
	return generatedRoomConfigPaths(roomID)[1]
}

func launchArgValue(args []string, flag string) (string, int) {
	value, count := "", 0
	for index, arg := range args {
		if arg == flag {
			count++
			if index+1 < len(args) {
				value = args[index+1]
			}
		}
	}
	return value, count
}
