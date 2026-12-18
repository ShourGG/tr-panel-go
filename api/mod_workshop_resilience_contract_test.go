package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"terraria-panel/config"

	"github.com/gin-gonic/gin"
)

type workshopRoundTripper func(*http.Request) (*http.Response, error)

func (f workshopRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func useWorkshopHTTPTestClient(t *testing.T, transport http.RoundTripper) {
	t.Helper()
	oldClient := steamWorkshopHTTPClient
	oldTTL := steamWorkshopRequestTTL
	oldRetryDelay := steamWorkshopRetryDelay
	steamWorkshopHTTPClient = &http.Client{Transport: transport}
	steamWorkshopRequestTTL = 100 * time.Millisecond
	steamWorkshopRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() {
		steamWorkshopHTTPClient = oldClient
		steamWorkshopRequestTTL = oldTTL
		steamWorkshopRetryDelay = oldRetryDelay
	})
}

func workshopHTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestFetchSteamWorkshopQueryRetriesRateLimitsAndServerErrors(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Setenv("STEAM_API_KEY", "test-key")
			var attempts atomic.Int32
			useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
				if request.Header.Get("User-Agent") != "Terraria-Panel/1.0" {
					t.Fatalf("missing Workshop User-Agent: %q", request.Header.Get("User-Agent"))
				}
				if attempts.Add(1) < 3 {
					return workshopHTTPResponse(status, "temporary failure"), nil
				}
				return workshopHTTPResponse(http.StatusOK, `{"response":{"total":1,"publishedfiledetails":[{"publishedfileid":"2619954303","title":"Recipe Browser"}]}}`), nil
			}))

			result, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
			if err != nil {
				t.Fatalf("fetch after temporary HTTP %d failures: %v", status, err)
			}
			if got := attempts.Load(); got != 3 {
				t.Fatalf("attempt count = %d, want 3", got)
			}
			if result.Response.Total != 1 || len(result.Response.PublishedFiles) != 1 {
				t.Fatalf("unexpected successful Workshop payload: %+v", result.Response)
			}
		})
	}
}

func TestFetchSteamWorkshopQueryBoundsTimeoutAndClassifiesIt(t *testing.T) {
	t.Setenv("STEAM_API_KEY", "test-key")
	var attempts atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
		attempts.Add(1)
		<-request.Context().Done()
		return nil, request.Context().Err()
	}))
	steamWorkshopRequestTTL = 10 * time.Millisecond

	startedAt := time.Now()
	_, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
	if err == nil || !strings.Contains(err.Error(), "请求超时") {
		t.Fatalf("expected classified timeout, got %v", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("timeout attempt count = %d, want 3", got)
	}
	if elapsed := time.Since(startedAt); elapsed > time.Second {
		t.Fatalf("timeout retries exceeded bounded test window: %s", elapsed)
	}
}

type workshopStalledResponseBody struct {
	ctx context.Context
}

func (body workshopStalledResponseBody) Read([]byte) (int, error) {
	<-body.ctx.Done()
	return 0, body.ctx.Err()
}

func (workshopStalledResponseBody) Close() error { return nil }

func TestFetchSteamWorkshopQueryClassifiesBodyTimeout(t *testing.T) {
	t.Setenv("STEAM_API_KEY", "test-key")
	var attempts atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
		attempts.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       workshopStalledResponseBody{ctx: request.Context()},
		}, nil
	}))
	steamWorkshopRequestTTL = 25 * time.Millisecond

	_, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
	if err == nil || !strings.Contains(err.Error(), "请求超时") {
		t.Fatalf("response-body timeout error = %v, want classified timeout", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts after response-body timeouts = %d, want 3", got)
	}
}

func TestFetchSteamWorkshopQueryRejectsInvalidJSONWithoutRetry(t *testing.T) {
	t.Setenv("STEAM_API_KEY", "test-key")
	var attempts atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
		attempts.Add(1)
		return workshopHTTPResponse(http.StatusOK, `{not-json`), nil
	}))

	_, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
	if err == nil || !strings.Contains(err.Error(), "数据格式无效") {
		t.Fatalf("expected invalid JSON error, got %v", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("invalid JSON must not retry, attempts = %d", got)
	}
}

