package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

// v1.5.6 follow-ups to the shared presence predicate (livePlayerPresenceSQL):
// in-progress play time, the room an online row shows and the target of kick
// and ban follow it as well.

// An open session of a stopped or deleted room is a leftover (a finalizer
// failed). It used to add in-progress play time until the next panel start
// closed it, in the player lists, the ranking and the trend.
func TestLeftoverSessionsOfStoppedRoomsAddNoInProgressPlayTime(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	running := createLivePlayerStatsRoom(t, "running-room")
	setOnlineCountRoomStatus(t, running.ID, "running")
	stopped := createLivePlayerStatsRoom(t, "stopped-room")
	now := time.Now()

	live := insertOnlineCountPlayer(t, "Live", "online", running.ID)
	leftover := insertOnlineCountPlayer(t, "Leftover", "online", stopped.ID)
	detached := insertOnlineCountPlayer(t, "Detached", "offline", 0)
	for player, stored := range map[int]int{live: 60, leftover: 120, detached: 30} {
		if _, err := db.DB.Exec(`INSERT INTO player_stats (player_id, total_play_time, login_count) VALUES (?, ?, 1)`, player, stored); err != nil {
			t.Fatalf("insert stats: %v", err)
		}
	}
	insertOnlineCountSession(t, live, running.ID, now.Add(-10*time.Minute), nil)
	insertOnlineCountSession(t, leftover, stopped.ID, now.Add(-3*time.Hour), nil)
	insertDetachedOnlineCountSession(t, detached, now.Add(-2*time.Hour))

	rows := getPlayerListRows(t, "/players?status=all")
	if got := playTimeOf(t, rows["Live"]); got < 659 || got > 670 {
		t.Fatalf("Live playTime=%v, want stored 60 + in-progress ~600 seconds", got)
	}
	if got := playTimeOf(t, rows["Leftover"]); got != 120 {
		t.Fatalf("Leftover playTime=%v, want only the stored 120: its room is stopped", got)
	}
	if got := playTimeOf(t, rows["Detached"]); got != 30 {
		t.Fatalf("Detached playTime=%v, want only the stored 30: its room is gone", got)
	}

	var statsList struct {
		Players []models.PlayerDetail `json:"players"`
	}
	getStatsJSON(t, "/players", "/players?sortBy=totalPlayTime", GetPlayerList, &statsList)
	for _, player := range statsList.Players {
		if (player.Name == "Leftover" && player.TotalPlayTime != 120) || (player.Name == "Detached" && player.TotalPlayTime != 30) {
			t.Fatalf("stats player list %s totalPlayTime=%d, want the stored total", player.Name, player.TotalPlayTime)
		}
	}
	rankings, err := getLivePlaytimeRankings(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rankings) != 3 || rankings[0].PlayerName != "Live" || rankings[1].PlayerName != "Leftover" || rankings[1].Value != 120 {
		var got []string
		for _, ranking := range rankings {
			got = append(got, fmt.Sprintf("%s=%d", ranking.PlayerName, ranking.Value))
		}
		t.Fatalf("play time ranking = %q, want Live first and Leftover with its stored 120", got)
	}

	// Activity: every player joined in the last 24 hours, but only Live has
	// played since; a leftover counts as joined, without play time.
	trend := getStatsTrend(t, "range=24h&granularity=hour")
	total, joined := 0, 0
	for i := range trend.Dates {
		total += trend.TotalPlayTime[i]
		joined += trend.ActivePlayers[i]
	}
	if total < 595 || total > 610 {
		t.Fatalf("24h trend play time = %ds, want Live's ~600s only (playtime=%v)", total, trend.TotalPlayTime)
	}
	// A bucket counts every player active in it, so Live's in-progress session
	// [now-10m, now] counts once per local hour it touches: twice when the test
	// runs in the first 10 minutes of an hour.
	wantJoined := 3
	if now.Add(-10*time.Minute).Format("2006-01-02 15") != now.Format("2006-01-02 15") {
		wantJoined = 4
	}
	if joined != wantJoined {
		t.Fatalf("24h trend active players summed over buckets = %d, want %d (Leftover and Detached once, Live once per hour it spans)", joined, wantJoined)
	}
	var overview models.StatsOverview
	getStatsJSON(t, "/overview", "/overview", GetStatsOverview, &overview)
	if overview.OnlinePlayers != 1 {
		t.Fatalf("overview online = %d, want only Live", overview.OnlinePlayers)
	}
}

