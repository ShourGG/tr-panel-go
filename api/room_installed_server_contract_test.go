package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"terraria-panel/config"
	"terraria-panel/models"
)

func TestRoomInstallCheckReportsSharedVersionsAndKeepsLegacyFlags(t *testing.T) {
	isolateRoomGameServers(t)
	router := roomInstallContractRouter()

	// A retained version marker is not evidence of an installed package.
	writeRoomGameFixtureFile(t, "vanilla/.installed_version", "1.4.6.2\n")
	writeRoomGameFixtureFile(t, "tModLoader/.installed_version", "2026.06.3.6\n")
	writeRoomTShockCore(t, "6.2.1", false)
	assertRoomInstallCheck(t, router, false, false, false, map[string]string{
		"vanilla": "", "tmodloader": "", "tshock": "",
	})

	writeRoomVanillaCore(t)
	writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", "tModLoader core")
	writeRoomTShockCore(t, "6.2.1", true)
	assertRoomInstallCheck(t, router, true, true, true, map[string]string{
		"vanilla": "1.4.6.2", "tmodloader": "2026.06.3.6", "tshock": "6.2.1",
	})
}

func TestRoomInstallCreateRejectsInvalidOrMissingPackagesBeforeMutation(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	router := roomInstallContractRouter()

	for _, tc := range []struct {
		name        string
		serverField string
		wantStatus  int
		wantCode    string
		wantType    string
	}{
		{"omitted", "", http.StatusBadRequest, "INVALID_SERVER_TYPE", ""},
		{"empty", `,"serverType":""`, http.StatusBadRequest, "INVALID_SERVER_TYPE", ""},
		{"unknown", `,"serverType":"unknown"`, http.StatusBadRequest, "INVALID_SERVER_TYPE", ""},
		{"versioned_tshock_is_not_a_room_type", `,"serverType":"tshock6"`, http.StatusBadRequest, "INVALID_SERVER_TYPE", ""},
		{"missing_vanilla", `,"serverType":"vanilla"`, http.StatusConflict, "SERVER_NOT_INSTALLED", "vanilla"},
		{"missing_tmodloader", `,"serverType":"tmodloader"`, http.StatusConflict, "SERVER_NOT_INSTALLED", "tmodloader"},
		{"missing_tshock", `,"serverType":"tshock"`, http.StatusConflict, "SERVER_NOT_INSTALLED", "tshock"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateRoomGameServers(t)
			// An installed package only enables its own room type.
			if tc.wantType == "vanilla" {
				writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", "tModLoader core")
			} else {
				writeRoomVanillaCore(t)
			}
			payload := `{"name":"blocked","worldFile":"test.wld","port":7777,"maxPlayers":8` + tc.serverField + "}"
			response := requestRoomInstallContract(router, http.MethodPost, "/rooms", payload)
			assertRoomInstallError(t, response, tc.wantStatus, tc.wantCode, tc.wantType)
			assertNoCreatedRoom(t)
		})
	}
}

func TestRoomInstallCreateUsesLocalPackageAcrossSupportedRoomTypes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    string
		prepare func(*testing.T)
	}{
		{"vanilla_with_no_version_marker", "vanilla", writeRoomVanillaCore},
		{"tmodloader", "tmodloader", func(t *testing.T) {
			writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", "tModLoader core")
		}},
		{"tshock5", "tshock", func(t *testing.T) {
			writeRoomTShockCore(t, "5.2.4", true)
		}},
		{"tshock6", "tshock", func(t *testing.T) {
			writeRoomTShockCore(t, "6.2.1", true)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cleanup := setupRoomWorldFileTest(t)
			defer cleanup()
			isolateRoomGameServers(t)
			tc.prepare(t)

			router := roomInstallContractRouter()
			payload := fmt.Sprintf(`{"name":"installed","serverType":%q,"worldFile":"test.wld","port":7777,"maxPlayers":8}`, tc.kind)
			response := requestRoomInstallContract(router, http.MethodPost, "/rooms", payload)
			if response.Code != http.StatusOK {
				t.Fatalf("create room status = %d, body = %s", response.Code, response.Body.String())
			}
			rooms, err := roomStorage.GetAll()
			if err != nil || len(rooms) != 1 {
				t.Fatalf("created room rows = %v, err = %v", rooms, err)
			}
			if rooms[0].ServerType != tc.kind || rooms[0].Status != "stopped" {
				t.Fatalf("unexpected created room: %#v", rooms[0])
			}
			roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", rooms[0].ID))
			if info, err := os.Stat(roomDir); err != nil || !info.IsDir() {
				t.Fatalf("expected a created room directory at %s, err = %v", roomDir, err)
			}
		})
	}
}

