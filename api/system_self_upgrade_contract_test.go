package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"terraria-panel/buildinfo"
	"terraria-panel/config"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

var oldPanelBinary = []byte("old-panel-binary\n")

// newPanelReleaseBinary returns a fake release binary that passes the
// downloader's HTML/JSON sniffing and the 1 MiB minimum size.
func newPanelReleaseBinary() []byte {
	binary := make([]byte, panelBinaryMinimumSize+512*1024)
	copy(binary, "\x7fELF")
	for i := 4; i < len(binary); i++ {
		binary[i] = byte(i * 31)
	}
	return binary
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// selfUpgradeServer serves the release assets and records the requested paths.
type selfUpgradeServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
}

func newSelfUpgradeServer(t *testing.T, handle func(http.ResponseWriter, *http.Request)) *selfUpgradeServer {
	t.Helper()
	server := &selfUpgradeServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		server.mu.Lock()
		server.requests = append(server.requests, request.URL.Path)
		server.mu.Unlock()
		handle(writer, request)
	}))
	t.Cleanup(server.Close)
	return server
}

func (server *selfUpgradeServer) requested(suffix string) int {
	server.mu.Lock()
	defer server.mu.Unlock()
	count := 0
	for _, path := range server.requests {
		if strings.HasSuffix(path, suffix) {
			count++
		}
	}
	return count
}

func serveBytes(writer http.ResponseWriter, body []byte) {
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Content-Length", strconv.Itoa(len(body)))
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(body)
}

func selfUpgradeTestConfig() *config.Config {
	return &config.Config{DownloadRetries: 0, DownloadTimeout: 5}
}

func writeCurrentPanelBinary(t *testing.T) string {
	t.Helper()
	execPath := filepath.Join(t.TempDir(), "tr-panel")
	if err := os.WriteFile(execPath, oldPanelBinary, 0o755); err != nil {
		t.Fatalf("write current binary: %v", err)
	}
	return execPath
}

// testReleaseAssets is where GitHub serves the assets of the test release
// v9.9.9; the tests reach them through test sources (usePanelUpgradeSources).
const testReleaseAssets = "https://github.com/ShourGG/tr-panel-go/releases/download/v9.9.9"

// panelTestReleaseWithAssets returns a release of tag that lists its binary
// and (withChecksums) SHA256SUMS under the given URLs.
func panelTestReleaseWithAssets(tag string, binaryURL string, checksumsURL string, withChecksums bool) *githubRelease {
	release := &githubRelease{
		TagName: tag,
		Assets: []githubReleaseAsset{
			{Name: panelReleaseBinaryAsset, BrowserDownloadURL: binaryURL},
			{Name: "build-manifest.json", BrowserDownloadURL: "https://github.com/ShourGG/tr-panel-go/releases/download/" + tag + "/build-manifest.json"},
		},
	}
	if withChecksums {
		release.Assets = append(release.Assets, githubReleaseAsset{Name: panelReleaseChecksumsAsset, BrowserDownloadURL: checksumsURL})
	}
	return release
}

// panelTestRelease returns release v9.9.9 as api.github.com lists it.
func panelTestRelease(withChecksums bool) *githubRelease {
	return panelTestReleaseWithAssets("v9.9.9", testReleaseAssets+"/terraria-panel", testReleaseAssets+"/SHA256SUMS", withChecksums)
}

// servePanelReleaseFrom makes server the only download source, GitHub itself:
// it receives the GitHub asset URLs as paths ("/https://github.com/...").
func servePanelReleaseFrom(t *testing.T, server *selfUpgradeServer) *[]int {
	t.Helper()
	return usePanelUpgradeSources(t, server.URL+"/")
}

// assertDirEntries checks that dir holds exactly the named files: no download
// or SHA256SUMS file may be left next to the binary.
func assertDirEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	sort.Strings(got)
	want = append([]string(nil), want...)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%s holds %q, want %q", dir, got, want)
	}
}

// assertCurrentPanelBinaryUntouched checks that the current binary was not
// replaced and that its directory holds nothing but it and otherEntries.
func assertCurrentPanelBinaryUntouched(t *testing.T, execPath string, otherEntries ...string) {
	t.Helper()
	current, err := os.ReadFile(execPath)
	if err != nil {
		t.Fatalf("read current binary: %v", err)
	}
	if !bytes.Equal(current, oldPanelBinary) {
		t.Fatalf("current binary was replaced (%d bytes)", len(current))
	}
	assertDirEntries(t, filepath.Dir(execPath), append([]string{filepath.Base(execPath)}, otherEntries...)...)
}

func assertPanelBinaryInstalled(t *testing.T, execPath string, binary []byte) {
	t.Helper()
	installed, err := os.ReadFile(execPath)
	if err != nil {
		t.Fatalf("read installed binary: %v", err)
	}
	if !bytes.Equal(installed, binary) {
		t.Fatalf("installed binary differs from the release binary (%d bytes)", len(installed))
	}
	backup, err := os.ReadFile(execPath + ".bak")
	if err != nil || !bytes.Equal(backup, oldPanelBinary) {
		t.Fatalf("previous binary was not kept as .bak: %q, %v", backup, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(execPath)
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("installed binary mode = %v (%v), want 0755", info.Mode(), err)
		}
	}
}

// usePanelUpgradeSources replaces the configured and default mirrors and
// GitHub itself, which would reach the network, with test sources (prefixes of
// the asset URLs). As in production, GitHub itself comes last: the last prefix
// plays github.com (panelUpgradeGitHubSource), the ones before it mirrors.
func usePanelUpgradeSources(t *testing.T, prefixes ...string) *[]int {
	t.Helper()
	if len(prefixes) == 0 {
		t.Fatal("usePanelUpgradeSources needs at least the GitHub source")
	}
	useGitHubSource(t, prefixes[len(prefixes)-1])
	previousSources, previousDelay := panelUpgradeSources, panelUpgradeRetryDelay
	delays := &[]int{}
	panelUpgradeSources = func(*config.Config, string) []string {
		return append([]string(nil), prefixes...)
	}
	panelUpgradeRetryDelay = func(attempt int) time.Duration {
		*delays = append(*delays, attempt)
		return 0
	}
	t.Cleanup(func() {
		panelUpgradeSources, panelUpgradeRetryDelay = previousSources, previousDelay
	})
	return delays
}

// useGitHubSource makes prefix stand in for github.com itself.
func useGitHubSource(t *testing.T, prefix string) {
	t.Helper()
	previous := panelUpgradeGitHubSource
	panelUpgradeGitHubSource = prefix
	t.Cleanup(func() { panelUpgradeGitHubSource = previous })
}

// installGitHubRelease installs a release whose JSON came from api.github.com itself.
func installGitHubRelease(cfg *config.Config, release *githubRelease, execPath string) error {
	_, err := installVerifiedPanelRelease(cfg, release, releaseSourceGitHubAPI, execPath)
	return err
}

func (server *selfUpgradeServer) requestLog() []string {
	server.mu.Lock()
	defer server.mu.Unlock()
	return append([]string(nil), server.requests...)
}

func TestInstallVerifiedPanelReleaseInstallsBinaryMatchingSHA256SUMS(t *testing.T) {
	binary := newPanelReleaseBinary()
	server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasPrefix(request.URL.Path, "/github/") && strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
			// Upper-case hash, other assets around it and the CRLF of releases up to v1.5.4.
			serveBytes(writer, []byte(sha256Hex([]byte("{}"))+"  build-manifest.json\r\n"+strings.ToUpper(sha256Hex(binary))+"  terraria-panel\r\n"))
		case strings.HasPrefix(request.URL.Path, "/mirror/") && strings.HasSuffix(request.URL.Path, "/terraria-panel"):
			serveBytes(writer, binary)
		default:
			http.NotFound(writer, request)
		}
	})
	// SHA256SUMS comes from GitHub itself, the binary through the configured
	// mirror first, exactly like the binary did before.
	useGitHubSource(t, server.URL+"/github/")
	release := panelTestRelease(true)
	cfg := selfUpgradeTestConfig()
	cfg.UseGitHubMirror = true
	cfg.GitHubMirrorURL = server.URL + "/mirror/"
	cfg.GitHubMirrorAllowedRepos = []string{"ShourGG/tr-panel-go"}
	execPath := writeCurrentPanelBinary(t)

	verification, err := installVerifiedPanelRelease(cfg, release, releaseSourceGitHubAPI, execPath)
	if err != nil {
		t.Fatalf("installVerifiedPanelRelease: %v", err)
	}

	assertPanelBinaryInstalled(t, execPath, binary)
	assertDirEntries(t, filepath.Dir(execPath), "tr-panel", "tr-panel.bak")
	if !verification.ChecksumsFromGitHub || verification.DigestChecked || !verification.fromGitHub() {
		t.Fatalf("verification = %+v, want SHA256SUMS from GitHub", verification)
	}

	requests := server.requestLog()
	want := []string{
		"/github/" + testReleaseAssets + "/SHA256SUMS",
		"/mirror/" + testReleaseAssets + "/terraria-panel",
	}
	if strings.Join(requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requests = %q, want SHA256SUMS from GitHub, then the binary through the mirror: %q", requests, want)
	}
}

// With the default configuration the binary goes through the configured
// mirror, the default mirrors and then GitHub; SHA256SUMS comes from GitHub
// first and never from a mirror on the host of the proxy that served the
// release JSON, whatever scheme, port or path that mirror uses.
func TestPanelChecksumsSourcesSkipTheReleaseJSONProxy(t *testing.T) {
	cfg := &config.Config{UseGitHubMirror: true, GitHubMirrorURL: "https://gh-proxy.org/", GitHubMirrorAllowedRepos: []string{"ShourGG/tr-panel-go"}}
	sources := panelUpgradeSources(cfg, testReleaseAssets+"/SHA256SUMS")
	if want := []string{"https://gh-proxy.org/", "https://ghfast.top/", "https://cors.isteed.cc/", "https://gh.noki.icu/", ""}; !slices.Equal(sources, want) {
		t.Fatalf("panelUpgradeSources = %q, want %q", sources, want)
	}
	tests := []struct {
		releaseSource string
		sources       []string
		want          []string
	}{
		{releaseSource: releaseSourceGitHubAPI, sources: sources, want: []string{"", "https://gh-proxy.org/", "https://ghfast.top/", "https://cors.isteed.cc/", "https://gh.noki.icu/"}},
		{releaseSource: "https://cors.isteed.cc/", sources: sources, want: []string{"", "https://gh-proxy.org/", "https://ghfast.top/", "https://gh.noki.icu/"}},
		{releaseSource: "https://gh.noki.icu/", sources: sources, want: []string{"", "https://gh-proxy.org/", "https://ghfast.top/", "https://cors.isteed.cc/"}},
		{
			releaseSource: "https://cors.isteed.cc/",
			sources:       []string{"https://CORS.isteed.cc:443/mirror/", "http://cors.isteed.cc/", "https://cors.isteed.cc.:8443/", "https://cors.isteed.cc.example/", "https://isteed.cc/", ""},
			want:          []string{"", "https://cors.isteed.cc.example/", "https://isteed.cc/"},
		},
	}
	for _, tt := range tests {
		if got := panelChecksumsSources(tt.sources, tt.releaseSource); !slices.Equal(got, tt.want) {
			t.Errorf("panelChecksumsSources(%q, %q) = %q, want %q", tt.sources, tt.releaseSource, got, tt.want)
		}
	}
}

