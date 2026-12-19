package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

// Room create and update refuse a world name with a control character
// (INVALID_ROOM_PARAMETER). An import into the shared worlds and a backup
// restore also decide a room's world name, so they apply the same rule, and
// store the extension in lower case like a room's world name.

type worldFileNameErrorBody struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Error   string `json:"error"`
	Data    struct {
		Analysis backupRestoreAnalysis `json:"analysis"`
	} `json:"data"`
}

func decodeWorldFileNameError(t *testing.T, response *httptest.ResponseRecorder) worldFileNameErrorBody {
	t.Helper()
	var body worldFileNameErrorBody
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", response.Body.String(), err)
	}
	return body
}

// importWorldWithDisposition uploads a world whose part header carries the
// given filename parameters, e.g. an RFC 2231 filename*=.
func importWorldWithDisposition(t *testing.T, router *gin.Engine, filenameParams string) *httptest.ResponseRecorder {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="file"; `+filenameParams)
	header.Set("Content-Type", "application/octet-stream")
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("imported world"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/rooms/import-world", body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestImportWorldRejectsControlCharactersInTheFileName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldSharedWorldsDir := config.SharedWorldsDir
	config.SharedWorldsDir = t.TempDir()
	t.Cleanup(func() { config.SharedWorldsDir = oldSharedWorldsDir })
	router := gin.New()
	router.POST("/rooms/import-world", ImportWorld)

	for _, encoded := range []string{"Bad%0Aworld.wld", "Bad%0Dworld.wld", "Bad%1Bworld.wld", "Bad%C2%85world.wld", "Bad%09world.WLD"} {
		t.Run(encoded, func(t *testing.T) {
			response := importWorldWithDisposition(t, router, `filename*=UTF-8''`+encoded)
			body := decodeWorldFileNameError(t, response)
			if response.Code != http.StatusBadRequest || body.Success || body.Code != invalidWorldFileNameCode ||
				body.Error != worldFileNameControlCharacterMessage {
				t.Fatalf("import = %d %s, want 400 %s", response.Code, response.Body.String(), invalidWorldFileNameCode)
			}
			entries, err := os.ReadDir(config.SharedWorldsDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("a refused import left %s in the shared worlds", entries[0].Name())
			}
		})
	}

	// The same encoding without a control character still imports.
	response := importWorldWithDisposition(t, router, `filename*=UTF-8''Good%20world.WLD`)
	if response.Code != http.StatusOK {
		t.Fatalf("import = %d %s, want success", response.Code, response.Body.String())
	}
	if _, err := os.Stat(filepath.Join(config.SharedWorldsDir, "Good world.wld")); err != nil {
		t.Fatalf("imported world not stored as Good world.wld: %v", err)
	}
}

// DELETE /api/worlds/:filename refuses a name without anything in front of
// the extension and one with a backslash. The import stored such names
// (".wld", "  .wld" trimmed to ".wld", and on Linux "a\b.wld", which
// filepath.Base keeps) and the list showed them, but they could only be
// removed over SSH. The import now applies the delete's rule.
func TestImportWorldStoresOnlyNamesThePanelCanDelete(t *testing.T) {
	router := sharedWorldListRouter(t)
	router.POST("/rooms/import-world", ImportWorld)

	refused := []string{`filename=".wld"`, `filename="  .wld"`, `filename=" .TWLD"`}
	if runtime.GOOS != "windows" {
		refused = append(refused, `filename*=UTF-8''a%5Cb.wld`)
	}
	for _, params := range refused {
		response := importWorldWithDisposition(t, router, params)
		body := decodeWorldFileNameError(t, response)
		if response.Code != http.StatusBadRequest || body.Success || body.Code != invalidWorldFileNameCode ||
			body.Error != worldFileNameInvalidMessage {
			t.Fatalf("import %s = %d %s, want 400 %s", params, response.Code, response.Body.String(), invalidWorldFileNameCode)
		}
		if names := sharedWorldDirNames(t); len(names) != 0 {
			t.Fatalf("a refused import %s left %v in the shared worlds", params, names)
		}
	}

	// What the import stores, the panel can delete.
	for _, params := range []string{`filename="..wld"`, `filename="Plain.WLD"`} {
		response := importWorldWithDisposition(t, router, params)
		if response.Code != http.StatusOK {
			t.Fatalf("import %s = %d %s, want success", params, response.Code, response.Body.String())
		}
	}
	for _, name := range []string{"..wld", "Plain.wld"} {
		if response := deleteSharedWorld(router, url.PathEscape(name)); response.Code != http.StatusOK {
			t.Fatalf("DELETE /worlds/%s = %d %s", name, response.Code, response.Body.String())
		}
	}
	if names := sharedWorldDirNames(t); len(names) != 0 {
		t.Fatalf("shared worlds after deleting every import = %v", names)
	}
}

// writeRawBackupArchive writes a backup archive with the given entries and a
// manifest naming worldFile, without creating the files on disk first (a
// name with a control character cannot exist on Windows).
func writeRawBackupArchive(t *testing.T, backupPath string, worldFile string, entries map[string]string) {
	t.Helper()
	file, err := os.Create(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := zip.NewWriter(file)
	manifest := utils.NewBackupManifest(1, "Source Room", "vanilla", worldFile, "full", "", time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	entries[utils.BackupManifestName] = string(encoded)
	for name, content := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreBackupStoresTheWorldNameWithALowerCaseExtension(t *testing.T) {
	gin.SetMode(gin.TestMode)
	backupDir, cleanup := setupBackupRestorePathTest(t)
	defer cleanup()

	backupPath := filepath.Join(backupDir, "room-1_source-room_20261218_120000.zip")
	writeRawBackupArchive(t, backupPath, "Restored.WLD", map[string]string{"Restored.WLD": "world-data"})
	backupID := strings.TrimSuffix(filepath.Base(backupPath), filepath.Ext(backupPath))

	// The room already uses that world: the analysis must not call Restored.WLD
	// a different world and ask for confirmation.
	sameWorldRoom := createBackupRestoreTestRoom(t, "stopped", "Restored.wld")
	analysis, err := analyzeBackupRestore(backupPath, sameWorldRoom)
	if err != nil {
		t.Fatal(err)
	}
	if analysis.RequiresForce || !analysis.CanRestore {
		t.Fatalf("analysis canRestore=%t requiresForce=%t warnings=%q, want a plain restore of the room's own world",
			analysis.CanRestore, analysis.RequiresForce, analysis.Warnings)
	}

	room := createBackupRestoreTestRoom(t, "stopped", "current.wld")
	roomDir := createRestoreTargetDir(t, room.ID, "current.wld", "current-world")
	router, token := newBackupRestoreTestRouter(t)
	response := performBackupRestoreRequest(t, router, token, backupID, room.ID, true)
	if response.Code != http.StatusOK {
		t.Fatalf("restore = %d %s, want success", response.Code, response.Body.String())
	}
	if got := getBackupRestoreTestRoom(t, room.ID).WorldFile; got != "Restored.wld" {
		t.Fatalf("room world name = %q, want Restored.wld", got)
	}
	var payload struct {
		Data struct {
			UpdatedWorldFile string `json:"updatedWorldFile"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || payload.Data.UpdatedWorldFile != "Restored.wld" {
		t.Fatalf("updatedWorldFile = %q (%v), want Restored.wld", payload.Data.UpdatedWorldFile, err)
	}
	// The file keeps its archived name; the room finds it by its world name.
	if found, ok := findWorldFileInDir(roomDir, "Restored.wld"); !ok {
		t.Fatal("the restored world is not found under the room's world name")
	} else {
		assertFileContent(t, found, "world-data")
	}
}

