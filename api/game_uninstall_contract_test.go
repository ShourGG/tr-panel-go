package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"terraria-panel/config"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestUninstallGameRejectsMismatchedTShockMajorWithoutDeletingDirectory(t *testing.T) {
	oldServersDir := config.ServersDir
	oldRuntimeCheck := tshockRuntimeInstalled
	serversDir := filepath.Join(t.TempDir(), "servers")
	tshockDir := filepath.Join(serversDir, "tshock")
	if err := os.MkdirAll(tshockDir, 0755); err != nil {
		t.Fatalf("create tshock directory: %v", err)
	}
	writeTShockCoreFiles(t, tshockDir)
	if err := os.WriteFile(filepath.Join(tshockDir, ".tshock_version"), []byte("6.1.0\n"), 0644); err != nil {
		t.Fatalf("write tshock version: %v", err)
	}
	if err := writeTShockInstallCompleteMarker(tshockDir, "6.1.0"); err != nil {
		t.Fatalf("write tshock completion marker: %v", err)
	}

	config.ServersDir = serversDir
	tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) { return true, nil }
	t.Cleanup(func() {
		config.ServersDir = oldServersDir
		tshockRuntimeInstalled = oldRuntimeCheck
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/game/uninstall", UninstallGame)
	request := httptest.NewRequest(http.MethodPost, "/game/uninstall", strings.NewReader(`{"gameType":"tshock5","mode":"full"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusConflict {
		t.Fatalf("unexpected status: got %d body=%s", response.Code, response.Body.String())
	}
	if _, err := os.Stat(filepath.Join(tshockDir, "TShock.Server")); err != nil {
		t.Fatalf("mismatched uninstall deleted the shared directory: %v", err)
	}
	if !strings.Contains(response.Body.String(), "TShock 6") {
		t.Fatalf("response should identify the installed major: %s", response.Body.String())
	}
}

func postUninstallGame(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/game/uninstall", UninstallGame)
	request := httptest.NewRequest(http.MethodPost, "/game/uninstall", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

// writeIssue2TShockFixture writes the "full" fixture of TestIssue2TShockStateMatrix:
// core files, the official manifest and both panel markers for version.
func writeIssue2TShockFixture(t *testing.T, tshockDir, version string) {
	t.Helper()
	writeTShockCoreFiles(t, tshockDir)
	for name, contents := range map[string]string{
		".tshock_version":                   version,
		tshockInstallCompleteMarker:         version,
		"ServerPlugins/TShockAPI.deps.json": issue2TShockManifest(version),
	} {
		if err := os.WriteFile(filepath.Join(tshockDir, name), []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func useIssue2TShockServersDir(t *testing.T, runtimeInstalled bool) string {
	t.Helper()
	oldServersDir := config.ServersDir
	oldRuntimeCheck := tshockRuntimeInstalled
	config.ServersDir = filepath.Join(t.TempDir(), "servers")
	tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) { return runtimeInstalled, nil }
	t.Cleanup(func() {
		config.ServersDir = oldServersDir
		tshockRuntimeInstalled = oldRuntimeCheck
	})
	return filepath.Join(config.ServersDir, "tshock")
}

// Issue #2 P2-10: TShock 5 files are verified but .NET 6 is missing. The TShock 6
// card is blocked until TShock 5 is removed, so the TShock 5 card must be able
// to remove it.
func TestIssue2RuntimeMissingTShockCanBeUninstalledThenTShock6Installed(t *testing.T) {
	for _, mode := range []string{"full", "keep-data"} {
		t.Run(mode, func(t *testing.T) {
			tshockDir := useIssue2TShockServersDir(t, false)
			writeIssue2TShockFixture(t, tshockDir, "5.2.4")
			database := filepath.Join(tshockDir, "tshock", "tshock.sqlite")
			if err := os.MkdirAll(filepath.Dir(database), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(database, []byte("users"), 0644); err != nil {
				t.Fatal(err)
			}

			if got := inspectTShockInstallation(tshockDir); got.State != "runtime-missing" || got.Version != "5" {
				t.Fatalf("fixture = %#v, want runtime-missing TShock 5", got)
			}
			if tshockInstallConflict("tshock6") == "" {
				t.Fatal("precondition: TShock 6 must be blocked by the TShock 5 files")
			}

			wrongCard := postUninstallGame(t, `{"gameType":"tshock6","mode":"`+mode+`"}`)
			if wrongCard.Code != http.StatusConflict || !strings.Contains(wrongCard.Body.String(), "请在 TShock 5 卡片上卸载") {
				t.Fatalf("uninstall from the TShock 6 card = %d %s", wrongCard.Code, wrongCard.Body.String())
			}
			if !hasInstalledTShockBinary(tshockDir) {
				t.Fatal("the TShock 6 card deleted TShock 5")
			}

			response := postUninstallGame(t, `{"gameType":"tshock5","mode":"`+mode+`"}`)
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"success":true`) {
				t.Fatalf("uninstall runtime-missing TShock 5 = %d %s", response.Code, response.Body.String())
			}

			after := inspectTShockInstallation(tshockDir)
			if after.Installed || hasInstalledTShockBinary(tshockDir) {
				t.Fatalf("TShock program files survived the uninstall: %#v", after)
			}
			wantState := map[string]string{"full": "not-installed", "keep-data": "data-kept"}[mode]
			if after.State != wantState {
				t.Fatalf("state after %s uninstall = %#v, want %q", mode, after, wantState)
			}
			// These are the TShock checks InstallGame runs before starting an install.
			if target := tshockInstallationForTarget(after, "6"); target.State == "conflict" {
				t.Fatalf("TShock 6 card after uninstall = %#v", target)
			}
			if message := tshockInstallConflict("tshock6"); message != "" {
				t.Fatalf("TShock 6 install still blocked: %s", message)
			}
			_, err := os.Stat(database)
			if mode == "keep-data" && err != nil {
				t.Fatalf("keep-data uninstall lost the database: %v", err)
			}
			if mode == "full" && !os.IsNotExist(err) {
				t.Fatalf("full uninstall kept the database: %v", err)
			}
		})
	}
}

