package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"
)

func createLateAckUnbanContract(t *testing.T, name string, siblingTicket bool) (*commandPlayerContractFixture, int64) {
	t.Helper()
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", name, true)
	if siblingTicket {
		addCommandPlayerTShockTicket(t, fixture, 43, "uuid:"+strings.ToLower(name))
	}
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist late-ack process: %v", err)
	}
	verifyTShockBanTicketRuntime = func(context.Context, int, int) error {
		return errors.New("contract ACK has not arrived yet")
	}
	response := performCommandPlayerRequest(
		UnbanPlayer,
		"POST",
		"/players/:id/unban",
		fmt.Sprintf("/players/%d/unban", fixture.playerID),
		"",
	)
	if response.Code != 503 {
		t.Fatalf("late-ack seed status=%d body=%s", response.Code, response.Body.String())
	}
	var id int64
	if err := db.DB.QueryRow(`
		SELECT id FROM player_command_outbox
		WHERE room_id = ? AND player_id = ? AND action = 'unban'
		ORDER BY id DESC LIMIT 1
	`, fixture.room.ID, fixture.playerID).Scan(&id); err != nil {
		t.Fatalf("read late-ack outbox id: %v", err)
	}
	return fixture, id
}

func expireCommandPlayerTShockTicket(t *testing.T, fixture *commandPlayerContractFixture, ticket int) {
	t.Helper()
	database, err := sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
	if err != nil {
		t.Fatalf("open TShock database for late ACK: %v", err)
	}
	defer database.Close()
	if _, err := database.Exec(`UPDATE PlayerBans SET Expiration = ? WHERE TicketNumber = ?`, currentTShockTicks()-1, ticket); err != nil {
		t.Fatalf("expire late-ACK ticket #%d: %v", ticket, err)
	}
}

func TestRecoverTShockUnbanLateAckFinalizesLocallyWithoutReplay(t *testing.T) {
	fixture, outboxID := createLateAckUnbanContract(t, "LateAckApplied", false)
	expireCommandPlayerTShockTicket(t, fixture, 42)

	result, err := recoverTShockUnbanOutbox(outboxID, "contract-operator", "late ACK observed")
	if err != nil {
		t.Fatalf("recover late ACK: %v", err)
	}
	if !result.PlayerStateFinalized {
		t.Fatal("last durable ticket did not finalize player state")
	}
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
	if len(commands) != 1 || commands[0] != "/ban del 42" {
		t.Fatalf("late-ACK recovery replayed or changed command: %#v", commands)
	}
	assertPlayerActionState(t, fixture.playerID, false, 1)
	if got := playerActionActivityCount(t, fixture.playerName, models.ActivityTypePlayerUnban); got != 1 {
		t.Fatalf("late-ACK unban activity count=%d, want 1", got)
	}
	var status, outcome, reconciliation string
	if err := db.DB.QueryRow(`
		SELECT status, dispatch_outcome, reconciliation_status
		FROM player_command_outbox WHERE id = ?
	`, outboxID).Scan(&status, &outcome, &reconciliation); err != nil {
		t.Fatalf("read recovered outbox: %v", err)
	}
	if status != playerCommandOutboxCompleted || outcome != playerCommandOutboxDispatchSent ||
		reconciliation != PlayerCommandOutboxResolutionConfirmedApplied {
		t.Fatalf("recovered outbox status=%q outcome=%q reconciliation=%q", status, outcome, reconciliation)
	}
}

func TestRecoverTShockUnbanLateAckRejectsActiveTicket(t *testing.T) {
	fixture, outboxID := createLateAckUnbanContract(t, "LateAckActive", false)
	if _, err := recoverTShockUnbanOutbox(outboxID, "contract-operator", "ticket is still active"); err == nil || !strings.Contains(err.Error(), "仍处于活跃") {
		t.Fatalf("active late-ACK recovery error=%v", err)
	}
	assertPlayerActionState(t, fixture.playerID, true, 0)
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
	if len(commands) != 1 {
		t.Fatalf("active-ticket recovery replayed command: %#v", commands)
	}
}

