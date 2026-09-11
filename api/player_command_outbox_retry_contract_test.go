package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

func insertRetryContractParent(t *testing.T, fixture *commandPlayerContractFixture, action, command, reason string, desiredBanned *bool) int64 {
	t.Helper()
	var desired any
	if desiredBanned != nil {
		desired = *desiredBanned
	}
	result, err := db.DB.Exec(`
		INSERT INTO player_command_outbox (
			room_id, player_id, room_name_snapshot, server_type_snapshot,
			player_name, action, command, reason, desired_banned, pid, generation,
			written_bytes, dispatch_outcome, status, attempts, last_error,
			reconciliation_status, sent_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 1, 'known transport failure', '', NULL)
	`, fixture.room.ID, fixture.playerID, fixture.room.Name, fixture.room.ServerType,
		fixture.playerName, action, command, reason, desired, fixture.room.PID,
		fixture.room.ProcessGeneration, playerCommandOutboxDispatchKnownFailure, playerCommandOutboxFailed)
	if err != nil {
		t.Fatalf("insert retry parent: %v", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("read retry parent id: %v", err)
	}
	return id
}

func retryContractRouter(handler gin.HandlerFunc) *gin.Engine {
	router := gin.New()
	router.POST("/player-command-outbox/:id/retry", func(c *gin.Context) {
		c.Set("username", "retry-operator")
		handler(c)
	})
	return router
}

func performRetryContractRequest(router *gin.Engine, id int64, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/player-command-outbox/%d/retry", id), bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestRetryPlayerCommandOutboxCreatesImmutableChildAndUsesCurrentIdentity(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "RetryAlice", false)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist retry process: %v", err)
	}
	// The failed parent belongs to an older runtime identity. Explicit retry is
	// allowed only after the current process identity has been revalidated, and
	// the child must record that current PID/generation.
	oldPID, oldGeneration := fixture.room.PID, fixture.room.ProcessGeneration
	parentID := insertRetryContractParent(t, fixture, "ban", "/ban add RetryAlice old", "new reason", boolPtr(true))
	if _, err := db.DB.Exec(`UPDATE player_command_outbox SET pid = ?, generation = ? WHERE id = ?`, oldPID+1000, oldGeneration+1, parentID); err != nil {
		t.Fatalf("make retry parent stale: %v", err)
	}

	response := performRetryContractRequest(retryContractRouter(RetryPlayerCommandOutbox), parentID,
		`{"confirm":true,"note":"operator verified current isolated runtime"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("retry status=%d body=%s", response.Code, response.Body.String())
	}
	var envelope struct {
		Success bool                    `json:"success"`
		Data    PlayerCommandOutboxItem `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode retry response: %v", err)
	}
	if !envelope.Success || envelope.Data.ID == parentID || envelope.Data.RetryOfID == nil || *envelope.Data.RetryOfID != parentID {
		t.Fatalf("retry response does not identify immutable child: %#v", envelope.Data)
	}
	if envelope.Data.Status != playerCommandOutboxCompleted || envelope.Data.Attempts != 1 ||
		envelope.Data.RetryRequestedBy != "retry-operator" || envelope.Data.RetryNote != "operator verified current isolated runtime" ||
		!envelope.Data.RetryConfirmed || envelope.Data.PID != process.GetPID() || envelope.Data.Generation != process.Generation() {
		t.Fatalf("unexpected retry child: %#v", envelope.Data)
	}
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
	if commands[0] != "/ban add RetryAlice \"new reason\"" {
		t.Fatalf("retry command=%q, want rebuilt current command", commands[0])
	}
	var parentStatus, parentOutcome, parentError string
	var childStatus, childOutcome, childNote, childOperator string
	var childParentID int64
	var childPID int
	var childGeneration int64
	if err := db.DB.QueryRow(`
		SELECT status, dispatch_outcome, last_error FROM player_command_outbox WHERE id = ?
	`, parentID).Scan(&parentStatus, &parentOutcome, &parentError); err != nil {
		t.Fatalf("read immutable parent: %v", err)
	}
	if err := db.DB.QueryRow(`
		SELECT status, dispatch_outcome, retry_of_id, retry_note, retry_requested_by, pid, generation
		FROM player_command_outbox WHERE id = ?
	`, envelope.Data.ID).Scan(&childStatus, &childOutcome, &childParentID, &childNote, &childOperator, &childPID, &childGeneration); err != nil {
		t.Fatalf("read retry child: %v", err)
	}
	if parentStatus != playerCommandOutboxFailed || parentOutcome != playerCommandOutboxDispatchKnownFailure || parentError != "known transport failure" {
		t.Fatalf("parent failure evidence was overwritten: status=%q outcome=%q error=%q", parentStatus, parentOutcome, parentError)
	}
	if childStatus != playerCommandOutboxCompleted || childOutcome != playerCommandOutboxDispatchSent || childParentID != parentID ||
		childNote != "operator verified current isolated runtime" || childOperator != "retry-operator" || childPID != process.GetPID() || uint64(childGeneration) != process.Generation() {
		t.Fatalf("child persistence mismatch: status=%q outcome=%q parent=%d note=%q operator=%q pid=%d generation=%d", childStatus, childOutcome, childParentID, childNote, childOperator, childPID, childGeneration)
	}
	var banned bool
	if err := db.DB.QueryRow(`SELECT is_banned FROM players WHERE id = ?`, fixture.playerID).Scan(&banned); err != nil {
		t.Fatalf("read retried player state: %v", err)
	}
	if !banned {
		t.Fatal("successful ban retry did not persist player state")
	}
}