func TestInstallVerifiedPanelReleaseRefusesUnverifiedBinary(t *testing.T) {
	binary := newPanelReleaseBinary()
	goodSums := []byte(sha256Hex(binary) + "  terraria-panel\n")
	tests := []struct {
		name          string
		withChecksums bool
		sums          []byte // nil: SHA256SUMS answers sumsStatus
		sumsStatus    int
		serveBinary   func(http.ResponseWriter)
		wantError     string
		// A missing checksum is detected before the binary is downloaded at all.
		wantBinaryRequests int
	}{
		{
			name:               "checksum mismatch",
			withChecksums:      true,
			sums:               []byte(sha256Hex([]byte("another build")) + "  terraria-panel\n"),
			serveBinary:        func(writer http.ResponseWriter) { serveBytes(writer, binary) },
			wantError:          "SHA-256 校验失败",
			wantBinaryRequests: 1,
		},
		{
			name:          "missing terraria-panel entry",
			withChecksums: true,
			sums:          []byte(sha256Hex(binary) + "  build-manifest.json\n"),
			serveBinary:   func(writer http.ResponseWriter) { serveBytes(writer, binary) },
			wantError:     "SHA256SUMS 中没有 terraria-panel 的有效校验值",
		},
		{
			name:          "malformed terraria-panel entry",
			withChecksums: true,
			sums:          []byte("not-a-sha256  terraria-panel\n" + string(goodSums)),
			serveBinary:   func(writer http.ResponseWriter) { serveBytes(writer, binary) },
			wantError:     "SHA256SUMS 中没有 terraria-panel 的有效校验值",
		},
		{
			name:          "release without SHA256SUMS",
			withChecksums: false,
			serveBinary:   func(writer http.ResponseWriter) { serveBytes(writer, binary) },
			wantError:     "没有提供 SHA256SUMS 校验文件",
		},
		{
			name:          "SHA256SUMS download fails",
			withChecksums: true,
			sums:          nil,
			sumsStatus:    http.StatusServiceUnavailable,
			serveBinary:   func(writer http.ResponseWriter) { serveBytes(writer, binary) },
			wantError:     "下载 SHA256SUMS 校验文件失败",
		},
		{
			// github.com itself answers that the tag has no SHA256SUMS.
			name:          "GitHub has no SHA256SUMS for the tag",
			withChecksums: true,
			sums:          nil,
			sumsStatus:    http.StatusNotFound,
			serveBinary:   func(writer http.ResponseWriter) { serveBytes(writer, binary) },
			wantError:     "GitHub 上没有版本 v9.9.9 的 SHA256SUMS",
		},
		{
			name:          "truncated binary with a consistent length",
			withChecksums: true,
			sums:          goodSums,
			serveBinary: func(writer http.ResponseWriter) {
				serveBytes(writer, binary[:len(binary)-4096])
			},
			wantError:          "SHA-256 校验失败",
			wantBinaryRequests: 1,
		},
		{
			name:          "connection closed before the declared length",
			withChecksums: true,
			sums:          goodSums,
			serveBinary: func(writer http.ResponseWriter) {
				writer.Header().Set("Content-Type", "application/octet-stream")
				writer.Header().Set("Content-Length", strconv.Itoa(len(binary)))
				writer.WriteHeader(http.StatusOK)
				_, _ = writer.Write(binary[:len(binary)/2])
			},
			wantError:          "下载失败",
			wantBinaryRequests: 1,
		},
		{
			name:          "binary below the minimum size",
			withChecksums: true,
			sums:          []byte(sha256Hex(binary[:1024]) + "  terraria-panel\n"),
			serveBinary: func(writer http.ResponseWriter) {
				serveBytes(writer, binary[:1024])
			},
			wantError:          "下载不完整",
			wantBinaryRequests: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
				switch {
				case strings.HasSuffix(request.URL.Path, "/SHA256SUMS") && tt.sums != nil:
					serveBytes(writer, tt.sums)
				case strings.HasSuffix(request.URL.Path, "/SHA256SUMS") && tt.sumsStatus != 0:
					http.Error(writer, http.StatusText(tt.sumsStatus), tt.sumsStatus)
				case strings.HasSuffix(request.URL.Path, "/terraria-panel"):
					tt.serveBinary(writer)
				default:
					http.NotFound(writer, request)
				}
			})
			servePanelReleaseFrom(t, server)
			execPath := writeCurrentPanelBinary(t)

			err := installGitHubRelease(selfUpgradeTestConfig(), panelTestRelease(tt.withChecksums), execPath)
			if err == nil {
				t.Fatal("installVerifiedPanelRelease accepted an unverified binary")
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), tt.wantError)
			}
			if got := server.requested("/terraria-panel"); got != tt.wantBinaryRequests {
				t.Fatalf("binary was requested %d times, want %d", got, tt.wantBinaryRequests)
			}
			assertCurrentPanelBinaryUntouched(t, execPath)
		})
	}
}

func TestReleaseChecksumForMatchesTrShEntryRules(t *testing.T) {
	hash := sha256Hex([]byte("panel"))
	tests := []struct {
		name   string
		sums   string
		want   string
		wantOK bool
	}{
		{name: "LF release", sums: hash + "  terraria-panel\n", want: hash, wantOK: true},
		{name: "CRLF release up to v1.5.4", sums: hash + "  terraria-panel\r\n", want: hash, wantOK: true},
		{name: "upper-case hash", sums: strings.ToUpper(hash) + "  terraria-panel\n", want: hash, wantOK: true},
		{name: "no final newline", sums: hash + "  terraria-panel", want: hash, wantOK: true},
		{name: "first entry wins", sums: hash + "  terraria-panel\n" + sha256Hex([]byte("other")) + "  terraria-panel\n", want: hash, wantOK: true},
		{name: "other assets only", sums: hash + "  build-manifest.json\n"},
		{name: "similar name", sums: hash + "  terraria-panel.new\n"},
		{name: "short hash", sums: hash[:63] + "  terraria-panel\n"},
		{name: "non-hex hash", sums: strings.Repeat("g", 64) + "  terraria-panel\n"},
		{name: "empty", sums: ""},
		{name: "HTML error page", sums: "<!DOCTYPE html><html><body>404</body></html>\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := releaseChecksumFor([]byte(tt.sums), panelReleaseBinaryAsset)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("releaseChecksumFor = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// tr.sh menu [4] downloads to tr-panel.new and tr-panel.new.sha256 in the same
// directory; the panel downloads into files of its own, so neither a second
// upgrade nor tr.sh can rewrite a binary after the panel has verified it.
func TestInstallVerifiedPanelReleaseDownloadsIntoFilesOfItsOwn(t *testing.T) {
	binary := newPanelReleaseBinary()
	server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
			serveBytes(writer, []byte(sha256Hex(binary)+"  terraria-panel\n"))
		case strings.HasSuffix(request.URL.Path, "/terraria-panel"):
			serveBytes(writer, binary)
		default:
			http.NotFound(writer, request)
		}
	})
	execPath := writeCurrentPanelBinary(t)
	sentinels := map[string][]byte{
		execPath + ".new":        []byte("tr.sh download in progress\n"),
		execPath + ".new.sha256": []byte("tr.sh SHA256SUMS\n"),
	}
	for path, content := range sentinels {
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	servePanelReleaseFrom(t, server)
	if err := installGitHubRelease(selfUpgradeTestConfig(), panelTestRelease(true), execPath); err != nil {
		t.Fatalf("installVerifiedPanelRelease: %v", err)
	}

	assertPanelBinaryInstalled(t, execPath, binary)
	for path, content := range sentinels {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, content) {
			t.Fatalf("%s was touched by the panel upgrade: %q, %v", path, got, err)
		}
	}
	assertDirEntries(t, filepath.Dir(execPath), "tr-panel", "tr-panel.bak", "tr-panel.new", "tr-panel.new.sha256")
}

// Like tr.sh's download_release_binary, a source whose binary fails
// verification does not block the upgrade: the next source is tried. The
// SHA256SUMS the binaries are checked against comes from GitHub itself.
func TestInstallVerifiedPanelReleaseFallsBackToTheNextSourceOnFailedVerification(t *testing.T) {
	binary := newPanelReleaseBinary()
	staleBinary := newPanelReleaseBinary()
	copy(staleBinary[len(staleBinary)-8:], "stale!!!")
	goodSums := []byte(sha256Hex(binary) + "  terraria-panel\n")

	tests := []struct {
		name   string
		mirror func(writer http.ResponseWriter, asset string)
	}{
		{
			name: "plain-text rate limit page instead of the binary",
			mirror: func(writer http.ResponseWriter, asset string) {
				writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = writer.Write([]byte("访问过于频繁，请稍后再试\n"))
			},
		},
		{
			name: "stale cached binary",
			mirror: func(writer http.ResponseWriter, asset string) {
				serveBytes(writer, staleBinary)
			},
		},
		{
			name: "unreachable mirror",
			mirror: func(writer http.ResponseWriter, asset string) {
				http.Error(writer, "bad gateway", http.StatusBadGateway)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
				source, asset := "", request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
				if parts := strings.SplitN(strings.TrimPrefix(request.URL.Path, "/"), "/", 2); len(parts) == 2 {
					source = parts[0]
				}
				switch {
				case source == "mirror":
					tt.mirror(writer, asset)
				case source == "github" && asset == "SHA256SUMS":
					serveBytes(writer, goodSums)
				case source == "github" && asset == "terraria-panel":
					serveBytes(writer, binary)
				default:
					http.NotFound(writer, request)
				}
			})
			usePanelUpgradeSources(t, server.URL+"/mirror/", server.URL+"/github/")
			execPath := writeCurrentPanelBinary(t)

			if err := installGitHubRelease(selfUpgradeTestConfig(), panelTestRelease(true), execPath); err != nil {
				t.Fatalf("installVerifiedPanelRelease: %v", err)
			}

			assertPanelBinaryInstalled(t, execPath, binary)
			assertDirEntries(t, filepath.Dir(execPath), "tr-panel", "tr-panel.bak")
			want := []string{
				"/github/" + testReleaseAssets + "/SHA256SUMS",
				"/mirror/" + testReleaseAssets + "/terraria-panel",
				"/github/" + testReleaseAssets + "/terraria-panel",
			}
			if got := server.requestLog(); strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("requests = %q, want %q", got, want)
			}
		})
	}
}

