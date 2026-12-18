package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"terraria-panel/config"
	"terraria-panel/db"
)

// modUploadField is one multipart part; a non-empty fileName makes it a file part.
type modUploadField struct {
	name     string
	fileName string
	content  string
}

func modUploadBody(t *testing.T, fields ...modUploadField) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, field := range fields {
		var part io.Writer
		var err error
		if field.fileName != "" {
			part, err = writer.CreateFormFile(field.name, field.fileName)
		} else {
			part, err = writer.CreateFormField(field.name)
		}
		if err != nil {
			t.Fatalf("create multipart part %q: %v", field.name, err)
		}
		if _, err := part.Write([]byte(field.content)); err != nil {
			t.Fatalf("write multipart part %q: %v", field.name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart body: %v", err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func serveModUpload(request *http.Request) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/mods/upload", UploadMod)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func postModUpload(t *testing.T, fileName string, content string) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := modUploadBody(t, modUploadField{name: "file", fileName: fileName, content: content})
	request := httptest.NewRequest(http.MethodPost, "/mods/upload", bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	return serveModUpload(request)
}

type modUploadErrorPayload struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Error   string `json:"error"`
}

// assertModUploadError checks the status, the stable code and that the error is Chinese text.
func assertModUploadError(t *testing.T, response *httptest.ResponseRecorder, status int, code string) modUploadErrorPayload {
	t.Helper()
	if response.Code != status {
		t.Fatalf("upload status = %d, want %d (body=%s)", response.Code, status, response.Body)
	}
	var payload modUploadErrorPayload
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode upload error: %v (body=%s)", err, response.Body)
	}
	if payload.Success || payload.Code != code {
		t.Fatalf("upload error = %+v, want success=false code=%s", payload, code)
	}
	if !strings.ContainsAny(payload.Error, "文件上传模组") {
		t.Fatalf("upload error text %q is not a Chinese user-facing message", payload.Error)
	}
	return payload
}

// modLibrarySnapshot returns every entry of the mod library, hidden temp/backup files included.
func modLibrarySnapshot(t *testing.T, modDir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(modDir)
	if os.IsNotExist(err) {
		return map[string]string{}
	}
	if err != nil {
		t.Fatalf("read mod library: %v", err)
	}
	snapshot := map[string]string{}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(modDir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		snapshot[entry.Name()] = string(content)
	}
	return snapshot
}

func assertModLibrary(t *testing.T, modDir string, want map[string]string) {
	t.Helper()
	got := modLibrarySnapshot(t, modDir)
	if len(got) != len(want) {
		t.Fatalf("mod library = %v, want %v", sortedModLibraryNames(got), sortedModLibraryNames(want))
	}
	for name, content := range want {
		if got[name] != content {
			t.Fatalf("mod library %s = %.40q, want %.40q (library=%v)", name, got[name], content, sortedModLibraryNames(got))
		}
	}
}

func sortedModLibraryNames(library map[string]string) []string {
	names := make([]string, 0, len(library))
	for name := range library {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func seedModLibrary(t *testing.T, modDir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(modDir, 0755); err != nil {
		t.Fatalf("create mod library: %v", err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(modDir, name), []byte(content), 0644); err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
	}
}

func useModUploadDataDir(t *testing.T) string {
	t.Helper()
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })
	return filepath.Join(config.DataDir, "tModLoader", "Mods")
}