func TestRetryPlayerCommandOutboxRejectsDuplicateClicksWithoutSecondDispatch(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "RetryDuplicate", false)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist duplicate retry process: %v", err)
	}
	parentID := insertRetryContractParent(t, fixture, "kick", "kick RetryDuplicate", "面板操作", nil)
	router := retryContractRouter(RetryPlayerCommandOutbox)
	body := `{"confirm":true,"note":"retry once"}`
	responses := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := range responses {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			responses[index] = performRetryContractRequest(router, parentID, body)
		}(i)
	}
	wg.Wait()
	successes, conflicts := 0, 0
	for _, response := range responses {
		switch response.Code {
		case http.StatusOK:
			successes++
		case http.StatusConflict:
			conflicts++
		default:
			t.Fatalf("duplicate retry status=%d body=%s", response.Code, response.Body.String())
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("duplicate retry outcomes successes=%d conflicts=%d", successes, conflicts)
	}
	var childCount int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE retry_of_id = ?`, parentID).Scan(&childCount); err != nil {
		t.Fatalf("count retry children: %v", err)
	}
	if childCount != 1 {
		t.Fatalf("retry child count=%d, want 1", childCount)
	}
	var childStatus, childOutcome string
	if err := db.DB.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE retry_of_id = ?`, parentID).Scan(&childStatus, &childOutcome); err != nil {
		t.Fatalf("read duplicate retry child state: %v", err)
	}
	if childStatus != playerCommandOutboxCompleted || childOutcome != playerCommandOutboxDispatchSent {
		t.Fatalf("duplicate retry child status=%q outcome=%q, want completed/sent", childStatus, childOutcome)
	}
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
	if len(commands) != 1 || commands[0] != "kick RetryDuplicate" {
		t.Fatalf("duplicate retry commands=%#v, want one kick", commands)
	}
	assertPlayerActionState(t, fixture.playerID, false, 1)
}