// Only when GitHub itself cannot deliver SHA256SUMS does it come from a
// mirror, the first one whose copy lists the binary. The binary may then come
// from any source that matches it, and the upgrade says that it was checked
// against a mirror's copy only.
func TestInstallVerifiedPanelReleaseTakesSHA256SUMSFromAMirrorOnlyWhenGitHubFails(t *testing.T) {
	binary := newPanelReleaseBinary()
	goodSums := []byte(sha256Hex(binary) + "  terraria-panel\n")
	server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasPrefix(request.URL.Path, "/github/"):
			http.Error(writer, "unavailable", http.StatusServiceUnavailable)
		case strings.HasPrefix(request.URL.Path, "/ratelimited/") && strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
			writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = writer.Write([]byte("访问过于频繁，请稍后再试\n"))
		case strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
			serveBytes(writer, goodSums)
		default:
			serveBytes(writer, binary)
		}
	})
	usePanelUpgradeSources(t, server.URL+"/ratelimited/", server.URL+"/mirror/", server.URL+"/github/")
	execPath := writeCurrentPanelBinary(t)

	verification, err := installVerifiedPanelRelease(selfUpgradeTestConfig(), panelTestRelease(true), releaseSourceGitHubAPI, execPath)
	if err != nil {
		t.Fatalf("installVerifiedPanelRelease: %v", err)
	}

	assertPanelBinaryInstalled(t, execPath, binary)
	want := []string{
		"/github/" + testReleaseAssets + "/SHA256SUMS",
		"/ratelimited/" + testReleaseAssets + "/SHA256SUMS",
		"/mirror/" + testReleaseAssets + "/SHA256SUMS",
		"/ratelimited/" + testReleaseAssets + "/terraria-panel",
	}
	if got := server.requestLog(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requests = %q, want %q", got, want)
	}
	if verification.fromGitHub() || verification.ChecksumsSource != server.URL+"/mirror/" {
		t.Fatalf("verification = %+v, want a mirror copy of SHA256SUMS from %s", verification, server.URL+"/mirror/")
	}
	for _, want := range []string{"镜像 " + server.URL + "/mirror/", "只能确认下载完整", "不能确认文件来自 GitHub 官方发布"} {
		if !strings.Contains(verification.summary(), want) {
			t.Fatalf("summary = %q, want it to contain %q", verification.summary(), want)
		}
	}
}

// SHA256SUMS from GitHub itself is a small file: a host that cannot reach
// GitHub gets to the mirrors after the short panelChecksumsGitHubTimeout, not
// after the download timeout meant for the binary. Every download also has an
// overall deadline and a size cap, the idle timeout alone would let a source
// that trickles bytes, or sends an endless body, hold the upgrade (and with it
// selfUpgradeMu) forever or fill the disk.
func TestInstallVerifiedPanelReleaseAsksGitHubForSHA256SUMSWithAShortTimeout(t *testing.T) {
	server := newVerifyingReleaseServer(t)
	usePanelUpgradeSources(t, server.URL+"/mirror/", server.URL+"/github/")
	type download struct {
		path   string
		limits utils.DownloadLimits
	}
	var mu sync.Mutex
	var downloads []download
	previous := panelUpgradeDownloadOnce
	panelUpgradeDownloadOnce = func(sourceURL string, path string, limits utils.DownloadLimits) error {
		mu.Lock()
		downloads = append(downloads, download{path: strings.TrimPrefix(sourceURL, server.URL), limits: limits})
		mu.Unlock()
		if strings.HasPrefix(sourceURL, server.URL+"/github/") && strings.HasSuffix(sourceURL, "/SHA256SUMS") {
			return errors.New("dial tcp: i/o timeout")
		}
		return previous(sourceURL, path, limits)
	}
	t.Cleanup(func() { panelUpgradeDownloadOnce = previous })
	cfg := selfUpgradeTestConfig()
	cfg.DownloadTimeout = 600
	execPath := writeCurrentPanelBinary(t)

	if err := installGitHubRelease(cfg, panelTestRelease(true), execPath); err != nil {
		t.Fatalf("installVerifiedPanelRelease: %v", err)
	}

	sumsLimits := utils.DownloadLimits{IdleTimeout: 600 * time.Second, Deadline: panelChecksumsDownloadDeadline, MaxBytes: releaseChecksumsMaxSize}
	githubSumsLimits := sumsLimits
	githubSumsLimits.IdleTimeout = panelChecksumsGitHubTimeout
	want := []download{
		{path: "/github/" + testReleaseAssets + "/SHA256SUMS", limits: githubSumsLimits},
		{path: "/mirror/" + testReleaseAssets + "/SHA256SUMS", limits: sumsLimits},
		{path: "/mirror/" + testReleaseAssets + "/terraria-panel", limits: utils.DownloadLimits{IdleTimeout: 600 * time.Second, Deadline: panelBinaryDownloadDeadline, MaxBytes: panelBinaryMaxSize}},
	}
	if !slices.Equal(downloads, want) {
		t.Fatalf("downloads = %+v, want %+v", downloads, want)
	}
	if panelChecksumsGitHubTimeout > 15*time.Second {
		t.Fatalf("panelChecksumsGitHubTimeout = %v, want a short timeout", panelChecksumsGitHubTimeout)
	}
	if panelChecksumsDownloadDeadline <= 0 || panelChecksumsDownloadDeadline > time.Minute ||
		panelBinaryDownloadDeadline <= 0 || panelBinaryDownloadDeadline > 15*time.Minute {
		t.Fatalf("deadlines: SHA256SUMS %v, binary %v; want both set and bounded", panelChecksumsDownloadDeadline, panelBinaryDownloadDeadline)
	}
	if panelBinaryMaxSize < 64*1024*1024 || panelBinaryMaxSize > 1024*1024*1024 {
		t.Fatalf("panelBinaryMaxSize = %d, want a generous but bounded cap", panelBinaryMaxSize)
	}
}

// A source that never finishes (a trickle that never idles for the idle
// timeout) costs the upgrade one deadline, not the service: SelfUpgrade
// fails, releases selfUpgradeMu and a later upgrade can run.
func TestSelfUpgradeReleasesTheLockWhenADownloadHangs(t *testing.T) {
	binary := newPanelReleaseBinary()
	stop := make(chan struct{})
	server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/SHA256SUMS") {
			serveBytes(writer, []byte(sha256Hex(binary)+"  terraria-panel\n"))
			return
		}
		writer.Header().Set("Content-Type", "application/octet-stream")
		writer.WriteHeader(http.StatusOK)
		flusher := writer.(http.Flusher)
		for {
			if _, err := writer.Write([]byte{0x7f}); err != nil {
				return
			}
			flusher.Flush()
			select {
			case <-request.Context().Done():
				return
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	})
	t.Cleanup(func() { close(stop) })
	servePanelReleaseFrom(t, server)
	previousDeadline := panelBinaryDownloadDeadline
	panelBinaryDownloadDeadline = 300 * time.Millisecond
	t.Cleanup(func() { panelBinaryDownloadDeadline = previousDeadline })
	execPath := writeCurrentPanelBinary(t)
	seams := replaceSelfUpgradeSeams(t, panelTestRelease(true), nil, execPath)

	code, body := postSelfUpgrade(t)
	message, _ := body["error"].(string)
	if code != http.StatusInternalServerError || !strings.Contains(message, "did not finish within 300ms") {
		t.Fatalf("upgrade: %d %q, want a failure naming the deadline", code, message)
	}
	assertSelfUpgradeUnlocked(t)
	assertCurrentPanelBinaryUntouched(t, execPath)
	if len(seams.restarted) != 0 {
		t.Fatal("the service was restarted although nothing was installed")
	}
}