// The players row keeps one room per name. For same-named players in two
// rooms, and for a room switch whose leave is read after the next join, the
// online list showed the row's room instead of the room the player is in.
func TestOnlineListRowsShowTheRoomOfTheLiveSession(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	alpha := createLivePlayerStatsRoom(t, "alpha")
	beta := createLivePlayerStatsRoom(t, "beta")
	setOnlineCountRoomStatus(t, alpha.ID, "running")
	setOnlineCountRoomStatus(t, beta.ID, "running")
	now := time.Now().UTC().Truncate(time.Second)

	twin := insertOnlineCountPlayer(t, "Twin", "online", alpha.ID)
	insertOnlineCountSession(t, twin, alpha.ID, now.Add(-30*time.Minute), nil)
	insertOnlineCountSession(t, twin, beta.ID, now.Add(-40*time.Minute), nil)

	mover := insertOnlineCountPlayer(t, "Mover", "online", alpha.ID)
	leftAlpha := now.Add(-5 * time.Minute)
	insertOnlineCountSession(t, mover, alpha.ID, now.Add(-20*time.Minute), &leftAlpha)
	insertOnlineCountSession(t, mover, beta.ID, now.Add(-6*time.Minute), nil)

	gone := insertOnlineCountPlayer(t, "Gone", "offline", alpha.ID)
	leftGone := now.Add(-time.Hour)
	insertOnlineCountSession(t, gone, alpha.ID, now.Add(-2*time.Hour), &leftGone)

	listRoom := func(query string) map[string]PlayerListItem {
		t.Helper()
		var players []PlayerListItem
		getStatsJSON(t, "/players", "/players?"+query, GetPlayers, &players)
		byName := make(map[string]PlayerListItem)
		for _, player := range players {
			byName[player.Name] = player
		}
		return byName
	}
	assertShown := func(query string, player PlayerListItem, room *models.Room, joined time.Time) {
		t.Helper()
		if player.RoomID != room.ID || player.RoomName != room.Name {
			t.Fatalf("%s: %s shown in #%d %q, want #%d %q", query, player.Name, player.RoomID, player.RoomName, room.ID, room.Name)
		}
		if joined.IsZero() {
			return
		}
		if player.JoinTime == nil || !player.JoinTime.Equal(joined) {
			t.Fatalf("%s: %s joinTime=%v, want the join of the session in %s (%s)", query, player.Name, player.JoinTime, room.Name, joined)
		}
	}

	betaList := listRoom(fmt.Sprintf("status=online&roomId=%d", beta.ID))
	if len(betaList) != 2 {
		t.Fatalf("beta online list = %v, want Twin and Mover", betaList)
	}
	assertShown("beta list", betaList["Twin"], beta, now.Add(-40*time.Minute))
	assertShown("beta list", betaList["Mover"], beta, now.Add(-6*time.Minute))

	alphaList := listRoom(fmt.Sprintf("status=online&roomId=%d", alpha.ID))
	if len(alphaList) != 1 {
		t.Fatalf("alpha online list = %v, want only Twin", alphaList)
	}
	assertShown("alpha list", alphaList["Twin"], alpha, now.Add(-30*time.Minute))

	// Without a room filter a player is shown in the room of the newest live
	// session; a player who is not online keeps the last room.
	online := listRoom("status=online")
	assertShown("online list", online["Twin"], alpha, now.Add(-30*time.Minute))
	assertShown("online list", online["Mover"], beta, now.Add(-6*time.Minute))
	all := listRoom("status=all")
	assertShown("all list", all["Gone"], alpha, time.Time{})
	if all["Gone"].JoinTime != nil {
		t.Fatalf("Gone joinTime=%v, want none: no live session", all["Gone"].JoinTime)
	}
}