func TestIssue2TShockUninstallRejectionsSayWhatToDo(t *testing.T) {
	tests := []struct {
		name, gameType, body string
		fixture              func(t *testing.T, tshockDir string)
		status               int
		removed              bool
	}{
		{
			name:     "other-major-installed",
			gameType: "tshock5",
			fixture:  func(t *testing.T, dir string) { writeIssue2TShockFixture(t, dir, "6.2.1") },
			status:   http.StatusConflict,
			body:     "当前检测到的是 TShock 6，不能按 TShock 5 卸载；请在 TShock 6 卡片上卸载。",
		},
		{
			name:     "unknown-version-leftovers",
			gameType: "tshock6",
			fixture: func(t *testing.T, dir string) {
				writeTShockCoreFiles(t, dir)
				for name, version := range map[string]string{".tshock_version": "5.2.4", tshockInstallCompleteMarker: "6.2.1"} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(version), 0644); err != nil {
						t.Fatal(err)
					}
				}
			},
			status: http.StatusConflict,
			body:   "「卸载 TShock 残留目录」",
		},
		{
			name:     "same-major-partial-install",
			gameType: "tshock5",
			fixture: func(t *testing.T, dir string) {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				for name, contents := range map[string]string{"TShock.Server": "binary", ".tshock_version": "5.2.4"} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0644); err != nil {
						t.Fatal(err)
					}
				}
			},
			status:  http.StatusOK,
			body:    `"success":true`,
			removed: true,
		},
		{
			name:     "nothing-installed",
			gameType: "tshock5",
			fixture:  func(*testing.T, string) {},
			status:   http.StatusOK,
			body:     "该游戏尚未安装",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tshockDir := useIssue2TShockServersDir(t, true)
			test.fixture(t, tshockDir)
			_, statErr := os.Stat(tshockDir)
			existed := statErr == nil

			response := postUninstallGame(t, `{"gameType":"`+test.gameType+`","mode":"full"}`)
			if response.Code != test.status || !strings.Contains(response.Body.String(), test.body) {
				t.Fatalf("uninstall %s = %d %s, want %d containing %q", test.gameType, response.Code, response.Body.String(), test.status, test.body)
			}
			if strings.Contains(response.Body.String(), "通用 TShock 卸载") || strings.Contains(response.Body.String(), "请先选择当前版本") {
				t.Fatalf("message points at an action the UI does not offer: %s", response.Body.String())
			}
			if _, err := os.Stat(tshockDir); existed && (err == nil) == test.removed {
				t.Fatalf("directory removed = %v, want %v", err != nil, test.removed)
			}
		})
	}
}

