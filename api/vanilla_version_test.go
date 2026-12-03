package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"terraria-panel/config"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type vanillaCatalogTransport func(*http.Request) (*http.Response, error)

func (transport vanillaCatalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestFetchVanillaCatalogUsesOfficialPCFilename(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		status int
		want   string
	}{
		{"official documented layout", `["terraria-server-1462.zip","terraria-server-1463.zip"]`, http.StatusOK, "1462"},
		{"duplicate PC and mobile entries", `["terraria-server-1462.zip","terraria-server-1462.zip"]`, http.StatusOK, "1462"},
		{"full URL", `["https://example.test/terraria-server-1463.zip"]`, http.StatusOK, ""},
		{"traversal", `["../terraria-server-1463.zip"]`, http.StatusOK, ""},
		{"untrusted suffix", `["terraria-server-1463.zip?test"]`, http.StatusOK, ""},
		{"no official PC asset", `[null,"terraria-server-1463.zip"]`, http.StatusOK, ""},
		{"unexpected shape", `{"version":"1463"}`, http.StatusOK, ""},
		{"trailing invalid data", `["terraria-server-1463.zip"]{} `, http.StatusOK, ""},
		{"empty", `[]`, http.StatusOK, ""},
		{"oversized", strings.Repeat(" ", vanillaCatalogBodyLimit+1), http.StatusOK, ""},
		{"upstream failure", "temporarily unavailable", http.StatusServiceUnavailable, ""},
		{"never follow redirects", "", http.StatusTemporaryRedirect, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := *vanillaCatalogHTTP
			client.Transport = vanillaCatalogTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.String() != "https://terraria.org/api/get/dedicated-servers-names" {
					t.Fatalf("unrecognized catalog request: %s %s", req.Method, req.URL)
				}
				return &http.Response{
					StatusCode: tc.status,
					Header:     http.Header{"Location": {"https://example.test/would-redirect"}},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
				}, nil
			})
			code, err := fetchVanillaCatalog(context.Background(), &client)
			if code != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("code = %q, error = %v; want %q", code, err, tc.want)
			}
		})
	}
}

func TestVanillaCatalogResolution(t *testing.T) {
	for _, tc := range []struct {
		upstream    string
		source      string
		recommended string
	}{
		{"1463", "official", "1463"},
		{"1462", "official", "1462"},
		{"", "fallback", "1462"},
	} {
		catalog := buildVanillaCatalog(tc.upstream, tc.source)
		assertVanillaCatalog(t, catalog, tc.source, tc.recommended)
		versions := make([]string, 0, len(catalog.versions))
		for _, option := range catalog.versions {
			if option.Recommended != (option.Code == tc.recommended) {
				t.Fatalf("incorrect recommendation flag: %+v", option)
			}
			versions = append(versions, option.Code)
		}
		slices.Reverse(versions)
		if !slices.IsSorted(versions) || len(slices.Compact(versions)) != len(versions) {
			t.Fatalf("catalog is not sorted and deduplicated: %v", versions)
		}
		for _, code := range []string{"1461", "1.4.6.1", "1458", "1.4.5.6", "1444"} {
			if _, ok := catalog.resolve(code); !ok {
				t.Fatalf("historical option %q is missing", code)
			}
		}
		for _, code := range []string{"1464", "1.4.6.4", "1460", "14620", "../1462", "https://example.test/1462"} {
			if _, ok := catalog.resolve(code); ok {
				t.Fatalf("accepted arbitrary version code %q", code)
			}
		}
	}
}

func TestVanillaCatalogCacheKeepsLastGoodVersionAndRecovers(t *testing.T) {
	now := time.Unix(100, 0)
	var calls int
	cache := vanillaCatalogCache{
		now: func() time.Time { return now },
		fetch: func(context.Context) (string, error) {
			calls++
			switch calls {
			case 2:
				return "1463", nil
			case 4:
				return "1464", nil
			default:
				return "", errors.New("offline")
			}
		},
	}
	ctx := context.Background()
	assertVanillaCatalog(t, cache.current(ctx), "fallback", "1462")
	assertVanillaCatalog(t, cache.current(ctx), "fallback", "1462")
	now = now.Add(vanillaCatalogRetry)
	assertVanillaCatalog(t, cache.current(ctx), "official", "1463")
	assertVanillaCatalog(t, cache.current(ctx), "official", "1463")
	now = now.Add(vanillaCatalogTTL)
	assertVanillaCatalog(t, cache.current(ctx), "cached", "1463")
	assertVanillaCatalog(t, cache.current(ctx), "cached", "1463")
	now = now.Add(vanillaCatalogRetry)
	assertVanillaCatalog(t, cache.current(ctx), "official", "1464")
	if calls != 4 {
		t.Fatalf("catalog fetched %d times, want 4", calls)
	}
}

