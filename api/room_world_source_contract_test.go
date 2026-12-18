package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"
)

func writeWorldSourceFixtureFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func createWorldSourceFixtureRoom(t *testing.T, serverType string, worldFile string) *models.Room {
	t.Helper()
	room := &models.Room{
		Name: "owner-" + worldFile, ServerType: serverType, WorldFile: worldFile,
		Port: 7700, MaxPlayers: 8, Status: "stopped",
	}
	if err := roomStorage.Create(room); err != nil {
		t.Fatalf("create fixture room: %v", err)
	}
	return room
}

func TestCreateNewWorldRoomRejectsWorldNameAlreadyInUse(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	writeRoomVanillaCore(t)
	writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", "tModLoader core")
	writeRoomTShockCore(t, "6.2.1", true)
	oldSharedWorldsDir := config.SharedWorldsDir
	config.SharedWorldsDir = filepath.Join(config.DataDir, "shared-worlds")
	defer func() { config.SharedWorldsDir = oldSharedWorldsDir }()

	started := createWorldSourceFixtureRoom(t, "vanilla", "Taken.wld")
	writeWorldSourceFixtureFile(t, filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", started.ID), "Taken.wld"), "room world")
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, "Shared.wld"), "shared world")
	// A room that has not generated its world yet still owns the name.
	createWorldSourceFixtureRoom(t, "tshock", "Pending.wld")
	modded := createWorldSourceFixtureRoom(t, "tmodloader", "Modded.twld")
	writeWorldSourceFixtureFile(t, filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", modded.ID), "Worlds", "Modded.twld"), "mod data")
	router := roomInstallContractRouter()
	baseRooms, err := roomStorage.GetAll()
	if err != nil {
		t.Fatalf("list fixture rooms: %v", err)
	}

	for _, tc := range []struct {
		name       string
		serverType string
		worldFile  string
		wantSource string
	}{
		{name: "another room's world file", serverType: "vanilla", worldFile: "Taken", wantSource: fmt.Sprintf("room-%d", started.ID)},
		{name: "case-insensitive match", serverType: "tshock", worldFile: "taken.wld", wantSource: fmt.Sprintf("room-%d", started.ID)},
		{name: "shared world", serverType: "vanilla", worldFile: "Shared", wantSource: "共享世界"},
		{name: "name claimed by a room that has not started", serverType: "vanilla", worldFile: "PENDING", wantSource: "owner-Pending.wld"},
		{name: "tModLoader world", serverType: "tmodloader", worldFile: "Modded", wantSource: fmt.Sprintf("room-%d", modded.ID)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := fmt.Sprintf(`{"name":"new world","serverType":%q,"worldFile":%q,"worldSource":"new","port":7777,"maxPlayers":8}`, tc.serverType, tc.worldFile)
			response := requestRoomInstallContract(router, http.MethodPost, "/rooms", payload)
			var body struct {
				Success *bool  `json:"success"`
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response %q: %v", response.Body.String(), err)
			}
			if response.Code != http.StatusConflict || body.Success == nil || *body.Success || body.Code != "WORLD_NAME_CONFLICT" {
				t.Fatalf("new world %q status=%d body=%s, want 409 WORLD_NAME_CONFLICT", tc.worldFile, response.Code, response.Body.String())
			}
			if !strings.Contains(body.Message, "同名世界") || !strings.Contains(body.Message, tc.wantSource) {
				t.Fatalf("conflict message %q does not explain the clash with %q", body.Message, tc.wantSource)
			}
			if rooms, err := roomStorage.GetAll(); err != nil || len(rooms) != len(baseRooms) {
				t.Fatalf("rejected create changed rooms: %d rows (want %d), err=%v", len(rooms), len(baseRooms), err)
			}
		})
	}

	for _, tc := range []struct {
		name       string
		payload    string
		wantSource string
		wantWorld  string
	}{
		{name: "fresh name", payload: `"worldFile":"Fresh","worldSource":"new"`, wantSource: "new", wantWorld: "Fresh.wld"},
		{name: "using the existing world on purpose", payload: `"worldFile":"Taken.wld","worldSource":"existing"`, wantSource: "existing", wantWorld: "Taken.wld"},
		{name: "legacy client without a source", payload: `"worldFile":"Taken.wld"`, wantSource: "", wantWorld: "Taken.wld"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := requestRoomInstallContract(router, http.MethodPost, "/rooms",
				`{"name":"accepted","serverType":"vanilla","port":7777,"maxPlayers":8,`+tc.payload+`}`)
			if response.Code != http.StatusOK {
				t.Fatalf("create status=%d body=%s", response.Code, response.Body.String())
			}
			var payload struct {
				Data models.Room `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode create response: %v", err)
			}
			stored, err := roomStorage.GetByID(payload.Data.ID)
			if err != nil || stored == nil || stored.WorldSource != tc.wantSource || stored.WorldFile != tc.wantWorld {
				t.Fatalf("stored room=%#v err=%v, want worldSource=%q worldFile=%q", stored, err, tc.wantSource, tc.wantWorld)
			}
		})
	}

	invalid := requestRoomInstallContract(router, http.MethodPost, "/rooms",
		`{"name":"invalid","serverType":"vanilla","worldFile":"Other","worldSource":"copy","port":7777,"maxPlayers":8}`)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid worldSource status=%d body=%s, want 400", invalid.Code, invalid.Body.String())
	}
}

func TestUpdateRoomKeepsCreationWorldSource(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	room := &models.Room{Name: "new", ServerType: "vanilla", WorldFile: "Mine.wld", Port: 7777, MaxPlayers: 8, Status: "stopped", WorldSource: "new"}
	if err := roomStorage.Create(room); err != nil {
		t.Fatalf("create room: %v", err)
	}
	response := requestRoomInstallContract(roomInstallContractRouter(), http.MethodPut, fmt.Sprintf("/rooms/%d", room.ID),
		`{"name":"renamed","worldSource":"existing"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", response.Code, response.Body.String())
	}
	stored, err := roomStorage.GetByID(room.ID)
	if err != nil || stored == nil || stored.Name != "renamed" || stored.WorldSource != "new" {
		t.Fatalf("updated room=%#v err=%v, want the creation-time world source kept", stored, err)
	}
}

// A same-named world can appear after a new-world room was created (another
// room generates it first, a shared world is imported later). Starting the
// room must still generate its own world instead of adopting that file.
func TestStartNewWorldRoomNeverAdoptsSameNamedWorld(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		for _, source := range []string{"new", "existing", ""} {
			t.Run(serverType+"/source="+source, func(t *testing.T) {
				fixture := newRoomStartFixture(t, serverType, func(*models.Room) {})
				setFixtureRoomWorldSource(t, fixture, source)
				otherRoomWorld := filepath.Join(config.DataDir, "rooms", "room-9999", fixture.room.WorldFile)
				writeWorldSourceFixtureFile(t, otherRoomWorld, "another room's world")
				writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, fixture.room.WorldFile), "shared world")
				capture := installTModLoaderLaunchCapture(t)

				startRoomToLaunch(t, fixture, capture)
				ownWorld := filepath.Join(fixture.roomDir, fixture.room.WorldFile)
				configPath := roomVanillaConfigPath(fixture.room.ID)
				if serverType == "tshock" {
					configPath = roomTShockConfigPath(fixture.room.ID)
				}
				autocreate := readRoomServerConfig(t, configPath)["autocreate"]
				content, readErr := os.ReadFile(ownWorld)
				if source == "new" {
					if !os.IsNotExist(readErr) {
						t.Fatalf("new-world room adopted a same-named world: content=%q err=%v", content, readErr)
					}
					if autocreate != "2" {
						t.Fatalf("new-world room autocreate=%q, want 2 (generate a medium world)", autocreate)
					}
					return
				}
				// Existing-world and pre-1.5.5 rooms keep copying the selected world.
				if readErr != nil || string(content) != "another room's world" || autocreate != "0" {
					t.Fatalf("world source %q did not copy the selected world: content=%q err=%v autocreate=%q", source, content, readErr, autocreate)
				}
			})
		}
	}
}