// Retry rounds work like utils.DownloadWithRetry, for SHA256SUMS and for the
// binary alike, except that a source whose content failed verification is not
// downloaded from again. The final error says how many sources and rounds
// were tried, also for a single source.
func TestInstallVerifiedPanelReleaseRetriesOnlySourcesThatFailedToDeliver(t *testing.T) {
	binary := newPanelReleaseBinary()
	staleBinary := newPanelReleaseBinary()
	copy(staleBinary[len(staleBinary)-8:], "stale!!!")
	goodSums := []byte(sha256Hex(binary) + "  terraria-panel\n")
	const sums, panel = testReleaseAssets + "/SHA256SUMS", testReleaseAssets + "/terraria-panel"

	t.Run("a flaky GitHub succeeds in the next round", func(t *testing.T) {
		var flakySums, flakyBinary atomic.Int32
		server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
			switch {
			case strings.HasPrefix(request.URL.Path, "/stale/") && strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
				writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = writer.Write([]byte("访问过于频繁，请稍后再试\n"))
			case strings.HasPrefix(request.URL.Path, "/stale/"):
				serveBytes(writer, staleBinary)
			case strings.HasSuffix(request.URL.Path, "/SHA256SUMS") && flakySums.Add(1) == 1,
				strings.HasSuffix(request.URL.Path, "/terraria-panel") && flakyBinary.Add(1) == 1:
				http.Error(writer, "unavailable", http.StatusServiceUnavailable)
			case strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
				serveBytes(writer, goodSums)
			default:
				serveBytes(writer, binary)
			}
		})
		delays := usePanelUpgradeSources(t, server.URL+"/stale/", server.URL+"/flaky/")
		cfg := selfUpgradeTestConfig()
		cfg.DownloadRetries = 3
		execPath := writeCurrentPanelBinary(t)

		verification, err := installVerifiedPanelRelease(cfg, panelTestRelease(true), releaseSourceGitHubAPI, execPath)
		if err != nil {
			t.Fatalf("installVerifiedPanelRelease: %v", err)
		}

		assertPanelBinaryInstalled(t, execPath, binary)
		assertDirEntries(t, filepath.Dir(execPath), "tr-panel", "tr-panel.bak")
		if !verification.ChecksumsFromGitHub {
			t.Fatalf("verification = %+v, want SHA256SUMS from GitHub", verification)
		}
		want := []string{
			// SHA256SUMS: GitHub fails to deliver, the mirror's copy is invalid; GitHub again.
			"/flaky/" + sums, "/stale/" + sums,
			"/flaky/" + sums,
			// Binary: the mirror's is stale, GitHub fails to deliver; GitHub again.
			"/stale/" + panel, "/flaky/" + panel,
			"/flaky/" + panel,
		}
		if got := server.requestLog(); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("requests = %q, want %q", got, want)
		}
		if !slices.Equal(*delays, []int{1, 1}) {
			t.Fatalf("retry delays for rounds %v, want [1 1]: one retry for SHA256SUMS, one for the binary", *delays)
		}
	})

	tests := []struct {
		name string
		// sources are the mirrors, then GitHub itself.
		sources []string
		// retries is cfg.DownloadRetries; a failed download is retried, a
		// failed verification is not.
		retries       int
		wantRequests  []string
		wantDelays    []int
		wantError     []string
		binaryFetches int
	}{
		{
			// The mirror's SHA256SUMS matches no binary, so it is not final:
			// GitHub, which failed to deliver one, is asked again in the
			// rounds after it.
			name:    "every source fails",
			sources: []string{"/stale/", "/down/"},
			retries: 2,
			wantRequests: []string{
				"/down/" + sums, "/stale/" + sums,
				"/stale/" + panel, "/down/" + panel, "/down/" + panel, "/down/" + panel,
				"/down/" + sums,
				"/down/" + sums,
			},
			wantDelays:    []int{1, 2, 1, 2},
			wantError:     []string{"已尝试 2 个下载源共 3 轮，均未通过下载或 SHA-256 校验，已拒绝安装", "下载失败", "503"},
			binaryFetches: 4,
		},
		{
			name:          "a single source that never delivers",
			sources:       []string{"/down/"},
			retries:       2,
			wantRequests:  []string{"/down/" + sums, "/down/" + sums, "/down/" + sums},
			wantDelays:    []int{1, 2},
			wantError:     []string{"已从 1 个来源（先 GitHub 直连，再镜像）尝试 3 轮，均未取得有效的 SHA256SUMS，已拒绝安装未经校验的二进制", "下载 SHA256SUMS 校验文件失败", "503"},
			binaryFetches: 0,
		},
		{
			name:          "a single source without retries",
			sources:       []string{"/down/"},
			retries:       0,
			wantRequests:  []string{"/down/" + sums},
			wantError:     []string{"已从 1 个来源（先 GitHub 直连，再镜像）尝试 1 轮", "下载 SHA256SUMS 校验文件失败"},
			binaryFetches: 0,
		},
		{
			name:          "a single source whose SHA256SUMS fails verification",
			sources:       []string{"/garbled/"},
			retries:       2,
			wantRequests:  []string{"/garbled/" + sums},
			wantError:     []string{"已从 1 个来源（先 GitHub 直连，再镜像）尝试 1 轮", "SHA256SUMS 中没有 terraria-panel 的有效校验值"},
			binaryFetches: 0,
		},
		{
			name:          "a single source whose binary fails verification",
			sources:       []string{"/stale/"},
			retries:       2,
			wantRequests:  []string{"/stale/" + sums, "/stale/" + panel},
			wantError:     []string{"已尝试 1 个下载源共 1 轮", "SHA-256 校验失败"},
			binaryFetches: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
				switch {
				case strings.HasPrefix(request.URL.Path, "/down/"):
					http.Error(writer, "unavailable", http.StatusServiceUnavailable)
				case strings.HasPrefix(request.URL.Path, "/garbled/"):
					serveBytes(writer, []byte("not-a-sha256  terraria-panel\n"))
				case strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
					serveBytes(writer, goodSums)
				default:
					serveBytes(writer, staleBinary)
				}
			})
			sources := make([]string, 0, len(tt.sources))
			for _, source := range tt.sources {
				sources = append(sources, server.URL+source)
			}
			delays := usePanelUpgradeSources(t, sources...)
			cfg := selfUpgradeTestConfig()
			cfg.DownloadRetries = tt.retries
			execPath := writeCurrentPanelBinary(t)

			err := installGitHubRelease(cfg, panelTestRelease(true), execPath)
			if err == nil {
				t.Fatal("installVerifiedPanelRelease installed although no source passed verification")
			}
			for _, want := range tt.wantError {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
				}
			}
			// The downloader's own count ("after 0 retries") would contradict the rounds tried.
			if strings.Contains(err.Error(), "retries") {
				t.Fatalf("error = %q, want no retry count of a single download in it", err.Error())
			}
			assertCurrentPanelBinaryUntouched(t, execPath)
			if got := server.requested("/terraria-panel"); got != tt.binaryFetches {
				t.Fatalf("binary was requested %d times, want %d", got, tt.binaryFetches)
			}
			if got := server.requestLog(); strings.Join(got, "\n") != strings.Join(tt.wantRequests, "\n") {
				t.Fatalf("requests = %q, want %q", got, tt.wantRequests)
			}
			if !slices.Equal(*delays, tt.wantDelays) {
				t.Fatalf("retry delays for rounds %v, want %v", *delays, tt.wantDelays)
			}
		})
	}
}

type selfUpgradeHandlerSeams struct {
	fetches   atomic.Int32
	restarted chan struct{}
	// releaseSource is the source the fetch reports for the release JSON.
	releaseSource string
}

// replaceSelfUpgradeSeams keeps SelfUpgrade off GitHub, away from the test
// binary and from systemctl: the release comes from fetch, the binary to
// replace is execPath and the restart is only recorded.
func replaceSelfUpgradeSeams(t *testing.T, release *githubRelease, fetchErr error, execPath string) *selfUpgradeHandlerSeams {
	t.Helper()
	seams := &selfUpgradeHandlerSeams{restarted: make(chan struct{}, 4)}
	previousFetch, previousExecutable, previousRestart := fetchSelfUpgradeRelease, selfUpgradeExecutable, restartPanelService
	previousVersion := buildinfo.Version
	fetchSelfUpgradeRelease = func(string) (*githubRelease, string, error) {
		seams.fetches.Add(1)
		return release, seams.releaseSource, fetchErr
	}
	selfUpgradeExecutable = func() (string, error) { return execPath, nil }
	restartPanelService = func() { seams.restarted <- struct{}{} }
	buildinfo.Version = "1.0.0"
	t.Cleanup(func() {
		fetchSelfUpgradeRelease, selfUpgradeExecutable, restartPanelService = previousFetch, previousExecutable, previousRestart
		buildinfo.Version = previousVersion
	})
	return seams
}

// releaseSelfUpgradeLock leaves selfUpgradeMu unlocked whether it is held or
// not, so that a test that fails while the lock is taken (a successful install
// keeps it until the restart) cannot block the tests after it.
func releaseSelfUpgradeLock() {
	selfUpgradeMu.TryLock()
	selfUpgradeMu.Unlock()
}

// postSelfUpgrade calls the handler. The lock cleanup is registered before the
// call, so it is in place before anything in the test can fail.
func postSelfUpgrade(t *testing.T) (int, map[string]any) {
	t.Helper()
	t.Cleanup(releaseSelfUpgradeLock)
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/system/upgrade", nil)
	SelfUpgrade(ctx)
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response %q: %v", recorder.Body.String(), err)
	}
	return recorder.Code, body
}

func assertSelfUpgradeUnlocked(t *testing.T) {
	t.Helper()
	if !selfUpgradeMu.TryLock() {
		t.Fatal("SelfUpgrade kept the upgrade lock")
	}
	selfUpgradeMu.Unlock()
}

func TestSelfUpgradeRefusesWhileAnotherUpgradeRuns(t *testing.T) {
	execPath := writeCurrentPanelBinary(t)
	seams := replaceSelfUpgradeSeams(t, &githubRelease{TagName: "v9.9.9"}, nil, execPath)
	if !selfUpgradeMu.TryLock() {
		t.Fatal("the upgrade lock is already held: an earlier test leaked it")
	}
	t.Cleanup(releaseSelfUpgradeLock)
	// The running upgrade downloads into a file of its own; a refused request
	// must not take it for what a killed upgrade left behind.
	inFlight := filepath.Join(filepath.Dir(execPath), panelUpgradeTempPrefix+"1234567")
	if err := os.WriteFile(inFlight, []byte("download in progress"), 0o600); err != nil {
		t.Fatalf("write %s: %v", inFlight, err)
	}

	code, body := postSelfUpgrade(t)
	if code != http.StatusConflict {
		t.Fatalf("status = %d, want %d: %v", code, http.StatusConflict, body)
	}
	if message, _ := body["error"].(string); !strings.Contains(message, "面板升级正在进行中") {
		t.Fatalf("error = %q, want a clear in-progress message", message)
	}
	if got := seams.fetches.Load(); got != 0 {
		t.Fatalf("a refused upgrade fetched the release %d times", got)
	}
	assertCurrentPanelBinaryUntouched(t, execPath, filepath.Base(inFlight))
	if got, err := os.ReadFile(inFlight); err != nil || string(got) != "download in progress" {
		t.Fatalf("the running upgrade's download was touched: %q, %v", got, err)
	}
}

func TestSelfUpgradeReleasesTheLockWhenNothingIsInstalled(t *testing.T) {
	binary := newPanelReleaseBinary()
	server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
			serveBytes(writer, []byte(sha256Hex([]byte("another build"))+"  terraria-panel\n"))
		default:
			serveBytes(writer, binary)
		}
	})
	servePanelReleaseFrom(t, server)
	tests := []struct {
		name      string
		release   *githubRelease
		fetchErr  error
		wantCode  int
		wantInMsg string
	}{
		{name: "release lookup fails", fetchErr: errors.New("无法连接 GitHub Releases API"), wantCode: http.StatusInternalServerError, wantInMsg: "无法连接"},
		{name: "already up to date", release: &githubRelease{TagName: "v1.0.0"}, wantCode: http.StatusOK, wantInMsg: "已是最新版本"},
		{name: "checksum mismatch", release: panelTestRelease(true), wantCode: http.StatusInternalServerError, wantInMsg: "SHA-256 校验失败"},
		{
			name:      "binary outside the repository",
			release:   panelTestReleaseWithAssets("v9.9.9", "https://evil.example/terraria-panel", testReleaseAssets+"/SHA256SUMS", true),
			wantCode:  http.StatusInternalServerError,
			wantInMsg: "不是本仓库的 GitHub Releases 地址",
		},
		{
			name:      "malformed tag",
			release:   panelTestReleaseWithAssets("v9.9.9-", testReleaseAssets+"-/terraria-panel", testReleaseAssets+"-/SHA256SUMS", true),
			wantCode:  http.StatusInternalServerError,
			wantInMsg: "不是合法的 release tag",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			execPath := writeCurrentPanelBinary(t)
			seams := replaceSelfUpgradeSeams(t, tt.release, tt.fetchErr, execPath)
			for attempt := 1; attempt <= 2; attempt++ {
				code, body := postSelfUpgrade(t)
				message, _ := body["error"].(string)
				if message == "" {
					message, _ = body["message"].(string)
				}
				if code != tt.wantCode || !strings.Contains(message, tt.wantInMsg) {
					t.Fatalf("attempt %d: %d %q, want %d and a message containing %q", attempt, code, message, tt.wantCode, tt.wantInMsg)
				}
			}
			if got := seams.fetches.Load(); got != 2 {
				t.Fatalf("release fetched %d times, want once per request", got)
			}
			assertSelfUpgradeUnlocked(t)
			assertCurrentPanelBinaryUntouched(t, execPath)
			if len(seams.restarted) != 0 {
				t.Fatal("the service was restarted although nothing was installed")
			}
		})
	}
}

