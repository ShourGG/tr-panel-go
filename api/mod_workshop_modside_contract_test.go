package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func workshopModSideKV(value string) []steamWorkshopKVTag {
	return []steamWorkshopKVTag{
		{Key: "name", Value: "ExampleMod"},
		{Key: "modside", Value: value},
		{Key: "version", Value: "1.0"},
	}
}

func TestClassifyWorkshopModSide(t *testing.T) {
	cases := []struct {
		name        string
		kvTags      []steamWorkshopKVTag
		tags        []string
		wantType    string
		wantGuessed bool
	}{
		// tModLoader publishes the side from build.txt as the "modside" key-value
		// tag (ModSide.ToFriendlyString: Both, Client, Server or NoSync).
		{name: "kv Both", kvTags: workshopModSideKV("Both"), tags: []string{"Quality of Life"}, wantType: "both"},
		{name: "kv Server beats QoL", kvTags: workshopModSideKV("Server"), tags: []string{"Quality of Life", "Utilities"}, wantType: "server"},
		{name: "kv Client", kvTags: workshopModSideKV("Client"), tags: []string{"New Content"}, wantType: "client"},
		{name: "kv NoSync", kvTags: workshopModSideKV("NoSync"), tags: []string{"Visual Tweaks"}, wantType: "nosync"},
		{name: "kv is case and space tolerant", kvTags: []steamWorkshopKVTag{{Key: " ModSide ", Value: " server "}}, wantType: "server"},
		{name: "kv No Sync spelled apart", kvTags: workshopModSideKV("no sync"), wantType: "nosync"},
		{name: "kv wins over contradicting tags", kvTags: workshopModSideKV("Server"), tags: []string{"Client", "Client Side"}, wantType: "server"},
		{name: "unrecognized kv falls back to tags", kvTags: workshopModSideKV("Unknown"), tags: []string{"Server"}, wantType: "server"},
		// tModLoader also adds the same value as a plain tag.
		{name: "plain Server tag with QoL", tags: []string{"Quality of Life", "Server"}, wantType: "server"},
		{name: "plain NoSync tag", tags: []string{"Utilities", "NoSync"}, wantType: "nosync"},
		{name: "plain Client tag", tags: []string{"client"}, wantType: "client"},
		// Heuristic fallback: whole words only, and QoL says nothing about the side.
		{name: "Building is not client", tags: []string{"Building"}, wantType: "unknown"},
		{name: "Equipment is not client", tags: []string{"Equipment"}, wantType: "unknown"},
		{name: "Quality of Life is not client", tags: []string{"Quality of Life"}, wantType: "unknown"},
		{name: "QoL is not client", tags: []string{"QoL"}, wantType: "unknown"},
		{name: "all three together are not client", tags: []string{"Building", "Equipment", "Quality of Life"}, wantType: "unknown"},
		{name: "Builders and Guide contain ui but are not UI", tags: []string{"Builders", "Guide", "Fluid"}, wantType: "unknown"},
		{name: "explicit server side tag", tags: []string{"Server-Side"}, wantType: "server"},
		{name: "explicit client only tag", tags: []string{"Client Only"}, wantType: "client"},
		// Only topic words: the side is a guess, and says so.
		{name: "content guess beats visual guess", tags: []string{"Visual Tweaks", "New Content"}, wantType: "both", wantGuessed: true},
		{name: "UI tag guesses client", tags: []string{"UI"}, wantType: "client", wantGuessed: true},
		{name: "cosmetic tag guesses client", tags: []string{"Cosmetic"}, wantType: "client", wantGuessed: true},
		{name: "gameplay guesses both", tags: []string{"Gameplay Tweaks"}, wantType: "both", wantGuessed: true},
		{name: "declared side beats a topic guess", kvTags: workshopModSideKV("Client"), tags: []string{"New Content"}, wantType: "client"},
		{name: "no tags", wantType: "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotType, gotDisplay, gotGuessed := classifyWorkshopModSide(tc.kvTags, tc.tags)
			if gotType != tc.wantType || gotGuessed != tc.wantGuessed {
				t.Fatalf("classifyWorkshopModSide(%v, %q) = %q (%s) guessed=%v, want %q guessed=%v",
					tc.kvTags, tc.tags, gotType, gotDisplay, gotGuessed, tc.wantType, tc.wantGuessed)
			}
			if gotDisplay == "" {
				t.Fatalf("classifyWorkshopModSide(%v, %q) returned an empty display text", tc.kvTags, tc.tags)
			}
		})
	}
}