func TestStartNewWorldRoomRestartsWithItsOwnWorld(t *testing.T) {
	fixture := newRoomStartFixture(t, "vanilla", func(*models.Room) {})
	setFixtureRoomWorldSource(t, fixture, "new")
	ownWorld := filepath.Join(fixture.roomDir, fixture.room.WorldFile)
	writeWorldSourceFixtureFile(t, ownWorld, "generated by this room")
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, fixture.room.WorldFile), "shared world")
	capture := installTModLoaderLaunchCapture(t)

	startRoomToLaunch(t, fixture, capture)
	values := readRoomServerConfig(t, roomVanillaConfigPath(fixture.room.ID))
	if values["autocreate"] != "0" || values["world"] != ownWorld {
		t.Fatalf("restart of a new-world room config=%#v, want its own world with autocreate=0", values)
	}
	if content, err := os.ReadFile(ownWorld); err != nil || string(content) != "generated by this room" {
		t.Fatalf("own world changed on restart: content=%q err=%v", content, err)
	}
}

func TestStartNewWorldTModLoaderRoomRestartsWithItsOwnWorld(t *testing.T) {
	fixture := newTModLoaderConfigFixture(t, func(*models.Room) {})
	setFixtureRoomWorldSource(t, fixture, "new")
	writeWorldSourceFixtureFile(t, fixture.tModLoaderWorldPath(), "generated by this room")
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, tModLoaderConfigContractWorld+".wld"), "shared world")
	capture := installTModLoaderLaunchCapture(t)

	values := startTModLoaderConfigFixture(t, fixture, capture)
	if values["autocreate"] != "0" || values["world"] != fixture.tModLoaderWorldPath() {
		t.Fatalf("restart of a new-world tModLoader room config=%#v, want its own world with autocreate=0", values)
	}
	if content, err := os.ReadFile(fixture.tModLoaderWorldPath()); err != nil || string(content) != "generated by this room" {
		t.Fatalf("own tModLoader world changed on restart: content=%q err=%v", content, err)
	}
}

func TestStartNewWorldTModLoaderRoomNeverAdoptsSameNamedWorld(t *testing.T) {
	for _, source := range []string{"new", ""} {
		t.Run("source="+source, func(t *testing.T) {
			fixture := newTModLoaderConfigFixture(t, func(*models.Room) {})
			setFixtureRoomWorldSource(t, fixture, source)
			writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, tModLoaderConfigContractWorld+".wld"), "shared world")
			writeWorldSourceFixtureFile(t, filepath.Join(config.DataDir, "rooms", "room-9999", "Worlds", tModLoaderConfigContractWorld+".wld"), "another room's world")
			capture := installTModLoaderLaunchCapture(t)

			values := startTModLoaderConfigFixture(t, fixture, capture)
			_, statErr := os.Stat(fixture.tModLoaderWorldPath())
			if source == "new" {
				if !os.IsNotExist(statErr) || values["autocreate"] != "2" {
					t.Fatalf("new-world tModLoader room adopted a world: stat err=%v config=%#v", statErr, values)
				}
				return
			}
			if statErr != nil || values["autocreate"] != "0" {
				t.Fatalf("legacy tModLoader room did not copy the world: stat err=%v config=%#v", statErr, values)
			}
		})
	}
}