func TestSelfUpgradeKeepsTheLockAfterInstallingUntilTheServiceRestarts(t *testing.T) {
	binary := newPanelReleaseBinary()
	server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
			serveBytes(writer, []byte(sha256Hex(binary)+"  terraria-panel\n"))
		default:
			serveBytes(writer, binary)
		}
	})
	servePanelReleaseFrom(t, server)
	execPath := writeCurrentPanelBinary(t)
	seams := replaceSelfUpgradeSeams(t, panelTestRelease(true), nil, execPath)

	// postSelfUpgrade has registered releaseSelfUpgradeLock: the lock this
	// install keeps is released after the test even if a check below fails.
	code, body := postSelfUpgrade(t)
	if code != http.StatusOK || body["upgraded"] != true {
		t.Fatalf("first upgrade: %d %v, want 200 with upgraded=true", code, body)
	}
	// SHA256SUMS came from GitHub itself (servePanelReleaseFrom): no mirror-copy warning.
	if message, _ := body["message"].(string); body["verifiedByGitHub"] != true || strings.Contains(message, "注意") {
		t.Fatalf("first upgrade: verifiedByGitHub=%v message=%q, want verified by GitHub without a warning", body["verifiedByGitHub"], message)
	}
	select {
	case <-seams.restarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the service restart was not scheduled")
	}
	if selfUpgradeMu.TryLock() {
		selfUpgradeMu.Unlock()
		t.Fatal("the upgrade lock was released before the service restarted")
	}
	assertPanelBinaryInstalled(t, execPath, binary)

	// A second request before the restart must not install again: that would
	// replace the .bak of the previous version with the new binary.
	code, body = postSelfUpgrade(t)
	if code != http.StatusConflict {
		t.Fatalf("second upgrade: %d %v, want %d", code, body, http.StatusConflict)
	}
	if got := seams.fetches.Load(); got != 1 {
		t.Fatalf("release fetched %d times, want only by the first request", got)
	}
	assertPanelBinaryInstalled(t, execPath, binary)
	assertDirEntries(t, filepath.Dir(execPath), "tr-panel", "tr-panel.bak")
}

// An upgrade killed mid-download (panel crash, kill -9, power loss) never ran
// its deferred removals. The next upgrade request removes the download files
// it left next to the binary as soon as it holds the upgrade lock, whatever
// happens afterwards; files that are not panel upgrade downloads stay.
func TestSelfUpgradeRemovesDownloadsLeftByAKilledUpgrade(t *testing.T) {
	binary := newPanelReleaseBinary()
	server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasPrefix(request.URL.Path, "/mismatch/") && strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
			serveBytes(writer, []byte(sha256Hex([]byte("another build"))+"  terraria-panel\n"))
		case strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
			serveBytes(writer, []byte(sha256Hex(binary)+"  terraria-panel\n"))
		default:
			serveBytes(writer, binary)
		}
	})
	tests := []struct {
		name      string
		source    string
		release   *githubRelease
		fetchErr  error
		wantCode  int
		installed bool
	}{
		{name: "before a successful upgrade", source: "/", release: panelTestRelease(true), wantCode: http.StatusOK, installed: true},
		{name: "before a failed verification", source: "/mismatch/", release: panelTestRelease(true), wantCode: http.StatusInternalServerError},
		{name: "when the panel is already up to date", source: "/", release: &githubRelease{TagName: "v1.0.0"}, wantCode: http.StatusOK},
		{name: "when the release lookup fails", source: "/", fetchErr: errors.New("无法连接 GitHub Releases API"), wantCode: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usePanelUpgradeSources(t, server.URL+tt.source)
			execPath := writeCurrentPanelBinary(t)
			dir := filepath.Dir(execPath)
			stale := map[string][]byte{
				panelUpgradeTempPrefix + "3141592653": binary[:len(binary)/3], // binary cut off mid-download
				panelUpgradeTempPrefix + "2718281828": []byte(sha256Hex(binary) + "  terraria-panel\n"),
				panelUpgradeTempPrefix + "1":          nil, // created, download not started
			}
			for name, content := range stale {
				if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
					t.Fatalf("write %s: %v", name, err)
				}
			}
			// tr.sh's download and a directory are not panel upgrade downloads.
			kept := []string{"tr-panel.new", panelUpgradeTempPrefix + "dir"}
			if err := os.WriteFile(filepath.Join(dir, kept[0]), []byte("tr.sh download\n"), 0o644); err != nil {
				t.Fatalf("write %s: %v", kept[0], err)
			}
			if err := os.Mkdir(filepath.Join(dir, kept[1]), 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", kept[1], err)
			}
			seams := replaceSelfUpgradeSeams(t, tt.release, tt.fetchErr, execPath)

			code, body := postSelfUpgrade(t)
			if code != tt.wantCode || (body["upgraded"] == true) != tt.installed {
				t.Fatalf("status = %d %v, want %d with upgraded=%v", code, body, tt.wantCode, tt.installed)
			}
			if tt.installed {
				select {
				case <-seams.restarted:
				case <-time.After(5 * time.Second):
					t.Fatal("the service restart was not scheduled")
				}
				assertPanelBinaryInstalled(t, execPath, binary)
				assertDirEntries(t, dir, append([]string{"tr-panel", "tr-panel.bak"}, kept...)...)
			} else {
				assertCurrentPanelBinaryUntouched(t, execPath, kept...)
			}
		})
	}
}

// malformedReleaseTags fail tr.sh's validate_version_tag; some of them would
// lead an asset URL out of the release or the repository.
var malformedReleaseTags = []string{
	"",
	"9.9.9",
	"v9.9",
	"v9.9.9.9",
	"V9.9.9",
	"v9.9.9-",
	"v9.9.9-.dev",
	"v9.9.9_dev",
	" v9.9.9",
	"v9.9.9 ",
	"v9.9.9\n",
	"v9.9.9/../../../../attacker/tr-panel-go/releases/download/v9.9.9",
	"v9.9.9-dev/../v1.0.0",
	"v9.9.9?x=1",
	"v9.9.9#x",
	"v9.9.9%2F..",
}

func TestPanelReleaseTagPatternMatchesTrShValidateVersionTag(t *testing.T) {
	for _, tag := range []string{"v1.5.6", "v1.5.7-dev.2", "v10.20.30", "v1.5.6-rc1", "v1.5.6-Beta-2.1"} {
		if !panelReleaseTagPattern.MatchString(tag) {
			t.Errorf("tag %q was refused", tag)
			continue
		}
		base := "https://github.com/ShourGG/tr-panel-go/releases/download/" + tag
		binaryURL, checksumsURL, err := panelReleaseAssetURLs(panelTestReleaseWithAssets(tag, base+"/terraria-panel", base+"/SHA256SUMS", true))
		if err != nil || binaryURL != base+"/terraria-panel" || checksumsURL != base+"/SHA256SUMS" {
			t.Errorf("panelReleaseAssetURLs(%q) = %q, %q, %v", tag, binaryURL, checksumsURL, err)
		}
	}
	for _, tag := range malformedReleaseTags {
		if panelReleaseTagPattern.MatchString(tag) {
			t.Errorf("malformed tag %q was accepted", tag)
		}
	}
}

// newVerifyingReleaseServer serves the binary and a SHA256SUMS that lists it
// for every path: whatever URL an upgrade downloads from would verify, so only
// the release checks can refuse it.
func newVerifyingReleaseServer(t *testing.T) *selfUpgradeServer {
	t.Helper()
	binary := newPanelReleaseBinary()
	return newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/SHA256SUMS") {
			serveBytes(writer, []byte(sha256Hex(binary)+"  terraria-panel\n"))
			return
		}
		serveBytes(writer, binary)
	})
}

// The release JSON may come from a third-party proxy (fetchChannelRelease);
// the tag it names has to be a release tag before any asset URL is built.
func TestInstallVerifiedPanelReleaseRefusesMalformedTags(t *testing.T) {
	server := newVerifyingReleaseServer(t)
	servePanelReleaseFrom(t, server)
	for _, tag := range malformedReleaseTags {
		t.Run(strconv.Quote(tag), func(t *testing.T) {
			// Listed under exactly the URLs the tag would give them.
			base := "https://github.com/ShourGG/tr-panel-go/releases/download/" + tag
			release := panelTestReleaseWithAssets(tag, base+"/terraria-panel", base+"/SHA256SUMS", true)
			execPath := writeCurrentPanelBinary(t)

			err := installGitHubRelease(selfUpgradeTestConfig(), release, execPath)
			if err == nil || !strings.Contains(err.Error(), "不是合法的 release tag") {
				t.Fatalf("installVerifiedPanelRelease(%q) = %v, want a malformed tag refused", tag, err)
			}
			if got := server.requestLog(); len(got) != 0 {
				t.Fatalf("assets of a malformed tag were downloaded: %q", got)
			}
			assertCurrentPanelBinaryUntouched(t, execPath)
		})
	}
}

