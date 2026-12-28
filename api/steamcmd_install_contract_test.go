package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	steamCMDInstallHelperEnv    = "TR_PANEL_STEAMCMD_INSTALL_HELPER"
	steamCMDInstallHelperMode   = "TR_PANEL_STEAMCMD_INSTALL_HELPER_MODE"
	steamCMDInstallHelperTarget = "TestSteamCMDInstallHelperProcess"
)

func TestSteamCMDInstallHelperProcess(t *testing.T) {
	if os.Getenv(steamCMDInstallHelperEnv) != "1" {
		return
	}
	switch os.Getenv(steamCMDInstallHelperMode) {
	case "success":
		return
	case "failure":
		_, _ = os.Stderr.WriteString("fixture initialization failure\n")
		os.Exit(29)
	case "timeout":
		time.Sleep(10 * time.Second)
		return
	default:
		os.Exit(30)
	}
}

func steamCMDInstallTestHooks(t *testing.T, goos string, client *http.Client, urls []string, mode string) steamCMDInstallHooks {
	t.Helper()
	hooks := defaultSteamCMDInstallHooks()
	hooks.httpClient = client
	hooks.installerURLs = map[string][]string{goos: urls}
	hooks.downloadAttempts = 1
	hooks.requestTimeout = 2 * time.Second
	hooks.idleTimeout = 250 * time.Millisecond
	hooks.retryDelay = func(int) time.Duration { return 0 }
	// The initialization "launcher" is a fresh copy of this test binary, and
	// starting one can take several seconds on a loaded machine. A limit that
	// must also cover that start-up turns a slow "success" or "failure" helper
	// into a timeout and a retry. The limit only bounds a hung helper; the
	// "initialization timeout" fault case sets its own short one.
	hooks.initializationTimeout = time.Minute
	hooks.commandContext = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		command := exec.CommandContext(ctx, os.Args[0], "-test.run="+steamCMDInstallHelperTarget, "--")
		command.Env = append(os.Environ(),
			steamCMDInstallHelperEnv+"=1",
			steamCMDInstallHelperMode+"="+mode,
		)
		return command
	}
	return hooks
}

func TestSteamCMDInitializationPackageURLFallback(t *testing.T) {
	const packageURL = "https://client-update.akamai.steamstatic.com/"
	testCases := []struct {
		name     string
		goos     string
		cdn      string
		wantArgs [][]string
	}{
		{
			name:     "Linux uses Akamai by default",
			goos:     "linux",
			wantArgs: [][]string{{"-overridepackageurl", packageURL, "+quit"}},
		},
		{
			name:     "Linux falls back to embedded source by default",
			goos:     "linux",
			wantArgs: [][]string{{"-overridepackageurl", packageURL, "+quit"}, {"+quit"}},
		},
		{
			name:     "Linux explicit Akamai falls back to embedded source",
			goos:     "linux",
			cdn:      " AkAmAi ",
			wantArgs: [][]string{{"-overridepackageurl", packageURL, "+quit"}, {"+quit"}},
		},
		{
			name:     "Linux explicit default uses embedded source for both attempts",
			goos:     "linux",
			cdn:      " DeFaUlT ",
			wantArgs: [][]string{{"+quit"}, {"+quit"}},
		},
		{
			name:     "Linux unknown setting retains embedded source",
			goos:     "linux",
			cdn:      "unrecognized",
			wantArgs: [][]string{{"+quit"}},
		},
		{
			name:     "Windows defaults to embedded source",
			goos:     "windows",
			wantArgs: [][]string{{"+quit"}},
		},
		{
			name:     "Windows retains embedded source with Akamai option",
			goos:     "windows",
			cdn:      "akamai",
			wantArgs: [][]string{{"+quit"}},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("STEAMCMD_UPDATE_CDN", testCase.cdn)
			stageDir := t.TempDir()
			launcherPath := filepath.Join(stageDir, "fixture-launcher")
			hooks := steamCMDInstallTestHooks(t, testCase.goos, nil, nil, "success")
			runSuccess := hooks.commandContext
			runFailure := steamCMDInstallTestHooks(t, testCase.goos, nil, nil, "failure").commandContext
			hooks.initializationRetryDelay = func(int) time.Duration { return 0 }

			var attempts int
			var command *exec.Cmd
			hooks.commandContext = func(ctx context.Context, path string, args ...string) *exec.Cmd {
				if path != launcherPath {
					t.Fatalf("launcher = %q, want %q", path, launcherPath)
				}
				if command != nil && command.Dir != stageDir {
					t.Fatalf("failed attempt working directory = %q, want %q", command.Dir, stageDir)
				}
				if attempts >= len(testCase.wantArgs) {
					t.Fatalf("unexpected invocation %d with args %q", attempts+1, args)
				}
				if want := testCase.wantArgs[attempts]; !slices.Equal(args, want) {
					t.Fatalf("invocation %d args = %q, want %q", attempts+1, args, want)
				}
				attempts++
				if attempts < len(testCase.wantArgs) {
					command = runFailure(ctx, path, args...)
				} else {
					command = runSuccess(ctx, path, args...)
				}
				return command
			}

			if err := runSteamCMDInitialization(testCase.goos, stageDir, launcherPath, hooks); err != nil {
				t.Fatalf("initialize SteamCMD: %v", err)
			}
			if attempts != len(testCase.wantArgs) {
				t.Fatalf("invocations = %d, want %d", attempts, len(testCase.wantArgs))
			}
			if command.Dir != stageDir {
				t.Fatalf("successful attempt working directory = %q, want %q", command.Dir, stageDir)
			}
		})
	}
}

