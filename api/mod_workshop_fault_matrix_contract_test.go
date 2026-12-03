package api

// These tests run the asynchronous InstallMod path against a disposable
// SteamCMD helper process. They intentionally do not contact Steam or reuse a
// panel data directory. The helper creates only the fixture requested by the
// test, which makes partial downloads and process failures reproducible.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

const (
	modFaultHelperEnv       = "TR_PANEL_WORKSHOP_FAULT_HELPER"
	modFaultHelperModeEnv   = "TR_PANEL_WORKSHOP_FAULT_MODE"
	modFaultHelperRootEnv   = "TR_PANEL_WORKSHOP_FAULT_ROOT"
	modFaultHelperIDEnv     = "TR_PANEL_WORKSHOP_FAULT_ID"
	modFaultHelperProcessID = "TestModWorkshopFaultMatrixHelperProcess"
)

// TestModWorkshopFaultMatrixHelperProcess is invoked in a child test process
// by the asynchronous InstallMod contracts below. It must remain a no-op when
// the marker environment variable is absent so normal test runs are unchanged.
func TestModWorkshopFaultMatrixHelperProcess(t *testing.T) {
	if os.Getenv(modFaultHelperEnv) != "1" {
		return
	}

	root := os.Getenv(modFaultHelperRootEnv)
	id := os.Getenv(modFaultHelperIDEnv)
	mode := os.Getenv(modFaultHelperModeEnv)
	sourceDir := filepath.Join(root, "steamcmd", "steamapps", "workshop", "content", TMODLOADER_APPID, id)
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		fmt.Fprintln(os.Stderr, "fixture mkdir failed:", err)
		os.Exit(31)
	}

	switch mode {
	case "nonzero":
		_ = os.WriteFile(filepath.Join(sourceDir, "RecipeBrowser.tmod"), []byte("partial payload"), 0644)
		fmt.Fprintln(os.Stdout, "Downloading item", id)
		fmt.Fprintln(os.Stderr, "ERROR: Workshop item failed (fixture)")
		os.Exit(23)
	case "timeout":
		_ = os.WriteFile(filepath.Join(sourceDir, "RecipeBrowser.tmod"), []byte("partial payload"), 0644)
		fmt.Fprintln(os.Stdout, "Downloading item", id)
		fmt.Fprintln(os.Stderr, "waiting for Steam Workshop (fixture)")
		time.Sleep(10 * time.Second)
		return
	case "empty":
		if err := os.WriteFile(filepath.Join(sourceDir, "RecipeBrowser.tmod"), nil, 0644); err != nil {
			fmt.Fprintln(os.Stderr, "empty fixture write failed:", err)
			os.Exit(32)
		}
		fmt.Fprintln(os.Stdout, "Success. Downloaded item", id)
		return
	case "success":
		payload := []byte("valid Recipe Browser fixture payload")
		if err := os.WriteFile(filepath.Join(sourceDir, "RecipeBrowser.tmod"), payload, 0644); err != nil {
			fmt.Fprintln(os.Stderr, "success fixture write failed:", err)
			os.Exit(33)
		}
		fmt.Fprintln(os.Stdout, "Success. Downloaded item", id)
		return
	case "retry-success":
		marker := filepath.Join(root, ".steamcmd-retry-"+id)
		if _, err := os.Stat(marker); os.IsNotExist(err) {
			if err := os.WriteFile(marker, []byte("first attempt failed"), 0644); err != nil {
				fmt.Fprintln(os.Stderr, "retry marker write failed:", err)
				os.Exit(35)
			}
			fmt.Fprintln(os.Stdout, "Downloading item", id)
			fmt.Fprintln(os.Stdout, "ERROR! Download item", id, "failed (I/O Operation Failed).")
			return
		}
		payload := []byte("valid Recipe Browser fixture payload")
		if err := os.WriteFile(filepath.Join(sourceDir, "RecipeBrowser.tmod"), payload, 0644); err != nil {
			fmt.Fprintln(os.Stderr, "retry success fixture write failed:", err)
			os.Exit(36)
		}
		fmt.Fprintln(os.Stdout, "Success. Downloaded item", id)
		return
	default:
		fmt.Fprintln(os.Stderr, "unknown fixture mode:", mode)
		os.Exit(34)
	}
}