// The upload modal accepts ".TMOD" as well, so the server must not reject it
// with "only .tmod files" and must store it where the library listing finds it.
func TestUploadModAcceptsUppercaseExtensionAndStoresLowercase(t *testing.T) {
	modDir := useModUploadDataDir(t)

	response := postModUpload(t, "Fargowiltas.TMOD", "TMOD fixture")
	if response.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200 (body=%s)", response.Code, response.Body)
	}
	var payload struct {
		Data struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || payload.Data.Name != "Fargowiltas" {
		t.Fatalf("upload response name = %q (err=%v), want Fargowiltas; body=%s", payload.Data.Name, err, response.Body)
	}
	entries, err := os.ReadDir(modDir)
	if err != nil {
		t.Fatalf("read mod library: %v", err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if content, err := os.ReadFile(filepath.Join(modDir, "Fargowiltas.tmod")); err != nil || string(content) != "TMOD fixture" {
		t.Fatalf("uploaded mod not stored as Fargowiltas.tmod: content=%q err=%v library=%v", content, err, names)
	}
	for _, name := range names {
		if name == "Fargowiltas.TMOD" {
			t.Fatalf("uploaded mod kept the uppercase extension: library=%v", names)
		}
	}
}

func TestUploadModRejectsOtherExtensions(t *testing.T) {
	modDir := useModUploadDataDir(t)

	for _, fileName := range []string{"readme.txt", "Fargowiltas.tmod.zip", "tmod"} {
		response := postModUpload(t, fileName, "not a mod")
		if response.Code != http.StatusBadRequest {
			t.Fatalf("upload %q status = %d, want 400 (body=%s)", fileName, response.Code, response.Body)
		}
	}
	if _, err := os.Stat(modDir); !os.IsNotExist(err) {
		t.Fatalf("rejected uploads touched the mod library: stat err=%v", err)
	}
}

func TestUploadModReportsMissingFileWithCode(t *testing.T) {
	modDir := useModUploadDataDir(t)

	fieldOnly, fieldOnlyType := modUploadBody(t, modUploadField{name: "name", content: "CalamityMod"})
	// A "file" field without a file name is a plain text field, not an upload.
	textFile, textFileType := modUploadBody(t, modUploadField{name: "file", content: "TMOD not a file part"})
	otherFile, otherFileType := modUploadBody(t, modUploadField{name: "attachment", fileName: "CalamityMod.tmod", content: "TMOD wrong field"})
	cases := map[string]struct {
		body        []byte
		contentType string
	}{
		"no file part":        {fieldOnly, fieldOnlyType},
		"file as text field":  {textFile, textFileType},
		"file in other field": {otherFile, otherFileType},
		"empty multipart":     {nil, "multipart/form-data; boundary=x"},
		"json body":           {[]byte(`{"file":"CalamityMod.tmod"}`), "application/json"},
	}
	for name, tc := range cases {
		request := httptest.NewRequest(http.MethodPost, "/mods/upload", bytes.NewReader(tc.body))
		request.Header.Set("Content-Type", tc.contentType)
		t.Run(name, func(t *testing.T) {
			assertModUploadError(t, serveModUpload(request), http.StatusBadRequest, "MOD_UPLOAD_NO_FILE")
		})
	}
	assertModLibrary(t, modDir, map[string]string{})
}

func TestUploadModRejectsWrongExtensionWithCode(t *testing.T) {
	useModUploadDataDir(t)

	payload := assertModUploadError(t, postModUpload(t, "readme.txt", "TMOD looks fine"), http.StatusBadRequest, "MOD_UPLOAD_BAD_FILENAME")
	if !strings.Contains(payload.Error, ".tmod") {
		t.Fatalf("extension error %q must name the accepted extension", payload.Error)
	}
	assertModUploadError(t, postModUpload(t, ".tmod", "TMOD no name"), http.StatusBadRequest, "MOD_UPLOAD_BAD_FILENAME")
}

// Report M6: an HTML page renamed to .tmod used to be stored (and enabled).
func TestUploadModRejectsContentWithoutTmodMagic(t *testing.T) {
	modDir := useModUploadDataDir(t)
	existing := map[string]string{"CalamityMod.tmod": "TMOD working build"}
	seedModLibrary(t, modDir, existing)

	for name, content := range map[string]string{
		"html page":      "<!DOCTYPE html><html><body>Steam login</body></html>",
		"zip archive":    "PK\x03\x04 CalamityMod.tmod",
		"lowercase tmod": "tmod is not the magic",
		"shorter magic":  "TMO",
		"empty file":     "",
	} {
		t.Run(name, func(t *testing.T) {
			payload := assertModUploadError(t, postModUpload(t, "CalamityMod.tmod", content), http.StatusBadRequest, "MOD_UPLOAD_INVALID_FORMAT")
			if !strings.Contains(payload.Error, "tModLoader") {
				t.Fatalf("format error %q must say the file is not a tModLoader mod", payload.Error)
			}
			// The working build is neither replaced nor truncated, and no temp file is left behind.
			assertModLibrary(t, modDir, existing)
		})
	}
	if _, err := os.Stat(filepath.Join(modDir, "enabled.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected uploads must not touch enabled.json: %v", err)
	}
}

type unreadableModUploadBody struct{ t *testing.T }

func (b unreadableModUploadBody) Read([]byte) (int, error) {
	b.t.Errorf("an oversized Content-Length must be rejected without reading the body")
	return 0, io.ErrUnexpectedEOF
}

func TestUploadModRejectsFilesOverTheConfiguredLimit(t *testing.T) {
	modDir := useModUploadDataDir(t)
	t.Setenv("MOD_UPLOAD_MAX_MB", "1")
	existing := map[string]string{"BigMod.tmod": "TMOD previous build"}
	seedModLibrary(t, modDir, existing)

	overLimit := "TMOD" + strings.Repeat("x", 1<<20-3) // 1 MiB + 1 byte
	body, contentType := modUploadBody(t, modUploadField{name: "file", fileName: "BigMod.tmod", content: overLimit})
	// A huge field ahead of the file exceeds the request cap before any file byte is read.
	padded, paddedType := modUploadBody(t,
		modUploadField{name: "padding", content: strings.Repeat("p", 3<<20)},
		modUploadField{name: "file", fileName: "BigMod.tmod", content: "TMOD small"},
	)
	cases := map[string]struct {
		body          io.Reader
		contentType   string
		contentLength int64
	}{
		// A declared length far over the limit is rejected before any byte is read.
		"declared length": {unreadableModUploadBody{t}, contentType, 3 << 20},
		// The request fits the body cap, but the file itself is 1 byte too large.
		"file over limit": {bytes.NewReader(body), contentType, int64(len(body))},
		// Chunked upload without Content-Length: the file itself is counted.
		"streamed file": {bytes.NewReader(body), contentType, -1},
		// Chunked upload: the whole request body is capped too.
		"streamed body": {bytes.NewReader(padded), paddedType, -1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/mods/upload", tc.body)
			request.Header.Set("Content-Type", tc.contentType)
			request.ContentLength = tc.contentLength
			payload := assertModUploadError(t, serveModUpload(request), http.StatusRequestEntityTooLarge, "MOD_UPLOAD_TOO_LARGE")
			if !strings.Contains(payload.Error, "1 MiB") || !strings.Contains(payload.Error, "MOD_UPLOAD_MAX_MB") {
				t.Fatalf("too-large error %q must name the limit and how to raise it", payload.Error)
			}
			assertModLibrary(t, modDir, existing)
		})
	}

	// A file of exactly the limit is accepted.
	atLimit := "TMOD" + strings.Repeat("y", 1<<20-4)
	if response := postModUpload(t, "BigMod.tmod", atLimit); response.Code != http.StatusOK {
		t.Fatalf("upload at the limit status = %d, want 200 (body=%.200s)", response.Code, response.Body)
	}
	assertModLibrary(t, modDir, map[string]string{"BigMod.tmod": atLimit})
}

func TestModUploadMaxBytesDefaultsAndOverrides(t *testing.T) {
	const defaultLimit = int64(1024) << 20
	for raw, want := range map[string]int64{
		"":         defaultLimit,
		"abc":      defaultLimit,
		"0":        defaultLimit,
		"-5":       defaultLimit,
		"1.5":      defaultLimit,
		"99999999": defaultLimit,
		" 2048 ":   int64(2048) << 20,
		"1":        int64(1) << 20,
	} {
		t.Setenv("MOD_UPLOAD_MAX_MB", raw)
		if got := modUploadMaxBytes(); got != want {
			t.Fatalf("MOD_UPLOAD_MAX_MB=%q limit = %d, want %d", raw, got, want)
		}
	}
}

func TestUploadModReplacesExistingModAtomically(t *testing.T) {
	modDir := useModUploadDataDir(t)
	seedModLibrary(t, modDir, map[string]string{"CalamityMod.tmod": "TMOD old build", "Fargowiltas.tmod": "TMOD other"})

	response := postModUpload(t, "CalamityMod.tmod", "TMOD new build")
	if response.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200 (body=%s)", response.Code, response.Body)
	}
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || !payload.Success || payload.Data.Name != "CalamityMod" || payload.Data.Size != int64(len("TMOD new build")) {
		t.Fatalf("upload response = %+v (err=%v), body=%s", payload, err, response.Body)
	}
	assertModLibrary(t, modDir, map[string]string{"CalamityMod.tmod": "TMOD new build", "Fargowiltas.tmod": "TMOD other"})
}

func captureModUploadLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &logs
}

// Report M6: a failed save used to truncate the working file and was never logged.
func TestUploadModSaveFailureKeepsExistingModAndIsLogged(t *testing.T) {
	modDir := useModUploadDataDir(t)
	existing := map[string]string{"CalamityMod.tmod": "TMOD working build"}
	seedModLibrary(t, modDir, existing)
	logs := captureModUploadLog(t)

	oldRename := modFileRename
	t.Cleanup(func() { modFileRename = oldRename })
	renameCalls := 0
	modFileRename = func(oldPath, newPath string) error {
		renameCalls++
		// Call 1 moves the working file aside, call 2 installs the upload, call 3 restores.
		if renameCalls == 2 {
			return errors.New("injected disk full")
		}
		return os.Rename(oldPath, newPath)
	}

	assertModUploadError(t, postModUpload(t, "CalamityMod.tmod", "TMOD new build"), http.StatusInternalServerError, "MOD_UPLOAD_SAVE_FAILED")
	assertModLibrary(t, modDir, existing)
	if !strings.Contains(logs.String(), "injected disk full") || !strings.Contains(logs.String(), "CalamityMod.tmod") {
		t.Fatalf("save failure was not logged with the file name and cause: %q", logs.String())
	}

	// Without a previous file nothing is left behind either.
	renameCalls = 1
	assertModUploadError(t, postModUpload(t, "NewMod.tmod", "TMOD brand new"), http.StatusInternalServerError, "MOD_UPLOAD_SAVE_FAILED")
	assertModLibrary(t, modDir, existing)
}