// Kick and ban checked players.status and acted on players.room_id. A player
// the list shows online (the shared predicate) got "玩家当前不在线" when that
// row lagged behind the live session, or the command went to the row's room.
func TestKickAndBanActOnThePlayerTheListShowsOnline(t *testing.T) {
	for _, action := range []struct {
		name    string
		route   string
		target  string
		body    string
		handler gin.HandlerFunc
		command string
		banned  bool
	}{
		{name: "kick", route: "/players/:id/kick", target: "/players/%d/kick", handler: KickPlayer, command: "kick Alice"},
		{name: "ban", route: "/players/:id/ban", target: "/players/%d/ban", body: `{"reason":"griefing"}`, handler: BanPlayer, command: "/ban add Alice griefing", banned: true},
	} {
		for _, lag := range []string{"row still offline", "row in the previous room"} {
			t.Run(action.name+"/"+lag, func(t *testing.T) {
				rowStatus := "offline"
				if lag == "row in the previous room" {
					rowStatus = "online"
				}
				fixture := newCommandPlayerContractFixture(t, "tshock", rowStatus, "Alice", false)
				process := fixture.startProcess(t)
				if err := fixture.persistRunningProcess(process); err != nil {
					t.Fatalf("persist running process: %v", err)
				}
				if lag == "row in the previous room" {
					previous := &models.Room{Name: "previous-room", ServerType: "tshock", WorldFile: "previous.wld", Port: 27778, MaxPlayers: 8, Status: "stopped"}
					if err := fixture.store.Create(previous); err != nil {
						t.Fatal(err)
					}
					if _, err := db.DB.Exec(`UPDATE players SET room_id = ? WHERE id = ?`, previous.ID, fixture.playerID); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := db.DB.Exec(`INSERT INTO player_sessions (player_id, room_id, join_time) VALUES (?, ?, ?)`,
					fixture.playerID, fixture.room.ID, time.Now().Add(-time.Minute)); err != nil {
					t.Fatal(err)
				}

				listed, err := queryPlayers("online", fixture.room.ID)
				if err != nil || len(listed) != 1 || listed[0].ID != fixture.playerID || listed[0].RoomID != fixture.room.ID {
					t.Fatalf("online list of the room = %+v (%v), want Alice in it", listed, err)
				}

				response := performCommandPlayerRequest(action.handler, http.MethodPost, action.route,
					fmt.Sprintf(action.target, fixture.playerID), action.body)
				if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "不在线") {
					t.Fatalf("%s status=%d body=%s, want the online action", action.name, response.Code, response.Body.String())
				}
				commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
				if commands[0] != action.command {
					t.Fatalf("%s command=%q want=%q", action.name, commands[0], action.command)
				}
				assertPlayerActionState(t, fixture.playerID, action.banned, 1)
			})
		}
	}
}

// A row still marked online in a stopped room is not online: kick refuses it
// like the list, which shows the player offline.
func TestKickRefusesAPlayerWhoseRoomStopped(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "Stale", false)
	if _, err := db.DB.Exec(`INSERT INTO player_sessions (player_id, room_id, join_time) VALUES (?, ?, ?)`,
		fixture.playerID, fixture.room.ID, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	response := performCommandPlayerRequest(KickPlayer, http.MethodPost, "/players/:id/kick",
		fmt.Sprintf("/players/%d/kick", fixture.playerID), "")
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "玩家当前不在线") {
		t.Fatalf("kick status=%d body=%s, want 玩家当前不在线", response.Code, response.Body.String())
	}
	assertPlayerActionState(t, fixture.playerID, false, 0)
	assertCommandPlayerLogEmpty(t, fixture.commandLog)
}