func TestVanillaCatalogCacheCoalescesConcurrentColdRequests(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	cache := vanillaCatalogCache{
		now: time.Now,
		fetch: func(context.Context) (string, error) {
			if calls.Add(1) == 1 {
				close(started)
			}
			<-release
			return "1463", nil
		},
	}
	var requests sync.WaitGroup
	results := make(chan vanillaCatalogSnapshot, 8)
	for i := 0; i < cap(results); i++ {
		requests.Add(1)
		go func() {
			defer requests.Done()
			results <- cache.current(context.Background())
		}()
	}
	<-started
	close(release)
	requests.Wait()
	close(results)
	for result := range results {
		assertVanillaCatalog(t, result, "official", "1463")
	}
	if calls.Load() != 1 {
		t.Fatalf("catalog fetched %d times, want 1", calls.Load())
	}
}

func assertVanillaCatalog(t *testing.T, catalog vanillaCatalogSnapshot, source, code string) {
	t.Helper()
	option, ok := catalog.resolve("")
	if !ok || option.Code != code || catalog.source != source {
		t.Fatalf("catalog metadata = %q, %+v, %t; want %q and %q", catalog.source, option, ok, source, code)
	}
	if option.DownloadURL != "https://terraria.org/api/download/pc-dedicated-server/terraria-server-"+code+".zip" {
		t.Fatalf("unexpected download URL: %s", option.DownloadURL)
	}
}

