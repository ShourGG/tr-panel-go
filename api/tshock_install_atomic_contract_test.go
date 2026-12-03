package api

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateStagedTShockInstallationRequiresExpectedVersion(t *testing.T) {
	stageDir := t.TempDir()
	writeTShockCoreFiles(t, stageDir)
	if err := os.WriteFile(filepath.Join(stageDir, ".tshock_version"), []byte("5.2.4"), 0644); err != nil {
		t.Fatalf("write version marker: %v", err)
	}

	if runtime.GOOS != "linux" {
		if err := validateStagedTShockInstallation(stageDir, "5"); err != nil {
			t.Fatalf("validate matching staged TShock: %v", err)
		}
	}
	if err := validateStagedTShockInstallation(stageDir, "6"); err == nil {
		t.Fatal("expected staged TShock validation to reject a mismatched major version")
	}
}

func writeTShockCoreFiles(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "ServerPlugins"), 0755); err != nil {
		t.Fatalf("create TShock plugin directory: %v", err)
	}
	for relativePath, contents := range map[string][]byte{
		"TShock.Server":                     []byte("server"),
		"ServerPlugins/TShockAPI.dll":       []byte("tshock api"),
		"ServerPlugins/TShockAPI.deps.json": []byte(`{"runtimeTarget":{}}`),
	} {
		if err := os.WriteFile(filepath.Join(dir, relativePath), contents, 0755); err != nil {
			t.Fatalf("write TShock core file %s: %v", relativePath, err)
		}
	}
}

func TestValidateStagedTShockInstallationAcceptsBothOfficialCoreLayouts(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("staged validation also checks the host .NET runtime on Linux")
	}
	for _, testCase := range []struct {
		major  string
		marker string
	}{
		{major: "5", marker: "5.2.4"},
		{major: "6", marker: "6.1.0"},
	} {
		t.Run("TShock"+testCase.major, func(t *testing.T) {
			stageDir := t.TempDir()
			writeTShockCoreFiles(t, stageDir)
			if err := os.WriteFile(filepath.Join(stageDir, ".tshock_version"), []byte(testCase.marker), 0644); err != nil {
				t.Fatalf("write version marker: %v", err)
			}
			if err := validateStagedTShockInstallation(stageDir, testCase.major); err != nil {
				t.Fatalf("validate TShock %s stage: %v", testCase.major, err)
			}
		})
	}
}

