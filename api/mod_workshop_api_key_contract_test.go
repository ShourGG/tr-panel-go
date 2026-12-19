package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A fake key in Steam's documented 32-hex format; it is never a real secret.
const workshopFakeSteamAPIKey = "0123456789ABCDEF0123456789ABCDEF"

const workshopStaleCachedResult = `{"success":true,"data":{"total":1,"items":[{"publishedfileid":"42","title":"Cached result"}]}}`

func seedStaleWorkshopCache(t *testing.T, key string) {
	t.Helper()
	workshopCacheMu.Lock()
	defer workshopCacheMu.Unlock()
	workshopCache[key] = &workshopCacheEntry{
		data:     []byte(workshopStaleCachedResult),
		cachedAt: time.Now().Add(-workshopCacheTTL - time.Minute),
	}
}

func seedFreshWorkshopMemoryCache(t *testing.T, key string) {
	t.Helper()
	workshopCacheMu.Lock()
	defer workshopCacheMu.Unlock()
	workshopCache[key] = &workshopCacheEntry{data: []byte(workshopStaleCachedResult), cachedAt: time.Now()}
}

// The disk cache survives restarts and upgrades, so a fresh entry can exist
// before this process has ever searched.
func seedFreshWorkshopDiskCache(t *testing.T, key string) {
	t.Helper()
	setWorkshopDiskCache(key, []byte(workshopStaleCachedResult), time.Now())
	if _, ok := getWorkshopDiskCache(key); !ok {
		t.Fatalf("fresh disk cache fixture for %q was not stored", key)
	}
}

var workshopCacheSeeds = []struct {
	name string
	seed func(*testing.T, string)
}{
	{name: "stale cache", seed: seedStaleWorkshopCache},
	{name: "fresh memory cache", seed: seedFreshWorkshopMemoryCache},
	{name: "fresh disk cache", seed: seedFreshWorkshopDiskCache},
}

type workshopKeyErrorPayload struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Error   string `json:"error"`
}

var workshopAPIKeySearchCases = []struct {
	name     string
	path     string
	cacheKey string
}{
	{name: "browse", path: "/mods/workshop?page=1&pageSize=20", cacheKey: workshopSearchCacheKey("3", "", 1, 20)},
	// A keyword caches its candidate window, which serves every page.
	{name: "search", path: "/mods/workshop?query=missing-key-fixture&page=1&pageSize=20", cacheKey: workshopKeywordWindowCacheKey("12", "missing-key-fixture")},
}

func decodeWorkshopKeyErrorPayload(t *testing.T, response *httptest.ResponseRecorder) workshopKeyErrorPayload {
	t.Helper()
	var payload workshopKeyErrorPayload
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode key error response: %v (body=%s)", err, response.Body)
	}
	return payload
}

func TestSearchWorkshopReportsMissingSteamAPIKeyWithStableCode(t *testing.T) {
	for _, tc := range workshopAPIKeySearchCases {
		// Without a key the notice must not depend on whether this query happens
		// to be cached: neither cache left over from releases with a built-in key
		// nor results fetched before the key was removed may hide it.
		for _, cache := range workshopCacheSeeds {
			t.Run(tc.name+"/"+cache.name, func(t *testing.T) {
				// An existing (empty) variable also stops godotenv from loading a stray .env.
				t.Setenv("STEAM_API_KEY", "")
				router := newWorkshopSearchTestRouter(t)
				cache.seed(t, tc.cacheKey)
				useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
					t.Errorf("Steam must not be contacted without an API key")
					return workshopHTTPResponse(http.StatusOK, `{"response":{"total":0}}`), nil
				}))

				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))

				if response.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d, want 503 (body=%s)", response.Code, response.Body)
				}
				if got := response.Header().Get("X-Workshop-Cache"); got != "" {
					t.Fatalf("missing key served cache %q: %s", got, response.Body)
				}
				if strings.Contains(response.Body.String(), "Cached result") {
					t.Fatalf("missing key response contains cached results: %s", response.Body)
				}
				payload := decodeWorkshopKeyErrorPayload(t, response)
				if payload.Success || payload.Code != "STEAM_API_KEY_MISSING" {
					t.Fatalf("payload = %+v, want success=false code=STEAM_API_KEY_MISSING", payload)
				}
				if !strings.Contains(payload.Error, "STEAM_API_KEY") {
					t.Fatalf("error %q does not name STEAM_API_KEY", payload.Error)
				}
				// The key is optional: the message must say so and point to the
				// keyless install-by-Workshop-ID path instead of reading as an outage.
				for _, want := range []string{"你自己的", "可选", "按工坊 ID 安装"} {
					if !strings.Contains(payload.Error, want) {
						t.Fatalf("error %q does not contain %q", payload.Error, want)
					}
				}
				if strings.Contains(payload.Error, "不可用") {
					t.Fatalf("error %q still describes the optional search as unavailable", payload.Error)
				}
				// A first key is picked up by the next search (config.Load re-reads
				// .env); a restart is only the fallback, not a required step.
				for _, want := range []string{"下一次搜索时自动生效", "无需重启", "仍提示未配置，请重启面板"} {
					if !strings.Contains(payload.Error, want) {
						t.Fatalf("error %q does not contain %q", payload.Error, want)
					}
				}
				if strings.Contains(payload.Error, "设置后重启面板") {
					t.Fatalf("error %q still requires a restart after setting a first key", payload.Error)
				}
			})
		}
	}
}