func TestRecoverTShockUnbanLateAckRejectsMetadataDriftAndLaterIntent(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(t *testing.T, fixture *commandPlayerContractFixture, outboxID int64)
		want   string
	}{
		{
			name: "metadata drift",
			mutate: func(t *testing.T, fixture *commandPlayerContractFixture, _ int64) {
				database, err := sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
				if err != nil {
					t.Fatalf("open drift database: %v", err)
				}
				defer database.Close()
				if _, err := database.Exec(`UPDATE PlayerBans SET Reason = 'replacement', Expiration = ? WHERE TicketNumber = 42`, currentTShockTicks()-1); err != nil {
					t.Fatalf("drift late-ACK metadata: %v", err)
				}
			},
			want: "metadata",
		},
		{
			name: "later ban intent",
			mutate: func(t *testing.T, fixture *commandPlayerContractFixture, _ int64) {
				expireCommandPlayerTShockTicket(t, fixture, 42)
				if _, err := db.DB.Exec(`
					INSERT INTO player_command_outbox (
						room_id, player_id, room_name_snapshot, server_type_snapshot,
						player_name, action, command, reason, desired_banned,
						pid, generation, written_bytes, dispatch_outcome, status, attempts,
						sent_at, resolved_at
					) VALUES (?, ?, ?, 'tshock', ?, 'ban', '/ban add LateAckSuperseded',
						'new ban', 1, 1, 1, 32, 'sent', 'completed', 1,
						CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
				`, fixture.room.ID, fixture.playerID, fixture.room.Name, fixture.playerName); err != nil {
					t.Fatalf("insert later ban intent: %v", err)
				}
			},
			want: "更新的 ban/unban",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, outboxID := createLateAckUnbanContract(t, "LateAckSuperseded", false)
			test.mutate(t, fixture, outboxID)
			if _, err := recoverTShockUnbanOutbox(outboxID, "contract-operator", test.name); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("%s recovery error=%v", test.name, err)
			}
			assertPlayerActionState(t, fixture.playerID, true, 0)
			commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
			if len(commands) != 1 {
				t.Fatalf("%s replayed command: %#v", test.name, commands)
			}
		})
	}
}

func TestRecoverTShockUnbanLateAckDoesNotClearPlayerWithUnresolvedSibling(t *testing.T) {
	fixture, outboxID := createLateAckUnbanContract(t, "LateAckSibling", true)
	expireCommandPlayerTShockTicket(t, fixture, 42)
	result, err := recoverTShockUnbanOutbox(outboxID, "contract-operator", "first sibling ACK")
	if err != nil {
		t.Fatalf("recover first sibling: %v", err)
	}
	if result.PlayerStateFinalized {
		t.Fatal("one expired sibling cleared the whole player ban")
	}
	assertPlayerActionState(t, fixture.playerID, true, 0)
	var unresolved int
	if err := db.DB.QueryRow(`
		SELECT COUNT(*) FROM player_tshock_ban_tickets
		WHERE room_id = ? AND player_id = ? AND resolved_at IS NULL
	`, fixture.room.ID, fixture.playerID).Scan(&unresolved); err != nil {
		t.Fatalf("count unresolved sibling mappings: %v", err)
	}
	if unresolved != 1 {
		t.Fatalf("unresolved sibling mappings=%d, want 1", unresolved)
	}
}

func TestRecoverTShockUnbanLateAckConcurrentWorkersFinalizeOnce(t *testing.T) {
	fixture, outboxID := createLateAckUnbanContract(t, "LateAckConcurrent", false)
	expireCommandPlayerTShockTicket(t, fixture, 42)

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for index := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = recoverTShockUnbanOutbox(outboxID, fmt.Sprintf("worker-%d", i), "concurrent late ACK")
		}(index)
	}
	wg.Wait()
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent recovery successes=%d errors=%v", successes, errs)
	}
	assertPlayerActionState(t, fixture.playerID, false, 1)
}

