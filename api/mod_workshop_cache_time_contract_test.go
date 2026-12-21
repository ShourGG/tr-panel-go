package api

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"
)

// writeWorkshopDiskCacheFixture leaves a cache file as an earlier panel
// process wrote it.
func writeWorkshopDiskCacheFixture(t *testing.T, key, data string, cachedAt time.Time) {
	t.Helper()
	if err := os.MkdirAll(workshopCacheDir(), 0755); err != nil {
		t.Fatalf("create cache directory: %v", err)
	}
	payload, err := json.Marshal(workshopDiskCacheEntry{CachedAt: cachedAt, Data: json.RawMessage(data)})
	if err != nil {
		t.Fatalf("marshal cache fixture: %v", err)
	}
	if err := os.WriteFile(workshopCacheFilePath(key), payload, 0600); err != nil {
		t.Fatalf("write cache fixture: %v", err)
	}
}

func setWorkshopCacheTTLForTest(t *testing.T, ttl time.Duration) {
	t.Helper()
	previous := workshopCacheTTL
	workshopCacheTTL = ttl
	t.Cleanup(func() { workshopCacheTTL = previous })
}

func TestWorkshopDiskCacheKeepsOriginalCachedAtWhenLoaded(t *testing.T) {
	newWorkshopSearchTestRouter(t) // empty memory cache, as after a panel restart
	key := workshopSearchCacheKey("3", "", 1, 10)
	cachedAt := time.Now().Add(-20 * time.Minute)
	writeWorkshopDiskCacheFixture(t, key, workshopStaleCachedResult, cachedAt)

	if _, ok := getWorkshopCache(key); !ok {
		t.Fatal("a 20-minute-old disk entry is still fresh and must be served")
	}
	workshopCacheMu.RLock()
	entry := workshopCache[key]
	workshopCacheMu.RUnlock()
	if entry == nil || !entry.cachedAt.Equal(cachedAt) {
		t.Fatalf("memory entry cachedAt = %v, want the disk entry's %v", entry, cachedAt)
	}
	if _, staleAt, ok := getWorkshopStaleCache(key); !ok || !staleAt.Equal(cachedAt) {
		t.Fatalf("stale cachedAt = %v (ok=%t), want %v", staleAt, ok, cachedAt)
	}
}

func TestWorkshopCacheWritesTheSameCachedAtToMemoryAndDisk(t *testing.T) {
	newWorkshopSearchTestRouter(t)
	key := workshopSearchCacheKey("3", "", 1, 10)
	setWorkshopCache(key, []byte(workshopStaleCachedResult))

	workshopCacheMu.RLock()
	memoryAt := workshopCache[key].cachedAt
	workshopCacheMu.RUnlock()
	diskEntry, ok := readWorkshopDiskCacheEntry(key)
	if !ok || !diskEntry.CachedAt.Equal(memoryAt) {
		t.Fatalf("disk cachedAt = %v (ok=%t), want the memory entry's %v", diskEntry.CachedAt, ok, memoryAt)
	}
}

// After a restart the cache must age from when Steam answered, not from when
// the entry was read back from disk: a 20-minute-old result is no longer
// fresh under a 10-minute TTL, and the stale fallback reports its real age.
func TestSearchWorkshopAgesDiskCacheFromItsOriginalCachedAt(t *testing.T) {
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchTestRouter(t)
	key := workshopSearchCacheKey("3", "", 1, 10)
	cachedAt := time.Now().Add(-20 * time.Minute).Truncate(time.Second)
	writeWorkshopDiskCacheFixture(t, key, workshopStaleCachedResult, cachedAt)
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
		return workshopHTTPResponse(http.StatusServiceUnavailable, "offline"), nil
	}))

	_, first := getWorkshopSearchPage(t, router, "page=1&pageSize=10")
	if got := first.Header().Get("X-Workshop-Cache"); got != "hit" {
		t.Fatalf("first search after restart: X-Workshop-Cache = %q, want hit", got)
	}

	setWorkshopCacheTTLForTest(t, 10*time.Minute)
	result, second := getWorkshopSearchPage(t, router, "page=1&pageSize=10")
	if got := second.Header().Get("X-Workshop-Cache"); got != "stale" {
		t.Fatalf("20-minute-old entry under a 10-minute TTL: X-Workshop-Cache = %q, want stale (body=%s)", got, second.Body)
	}
	if !result.Stale || result.CachedAt != cachedAt.Format(time.RFC3339) {
		t.Fatalf("stale=%t cachedAt=%q, want true and %q", result.Stale, result.CachedAt, cachedAt.Format(time.RFC3339))
	}
}
