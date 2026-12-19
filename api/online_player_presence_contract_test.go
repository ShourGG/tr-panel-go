package api

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"
)

func sortedPlayerIDs(set map[int]bool) []int {
	ids := make([]int, 0, len(set))
	for id, online := range set {
		if online {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	return ids
}

// Every online count and flag uses the same predicate: the room list
// (GET /rooms), the stats overview and distribution, the stats player list,
// and the player list (whose online list is the dashboard's count).
func TestOnlinePlayerCountsAgreeAcrossEndpoints(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	alpha := createLivePlayerStatsRoom(t, "presence-alpha")
	beta := createLivePlayerStatsRoom(t, "presence-beta")
	stale := createLivePlayerStatsRoom(t, "presence-stale")
	setOnlineCountRoomStatus(t, alpha.ID, "running")
	setOnlineCountRoomStatus(t, beta.ID, "preparing")
	const deletedRoomID = 9393
	now := time.Now()
	leftAt := now.Add(-30 * time.Minute)

	// Online in alpha.
	active := insertOnlineCountPlayer(t, "Active", "online", alpha.ID)
	insertOnlineCountSession(t, active, alpha.ID, now.Add(-10*time.Minute), nil)
	// Played in alpha earlier and left.
	closed := insertOnlineCountPlayer(t, "Closed", "offline", alpha.ID)
	insertOnlineCountSession(t, closed, alpha.ID, now.Add(-time.Hour), &leftAt)
	// The stale room stopped but its finalizer failed: the session is still
	// open and the presence row still says online.
	staleOnline := insertOnlineCountPlayer(t, "StaleOnline", "online", stale.ID)
	insertOnlineCountSession(t, staleOnline, stale.ID, now.Add(-2*time.Hour), nil)
	// Switched from alpha to beta; the presence row is behind.
	switcher := insertOnlineCountPlayer(t, "Switcher", "offline", alpha.ID)
	insertOnlineCountSession(t, switcher, alpha.ID, now.Add(-time.Hour), &leftAt)
	insertOnlineCountSession(t, switcher, beta.ID, now.Add(-5*time.Minute), nil)
	// Presence row only (written before session tracking).
	legacy := insertOnlineCountPlayer(t, "Legacy", "online", beta.ID)
	// Two same-named people in alpha and beta.
	twin := insertOnlineCountPlayer(t, "Twin", "online", beta.ID)
	insertOnlineCountSession(t, twin, alpha.ID, now.Add(-7*time.Minute), nil)
	insertOnlineCountSession(t, twin, beta.ID, now.Add(-6*time.Minute), nil)
	// Leftover open session of a deleted room.
	deletedLeftover := insertOnlineCountPlayer(t, "DeletedLeftover", "offline", 0)
	insertOnlineCountSession(t, deletedLeftover, deletedRoomID, now.Add(-24*time.Hour), nil)
	// Banned but still connected.
	bannedOnline := insertOnlineCountPlayer(t, "BannedOnline", "online", alpha.ID)
	insertOnlineCountSession(t, bannedOnline, alpha.ID, now.Add(-3*time.Minute), nil)
	mustExecPlayerContractSQL(t, `UPDATE players SET is_banned = 1 WHERE id = ?`, bannedOnline)

	wantOnline := []int{active, switcher, legacy, twin, bannedOnline}
	sort.Ints(wantOnline)
	wantRoomCounts := map[int]int{alpha.ID: 3, beta.ID: 3}

	// GET /rooms (counts read directly: the handler would reconcile rooms
	// marked running without a process to stopped).
	roomCounts := readOnlineCounts(t)
	for roomID, count := range roomCounts {
		if count == 0 {
			delete(roomCounts, roomID)
		}
	}
	if !reflect.DeepEqual(roomCounts, wantRoomCounts) {
		t.Fatalf("room counts=%v, want %v", roomCounts, wantRoomCounts)
	}

	var overview models.StatsOverview
	getStatsJSON(t, "/overview", "/overview", GetStatsOverview, &overview)
	if overview.OnlinePlayers != len(wantOnline) {
		t.Fatalf("overview onlinePlayers=%d, want %d (%v)", overview.OnlinePlayers, len(wantOnline), wantOnline)
	}

	var distribution []models.RoomDistribution
	getStatsJSON(t, "/distribution", "/distribution", GetDistribution, &distribution)
	distributionCounts := make(map[int]int)
	for _, room := range distribution {
		if room.PlayerCount > 0 {
			distributionCounts[room.RoomID] = room.PlayerCount
		}
	}
	if !reflect.DeepEqual(distributionCounts, wantRoomCounts) {
		t.Fatalf("distribution=%+v, want counts %v", distribution, wantRoomCounts)
	}
	if len(distribution) != 3 || distribution[0].PlayerCount < distribution[len(distribution)-1].PlayerCount {
		t.Fatalf("distribution=%+v, want every room ordered by player count", distribution)
	}

	// The online list (the dashboard counts its rows) and its room filter.
	var onlineList []PlayerListItem
	getStatsJSON(t, "/players", "/players", GetPlayers, &onlineList)
	listed := make(map[int]bool)
	for _, player := range onlineList {
		if !player.Online || player.Status != "online" {
			t.Fatalf("online list row %+v is not flagged online", player)
		}
		listed[player.ID] = true
	}
	if got := sortedPlayerIDs(listed); !reflect.DeepEqual(got, wantOnline) {
		t.Fatalf("online list=%v, want %v", got, wantOnline)
	}
	for roomID, want := range map[int]int{alpha.ID: 3, beta.ID: 3, stale.ID: 0} {
		var roomList []PlayerListItem
		getStatsJSON(t, "/players", fmt.Sprintf("/players?roomId=%d", roomID), GetPlayers, &roomList)
		if len(roomList) != want {
			t.Fatalf("online list of room %d has %d rows (%+v), want %d like the room count", roomID, len(roomList), roomList, want)
		}
	}

	// Online flags of the full list (unbanned + banned) and the offline list.
	flags := make(map[int]bool)
	for _, target := range []string{"/players?status=all", "/players/banned"} {
		var rows []PlayerListItem
		handler := GetPlayers
		route := "/players"
		if target == "/players/banned" {
			handler, route = GetBannedPlayers, "/players/banned"
		}
		getStatsJSON(t, route, target, handler, &rows)
		for _, player := range rows {
			if player.Online != (player.Status == "online") {
				t.Fatalf("%s row %+v: online flag and status disagree", target, player)
			}
			flags[player.ID] = player.Online
		}
	}
	if len(flags) != 8 {
		t.Fatalf("all+banned lists cover %d players, want 8", len(flags))
	}
	if got := sortedPlayerIDs(flags); !reflect.DeepEqual(got, wantOnline) {
		t.Fatalf("online flags=%v, want %v", got, wantOnline)
	}
	var offlineList []PlayerListItem
	getStatsJSON(t, "/players", "/players?status=offline", GetPlayers, &offlineList)
	for _, player := range offlineList {
		if flags[player.ID] || player.Online {
			t.Fatalf("offline list contains online player %+v", player)
		}
	}
	if len(offlineList) != 3 {
		t.Fatalf("offline list=%+v, want Closed, StaleOnline and DeletedLeftover", offlineList)
	}

	// The stats player list.
	var statsList struct {
		Players []models.PlayerDetail `json:"players"`
	}
	getStatsJSON(t, "/players", "/players?pageSize=100", GetPlayerList, &statsList)
	statsOnline := make(map[int]bool)
	for _, player := range statsList.Players {
		statsOnline[player.ID] = player.Status == "online"
	}
	if len(statsOnline) != 8 {
		t.Fatalf("stats player list has %d players, want 8", len(statsOnline))
	}
	if got := sortedPlayerIDs(statsOnline); !reflect.DeepEqual(got, wantOnline) {
		t.Fatalf("stats player list online=%v, want %v", got, wantOnline)
	}
}

// The players page's "last room" column shows roomId/roomName: the room a
// player was last in stays on the row after they leave.
func TestGetPlayersReturnsLastRoomAfterLeaving(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "Last Room Alpha")
	setOnlineCountRoomStatus(t, room.ID, "running")
	playerID := insertOnlineCountPlayer(t, "Wanderer", "online", room.ID)
	insertOnlineCountSession(t, playerID, room.ID, time.Now().Add(-15*time.Minute), nil)

	if err := finalizeRoomPlayerActivity(room.ID); err != nil {
		t.Fatalf("finalize room: %v", err)
	}
	setOnlineCountRoomStatus(t, room.ID, "stopped")

	var players []PlayerListItem
	getStatsJSON(t, "/players", "/players?status=all", GetPlayers, &players)
	if len(players) != 1 {
		t.Fatalf("players=%+v, want Wanderer", players)
	}
	player := players[0]
	if player.Online || player.RoomID != room.ID || player.RoomName != "Last Room Alpha" {
		t.Fatalf("player=%+v, want offline with last room %d %q", player, room.ID, "Last Room Alpha")
	}
	if player.LastSeen == nil {
		t.Fatalf("player=%+v, want lastSeen", player)
	}

	var stored struct{ roomID int }
	if err := db.DB.QueryRow(`SELECT room_id FROM players WHERE id = ?`, playerID).Scan(&stored.roomID); err != nil || stored.roomID != room.ID {
		t.Fatalf("presence room_id=%d err=%v, want %d", stored.roomID, err, room.ID)
	}
}