// A proxy that answers for api.github.com must not get to choose the binary
// together with the SHA256SUMS it is checked against: both assets have to be
// listed under this repository's GitHub release URL of the tag.
func TestInstallVerifiedPanelReleaseRefusesAssetsOutsideTheRepository(t *testing.T) {
	server := newVerifyingReleaseServer(t)
	servePanelReleaseFrom(t, server)
	const repo = testReleaseAssets
	tests := []struct {
		name         string
		binaryURL    string
		checksumsURL string
		wantAsset    string
	}{
		{name: "binary and SHA256SUMS on another host", binaryURL: "https://evil.example/terraria-panel", checksumsURL: "https://evil.example/SHA256SUMS", wantAsset: "terraria-panel"},
		{name: "binary on another host", binaryURL: "https://evil.example/ShourGG/tr-panel-go/releases/download/v9.9.9/terraria-panel", checksumsURL: repo + "/SHA256SUMS", wantAsset: "terraria-panel"},
		{name: "SHA256SUMS on another host", binaryURL: repo + "/terraria-panel", checksumsURL: "https://evil.example/SHA256SUMS", wantAsset: "SHA256SUMS"},
		{name: "look-alike host", binaryURL: "https://github.com.evil.example/ShourGG/tr-panel-go/releases/download/v9.9.9/terraria-panel", checksumsURL: repo + "/SHA256SUMS", wantAsset: "terraria-panel"},
		{name: "binary of another repository", binaryURL: "https://github.com/attacker/tr-panel-go/releases/download/v9.9.9/terraria-panel", checksumsURL: repo + "/SHA256SUMS", wantAsset: "terraria-panel"},
		{name: "SHA256SUMS of another release", binaryURL: repo + "/terraria-panel", checksumsURL: "https://github.com/ShourGG/tr-panel-go/releases/download/v1.0.0/SHA256SUMS", wantAsset: "SHA256SUMS"},
		{name: "another asset of the release", binaryURL: repo + "/build-manifest.json", checksumsURL: repo + "/SHA256SUMS", wantAsset: "terraria-panel"},
		{name: "plain http", binaryURL: "http://github.com/ShourGG/tr-panel-go/releases/download/v9.9.9/terraria-panel", checksumsURL: repo + "/SHA256SUMS", wantAsset: "terraria-panel"},
		{name: "already behind a proxy", binaryURL: "https://gh.noki.icu/" + repo + "/terraria-panel", checksumsURL: "https://gh.noki.icu/" + repo + "/SHA256SUMS", wantAsset: "terraria-panel"},
		{name: "query string", binaryURL: repo + "/terraria-panel?x=1", checksumsURL: repo + "/SHA256SUMS", wantAsset: "terraria-panel"},
		{name: "path traversal", binaryURL: repo + "/../../../../attacker/tr-panel-go/releases/download/v9.9.9/terraria-panel", checksumsURL: repo + "/SHA256SUMS", wantAsset: "terraria-panel"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			execPath := writeCurrentPanelBinary(t)

			err := installGitHubRelease(selfUpgradeTestConfig(), panelTestReleaseWithAssets("v9.9.9", tt.binaryURL, tt.checksumsURL, true), execPath)
			if err == nil {
				t.Fatal("installVerifiedPanelRelease installed assets from outside the repository")
			}
			for _, want := range []string{"拒绝升级", "v9.9.9 的 " + tt.wantAsset + " 下载地址不是本仓库的 GitHub Releases 地址"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
				}
			}
			if got := server.requestLog(); len(got) != 0 {
				t.Fatalf("assets were downloaded although the release lists them outside the repository: %q", got)
			}
			assertCurrentPanelBinaryUntouched(t, execPath)
		})
	}
}

// unreachableSource answers like a source the host cannot reach through a
// gateway: 503. Not 404: a 404 from github.com itself is a definite "this
// release has no such asset" and ends the upgrade (githubSaysReleaseAssetMissing).
func unreachableSource(writer http.ResponseWriter) {
	http.Error(writer, "unreachable", http.StatusServiceUnavailable)
}

// assetServer serves a release asset (the last path segment) with handle, or
// is unreachable (unreachableSource) without one.
func assetServer(t *testing.T, handle func(writer http.ResponseWriter, asset string)) *selfUpgradeServer {
	t.Helper()
	return newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		if handle == nil {
			unreachableSource(writer)
			return
		}
		handle(writer, request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:])
	})
}

// serveRelease serves binary and a SHA256SUMS that lists the checksum of listed.
func serveRelease(binary []byte, listed []byte) func(http.ResponseWriter, string) {
	return func(writer http.ResponseWriter, asset string) {
		switch asset {
		case "SHA256SUMS":
			serveBytes(writer, []byte(sha256Hex(listed)+"  terraria-panel\n"))
		case "terraria-panel":
			serveBytes(writer, binary)
		default:
			http.Error(writer, "not found", http.StatusNotFound)
		}
	}
}

// onLocalhost is server's URL with the host name localhost instead of
// 127.0.0.1: a source on another host than the test servers that use 127.0.0.1.
func onLocalhost(t *testing.T, server *selfUpgradeServer) string {
	t.Helper()
	if !strings.HasPrefix(server.URL, "http://127.0.0.1:") {
		t.Skipf("test server listens on %s, not on 127.0.0.1", server.URL)
	}
	return strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
}

// proxyReleaseScenario is the default configuration after api.github.com
// failed: the release JSON came through a proxy whose host is also a download
// mirror (cors.isteed.cc and gh.noki.icu are both), there is another mirror,
// and github stands in for github.com. Sources run proxy, mirror, GitHub.
type proxyReleaseScenario struct {
	proxy, mirror, github *selfUpgradeServer
	releaseSource         string
}

func newProxyReleaseScenario(t *testing.T, proxy, mirror, github func(http.ResponseWriter, string)) *proxyReleaseScenario {
	t.Helper()
	scenario := &proxyReleaseScenario{proxy: assetServer(t, proxy), mirror: assetServer(t, mirror), github: assetServer(t, github)}
	// The release JSON came through the API path of the proxy, the downloads go to its mirror path.
	scenario.releaseSource = scenario.proxy.URL + "/api-proxy/"
	usePanelUpgradeSources(t, scenario.proxy.URL+"/", onLocalhost(t, scenario.mirror)+"/", scenario.github.URL+"/")
	return scenario
}

func forgedPanelBinary() []byte {
	forged := newPanelReleaseBinary()
	copy(forged[len(forged)-8:], "forged!!")
	return forged
}

// A proxy that answers for api.github.com can announce a tag of its own and
// serve a binary together with a SHA256SUMS that lists it. With GitHub and
// every other mirror unable to confirm that SHA256SUMS, nothing is installed:
// the proxy's own SHA256SUMS is never even requested.
func TestInstallVerifiedPanelReleaseRefusesWhenOnlyTheReleaseJSONProxyVouchesForTheBinary(t *testing.T) {
	forged := forgedPanelBinary()
	tests := []struct {
		name string
		// configuredMirror is an extra mirror path on the proxy's host, in front of all sources.
		configuredMirror string
	}{
		{name: "proxy is a default mirror"},
		{name: "proxy is also the configured mirror under another path", configuredMirror: "/configured-mirror/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scenario := newProxyReleaseScenario(t, serveRelease(forged, forged), nil, nil)
			if tt.configuredMirror != "" {
				usePanelUpgradeSources(t, scenario.proxy.URL+tt.configuredMirror, scenario.proxy.URL+"/", onLocalhost(t, scenario.mirror)+"/", scenario.github.URL+"/")
			}
			execPath := writeCurrentPanelBinary(t)

			_, err := installVerifiedPanelRelease(selfUpgradeTestConfig(), panelTestRelease(true), scenario.releaseSource, execPath)
			if err == nil {
				t.Fatal("installed a binary that only the proxy which served the release JSON vouched for")
			}
			for _, want := range []string{"均未取得有效的 SHA256SUMS", "已拒绝安装未经校验的二进制", "不使用提供版本信息的代理 " + scenario.releaseSource} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
				}
			}
			if got := scenario.proxy.requestLog(); len(got) != 0 {
				t.Fatalf("the proxy that served the release JSON was asked for %q", got)
			}
			if got := scenario.github.requested("/SHA256SUMS"); got != 1 {
				t.Fatalf("GitHub was asked for SHA256SUMS %d times, want once", got)
			}
			if got := scenario.mirror.requested("/SHA256SUMS"); got != 1 {
				t.Fatalf("the other mirror was asked for SHA256SUMS %d times, want once", got)
			}
			assertCurrentPanelBinaryUntouched(t, execPath)
		})
	}
}

// With SHA256SUMS from GitHub itself, the binary may come from any source,
// the proxy that served the release JSON included, but only if it matches.
func TestInstallVerifiedPanelReleaseChecksTheProxysBinaryAgainstGitHub(t *testing.T) {
	genuine := newPanelReleaseBinary()
	forged := forgedPanelBinary()
	tests := []struct {
		name          string
		proxyBinary   []byte
		mirrorBinary  []byte
		wantInstalled []byte
		wantProxy     []string
		wantMirror    []string
	}{
		{
			name:          "forged binary from the proxy, genuine one from another mirror",
			proxyBinary:   forged,
			mirrorBinary:  genuine,
			wantInstalled: genuine,
			wantProxy:     []string{"/" + testReleaseAssets + "/terraria-panel"},
			wantMirror:    []string{"/" + testReleaseAssets + "/terraria-panel"},
		},
		{
			name:          "genuine binary relayed by the proxy",
			proxyBinary:   genuine,
			mirrorBinary:  genuine,
			wantInstalled: genuine,
			wantProxy:     []string{"/" + testReleaseAssets + "/terraria-panel"},
		},
		{
			name:        "forged binary and no other source",
			proxyBinary: forged,
			wantProxy:   []string{"/" + testReleaseAssets + "/terraria-panel"},
			wantMirror:  []string{"/" + testReleaseAssets + "/terraria-panel"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proxy := serveRelease(tt.proxyBinary, tt.proxyBinary) // a SHA256SUMS that lists its own binary
			mirror := func(writer http.ResponseWriter, asset string) {
				if asset == "terraria-panel" && tt.mirrorBinary != nil {
					serveBytes(writer, tt.mirrorBinary)
					return
				}
				http.Error(writer, "not found", http.StatusNotFound)
			}
			github := func(writer http.ResponseWriter, asset string) {
				if asset == "SHA256SUMS" {
					serveBytes(writer, []byte(sha256Hex(genuine)+"  terraria-panel\n"))
					return
				}
				http.Error(writer, "not found", http.StatusNotFound)
			}
			scenario := newProxyReleaseScenario(t, proxy, mirror, github)
			execPath := writeCurrentPanelBinary(t)

			verification, err := installVerifiedPanelRelease(selfUpgradeTestConfig(), panelTestRelease(true), scenario.releaseSource, execPath)
			if tt.wantInstalled == nil {
				if err == nil || !strings.Contains(err.Error(), "均未通过下载或 SHA-256 校验，已拒绝安装") {
					t.Fatalf("error = %v, want the forged binary refused", err)
				}
				assertCurrentPanelBinaryUntouched(t, execPath)
			} else {
				if err != nil {
					t.Fatalf("installVerifiedPanelRelease: %v", err)
				}
				assertPanelBinaryInstalled(t, execPath, tt.wantInstalled)
				if !verification.ChecksumsFromGitHub || !verification.fromGitHub() {
					t.Fatalf("verification = %+v, want SHA256SUMS from GitHub", verification)
				}
			}
			if got := scenario.proxy.requestLog(); !slices.Equal(got, tt.wantProxy) {
				t.Fatalf("proxy requests = %q, want %q (never its SHA256SUMS)", got, tt.wantProxy)
			}
			if got := scenario.mirror.requestLog(); !slices.Equal(got, tt.wantMirror) {
				t.Fatalf("mirror requests = %q, want %q", got, tt.wantMirror)
			}
			if got := scenario.github.requested("/SHA256SUMS"); got != 1 {
				t.Fatalf("GitHub was asked for SHA256SUMS %d times, want once", got)
			}
		})
	}
}

// prefixServer serves each source, the first path segment, with its handler
// for the asset (the last path segment); a source without one is unreachable
// (unreachableSource).
func prefixServer(t *testing.T, sources map[string]func(http.ResponseWriter, string)) *selfUpgradeServer {
	t.Helper()
	return newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		path := strings.TrimPrefix(request.URL.Path, "/")
		source, _, _ := strings.Cut(path, "/")
		handle := sources[source]
		if handle == nil {
			unreachableSource(writer)
			return
		}
		handle(writer, path[strings.LastIndex(path, "/")+1:])
	})
}