func TestSearchWorkshopModsReturnsMarkedStaleCacheAfterNetworkFailure(t *testing.T) {
	t.Setenv("STEAM_API_KEY", "test-key")
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })

	workshopCacheMu.Lock()
	oldCache := workshopCache
	workshopCache = make(map[string]*workshopCacheEntry)
	workshopCacheMu.Unlock()
	t.Cleanup(func() {
		workshopCacheMu.Lock()
		workshopCache = oldCache
		workshopCacheMu.Unlock()
	})

	cacheKey := workshopSearchCacheKey("3", "", "1", "20")
	cachedPayload, err := json.Marshal(map[string]any{
		"success": true,
		"data": map[string]any{
			"total": 1,
			"items": []map[string]any{{"publishedfileid": "2619954303", "title": "Recipe Browser"}},
		},
	})
	if err != nil {
		t.Fatalf("marshal stale response fixture: %v", err)
	}
	workshopCacheMu.Lock()
	workshopCache[cacheKey] = &workshopCacheEntry{
		data:     cachedPayload,
		cachedAt: time.Now().Add(-workshopCacheTTL - time.Minute),
	}
	workshopCacheMu.Unlock()

	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
		return workshopHTTPResponse(http.StatusServiceUnavailable, "offline"), nil
	}))

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/mods/workshop", SearchWorkshopMods)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods/workshop?page=1&pageSize=20", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("stale fallback status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Header().Get("X-Workshop-Cache") != "stale" {
		t.Fatalf("expected stale cache header, got %q", response.Header().Get("X-Workshop-Cache"))
	}

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Stale    bool   `json:"stale"`
			Warning  string `json:"warning"`
			CachedAt string `json:"cachedAt"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode stale response: %v", err)
	}
	if !payload.Success || !payload.Data.Stale || payload.Data.Warning == "" || payload.Data.CachedAt == "" {
		t.Fatalf("stale fallback omitted user-visible metadata: %+v", payload)
	}
}

func TestSearchWorkshopStopsUpstreamWhenClientCancels(t *testing.T) {
	t.Setenv("STEAM_API_KEY", "test-key")
	router := newWorkshopSearchTestRouter(t)
	upstreamStarted := make(chan struct{})
	var attempts atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
		if attempts.Add(1) == 1 {
			close(upstreamStarted)
		}
		<-request.Context().Done()
		return nil, request.Context().Err()
	}))

	steamWorkshopRequestTTL = time.Second
	requestContext, cancelRequest := context.WithCancel(t.Context())
	defer cancelRequest()
	request := httptest.NewRequestWithContext(requestContext, http.MethodGet, "/mods/workshop?query=client-cancel-fixture", nil)
	response := httptest.NewRecorder()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		router.ServeHTTP(response, request)
	}()

	select {
	case <-upstreamStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream request did not start")
	}
	cancelRequest()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("search did not stop after client cancellation")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("upstream attempts after client disconnect = %d, want 1", got)
	}
	if response.Body.Len() != 0 {
		t.Fatalf("canceled search wrote a response: %s", response.Body)
	}
}

func TestSearchWorkshopSharesRequestDeadlineAcrossPages(t *testing.T) {
	for _, withStaleCache := range []bool{false, true} {
		name := "cold search returns 503"
		if withStaleCache {
			name = "matching stale cache is returned"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("STEAM_API_KEY", "test-key")
			router := newWorkshopSearchTestRouter(t)
			const cachedResponse = `{"success":true,"data":{"total":1,"items":[{"publishedfileid":"42","title":"Cached result"}]}}`
			workshopCacheMu.Lock()
			// A stale response for another keyword must never be reused.
			workshopCache[workshopSearchCacheKey("12", "other-query", "2", "20")] = &workshopCacheEntry{
				data: []byte(cachedResponse), cachedAt: time.Now().Add(-workshopCacheTTL - time.Minute),
			}
			if withStaleCache {
				workshopCache[workshopSearchCacheKey("12", "deadline-fixture", "2", "20")] = &workshopCacheEntry{
					data: []byte(cachedResponse), cachedAt: time.Now().Add(-workshopCacheTTL - time.Minute),
				}
			}
			workshopCacheMu.Unlock()

			var pages []string
			var deadlines []time.Time
			useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
				page := request.URL.Query().Get("page")
				pages = append(pages, page)
				deadline, _ := request.Context().Deadline()
				deadlines = append(deadlines, deadline)
				if page == "1" {
					item := `{"publishedfileid":"100","title":"Partial result"}`
					items := strings.TrimSuffix(strings.Repeat(item+",", 100), ",")
					return workshopHTTPResponse(http.StatusOK, `{"response":{"total":200,"publishedfiledetails":[`+items+`]}}`), nil
				}
				<-request.Context().Done()
				return nil, request.Context().Err()
			}))
			// Leave room for a full upstream attempt to outlast the request deadline.
			steamWorkshopRequestTTL = time.Second
			deadline := time.Now().Add(400 * time.Millisecond)
			requestContext, cancelRequest := context.WithDeadline(t.Context(), deadline)
			defer cancelRequest()
			request := httptest.NewRequestWithContext(requestContext, http.MethodGet, "/mods/workshop?query=deadline-fixture&page=2&pageSize=20", nil)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			if strings.Join(pages, ",") != "1,2" {
				t.Fatalf("called upstream pages %v, want [1 2] within one request deadline", pages)
			}
			for _, upstreamDeadline := range deadlines {
				if !upstreamDeadline.Equal(deadline) {
					t.Fatalf("upstream deadline = %v, want shared caller deadline %v", upstreamDeadline, deadline)
				}
			}
			if withStaleCache {
				if response.Code != http.StatusOK || response.Header().Get("X-Workshop-Cache") != "stale" || !strings.Contains(response.Body.String(), "Cached result") {
					t.Fatalf("expected marked stale response, got code=%d headers=%v body=%s", response.Code, response.Header(), response.Body)
				}
			} else if response.Code != http.StatusServiceUnavailable || response.Header().Get("X-Workshop-Cache") != "" || !strings.Contains(response.Body.String(), "请求超时") {
				t.Fatalf("expected a classified cold search timeout, got code=%d headers=%v body=%s", response.Code, response.Header(), response.Body)
			}
			if strings.Contains(response.Body.String(), "Partial result") {
				t.Fatalf("search response contains incomplete upstream results: %s", response.Body)
			}
		})
	}
}

func TestSearchWorkshopTotalBudgetInterruptsRetryBackoff(t *testing.T) {
	t.Setenv("STEAM_API_KEY", "test-key")
	router := newWorkshopSearchTestRouter(t)
	var attempts atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
		attempts.Add(1)
		return workshopHTTPResponse(http.StatusServiceUnavailable, "temporarily unavailable"), nil
	}))
	previousBudget := steamWorkshopSearchTTL
	steamWorkshopSearchTTL = 250 * time.Millisecond
	t.Cleanup(func() { steamWorkshopSearchTTL = previousBudget })
	steamWorkshopRetryDelay = func(int) time.Duration { return 2 * time.Second }

	response := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mods/workshop?query=backoff-fixture", nil)
	startedAt := time.Now()
	router.ServeHTTP(response, request)
	if elapsed := time.Since(startedAt); elapsed > time.Second {
		t.Fatalf("total search deadline did not interrupt retry delay, elapsed %s", elapsed)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("upstream attempts after exhausted search budget = %d, want 1", got)
	}
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "请求超时") {
		t.Fatalf("expected a classified search timeout, got code=%d body=%s", response.Code, response.Body)
	}
}

func newWorkshopSearchTestRouter(t *testing.T) *gin.Engine {
	t.Helper()
	previousDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = previousDir })

	workshopCacheMu.Lock()
	previousCache := workshopCache
	workshopCache = make(map[string]*workshopCacheEntry)
	workshopCacheMu.Unlock()
	t.Cleanup(func() {
		workshopCacheMu.Lock()
		workshopCache = previousCache
		workshopCacheMu.Unlock()
	})

	router := gin.New()
	router.GET("/mods/workshop", SearchWorkshopMods)
	return router
}
