package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
)

// newWorkshopSearchRecoveryRouter serves SearchWorkshopMods behind gin's
// Recovery, as the panel does, so a panic in the handler shows up as HTTP 500
// instead of aborting the test binary.
func newWorkshopSearchRecoveryRouter(t *testing.T) *gin.Engine {
	t.Helper()
	newWorkshopSearchTestRouter(t) // isolated data directory and memory cache
	router := gin.New()
	router.Use(gin.Recovery())
	router.GET("/mods/workshop", SearchWorkshopMods)
	return router
}

func TestSearchWorkshopRejectsOutOfRangePaging(t *testing.T) {
	for _, rawQuery := range []string{
		"page=0",
		"page=-1",
		"page=abc",
		"page=1.5",
		"page=10001",
		"page=999999999999",
		"page=99999999999999999999999",
		"pageSize=0",
		"pageSize=-20",
		"pageSize=101",
		"pageSize=ten",
		"pageSize=999999999999",
		"query=paging-fixture&page=0",
		"query=paging-fixture&pageSize=101",
		// (page-1)*pageSize wrapped around to a negative slice offset and
		// panicked: HTTP 500 instead of a clear 400.
		"query=paging-fixture&page=999999999999&pageSize=10000000",
		"query=paging-fixture&page=461168601842738792&pageSize=20",
	} {
		t.Run(rawQuery, func(t *testing.T) {
			t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
			router := newWorkshopSearchRecoveryRouter(t)
			useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
				t.Errorf("Steam must not be contacted for invalid paging %q", rawQuery)
				return workshopHTTPResponse(http.StatusOK, `{"response":{"total":0}}`), nil
			}))

			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods/workshop?"+rawQuery, nil))

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", response.Code, response.Body)
			}
			var payload workshopKeyErrorPayload
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode error response: %v (body=%s)", err, response.Body)
			}
			if payload.Success || payload.Code != "WORKSHOP_SEARCH_INVALID_PAGINATION" {
				t.Fatalf("payload = %+v, want success=false code=WORKSHOP_SEARCH_INVALID_PAGINATION", payload)
			}
			if !strings.Contains(payload.Error, "page") {
				t.Fatalf("error %q does not name the rejected parameter", payload.Error)
			}
		})
	}
}

func TestSearchWorkshopAcceptsPagingAtTheLimits(t *testing.T) {
	for _, tc := range []struct {
		rawQuery     string
		wantPage     string
		wantPageSize string
	}{
		{rawQuery: "", wantPage: "1", wantPageSize: "20"},
		{rawQuery: "page=&pageSize=", wantPage: "1", wantPageSize: "20"},
		{rawQuery: "page=%201%20&pageSize=%2010%20", wantPage: "1", wantPageSize: "10"},
		{rawQuery: "page=10000&pageSize=1", wantPage: "10000", wantPageSize: "1"},
		{rawQuery: "page=1&pageSize=100", wantPage: "1", wantPageSize: "100"},
	} {
		t.Run(tc.rawQuery, func(t *testing.T) {
			t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
			router := newWorkshopSearchRecoveryRouter(t)
			var calls atomic.Int32
			useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
				calls.Add(1)
				values := request.URL.Query()
				if values.Get("page") != tc.wantPage || values.Get("numperpage") != tc.wantPageSize {
					t.Errorf("Steam page=%q numperpage=%q, want %s/%s", values.Get("page"), values.Get("numperpage"), tc.wantPage, tc.wantPageSize)
				}
				return workshopHTTPResponse(http.StatusOK, `{"response":{"total":1,"publishedfiledetails":[{"publishedfileid":"2619954303","title":"Recipe Browser"}]}}`), nil
			}))

			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods/workshop?"+tc.rawQuery, nil))
			if response.Code != http.StatusOK || calls.Load() != 1 {
				t.Fatalf("status = %d, Steam calls = %d, want 200 after one call (body=%s)", response.Code, calls.Load(), response.Body)
			}
		})
	}
}

// Equivalent spellings of the same page share one cache entry.
func TestSearchWorkshopCachesPagesUnderNormalizedPaging(t *testing.T) {
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchRecoveryRouter(t)
	var calls atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return workshopHTTPResponse(http.StatusOK, `{"response":{"total":1,"publishedfiledetails":[{"publishedfileid":"2619954303","title":"Recipe Browser"}]}}`), nil
	}))

	for index, rawQuery := range []string{"page=01&pageSize=020", "page=1&pageSize=20", "", "page=+1&pageSize=%2020"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods/workshop?"+rawQuery, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("%q: status = %d (body=%s)", rawQuery, response.Code, response.Body)
		}
		wantCache := "hit"
		if index == 0 {
			wantCache = "miss"
		}
		if got := response.Header().Get("X-Workshop-Cache"); got != wantCache {
			t.Fatalf("%q: X-Workshop-Cache = %q, want %q", rawQuery, got, wantCache)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("Steam calls = %d, want 1 for one normalized page", got)
	}
}