func TestInstallSteamCMDPublishesInitializedCandidateAndPreservesWorkshopData(t *testing.T) {
	archive := buildSteamCMDLinuxArchive(t, map[string][]byte{
		"steamcmd.sh":      []byte("new launcher"),
		"linux32/steamcmd": []byte("new runtime"),
	})
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "application/gzip")
		response.Header().Set("Content-Length", fmt.Sprint(len(archive)))
		_, _ = response.Write(archive)
	}))
	defer server.Close()

	root := t.TempDir()
	targetDir := filepath.Join(root, "steamcmd")
	writeExistingSteamCMDFixture(t, "linux", targetDir)
	workshopFile := filepath.Join(targetDir, "steamapps", "workshop", "content", TMODLOADER_APPID, "2619954303", "RecipeBrowser.tmod")
	if err := os.MkdirAll(filepath.Dir(workshopFile), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workshopFile, []byte("preserved workshop payload"), 0644); err != nil {
		t.Fatal(err)
	}

	hooks := steamCMDInstallTestHooks(t, "linux", server.Client(), []string{server.URL}, "success")
	if err := installSteamCMDForRuntime("linux", targetDir, hooks); err != nil {
		t.Fatalf("install SteamCMD: %v", err)
	}
	assertFileContents(t, filepath.Join(targetDir, "steamcmd.sh"), "new launcher")
	assertFileContents(t, filepath.Join(targetDir, "linux32", "steamcmd"), "new runtime")
	assertFileContents(t, workshopFile, "preserved workshop payload")
	if info, err := os.Stat(filepath.Join(targetDir, steamCMDReadyMarkerName)); err != nil || info.IsDir() {
		t.Fatalf("ready marker missing after initialized publication: info=%v err=%v", info, err)
	}
	assertNoSteamCMDTransactionResidue(t, root)
}

