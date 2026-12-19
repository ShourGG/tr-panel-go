package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

// addCommandPlayerContractRoom adds a second room of the fixture's type to
// the fixture's database, with its own helper process command log, for the
// fixture's player.
func addCommandPlayerContractRoom(t *testing.T, fixture *commandPlayerContractFixture, name string, port int) *commandPlayerContractFixture {
	t.Helper()
	room := &models.Room{Name: name, ServerType: fixture.room.ServerType, WorldFile: name + ".wld", Port: port, MaxPlayers: 8, Status: "stopped"}
	if err := fixture.store.Create(room); err != nil {
		t.Fatalf("create room %s: %v", name, err)
	}
	dir := t.TempDir()
	return &commandPlayerContractFixture{
		store:      fixture.store,
		room:       room,
		playerID:   fixture.playerID,
		playerName: fixture.playerName,
		commandLog: filepath.Join(dir, "commands.log"),
		readyPath:  filepath.Join(dir, "process.ready"),
	}
}

// twoRoomBobFixture runs two TShock rooms, beta (the fixture's room, whose
// TShock database holds ticket #42 for 127.0.0.1) and alpha. Bob #1 joined
// beta 40 minutes ago and Bob #2 joined alpha 30 minutes ago: one players row
// (which remembers alpha, the latest join) and two open sessions. leftBeta
// closes Bob #1's session.
func twoRoomBobFixture(t *testing.T, banned bool, leftBeta bool) (beta *commandPlayerContractFixture, alpha *commandPlayerContractFixture) {
	t.Helper()
	beta = newCommandPlayerContractFixture(t, "tshock", "online", "Bob", banned)
	alpha = addCommandPlayerContractRoom(t, beta, "alpha", 27778)
	for _, room := range []*commandPlayerContractFixture{beta, alpha} {
		process := room.startProcess(t)
		if err := room.persistRunningProcess(process); err != nil {
			t.Fatalf("persist running process of %s: %v", room.room.Name, err)
		}
	}
	if _, err := db.DB.Exec(`UPDATE players SET room_id = ? WHERE id = ?`, alpha.room.ID, beta.playerID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	var betaLeave interface{}
	if leftBeta {
		betaLeave = now.Add(-5 * time.Minute)
	}
	if _, err := db.DB.Exec(`INSERT INTO player_sessions (player_id, room_id, join_time, leave_time) VALUES (?, ?, ?, ?)`,
		beta.playerID, beta.room.ID, now.Add(-40*time.Minute), betaLeave); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO player_sessions (player_id, room_id, join_time) VALUES (?, ?, ?)`,
		beta.playerID, alpha.room.ID, now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	return beta, alpha
}

func activityRoomIDs(t *testing.T) []int {
	t.Helper()
	rows, err := db.DB.Query(`SELECT COALESCE(room_id, 0) FROM activity_logs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

// The online list of one room shows a player in that room, also when the
// same name has a newer live session elsewhere (two people named Bob in two
// rooms). Kick, ban and unban from that row sent only the player id and went
// to the room of the newest live session: the wrong person on the wrong
// server, and the Bob in the listed room could never be kicked or banned.
func TestPlayerActionsFromARoomListActInThatRoom(t *testing.T) {
	for _, action := range []struct {
		name, route, target, body, command string
		handler                            gin.HandlerFunc
		banned, wantBanned                 bool
	}{
		{name: "kick", route: "/players/:id/kick", target: "/players/%d/kick", handler: KickPlayer, command: "kick Bob"},
		{name: "ban", route: "/players/:id/ban", target: "/players/%d/ban", body: `{"reason":"griefing"}`, handler: BanPlayer, command: "/ban add Bob griefing", wantBanned: true},
		{name: "unban", route: "/players/:id/unban", target: "/players/%d/unban", handler: UnbanPlayer, banned: true, command: "/ban del 42"},
	} {
		t.Run(action.name, func(t *testing.T) {
			beta, alpha := twoRoomBobFixture(t, action.banned, false)

			listed, err := queryPlayers("online", beta.room.ID)
			if err != nil || len(listed) != 1 || listed[0].ID != beta.playerID || listed[0].RoomID != beta.room.ID {
				t.Fatalf("beta online list = %+v (%v), want Bob shown in beta", listed, err)
			}

			target := fmt.Sprintf(action.target, beta.playerID) + fmt.Sprintf("?roomId=%d", listed[0].RoomID)
			response := performCommandPlayerRequest(action.handler, http.MethodPost, action.route, target, action.body)
			if response.Code != http.StatusOK {
				t.Fatalf("%s from beta's list status=%d body=%s", action.name, response.Code, response.Body.String())
			}
			commands := waitForCommandPlayerCommands(t, beta.commandLog, 1)
			if commands[0] != action.command {
				t.Fatalf("beta got %q, want %q", commands[0], action.command)
			}
			assertCommandPlayerLogEmpty(t, alpha.commandLog)
			assertPlayerActionState(t, beta.playerID, action.wantBanned, 1)
			if got := activityRoomIDs(t); len(got) != 1 || got[0] != beta.room.ID {
				t.Fatalf("activity rooms = %v, want [%d] (beta)", got, beta.room.ID)
			}
		})
	}
}

// A failed kick from beta's list is retried in beta, where Bob still is.
func TestPlayerActionRetryKeepsTheRoomOfTheOriginalAction(t *testing.T) {
	beta, alpha := twoRoomBobFixture(t, false, false)
	parentID := insertRetryContractParent(t, beta, "kick", "kick Bob", "面板操作", nil)
	response := performRetryContractRequest(retryContractRouter(RetryPlayerCommandOutbox), parentID,
		`{"confirm":true,"note":"retry in beta"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("retry status=%d body=%s", response.Code, response.Body.String())
	}
	commands := waitForCommandPlayerCommands(t, beta.commandLog, 1)
	if commands[0] != "kick Bob" {
		t.Fatalf("beta got %q, want kick Bob", commands[0])
	}
	assertCommandPlayerLogEmpty(t, alpha.commandLog)
}

// A player who is no longer in the room of the row is refused instead of
// acted on in another room; without a room the action keeps going to the
// newest live session.
func TestPlayerActionRefusesARoomThePlayerLeft(t *testing.T) {
	beta, alpha := twoRoomBobFixture(t, false, true)
	kick := func(query string) *httptest.ResponseRecorder {
		return performCommandPlayerRequest(KickPlayer, http.MethodPost, "/players/:id/kick",
			fmt.Sprintf("/players/%d/kick", beta.playerID)+query, "")
	}

	if response := kick(fmt.Sprintf("?roomId=%d", beta.room.ID)); response.Code != http.StatusConflict ||
		!strings.Contains(response.Body.String(), errPlayerRoomChanged.Error()) {
		t.Fatalf("kick from beta after Bob left status=%d body=%s, want 409 %s", response.Code, response.Body.String(), errPlayerRoomChanged)
	}
	if response := kick("?roomId=abc"); response.Code != http.StatusBadRequest ||
		!strings.Contains(response.Body.String(), "无效的房间ID") {
		t.Fatalf("kick with roomId=abc status=%d body=%s, want 400", response.Code, response.Body.String())
	}
	assertCommandPlayerLogEmpty(t, beta.commandLog)
	assertCommandPlayerLogEmpty(t, alpha.commandLog)
	assertPlayerActionState(t, beta.playerID, false, 0)

	if response := kick(fmt.Sprintf("?roomId=%d", alpha.room.ID)); response.Code != http.StatusOK {
		t.Fatalf("kick from alpha status=%d body=%s", response.Code, response.Body.String())
	}
	if response := kick(""); response.Code != http.StatusOK {
		t.Fatalf("kick without a room status=%d body=%s", response.Code, response.Body.String())
	}
	if commands := waitForCommandPlayerCommands(t, alpha.commandLog, 2); commands[0] != "kick Bob" || commands[1] != "kick Bob" {
		t.Fatalf("alpha got %q, want two kick Bob", commands)
	}
	assertCommandPlayerLogEmpty(t, beta.commandLog)
}
