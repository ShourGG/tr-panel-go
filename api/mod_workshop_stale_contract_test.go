package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// workshopStaleCachedWindow is a cached keyword window of three results.
const workshopStaleCachedWindow = `{"success":true,"data":{"total":3,"items":[` +
	`{"publishedfileid":"41","title":"Cached result one"},` +
	`{"publishedfileid":"42","title":"Cached result two"},` +
	`{"publishedfileid":"43","title":"Cached result three"}]}}`

func seedStaleWorkshopEntry(t *testing.T, key, data string, cachedAt time.Time) {
	t.Helper()
	workshopCacheMu.Lock()
	defer workshopCacheMu.Unlock()
	workshopCache[key] = &workshopCacheEntry{data: []byte(data), cachedAt: cachedAt}
}

// A 4xx answer other than 401/403 (key) and 429 (rate limit) means Steam
// refused the request itself. Like a key error it is not an outage: neither a
// retry nor cached results can fix it, and showing old results would hide it.
func TestSearchWorkshopNeverServesCacheForRejectedRequests(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusGone} {
		for _, tc := range []struct {
			name     string
			path     string
			cacheKey string
			cached   string
		}{
			{name: "browse", path: "/mods/workshop?page=1&pageSize=20", cacheKey: workshopSearchCacheKey("3", "", 1, 20), cached: workshopStaleCachedResult},
			{name: "search", path: "/mods/workshop?query=rejected-fixture&page=1&pageSize=20", cacheKey: workshopKeywordWindowCacheKey("12", "rejected-fixture"), cached: workshopStaleCachedWindow},
		} {
			t.Run(http.StatusText(status)+"/"+tc.name, func(t *testing.T) {
				t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
				router := newWorkshopSearchTestRouter(t)
				seedStaleWorkshopEntry(t, tc.cacheKey, tc.cached, time.Now().Add(-workshopCacheTTL-time.Minute))
				var attempts atomic.Int32
				useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
					attempts.Add(1)
					return workshopHTTPResponse(status, "rejected"), nil
				}))

				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))

				if response.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d, want 503 (body=%s)", response.Code, response.Body)
				}
				if got := attempts.Load(); got != 1 {
					t.Fatalf("upstream attempts = %d, want 1 (a rejected request is not retried)", got)
				}
				if got := response.Header().Get("X-Workshop-Cache"); got != "" {
					t.Fatalf("rejected request served cache %q: %s", got, response.Body)
				}
				if strings.Contains(response.Body.String(), "Cached result") {
					t.Fatalf("rejected request response contains cached results: %s", response.Body)
				}
				payload := decodeWorkshopKeyErrorPayload(t, response)
				if payload.Success || payload.Code != "STEAM_WORKSHOP_REQUEST_REJECTED" {
					t.Fatalf("payload = %+v, want success=false code=STEAM_WORKSHOP_REQUEST_REJECTED", payload)
				}
				if !strings.Contains(payload.Error, fmt.Sprintf("HTTP %d", status)) {
					t.Fatalf("error %q does not report Steam's HTTP status", payload.Error)
				}
			})
		}
	}
}

// A transient failure (rate limit, 5xx, timeout) may fall back to a cached
// keyword window; the page is cut from it like a live one and is flagged.
func TestSearchWorkshopFlagsStaleKeywordPage(t *testing.T) {
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchTestRouter(t)
	cachedAt := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	seedStaleWorkshopEntry(t, workshopKeywordWindowCacheKey("12", "stale-fixture"), workshopStaleCachedWindow, cachedAt)
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
		return workshopHTTPResponse(http.StatusTooManyRequests, "slow down"), nil
	}))

	result, response := getWorkshopSearchPage(t, router, "query=stale-fixture&page=2&pageSize=2")
	if got := response.Header().Get("X-Workshop-Cache"); got != "stale" {
		t.Fatalf("X-Workshop-Cache = %q, want stale (body=%s)", got, response.Body)
	}
	if !result.Stale || result.CachedAt != cachedAt.Format(time.RFC3339) {
		t.Fatalf("stale=%t cachedAt=%q, want true and %q", result.Stale, result.CachedAt, cachedAt.Format(time.RFC3339))
	}
	if result.Total != 3 || strings.Join(result.IDs, ",") != "43" {
		t.Fatalf("stale page 2 = total %d items %v, want total 3 and [43]", result.Total, result.IDs)
	}
	if !strings.Contains(response.Body.String(), `"warning"`) {
		t.Fatalf("stale page has no warning: %s", response.Body)
	}
}

// Live results never carry the stale flag.
func TestSearchWorkshopLiveResultsAreNotFlaggedStale(t *testing.T) {
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchTestRouter(t)
	useWorkshopKeywordSteam(t, "gamma", 5)
	for _, rawQuery := range []string{"query=gamma&page=1&pageSize=10", "query=gamma&page=1&pageSize=10"} {
		result, response := getWorkshopSearchPage(t, router, rawQuery)
		if result.Stale || result.CachedAt != "" || strings.Contains(response.Body.String(), `"stale"`) {
			t.Fatalf("live result flagged stale (cache %q): %s", response.Header().Get("X-Workshop-Cache"), response.Body)
		}
	}
}
