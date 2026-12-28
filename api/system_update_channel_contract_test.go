package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCompareReleasePriorityUsesSemanticVersionOrder(t *testing.T) {
	// Publish times run against the version order, so only the version can decide.
	tests := []struct {
		name  string
		newer githubRelease
		older githubRelease
	}{
		{
			name:  "stable after its own dev builds",
			newer: githubRelease{TagName: "v1.5.6", PublishedAt: "2026-01-01T00:00:00Z"},
			older: githubRelease{TagName: "v1.5.6-dev.3", Prerelease: true, PublishedAt: "2026-02-01T00:00:00Z"},
		},
		{
			name:  "dev build of a newer patch after an older dev build",
			newer: githubRelease{TagName: "v1.5.6-dev.3", Prerelease: true, PublishedAt: "2026-01-01T00:00:00Z"},
			older: githubRelease{TagName: "v1.5.3-dev.3", Prerelease: true, PublishedAt: "2026-02-01T00:00:00Z"},
		},
		{
			name:  "stable after an older dev build",
			newer: githubRelease{TagName: "v1.5.6", PublishedAt: "2026-01-01T00:00:00Z"},
			older: githubRelease{TagName: "v1.5.3-dev.3", Prerelease: true, PublishedAt: "2026-02-01T00:00:00Z"},
		},
		{
			name:  "dev numbers compare numerically",
			newer: githubRelease{TagName: "v1.5.7-dev.10", Prerelease: true, PublishedAt: "2026-01-01T00:00:00Z"},
			older: githubRelease{TagName: "v1.5.7-dev.9", Prerelease: true, PublishedAt: "2026-02-01T00:00:00Z"},
		},
		{
			name:  "dev build of the next minor after a stable patch",
			newer: githubRelease{TagName: "v1.6.0-dev.1", Prerelease: true, PublishedAt: "2026-01-01T00:00:00Z"},
			older: githubRelease{TagName: "v1.5.10", PublishedAt: "2026-02-01T00:00:00Z"},
		},
		{
			name:  "a version tag beats an unparseable tag",
			newer: githubRelease{TagName: "v1.5.6", PublishedAt: "2026-01-01T00:00:00Z"},
			older: githubRelease{TagName: "nightly", Prerelease: true, PublishedAt: "2026-02-01T00:00:00Z"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := compareReleasePriority(tt.newer, tt.older); got <= 0 {
				t.Fatalf("compareReleasePriority(%s, %s) = %d, want > 0", tt.newer.TagName, tt.older.TagName, got)
			}
			if got := compareReleasePriority(tt.older, tt.newer); got >= 0 {
				t.Fatalf("compareReleasePriority(%s, %s) = %d, want < 0", tt.older.TagName, tt.newer.TagName, got)
			}
		})
	}
}

func TestCompareReleasePriorityUsesPublishTimeOnlyForEqualVersions(t *testing.T) {
	older := githubRelease{TagName: "v1.5.6", PublishedAt: "2026-01-01T00:00:00Z"}
	newer := githubRelease{TagName: "1.5.6", PublishedAt: "2026-01-02T00:00:00Z"}
	if got := compareReleasePriority(newer, older); got <= 0 {
		t.Fatalf("equal versions should fall back to the publish time, got %d", got)
	}
}

func TestSelectLatestChannelReleaseDevChannelReachesNewerStable(t *testing.T) {
	// The state that stranded dev machines: the newest prerelease is older than
	// the newest stable release.
	releases := []githubRelease{
		{TagName: "v1.6.0", Draft: true, PublishedAt: "2026-12-20T00:00:00Z"},
		{TagName: "v1.5.6", PublishedAt: "2026-12-10T00:00:00Z"},
		{TagName: "v1.5.5", PublishedAt: "2026-11-10T00:00:00Z"},
		{TagName: "v1.5.6-dev.3", Prerelease: true, PublishedAt: "2026-12-12T00:00:00Z"},
		{TagName: "v1.5.3-dev.3", Prerelease: true, PublishedAt: "2026-12-15T00:00:00Z"},
		{TagName: "v1.5.3-dev.2", Prerelease: true, PublishedAt: "2026-10-01T00:00:00Z"},
	}

	for _, channel := range []string{updateChannelDev, updateChannelStable} {
		selected := selectLatestChannelRelease(releases, channel)
		if selected == nil || selected.TagName != "v1.5.6" {
			t.Fatalf("%s channel selected %+v, want v1.5.6", channel, selected)
		}
	}
}