// useWorkshopKeywordSteam serves a fake Steam text search for query with
// results 1..total (Workshop IDs 1000001...). Every result after the 50th has
// a title that ranks higher locally (a prefix match), so a candidate window
// that grows with the requested page reorders the pages before it.
func useWorkshopKeywordSteam(t *testing.T, query string, total int) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		values := request.URL.Query()
		if values.Get("search_text") != query || values.Get("query_type") != "12" {
			t.Errorf("unexpected Steam query %s", request.URL.RawQuery)
		}
		page, _ := strconv.Atoi(values.Get("page"))
		perPage, _ := strconv.Atoi(values.Get("numperpage"))
		files := []map[string]any{}
		for index := (page-1)*perPage + 1; index <= page*perPage && index <= total; index++ {
			title := fmt.Sprintf("Pack %d with %s", index, query)
			if index > 50 {
				title = fmt.Sprintf("%s %d", query, index)
			}
			files = append(files, map[string]any{
				"publishedfileid": strconv.Itoa(1000000 + index),
				"title":           title,
				"subscriptions":   total - index,
			})
		}
		body, err := json.Marshal(map[string]any{"response": map[string]any{"total": total, "publishedfiledetails": files}})
		if err != nil {
			t.Errorf("marshal Steam fixture: %v", err)
		}
		return workshopHTTPResponse(http.StatusOK, string(body)), nil
	}))
	return &calls
}

type workshopSearchPage struct {
	Total int      `json:"total"`
	IDs   []string `json:"-"`
	Items []struct {
		ID string `json:"publishedfileid"`
	} `json:"items"`
	Stale    bool   `json:"stale"`
	CachedAt string `json:"cachedAt"`
}