func resetModFaultState(t *testing.T) {
	t.Helper()
	downloadingMutex.Lock()
	oldDownloading := downloadingMods
	oldProgress := modDownloadProgress
	downloadingMods = make(map[string]bool)
	modDownloadProgress = make(map[string]*models.DownloadProgress)
	downloadingMutex.Unlock()
	t.Cleanup(func() {
		downloadingMutex.Lock()
		downloadingMods = oldDownloading
		modDownloadProgress = oldProgress
		downloadingMutex.Unlock()
	})
}

func setupModFaultFixture(t *testing.T, workshopID string) (dataDir, modDir, sourceDir string) {
	t.Helper()
	oldDataDir := config.DataDir
	dataDir = t.TempDir()
	config.DataDir = dataDir
	t.Cleanup(func() { config.DataDir = oldDataDir })

	steamcmdDir, launcherPath, runtimePath := getSteamCMDPaths()
	if err := os.MkdirAll(filepath.Dir(launcherPath), 0755); err != nil {
		t.Fatalf("create fake SteamCMD directory: %v", err)
	}
	if err := os.WriteFile(launcherPath, []byte("fixture"), 0644); err != nil {
		t.Fatalf("write fake SteamCMD launcher: %v", err)
	}
	if runtimePath != launcherPath {
		if err := os.MkdirAll(filepath.Dir(runtimePath), 0755); err != nil {
			t.Fatalf("create fake SteamCMD runtime directory: %v", err)
		}
		if err := os.WriteFile(runtimePath, []byte("fixture"), 0644); err != nil {
			t.Fatalf("write fake SteamCMD runtime: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(steamcmdDir, steamCMDReadyMarkerName), []byte("fixture"), 0644); err != nil {
		t.Fatalf("write fake SteamCMD ready marker: %v", err)
	}

	modDir = filepath.Join(dataDir, "tModLoader", "Mods")
	if err := os.MkdirAll(modDir, 0755); err != nil {
		t.Fatalf("create MOD directory: %v", err)
	}
	sourceDir = filepath.Join(steamcmdDir, "steamapps", "workshop", "content", TMODLOADER_APPID, workshopID)
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("create Workshop source directory: %v", err)
	}
	return dataDir, modDir, sourceDir
}

func useModFaultHelper(t *testing.T, dataDir, workshopID, mode string) {
	t.Helper()
	oldFactory := modSteamCMDCommandContext
	t.Setenv(modFaultHelperEnv, "1")
	t.Setenv(modFaultHelperRootEnv, dataDir)
	t.Setenv(modFaultHelperIDEnv, workshopID)
	t.Setenv(modFaultHelperModeEnv, mode)
	modSteamCMDCommandContext = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run="+modFaultHelperProcessID, "--")
		cmd.Env = append(os.Environ(),
			modFaultHelperEnv+"=1",
			modFaultHelperRootEnv+"="+dataDir,
			modFaultHelperIDEnv+"="+workshopID,
			modFaultHelperModeEnv+"="+mode,
		)
		return cmd
	}
	t.Cleanup(func() { modSteamCMDCommandContext = oldFactory })
}

func invokeInstallModFixture(t *testing.T, workshopID string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	body := fmt.Sprintf(`{"workshopId":%q,"name":"Recipe Browser"}`, workshopID)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/mods", strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	InstallMod(ctx)
	return recorder
}

func readModProgress(id string) (models.DownloadProgress, bool, bool) {
	downloadingMutex.RLock()
	defer downloadingMutex.RUnlock()
	item, exists := modDownloadProgress[id]
	if !exists || item == nil {
		return models.DownloadProgress{}, false, downloadingMods[id]
	}
	return *item, true, downloadingMods[id]
}

func waitModProgress(t *testing.T, id, status string, timeout time.Duration) models.DownloadProgress {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		item, exists, _ := readModProgress(id)
		if exists && item.Status == status {
			return item
		}
		time.Sleep(5 * time.Millisecond)
	}
	item, exists, active := readModProgress(id)
	t.Fatalf("MOD %s did not reach status %q (exists=%v active=%v item=%+v)", id, status, exists, active, item)
	return models.DownloadProgress{}
}

func waitModInactiveAndCleaned(t *testing.T, id string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_, exists, active := readModProgress(id)
		if !active && !exists {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	item, exists, active := readModProgress(id)
	t.Fatalf("MOD %s state was not cleaned (exists=%v active=%v item=%+v)", id, exists, active, item)
}

func assertNoModReplacementArtifacts(t *testing.T, modDir string) {
	t.Helper()
	entries, err := os.ReadDir(modDir)
	if err != nil {
		t.Fatalf("read MOD directory: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".mod-copy-") || strings.HasPrefix(entry.Name(), ".mod-backup-") {
			t.Fatalf("replacement artifact remains: %s", entry.Name())
		}
	}
}

func assertExistingModPayload(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read MOD target %s: %v", path, err)
	}
	if string(data) != want {
		t.Fatalf("MOD target=%s, want %q", data, want)
	}
}