func TestRecoverTShockUnbanLateAckRejectsReplacementDatabaseWithCopiedTicket(t *testing.T) {
	fixture, outboxID := createLateAckUnbanContract(t, "LateAckReplacementDB", false)
	original := commandPlayerTShockTicketSnapshot(t, fixture, 42)
	databasePath := commandPlayerTShockDatabasePath(fixture)
	if err := os.Rename(databasePath, databasePath+".replaced"); err != nil {
		t.Fatalf("replace TShock database fixture: %v", err)
	}
	seedCommandPlayerTShockDatabase(t, fixture.room.ID)
	replacement, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatalf("open replacement TShock database: %v", err)
	}
	if _, err := replacement.Exec(`
		UPDATE PlayerBans
		SET Identifier = ?, Reason = ?, BanningUser = ?, Date = ?, Expiration = ?
		WHERE TicketNumber = 42
	`, original.Identifier, original.Reason, original.BanningUser, original.Date, currentTShockTicks()-1); err != nil {
		replacement.Close()
		t.Fatalf("copy ticket metadata into replacement database: %v", err)
	}
	if err := replacement.Close(); err != nil {
		t.Fatalf("close replacement TShock database: %v", err)
	}
	if _, err := recoverTShockUnbanOutbox(outboxID, "contract-operator", "replacement DB must fail"); err == nil || !strings.Contains(err.Error(), "数据库身份") {
		t.Fatalf("replacement database recovery error=%v", err)
	}
	assertPlayerActionState(t, fixture.playerID, true, 0)
	if commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1); len(commands) != 1 {
		t.Fatalf("replacement database recovery replayed command: %#v", commands)
	}
}

func TestRecoverTShockUnbanLateAckRejectsPlayerIdentityDrift(t *testing.T) {
	fixture, outboxID := createLateAckUnbanContract(t, "LateAckIdentity", false)
	expireCommandPlayerTShockTicket(t, fixture, 42)
	if _, err := db.DB.Exec(`UPDATE players SET name = 'LateAckRenamed' WHERE id = ?`, fixture.playerID); err != nil {
		t.Fatalf("rename late-ACK player: %v", err)
	}
	if _, err := recoverTShockUnbanOutbox(outboxID, "contract-operator", "identity drift must fail"); err == nil || !strings.Contains(err.Error(), "identity") {
		t.Fatalf("player identity drift recovery error=%v", err)
	}
	assertPlayerActionState(t, fixture.playerID, true, 0)
}

func TestReconcilePlayerCommandOutboxRecoversVerifiedTShockLateAck(t *testing.T) {
	fixture, _ := createLateAckUnbanContract(t, "LateAckStartup", false)
	expireCommandPlayerTShockTicket(t, fixture, 42)
	panelPath := filepath.Join(filepath.Dir(fixture.commandLog), "panel.db")
	if err := db.Close(); err != nil {
		t.Fatalf("close panel DB before restart recovery: %v", err)
	}
	if err := db.Init(panelPath); err != nil {
		t.Fatalf("reopen panel DB for restart recovery: %v", err)
	}
	roomStorage = storage.NewSQLiteRoomStorage(db.DB)
	report, err := ReconcilePlayerCommandOutbox()
	if err != nil {
		t.Fatalf("startup late-ACK reconciliation: %v", err)
	}
	if report.RecoveredLateAck != 1 || report.DeferredLateAck != 0 || report.LocalPersistFailed != 0 {
		t.Fatalf("startup late-ACK report=%+v", report)
	}
	assertPlayerActionState(t, fixture.playerID, false, 1)
	if commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1); len(commands) != 1 {
		t.Fatalf("startup late-ACK recovery replayed command: %#v", commands)
	}
}

func TestRecoverPlayerCommandOutboxEndpointUsesVerifiedLocalFinalizer(t *testing.T) {
	fixture, outboxID := createLateAckUnbanContract(t, "LateAckEndpoint", false)
	expireCommandPlayerTShockTicket(t, fixture, 42)
	router := gin.New()
	router.POST("/player-command-outbox/:id/recover", func(c *gin.Context) {
		c.Set("username", "endpoint-operator")
		RecoverPlayerCommandOutbox(c)
	})
	request := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/player-command-outbox/%d/recover", outboxID),
		strings.NewReader(`{"confirm":true,"note":"verified through TShock DB"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("recover endpoint status=%d body=%s", response.Code, response.Body.String())
	}
	assertPlayerActionState(t, fixture.playerID, false, 1)
}