func TestCopyMissingTShockCoreFilesPreservesRoomDataAndPlugins(t *testing.T) {
	root := t.TempDir()
	sharedDir := filepath.Join(root, "shared")
	roomDir := filepath.Join(root, "room")
	writeTShockCoreFiles(t, sharedDir)
	if err := os.MkdirAll(filepath.Join(roomDir, "ServerPlugins"), 0755); err != nil {
		t.Fatalf("create room plugin directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "TShock.Server"), []byte("room server"), 0755); err != nil {
		t.Fatalf("write room executable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "ServerPlugins", "UserPlugin.dll"), []byte("user plugin"), 0644); err != nil {
		t.Fatalf("write user plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "tshock.sqlite"), []byte("room database"), 0644); err != nil {
		t.Fatalf("write room database: %v", err)
	}

	if err := copyMissingTShockCoreFiles(sharedDir, roomDir); err != nil {
		t.Fatalf("copy missing TShock core files: %v", err)
	}
	for _, relativePath := range tshockRequiredCoreFiles {
		if !isUsableTShockFile(filepath.Join(roomDir, relativePath)) {
			t.Fatalf("room core file was not repaired: %s", relativePath)
		}
	}
	for relativePath, want := range map[string]string{
		"TShock.Server":                "room server",
		"ServerPlugins/UserPlugin.dll": "user plugin",
		"tshock.sqlite":                "room database",
	} {
		contents, err := os.ReadFile(filepath.Join(roomDir, relativePath))
		if err != nil || string(contents) != want {
			t.Fatalf("room data %s changed: contents=%q err=%v", relativePath, string(contents), err)
		}
	}
}

func TestReplaceTShockInstallationDirectoryReplacesOnlyAfterPreparedStage(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "tshock")
	stageDir := filepath.Join(root, "stage")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatalf("create target: %v", err)
	}
	if err := os.MkdirAll(stageDir, 0755); err != nil {
		t.Fatalf("create stage: %v", err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "old-core"), []byte("old"), 0644); err != nil {
		t.Fatalf("write old file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "TShock.Server"), []byte("new"), 0755); err != nil {
		t.Fatalf("write staged file: %v", err)
	}
	if err := replaceTShockInstallationDirectory(stageDir, targetDir); err != nil {
		t.Fatalf("replace TShock directory: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(targetDir, "TShock.Server")); err != nil || string(got) != "new" {
		t.Fatalf("replacement core = %q, err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(targetDir, "old-core")); !os.IsNotExist(err) {
		t.Fatalf("old program file survived replacement, stat err=%v", err)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("stage directory should have been renamed away, stat err=%v", err)
	}
}

func TestCopyTShockUserDataPreservesPluginsAndDatabaseOnly(t *testing.T) {
	root := t.TempDir()
	existingDir := filepath.Join(root, "existing")
	stageDir := filepath.Join(root, "stage")
	for _, dir := range []string{
		filepath.Join(existingDir, "ServerPlugins"),
		filepath.Join(existingDir, "tshock"),
		stageDir,
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("create directory %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(existingDir, "ServerPlugins", "Useful.dll"), []byte("plugin"), 0644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(existingDir, "tshock", "tshock.sqlite"), []byte("database"), 0644); err != nil {
		t.Fatalf("write database: %v", err)
	}
	if err := os.WriteFile(filepath.Join(existingDir, "TShock.Server"), []byte("old program"), 0755); err != nil {
		t.Fatalf("write old program: %v", err)
	}
	if err := copyTShockUserData(existingDir, stageDir); err != nil {
		t.Fatalf("copy user data: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "ServerPlugins", "Useful.dll")); err != nil {
		t.Fatalf("plugin was not preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "tshock", "tshock.sqlite")); err != nil {
		t.Fatalf("database was not preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "TShock.Server")); !os.IsNotExist(err) {
		t.Fatalf("old program must not be copied into stage, stat err=%v", err)
	}
}

func TestUninstallTShockKeepDataPublishesRetainedDataAtomically(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "tshock")
	for _, dir := range []string{
		filepath.Join(targetDir, "ServerPlugins"),
		filepath.Join(targetDir, "tshock"),
		filepath.Join(targetDir, "Worlds"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("create TShock data directory: %v", err)
		}
	}
	for relativePath, contents := range map[string]string{
		"TShock.Server":             "old-core",
		"ServerPlugins/KeepMe.dll":  "plugin",
		"tshock/tshock.sqlite":      "database",
		"tshock/config.json":        "config",
		"Worlds/keep-world.wld":     "world",
		"keep-root-world.wld":       "root-world",
		".tshock_version":           "5.2.4",
		"program-not-user-data.bin": "old-program",
	} {
		if err := os.WriteFile(filepath.Join(targetDir, relativePath), []byte(contents), 0644); err != nil {
			t.Fatalf("write %s: %v", relativePath, err)
		}
	}

	if err := uninstallTShockKeepData(targetDir); err != nil {
		t.Fatalf("keep-data uninstall: %v", err)
	}

	for relativePath, want := range map[string]string{
		"ServerPlugins/KeepMe.dll": "plugin",
		"tshock/tshock.sqlite":     "database",
		"tshock/config.json":       "config",
		"Worlds/keep-world.wld":    "world",
		"keep-root-world.wld":      "root-world",
	} {
		contents, err := os.ReadFile(filepath.Join(targetDir, relativePath))
		if err != nil || string(contents) != want {
			t.Fatalf("retained data %s=%q err=%v, want %q", relativePath, string(contents), err, want)
		}
	}
	for _, relativePath := range []string{"TShock.Server", ".tshock_version", "program-not-user-data.bin"} {
		if _, err := os.Stat(filepath.Join(targetDir, relativePath)); !os.IsNotExist(err) {
			t.Fatalf("program metadata %s survived keep-data uninstall, stat err=%v", relativePath, err)
		}
	}
	if entries, err := os.ReadDir(root); err != nil {
		t.Fatalf("read install parent: %v", err)
	} else {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".tshock-keep-data-") {
				t.Fatalf("temporary/rollback directory leaked: %s", entry.Name())
			}
		}
	}
}

func TestTShock5DisposableInstallUpgradeAndFailureMatrix(t *testing.T) {
	t.Setenv("DOWNLOAD_RETRIES", "0")
	t.Setenv("DOWNLOAD_TIMEOUT", "5")

	validArchive := makeTShockTestArchive(t, map[string]string{
		"TShock.Server":                     "new-tshock5-core",
		"ServerPlugins/TShockAPI.dll":       "new-api",
		"ServerPlugins/TShockAPI.deps.json": `{"runtimeTarget":{}}`,
		"TShock.version.txt":                "5.2.4\n",
	})
	server := serveTShockTestArchive(validArchive)
	t.Cleanup(server.Close)

	newInstall := func(t *testing.T, targetDir string, version string, archiveURL string, replace func(string, string) error) error {
		t.Helper()
		return installTShockServerAtomicallyWithHooks(
			"tshock5", archiveURL, version, targetDir, func(string, int) {}, tshockInstallHooks{
				downloadAndExtract:  downloadAndExtractGamePackage,
				finalizePrepared:    tshockContractFinalize,
				validateStaged:      validateTShockStageWithoutRuntime,
				writeVersionMarker:  writeInstalledVersionMarker,
				writeCompleteMarker: writeTShockInstallCompleteMarker,
				replaceDirectory:    replace,
			},
		)
	}

	t.Run("new install publishes a complete TShock 5 tree", func(t *testing.T) {
		root := t.TempDir()
		targetDir := filepath.Join(root, "tshock")
		if err := newInstall(t, targetDir, "5.2.4", server.URL, replaceTShockInstallationDirectory); err != nil {
			t.Fatalf("new TShock 5 install: %v", err)
		}
		assertTShockInstalledTree(t, targetDir, "new-tshock5-core", "5.2.4")
		assertNoTShockTemporaryDirectories(t, root)
	})

	t.Run("upgrade preserves user data and replaces only program files", func(t *testing.T) {
		root := t.TempDir()
		targetDir := filepath.Join(root, "tshock")
		for _, dir := range []string{filepath.Join(targetDir, "ServerPlugins"), filepath.Join(targetDir, "tshock"), filepath.Join(targetDir, "Worlds")} {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatalf("create existing data directory %s: %v", dir, err)
			}
		}
		for relativePath, contents := range map[string]string{
			"TShock.Server":            "old-tshock5-core",
			"ServerPlugins/KeepMe.dll": "user-plugin",
			"tshock/tshock.sqlite":     "user-database",
			"Worlds/keep.wld":          "user-world",
			"keep-root.wld":            "root-world",
			"old-program.bin":          "must-not-survive",
			".tshock_version":          "5.1.0",
		} {
			if err := os.WriteFile(filepath.Join(targetDir, relativePath), []byte(contents), 0644); err != nil {
				t.Fatalf("write existing %s: %v", relativePath, err)
			}
		}

		if err := newInstall(t, targetDir, "5.2.4", server.URL, replaceTShockInstallationDirectory); err != nil {
			t.Fatalf("upgrade TShock 5: %v", err)
		}
		assertTShockInstalledTree(t, targetDir, "new-tshock5-core", "5.2.4")
		for relativePath, want := range map[string]string{
			"ServerPlugins/KeepMe.dll": "user-plugin",
			"tshock/tshock.sqlite":     "user-database",
			"Worlds/keep.wld":          "user-world",
			"keep-root.wld":            "root-world",
		} {
			assertTShockFileContent(t, filepath.Join(targetDir, relativePath), want)
		}
		if _, err := os.Stat(filepath.Join(targetDir, "old-program.bin")); !os.IsNotExist(err) {
			t.Fatalf("old program file survived upgrade, stat err=%v", err)
		}
		assertNoTShockTemporaryDirectories(t, root)
	})

	t.Run("incomplete package leaves the old installation untouched", func(t *testing.T) {
		root := t.TempDir()
		targetDir := filepath.Join(root, "tshock")
		if err := os.MkdirAll(filepath.Join(targetDir, "ServerPlugins"), 0755); err != nil {
			t.Fatalf("create old installation: %v", err)
		}
		for relativePath, contents := range map[string]string{
			"TShock.Server":            "old-core",
			"ServerPlugins/KeepMe.dll": "old-plugin",
			"tshock.sqlite":            "old-db",
			".tshock_version":          "5.1.0",
		} {
			if err := os.WriteFile(filepath.Join(targetDir, relativePath), []byte(contents), 0644); err != nil {
				t.Fatalf("write old installation %s: %v", relativePath, err)
			}
		}
		incompleteArchive := makeTShockTestArchive(t, map[string]string{
			"TShock.Server":               "incomplete-core",
			"ServerPlugins/TShockAPI.dll": "incomplete-api",
			"TShock.version.txt":          "5.2.4\n",
		})
		incompleteServer := serveTShockTestArchive(incompleteArchive)
		t.Cleanup(incompleteServer.Close)

		err := newInstall(t, targetDir, "5.2.4", incompleteServer.URL, replaceTShockInstallationDirectory)
		if err == nil || !strings.Contains(err.Error(), "核心插件文件") {
			t.Fatalf("incomplete package error=%v, want core-file validation failure", err)
		}
		assertTShockFileContent(t, filepath.Join(targetDir, "TShock.Server"), "old-core")
		assertTShockFileContent(t, filepath.Join(targetDir, "ServerPlugins", "KeepMe.dll"), "old-plugin")
		assertTShockFileContent(t, filepath.Join(targetDir, "tshock.sqlite"), "old-db")
		assertNoTShockTemporaryDirectories(t, root)
	})

	t.Run("publish failure rolls the old directory back", func(t *testing.T) {
		root := t.TempDir()
		targetDir := filepath.Join(root, "tshock")
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			t.Fatalf("create old target: %v", err)
		}
		if err := os.WriteFile(filepath.Join(targetDir, "TShock.Server"), []byte("old-core"), 0755); err != nil {
			t.Fatalf("write old core: %v", err)
		}
		if err := os.WriteFile(filepath.Join(targetDir, "sentinel.db"), []byte("must-survive"), 0644); err != nil {
			t.Fatalf("write sentinel: %v", err)
		}

		renameCalls := 0
		failingReplace := func(stageDir, target string) error {
			return replaceTShockInstallationDirectoryWithOps(stageDir, target, func(src, dst string) error {
				renameCalls++
				if renameCalls == 2 {
					return errors.New("injected TShock publish failure")
				}
				return os.Rename(src, dst)
			}, os.RemoveAll)
		}

		err := newInstall(t, targetDir, "5.2.4", server.URL, failingReplace)
		if err == nil || !strings.Contains(err.Error(), "替换 TShock 安装目录失败") {
			t.Fatalf("publish failure error=%v", err)
		}
		if renameCalls != 3 {
			t.Fatalf("rename calls=%d, want publish failure plus rollback", renameCalls)
		}
		assertTShockFileContent(t, filepath.Join(targetDir, "TShock.Server"), "old-core")
		assertTShockFileContent(t, filepath.Join(targetDir, "sentinel.db"), "must-survive")
		assertNoTShockTemporaryDirectories(t, root)
	})
}

func TestTShockReinstallKeepsBuiltInsFromNewArchive(t *testing.T) {
	for _, tc := range []struct {
		name       string
		oldVersion string
	}{
		{"incomplete TShock 5 replaced by TShock 6", "5.2.4"},
		{"incomplete older TShock 6 replaced by TShock 6", "6.1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			targetDir := filepath.Join(root, "tshock")
			writeFiles := func(dir string, files map[string]string) error {
				for filename, contents := range files {
					path := filepath.Join(dir, filename)
					if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
						return err
					}
					if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
						return err
					}
				}
				return nil
			}
			userFiles := map[string]string{
				"ServerPlugins/KeepMe.dll":         "custom plugin",
				"ServerPlugins/shared/KeepMe.json": "custom plugin config",
				"tshock/tshock.sqlite":             "database",
				"Worlds/keep.wld":                  "world",
			}
			if err := writeFiles(targetDir, userFiles); err != nil {
				t.Fatal(err)
			}
			if err := writeFiles(targetDir, map[string]string{
				"ServerPlugins/TShockAPI.dll":        "old API",
				"ServerPlugins/TShockAPI.deps.json":  issue2TShockManifest(tc.oldVersion),
				"ServerPlugins/TShockAPI.pdb":        "obsolete debug symbols",
				"ServerPlugins/shared/built-in.json": "old archive file",
			}); err != nil {
				t.Fatal(err)
			}
			archiveFiles := map[string]string{
				"TShock.Server":                      "new host",
				"TShock.version.txt":                 "6.2.1",
				"ServerPlugins/TShockAPI.dll":        "new API",
				"ServerPlugins/TShockAPI.deps.json":  issue2TShockManifest("6.2.1"),
				"ServerPlugins/shared/built-in.json": "new archive file",
			}

			if err := installTShockServerAtomicallyWithHooks("tshock6", "unused", "6.2.1", targetDir, func(string, int) {}, tshockInstallHooks{
				downloadAndExtract: func(_, _, dir string, _ func(string, int)) error {
					return writeFiles(dir, archiveFiles)
				},
				finalizePrepared:    tshockContractFinalize,
				validateStaged:      validateTShockStageWithoutRuntime,
				writeVersionMarker:  writeInstalledVersionMarker,
				writeCompleteMarker: writeTShockInstallCompleteMarker,
				replaceDirectory:    replaceTShockInstallationDirectory,
			}); err != nil {
				t.Fatalf("reinstall TShock 6: %v", err)
			}

			for filename, contents := range archiveFiles {
				assertTShockFileContent(t, filepath.Join(targetDir, filename), contents)
			}
			for filename, contents := range userFiles {
				assertTShockFileContent(t, filepath.Join(targetDir, filename), contents)
			}
			if _, err := os.Stat(filepath.Join(targetDir, "ServerPlugins", "TShockAPI.pdb")); !os.IsNotExist(err) {
				t.Fatalf("obsolete debug symbols survived: %v", err)
			}
			assertTShockFileContent(t, filepath.Join(targetDir, tshockInstallCompleteMarker), "6.2.1")
			assertNoTShockTemporaryDirectories(t, root)
		})
	}
}