func TestSteamCMDInstallerRetriesRateLimitsAndFallsBackToOfficialSource(t *testing.T) {
	archive := buildSteamCMDLinuxArchive(t, map[string][]byte{
		"steamcmd.sh":      []byte("launcher"),
		"linux32/steamcmd": []byte("runtime"),
	})
	t.Run("429 and 503 retry recovery", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			switch calls.Add(1) {
			case 1:
				response.WriteHeader(http.StatusTooManyRequests)
			case 2:
				response.WriteHeader(http.StatusServiceUnavailable)
			default:
				response.Header().Set("Content-Length", fmt.Sprint(len(archive)))
				_, _ = response.Write(archive)
			}
		}))
		defer server.Close()
		hooks := steamCMDInstallTestHooks(t, "linux", server.Client(), []string{server.URL}, "success")
		hooks.downloadAttempts = 3
		archivePath := filepath.Join(t.TempDir(), "installer.tar.gz")
		if err := downloadSteamCMDInstaller("linux", archivePath, hooks); err != nil {
			t.Fatalf("retry recovery failed: %v", err)
		}
		if got := calls.Load(); got != 3 {
			t.Fatalf("attempts=%d, want 3", got)
		}
	})

	t.Run("invalid primary uses fallback", func(t *testing.T) {
		var primaryCalls atomic.Int32
		var fallbackCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/primary" {
				primaryCalls.Add(1)
				response.Header().Set("Content-Type", "text/html")
				_, _ = response.Write([]byte("<html>temporary edge response</html>"))
				return
			}
			fallbackCalls.Add(1)
			response.Header().Set("Content-Length", fmt.Sprint(len(archive)))
			_, _ = response.Write(archive)
		}))
		defer server.Close()
		hooks := steamCMDInstallTestHooks(t, "linux", server.Client(), []string{server.URL + "/primary", server.URL + "/fallback"}, "success")
		hooks.downloadAttempts = 3
		archivePath := filepath.Join(t.TempDir(), "installer.tar.gz")
		if err := downloadSteamCMDInstaller("linux", archivePath, hooks); err != nil {
			t.Fatalf("official fallback failed: %v", err)
		}
		if primaryCalls.Load() != 1 || fallbackCalls.Load() != 1 {
			t.Fatalf("primary=%d fallback=%d, want 1/1", primaryCalls.Load(), fallbackCalls.Load())
		}
	})
}

func TestSteamCMDInstallerFaultMatrixLeavesExistingInstallationReady(t *testing.T) {
	validArchive := buildSteamCMDLinuxArchive(t, map[string][]byte{
		"steamcmd.sh":      []byte("launcher"),
		"linux32/steamcmd": []byte("runtime"),
	})
	tests := []struct {
		name      string
		handler   http.HandlerFunc
		idle      time.Duration
		initMode  string
		initLimit time.Duration
	}{
		{name: "network disconnect", handler: func(response http.ResponseWriter, _ *http.Request) {
			hijacker := response.(http.Hijacker)
			connection, _, err := hijacker.Hijack()
			if err == nil {
				_ = connection.Close()
			}
		}},
		{name: "idle body timeout", idle: 20 * time.Millisecond, handler: func(response http.ResponseWriter, request *http.Request) {
			response.Header().Set("Content-Type", "application/gzip")
			response.WriteHeader(http.StatusOK)
			response.(http.Flusher).Flush()
			select {
			case <-request.Context().Done():
			case <-time.After(250 * time.Millisecond):
			}
		}},
		{name: "HTTP 429 exhausted", handler: func(response http.ResponseWriter, _ *http.Request) { response.WriteHeader(http.StatusTooManyRequests) }},
		{name: "HTTP 503 exhausted", handler: func(response http.ResponseWriter, _ *http.Request) {
			response.WriteHeader(http.StatusServiceUnavailable)
		}},
		{name: "truncated content length", handler: func(response http.ResponseWriter, _ *http.Request) {
			response.Header().Set("Content-Length", fmt.Sprint(len(validArchive)+100))
			_, _ = response.Write(validArchive[:min(32, len(validArchive))])
		}},
		{name: "HTML response", handler: func(response http.ResponseWriter, _ *http.Request) {
			response.Header().Set("Content-Type", "text/html")
			_, _ = response.Write([]byte("<!doctype html><title>edge error</title>"))
		}},
		{name: "JSON response", handler: func(response http.ResponseWriter, _ *http.Request) {
			response.Header().Set("Content-Type", "application/json")
			_, _ = response.Write([]byte(`{"error":"rate limited"}`))
		}},
		{name: "invalid gzip", handler: func(response http.ResponseWriter, _ *http.Request) { _, _ = response.Write([]byte("not an archive")) }},
		{name: "initialization nonzero", initMode: "failure", handler: serveSteamCMDArchive(validArchive)},
		{name: "initialization timeout", initMode: "timeout", initLimit: 100 * time.Millisecond, handler: serveSteamCMDArchive(validArchive)},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(testCase.handler)
			defer server.Close()
			root := t.TempDir()
			targetDir := filepath.Join(root, "steamcmd")
			writeExistingSteamCMDFixture(t, "linux", targetDir)
			mode := testCase.initMode
			if mode == "" {
				mode = "success"
			}
			hooks := steamCMDInstallTestHooks(t, "linux", server.Client(), []string{server.URL}, mode)
			if testCase.idle > 0 {
				hooks.idleTimeout = testCase.idle
			}
			if testCase.initLimit > 0 {
				hooks.initializationTimeout = testCase.initLimit
			}
			if err := installSteamCMDForRuntime("linux", targetDir, hooks); err == nil {
				t.Fatal("fault injection unexpectedly succeeded")
			}
			assertExistingSteamCMDFixture(t, "linux", targetDir)
			assertNoSteamCMDTransactionResidue(t, root)
		})
	}
}