// interruptedBody yields the first part of a request body, then fails like a dropped connection.
type interruptedBody struct {
	data []byte
}

func (b *interruptedBody) Read(p []byte) (int, error) {
	if len(b.data) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, b.data)
	b.data = b.data[n:]
	return n, nil
}

func TestUploadModClientDisconnectLeavesNoPartialFile(t *testing.T) {
	modDir := useModUploadDataDir(t)
	existing := map[string]string{"CalamityMod.tmod": "TMOD working build"}
	seedModLibrary(t, modDir, existing)

	content := "TMOD" + strings.Repeat("z", 512<<10)
	body, contentType := modUploadBody(t, modUploadField{name: "file", fileName: "CalamityMod.tmod", content: content})
	for name, cut := range map[string]int{
		"inside the file data": len(body) - 256<<10,
		"inside the magic":     bytes.Index(body, []byte("TMOD")) + 2,
		"before the boundary":  len(body) - 8,
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/mods/upload", &interruptedBody{data: body[:cut]})
			request.Header.Set("Content-Type", contentType)
			request.ContentLength = int64(len(body))
			assertModUploadError(t, serveModUpload(request), http.StatusBadRequest, "MOD_UPLOAD_INCOMPLETE")
			assertModLibrary(t, modDir, existing)
		})
	}
}

// The browser aborted (the upload dialog was closed) after the last byte was sent:
// the request context is cancelled, so the half-finished upload is not installed.
func TestUploadModAbortedRequestIsNotInstalled(t *testing.T) {
	modDir := useModUploadDataDir(t)
	existing := map[string]string{"CalamityMod.tmod": "TMOD working build"}
	seedModLibrary(t, modDir, existing)

	body, contentType := modUploadBody(t, modUploadField{name: "file", fileName: "CalamityMod.tmod", content: "TMOD replacement"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest(http.MethodPost, "/mods/upload", bytes.NewReader(body)).WithContext(ctx)
	request.Header.Set("Content-Type", contentType)
	serveModUpload(request)
	assertModLibrary(t, modDir, existing)
}

// Deferred D2: rooms load mods from their own -modpath and an enabled.json built from
// the room's mod profile, so an upload must not claim the mod is globally enabled.
func TestUploadModDoesNotEnableTheModGlobally(t *testing.T) {
	modDir := useModUploadDataDir(t)

	if response := postModUpload(t, "CalamityMod.tmod", "TMOD build"); response.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200 (body=%s)", response.Code, response.Body)
	}
	if _, err := os.Stat(filepath.Join(modDir, "enabled.json")); !os.IsNotExist(err) {
		t.Fatalf("upload created the global enabled.json: %v", err)
	}

	legacy := `["Fargowiltas"]`
	seedModLibrary(t, modDir, map[string]string{"enabled.json": legacy})
	if response := postModUpload(t, "RecipeBrowser.tmod", "TMOD build"); response.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200 (body=%s)", response.Code, response.Body)
	}
	if data, err := os.ReadFile(filepath.Join(modDir, "enabled.json")); err != nil || string(data) != legacy {
		t.Fatalf("upload changed the legacy global enabled.json: %q (err=%v)", data, err)
	}
}

