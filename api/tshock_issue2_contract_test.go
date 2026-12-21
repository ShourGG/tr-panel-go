package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"terraria-panel/config"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestIssue2TShockStateMatrix(t *testing.T) {
	previousRuntime := tshockRuntimeInstalled
	tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) { return true, nil }
	t.Cleanup(func() { tshockRuntimeInstalled = previousRuntime })

	// The folders the panel itself creates in servers/tshock at startup.
	panelScaffold := map[string]string{"ServerPlugins/": "", "logs/": "", "backups/": ""}
	// What a keep-data uninstall leaves behind (see uninstallTShockKeepData).
	keptData := map[string]string{
		"ServerPlugins/CustomPlugin.dll": "custom", "tshock/tshock.sqlite": "users", "tshock/config.json": "{}",
		"Worlds/": "", "Kept.wld": "world", "logs/plugin-server.log": "log", "backups/": "",
	}
	tests := []struct {
		name, marker, completion, manifestVersion, official, state, version, otherState string
		directory, binary, plugins, runtimeMissing                                      bool
		extra                                                                           map[string]string
	}{
		{name: "missing", state: "not-installed", version: "unknown", otherState: "not-installed"},
		// The panel creates servers/tshock at startup; an empty directory is not a
		// leftover of a failed install.
		{name: "empty", directory: true, state: "not-installed", version: "unknown", otherState: "not-installed"},
		{name: "panel-scaffold", directory: true, extra: panelScaffold, state: "not-installed", version: "unknown", otherState: "not-installed"},
		{name: "panel-scaffold-with-logs", directory: true, extra: map[string]string{"ServerPlugins/": "", "logs/plugin-server.log": "log"}, state: "not-installed", version: "unknown", otherState: "not-installed"},
		{name: "data-kept-after-keep-data-uninstall", directory: true, extra: keptData, state: "data-kept", version: "unknown", otherState: "data-kept"},
		{name: "data-kept-world-only", directory: true, extra: map[string]string{"Kept.WLD": "world"}, state: "data-kept", version: "unknown", otherState: "data-kept"},
		{name: "kept-data-beside-official-plugin", directory: true, extra: map[string]string{"tshock/tshock.sqlite": "users", "ServerPlugins/TShockAPI.dll": "api"}, state: "incomplete", version: "unknown", otherState: "incomplete"},
		{name: "kept-data-beside-unknown-file", directory: true, extra: map[string]string{"tshock/tshock.sqlite": "users", "OTAPI.dll": "otapi"}, state: "incomplete", version: "unknown", otherState: "incomplete"},
		{name: "marker-only", directory: true, marker: "5.2.4", state: "incomplete", version: "unknown", otherState: "incomplete"},
		{name: "kept-data-with-marker", directory: true, extra: keptData, marker: "5.2.4", state: "incomplete", version: "unknown", otherState: "incomplete"},
		{name: "incomplete-v5", directory: true, binary: true, marker: "5.2.4", state: "incomplete", version: "5", otherState: "incomplete"},
		{name: "full-v5", directory: true, binary: true, plugins: true, marker: "5.2.4", completion: "5.2.4", manifestVersion: "5.2.4", state: "installed", version: "5", otherState: "conflict"},
		{name: "full-v5-missing-runtime", directory: true, binary: true, plugins: true, runtimeMissing: true, marker: "5.2.4", completion: "5.2.4", manifestVersion: "5.2.4", state: "runtime-missing", version: "5", otherState: "conflict"},
		{name: "full-v6", directory: true, binary: true, plugins: true, marker: "6.2.1", completion: "6.2.1", manifestVersion: "6.2.1", state: "installed", version: "6", otherState: "conflict"},
		{name: "upstream-v5-no-panel-marker", directory: true, binary: true, plugins: true, manifestVersion: "5.2.4", state: "legacy-installed", version: "5", otherState: "conflict"},
		{name: "upstream-v6-no-panel-marker", directory: true, binary: true, plugins: true, manifestVersion: "6.2.1", state: "legacy-installed", version: "6", otherState: "conflict"},
		{name: "upstream-v6-stale-v5-panel-markers", directory: true, binary: true, plugins: true, marker: "5.2.4", completion: "5.2.4", manifestVersion: "6.2.1", state: "legacy-installed", version: "6", otherState: "conflict"},
		{name: "contradictory-panel-markers-without-upstream-version", directory: true, binary: true, plugins: true, marker: "5.2.4", completion: "6.2.1", state: "unverified", version: "unknown", otherState: "unverified"},
		{name: "contradictory-upstream-versions", directory: true, binary: true, plugins: true, marker: "5.2.4", manifestVersion: "6.2.1", official: "5.2.4", state: "unverified", version: "unknown", otherState: "unverified"},
		{name: "outdated-completion-for-same-major", directory: true, binary: true, plugins: true, marker: "6.1.0", completion: "6.1.0", manifestVersion: "6.2.1", state: "legacy-installed", version: "6", otherState: "conflict"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tshockDir := filepath.Join(t.TempDir(), "tshock")
			if test.directory {
				if err := os.Mkdir(tshockDir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if test.plugins {
				writeTShockCoreFiles(t, tshockDir)
			} else if test.binary {
				if err := os.WriteFile(filepath.Join(tshockDir, "TShock.Server"), []byte("binary"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			for name, contents := range test.extra {
				path := filepath.Join(tshockDir, filepath.FromSlash(strings.TrimSuffix(name, "/")))
				if strings.HasSuffix(name, "/") {
					if err := os.MkdirAll(path, 0755); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
					t.Fatal(err)
				}
			}
			files := map[string]string{".tshock_version": test.marker, tshockInstallCompleteMarker: test.completion, "TShock.version.txt": test.official}
			if test.manifestVersion != "" {
				files["ServerPlugins/TShockAPI.deps.json"] = issue2TShockManifest(test.manifestVersion)
			}
			for name, contents := range files {
				if contents == "" {
					continue
				}
				if err := os.WriteFile(filepath.Join(tshockDir, name), []byte(contents), 0644); err != nil {
					t.Fatal(err)
				}
			}

			tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) { return !test.runtimeMissing, nil }
			got := inspectTShockInstallation(tshockDir)
			wantInstalled := test.state == "installed" || test.state == "legacy-installed"
			if got.State != test.state || got.Version != test.version || got.Installed != wantInstalled || got.Complete != (test.state == "installed") {
				t.Errorf("installation = %#v, want state %q, version %q, installed %v", got, test.state, test.version, wantInstalled)
			}
			other := "6"
			if test.version == "6" {
				other = "5"
			}
			if projected := tshockInstallationForTarget(got, other); projected.State != test.otherState {
				t.Errorf("card for TShock %s = %#v, want state %q", other, projected, test.otherState)
			}
		})
	}
}

func TestIssue2TShockVersionEndpointUsesInstalledEvidence(t *testing.T) {
	serversBefore := config.ServersDir
	config.ServersDir = t.TempDir()
	t.Cleanup(func() { config.ServersDir = serversBefore })
	tshockDir := filepath.Join(config.ServersDir, "tshock")
	if err := os.Mkdir(tshockDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tshockDir, ".tshock_version"), []byte("5.2.4"), 0644); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	DetectTShockVersion(c)
	var got struct {
		Data struct {
			Version           string
			Detected          bool
			InstallationState string
		}
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || got.Data.Version != "unknown" || got.Data.Detected || got.Data.InstallationState != "incomplete" {
		t.Fatalf("marker-only endpoint = %s", recorder.Body.String())
	}
}

func TestIssue2TShockArchiveValidationIgnoresMisleadingPanelMarker(t *testing.T) {
	dir := t.TempDir()
	writeTShockCoreFiles(t, dir)
	if err := os.WriteFile(filepath.Join(dir, ".tshock_version"), []byte("6.2.1"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ServerPlugins", "TShockAPI.deps.json"), []byte(issue2TShockManifest("5.2.4")), 0644); err != nil {
		t.Fatal(err)
	}

	// The archive's own version must be checked before any runtime probes.
	err := validateStagedTShockInstallation(dir, "6")
	if err == nil || !strings.Contains(err.Error(), "实际检测为 5") {
		t.Fatalf("wrong archive passed package identity validation or failed later: %v", err)
	}
}

// The target and project keys follow the public TShock 5.2.4 and 6.2.1 artifacts.
func issue2TShockManifest(version string) string {
	target := ".NETCoreApp,Version=v6.0"
	if strings.HasPrefix(version, "6.") {
		target = ".NETCoreApp,Version=v9.0"
	}
	entry := "TShockAPI/" + version
	return "{\"runtimeTarget\":{\"name\":\"" + target + "\"},\"targets\":{\"" + target + "\":{\"" + entry + "\":{\"runtime\":{\"TShockAPI.dll\":{}}}}},\"libraries\":{\"" + entry + "\":{\"type\":\"project\"}}}"
}
