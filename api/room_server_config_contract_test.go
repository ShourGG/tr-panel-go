package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/models"
)

// Terraria's LoadDedConfig ends a line at CR, LF or CRLF, so a stored room
// value with a line break would append its own keys to the generated vanilla
// or TShock config. START must refuse such a room before anything is written
// or launched, exactly like the tModLoader path.
func TestStartVanillaAndTShockRejectConfigLineInjection(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		for _, tc := range []struct {
			name      string
			configure func(*models.Room)
			wantField string
		}{
			{name: "seed LF", configure: func(room *models.Room) { room.Seed = "seed\nport=1" }, wantField: "世界种子"},
			{name: "seed CR", configure: func(room *models.Room) { room.Seed = "seed\rworld=/tmp/other.wld" }, wantField: "世界种子"},
			{name: "password CRLF", configure: func(room *models.Room) { room.Password = "secret\r\nautocreate=3" }, wantField: "房间密码"},
		} {
			t.Run(serverType+"/"+tc.name, func(t *testing.T) {
				fixture := newRoomStartFixture(t, serverType, tc.configure)
				capture := installTModLoaderLaunchCapture(t)

				response := fixture.start()
				body := response.Body.String()
				if response.Code != http.StatusBadRequest || !strings.Contains(body, "房间配置无效") || !strings.Contains(body, tc.wantField+"不能包含换行符") {
					t.Fatalf("START with injected %s status=%d body=%s, want 400 房间配置无效 naming %s", tc.name, response.Code, body, tc.wantField)
				}
				if capture.calls != 0 {
					t.Fatalf("START launched %s despite an injected config value: calls=%d", serverType, capture.calls)
				}
				for _, path := range generatedRoomConfigPaths(fixture.room.ID) {
					if _, err := os.Stat(path); !os.IsNotExist(err) {
						t.Fatalf("rejected START left a generated config %s: stat err=%v", path, err)
					}
				}
				if serverType == "tshock" {
					// The config is rendered before the room's private TShock copy
					// is initialized, so a rejected start has no side effects there.
					if _, err := os.Stat(filepath.Join(fixture.roomDir, "tshock")); !os.IsNotExist(err) {
						t.Fatalf("rejected TShock START initialized the room TShock directory: stat err=%v", err)
					}
				}
				room, err := fixture.store.GetByID(fixture.room.ID)
				if err != nil || room == nil || room.Status != "stopped" || room.PID != 0 {
					t.Fatalf("rejected START changed room runtime state: room=%#v err=%v", room, err)
				}
			})
		}
	}
}

// The vanilla server and TShock (OTAPI) decode password= through
// Main.ConvertFromSafeArgument (Uri.UnescapeDataString), so a literal '%'
// must be written as %25 for the password players type to match.
func TestStartVanillaAndTShockEscapePasswordPercent(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		t.Run(serverType, func(t *testing.T) {
			fixture := newRoomStartFixture(t, serverType, func(room *models.Room) {
				room.Password = "100%41 p@ss"
			})
			capture := installTModLoaderLaunchCapture(t)

			startRoomToLaunch(t, fixture, capture)
			configPath := roomVanillaConfigPath(fixture.room.ID)
			if serverType == "tshock" {
				configPath = roomTShockConfigPath(fixture.room.ID)
			}
			if values := readRoomServerConfig(t, configPath); values["password"] != "100%2541 p@ss" {
				t.Fatalf("%s config password=%q, want the percent-escaped value 100%%2541 p@ss", serverType, values["password"])
			}
		})
	}
}

// The builders replaced hand-written fmt.Sprintf templates; the rendered
// files keep the same keys in the same order.
func TestBuildVanillaAndTShockServerConfigKeepLayout(t *testing.T) {
	room := &models.Room{ID: 7, Port: 7777, MaxPlayers: 16, Password: "pw", WorldFile: "My World.wld", WorldSize: "large", Difficulty: "expert", Seed: " 05162020 "}

	vanilla, err := buildVanillaServerConfig(room, "/data/rooms/room-7/My World.wld", "/data/rooms/room-7", false)
	if err != nil {
		t.Fatalf("build vanilla config: %v", err)
	}
	wantVanilla := "maxplayers=16\nworld=/data/rooms/room-7/My World.wld\nworldpath=/data/rooms/room-7/\nport=7777\npassword=pw\n" +
		"worldname=My World\nautocreate=3\ndifficulty=1\nworldrollbackstokeep=10\nlanguage=zh-Hans\nseed=05162020\n"
	if vanilla != wantVanilla {
		t.Fatalf("vanilla config =\n%q\nwant\n%q", vanilla, wantVanilla)
	}

	tshock, err := buildTShockServerConfig(room, "/data/rooms/room-7/My World.wld", "/data/rooms/room-7", "/data/rooms/room-7/tshock", true)
	if err != nil {
		t.Fatalf("build TShock config: %v", err)
	}
	wantTShock := "# TShock Server Configuration - Room 7\nconfig=/data/rooms/room-7/tshock/\nworld=/data/rooms/room-7/My World.wld\n" +
		"worldpath=/data/rooms/room-7/\nport=7777\nmaxplayers=16\npassword=pw\nworldname=My World\nautocreate=0\ndifficulty=1\n" +
		"language=zh-Hans\nupnp=0\npriority=1\nmotd=/data/rooms/room-7/tshock/motd.txt\nseed=05162020\n"
	if tshock != wantTShock {
		t.Fatalf("TShock config =\n%q\nwant\n%q", tshock, wantTShock)
	}

	for _, worldFile := range []string{"a\nport=1.wld", "a\r.wld"} {
		bad := *room
		bad.WorldFile = worldFile
		worldPath := fmt.Sprintf("/data/rooms/room-7/%s", worldFile)
		if _, err := buildVanillaServerConfig(&bad, worldPath, "/data/rooms/room-7", false); err == nil || !strings.Contains(err.Error(), "不能包含换行符") {
			t.Fatalf("vanilla world file %q was not rejected: err=%v", worldFile, err)
		}
		if _, err := buildTShockServerConfig(&bad, worldPath, "/data/rooms/room-7", "/data/rooms/room-7/tshock", false); err == nil || !strings.Contains(err.Error(), "不能包含换行符") {
			t.Fatalf("TShock world file %q was not rejected: err=%v", worldFile, err)
		}
	}
}
