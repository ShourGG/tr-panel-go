package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The plugin server starts TShock with "-configpath servers/tshock", so its
// config.json, sscconfig.json and tshock.sqlite (and TShockAPI's other save
// path files) sit in the root of servers/tshock, not in servers/tshock/tshock.
func writeTShockTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for relativePath, contents := range files {
		path := filepath.Join(dir, filepath.FromSlash(relativePath))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("create parent of %s: %v", relativePath, err)
		}
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatalf("write %s: %v", relativePath, err)
		}
	}
}

var pluginServerRootData = map[string]string{
	"config.json":              `{"Settings":{"ServerPassword":"kept"}}`,
	"sscconfig.json":           `{"Settings":{"Enabled":true}}`,
	"tshock.sqlite":            "users and bans",
	"tshock.sqlite-journal":    "journal",
	"motd.txt":                 "welcome",
	"rules.txt":                "be nice",
	"whitelist.txt":            "127.0.0.1",
	"setup.lock":               "",
	"AutoBroadcastConfig.json": `{"Broadcasts":[]}`,
	"Kept.wld":                 "root world",
	"backups/Kept.wld.bak":     "backup",
	"ServerPlugins/Custom.dll": "custom plugin",
}

var tshockRootProgramFiles = map[string]string{
	"TShock.Server":                     "program",
	"TShock.Installer":                  "installer",
	"GeoIP.dat":                         "geoip",
	"TShock.version.txt":                "5.2.4",
	"TShock.Server.deps.json":           "{}",
	"TShock.Server.runtimeconfig.json":  "{}",
	".tshock_version":                   "5.2.4",
	tshockInstallCompleteMarker:         "5.2.4",
	"ServerPlugins/TShockAPI.dll":       "official api",
	"ServerPlugins/TShockAPI.deps.json": "{}",
	"bin/OTAPI.dll":                     "otapi",
}

func TestIsTShockRootDataFileSeparatesSavePathDataFromProgramFiles(t *testing.T) {
	for _, name := range []string{
		"config.json", "SSCConfig.json", "tshock.sqlite", "custom-db.sqlite", "tshock.sqlite-wal", "tshock.sqlite-shm",
		"motd.txt", "rules.txt", "whitelist.txt", "setup.lock", "setup-code.txt", "AutoBroadcastConfig.json", "World.wld", "World.twld",
	} {
		if !isTShockRootDataFile(name) {
			t.Errorf("%s is TShock user data but was not recognized", name)
		}
	}
	for _, name := range []string{
		"TShock.Server", "TShock.Server.exe", "TShock.Server.dll", "TShock.Installer", "GeoIP.dat", "TShock.version.txt",
		"TShock.Server.deps.json", "TShock.Server.runtimeconfig.json", "TShock.Server.runtimeconfig.dev.json",
		".tshock_version", tshockInstallCompleteMarker, ".hidden.json", "OTAPI.dll", "notes.bin",
	} {
		if isTShockRootDataFile(name) {
			t.Errorf("%s is a program or panel file but was treated as user data", name)
		}
	}
}

// "保留数据卸载" promises "保留：插件、配置文件、数据库". Before the fix the
// plugin server's root config.json, sscconfig.json and tshock.sqlite were
// deleted, and only ServerPlugins, tshock/, Worlds/ and root worlds survived.
func TestUninstallTShockKeepDataKeepsPluginServerRootData(t *testing.T) {
	previousRuntime := tshockRuntimeInstalled
	tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) { return true, nil }
	t.Cleanup(func() { tshockRuntimeInstalled = previousRuntime })
	targetDir := filepath.Join(t.TempDir(), "tshock")
	writeTShockTree(t, targetDir, pluginServerRootData)
	writeTShockTree(t, targetDir, tshockRootProgramFiles)
	writeTShockTree(t, targetDir, map[string]string{"logs/plugin-server.log": "log"})

	if err := uninstallTShockKeepData(targetDir); err != nil {
		t.Fatalf("keep-data uninstall: %v", err)
	}

	for relativePath, want := range pluginServerRootData {
		contents, err := os.ReadFile(filepath.Join(targetDir, filepath.FromSlash(relativePath)))
		if err != nil || string(contents) != want {
			t.Errorf("kept data %s = %q (err=%v), want %q", relativePath, contents, err, want)
		}
	}
	for relativePath := range tshockRootProgramFiles {
		if _, err := os.Stat(filepath.Join(targetDir, filepath.FromSlash(relativePath))); !os.IsNotExist(err) {
			t.Errorf("program file %s survived the keep-data uninstall (stat err=%v)", relativePath, err)
		}
	}

	// What the uninstall leaves is recognized as kept data, not as a broken
	// install that the install page offers to delete.
	detection := inspectTShockInstallation(targetDir)
	if detection.State != "data-kept" || detection.Installed {
		t.Fatalf("after keep-data uninstall = %#v, want data-kept", detection)
	}
}