// With a key configured the cache keeps working: a fresh entry is served
// without contacting Steam.
func TestSearchWorkshopServesFreshCacheWhenSteamAPIKeyConfigured(t *testing.T) {
	for _, tc := range workshopAPIKeySearchCases {
		for _, cache := range workshopCacheSeeds[1:] {
			t.Run(tc.name+"/"+cache.name, func(t *testing.T) {
				t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
				router := newWorkshopSearchTestRouter(t)
				cache.seed(t, tc.cacheKey)
				useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
					t.Errorf("a fresh cache hit must not contact Steam")
					return workshopHTTPResponse(http.StatusServiceUnavailable, "offline"), nil
				}))

				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))

				if response.Code != http.StatusOK || response.Header().Get("X-Workshop-Cache") != "hit" {
					t.Fatalf("status = %d cache = %q, want 200 hit (body=%s)", response.Code, response.Header().Get("X-Workshop-Cache"), response.Body)
				}
				if !strings.Contains(response.Body.String(), "Cached result") {
					t.Fatalf("cache hit did not return the cached results: %s", response.Body)
				}
			})
		}
	}
}

func TestSearchWorkshopReportsRejectedSteamAPIKeyWithStableCode(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		for _, tc := range workshopAPIKeySearchCases {
			t.Run(http.StatusText(status)+"/"+tc.name, func(t *testing.T) {
				t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
				router := newWorkshopSearchTestRouter(t)
				seedStaleWorkshopCache(t, tc.cacheKey)
				var attempts atomic.Int32
				useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
					attempts.Add(1)
					return workshopHTTPResponse(status, "Access is denied. Retrying will not help. Please verify your key= parameter."), nil
				}))

				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))

				if response.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d, want 503 (body=%s)", response.Code, response.Body)
				}
				if got := attempts.Load(); got != 1 {
					t.Fatalf("upstream attempts = %d, want 1 (a rejected key must not be retried)", got)
				}
				if got := response.Header().Get("X-Workshop-Cache"); got != "" {
					t.Fatalf("rejected key served cache %q: %s", got, response.Body)
				}
				body := response.Body.String()
				if strings.Contains(body, "Cached result") {
					t.Fatalf("rejected key response contains stale cache: %s", body)
				}
				if strings.Contains(body, workshopFakeSteamAPIKey) || strings.Contains(body, "key=") {
					t.Fatalf("rejected key response leaks the key or request URL: %s", body)
				}
				payload := decodeWorkshopKeyErrorPayload(t, response)
				if payload.Success || payload.Code != "STEAM_API_KEY_INVALID" {
					t.Fatalf("payload = %+v, want success=false code=STEAM_API_KEY_INVALID", payload)
				}
			})
		}
	}
}

func TestFetchSteamWorkshopQueryClassifiesOnlyAuthFailuresAsKeyErrors(t *testing.T) {
	t.Run("missing key", func(t *testing.T) {
		t.Setenv("STEAM_API_KEY", "")
		useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
			t.Errorf("Steam must not be contacted without an API key")
			return workshopHTTPResponse(http.StatusOK, `{}`), nil
		}))
		_, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
		if !errors.Is(err, errSteamAPIKeyMissing) {
			t.Fatalf("error = %v, want errSteamAPIKeyMissing", err)
		}
		if code := steamWorkshopAPIKeyErrorCode(err); code != "STEAM_API_KEY_MISSING" {
			t.Fatalf("code = %q, want STEAM_API_KEY_MISSING", code)
		}
	})

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
			useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
				return workshopHTTPResponse(status, "Access is denied."), nil
			}))
			_, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
			if !errors.Is(err, errSteamAPIKeyInvalid) {
				t.Fatalf("error = %v, want errSteamAPIKeyInvalid", err)
			}
			if code := steamWorkshopAPIKeyErrorCode(err); code != "STEAM_API_KEY_INVALID" {
				t.Fatalf("code = %q, want STEAM_API_KEY_INVALID", code)
			}
		})
	}

	t.Run("other client errors keep the generic contract", func(t *testing.T) {
		t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
		var attempts atomic.Int32
		useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
			attempts.Add(1)
			return workshopHTTPResponse(http.StatusNotFound, "not found"), nil
		}))
		_, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
		if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
			t.Fatalf("error = %v, want generic HTTP 404 error", err)
		}
		if code := steamWorkshopAPIKeyErrorCode(err); code != "" {
			t.Fatalf("HTTP 404 classified as key error %q", code)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("HTTP 404 attempts = %d, want 1", got)
		}
	})
}
