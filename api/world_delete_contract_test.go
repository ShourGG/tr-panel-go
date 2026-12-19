package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"terraria-panel/config"
)

func deleteSharedWorld(router http.Handler, rawName string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/worlds/"+rawName, nil))
	return response
}

func sharedWorldDirNames(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(config.SharedWorldsDir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}

// DELETE /api/worlds/Foo.wld removed only Foo.wld. A Foo.twld left behind is
// paired with the next Foo.wld imported or generated under that name when a
// tModLoader room copies the set, so the companions go with the world.
func TestDeleteWorldRemovesTheWorldsCompanions(t *testing.T) {
	router := sharedWorldListRouter(t)
	for _, name := range []string{
		"Foo.wld", "Foo.twld", "Foo.wld.bak", "Foo.twld.bak", "Foo.wld.backup", "Foo.twld.bad",
		// Not Foo's: other worlds whose names start alike, and other files.
		"Foobar.wld", "Foobar.twld", "Foo.txt", "Other.wld",
	} {
		writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, name), name)
	}

	response := deleteSharedWorld(router, "Foo.wld")
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Removed []string `json:"removed"`
		} `json:"data"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &payload) != nil || !payload.Success {
		t.Fatalf("DELETE /worlds/Foo.wld = %d %s", response.Code, response.Body.String())
	}
	removed := append([]string(nil), payload.Data.Removed...)
	slices.Sort(removed)
	if got := strings.Join(removed, ","); got != "Foo.twld,Foo.twld.bad,Foo.twld.bak,Foo.wld,Foo.wld.backup,Foo.wld.bak" {
		t.Fatalf("removed = %q, want the world and its companions", got)
	}
	if got := strings.Join(sharedWorldDirNames(t), ","); got != "Foo.txt,Foobar.twld,Foobar.wld,Other.wld" {
		t.Fatalf("shared worlds after the delete = %q", got)
	}
	// The world is gone completely: a tModLoader room has no sidecar to pair
	// with a new world of that name.
	if response := deleteSharedWorld(router, "Foo.twld"); response.Code != http.StatusNotFound {
		t.Fatalf("DELETE /worlds/Foo.twld after the world = %d %s, want 404", response.Code, response.Body.String())
	}
}

// Companions whose extension differs in case belong to the world too (an
// import before v1.5.5 kept the uploaded case).
func TestDeleteWorldRemovesCompanionsWhoseExtensionDiffersInCase(t *testing.T) {
	router := sharedWorldListRouter(t)
	for _, name := range []string{"Legacy.WLD", "Legacy.TWLD", "Legacy.WLD.bak", "Keep.wld"} {
		writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, name), name)
	}
	response := deleteSharedWorld(router, "Legacy.wld")
	var payload struct {
		Data struct {
			Removed []string `json:"removed"`
		} `json:"data"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &payload) != nil {
		t.Fatalf("DELETE /worlds/Legacy.wld = %d %s", response.Code, response.Body.String())
	}
	// Each file once, also where the file system finds Legacy.twld as
	// Legacy.TWLD itself.
	if len(payload.Data.Removed) != 3 {
		t.Fatalf("removed = %q, want the world, its sidecar and its backup once each", payload.Data.Removed)
	}
	if got := strings.Join(sharedWorldDirNames(t), ","); got != "Keep.wld" {
		t.Fatalf("shared worlds after the delete = %q, want only Keep.wld", got)
	}
}

// Deleting the sidecar alone (for example an orphaned Foo.twld, which blocks
// tModLoader rooms named Foo) keeps the world itself.
func TestDeleteWorldOfASidecarKeepsTheWorld(t *testing.T) {
	router := sharedWorldListRouter(t)
	for _, name := range []string{"Foo.wld", "Foo.wld.bak", "Foo.twld", "Foo.twld.bak"} {
		writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, name), name)
	}
	if response := deleteSharedWorld(router, "Foo.TWLD"); response.Code != http.StatusOK {
		t.Fatalf("DELETE /worlds/Foo.TWLD = %d %s", response.Code, response.Body.String())
	}
	if got := strings.Join(sharedWorldDirNames(t), ","); got != "Foo.wld,Foo.wld.bak" {
		t.Fatalf("shared worlds after deleting the sidecar = %q, want the world and its backup", got)
	}
}

// Only world files can be deleted, and nothing outside the shared worlds
// directory.
func TestDeleteWorldRefusesOtherFilesAndPathsOutsideTheSharedWorlds(t *testing.T) {
	router := sharedWorldListRouter(t)
	for _, name := range []string{"notes.txt", "config.json", "Foo.wld.bak", "Foo.wld", ".wld"} {
		writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, name), name)
	}
	if err := os.MkdirAll(filepath.Join(config.SharedWorldsDir, "Folder.wld"), 0755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(config.SharedWorldsDir), "victim.wld")
	writeWorldSourceFixtureFile(t, outside, "not a shared world")

	for _, tc := range []struct {
		raw    string
		status int
	}{
		{"notes.txt", http.StatusBadRequest},
		{"config.json", http.StatusBadRequest},
		{"Foo.wld.bak", http.StatusBadRequest},
		{".wld", http.StatusBadRequest},
		{"%2E%2E", http.StatusBadRequest},
		{"..%5Cvictim.wld", http.StatusBadRequest},
		{"..%5C..%5C" + filepath.Base(filepath.Dir(config.SharedWorldsDir)) + "%5Cvictim.wld", http.StatusBadRequest},
		{"Bad%0Aname.wld", http.StatusBadRequest},
		{"Folder.wld", http.StatusNotFound},
		{"Missing.wld", http.StatusNotFound},
	} {
		if response := deleteSharedWorld(router, tc.raw); response.Code != tc.status {
			t.Fatalf("DELETE /worlds/%s = %d %s, want %d", tc.raw, response.Code, response.Body.String(), tc.status)
		}
	}
	// A slash never reaches the handler as part of the name.
	if response := deleteSharedWorld(router, "..%2Fvictim.wld"); response.Code == http.StatusOK {
		t.Fatalf("DELETE /worlds/..%%2Fvictim.wld = %d %s", response.Code, response.Body.String())
	}

	if got := strings.Join(sharedWorldDirNames(t), ","); got != ".wld,Folder.wld,Foo.wld,Foo.wld.bak,config.json,notes.txt" {
		t.Fatalf("shared worlds changed by refused deletes: %q", got)
	}
	assertFileContent(t, outside, "not a shared world")
}
