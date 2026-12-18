package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The .NET and upload messages tell the user that a setting newly added to
// .env takes effect on the next attempt without restarting the panel (which
// would stop every running room), and that changing a value the panel has
// already read does need a restart. These tests pin both halves for
// TR_PANEL_DOTNET_PROXY, TR_PANEL_DOTNET_INSTALL_TIMEOUT and MOD_UPLOAD_MAX_MB,
// like config/config_dotenv_reload_test.go does for STEAM_API_KEY.

// useDotEnvDir runs the test in a directory whose .env the panel reads, with
// the given variables absent from the process environment.
func useDotEnvDir(t *testing.T, unset ...string) func(content string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for _, name := range unset {
		// t.Setenv restores the original value, including one godotenv sets.
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("unset %s: %v", name, err)
		}
	}
	return func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o600); err != nil {
			t.Fatalf("write .env: %v", err)
		}
	}
}

func TestDotNetInstallPicksUpSettingsAddedToDotEnvWithoutRestart(t *testing.T) {
	writeDotEnv := useDotEnvDir(t, dotNetProxyEnv, dotNetInstallTimeoutEnv)
	writeDotEnv("PORT=8800\n")
	runner, err := newDotNetPackageCommandRunner("tshock6", "install", fakeManualCommand)
	if err != nil || runner.proxy != "" || runner.budget != defaultDotNetInstallBudget {
		t.Fatalf("runner before the settings = %+v, %v", runner, err)
	}

	// Added after the panel started, as budgetExceeded suggests.
	writeDotEnv("PORT=8800\n" + dotNetProxyEnv + "=http://127.0.0.1:7890\n" + dotNetInstallTimeoutEnv + "=60m\n")
	runner, err = newDotNetPackageCommandRunner("tshock6", "install", fakeManualCommand)
	if err != nil || runner.proxy != "http://127.0.0.1:7890" || runner.budget != 60*time.Minute {
		t.Fatalf("runner after adding the settings: proxy=%q budget=%s err=%v; want them applied without a restart", runner.proxy, runner.budget, err)
	}

	// A value the panel has already read only changes with a restart.
	writeDotEnv("PORT=8800\n" + dotNetProxyEnv + "=http://127.0.0.1:8888\n" + dotNetInstallTimeoutEnv + "=90m\n")
	runner, err = newDotNetPackageCommandRunner("tshock6", "repair", fakeManualCommand)
	if err != nil || runner.proxy != "http://127.0.0.1:7890" || runner.budget != 60*time.Minute {
		t.Fatalf("runner after changing the settings: proxy=%q budget=%s err=%v; want the values read first", runner.proxy, runner.budget, err)
	}

	message := runner.budgetExceeded("安装 .NET 9.0 Runtime").Error()
	for _, want := range []string{"保存后直接重试", "新添加的设置不需要重启面板", "修改或删除面板已经读取过的设置，要重启面板才生效", "会停止运行中的房间"} {
		if !strings.Contains(message, want) {
			t.Fatalf("budget message %q does not contain %q", message, want)
		}
	}
	if strings.Contains(message, "重启面板后重试") {
		t.Fatalf("budget message still asks for a restart before every retry: %q", message)
	}
}

func TestUploadModPicksUpALimitAddedToDotEnvWithoutRestart(t *testing.T) {
	modDir := useModUploadDataDir(t)
	writeDotEnv := useDotEnvDir(t, "MOD_UPLOAD_MAX_MB")
	twoMiB := "TMOD" + strings.Repeat("z", 2<<20-4)
	upload := func() *httptest.ResponseRecorder {
		t.Helper()
		body, contentType := modUploadBody(t, modUploadField{name: "file", fileName: "Big.tmod", content: twoMiB})
		request := httptest.NewRequest(http.MethodPost, "/mods/upload", bytes.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		return serveModUpload(request)
	}

	writeDotEnv("MOD_UPLOAD_MAX_MB=1\n")
	payload := assertModUploadError(t, upload(), http.StatusRequestEntityTooLarge, "MOD_UPLOAD_TOO_LARGE")
	if !strings.Contains(payload.Error, "1 MiB") || !strings.Contains(payload.Error, "重启面板") {
		t.Fatalf("too-large error %q, want the 1 MiB limit read from .env and a restart to change it", payload.Error)
	}
	assertModLibrary(t, modDir, map[string]string{})

	// Raising the value the panel has already read does not apply before a restart.
	writeDotEnv("MOD_UPLOAD_MAX_MB=4\n")
	assertModUploadError(t, upload(), http.StatusRequestEntityTooLarge, "MOD_UPLOAD_TOO_LARGE")
}

func TestModUploadTooLargeMessageSaysWhetherARestartIsNeeded(t *testing.T) {
	t.Setenv("MOD_UPLOAD_MAX_MB", "")
	if err := os.Unsetenv("MOD_UPLOAD_MAX_MB"); err != nil {
		t.Fatal(err)
	}
	message := modUploadTooLargeMessage(1024 << 20)
	for _, want := range []string{"1024 MiB", "添加一行 MOD_UPLOAD_MAX_MB=", "例如 2048", "不需要重启面板"} {
		if !strings.Contains(message, want) {
			t.Fatalf("message without a configured limit %q does not contain %q", message, want)
		}
	}

	t.Setenv("MOD_UPLOAD_MAX_MB", "2048")
	message = modUploadTooLargeMessage(2048 << 20)
	if !strings.Contains(message, "调大 MOD_UPLOAD_MAX_MB 后重启面板") || !strings.Contains(message, "会停止运行中的房间") {
		t.Fatalf("message with a configured limit %q must ask for a restart and say what it stops", message)
	}
}