func TestRoomInstallUpdateRequiresTargetPackageOnlyWhenTypeChanges(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)

	room := &models.Room{
		Name: "old room", ServerType: "vanilla", WorldFile: "test.wld",
		Port: 7777, MaxPlayers: 8, Status: "stopped",
	}
	if err := roomStorage.Create(room); err != nil {
		t.Fatalf("seed legacy room: %v", err)
	}
	router := roomInstallContractRouter()
	target := fmt.Sprintf("/rooms/%d", room.ID)

	rejected := requestRoomInstallContract(router, http.MethodPut, target,
		`{"name":"should not persist","serverType":"tmodloader","port":7780}`)
	assertRoomInstallError(t, rejected, http.StatusConflict, "SERVER_NOT_INSTALLED", "tmodloader")
	invalid := requestRoomInstallContract(router, http.MethodPut, target,
		`{"name":"invalid room","serverType":"tshock5","port":7780}`)
	assertRoomInstallError(t, invalid, http.StatusBadRequest, "INVALID_SERVER_TYPE", "")
	unchanged, err := roomStorage.GetByID(room.ID)
	if err != nil || unchanged == nil || unchanged.ServerType != "vanilla" ||
		unchanged.Name != "old room" || unchanged.Port != 7777 {
		t.Fatalf("rejected update changed existing room: %#v, err = %v", unchanged, err)
	}

	for _, payload := range []string{
		`{"name":"omitted type"}`,
		`{"name":"same type","serverType":"vanilla"}`,
	} {
		accepted := requestRoomInstallContract(router, http.MethodPut, target, payload)
		if accepted.Code != http.StatusOK {
			t.Fatalf("legacy room edit status = %d, body = %s", accepted.Code, accepted.Body.String())
		}
	}
	edited, err := roomStorage.GetByID(room.ID)
	if err != nil || edited == nil || edited.ServerType != "vanilla" || edited.Name != "same type" {
		t.Fatalf("legacy room edit did not persist: %#v, err = %v", edited, err)
	}

	writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", "tModLoader core")
	accepted := requestRoomInstallContract(router, http.MethodPut, target,
		`{"name":"changed package","serverType":"tmodloader"}`)
	if accepted.Code != http.StatusOK {
		t.Fatalf("type change to installed package status = %d, body = %s", accepted.Code, accepted.Body.String())
	}
	changed, err := roomStorage.GetByID(room.ID)
	if err != nil || changed == nil || changed.ServerType != "tmodloader" || changed.Name != "changed package" {
		t.Fatalf("type change to installed package did not persist: %#v, err = %v", changed, err)
	}
}