func TestRetryPlayerCommandOutboxRejectsIdentityAndRuntimeChanges(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, fixture *commandPlayerContractFixture, process *utils.Process)
	}{
		{name: "player renamed", mutate: func(t *testing.T, fixture *commandPlayerContractFixture, _ *utils.Process) {
			if _, err := db.DB.Exec(`UPDATE players SET name = 'RetryRenamed' WHERE id = ?`, fixture.playerID); err != nil {
				t.Fatalf("rename retry player: %v", err)
			}
		}},
		{name: "player moved", mutate: func(t *testing.T, fixture *commandPlayerContractFixture, _ *utils.Process) {
			if _, err := db.DB.Exec(`UPDATE players SET room_id = 0 WHERE id = ?`, fixture.playerID); err != nil {
				t.Fatalf("move retry player: %v", err)
			}
		}},
		{name: "room generation changed", mutate: func(t *testing.T, fixture *commandPlayerContractFixture, process *utils.Process) {
			if _, err := db.DB.Exec(`UPDATE rooms SET process_generation = ? WHERE id = ?`, process.Generation()+1, fixture.room.ID); err != nil {
				t.Fatalf("change retry generation: %v", err)
			}
		}},
		{name: "room stopped", mutate: func(t *testing.T, fixture *commandPlayerContractFixture, _ *utils.Process) {
			if _, err := db.DB.Exec(`UPDATE rooms SET status = 'stopped', pid = 0, process_generation = 0 WHERE id = ?`, fixture.room.ID); err != nil {
				t.Fatalf("stop retry room: %v", err)
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "RetryIdentity", false)
			process := fixture.startProcess(t)
			if err := fixture.persistRunningProcess(process); err != nil {
				t.Fatalf("persist identity process: %v", err)
			}
			parentID := insertRetryContractParent(t, fixture, "kick", "kick RetryIdentity", "面板操作", nil)
			test.mutate(t, fixture, process)
			response := performRetryContractRequest(retryContractRouter(RetryPlayerCommandOutbox), parentID,
				`{"confirm":true,"note":"identity check"}`)
			if response.Code != http.StatusConflict {
				t.Fatalf("%s retry status=%d body=%s", test.name, response.Code, response.Body.String())
			}
			var childCount int
			if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE retry_of_id = ?`, parentID).Scan(&childCount); err != nil {
				t.Fatalf("count rejected retry child: %v", err)
			}
			if childCount != 0 {
				t.Fatalf("%s created retry child despite identity mismatch", test.name)
			}
			assertCommandPlayerLogEmpty(t, fixture.commandLog)
		})
	}
}

func TestRetryPlayerCommandOutboxFailsClosedWhenIdentityChangesAfterChildInsert(t *testing.T) {
	tests := []struct {
		name           string
		triggerSQL     string
		assertMutation func(t *testing.T, fixture *commandPlayerContractFixture, process *utils.Process)
	}{
		{
			name: "player renamed after child insert",
			triggerSQL: `
				CREATE TRIGGER retry_identity_race_after_child_insert
				AFTER INSERT ON player_command_outbox
				WHEN NEW.retry_of_id IS NOT NULL
				BEGIN
					UPDATE players SET name = 'RetryChangedAfterChild' WHERE id = NEW.player_id;
				END
			`,
			assertMutation: func(t *testing.T, fixture *commandPlayerContractFixture, _ *utils.Process) {
				var name string
				if err := db.DB.QueryRow(`SELECT name FROM players WHERE id = ?`, fixture.playerID).Scan(&name); err != nil {
					t.Fatalf("read post-child player name: %v", err)
				}
				if name != "RetryChangedAfterChild" {
					t.Fatalf("post-child player name=%q, want trigger mutation", name)
				}
			},
		},
		{
			name: "room generation changed after child insert",
			triggerSQL: `
				CREATE TRIGGER retry_identity_race_after_child_insert
				AFTER INSERT ON player_command_outbox
				WHEN NEW.retry_of_id IS NOT NULL
				BEGIN
					UPDATE rooms SET process_generation = process_generation + 1 WHERE id = NEW.room_id;
				END
			`,
			assertMutation: func(t *testing.T, fixture *commandPlayerContractFixture, process *utils.Process) {
				var generation int64
				if err := db.DB.QueryRow(`SELECT process_generation FROM rooms WHERE id = ?`, fixture.room.ID).Scan(&generation); err != nil {
					t.Fatalf("read post-child room generation: %v", err)
				}
				if generation != int64(process.Generation()+1) {
					t.Fatalf("post-child room generation=%d, want %d", generation, process.Generation()+1)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "RetryAfterChild", false)
			process := fixture.startProcess(t)
			if err := fixture.persistRunningProcess(process); err != nil {
				t.Fatalf("persist post-child race process: %v", err)
			}
			parentID := insertRetryContractParent(t, fixture, "kick", "kick RetryAfterChild", "面板操作", nil)
			if _, err := db.DB.Exec(test.triggerSQL); err != nil {
				t.Fatalf("create post-child identity trigger: %v", err)
			}

			response := performRetryContractRequest(retryContractRouter(RetryPlayerCommandOutbox), parentID,
				`{"confirm":true,"note":"post-child identity check"}`)
			if response.Code != http.StatusConflict {
				t.Fatalf("post-child identity retry status=%d body=%s", response.Code, response.Body.String())
			}
			var childID int64
			if err := db.DB.QueryRow(`SELECT id FROM player_command_outbox WHERE retry_of_id = ?`, parentID).Scan(&childID); err != nil {
				t.Fatalf("read post-child retry id: %v", err)
			}
			var childStatus, childOutcome, childError string
			var childWritten int
			var childSentAt sql.NullString
			var childParentID int64
			if err := db.DB.QueryRow(`
				SELECT status, dispatch_outcome, written_bytes, sent_at, last_error, retry_of_id
				FROM player_command_outbox WHERE id = ?
			`, childID).Scan(&childStatus, &childOutcome, &childWritten, &childSentAt, &childError, &childParentID); err != nil {
				t.Fatalf("read post-child retry state: %v", err)
			}
			if childStatus != playerCommandOutboxFailed || childOutcome != playerCommandOutboxDispatchKnownFailure ||
				childWritten != 0 || childSentAt.Valid || childParentID != parentID || !strings.Contains(childError, "不匹配") {
				t.Fatalf("post-child retry was not recorded as zero-byte known failure: status=%q outcome=%q written=%d sent=%v parent=%d error=%q", childStatus, childOutcome, childWritten, childSentAt.Valid, childParentID, childError)
			}

			var parentStatus, parentOutcome, parentError string
			if err := db.DB.QueryRow(`
				SELECT status, dispatch_outcome, last_error FROM player_command_outbox WHERE id = ?
			`, parentID).Scan(&parentStatus, &parentOutcome, &parentError); err != nil {
				t.Fatalf("read post-child parent state: %v", err)
			}
			if parentStatus != playerCommandOutboxFailed || parentOutcome != playerCommandOutboxDispatchKnownFailure || parentError != "known transport failure" {
				t.Fatalf("post-child race overwrote parent evidence: status=%q outcome=%q error=%q", parentStatus, parentOutcome, parentError)
			}
			assertCommandPlayerLogEmpty(t, fixture.commandLog)
			test.assertMutation(t, fixture, process)
		})
	}
}

func TestRetryPlayerCommandOutboxRejectsUncertainWrittenOrResolvedParents(t *testing.T) {
	tests := []struct {
		name       string
		status     string
		outcome    string
		written    int
		sent       any
		resolution string
	}{
		{name: "uncertain", status: playerCommandOutboxUncertain, outcome: playerCommandOutboxDispatchUnknown},
		{name: "local persist failed", status: playerCommandOutboxLocalPersistFailed, outcome: playerCommandOutboxDispatchLocalPersisted, written: 5, sent: "2026-08-29 01:02:03"},
		{name: "partial write", status: playerCommandOutboxFailed, outcome: playerCommandOutboxDispatchKnownFailure, written: 1},
		{name: "sent evidence", status: playerCommandOutboxFailed, outcome: playerCommandOutboxDispatchKnownFailure, sent: "2026-08-29 01:02:03"},
		{name: "reconciled", status: playerCommandOutboxFailed, outcome: playerCommandOutboxDispatchKnownFailure, resolution: PlayerCommandOutboxResolutionDeferred},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "RetryBlocked", false)
			process := fixture.startProcess(t)
			if err := fixture.persistRunningProcess(process); err != nil {
				t.Fatalf("persist blocked retry process: %v", err)
			}
			result, err := db.DB.Exec(`
				INSERT INTO player_command_outbox (
					room_id, player_id, room_name_snapshot, server_type_snapshot,
					player_name, action, command, reason, desired_banned, pid, generation,
					written_bytes, dispatch_outcome, status, attempts, last_error,
					reconciliation_status, sent_at
				) VALUES (?, ?, ?, ?, ?, 'kick', 'kick RetryBlocked', '', NULL, ?, ?, ?, ?, ?, 1, 'blocked', ?, ?)
			`, fixture.room.ID, fixture.playerID, fixture.room.Name, fixture.room.ServerType,
				fixture.playerName, process.GetPID(), process.Generation(), test.written,
				test.outcome, test.status, test.resolution, test.sent)
			if err != nil {
				t.Fatalf("insert blocked parent: %v", err)
			}
			parentID, err := result.LastInsertId()
			if err != nil {
				t.Fatalf("read blocked parent id: %v", err)
			}
			response := performRetryContractRequest(retryContractRouter(RetryPlayerCommandOutbox), parentID,
				`{"confirm":true,"note":"must not replay"}`)
			if response.Code != http.StatusConflict {
				t.Fatalf("%s retry status=%d body=%s", test.name, response.Code, response.Body.String())
			}
			var childCount int
			if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE retry_of_id = ?`, parentID).Scan(&childCount); err != nil {
				t.Fatalf("count blocked retry children: %v", err)
			}
			if childCount != 0 {
				t.Fatalf("%s created retry child", test.name)
			}
			assertCommandPlayerLogEmpty(t, fixture.commandLog)
		})
	}
}