func TestTShockDataOnlyDirectoryRecognizesPluginServerRootData(t *testing.T) {
	previousRuntime := tshockRuntimeInstalled
	tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) { return true, nil }
	t.Cleanup(func() { tshockRuntimeInstalled = previousRuntime })
	for _, tc := range []struct {
		name  string
		files map[string]string
		state string
	}{
		{name: "config and database only", files: map[string]string{"config.json": "{}", "sscconfig.json": "{}", "tshock.sqlite": "db"}, state: "data-kept"},
		{name: "plugin config only", files: map[string]string{"AutoBroadcastConfig.json": "{}", "ServerPlugins/": ""}, state: "data-kept"},
		{name: "kept data beside a program manifest", files: map[string]string{"config.json": "{}", "TShock.Server.deps.json": "{}"}, state: "incomplete"},
		{name: "kept data beside the official version file", files: map[string]string{"tshock.sqlite": "db", "TShock.version.txt": "5.2.4"}, state: "incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "tshock")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			for name, contents := range tc.files {
				if strings.HasSuffix(name, "/") {
					if err := os.MkdirAll(filepath.Join(dir, strings.TrimSuffix(name, "/")), 0755); err != nil {
						t.Fatal(err)
					}
					continue
				}
				writeTShockTree(t, dir, map[string]string{name: contents})
			}
			if got := inspectTShockInstallation(dir); got.State != tc.state {
				t.Fatalf("state = %q (%s), want %q", got.State, got.Message, tc.state)
			}
		})
	}
}

// A TShock install over a kept-data directory keeps using the plugin server's
// configuration and database ("安装 TShock 5 或 6 时会继续使用这些数据"), while
// every program file comes from the new package.
func TestCopyTShockUserDataCarriesPluginServerRootDataIntoNewInstall(t *testing.T) {
	root := t.TempDir()
	existingDir := filepath.Join(root, "existing")
	stageDir := filepath.Join(root, "stage")
	writeTShockTree(t, existingDir, pluginServerRootData)
	writeTShockTree(t, existingDir, map[string]string{"TShock.Server": "old program", "TShock.version.txt": "5.2.4"})
	writeTShockTree(t, stageDir, map[string]string{"TShock.Server": "new program", "TShock.version.txt": "6.2.1"})

	if err := copyTShockUserData(existingDir, stageDir); err != nil {
		t.Fatalf("copy user data: %v", err)
	}
	for relativePath, want := range pluginServerRootData {
		contents, err := os.ReadFile(filepath.Join(stageDir, filepath.FromSlash(relativePath)))
		if err != nil || string(contents) != want {
			t.Errorf("staged %s = %q (err=%v), want %q", relativePath, contents, err, want)
		}
	}
	for relativePath, want := range map[string]string{"TShock.Server": "new program", "TShock.version.txt": "6.2.1"} {
		if contents, err := os.ReadFile(filepath.Join(stageDir, relativePath)); err != nil || string(contents) != want {
			t.Errorf("staged program file %s = %q (err=%v), want the new package's %q", relativePath, contents, err, want)
		}
	}
}