func TestRestoreBackupRejectsAWorldNameWithControlCharacters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	backupDir, cleanup := setupBackupRestorePathTest(t)
	defer cleanup()

	for index, worldFile := range []string{"Bad\nworld.wld", "Bad\x1bworld.WLD"} {
		backupPath := filepath.Join(backupDir, fmt.Sprintf("room-1_source-room_20261218_12000%d.zip", index))
		writeRawBackupArchive(t, backupPath, worldFile, map[string]string{worldFile: "world-data"})
		backupID := strings.TrimSuffix(filepath.Base(backupPath), filepath.Ext(backupPath))

		room := createBackupRestoreTestRoom(t, "stopped", fmt.Sprintf("current-%d.wld", index))
		roomDir := createRestoreTargetDir(t, room.ID, room.WorldFile, "current-world")

		analysis, err := analyzeBackupRestore(backupPath, room)
		if err != nil {
			t.Fatal(err)
		}
		if analysis.CanRestore || !strings.Contains(strings.Join(analysis.FatalIssues, "\n"), restoredWorldFileNameControlCharacterMessage) {
			t.Fatalf("%q: analysis canRestore=%t fatal=%q, want the world name refused", worldFile, analysis.CanRestore, analysis.FatalIssues)
		}

		router, token := newBackupRestoreTestRouter(t)
		response := performBackupRestoreRequest(t, router, token, backupID, room.ID, true)
		body := decodeWorldFileNameError(t, response)
		if response.Code != http.StatusBadRequest || body.Code != invalidWorldFileNameCode ||
			body.Error != restoredWorldFileNameControlCharacterMessage || body.Data.Analysis.CanRestore {
			t.Fatalf("%q: restore = %d %s, want 400 %s", worldFile, response.Code, response.Body.String(), invalidWorldFileNameCode)
		}
		if got := getBackupRestoreTestRoom(t, room.ID).WorldFile; got != room.WorldFile {
			t.Fatalf("%q: room world name changed to %q", worldFile, got)
		}
		assertFileContent(t, filepath.Join(roomDir, room.WorldFile), "current-world")
	}
}