func TestTShock5DisposableArchiveExtractionUsesLocalHTTPFixture(t *testing.T) {
	t.Setenv("DOWNLOAD_RETRIES", "0")
	t.Setenv("DOWNLOAD_TIMEOUT", "5")
	archive := makeTShockTestArchive(t, map[string]string{
		"TShock.Server":                     "archive-core",
		"ServerPlugins/TShockAPI.dll":       "archive-api",
		"ServerPlugins/TShockAPI.deps.json": `{"runtimeTarget":{}}`,
		"TShock.version.txt":                "5.2.4\n",
	})
	server := serveTShockTestArchive(archive)
	t.Cleanup(server.Close)
	stageDir := t.TempDir()
	if err := downloadAndExtractGamePackage("tshock5", server.URL, stageDir, func(string, int) {}); err != nil {
		t.Fatalf("download/extract local TShock 5 archive: %v", err)
	}
	assertTShockFileContent(t, filepath.Join(stageDir, "TShock.Server"), "archive-core")
	assertTShockFileContent(t, filepath.Join(stageDir, "ServerPlugins", "TShockAPI.dll"), "archive-api")
	if _, err := os.Stat(filepath.Join(stageDir, "download.zip")); !os.IsNotExist(err) {
		t.Fatalf("download archive was not cleaned up, stat err=%v", err)
	}
}