func getWorkshopSearchPage(t *testing.T, router *gin.Engine, rawQuery string) (workshopSearchPage, *httptest.ResponseRecorder) {
	t.Helper()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods/workshop?"+rawQuery, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("%s: status = %d (body=%s)", rawQuery, response.Code, response.Body)
	}
	var payload struct {
		Success bool               `json:"success"`
		Data    workshopSearchPage `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || !payload.Success {
		t.Fatalf("%s: decode search page: %v (body=%s)", rawQuery, err, response.Body)
	}
	for _, item := range payload.Data.Items {
		payload.Data.IDs = append(payload.Data.IDs, item.ID)
	}
	return payload.Data, response
}

func TestSearchWorkshopKeywordPagesDoNotDuplicateOrSkipResults(t *testing.T) {
	const query = "alpha"
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchRecoveryRouter(t)
	calls := useWorkshopKeywordSteam(t, query, 250)

	collect := func(pageSize int) []string {
		var ids []string
		for page := 1; ; page++ {
			result, _ := getWorkshopSearchPage(t, router, fmt.Sprintf("query=%s&page=%d&pageSize=%d", query, page, pageSize))
			if result.Total != workshopKeywordWindowSize {
				t.Fatalf("pageSize %d page %d: total = %d, want the fixed window %d", pageSize, page, result.Total, workshopKeywordWindowSize)
			}
			if len(result.IDs) == 0 {
				if (page-1)*pageSize < result.Total {
					t.Fatalf("pageSize %d page %d is empty before the end of the window", pageSize, page)
				}
				return ids
			}
			ids = append(ids, result.IDs...)
		}
	}

	byTen := collect(10)
	seen := map[string]bool{}
	for _, id := range byTen {
		if seen[id] {
			t.Fatalf("result %s appears on more than one page: %v", id, byTen)
		}
		seen[id] = true
	}
	if len(byTen) != workshopKeywordWindowSize {
		t.Fatalf("paged through %d results, want the %d of the window", len(byTen), workshopKeywordWindowSize)
	}
	for index := 1; index <= workshopKeywordWindowSize; index++ {
		if id := strconv.Itoa(1000000 + index); !seen[id] {
			t.Fatalf("Steam result %s was skipped", id)
		}
	}
	// The order of the window does not depend on how it is paged.
	for _, pageSize := range []int{20, 30} {
		if other := collect(pageSize); strings.Join(other, ",") != strings.Join(byTen, ",") {
			t.Fatalf("paging by %d gives another order than paging by 10:\n%v\n%v", pageSize, other, byTen)
		}
	}
	// The best local matches lead the window even though Steam ranked them lower.
	if byTen[0] != "1000051" {
		t.Fatalf("first result = %s, want the prefix match 1000051", byTen[0])
	}
	// One window per keyword: one Steam request, then every page comes from the cache.
	if got := calls.Load(); got != 1 {
		t.Fatalf("Steam calls = %d, want 1 for one cached candidate window", got)
	}
}

// A keyword's first page must not cost more Steam requests than a browse page:
// on a slow route a second request would double the wait and could push the
// search past its deadline. Steam's later pages are never needed, so even when
// they fail every page of the window is served.
func TestSearchWorkshopKeywordSearchCostsOneSteamRequest(t *testing.T) {
	const query = "calamity"
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchRecoveryRouter(t)
	var calls atomic.Int32
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		values := request.URL.Query()
		if values.Get("page") != "1" {
			return workshopHTTPResponse(http.StatusBadGateway, "bad gateway"), nil
		}
		perPage, _ := strconv.Atoi(values.Get("numperpage"))
		files := []map[string]any{}
		for index := 1; index <= perPage; index++ {
			files = append(files, map[string]any{
				"publishedfileid": strconv.Itoa(2000000 + index),
				"title":           fmt.Sprintf("%s addon %d", query, index),
			})
		}
		body, err := json.Marshal(map[string]any{"response": map[string]any{"total": 5000, "publishedfiledetails": files}})
		if err != nil {
			t.Errorf("marshal Steam fixture: %v", err)
		}
		return workshopHTTPResponse(http.StatusOK, string(body)), nil
	}))

	first, response := getWorkshopSearchPage(t, router, "query="+query+"&page=1&pageSize=10")
	if got := response.Header().Get("X-Workshop-Cache"); got != "miss" || calls.Load() != 1 {
		t.Fatalf("first page: X-Workshop-Cache = %q after %d Steam calls, want a live answer after 1", got, calls.Load())
	}
	if first.Total != workshopKeywordWindowSize || len(first.IDs) != 10 {
		t.Fatalf("first page: total %d with %d items, want %d with 10", first.Total, len(first.IDs), workshopKeywordWindowSize)
	}
	last, response := getWorkshopSearchPage(t, router, fmt.Sprintf("query=%s&page=%d&pageSize=10", query, workshopKeywordWindowSize/10))
	if got := response.Header().Get("X-Workshop-Cache"); got != "hit" || len(last.IDs) != 10 {
		t.Fatalf("last page of the window: X-Workshop-Cache = %q with %d items, want a cache hit with 10", got, len(last.IDs))
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("Steam calls = %d, want 1 for every page of the window", got)
	}
}

// Steam pages by offset; if it lists an item twice, the window keeps the
// first occurrence so the item is shown on one page and counted once.
func TestSearchWorkshopKeywordWindowListsEachItemOnce(t *testing.T) {
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchRecoveryRouter(t)
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(*http.Request) (*http.Response, error) {
		return workshopHTTPResponse(http.StatusOK, `{"response":{"total":5,"publishedfiledetails":[`+
			`{"publishedfileid":"11","title":"delta one","subscriptions":50},`+
			`{"publishedfileid":"12","title":"delta two","subscriptions":40},`+
			`{"publishedfileid":"11","title":"delta one","subscriptions":50},`+
			`{"publishedfileid":"13","title":"delta three","subscriptions":30},`+
			`{"publishedfileid":"14","title":"delta four","subscriptions":20}]}}`), nil
	}))

	var ids []string
	for page := 1; page <= 3; page++ {
		result, _ := getWorkshopSearchPage(t, router, fmt.Sprintf("query=delta&page=%d&pageSize=2", page))
		if result.Total != 4 {
			t.Fatalf("page %d: total = %d, want 4 distinct items", page, result.Total)
		}
		ids = append(ids, result.IDs...)
	}
	if got := strings.Join(ids, ","); got != "11,12,13,14" {
		t.Fatalf("paged results = %s, want each item once: 11,12,13,14", got)
	}
}

func TestSearchWorkshopKeywordWindowStopsAtSteamTotal(t *testing.T) {
	const query = "beta"
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchRecoveryRouter(t)
	calls := useWorkshopKeywordSteam(t, query, 37)

	var ids []string
	for page := 1; page <= 5; page++ {
		result, _ := getWorkshopSearchPage(t, router, fmt.Sprintf("query=%s&page=%d&pageSize=10", query, page))
		if result.Total != 37 {
			t.Fatalf("page %d: total = %d, want 37", page, result.Total)
		}
		ids = append(ids, result.IDs...)
	}
	if len(ids) != 37 {
		t.Fatalf("paged through %d results, want 37", len(ids))
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("Steam calls = %d, want 1 when Steam has fewer results than one API page", got)
	}
}