func TestWorkshopFaultMatrixRejectsInvalidWorkshopID(t *testing.T) {
	resetModFaultState(t)
	for _, id := range []string{"", "12345", "2619954303/../../etc", "https://example.test/item"} {
		t.Run(strings.ReplaceAll(id, "/", "_"), func(t *testing.T) {
			requestID := id
			if requestID == "" {
				requestID = "<empty>"
			}
			recorder := invokeInstallModFixture(t, id)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("invalid Workshop ID %q status=%d body=%s", requestID, recorder.Code, recorder.Body.String())
			}
			if strings.Contains(recorder.Body.String(), "SteamCMD") {
				t.Fatalf("invalid ID reached SteamCMD path: %s", recorder.Body.String())
			}
		})
	}
}

func TestWorkshopFaultMatrixAsyncSteamCMDFailures(t *testing.T) {
	oldCleanupDelay := modProgressCleanupDelay
	modProgressCleanupDelay = 200 * time.Millisecond
	t.Cleanup(func() { modProgressCleanupDelay = oldCleanupDelay })

	cases := []struct {
		name        string
		mode        string
		wantMessage string
		timeout     time.Duration
	}{
		// A race-instrumented child test binary can take just over one second
		// to start on Linux; keep the fixture timeout bounded without turning
		// normal helper startup into a false SteamCMD timeout.
		{name: "nonzero exit with stderr", mode: "nonzero", wantMessage: "Workshop item failed", timeout: 3 * time.Second},
		{name: "command timeout", mode: "timeout", wantMessage: "SteamCMD 下载超时", timeout: 80 * time.Millisecond},
		{name: "empty download artifact", mode: "empty", wantMessage: "MOD 源文件为空", timeout: 3 * time.Second},
	}
	for index, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			resetModFaultState(t)
			id := fmt.Sprintf("26199543%02d", index+10)
			dataDir, modDir, _ := setupModFaultFixture(t, id)
			target := filepath.Join(modDir, "RecipeBrowser.tmod")
			if err := os.WriteFile(target, []byte("previous payload"), 0644); err != nil {
				t.Fatalf("write existing target: %v", err)
			}
			useModFaultHelper(t, dataDir, id, current.mode)
			oldTimeout := modSteamCMDTimeout
			modSteamCMDTimeout = current.timeout
			t.Cleanup(func() { modSteamCMDTimeout = oldTimeout })

			recorder := invokeInstallModFixture(t, id)
			if recorder.Code != http.StatusOK {
				t.Fatalf("InstallMod accepted status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			started := time.Now()
			item := waitModProgress(t, id, "failed", 5*time.Second)
			if !strings.Contains(item.Message, current.wantMessage) {
				t.Fatalf("failure message=%q, want substring %q", item.Message, current.wantMessage)
			}
			if current.mode == "timeout" && time.Since(started) > 2*time.Second {
				t.Fatalf("timeout failure returned too slowly: %s", time.Since(started))
			}
			assertExistingModPayload(t, target, "previous payload")
			assertNoModReplacementArtifacts(t, modDir)
			waitModInactiveAndCleaned(t, id, 3*time.Second)
		})
	}
}