func tshockContractFinalize(_ string, _ string, _ string, _ string, _ func(string, int)) error {
	return nil
}

func validateTShockStageWithoutRuntime(stageDir, expectedMajor string) error {
	if err := validateTShockCoreFiles(stageDir); err != nil {
		return err
	}
	detection := detectInstalledTShockVersion(stageDir)
	if !detection.Detected || detection.Version != expectedMajor {
		return fmt.Errorf("expected TShock %s, got %s", expectedMajor, detection.Version)
	}
	return nil
}

func makeTShockTestArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for name, contents := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create archive entry %s: %v", name, err)
		}
		if _, err := entry.Write([]byte(contents)); err != nil {
			t.Fatalf("write archive entry %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close TShock archive: %v", err)
	}
	return data.Bytes()
}

func serveTShockTestArchive(archive []byte) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(archive)
	}))
}

func assertTShockInstalledTree(t *testing.T, targetDir, core, version string) {
	t.Helper()
	assertTShockFileContent(t, filepath.Join(targetDir, "TShock.Server"), core)
	assertTShockFileContent(t, filepath.Join(targetDir, "ServerPlugins", "TShockAPI.dll"), "new-api")
	assertTShockFileContent(t, filepath.Join(targetDir, "ServerPlugins", "TShockAPI.deps.json"), `{"runtimeTarget":{}}`)
	assertTShockFileContent(t, filepath.Join(targetDir, ".tshock_version"), version)
	assertTShockFileContent(t, filepath.Join(targetDir, tshockInstallCompleteMarker), version)
}

func assertTShockFileContent(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if strings.TrimSpace(string(data)) != strings.TrimSpace(want) {
		t.Fatalf("%s=%q, want %q", path, string(data), want)
	}
}

func assertNoTShockTemporaryDirectories(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read TShock install parent: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tshock-stage-") || strings.HasPrefix(entry.Name(), ".tshock-previous-") {
			t.Fatalf("TShock temporary/rollback directory leaked: %s", entry.Name())
		}
	}
}
