package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"terraria-panel/models"
)

// TShock 5.2.4 and 6.2.1 (TShockAPI HandleCommandLine) accept exactly these
// -worldevil values and abort startup on anything else.
var tshockWorldEvilValues = map[string]bool{"random": true, "corrupt": true, "crimson": true}

func TestRoomEvilValueOnlyEmitsTShockAcceptedValues(t *testing.T) {
	for raw, want := range map[string]string{
		"":           "random",
		"random":     "random",
		"corruption": "corrupt",
		"corrupt":    "corrupt",
		"Crimson":    "crimson",
		"unknown":    "random",
	} {
		got := roomEvilValue(raw)
		if got != want || !tshockWorldEvilValues[got] {
			t.Fatalf("roomEvilValue(%q) = %q, want %q (accepted by TShock)", raw, got, want)
		}
	}
}

func TestStartVanillaNewWorldDoesNotWriteIgnoredWorldEvil(t *testing.T) {
	fixture := newRoomStartFixture(t, "vanilla", func(room *models.Room) {
		room.WorldSize = "large"
		room.Difficulty = "expert"
		room.EvilType = "crimson"
	})
	capture := installTModLoaderLaunchCapture(t)

	startRoomToLaunch(t, fixture, capture)
	configPath := roomVanillaConfigPath(fixture.room.ID)
	if len(capture.args) != 2 || capture.args[0] != "-config" || capture.args[1] != configPath {
		t.Fatalf("vanilla launch args = %#v, want only -config %s", capture.args, configPath)
	}
	values := readRoomServerConfig(t, configPath)
	// The dedicated server's LoadDedConfig has no worldevil key; writing one
	// pretends a choice that is silently ignored.
	if value, ok := values["worldevil"]; ok {
		t.Fatalf("vanilla config still writes worldevil=%q: %#v", value, values)
	}
	if values["autocreate"] != "3" || values["difficulty"] != "1" || values["password"] != "fixture-password" {
		t.Fatalf("vanilla config lost world creation values: %#v", values)
	}
}

func TestStartTShockNewWorldPassesWorldEvilLaunchOption(t *testing.T) {
	for _, tc := range []struct {
		evilType string
		want     string
	}{
		{evilType: "random", want: "random"},
		{evilType: "", want: "random"},
		{evilType: "corruption", want: "corrupt"},
		{evilType: "crimson", want: "crimson"},
	} {
		t.Run("evil="+tc.evilType, func(t *testing.T) {
			fixture := newRoomStartFixture(t, "tshock", func(room *models.Room) {
				room.EvilType = tc.evilType
				room.Difficulty = "master"
			})
			capture := installTModLoaderLaunchCapture(t)

			startRoomToLaunch(t, fixture, capture)
			if value, count := launchArgValue(capture.args, "-worldevil"); count != 1 || value != tc.want {
				t.Fatalf("TShock -worldevil = %q (count %d), want %q once; args=%#v", value, count, tc.want, capture.args)
			}
			if value, count := launchArgValue(capture.args, "-difficulty"); count != 1 || value != "2" {
				t.Fatalf("TShock -difficulty = %q (count %d), want 2 once; args=%#v", value, count, capture.args)
			}
			values := readRoomServerConfig(t, roomTShockConfigPath(fixture.room.ID))
			if value, ok := values["worldevil"]; ok {
				t.Fatalf("TShock config still writes the ignored worldevil=%q: %#v", value, values)
			}
		})
	}
}

func TestStartTShockExistingWorldOmitsWorldCreationOptions(t *testing.T) {
	fixture := newRoomStartFixture(t, "tshock", func(room *models.Room) {
		room.EvilType = "crimson"
	})
	if err := os.WriteFile(filepath.Join(fixture.roomDir, fixture.room.WorldFile), []byte("existing world"), 0644); err != nil {
		t.Fatalf("write existing world: %v", err)
	}
	capture := installTModLoaderLaunchCapture(t)

	startRoomToLaunch(t, fixture, capture)
	for _, flag := range []string{"-worldevil", "-difficulty", "-seed"} {
		if _, count := launchArgValue(capture.args, flag); count != 0 {
			t.Fatalf("existing-world TShock launch still passes %s: %#v", flag, capture.args)
		}
	}
	if values := readRoomServerConfig(t, roomTShockConfigPath(fixture.room.ID)); values["autocreate"] != "0" {
		t.Fatalf("existing-world TShock config autocreate=%q, want 0", values["autocreate"])
	}
}

func TestCreateRoomDefaultsEvilTypeToRandom(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	writeRoomTShockCore(t, "6.2.1", true)

	response := requestRoomInstallContract(roomInstallContractRouter(), http.MethodPost, "/rooms",
		`{"name":"default evil","serverType":"tshock","worldFile":"default-evil","port":7777,"maxPlayers":8}`)
	if response.Code != http.StatusOK {
		t.Fatalf("create room status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Data models.Room `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	stored, err := roomStorage.GetByID(payload.Data.ID)
	if err != nil || stored == nil {
		t.Fatalf("load created room: room=%#v err=%v", stored, err)
	}
	if stored.EvilType != "random" {
		t.Fatalf("room created without evilType stored %q, want random", stored.EvilType)
	}
}

func TestStartVanillaAndTShockConfigsStayOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not enforced on Windows")
	}
	for _, tc := range []struct {
		serverType string
		configPath func(int) string
	}{
		{serverType: "vanilla", configPath: roomVanillaConfigPath},
		{serverType: "tshock", configPath: roomTShockConfigPath},
	} {
		for _, preexisting := range []bool{false, true} {
			name := tc.serverType + "/fresh"
			if preexisting {
				name = tc.serverType + "/widened"
			}
			t.Run(name, func(t *testing.T) {
				fixture := newRoomStartFixture(t, tc.serverType, func(*models.Room) {})
				configPath := tc.configPath(fixture.room.ID)
				if preexisting {
					// A file-manager save or upload republishes the room-owned
					// config as 0644; os.WriteFile alone would keep that mode.
					if err := os.WriteFile(configPath, []byte("# stale\n"), 0644); err != nil {
						t.Fatalf("seed world-readable config: %v", err)
					}
					if err := os.Chmod(configPath, 0644); err != nil {
						t.Fatalf("widen seeded config: %v", err)
					}
				}
				capture := installTModLoaderLaunchCapture(t)

				startRoomToLaunch(t, fixture, capture)
				if values := readRoomServerConfig(t, configPath); values["password"] != "fixture-password" {
					t.Fatalf("generated config password=%q, want the room password", values["password"])
				}
				info, err := os.Stat(configPath)
				if err != nil {
					t.Fatalf("stat generated config: %v", err)
				}
				if perm := info.Mode().Perm(); perm != 0600 {
					t.Fatalf("generated %s config mode=%#o, want 0600", tc.serverType, perm)
				}
			})
		}
	}
}
