package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"
)

type roomWorldStartRefusal struct {
	Success   *bool  `json:"success"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	WorldFile string `json:"worldFile"`
}

func requireRoomWorldStartRefusal(t *testing.T, fixture *roomDeletionAPIFixture, capture *tModLoaderLaunchCapture, wantCode string) roomWorldStartRefusal {
	t.Helper()
	response := fixture.start()
	var body roomWorldStartRefusal
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode start response %q: %v", response.Body.String(), err)
	}
	if response.Code != http.StatusConflict || body.Success == nil || *body.Success || body.Code != wantCode ||
		body.WorldFile != fixture.room.WorldFile {
		t.Fatalf("START = %d %s, want 409 %s for %s", response.Code, response.Body.String(), wantCode, fixture.room.WorldFile)
	}
	if capture.calls != 0 {
		t.Fatalf("server launched %d time(s) (%s %v) although the room's world is unavailable", capture.calls, capture.command, capture.args)
	}
	stored, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || stored == nil || stored.Status != "stopped" || stored.PID != 0 {
		t.Fatalf("room after refused start = %#v err=%v, want it still stopped", stored, err)
	}
	return body
}

func roomOwnWorldPath(fixture *roomDeletionAPIFixture) string {
	if fixture.room.ServerType == "tmodloader" {
		return filepath.Join(fixture.roomDir, "Worlds", tModLoaderWorldBase(fixture.room.WorldFile)+".wld")
	}
	return filepath.Join(fixture.roomDir, fixture.room.WorldFile)
}

// A room created with "use an existing world" names a specific world. When
// that world is gone, starting the room used to let the server generate a
// random world under the chosen name; that world then also hid a shared world
// published later under the same name.
func TestStartExistingWorldRoomRefusesToCreateAMissingWorld(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock", "tmodloader"} {
		t.Run(serverType, func(t *testing.T) {
			fixture := newRoomStartFixture(t, serverType, func(*models.Room) {})
			setFixtureRoomWorldSource(t, fixture, roomWorldSourceExisting)
			capture := installTModLoaderLaunchCapture(t)

			body := requireRoomWorldStartRefusal(t, fixture, capture, roomWorldNotFoundCode)
			if !strings.Contains(body.Message, "delete-contract") || !strings.Contains(body.Message, "不会改为生成一个新世界") {
				t.Fatalf("message %q does not name the missing world and the outcome", body.Message)
			}
			if _, err := os.Stat(roomOwnWorldPath(fixture)); !os.IsNotExist(err) {
				t.Fatalf("a world appeared in the room directory: %v", err)
			}
			for _, path := range generatedRoomConfigPaths(fixture.room.ID) {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("server config %s was written for a refused start: %v", path, err)
				}
			}
		})
	}
}

// Rooms created before the world source existed keep the old behaviour: the
// server creates the missing world on first start.
func TestStartLegacyRoomStillCreatesAMissingWorld(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		t.Run(serverType, func(t *testing.T) {
			fixture := newRoomStartFixture(t, serverType, func(*models.Room) {})
			setFixtureRoomWorldSource(t, fixture, "")
			capture := installTModLoaderLaunchCapture(t)

			startRoomToLaunch(t, fixture, capture)
			configPath := roomVanillaConfigPath(fixture.room.ID)
			if serverType == "tshock" {
				configPath = roomTShockConfigPath(fixture.room.ID)
			}
			if autocreate := readRoomServerConfig(t, configPath)["autocreate"]; autocreate != "2" {
				t.Fatalf("legacy room autocreate=%q, want 2", autocreate)
			}
		})
	}
	t.Run("tmodloader", func(t *testing.T) {
		fixture := newTModLoaderConfigFixture(t, func(*models.Room) {})
		setFixtureRoomWorldSource(t, fixture, "")
		capture := installTModLoaderLaunchCapture(t)
		if values := startTModLoaderConfigFixture(t, fixture, capture); values["autocreate"] != "2" {
			t.Fatalf("legacy tModLoader room config=%#v, want autocreate=2", values)
		}
	})
}

// A room may be created for a shared world that is still being generated
// (TestCreateNewWorldRoomRejectsNameOfGeneratingSharedWorld). Starting it
// before the world is published must wait instead of creating, or copying
// from another room, a different world with that name.
func TestStartRoomWaitsForItsSharedWorldToFinishGenerating(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		for _, source := range []string{roomWorldSourceExisting, ""} {
			t.Run(serverType+"/source="+source, func(t *testing.T) {
				fixture := newRoomStartFixture(t, serverType, func(*models.Room) {})
				setFixtureRoomWorldSource(t, fixture, source)
				oldRegistry := worldGenerations
				worldGenerations = newWorldGenerationRegistry()
				t.Cleanup(func() { worldGenerations = oldRegistry })
				// The generation is registered under the case-folded file name.
				job := &worldGenerationJob{
					key:  worldGenerationKey(strings.ToUpper(fixture.room.WorldFile)),
					task: worldGenerationTask{ID: "wg-test", Filename: strings.ToUpper(fixture.room.WorldFile), Status: worldGenerationStatusGenerating},
				}
				worldGenerations.active[job.key] = job
				// Another room's same-named world is not the world being generated.
				writeWorldSourceFixtureFile(t, filepath.Join(config.DataDir, "rooms", "room-9999", fixture.room.WorldFile), "another room's world")
				capture := installTModLoaderLaunchCapture(t)

				body := requireRoomWorldStartRefusal(t, fixture, capture, worldGenerationInProgressCode)
				if !strings.Contains(body.Message, "仍在生成中") {
					t.Fatalf("message %q does not say the world is still being generated", body.Message)
				}
				if _, err := os.Stat(roomOwnWorldPath(fixture)); !os.IsNotExist(err) {
					t.Fatalf("a world was copied into the room while its shared world was generating: %v", err)
				}

				// Once the generation has published the world, the room uses it.
				worldGenerations.discard(job)
				if err := os.Remove(filepath.Join(config.DataDir, "rooms", "room-9999", fixture.room.WorldFile)); err != nil {
					t.Fatalf("remove the other room's world: %v", err)
				}
				writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, fixture.room.WorldFile), "generated shared world")
				startRoomToLaunch(t, fixture, capture)
				if content, err := os.ReadFile(roomOwnWorldPath(fixture)); err != nil || string(content) != "generated shared world" {
					t.Fatalf("room world after publication = %q, %v; want the generated shared world", content, err)
				}
			})
		}
	}
}

// A room that gained a world with the generated name while the generation ran
// would hide the shared world (room worlds are listed and copied first), so
// the generated world must not be published under that name.
func TestCreateSharedWorldIsNotPublishedOverARoomWorldThatAppearedMeanwhile(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)

	task, generator := fixture.mustStart(map[string]any{"name": "Gen", "filename": "Gen", "size": 1})
	roomWorld := filepath.Join(config.DataDir, "rooms", "room-7", "Gen.wld")
	writeWorldSourceFixtureFile(t, roomWorld, "created by room-7 during the generation")
	generator.writeWorld(t, "generated world")
	generator.print(t, "Server started")

	finished := fixture.waitFinished(task.ID)
	if finished.Status != worldGenerationStatusFailed || !strings.Contains(finished.Error, "room-7") || !strings.Contains(finished.Error, "Gen.wld") {
		t.Fatalf("generation = %+v, want a failure naming room-7 and Gen.wld", finished)
	}
	assertSharedWorldAbsent(t, "Gen.wld")
	assertWorldGenerationStagingRemoved(t, generator)
	if content, err := os.ReadFile(roomWorld); err != nil || string(content) != "created by room-7 during the generation" {
		t.Fatalf("room world changed: %q, %v", content, err)
	}
	if worldGenerations.generating("Gen.wld") {
		t.Fatal("the failed generation still claims its name")
	}
}