func TestRetryPlayerCommandOutboxRequiresExplicitConfirmationAndNote(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "RetryConfirmation", false)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist confirmation process: %v", err)
	}
	parentID := insertRetryContractParent(t, fixture, "kick", "kick RetryConfirmation", "面板操作", nil)
	router := retryContractRouter(RetryPlayerCommandOutbox)
	for _, body := range []string{
		`{"confirm":false,"note":"not confirmed"}`,
		`{"confirm":true}`,
		`{"confirm":true,"note":"line\nfeed"}`,
	} {
		response := performRetryContractRequest(router, parentID, body)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid confirmation body=%s status=%d response=%s", body, response.Code, response.Body.String())
		}
	}
	var childCount int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE retry_of_id = ?`, parentID).Scan(&childCount); err != nil {
		t.Fatalf("count confirmation retry children: %v", err)
	}
	if childCount != 0 {
		t.Fatal("invalid confirmation created retry child")
	}
	assertCommandPlayerLogEmpty(t, fixture.commandLog)
}

func TestRetryPlayerCommandOutboxSupportsKickAndUnbanFinalizers(t *testing.T) {
	for _, test := range []struct {
		name          string
		action        string
		command       string
		desired       *bool
		initialBanned bool
		wantBanned    bool
		wantActivity  string
	}{
		{name: "kick", action: "kick", command: "kick RetryAction", desired: nil, wantActivity: models.ActivityTypePlayerKick},
		{name: "unban", action: "unban", command: "/ban del 42", desired: boolPtr(false), initialBanned: true, wantBanned: false, wantActivity: models.ActivityTypePlayerUnban},
	} {
		t.Run(test.name, func(t *testing.T) {
			playerStatus := "online"
			if test.action == "unban" {
				// Real TShock unban requests commonly target a player that was
				// kicked by the preceding ban and is now offline.
				playerStatus = "offline"
			}
			fixture := newCommandPlayerContractFixture(t, "tshock", playerStatus, "RetryAction", test.initialBanned)
			process := fixture.startProcess(t)
			if err := fixture.persistRunningProcess(process); err != nil {
				t.Fatalf("persist action process: %v", err)
			}
			if test.action == "unban" {
				player, err := getPlayerActionTargetByID(fixture.playerID)
				if err != nil {
					t.Fatalf("load unban retry player: %v", err)
				}
				if err := persistTShockBanTicketMappings(player, []tshockPlayerBanTicket{
					commandPlayerTShockTicketSnapshot(t, fixture, 42),
				}); err != nil {
					t.Fatalf("persist unban retry durable ticket: %v", err)
				}
			}
			parentID := insertRetryContractParent(t, fixture, test.action, test.command, "面板操作", test.desired)
			response := performRetryContractRequest(retryContractRouter(RetryPlayerCommandOutbox), parentID,
				`{"confirm":true,"note":"action finalizer check"}`)
			if response.Code != http.StatusOK {
				t.Fatalf("%s retry status=%d body=%s", test.name, response.Code, response.Body.String())
			}
			commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
			if commands[0] != test.command {
				t.Fatalf("%s command=%q want=%q", test.name, commands[0], test.command)
			}
			assertPlayerActionState(t, fixture.playerID, test.wantBanned, 1)
			if got := playerActionActivityCount(t, fixture.playerName, test.wantActivity); got != 1 {
				t.Fatalf("%s activity count=%d want=1", test.name, got)
			}
		})
	}
}

func TestRetryPlayerCommandOutboxRejectsMalformedParentStateWithoutMutation(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "RetryMalformed", false)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist malformed retry process: %v", err)
	}
	parentID := insertRetryContractParent(t, fixture, "kick", "kick RetryMalformed", "面板操作", nil)
	if _, err := db.DB.Exec(`UPDATE player_command_outbox SET dispatch_outcome = ? WHERE id = ?`, playerCommandOutboxDispatchSent, parentID); err != nil {
		t.Fatalf("corrupt retry parent state: %v", err)
	}
	response := performRetryContractRequest(retryContractRouter(RetryPlayerCommandOutbox), parentID,
		`{"confirm":true,"note":"malformed"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "conflicts") {
		t.Fatalf("malformed parent response status=%d body=%s", response.Code, response.Body.String())
	}
	assertCommandPlayerLogEmpty(t, fixture.commandLog)
}

func boolPtr(value bool) *bool { return &value }