func TestGetModsDoesNotReportTheLegacyGlobalEnabledFlag(t *testing.T) {
	modDir := useModUploadDataDir(t)
	seedModLibrary(t, modDir, map[string]string{
		"CalamityMod.tmod": "TMOD build",
		"Fargowiltas.tmod": "TMOD build",
		// Written by panels up to v1.5.4; no room start reads it.
		"enabled.json": `["CalamityMod"]`,
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/mods", GetMods)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GetMods status = %d (body=%s)", response.Code, response.Body)
	}
	var payload struct {
		Data []map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode GetMods: %v", err)
	}
	if len(payload.Data) != 2 {
		t.Fatalf("GetMods returned %d mods, want 2: %s", len(payload.Data), response.Body)
	}
	for _, mod := range payload.Data {
		if _, ok := mod["enabled"]; ok {
			t.Fatalf("GetMods still reports the meaningless global enabled flag: %v", mod)
		}
		if mod["name"] == "" || mod["fileName"] == "" {
			t.Fatalf("GetMods lost the library fields: %v", mod)
		}
	}
}

// Guards the premise of D2: a room's Mods folder and enabled.json come only from
// its mod profile, so neither the legacy global enabled.json nor an upload can
// change which mods a room loads.
func TestRoomModsComeFromTheProfileNotTheGlobalEnabledList(t *testing.T) {
	modDir := useModUploadDataDir(t)
	seedModLibrary(t, modDir, map[string]string{
		"CalamityMod.tmod":   "TMOD calamity",
		"Fargowiltas.tmod":   "TMOD fargo",
		"RecipeBrowser.tmod": "TMOD recipes",
		"enabled.json":       `["CalamityMod","Fargowiltas"]`,
	})
	oldDB := db.DB
	if err := db.Init(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatalf("initialize temporary database: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		db.DB = oldDB
	})
	if err := InitModProfilesTable(); err != nil {
		t.Fatalf("create mod_profiles: %v", err)
	}
	result, err := db.DB.Exec(`INSERT INTO mod_profiles (name, description, mods, created_at, updated_at)
		VALUES ('recipes', '', ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`[{"name":"RecipeBrowser","fileName":"RecipeBrowser.tmod","enabled":true,"workshopId":""}]`)
	if err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	profileID, _ := result.LastInsertId()

	roomDir := filepath.Join(t.TempDir(), "room-1")
	assertRoomMods := func() {
		t.Helper()
		if err := applyModConfigToRoom(1, strconv.FormatInt(profileID, 10), roomDir); err != nil {
			t.Fatalf("applyModConfigToRoom: %v", err)
		}
		assertModLibrary(t, filepath.Join(roomDir, "Mods"), map[string]string{
			"RecipeBrowser.tmod": "TMOD recipes",
			"enabled.json":       "[\n  \"RecipeBrowser\"\n]",
		})
	}
	assertRoomMods()

	// A fresh upload is only added to the library; the room still loads its profile.
	if response := postModUpload(t, "BossChecklist.tmod", "TMOD checklist"); response.Code != http.StatusOK {
		t.Fatalf("upload status = %d (body=%s)", response.Code, response.Body)
	}
	assertRoomMods()
}

// v1.5.4 saved uploads with gin's SaveUploadedFile (0644 under the usual
// umask). The atomic write goes through os.CreateTemp, which creates 0600,
// and room copies inherit the library file's mode, so the published file
// must get 0644 back, also when it replaces an existing file.
func TestUploadModStoresTheLibraryFileWorldReadable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not enforced on Windows")
	}
	modDir := useModUploadDataDir(t)
	seedModLibrary(t, modDir, map[string]string{"CalamityMod.tmod": "TMOD old build"})
	if err := os.Chmod(filepath.Join(modDir, "CalamityMod.tmod"), 0600); err != nil {
		t.Fatalf("narrow seeded mod: %v", err)
	}

	for _, name := range []string{"Fargowiltas", "CalamityMod"} {
		response := postModUpload(t, name+".tmod", "TMOD "+name)
		if response.Code != http.StatusOK {
			t.Fatalf("upload %s status = %d, want 200 (body=%s)", name, response.Code, response.Body)
		}
		info, err := os.Stat(filepath.Join(modDir, name+".tmod"))
		if err != nil {
			t.Fatalf("stat uploaded %s: %v", name, err)
		}
		if perm := info.Mode().Perm(); perm != 0644 {
			t.Fatalf("uploaded %s mode = %#o, want 0644", name, perm)
		}
	}
}
