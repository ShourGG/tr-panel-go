package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"
)

// A room directory can hold its world with an upper-case extension, for
// example after restoring a backup archive that stored Foo.WLD. StartRoom
// looked its own world up with the exact name Foo.wld, so on a case-sensitive
// file system (Linux) a new-world room generated a second Foo.wld and the
// other rooms copied a same-named world from elsewhere next to it.
//
// On a case-insensitive file system (Windows, macOS) the old exact lookup
// already found the file; run with a case-sensitive temp directory (Linux, or
// fsutil file setCaseSensitiveInfo <dir> enable plus GOTMPDIR=<dir>) to see
// the old behavior fail.
func TestStartRoomUsesItsOwnWorldWhoseExtensionDiffersInCase(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		for _, source := range []string{"new", "existing", ""} {
			t.Run(serverType+"/source="+source, func(t *testing.T) {
				fixture := newRoomStartFixture(t, serverType, func(*models.Room) {})
				setFixtureRoomWorldSource(t, fixture, source)
				worldFile := fixture.room.WorldFile
				ownWorld := filepath.Join(fixture.roomDir, strings.TrimSuffix(worldFile, ".wld")+".WLD")
				writeWorldSourceFixtureFile(t, ownWorld, "restored world")
				// What a legacy or existing-world room copies when it misses its own world.
				writeWorldSourceFixtureFile(t, filepath.Join(config.DataDir, "rooms", "room-9999", worldFile), "another room's world")
				writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, worldFile), "shared world")
				capture := installTModLoaderLaunchCapture(t)

				startRoomToLaunch(t, fixture, capture)
				configPath := roomVanillaConfigPath(fixture.room.ID)
				if serverType == "tshock" {
					configPath = roomTShockConfigPath(fixture.room.ID)
				}
				values := readRoomServerConfig(t, configPath)
				if values["autocreate"] != "0" {
					t.Fatalf("autocreate=%q, want 0: the room has its world", values["autocreate"])
				}
				configured, err := os.Stat(values["world"])
				if err != nil {
					t.Fatalf("configured world %q does not exist: %v", values["world"], err)
				}
				own, err := os.Stat(ownWorld)
				if err != nil {
					t.Fatal(err)
				}
				if !os.SameFile(configured, own) {
					t.Fatalf("configured world %q is not the room's own %s", values["world"], filepath.Base(ownWorld))
				}

				entries, err := os.ReadDir(fixture.roomDir)
				if err != nil {
					t.Fatal(err)
				}
				var worlds []string
				for _, entry := range entries {
					if strings.EqualFold(entry.Name(), worldFile) {
						worlds = append(worlds, entry.Name())
					}
				}
				if len(worlds) != 1 {
					t.Fatalf("room directory world files = %q, want only the room's own world", worlds)
				}
				if content, err := os.ReadFile(ownWorld); err != nil || string(content) != "restored world" {
					t.Fatalf("own world changed: content=%q err=%v", content, err)
				}
			})
		}
	}
}
