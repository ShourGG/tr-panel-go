package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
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

// File contents identify the match, so the checks also hold on Windows, where
// the file system itself ignores case.
func TestFindWorldFileInDirIgnoresTheExtensionCase(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Foo.WLD", "Foobar.wld", "Foo.WLD.bak", "Bar.TwLd"} {
		writeWorldSourceFixtureFile(t, filepath.Join(dir, name), name)
	}
	for _, tc := range []struct {
		name string
		want string
	}{
		{name: "Foo.wld", want: "Foo.WLD"},
		{name: "Bar.twld", want: "Bar.TwLd"},
		{name: "Foobar.wld", want: "Foobar.wld"},
		{name: "Baz.wld"},
		// Only the extension's case is ignored, not the extension itself.
		{name: "Foo.twld"},
		{name: "Foo"},
	} {
		path, found := findWorldFileInDir(dir, tc.name)
		if found != (tc.want != "") {
			t.Fatalf("findWorldFileInDir(%q) = %q, %v; want found=%v", tc.name, path, found, tc.want != "")
		}
		if !found {
			continue
		}
		if content, err := os.ReadFile(path); err != nil || string(content) != tc.want {
			t.Fatalf("findWorldFileInDir(%q) found %q (%q, %v), want %s", tc.name, path, content, err, tc.want)
		}
	}
}

// Worlds imported before v1.5.5 kept an upper-case extension (Foo.WLD). The
// existing-world list offers them, the room stores "Foo.wld", and on a
// case-sensitive file system the start then failed with WORLD_NOT_FOUND.
func TestStartExistingWorldRoomUsesAWorldWithAnUpperCaseExtension(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		for _, location := range []string{"shared", "other room"} {
			t.Run(serverType+"/"+location, func(t *testing.T) {
				fixture := newRoomStartFixture(t, serverType, func(*models.Room) {})
				setFixtureRoomWorldSource(t, fixture, roomWorldSourceExisting)
				capture := installTModLoaderLaunchCapture(t)
				sourceDir := config.SharedWorldsDir
				if location == "other room" {
					sourceDir = filepath.Join(config.DataDir, "rooms", "room-9999")
				}
				stem := strings.TrimSuffix(fixture.room.WorldFile, ".wld")
				writeWorldSourceFixtureFile(t, filepath.Join(sourceDir, stem+".WLD"), "imported world")
				if location == "other room" {
					// The list offers one world per name, from the location the
					// start copies: room worlds come before shared worlds.
					writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, stem+".wld"), "shared world")
					var offered []string
					for _, world := range listRoomWorldFiles(serverType) {
						if strings.EqualFold(world.Name, fixture.room.WorldFile) {
							offered = append(offered, world.Source)
						}
					}
					if strings.Join(offered, ",") != "房间: room-9999" {
						t.Fatalf("existing-world list offers %s from %q, want it once from room-9999", fixture.room.WorldFile, offered)
					}
				}

				startRoomToLaunch(t, fixture, capture)
				if content, err := os.ReadFile(roomOwnWorldPath(fixture)); err != nil || string(content) != "imported world" {
					t.Fatalf("room world = %q, %v; want the world stored as %s.WLD", content, err, stem)
				}
			})
		}
	}
}

func TestImportWorldStoresALowerCaseExtension(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldSharedWorldsDir := config.SharedWorldsDir
	config.SharedWorldsDir = t.TempDir()
	t.Cleanup(func() { config.SharedWorldsDir = oldSharedWorldsDir })
	router := gin.New()
	router.POST("/rooms/import-world", ImportWorld)
	upload := func(name string, content string) *httptest.ResponseRecorder {
		t.Helper()
		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		part, err := writer.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		part.Write([]byte(content))
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/rooms/import-world", body)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	sharedWorldNames := func() []string {
		t.Helper()
		entries, err := os.ReadDir(config.SharedWorldsDir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}

	response := upload("Imported.WLD", "imported world")
	var payload struct {
		Data struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &payload) != nil || payload.Data.Name != "Imported.wld" {
		t.Fatalf("import = %d %s, want the world stored as Imported.wld", response.Code, response.Body)
	}
	if names := sharedWorldNames(); strings.Join(names, ",") != "Imported.wld" {
		t.Fatalf("shared worlds = %q, want [Imported.wld]", names)
	}

	// A world imported by an earlier version keeps its upper-case extension;
	// importing the same name again is still refused.
	writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, "Legacy.WLD"), "legacy world")
	response = upload("Legacy.wld", "another world")
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "同名世界文件已存在") {
		t.Fatalf("re-import = %d %s, want a duplicate-name refusal", response.Code, response.Body)
	}
	if names := sharedWorldNames(); strings.Join(names, ",") != "Imported.wld,Legacy.WLD" {
		t.Fatalf("shared worlds = %q, want the legacy world untouched and no second copy", names)
	}
}