func TestSelectLatestChannelReleaseDevChannelPrefersNewerPrerelease(t *testing.T) {
	releases := []githubRelease{
		{TagName: "v1.5.6", PublishedAt: "2026-12-10T00:00:00Z"},
		{TagName: "v1.5.7-dev.2", Prerelease: true, PublishedAt: "2026-12-12T00:00:00Z"},
		{TagName: "v1.5.7-dev.10", Prerelease: true, PublishedAt: "2026-12-11T00:00:00Z"},
		{TagName: "v1.5.7-dev.11", Prerelease: true, Draft: true, PublishedAt: "2026-12-13T00:00:00Z"},
	}

	if selected := selectLatestChannelRelease(releases, updateChannelDev); selected == nil || selected.TagName != "v1.5.7-dev.10" {
		t.Fatalf("dev channel selected %+v, want v1.5.7-dev.10", selected)
	}
	if selected := selectLatestChannelRelease(releases, updateChannelStable); selected == nil || selected.TagName != "v1.5.6" {
		t.Fatalf("stable channel selected %+v, want v1.5.6", selected)
	}
}

func TestSelectLatestChannelReleaseStableChannelIgnoresPrereleases(t *testing.T) {
	releases := []githubRelease{
		{TagName: "v1.5.7-dev.1", Prerelease: true, PublishedAt: "2026-12-12T00:00:00Z"},
		{TagName: "v1.5.7", Prerelease: true, PublishedAt: "2026-12-13T00:00:00Z"},
	}
	if selected := selectLatestChannelRelease(releases, updateChannelStable); selected != nil {
		t.Fatalf("stable channel selected prerelease %s", selected.TagName)
	}
	if selected := selectLatestChannelRelease(releases, updateChannelDev); selected == nil || selected.TagName != "v1.5.7" {
		t.Fatalf("dev channel selected %+v, want v1.5.7", selected)
	}
}

// A proxy that serves the release JSON (fetchChannelRelease falls back to one
// when api.github.com fails) controls the "prerelease" flag: a stable machine
// must not be moved onto a prerelease that the JSON calls stable. Like tr.sh's
// version_is_prerelease, any tag with a "-" is a prerelease.
func TestSelectLatestChannelReleaseStableChannelIgnoresMislabelledPrereleaseTags(t *testing.T) {
	releases := []githubRelease{
		{TagName: "v1.5.7-dev.3", PublishedAt: "2026-12-12T00:00:00Z"},
		{TagName: "v1.5.7-rc1", PublishedAt: "2026-12-13T00:00:00Z"},
		{TagName: "v1.5.6", PublishedAt: "2026-12-10T00:00:00Z"},
	}
	if selected := selectLatestChannelRelease(releases, updateChannelStable); selected == nil || selected.TagName != "v1.5.6" {
		t.Fatalf("stable channel selected %+v, want v1.5.6", selected)
	}
	if selected := selectLatestChannelRelease(releases, updateChannelDev); selected == nil || selected.TagName != "v1.5.7-rc1" {
		t.Fatalf("dev channel selected %+v, want v1.5.7-rc1", selected)
	}
	if selected := selectLatestChannelRelease(releases[:2], updateChannelStable); selected != nil {
		t.Fatalf("stable channel selected prerelease tag %s", selected.TagName)
	}
}

func TestFetchChannelReleaseStableIgnoresAProxysMislabelledPrerelease(t *testing.T) {
	releases := `[{"tag_name":"v1.5.7-dev.3","draft":false,"prerelease":false},{"tag_name":"v1.5.6","draft":false,"prerelease":false}]`
	down := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "rate limited", http.StatusForbidden)
	})
	proxy := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(releases))
	})
	previous := githubReleaseAPISources
	githubReleaseAPISources = []string{down.URL + "/", proxy.URL + "/"}
	t.Cleanup(func() { githubReleaseAPISources = previous })

	release, source, err := fetchChannelRelease(updateChannelStable)
	if err != nil {
		t.Fatalf("fetchChannelRelease: %v", err)
	}
	if release.TagName != "v1.5.6" || source != proxy.URL+"/" {
		t.Fatalf("stable channel got %s from %q, want v1.5.6 from the proxy", release.TagName, source)
	}
}