// The recommended way to switch TShock majors is a keep-data uninstall. What it
// leaves behind is the user's data, not a leftover: neither card may offer to
// delete it, and installing either major reuses it.
func TestIssue2KeepDataUninstallLeavesKeptDataNotLeftovers(t *testing.T) {
	tshockDir := useIssue2TShockServersDir(t, true)
	writeIssue2TShockFixture(t, tshockDir, "5.2.4")
	userData := map[string]string{
		"tshock/tshock.sqlite":           "users",
		"Worlds/Kept.wld":                "world",
		"ServerPlugins/CustomPlugin.dll": "custom",
		"logs/plugin-server.log":         "log",
	}
	for name, contents := range userData {
		path := filepath.Join(tshockDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}

	response := postUninstallGame(t, `{"gameType":"tshock5","mode":"keep-data"}`)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"success":true`) {
		t.Fatalf("keep-data uninstall = %d %s", response.Code, response.Body.String())
	}
	// The panel recreates its folders at the next start (ensurePluginServerDirectories).
	for _, dir := range []string{"ServerPlugins", "logs", "backups"} {
		if err := os.MkdirAll(filepath.Join(tshockDir, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}

	detection := inspectTShockInstallation(tshockDir)
	if detection.State != "data-kept" || detection.Installed || detection.Version != "unknown" || !strings.Contains(detection.Message, "保留的 TShock 数据") {
		t.Fatalf("after keep-data uninstall = %#v, want data-kept", detection)
	}
	for _, major := range []string{"5", "6"} {
		if card := tshockInstallationForTarget(detection, major); card.State != "data-kept" {
			t.Fatalf("TShock %s card = %#v, want data-kept", major, card)
		}
		if message := tshockInstallConflict("tshock" + major); message != "" {
			t.Fatalf("TShock %s install blocked by kept data: %s", major, message)
		}
	}

	for _, gameType := range []string{"tshock5", "tshock6"} {
		response := postUninstallGame(t, `{"gameType":"`+gameType+`","mode":"full"}`)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"success":false`) || !strings.Contains(response.Body.String(), "不会删除") {
			t.Fatalf("%s full uninstall of kept data = %d %s", gameType, response.Code, response.Body.String())
		}
	}
	for _, name := range []string{"tshock/tshock.sqlite", "Worlds/Kept.wld", "ServerPlugins/CustomPlugin.dll"} {
		if _, err := os.Stat(filepath.Join(tshockDir, filepath.FromSlash(name))); err != nil {
			t.Fatalf("kept %s was lost: %v", name, err)
		}
	}
}

// TShock 5 and 6 share one directory, and an install copies the user data out
// of it before replacing it. No TShock uninstall may run during such a task.
func TestUninstallTShockWaitsForActiveTShockTask(t *testing.T) {
	tshockDir := useIssue2TShockServersDir(t, false)
	writeIssue2TShockFixture(t, tshockDir, "6.2.1")
	setActiveGameTasksForTest(t, map[string]ActiveGameTask{
		"tshock6": {GameType: "tshock6", Action: "install", Message: "检查并安装 .NET 9.0 运行时", Progress: 91},
	})

	for _, gameType := range []string{"tshock", "tshock5", "tshock6"} {
		response := postUninstallGame(t, `{"gameType":"`+gameType+`","mode":"full"}`)
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "tshock6 当前正在安装，请等待任务完成后再卸载") {
			t.Fatalf("%s uninstall during the TShock 6 install = %d %s", gameType, response.Code, response.Body.String())
		}
		if !hasInstalledTShockBinary(tshockDir) {
			t.Fatalf("%s uninstall deleted the directory of a running install", gameType)
		}
	}
	// Other servers live in their own directories.
	if response := postUninstallGame(t, `{"gameType":"vanilla","mode":"full"}`); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "该游戏尚未安装") {
		t.Fatalf("vanilla uninstall during a TShock task = %d %s", response.Code, response.Body.String())
	}

	clearActiveGameTask("tshock6")
	if response := postUninstallGame(t, `{"gameType":"tshock6","mode":"full"}`); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"success":true`) {
		t.Fatalf("uninstall after the task = %d %s", response.Code, response.Body.String())
	}
}
