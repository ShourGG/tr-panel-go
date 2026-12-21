package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gin-gonic/gin"
	"terraria-panel/config"
)

func TestCheckGameInstalledRecognizesLinuxTShockServer(t *testing.T) {
	oldServersDir := config.ServersDir
	oldRuntimeCheck := tshockRuntimeInstalled
	t.Cleanup(func() {
		config.ServersDir = oldServersDir
		tshockRuntimeInstalled = oldRuntimeCheck
	})

	config.ServersDir = t.TempDir()
	tshockDir := filepath.Join(config.ServersDir, "tshock")
	if err := os.MkdirAll(tshockDir, 0755); err != nil {
		t.Fatalf("create TShock directory: %v", err)
	}
	writeTShockCoreFiles(t, tshockDir)
	if err := os.WriteFile(filepath.Join(tshockDir, ".tshock_version"), []byte("5.2.4\n"), 0644); err != nil {
		t.Fatalf("create TShock version marker: %v", err)
	}
	if err := writeTShockInstallCompleteMarker(tshockDir, "5.2.4"); err != nil {
		t.Fatalf("create TShock completion marker: %v", err)
	}
	tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) { return true, nil }

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/game/check", CheckGameInstalled)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/game/check", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("check game status = %d, body = %s", response.Code, response.Body.String())
	}

	var payload struct {
		Data struct {
			TShock bool `json:"tshock"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode check game response: %v", err)
	}
	if !payload.Data.TShock {
		t.Fatalf("TShock.Server was not recognized by /api/game/check: %s", response.Body.String())
	}
}

func TestCheckGameInstalledRecognizesNestedVanillaServer(t *testing.T) {
	oldServersDir := config.ServersDir
	t.Cleanup(func() {
		config.ServersDir = oldServersDir
	})

	config.ServersDir = t.TempDir()
	platformDir := "Linux"
	binaryName := "TerrariaServer.bin.x86_64"
	if runtime.GOOS == "windows" {
		platformDir = "Windows"
		binaryName = "TerrariaServer.exe"
	}
	nestedDir := filepath.Join(config.ServersDir, "vanilla", "1458", platformDir)
	if err := os.MkdirAll(nestedDir, 0755); err != nil {
		t.Fatalf("create nested Vanilla directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, binaryName), []byte("qa server binary"), 0644); err != nil {
		t.Fatalf("create nested Vanilla server: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/game/check", CheckGameInstalled)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/game/check", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("check game status = %d, body = %s", response.Code, response.Body.String())
	}

	var payload struct {
		Data struct {
			Vanilla      bool `json:"vanilla"`
			AnyInstalled bool `json:"anyInstalled"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode check game response: %v", err)
	}
	if !payload.Data.Vanilla || !payload.Data.AnyInstalled {
		t.Fatalf("nested Vanilla server was not recognized: %s", response.Body.String())
	}
}