func TestWorkshopFaultMatrixRetriesTransientExitZeroFailureAndPublishesSuccess(t *testing.T) {
	resetModFaultState(t)
	oldCleanupDelay := modProgressCleanupDelay
	oldRetryAttempts := modSteamCMDRetryAttempts
	oldRetryDelay := modSteamCMDRetryDelay
	modProgressCleanupDelay = 200 * time.Millisecond
	modSteamCMDRetryAttempts = 3
	modSteamCMDRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() {
		modProgressCleanupDelay = oldCleanupDelay
		modSteamCMDRetryAttempts = oldRetryAttempts
		modSteamCMDRetryDelay = oldRetryDelay
	})

	id := "2619954319"
	dataDir, modDir, _ := setupModFaultFixture(t, id)
	target := filepath.Join(modDir, "RecipeBrowser.tmod")
	if err := os.WriteFile(target, []byte("previous payload"), 0644); err != nil {
		t.Fatalf("write existing target: %v", err)
	}
	useModFaultHelper(t, dataDir, id, "retry-success")

	if recorder := invokeInstallModFixture(t, id); recorder.Code != http.StatusOK {
		t.Fatalf("InstallMod accepted status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	item := waitModProgress(t, id, "completed", 5*time.Second)
	if item.Progress != 100 || item.Stage != "completed" {
		t.Fatalf("completed progress=%+v", item)
	}
	assertExistingModPayload(t, target, "valid Recipe Browser fixture payload")
	if _, err := os.Stat(filepath.Join(dataDir, ".steamcmd-retry-"+id)); err != nil {
		t.Fatalf("first-attempt retry marker missing: %v", err)
	}
	assertNoModReplacementArtifacts(t, modDir)
	waitModInactiveAndCleaned(t, id, 3*time.Second)
}

func TestWorkshopFaultMatrixTruncatedCopyPreservesExistingTarget(t *testing.T) {
	resetModFaultState(t)
	oldCleanupDelay := modProgressCleanupDelay
	modProgressCleanupDelay = 200 * time.Millisecond
	t.Cleanup(func() { modProgressCleanupDelay = oldCleanupDelay })

	id := "2619954308"
	dataDir, modDir, _ := setupModFaultFixture(t, id)
	target := filepath.Join(modDir, "RecipeBrowser.tmod")
	if err := os.WriteFile(target, []byte("previous payload"), 0644); err != nil {
		t.Fatalf("write existing target: %v", err)
	}
	useModFaultHelper(t, dataDir, id, "success")

	oldCopy := modFileCopy
	modFileCopy = func(dst io.Writer, src io.Reader) (int64, error) {
		buffer := make([]byte, 4)
		n, err := src.Read(buffer)
		if n > 0 {
			if _, writeErr := dst.Write(buffer[:n]); writeErr != nil {
				return int64(n), writeErr
			}
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return int64(n), err
		}
		return int64(n), nil
	}
	t.Cleanup(func() { modFileCopy = oldCopy })

	if recorder := invokeInstallModFixture(t, id); recorder.Code != http.StatusOK {
		t.Fatalf("InstallMod accepted status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	item := waitModProgress(t, id, "failed", 3*time.Second)
	if !strings.Contains(item.Message, "复制期间发生变化") {
		t.Fatalf("truncated-copy message=%q", item.Message)
	}
	assertExistingModPayload(t, target, "previous payload")
	assertNoModReplacementArtifacts(t, modDir)
	waitModInactiveAndCleaned(t, id, 3*time.Second)
}

func TestWorkshopFaultMatrixReplacementFailureRestoresTarget(t *testing.T) {
	resetModFaultState(t)
	oldCleanupDelay := modProgressCleanupDelay
	modProgressCleanupDelay = 200 * time.Millisecond
	t.Cleanup(func() { modProgressCleanupDelay = oldCleanupDelay })

	id := "2619954309"
	dataDir, modDir, _ := setupModFaultFixture(t, id)
	target := filepath.Join(modDir, "RecipeBrowser.tmod")
	if err := os.WriteFile(target, []byte("previous payload"), 0644); err != nil {
		t.Fatalf("write existing target: %v", err)
	}
	useModFaultHelper(t, dataDir, id, "success")

	oldRename := modFileRename
	var renameCalls atomic.Int32
	modFileRename = func(oldPath, newPath string) error {
		call := renameCalls.Add(1)
		if call == 2 {
			return errors.New("injected replacement failure")
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { modFileRename = oldRename })

	if recorder := invokeInstallModFixture(t, id); recorder.Code != http.StatusOK {
		t.Fatalf("InstallMod accepted status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	item := waitModProgress(t, id, "failed", 3*time.Second)
	if !strings.Contains(item.Message, "injected replacement failure") {
		t.Fatalf("replacement failure message=%q", item.Message)
	}
	if got := renameCalls.Load(); got != 3 {
		t.Fatalf("rename calls=%d, want backup, replace, restore", got)
	}
	assertExistingModPayload(t, target, "previous payload")
	assertNoModReplacementArtifacts(t, modDir)
	waitModInactiveAndCleaned(t, id, 3*time.Second)
}

func TestWorkshopFaultMatrixBackupCleanupFailureKeepsRecoveryCopy(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "source.tmod")
	destination := filepath.Join(directory, "target.tmod")
	if err := os.WriteFile(source, []byte("new payload"), 0644); err != nil {
		t.Fatalf("write source MOD: %v", err)
	}
	if err := os.WriteFile(destination, []byte("previous payload"), 0644); err != nil {
		t.Fatalf("write destination MOD: %v", err)
	}

	oldRename := modFileRename
	oldBackupRemove := modFileBackupRemove
	modFileRename = os.Rename
	modFileBackupRemove = func(path string) error {
		return errors.New("injected backup cleanup failure")
	}
	t.Cleanup(func() {
		modFileRename = oldRename
		modFileBackupRemove = oldBackupRemove
	})

	if err := copyModFile(source, destination); err != nil {
		t.Fatalf("copyModFile should succeed after install when backup cleanup fails: %v", err)
	}
	assertExistingModPayload(t, destination, "new payload")
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read MOD directory: %v", err)
	}
	var backups []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".mod-backup-") {
			backups = append(backups, entry.Name())
		}
		if strings.HasPrefix(entry.Name(), ".mod-copy-") {
			t.Fatalf("staged copy artifact remains after successful install: %s", entry.Name())
		}
	}
	if len(backups) != 1 {
		t.Fatalf("recovery backup count=%d, want one retained backup", len(backups))
	}
	assertExistingModPayload(t, filepath.Join(directory, backups[0]), "previous payload")
}

func TestWorkshopFaultMatrixSuccessCleansProgressAndPersistsState(t *testing.T) {
	resetModFaultState(t)
	oldCleanupDelay := modProgressCleanupDelay
	modProgressCleanupDelay = 200 * time.Millisecond
	t.Cleanup(func() { modProgressCleanupDelay = oldCleanupDelay })

	id := "2619954310"
	dataDir, modDir, _ := setupModFaultFixture(t, id)
	target := filepath.Join(modDir, "RecipeBrowser.tmod")
	if err := os.WriteFile(target, []byte("previous payload"), 0644); err != nil {
		t.Fatalf("write existing target: %v", err)
	}
	useModFaultHelper(t, dataDir, id, "success")

	if recorder := invokeInstallModFixture(t, id); recorder.Code != http.StatusOK {
		t.Fatalf("InstallMod accepted status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	item := waitModProgress(t, id, "completed", 3*time.Second)
	if item.Progress != 100 || item.Stage != "completed" {
		t.Fatalf("completed progress=%+v", item)
	}
	assertExistingModPayload(t, target, "valid Recipe Browser fixture payload")

	var enabled []string
	enabledData, err := os.ReadFile(filepath.Join(modDir, "enabled.json"))
	if err != nil {
		t.Fatalf("read enabled.json: %v", err)
	}
	if err := json.Unmarshal(enabledData, &enabled); err != nil {
		t.Fatalf("decode enabled.json: %v", err)
	}
	if len(enabled) != 1 || enabled[0] != "RecipeBrowser" {
		t.Fatalf("enabled.json=%v", enabled)
	}
	var mapping map[string]ModMappingData
	mappingData, err := os.ReadFile(filepath.Join(dataDir, "tModLoader", "workshop_mapping.json"))
	if err != nil {
		t.Fatalf("read workshop_mapping.json: %v", err)
	}
	if err := json.Unmarshal(mappingData, &mapping); err != nil {
		t.Fatalf("decode workshop_mapping.json: %v", err)
	}
	if mapping[id].ModName != "RecipeBrowser" {
		t.Fatalf("mapping[%s]=%+v", id, mapping[id])
	}
	assertNoModReplacementArtifacts(t, modDir)
	waitModInactiveAndCleaned(t, id, 3*time.Second)
}

func TestWorkshopFaultMatrixHTTPRetryRecovery(t *testing.T) {
	t.Setenv("STEAM_API_KEY", "fixture-key")
	var attempts atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
		if request.URL.Query().Get("key") != "fixture-key" {
			t.Fatalf("API key was not sent through query: %s", request.URL.Redacted())
		}
		switch attempts.Add(1) {
		case 1:
			return workshopHTTPResponse(http.StatusTooManyRequests, "rate limited fixture"), nil
		case 2:
			return nil, errors.New("fixture mirror connection reset")
		default:
			return workshopHTTPResponse(http.StatusOK, `{"response":{"total":1,"publishedfiledetails":[{"publishedfileid":"2619954311","title":"Recipe Browser"}]}}`), nil
		}
	}))

	result, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
	if err != nil {
		t.Fatalf("HTTP retry recovery failed: %v", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("HTTP attempts=%d, want 3", got)
	}
	if result.Response.Total != 1 || len(result.Response.PublishedFiles) != 1 {
		t.Fatalf("recovered Workshop response=%+v", result.Response)
	}
}