func TestBuildSteamWorkshopQueryURLRequestsKeyValueTags(t *testing.T) {
	got, err := buildSteamWorkshopQueryURL(workshopFakeSteamAPIKey, "3", 1, 10, "")
	if err != nil {
		t.Fatalf("build Steam Workshop URL: %v", err)
	}
	parsed, err := url.Parse(got)
	if err != nil {
		t.Fatalf("parse Steam Workshop URL: %v", err)
	}
	values := parsed.Query()
	if values.Get("return_kv_tags") != "true" || values.Get("return_tags") != "true" {
		t.Fatalf("return_kv_tags=%q return_tags=%q, want both true", values.Get("return_kv_tags"), values.Get("return_tags"))
	}
}

func TestSearchWorkshopModsReportsModSideFromKeyValueTags(t *testing.T) {
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	router := newWorkshopSearchTestRouter(t)
	useWorkshopHTTPTestClient(t, workshopRoundTripper(func(request *http.Request) (*http.Response, error) {
		if request.URL.Query().Get("return_kv_tags") != "true" {
			t.Errorf("Workshop query does not request key-value tags: %s", request.URL.RawQuery)
		}
		return workshopHTTPResponse(http.StatusOK, `{"response":{"total":5,"publishedfiledetails":[
			{"publishedfileid":"1000001","title":"Server QoL","tags":[{"tag":"Quality of Life"},{"tag":"Server"}],"kvtags":[{"key":"modside","value":"Server"}]},
			{"publishedfileid":"1000002","title":"Builder Tools","tags":[{"tag":"Building"},{"tag":"Equipment"}],"kvtags":[{"key":"modside","value":"Both"}]},
			{"publishedfileid":"1000003","title":"Legacy Item","tags":[{"tag":"Quality of Life"}]},
			{"publishedfileid":"1000004","title":"Map Overlay","tags":[{"tag":"UI"}],"kvtags":[{"key":"modside","value":"Client"}]},
			{"publishedfileid":"1000005","title":"Legacy Cosmetics","tags":[{"tag":"Cosmetic"}]}
		]}}`), nil
	}))

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mods/workshop?page=1&pageSize=10", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
	var payload struct {
		Data struct {
			Items []struct {
				ID          string `json:"publishedfileid"`
				ModType     string `json:"mod_type"`
				SideGuessed *bool  `json:"mod_side_guessed"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode search response: %v", err)
	}
	type side struct {
		modType string
		guessed bool
	}
	got := map[string]side{}
	for _, item := range payload.Data.Items {
		if item.SideGuessed == nil {
			t.Fatalf("item %s has no mod_side_guessed: %s", item.ID, response.Body)
		}
		got[item.ID] = side{modType: item.ModType, guessed: *item.SideGuessed}
	}
	// The download confirm states a declared client-only side as a fact, but
	// only as a possibility when the side was guessed from topic tags.
	want := map[string]side{
		"1000001": {modType: "server"},
		"1000002": {modType: "both"},
		"1000003": {modType: "unknown"},
		"1000004": {modType: "client"},
		"1000005": {modType: "client", guessed: true},
	}
	for id, wantSide := range want {
		if got[id] != wantSide {
			t.Fatalf("side of %s = %+v, want %+v (all: %+v)", id, got[id], wantSide, got)
		}
	}
}