func assertRoomInstallCheck(t *testing.T, router *gin.Engine, wantVanilla, wantTModLoader, wantTShock bool, wantVersions map[string]string) {
	t.Helper()
	response := requestRoomInstallContract(router, http.MethodGet, "/game/check", "")
	if response.Code != http.StatusOK {
		t.Fatalf("game check status = %d, body = %s", response.Code, response.Body.String())
	}

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Vanilla           *bool             `json:"vanilla"`
			TModLoader        *bool             `json:"tmodloader"`
			TShock            *bool             `json:"tshock"`
			AnyInstalled      *bool             `json:"anyInstalled"`
			InstalledVersions map[string]string `json:"installedVersions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode installed game versions: %v", err)
	}
	data := payload.Data
	if !payload.Success ||
		data.Vanilla == nil || *data.Vanilla != wantVanilla ||
		data.TModLoader == nil || *data.TModLoader != wantTModLoader ||
		data.TShock == nil || *data.TShock != wantTShock ||
		data.AnyInstalled == nil || *data.AnyInstalled != (wantVanilla || wantTModLoader || wantTShock) ||
		!reflect.DeepEqual(data.InstalledVersions, wantVersions) {
		t.Fatalf("unexpected game check response = %s, want versions %v", response.Body.String(), wantVersions)
	}
}

func assertRoomInstallError(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantCode, wantType string) {
	t.Helper()
	var result struct {
		Success    *bool  `json:"success"`
		Code       string `json:"code"`
		ServerType string `json:"serverType"`
	}
	err := json.Unmarshal(response.Body.Bytes(), &result)
	if err != nil || response.Code != wantStatus || result.Success == nil || *result.Success ||
		result.Code != wantCode || (wantType != "" && result.ServerType != wantType) {
		t.Fatalf("status = %d, body = %s, decode err = %v, want %d %s %s",
			response.Code, response.Body.String(), err, wantStatus, wantCode, wantType)
	}
}

func assertNoCreatedRoom(t *testing.T) {
	t.Helper()
	rooms, err := roomStorage.GetAll()
	if err != nil || len(rooms) != 0 {
		t.Fatalf("rejected create left room rows: %v, err = %v", rooms, err)
	}
	roomRoot := filepath.Join(config.DataDir, "rooms")
	if _, err := os.Stat(roomRoot); !os.IsNotExist(err) {
		t.Fatalf("rejected create left a room directory or unexpected stat error at %s: %v", roomRoot, err)
	}
}

func roomInstallContractRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/game/check", CheckGameInstalled)
	router.POST("/rooms", CreateRoom)
	router.PUT("/rooms/:id", UpdateRoom)
	return router
}

func requestRoomInstallContract(router *gin.Engine, method, target, payload string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, strings.NewReader(payload))
	if payload != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	router.ServeHTTP(response, request)
	return response
}

func isolateRoomGameServers(t *testing.T) {
	t.Helper()
	oldServersDir := config.ServersDir
	config.ServersDir = t.TempDir()
	t.Cleanup(func() { config.ServersDir = oldServersDir })
}

func writeRoomVanillaCore(t *testing.T) {
	t.Helper()
	binary := "TerrariaServer.bin.x86_64"
	if runtime.GOOS == "windows" {
		binary = "TerrariaServer.exe"
	}
	writeRoomGameFixtureFile(t, "vanilla/"+binary, "Vanilla core")
}

func writeRoomTShockCore(t *testing.T, version string, runtimeReady bool) {
	t.Helper()
	tshockDir := filepath.Join(config.ServersDir, "tshock")
	writeTShockCoreFiles(t, tshockDir)
	writeRoomGameFixtureFile(t, "tshock/.tshock_version", version+"\n")
	if err := writeTShockInstallCompleteMarker(tshockDir, version); err != nil {
		t.Fatalf("write TShock completion marker: %v", err)
	}
	oldRuntimeCheck := tshockRuntimeInstalled
	t.Cleanup(func() { tshockRuntimeInstalled = oldRuntimeCheck })
	tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) { return runtimeReady, nil }
}

func writeRoomGameFixtureFile(t *testing.T, name, contents string) {
	t.Helper()
	path := filepath.Join(config.ServersDir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("create fixture directory for %q: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(contents), 0755); err != nil {
		t.Fatalf("write fixture %q: %v", name, err)
	}
}