// serveAsset serves body for asset and answers 404 for anything else.
func serveAsset(asset string, body []byte) func(http.ResponseWriter, string) {
	return func(writer http.ResponseWriter, requested string) {
		if requested != asset {
			http.Error(writer, "not found", http.StatusNotFound)
			return
		}
		serveBytes(writer, body)
	}
}

func sumsListing(binary []byte) []byte {
	return []byte(sha256Hex(binary) + "  terraria-panel\n")
}

// With GitHub unreachable and the release JSON from a proxy, the first mirror
// that is asked for SHA256SUMS serves a well-formed one that lists a wrong
// checksum. That mirror alone must not block the upgrade: the next mirror's
// SHA256SUMS is checked, still never the proxy's, and the genuine binary the
// proxy relays is installed. Only the source whose binary matched the new
// SHA256SUMS is downloaded from again.
func TestInstallVerifiedPanelReleaseChecksTheNextMirrorsSHA256SUMSWhenOneMatchesNoBinary(t *testing.T) {
	genuine := newPanelReleaseBinary()
	proxy := assetServer(t, func(writer http.ResponseWriter, asset string) {
		if asset == "terraria-panel" {
			serveBytes(writer, genuine)
			return
		}
		serveBytes(writer, sumsListing(forgedPanelBinary()))
	})
	server := prefixServer(t, map[string]func(http.ResponseWriter, string){
		"bad":  serveAsset("SHA256SUMS", sumsListing([]byte("another build"))),
		"good": serveAsset("SHA256SUMS", sumsListing(genuine)),
	})
	proxyPrefix := onLocalhost(t, proxy) + "/"
	usePanelUpgradeSources(t, proxyPrefix, server.URL+"/bad/", server.URL+"/good/", server.URL+"/github/")
	execPath := writeCurrentPanelBinary(t)

	verification, err := installVerifiedPanelRelease(selfUpgradeTestConfig(), panelTestRelease(true), proxyPrefix+"api-proxy/", execPath)
	if err != nil {
		t.Fatalf("installVerifiedPanelRelease: %v", err)
	}

	assertPanelBinaryInstalled(t, execPath, genuine)
	assertDirEntries(t, filepath.Dir(execPath), "tr-panel", "tr-panel.bak")
	if verification.fromGitHub() || verification.ChecksumsSource != server.URL+"/good/" {
		t.Fatalf("verification = %+v, want the good mirror's copy of SHA256SUMS", verification)
	}
	const sums, panel = "/" + testReleaseAssets + "/SHA256SUMS", "/" + testReleaseAssets + "/terraria-panel"
	wantServer := []string{
		"/github" + sums, "/bad" + sums,
		// The binaries against the bad mirror's SHA256SUMS (the proxy's is on the other server).
		"/bad" + panel, "/good" + panel, "/github" + panel,
		"/good" + sums,
	}
	if got := server.requestLog(); !slices.Equal(got, wantServer) {
		t.Fatalf("requests = %q, want %q", got, wantServer)
	}
	// Once against each SHA256SUMS; never its SHA256SUMS.
	if got := proxy.requestLog(); !slices.Equal(got, []string{panel, panel}) {
		t.Fatalf("proxy requests = %q, want its binary twice and never its SHA256SUMS", got)
	}
}

// A SHA256SUMS that GitHub vouches for is final: from github.com itself, or
// one that matched the digest api.github.com lists. When no binary matches
// it, no other SHA256SUMS is asked for.
func TestInstallVerifiedPanelReleaseStopsAtASHA256SUMSGitHubVouchesFor(t *testing.T) {
	genuine := newPanelReleaseBinary()
	forged := forgedPanelBinary()
	t.Run("from github.com", func(t *testing.T) {
		server := prefixServer(t, map[string]func(http.ResponseWriter, string){
			"github": serveRelease(genuine, []byte("another build")),
			"mirror": serveRelease(genuine, genuine),
		})
		usePanelUpgradeSources(t, server.URL+"/mirror/", server.URL+"/github/")
		execPath := writeCurrentPanelBinary(t)

		err := installGitHubRelease(selfUpgradeTestConfig(), panelTestRelease(true), execPath)
		if err == nil || !strings.Contains(err.Error(), "均未通过下载或 SHA-256 校验，已拒绝安装") || strings.Contains(err.Error(), "已依次核对") {
			t.Fatalf("error = %v, want the binaries refused against GitHub's SHA256SUMS only", err)
		}
		if got := server.requested("/mirror/" + testReleaseAssets + "/SHA256SUMS"); got != 0 {
			t.Fatalf("the mirror was asked for SHA256SUMS %d times after GitHub's", got)
		}
		assertCurrentPanelBinaryUntouched(t, execPath)
	})
	t.Run("matching the GitHub API digest", func(t *testing.T) {
		server := prefixServer(t, map[string]func(http.ResponseWriter, string){
			"mirror1": serveRelease(forged, genuine),
			"mirror2": serveRelease(forged, genuine),
		})
		usePanelUpgradeSources(t, server.URL+"/mirror1/", server.URL+"/mirror2/", server.URL+"/github/")
		release := panelTestRelease(true)
		for i := range release.Assets {
			if release.Assets[i].Name == panelReleaseBinaryAsset {
				release.Assets[i].Digest = "sha256:" + sha256Hex(genuine)
			}
		}
		execPath := writeCurrentPanelBinary(t)

		err := installGitHubRelease(selfUpgradeTestConfig(), release, execPath)
		if err == nil || !strings.Contains(err.Error(), "均未通过下载或 SHA-256 校验，已拒绝安装") || strings.Contains(err.Error(), "已依次核对") {
			t.Fatalf("error = %v, want the forged binaries refused against one SHA256SUMS", err)
		}
		if got := server.requested("/mirror1/" + testReleaseAssets + "/terraria-panel"); got != 1 {
			t.Fatalf("the forged binary was downloaded %d times, want once", got)
		}
		if got := server.requested("/mirror2/" + testReleaseAssets + "/SHA256SUMS"); got != 0 {
			t.Fatalf("a second SHA256SUMS was asked for %d times after one matched the digest", got)
		}
		assertCurrentPanelBinaryUntouched(t, execPath)
	})
}

// When mirror after mirror serves a SHA256SUMS that no binary matches, every
// binary is still downloaded only once: a source whose binary is known to
// have another checksum, or that failed to deliver it, is not asked again,
// and a SHA256SUMS identical to one already checked is not checked again.
func TestInstallVerifiedPanelReleaseDownloadsEachBinaryOnceAcrossSHA256SUMSCandidates(t *testing.T) {
	genuine := newPanelReleaseBinary()
	tests := []struct {
		name       string
		secondSums []byte
		wantError  []string
	}{
		{name: "a different wrong SHA256SUMS", secondSums: sumsListing([]byte("yet another build")), wantError: []string{"已依次核对 2 份不同来源的 SHA256SUMS", "不再"}},
		{name: "the same wrong SHA256SUMS", secondSums: sumsListing([]byte("another build")), wantError: []string{"均未通过下载或 SHA-256 校验，已拒绝安装"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := prefixServer(t, map[string]func(http.ResponseWriter, string){
				"mirror1": serveRelease(genuine, []byte("another build")),
				"mirror2": func(writer http.ResponseWriter, asset string) {
					if asset == "SHA256SUMS" {
						serveBytes(writer, tt.secondSums)
						return
					}
					serveBytes(writer, genuine)
				},
			})
			usePanelUpgradeSources(t, server.URL+"/mirror1/", server.URL+"/mirror2/", server.URL+"/github/")
			execPath := writeCurrentPanelBinary(t)

			err := installGitHubRelease(selfUpgradeTestConfig(), panelTestRelease(true), execPath)
			if err == nil {
				t.Fatal("installed a binary that matches no SHA256SUMS")
			}
			for _, want := range tt.wantError {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
				}
			}
			const sums, panel = "/" + testReleaseAssets + "/SHA256SUMS", "/" + testReleaseAssets + "/terraria-panel"
			want := []string{
				"/github" + sums, "/mirror1" + sums,
				"/mirror1" + panel, "/mirror2" + panel, "/github" + panel,
				"/mirror2" + sums,
			}
			if got := server.requestLog(); !slices.Equal(got, want) {
				t.Fatalf("requests = %q, want %q", got, want)
			}
			assertCurrentPanelBinaryUntouched(t, execPath)
		})
	}
}

// A release JSON straight from api.github.com lists GitHub's own "sha256:"
// digest of each asset: the SHA256SUMS entry, and with it the binary, has to
// match it. A digest in a release JSON from a proxy proves nothing and is not used.
func TestInstallVerifiedPanelReleaseRequiresTheGitHubAPIDigest(t *testing.T) {
	binary := newPanelReleaseBinary()
	withDigest := func(digest string) *githubRelease {
		release := panelTestRelease(true)
		for i := range release.Assets {
			if release.Assets[i].Name == panelReleaseBinaryAsset {
				release.Assets[i].Digest = digest
			}
		}
		return release
	}
	tests := []struct {
		name          string
		digest        string
		releaseSource string
		githubDown    bool
		wantError     string
		wantRequests  int
		wantDigest    bool
		wantFromGH    bool
	}{
		{name: "matching digest", digest: "sha256:" + sha256Hex(binary), wantRequests: 2, wantDigest: true, wantFromGH: true},
		{name: "matching upper-case digest", digest: "SHA256:" + strings.ToUpper(sha256Hex(binary)), wantRequests: 2, wantDigest: true, wantFromGH: true},
		{name: "digest mismatch", digest: "sha256:" + sha256Hex([]byte("another build")), wantError: "与 GitHub API 列出的 digest", wantRequests: 1},
		{name: "malformed sha256 digest", digest: "sha256:not-hex", wantError: "不是有效的 SHA-256"},
		{name: "digest of another algorithm", digest: "sha512:" + strings.Repeat("ab", 64), wantRequests: 2, wantFromGH: true},
		{name: "no digest", wantRequests: 2, wantFromGH: true},
		{name: "mismatching digest in a proxy's release JSON", digest: "sha256:" + sha256Hex([]byte("another build")), releaseSource: "https://proxy.invalid/", wantRequests: 2, wantFromGH: true},
		{name: "matching digest, SHA256SUMS from a mirror", digest: "sha256:" + sha256Hex(binary), githubDown: true, wantRequests: 3, wantDigest: true, wantFromGH: true},
		{name: "mismatching digest, SHA256SUMS from a mirror", digest: "sha256:" + sha256Hex([]byte("another build")), githubDown: true, wantError: "与 GitHub API 列出的 digest", wantRequests: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
				switch {
				case tt.githubDown && strings.HasPrefix(request.URL.Path, "/github/"):
					http.Error(writer, "unavailable", http.StatusServiceUnavailable)
				case strings.HasSuffix(request.URL.Path, "/SHA256SUMS"):
					serveBytes(writer, []byte(sha256Hex(binary)+"  terraria-panel\n"))
				default:
					serveBytes(writer, binary)
				}
			})
			if tt.githubDown {
				usePanelUpgradeSources(t, server.URL+"/mirror/", server.URL+"/github/")
			} else {
				usePanelUpgradeSources(t, server.URL+"/github/")
			}
			execPath := writeCurrentPanelBinary(t)

			verification, err := installVerifiedPanelRelease(selfUpgradeTestConfig(), withDigest(tt.digest), tt.releaseSource, execPath)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantError)
				}
				if got := server.requested("/terraria-panel"); got != 0 {
					t.Fatalf("the binary was downloaded %d times although no SHA256SUMS matched the digest", got)
				}
				assertCurrentPanelBinaryUntouched(t, execPath)
			} else {
				if err != nil {
					t.Fatalf("installVerifiedPanelRelease: %v", err)
				}
				assertPanelBinaryInstalled(t, execPath, binary)
				if verification.DigestChecked != tt.wantDigest || verification.fromGitHub() != tt.wantFromGH {
					t.Fatalf("verification = %+v, want DigestChecked=%v fromGitHub=%v", verification, tt.wantDigest, tt.wantFromGH)
				}
				if tt.wantDigest && !strings.Contains(verification.summary(), "digest 一致") {
					t.Fatalf("summary = %q, want it to mention the digest", verification.summary())
				}
			}
			if got := len(server.requestLog()); got != tt.wantRequests {
				t.Fatalf("requests = %q, want %d", server.requestLog(), tt.wantRequests)
			}
		})
	}
}