// The update dialog links updateUrl. The release JSON may come from a proxy,
// so the link is always this repository's GitHub page of the tag, whatever
// html_url the JSON lists.
func TestGetUpdateInfoLinksTheGitHubReleasePageOfTheTag(t *testing.T) {
	tests := []struct {
		tag  string
		want string
	}{
		{tag: "v9.9.9", want: "https://github.com/ShourGG/tr-panel-go/releases/tag/v9.9.9"},
		{tag: "v9.9.9-dev.2", want: "https://github.com/ShourGG/tr-panel-go/releases/tag/v9.9.9-dev.2"},
		{tag: "v9.9.9/../../../../attacker", want: "https://github.com/ShourGG/tr-panel-go/releases"},
		{tag: "nightly", want: "https://github.com/ShourGG/tr-panel-go/releases"},
	}
	for _, tt := range tests {
		t.Run(tt.tag, func(t *testing.T) {
			if got := panelReleasePageURL(tt.tag); got != tt.want {
				t.Fatalf("panelReleasePageURL(%q) = %q, want %q", tt.tag, got, tt.want)
			}
		})
	}

	t.Setenv("UPDATE_CHANNEL", "stable")
	for _, htmlURL := range []string{"javascript:alert(document.cookie)", "https://github.com.evil.example/ShourGG/tr-panel-go/releases/tag/v9.9.9"} {
		t.Run(htmlURL, func(t *testing.T) {
			releases := `[{"tag_name":"v9.9.9","draft":false,"prerelease":false,"html_url":` + strconv.Quote(htmlURL) + `}]`
			proxy := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(releases))
			})
			previous := githubReleaseAPISources
			githubReleaseAPISources = []string{proxy.URL + "/"}
			t.Cleanup(func() { githubReleaseAPISources = previous })

			gin.SetMode(gin.TestMode)
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/system/update-info", nil)
			GetUpdateInfo(ctx)
			var body struct {
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode %q: %v", recorder.Body.String(), err)
			}
			if got := body.Data["updateUrl"]; got != "https://github.com/ShourGG/tr-panel-go/releases/tag/v9.9.9" {
				t.Fatalf("updateUrl = %v, want the GitHub page of v9.9.9 (response %s)", got, recorder.Body.String())
			}
		})
	}
}

// getUpdateInfoFromProxy runs GetUpdateInfo against a release list served by
// a proxy (the only release JSON source) and returns the response data.
func getUpdateInfoFromProxy(t *testing.T, releases string) map[string]any {
	t.Helper()
	proxy := newSelfUpgradeServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(releases))
	})
	previous := githubReleaseAPISources
	githubReleaseAPISources = []string{proxy.URL + "/"}
	t.Cleanup(func() { githubReleaseAPISources = previous })

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/system/update-info", nil)
	GetUpdateInfo(ctx)
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	return body.Data
}

// The update dialog offers a manual upgrade command built from downloadUrl
// and checksumsUrl, exactly when the in-panel upgrade has failed, which it
// does when SelfUpgrade refuses a release whose assets are not this
// repository's assets of the announced tag. A proxy that served the release
// JSON must not get to point that command at another release, such as an
// older genuine one with its own genuine SHA256SUMS (a downgrade that passes
// sha256sum -c): the URLs pass the same check as SelfUpgrade's
// (panelReleaseAssetURLs) and are pinned to the announced tag, or are empty.
func TestGetUpdateInfoOnlyReturnsTheAssetURLsOfTheAnnouncedTag(t *testing.T) {
	t.Setenv("UPDATE_CHANNEL", "stable")
	release := func(tag, binaryURL, sumsURL string) string {
		assets := `{"name":"terraria-panel","browser_download_url":` + strconv.Quote(binaryURL) + `}`
		if sumsURL != "" {
			assets += `,{"name":"SHA256SUMS","browser_download_url":` + strconv.Quote(sumsURL) + `}`
		}
		return `[{"tag_name":` + strconv.Quote(tag) + `,"draft":false,"prerelease":false,"assets":[` + assets + `]}]`
	}
	const repo = "https://github.com/ShourGG/tr-panel-go/releases/download/"
	tests := []struct {
		name       string
		releases   string
		wantBinary string
		wantSums   string
	}{
		{
			name:       "the announced tag's own assets",
			releases:   release("v9.9.9", repo+"v9.9.9/terraria-panel", repo+"v9.9.9/SHA256SUMS"),
			wantBinary: repo + "v9.9.9/terraria-panel",
			wantSums:   repo + "v9.9.9/SHA256SUMS",
		},
		{
			name:     "an older release's assets under a newer tag",
			releases: release("v9.9.9", repo+"v1.5.3/terraria-panel", repo+"v1.5.3/SHA256SUMS"),
		},
		{
			name:     "assets on another host",
			releases: release("v9.9.9", "https://example.com/ShourGG/tr-panel-go/releases/download/v9.9.9/terraria-panel", repo+"v9.9.9/SHA256SUMS"),
		},
		{
			name:     "no SHA256SUMS",
			releases: release("v9.9.9", repo+"v9.9.9/terraria-panel", ""),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := getUpdateInfoFromProxy(t, tt.releases)
			if data["downloadUrl"] != tt.wantBinary || data["checksumsUrl"] != tt.wantSums {
				t.Fatalf("downloadUrl = %v, checksumsUrl = %v; want %q and %q", data["downloadUrl"], data["checksumsUrl"], tt.wantBinary, tt.wantSums)
			}
			// The dialog compares the URLs' tag with latestTag.
			if data["latestTag"] == "" {
				t.Fatalf("latestTag is empty: %v", data)
			}
		})
	}
}
