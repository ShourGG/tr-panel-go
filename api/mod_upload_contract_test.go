package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"terraria-panel/config"
)

func postModUpload(t *testing.T, fileName string, content string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write multipart file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart body: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/mods/upload", UploadMod)
	request := httptest.NewRequest(http.MethodPost, "/mods/upload", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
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