// The upgrade succeeds with SHA256SUMS from a mirror when GitHub is
// unreachable, but the response says that this only checked a mirror's copy.
func TestSelfUpgradeSaysWhenOnlyAMirrorCopyOfSHA256SUMSWasChecked(t *testing.T) {
	genuine := newPanelReleaseBinary()
	scenario := newProxyReleaseScenario(t, serveRelease(forgedPanelBinary(), forgedPanelBinary()), serveRelease(genuine, genuine), nil)
	execPath := writeCurrentPanelBinary(t)
	seams := replaceSelfUpgradeSeams(t, panelTestRelease(true), nil, execPath)
	seams.releaseSource = scenario.releaseSource

	code, body := postSelfUpgrade(t)
	if code != http.StatusOK || body["upgraded"] != true {
		t.Fatalf("upgrade: %d %v, want 200 with upgraded=true", code, body)
	}
	select {
	case <-seams.restarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the service restart was not scheduled")
	}
	assertPanelBinaryInstalled(t, execPath, genuine)
	if body["verifiedByGitHub"] != false {
		t.Fatalf("verifiedByGitHub = %v, want false", body["verifiedByGitHub"])
	}
	mirror := onLocalhost(t, scenario.mirror) + "/"
	// The update dialog names the mirror in its own language from this field.
	if body["checksumsSource"] != mirror {
		t.Fatalf("checksumsSource = %v, want %s", body["checksumsSource"], mirror)
	}
	message, _ := body["message"].(string)
	verification, _ := body["verification"].(string)
	for _, text := range []string{message, verification} {
		for _, want := range []string{"镜像 " + mirror, "只能确认下载完整", "不能确认文件来自 GitHub 官方发布"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%q does not contain %q", text, want)
			}
		}
	}
	if !strings.Contains(message, "升级成功 1.0.0 -> 9.9.9") || !strings.Contains(message, "注意") {
		t.Fatalf("message = %q, want the upgrade and a warning", message)
	}
	if got := scenario.proxy.requested("/SHA256SUMS"); got != 0 {
		t.Fatalf("the proxy that served the release JSON was asked for SHA256SUMS %d times", got)
	}
}

// fetchChannelRelease reports which source served the release JSON: GitHub
// itself, or the proxy it fell back to.
func TestFetchChannelReleaseReportsTheSourceOfTheReleaseJSON(t *testing.T) {
	digest := "sha256:" + sha256Hex([]byte("panel"))
	releases := `[{"tag_name":"v9.9.9","draft":false,"prerelease":false,"assets":[{"name":"terraria-panel","browser_download_url":"` + testReleaseAssets + `/terraria-panel","digest":"` + digest + `"}]}]`
	serveReleases := func(writer http.ResponseWriter, request *http.Request) {
		if !strings.HasSuffix(request.URL.Path, "/https://api.github.com/repos/ShourGG/tr-panel-go/releases") || request.URL.Query().Get("per_page") != "20" {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(releases))
	}
	down := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "rate limited", http.StatusForbidden)
	})
	first := newSelfUpgradeServer(t, serveReleases)
	proxy := newSelfUpgradeServer(t, serveReleases)
	tests := []struct {
		name       string
		sources    []string
		wantSource string
	}{
		{name: "the first source answers", sources: []string{first.URL + "/", proxy.URL + "/"}, wantSource: first.URL + "/"},
		{name: "the first source fails", sources: []string{down.URL + "/", proxy.URL + "/"}, wantSource: proxy.URL + "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previous := githubReleaseAPISources
			githubReleaseAPISources = tt.sources
			t.Cleanup(func() { githubReleaseAPISources = previous })

			release, source, err := fetchChannelRelease(updateChannelStable)
			if err != nil {
				t.Fatalf("fetchChannelRelease: %v", err)
			}
			if source != tt.wantSource || release.TagName != "v9.9.9" {
				t.Fatalf("fetchChannelRelease = %s from %q, want v9.9.9 from %q", release.TagName, source, tt.wantSource)
			}
			if got := release.Assets[0].Digest; got != digest {
				t.Fatalf("asset digest = %q, want %q", got, digest)
			}
		})
	}
	if githubReleaseAPISources[0] != releaseSourceGitHubAPI {
		t.Fatalf("githubReleaseAPISources = %q, want api.github.com itself first", githubReleaseAPISources)
	}
}

// A proxy that served the release JSON announces a tag that github.com
// itself answers 404 (or 410) for: the release, or its SHA256SUMS, does not
// exist in this repository. That definite answer is final, unlike a failure
// to reach GitHub: no mirror is asked for a SHA256SUMS of the made-up tag, so
// a mirror that colludes with the proxy cannot vouch for its binary.
func TestInstallVerifiedPanelReleaseStopsWhenGitHubHasNoSHA256SUMSForTheTag(t *testing.T) {
	forged := forgedPanelBinary()
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			github := func(writer http.ResponseWriter, asset string) {
				http.Error(writer, http.StatusText(status), status)
			}
			// The other mirror colludes: it serves the forged binary and a
			// SHA256SUMS that lists it.
			scenario := newProxyReleaseScenario(t, serveRelease(forged, forged), serveRelease(forged, forged), github)
			execPath := writeCurrentPanelBinary(t)

			_, err := installVerifiedPanelRelease(selfUpgradeTestConfig(), panelTestRelease(true), scenario.releaseSource, execPath)
			if err == nil || !strings.Contains(err.Error(), "GitHub 上没有版本 v9.9.9 的 SHA256SUMS") {
				t.Fatalf("error = %v, want the made-up tag refused on GitHub's answer", err)
			}
			for name, server := range map[string]*selfUpgradeServer{"proxy": scenario.proxy, "mirror": scenario.mirror} {
				if got := server.requestLog(); len(got) != 0 {
					t.Fatalf("the %s was asked for %q after GitHub said the tag has no SHA256SUMS", name, got)
				}
			}
			if got := scenario.github.requestLog(); !slices.Equal(got, []string{"/" + testReleaseAssets + "/SHA256SUMS"}) {
				t.Fatalf("GitHub requests = %q, want its SHA256SUMS once", got)
			}
			assertCurrentPanelBinaryUntouched(t, execPath)
		})
	}
	// A server error is no such answer: the mirrors are still asked.
	t.Run("503", func(t *testing.T) {
		genuine := newPanelReleaseBinary()
		scenario := newProxyReleaseScenario(t, serveRelease(forged, forged), serveRelease(genuine, genuine), nil)
		execPath := writeCurrentPanelBinary(t)
		if _, err := installVerifiedPanelRelease(selfUpgradeTestConfig(), panelTestRelease(true), scenario.releaseSource, execPath); err != nil {
			t.Fatalf("installVerifiedPanelRelease: %v", err)
		}
		assertPanelBinaryInstalled(t, execPath, genuine)
	})
}

// The verified binary is flushed to disk before it replaces the running one,
// and the program directory after both renames: the first rename moves the
// running binary away, so ext4 would not flush the new one on the second. A
// binary that cannot be flushed is not installed.
func TestInstallVerifiedPanelReleaseSyncsTheNewBinaryBeforeTheSwap(t *testing.T) {
	binary := newPanelReleaseBinary()
	server := newVerifyingReleaseServer(t)
	servePanelReleaseFrom(t, server)
	var calls []string
	previousFile, previousDir := syncPanelUpgradeFile, syncPanelUpgradeDirectory
	t.Cleanup(func() { syncPanelUpgradeFile, syncPanelUpgradeDirectory = previousFile, previousDir })
	execPath := writeCurrentPanelBinary(t)
	syncPanelUpgradeFile = func(path string) error {
		current, _ := os.ReadFile(execPath)
		synced, _ := os.ReadFile(path)
		if filepath.Dir(path) != filepath.Dir(execPath) || !bytes.Equal(current, oldPanelBinary) || len(synced) != len(binary) {
			t.Errorf("file sync of %s: the swap already ran or the file is not the download", path)
		}
		calls = append(calls, "file")
		return previousFile(path)
	}
	syncPanelUpgradeDirectory = func(dir string) error {
		installed, _ := os.ReadFile(execPath)
		if dir != filepath.Dir(execPath) || bytes.Equal(installed, oldPanelBinary) {
			t.Errorf("directory sync of %s before the swap", dir)
		}
		calls = append(calls, "dir")
		return previousDir(dir)
	}

	if err := installGitHubRelease(selfUpgradeTestConfig(), panelTestRelease(true), execPath); err != nil {
		t.Fatalf("installVerifiedPanelRelease: %v", err)
	}
	if !slices.Equal(calls, []string{"file", "dir"}) {
		t.Fatalf("sync calls = %q, want the binary, then the directory", calls)
	}

	execPath = writeCurrentPanelBinary(t)
	syncPanelUpgradeFile = func(string) error { return errors.New("input/output error") }
	err := installGitHubRelease(selfUpgradeTestConfig(), panelTestRelease(true), execPath)
	if err == nil || !strings.Contains(err.Error(), "写入新版本到磁盘失败") {
		t.Fatalf("error = %v, want the install refused", err)
	}
	assertCurrentPanelBinaryUntouched(t, execPath)
}