func TestVanillaInstallAndUpdateUseDiscoveredPCVersion(t *testing.T) {
	previousCatalog := vanillaCatalog
	previousServers := config.ServersDir
	config.ServersDir = t.TempDir()
	vanillaCatalog = &vanillaCatalogCache{
		now:   time.Now,
		fetch: func(context.Context) (string, error) { return "1463", nil },
	}
	t.Cleanup(func() {
		vanillaCatalog = previousCatalog
		config.ServersDir = previousServers
	})

	vanillaDir := filepath.Join(config.ServersDir, "vanilla")
	if err := os.MkdirAll(vanillaDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vanillaDir, vanillaServerBinaryNames()[0]), []byte("installed"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		requested   string
		status      int
		wantMessage string
	}{
		{"", http.StatusOK, "Terraria 原版服务器已安装"},
		{"1463", http.StatusOK, "Terraria 原版服务器已安装"},
		{"1464", http.StatusBadRequest, "无效的原版版本号"},
		{"../1463", http.StatusBadRequest, "无效的原版版本号"},
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/game/install", strings.NewReader(
			`{"gameType":"vanilla","versionCode":"`+tc.requested+`"}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(response)
		ctx.Request = request
		InstallGame(ctx)
		if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.wantMessage) {
			t.Fatalf("install with %q = %d / %s; want %d and %q", tc.requested, response.Code, response.Body.String(), tc.status, tc.wantMessage)
		}
	}

	spec, err := resolveGamePackageSpec(context.Background(), "vanilla")
	if err != nil || spec.VersionCode != "1463" || spec.LatestVersion != "1.4.6.3" ||
		spec.DownloadURL != "https://terraria.org/api/download/pc-dedicated-server/terraria-server-1463.zip" {
		t.Fatalf("discovered update target = %+v, %v", spec, err)
	}
}

func TestVanillaUpdateRequiresKnownOlderVersion(t *testing.T) {
	for _, tc := range []struct {
		installed string
		want      bool
	}{
		{"1.4.5.8", true},
		{"1.4.6.2", false},
		{"1.4.6.3", false},
		{"1.4.10.0", false},
		{"", false},
		{"unknown", false},
	} {
		if got := isVanillaUpdateAvailable(tc.installed, "1.4.6.2"); got != tc.want {
			t.Errorf("installed %q: update available = %t, want %t", tc.installed, got, tc.want)
		}
	}
}

func TestVanillaUpdateRequestPinsRecommendation(t *testing.T) {
	defer setupRoomWorldFileTest(t)()
	isolateRoomGameServers(t)
	writeRoomVanillaCore(t)
	previousCatalog := vanillaCatalog
	t.Cleanup(func() { vanillaCatalog = previousCatalog })
	vanillaCatalog = &vanillaCatalogCache{
		now:   time.Now,
		fetch: func(context.Context) (string, error) { return "1463", nil },
	}
	type startedUpdate struct {
		gameType     string
		createBackup bool
		spec         GamePackageSpec
	}
	for _, tc := range []struct {
		name      string
		field     string
		installed string
		status    int
		code      string
	}{
		{"stale confirmation", `,"versionCode":"1462"`, "1.4.6.1", http.StatusConflict, "VANILLA_UPDATE_VERSION_CHANGED"},
		{"empty explicit confirmation", `,"versionCode":""`, "1.4.6.1", http.StatusConflict, "VANILLA_UPDATE_VERSION_CHANGED"},
		{"unknown installed version", `,"versionCode":"1463"`, "", http.StatusConflict, "VANILLA_UPDATE_NOT_AVAILABLE"},
		{"same installed version", `,"versionCode":"1463"`, "1.4.6.3", http.StatusConflict, "VANILLA_UPDATE_NOT_AVAILABLE"},
		{"newer installed version", "", "1.4.6.4", http.StatusConflict, "VANILLA_UPDATE_NOT_AVAILABLE"},
		{"confirmed version", `,"versionCode":"1463"`, "1.4.6.1", http.StatusOK, ""},
		{"legacy caller", "", "1.4.6.1", http.StatusOK, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer clearActiveGameTask("vanilla")
			writeRoomGameFixtureFile(t, "vanilla/.installed_version", tc.installed)
			started := make(chan startedUpdate, 1)
			request := httptest.NewRequest(http.MethodPost, "/api/game/update",
				strings.NewReader(`{"gameType":"vanilla","createBackup":true`+tc.field+`}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = request
			startGameUpdate(ctx, func(gameType string, createBackup bool, spec GamePackageSpec) {
				started <- startedUpdate{gameType, createBackup, spec}
			})
			var result struct {
				Success bool   `json:"success"`
				Code    string `json:"code"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if response.Code != tc.status || result.Code != tc.code || result.Success != (tc.status == http.StatusOK) {
				t.Fatalf("unexpected response %d: %s", response.Code, response.Body)
			}
			if tc.status != http.StatusOK {
				if got := getBlockingGameTaskMessage("vanilla"); got != "" {
					t.Fatalf("rejected request created a task: %s", got)
				}
				select {
				case unexpected := <-started:
					t.Fatalf("rejected request started an update: %+v", unexpected)
				default:
				}
				return
			}
			select {
			case update := <-started:
				if update.gameType != "vanilla" || !update.createBackup || update.spec.VersionCode != "1463" ||
					update.spec.LatestVersion != "1.4.6.3" ||
					update.spec.DownloadURL != "https://terraria.org/api/download/pc-dedicated-server/terraria-server-1463.zip" {
					t.Fatalf("wrong queued update: %+v", update)
				}
			case <-time.After(time.Second):
				t.Fatal("accepted request did not start an update")
			}
		})
	}
}

func TestVanillaUpdateWorkerRechecksVersionBeforeReplacement(t *testing.T) {
	defer setupRoomWorldFileTest(t)()
	isolateRoomGameServers(t)
	writeRoomVanillaCore(t)
	writeRoomGameFixtureFile(t, "vanilla/.installed_version", "1.4.6.1")
	vanillaDir := filepath.Join(config.ServersDir, "vanilla")
	binary := vanillaServerBinaryNames()[0]
	marker := getVersionMarkerPath("vanilla", vanillaDir)
	var payload bytes.Buffer
	archive := zip.NewWriter(&payload)
	entry, err := archive.Create(binary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, "downloaded core"); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	var downloads, catalogRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		downloads.Add(1)
		if err := os.WriteFile(marker, []byte("1.4.6.4"), 0644); err != nil {
			t.Errorf("change installed version during download: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(payload.Bytes())
	}))
	defer srv.Close()
	previousCatalog := vanillaCatalog
	t.Cleanup(func() { vanillaCatalog = previousCatalog })
	vanillaCatalog = &vanillaCatalogCache{
		now: time.Now,
		fetch: func(context.Context) (string, error) {
			catalogRequests.Add(1)
			return "1465", nil
		},
	}

	spec := GamePackageSpec{
		GameType: "vanilla", DownloadURL: srv.URL, TargetDir: vanillaDir,
		LatestVersion: "1.4.6.3", VersionCode: "1463", UpdateChannel: "vanilla",
	}
	setActiveGameTask("vanilla", "update", "fixture", 0)
	defer clearActiveGameTask("vanilla")
	updateGameServer("vanilla", false, spec)

	if downloads.Load() != 1 || catalogRequests.Load() != 0 {
		t.Fatalf("download requests = %d, catalog refreshes = %d; want 1 and 0", downloads.Load(), catalogRequests.Load())
	}
	assertFileContents(t, filepath.Join(vanillaDir, binary), "Vanilla core")
	assertFileContents(t, marker, "1.4.6.4")
	if got := getBlockingGameTaskMessage("vanilla"); got != "" {
		t.Fatalf("stopped update left a task active: %s", got)
	}
}
