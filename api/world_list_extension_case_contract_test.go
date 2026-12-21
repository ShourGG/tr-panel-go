package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

func sharedWorldListRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	oldSharedWorldsDir := config.SharedWorldsDir
	config.SharedWorldsDir = t.TempDir()
	t.Cleanup(func() { config.SharedWorldsDir = oldSharedWorldsDir })
	router := gin.New()
	router.GET("/worlds", ListWorlds)
	router.DELETE("/worlds/:filename", DeleteWorld)
	return router
}

// Worlds imported before v1.5.5 kept the uploaded extension (Foo.WLD). Rooms
// can use them, but the shared world list compared the extension
// case-sensitively and hid them.
func TestListWorldsIncludesWorldsWithAnUpperCaseExtension(t *testing.T) {
	router := sharedWorldListRouter(t)
	for _, name := range []string{"Lower.wld", "Upper.WLD", "Mixed.TwLd", "Lower.wld.bak", "notes.txt"} {
		writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, name), name)
	}
	if err := os.MkdirAll(filepath.Join(config.SharedWorldsDir, "Folder.wld"), 0755); err != nil {
		t.Fatal(err)
	}

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/worlds", nil))
	var payload struct {
		Success bool `json:"success"`
		Data    []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			Source string `json:"source"`
		} `json:"data"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &payload) != nil || !payload.Success {
		t.Fatalf("GET /worlds = %d %s", response.Code, response.Body.String())
	}
	var names []string
	for _, world := range payload.Data {
		names = append(names, world.Name)
		if world.Size != int64(len(world.Name)) || world.Source != "共享世界" {
			t.Fatalf("world entry %+v does not describe the file", world)
		}
	}
	if got := strings.Join(names, ","); got != "Lower.wld,Mixed.TwLd,Upper.WLD" {
		t.Fatalf("GET /worlds lists %q, want Lower.wld,Mixed.TwLd,Upper.WLD", got)
	}
}

// Rooms name a world "Foo.wld"; deleting it by that name must find the
// legacy file Foo.WLD. (On Windows the file system already ignores case.)
func TestDeleteWorldFindsAWorldWithAnUpperCaseExtension(t *testing.T) {
	router := sharedWorldListRouter(t)
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, "Legacy.WLD"), "legacy world")
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, "Keep.wld"), "kept world")

	deleteWorld := func(name string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/worlds/"+name, nil))
		return response
	}
	if response := deleteWorld("Legacy.wld"); response.Code != http.StatusOK {
		t.Fatalf("DELETE /worlds/Legacy.wld = %d %s, want 200", response.Code, response.Body.String())
	}
	entries, err := os.ReadDir(config.SharedWorldsDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "Keep.wld" {
		t.Fatalf("shared worlds after delete = %v err=%v, want only Keep.wld", entries, err)
	}
	if response := deleteWorld("Legacy.wld"); response.Code != http.StatusNotFound {
		t.Fatalf("second DELETE = %d %s, want 404", response.Code, response.Body.String())
	}
}

// The name checks of a shared-world generation, which publishes the world
// by renaming it into the shared directory, must see a legacy Foo.WLD: the
// generated Foo.wld would otherwise be a second world with the same room name.
func TestSharedWorldGenerationTreatsAnUpperCaseExtensionAsTheSameName(t *testing.T) {
	dir := t.TempDir()
	writeWorldSourceFixtureFile(t, filepath.Join(dir, "Legacy.WLD"), "legacy world")
	for _, tc := range []struct {
		name  string
		taken bool
	}{
		{"Legacy.WLD", true},
		{"Legacy.wld", true},
		// Only the extension's case is ignored by the panel; a different
		// world name matches only where the file system ignores case.
		{"legacy.wld", fileSystemIgnoresCase(t, dir)},
		{"Other.wld", false},
	} {
		taken, err := worldFileNameTaken(dir, tc.name)
		if err != nil || taken != tc.taken {
			t.Fatalf("worldFileNameTaken(%q) = %v, %v; want %v", tc.name, taken, err, tc.taken)
		}
	}

	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, "Imported.WLD"), "imported world")
	writeWorldSourceFixtureFile(t, filepath.Join(config.DataDir, "rooms", "room-7", "RoomWorld.WLD"), "room world")
	for _, tc := range []struct{ filename, fragment string }{
		{"Imported", "世界文件已存在"},
		{"RoomWorld", "room-7"},
	} {
		status, response := fixture.create(map[string]any{"name": "Again", "filename": tc.filename, "size": 1})
		if status != http.StatusConflict || response.Code != worldAlreadyExistsCode || !strings.Contains(response.Error, tc.fragment) {
			t.Fatalf("POST /worlds %s = %d %+v, want 409 %s mentioning %q", tc.filename, status, response, worldAlreadyExistsCode, tc.fragment)
		}
	}
	fixture.assertNoLaunch()
}

// fileSystemIgnoresCase reports whether dir's file system ignores the case of
// the whole name (Windows, macOS), where "legacy.wld" also finds Legacy.WLD.
func fileSystemIgnoresCase(t *testing.T, dir string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, "LEGACY.WLD"))
	return err == nil
}

// A tModLoader world is a .wld plus a .twld sidecar. The existing-world list
// offers Foo.TWLD imported before v1.5.5; copying it into the room looked
// both files up with lower-case extensions only.
func TestStartExistingTModLoaderRoomCopiesAWorldWithUpperCaseExtensions(t *testing.T) {
	fixture := newRoomStartFixture(t, "tmodloader", func(*models.Room) {})
	setFixtureRoomWorldSource(t, fixture, roomWorldSourceExisting)
	capture := installTModLoaderLaunchCapture(t)
	stem := tModLoaderWorldBase(fixture.room.WorldFile)
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, stem+".WLD"), "imported world")
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, stem+".TWLD"), "imported mod data")

	var offered []string
	for _, world := range listRoomWorldFiles("tmodloader") {
		offered = append(offered, world.Name)
	}
	if strings.Join(offered, ",") != stem+".TWLD" {
		t.Fatalf("existing tModLoader worlds = %q, want %s.TWLD", offered, stem)
	}

	startRoomToLaunch(t, fixture, capture)
	for path, want := range map[string]string{
		roomOwnWorldPath(fixture):                              "imported world",
		filepath.Join(fixture.roomDir, "Worlds", stem+".twld"): "imported mod data",
	} {
		if content, err := os.ReadFile(path); err != nil || string(content) != want {
			t.Fatalf("%s = %q, %v; want %q", path, content, err, want)
		}
	}
	entries, err := os.ReadDir(filepath.Join(fixture.roomDir, "Worlds"))
	if err != nil {
		t.Fatal(err)
	}
	var copied []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), stem) {
			copied = append(copied, entry.Name())
		}
	}
	if got := strings.Join(copied, ","); got != stem+".twld,"+stem+".wld" {
		t.Fatalf("room Worlds directory = %q, want the pair with lower-case extensions", got)
	}
}

func TestResolveWorldFilePathFindsTheExtensionCase(t *testing.T) {
	dir := t.TempDir()
	writeWorldSourceFixtureFile(t, filepath.Join(dir, "Foo.WLD"), "upper")
	writeWorldSourceFixtureFile(t, filepath.Join(dir, "Bar.twld"), "lower")
	for _, tc := range []struct{ name, want string }{
		{"Foo.wld", "upper"},
		{"Bar.TWLD", "lower"},
		{"Baz.wld", ""},
	} {
		path := resolveWorldFilePath(filepath.Join(dir, tc.name))
		content, err := os.ReadFile(path)
		if tc.want == "" {
			if path != filepath.Join(dir, tc.name) || err == nil {
				t.Fatalf("resolveWorldFilePath(%q) = %q, want the unchanged missing path", tc.name, path)
			}
			continue
		}
		if err != nil || string(content) != tc.want {
			t.Fatalf("resolveWorldFilePath(%q) = %q (%q, %v), want the %s file", tc.name, path, content, err, tc.want)
		}
	}
}