func TestSteamCMDPublishFailureRollsBackExistingInstallation(t *testing.T) {
	archive := buildSteamCMDLinuxArchive(t, map[string][]byte{
		"steamcmd.sh":      []byte("new launcher"),
		"linux32/steamcmd": []byte("new runtime"),
	})
	server := httptest.NewServer(serveSteamCMDArchive(archive))
	defer server.Close()
	root := t.TempDir()
	targetDir := filepath.Join(root, "steamcmd")
	writeExistingSteamCMDFixture(t, "linux", targetDir)
	hooks := steamCMDInstallTestHooks(t, "linux", server.Client(), []string{server.URL}, "success")
	realRename := hooks.rename
	var calls atomic.Int32
	hooks.rename = func(oldPath, newPath string) error {
		if calls.Add(1) == 2 {
			return errors.New("injected candidate publication failure")
		}
		return realRename(oldPath, newPath)
	}
	if err := installSteamCMDForRuntime("linux", targetDir, hooks); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("publish error=%v, want injected failure", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("rename calls=%d, want old->previous, failed stage->target, previous->target", calls.Load())
	}
	assertExistingSteamCMDFixture(t, "linux", targetDir)
	assertNoSteamCMDTransactionResidue(t, root)
}

func TestSteamCMDPublishSyncFailureWithdrawsCandidateAndRestoresExistingInstallation(t *testing.T) {
	archive := buildSteamCMDLinuxArchive(t, map[string][]byte{
		"steamcmd.sh":      []byte("new launcher"),
		"linux32/steamcmd": []byte("new runtime"),
	})
	server := httptest.NewServer(serveSteamCMDArchive(archive))
	defer server.Close()
	root := t.TempDir()
	targetDir := filepath.Join(root, "steamcmd")
	writeExistingSteamCMDFixture(t, "linux", targetDir)
	hooks := steamCMDInstallTestHooks(t, "linux", server.Client(), []string{server.URL}, "success")
	var syncCalls atomic.Int32
	hooks.syncDirectory = func(string) error {
		if syncCalls.Add(1) == 2 {
			return errors.New("injected parent sync failure")
		}
		return nil
	}
	var renameCalls atomic.Int32
	realRename := hooks.rename
	hooks.rename = func(oldPath, newPath string) error {
		renameCalls.Add(1)
		return realRename(oldPath, newPath)
	}
	if err := installSteamCMDForRuntime("linux", targetDir, hooks); err == nil || !strings.Contains(err.Error(), "injected parent sync failure") {
		t.Fatalf("publish sync error=%v, want injected failure", err)
	}
	if renameCalls.Load() != 4 {
		t.Fatalf("rename calls=%d, want publication plus candidate withdrawal and rollback", renameCalls.Load())
	}
	assertExistingSteamCMDFixture(t, "linux", targetDir)
	assertNoSteamCMDTransactionResidue(t, root)
}

