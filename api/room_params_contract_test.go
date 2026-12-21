package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"terraria-panel/models"
)

type roomParameterRefusal struct {
	Success *bool  `json:"success"`
	Code    string `json:"code"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

func requireRoomParameterRefusal(t *testing.T, label string, status int, body []byte, wantField string, wantFragment string) {
	t.Helper()
	var refusal roomParameterRefusal
	if err := json.Unmarshal(body, &refusal); err != nil {
		t.Fatalf("%s: decode response %q: %v", label, body, err)
	}
	if status != http.StatusBadRequest || refusal.Success == nil || *refusal.Success ||
		refusal.Code != invalidRoomParameterCode || refusal.Field != wantField || !strings.Contains(refusal.Message, wantFragment) {
		t.Fatalf("%s = %d %s, want 400 %s field=%s mentioning %q", label, status, body, invalidRoomParameterCode, wantField, wantFragment)
	}
}

func validRoomCreatePayload(worldName string) map[string]any {
	return map[string]any{
		"name":        "valid room",
		"serverType":  "vanilla",
		"worldFile":   worldName,
		"worldSource": "new",
		"port":        7777,
		"maxPlayers":  8,
		"password":    "secret",
		"seed":        "05162020",
		"worldSize":   "medium",
		"difficulty":  "normal",
		"evilType":    "random",
		"modProfile":  "",
	}
}

func encodeRoomPayload(t *testing.T, payload map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode payload: %v", err)
	}
	return string(encoded)
}

// Values that end up in the generated server config used to be accepted at
// creation and only refused when the room started (serverConfigWriter); a
// value outside the accepted choices was silently mapped to a default.
func TestCreateRoomRejectsInvalidParametersBeforeSaving(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	writeRoomVanillaCore(t)
	router := roomInstallContractRouter()

	for _, tc := range []struct {
		name     string
		field    string
		value    any
		fragment string
	}{
		{"seed line feed", "seed", "1\nworld=/etc/passwd", "换行符"},
		{"seed carriage return", "seed", "1\rport=1", "换行符"},
		{"seed NUL", "seed", "1\x00", "控制字符"},
		{"password line feed", "password", "pw\nmaxplayers=255", "房间密码"},
		{"password tab", "password", "pw\tx", "房间密码"},
		{"password NEL", "password", "pw\u0085x", "房间密码"},
		{"world name line feed", "worldFile", "World\nautocreate=3", "世界名称"},
		{"room name line feed", "name", "Room\n[INFO] forged", "房间名称"},
		{"blank room name", "name", "   ", "不能为空"},
		{"port zero", "port", 0, "端口"},
		{"privileged port", "port", 80, "1024"},
		{"port too large", "port", 65536, "65535"},
		{"no players", "maxPlayers", 0, "最大玩家数"},
		{"too many players", "maxPlayers", 256, "255"},
		{"unknown world size", "worldSize", "huge", "世界大小"},
		{"unknown difficulty", "difficulty", "hard", "难度"},
		{"unknown evil", "evilType", "hallow", "邪恶类型"},
		{"mod profile name", "modProfile", "my-profile", "模组配置方案"},
		{"negative mod profile", "modProfile", "-1", "模组配置方案"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := validRoomCreatePayload("Rejected")
			payload[tc.field] = tc.value
			response := requestRoomInstallContract(router, http.MethodPost, "/rooms", encodeRoomPayload(t, payload))
			requireRoomParameterRefusal(t, "create "+tc.name, response.Code, response.Body.Bytes(), tc.field, tc.fragment)
			assertNoCreatedRoom(t)
		})
	}
}

func TestCreateRoomAcceptsEveryWhitelistedParameter(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	writeRoomVanillaCore(t)
	router := roomInstallContractRouter()

	var cases []map[string]any
	add := func(field string, values ...any) {
		for _, value := range values {
			cases = append(cases, map[string]any{field: value})
		}
	}
	// The names the room form sends, the aliases the start mapping still
	// honours, any case, and empty for the default.
	add("worldSize", "small", "medium", "large", "1", "2", "3", "", " LARGE ")
	add("difficulty", "journey", "normal", "expert", "master", "0", "1", "2", "3", "", "Expert")
	add("evilType", "random", "corruption", "corrupt", "crimson", "1", "2", "", "Crimson")
	add("port", 1024, 65535)
	add("maxPlayers", 1, 255)
	add("seed", "", "种子 with spaces", "%41")
	add("password", "", "pässwörd %41 #=")
	add("modProfile", "", "12")
	for index, overrides := range cases {
		payload := validRoomCreatePayload(fmt.Sprintf("Accepted%d", index))
		for field, value := range overrides {
			payload[field] = value
		}
		response := requestRoomInstallContract(router, http.MethodPost, "/rooms", encodeRoomPayload(t, payload))
		if response.Code != http.StatusOK {
			t.Fatalf("create with %v = %d %s, want 200", overrides, response.Code, response.Body.String())
		}
	}
}

// Update checks only the fields a request changes: a room stored by an
// earlier version with a value that is no longer accepted must still list and
// stay editable (the room form sends every field back unchanged), while a new
// invalid value is refused before anything is saved.
func TestUpdateRoomRejectsChangedInvalidParametersAndKeepsLegacyValues(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	writeRoomVanillaCore(t)

	legacy := &models.Room{
		Name:       "legacy\troom",
		ServerType: "vanilla",
		WorldFile:  "legacy.wld",
		Port:       80,
		MaxPlayers: 0,
		Password:   "pw\nlegacy",
		ModProfile: "profile-1",
		WorldSize:  "huge",
		Difficulty: "hard",
		EvilType:   "hallow",
		Seed:       "seed\nworld=/tmp/x",
		Status:     "stopped",
	}
	if err := roomStorage.Create(legacy); err != nil {
		t.Fatalf("seed legacy room: %v", err)
	}
	router := roomInstallContractRouter()
	router.GET("/rooms", GetRooms)
	target := fmt.Sprintf("/rooms/%d", legacy.ID)

	list := requestRoomInstallContract(router, http.MethodGet, "/rooms", "")
	var listed struct {
		Success bool          `json:"success"`
		Data    []models.Room `json:"data"`
	}
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &listed) != nil || !listed.Success ||
		len(listed.Data) != 1 || listed.Data[0].Seed != legacy.Seed || listed.Data[0].Difficulty != "hard" {
		t.Fatalf("GET /rooms with a legacy room = %d %s", list.Code, list.Body.String())
	}

	// What the edit dialog sends: every stored value, with only the name changed.
	echo := map[string]any{
		"name":       "renamed",
		"serverType": legacy.ServerType,
		"worldFile":  legacy.WorldFile,
		"port":       legacy.Port,
		"maxPlayers": legacy.MaxPlayers,
		"password":   legacy.Password,
		"modProfile": legacy.ModProfile,
		"worldSize":  legacy.WorldSize,
		"difficulty": legacy.Difficulty,
		"seed":       legacy.Seed,
	}
	if response := requestRoomInstallContract(router, http.MethodPut, target, encodeRoomPayload(t, echo)); response.Code != http.StatusOK {
		t.Fatalf("editing a legacy room = %d %s, want 200", response.Code, response.Body.String())
	}
	renamed, err := roomStorage.GetByID(legacy.ID)
	if err != nil || renamed == nil || renamed.Name != "renamed" || renamed.Seed != legacy.Seed || renamed.Port != 80 ||
		renamed.Difficulty != "hard" || renamed.EvilType != "hallow" || renamed.Password != legacy.Password {
		t.Fatalf("legacy room after rename = %#v err=%v, want only the name changed", renamed, err)
	}

	for _, tc := range []struct {
		name     string
		field    string
		value    any
		fragment string
	}{
		{"seed line feed", "seed", "other\nseed", "世界种子"},
		{"password carriage return", "password", "a\rb", "房间密码"},
		{"world name line feed", "worldFile", "x\ny", "世界名称"},
		{"room name control character", "name", "bell\a", "房间名称"},
		{"empty room name", "name", "", "不能为空"},
		{"port", "port", 70000, "端口"},
		{"max players", "maxPlayers", 300, "最大玩家数"},
		{"world size", "worldSize", "giant", "世界大小"},
		{"difficulty", "difficulty", "insane", "难度"},
		{"evil", "evilType", "hallow2", "邪恶类型"},
		{"mod profile", "modProfile", "abc", "模组配置方案"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{"name": "rejected change", tc.field: tc.value}
			response := requestRoomInstallContract(router, http.MethodPut, target, encodeRoomPayload(t, payload))
			requireRoomParameterRefusal(t, "update "+tc.name, response.Code, response.Body.Bytes(), tc.field, tc.fragment)
			stored, err := roomStorage.GetByID(legacy.ID)
			if err != nil || stored == nil || stored.Name != "renamed" || stored.Seed != legacy.Seed || stored.Port != 80 {
				t.Fatalf("rejected update changed the room: %#v err=%v", stored, err)
			}
		})
	}

	fixed := map[string]any{"seed": "42", "port": 7777, "maxPlayers": 8, "difficulty": "expert", "worldSize": "large", "evilType": "crimson", "password": "pw", "modProfile": "3"}
	if response := requestRoomInstallContract(router, http.MethodPut, target, encodeRoomPayload(t, fixed)); response.Code != http.StatusOK {
		t.Fatalf("replacing legacy values with valid ones = %d %s, want 200", response.Code, response.Body.String())
	}
	stored, err := roomStorage.GetByID(legacy.ID)
	if err != nil || stored == nil || stored.Seed != "42" || stored.Port != 7777 || stored.MaxPlayers != 8 || stored.Difficulty != "expert" ||
		stored.WorldSize != "large" || stored.EvilType != "crimson" || stored.Password != "pw" || stored.ModProfile != "3" {
		t.Fatalf("room after valid update = %#v err=%v", stored, err)
	}
}
