package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A v1.5.4 search result: its unversioned "queryType|query|page|pageSize"
// key and the old classification, which marked Building/Equipment/QoL mods
// as client-only.
const workshopV154CachedResult = `{"success":true,"data":{"total":1,"items":[{"publishedfileid":"1000002","title":"Builder Tools","mod_type":"client","mod_type_display":"仅客户端"}]}}`

const workshopV154BrowseKey = "3||1|10"

func seedV154WorkshopCache(t *testing.T, cachedAt time.Time) {
	t.Helper()
	workshopCacheMu.Lock()
	workshopCache[workshopV154BrowseKey] = &workshopCacheEntry{data: []byte(workshopV154CachedResult), cachedAt: cachedAt}
	workshopCacheMu.Unlock()
	// The disk cache survives the upgrade; write it in the v1.5.4 format.
	setWorkshopDiskCache(workshopV154BrowseKey, []byte(workshopV154CachedResult), cachedAt)
	if _, _, ok := getWorkshopStaleCache(workshopV154BrowseKey); !ok {
		t.Fatal("v1.5.4 cache fixture was not stored")
	}
}

func TestWorkshopSearchIgnoresResultsCachedByV154(t *testing.T) {
	for _, key := range []string{workshopSearchCacheKey("3", "", 1, 10), workshopKeywordWindowCacheKey("12", "builder")} {
		if !strings.HasPrefix(key, workshopSearchCacheFormat+"|") {
			t.Fatalf("search cache key %q does not carry the cache format", key)
		}
	}

	t.Run("fresh v1.5.4 entry is not served", func(t *testing.T) {
		t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
		router := newWorkshopSearchTestRouter(t)
		seedV154WorkshopCache(t, time.Now())
		var steamCalls int
		useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
			steamCalls++
			return workshopHTTPResponse(http.StatusOK, `{"response":{"total":1,"publishedfiledetails":[
				{"publishedfileid":"1000002","title":"Builder Tools","tags":[{"tag":"Building"}],"kvtags":[{"key":"modside","value":"Both"}]}
			]}}`), nil
		}))

		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods/workshop?page=1&pageSize=10", nil))
		if response.Code != http.StatusOK || response.Header().Get("X-Workshop-Cache") == "hit" || steamCalls == 0 {
			t.Fatalf("status=%d cache=%q steamCalls=%d, want a fresh Steam query; body=%s",
				response.Code, response.Header().Get("X-Workshop-Cache"), steamCalls, response.Body)
		}
		var payload struct {
			Data struct {
				Items []struct {
					ModType string `json:"mod_type"`
				} `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || len(payload.Data.Items) != 1 || payload.Data.Items[0].ModType != "both" {
			t.Fatalf("search returned %s (err=%v), want the reclassified mod_type both", response.Body, err)
		}
	})

	t.Run("old entry is not a stale fallback", func(t *testing.T) {
		t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
		router := newWorkshopSearchTestRouter(t)
		seedV154WorkshopCache(t, time.Now().Add(-workshopCacheTTL-time.Minute))
		useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
			return workshopHTTPResponse(http.StatusServiceUnavailable, "offline"), nil
		}))

		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods/workshop?page=1&pageSize=10", nil))
		if response.Header().Get("X-Workshop-Cache") == "stale" || strings.Contains(response.Body.String(), `"mod_type":"client"`) {
			t.Fatalf("Steam outage served the v1.5.4 result: status=%d cache=%q body=%s",
				response.Code, response.Header().Get("X-Workshop-Cache"), response.Body)
		}
		if response.Code == http.StatusOK {
			t.Fatalf("Steam outage without a current-format cache returned 200: %s", response.Body)
		}
	})
}