func TestSteamCMDInstallerRejectsUnsafeArchivePaths(t *testing.T) {
	archive := buildSteamCMDLinuxArchive(t, map[string][]byte{
		"../escaped":       []byte("escape"),
		"steamcmd.sh":      []byte("launcher"),
		"linux32/steamcmd": []byte("runtime"),
	})
	server := httptest.NewServer(serveSteamCMDArchive(archive))
	defer server.Close()
	root := t.TempDir()
	targetDir := filepath.Join(root, "steamcmd")
	writeExistingSteamCMDFixture(t, "linux", targetDir)
	hooks := steamCMDInstallTestHooks(t, "linux", server.Client(), []string{server.URL}, "success")
	if err := installSteamCMDForRuntime("linux", targetDir, hooks); err == nil || !strings.Contains(err.Error(), "unsafe archive path") {
		t.Fatalf("unsafe archive error=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "escaped")); !os.IsNotExist(err) {
		t.Fatalf("archive escaped staging root: %v", err)
	}
	assertExistingSteamCMDFixture(t, "linux", targetDir)
	assertNoSteamCMDTransactionResidue(t, root)
}

func TestSteamCMDWindowsZipInspectionAndExtraction(t *testing.T) {
	archive := buildSteamCMDWindowsArchive(t, map[string][]byte{"steamcmd.exe": []byte("windows launcher")})
	server := httptest.NewServer(serveSteamCMDArchive(archive))
	defer server.Close()
	root := t.TempDir()
	targetDir := filepath.Join(root, "steamcmd")
	hooks := steamCMDInstallTestHooks(t, "windows", server.Client(), []string{server.URL}, "success")
	if err := installSteamCMDForRuntime("windows", targetDir, hooks); err != nil {
		t.Fatalf("install Windows fixture: %v", err)
	}
	assertFileContents(t, filepath.Join(targetDir, "steamcmd.exe"), "windows launcher")
	if _, err := os.Stat(filepath.Join(targetDir, steamCMDReadyMarkerName)); err != nil {
		t.Fatalf("Windows ready marker missing: %v", err)
	}
}

func serveSteamCMDArchive(archive []byte) http.HandlerFunc {
	return func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Length", fmt.Sprint(len(archive)))
		_, _ = response.Write(archive)
	}
}

func buildSteamCMDLinuxArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gzipWriter := gzip.NewWriter(&compressed)
	tarWriter := tar.NewWriter(gzipWriter)
	for name, payload := range files {
		if err := tarWriter.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func buildSteamCMDWindowsArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	zipWriter := zip.NewWriter(&compressed)
	for name, payload := range files {
		writer, err := zipWriter.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func writeExistingSteamCMDFixture(t *testing.T, goos, targetDir string) {
	t.Helper()
	launcherPath, runtimePath := steamCMDPathsForRuntime(goos, targetDir)
	if err := os.MkdirAll(filepath.Dir(runtimePath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(launcherPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launcherPath, []byte("old launcher"), 0755); err != nil {
		t.Fatal(err)
	}
	if runtimePath != launcherPath {
		if err := os.WriteFile(runtimePath, []byte("old runtime"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(targetDir, steamCMDReadyMarkerName), []byte("old ready"), 0644); err != nil {
		t.Fatal(err)
	}
}

func assertExistingSteamCMDFixture(t *testing.T, goos, targetDir string) {
	t.Helper()
	launcherPath, runtimePath := steamCMDPathsForRuntime(goos, targetDir)
	assertFileContents(t, launcherPath, "old launcher")
	if runtimePath != launcherPath {
		assertFileContents(t, runtimePath, "old runtime")
	}
	assertFileContents(t, filepath.Join(targetDir, steamCMDReadyMarkerName), "old ready")
}

func assertFileContents(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(data) != want {
		t.Fatalf("contents of %s=%q, want %q", path, data, want)
	}
}

func assertNoSteamCMDTransactionResidue(t *testing.T, parentDir string) {
	t.Helper()
	entries, err := os.ReadDir(parentDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".steamcmd-stage-") || strings.HasPrefix(entry.Name(), ".steamcmd-previous-") {
			t.Fatalf("SteamCMD transaction residue survived: %s", entry.Name())
		}
	}
}
