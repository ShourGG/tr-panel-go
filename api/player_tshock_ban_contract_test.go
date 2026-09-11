package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"terraria-panel/config"
	"terraria-panel/db"
)

func commandPlayerTShockDatabasePath(fixture *commandPlayerContractFixture) string {
	return filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", fixture.room.ID), "tshock", "tshock.sqlite")
}

func addCommandPlayerTShockTicket(t *testing.T, fixture *commandPlayerContractFixture, number int, identifier string) {
	t.Helper()
	database, err := sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
	if err != nil {
		t.Fatalf("open command/player TShock database: %v", err)
	}
	defer database.Close()
	var date, expiration int64
	if err := database.QueryRow("SELECT Date, Expiration FROM PlayerBans WHERE TicketNumber = 42").Scan(&date, &expiration); err != nil {
		t.Fatalf("read command/player anchor ticket: %v", err)
	}
	if _, err := database.Exec(`
		INSERT INTO PlayerBans (TicketNumber, Identifier, Reason, BanningUser, Date, Expiration)
		VALUES (?, ?, 'contract', 'QA', ?, ?)
	`, number, identifier, date, expiration); err != nil {
		t.Fatalf("insert command/player sibling ticket: %v", err)
	}
}

func addCommandPlayerTShockUser(t *testing.T, fixture *commandPlayerContractFixture, username, uuid string) {
	t.Helper()
	database, err := sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
	if err != nil {
		t.Fatalf("open command/player TShock database for user: %v", err)
	}
	defer database.Close()
	if _, err := database.Exec(`
		INSERT INTO Users (Username, UUID, Usergroup, KnownIPs)
		VALUES (?, ?, 'default', ?)
	`, username, uuid, `["127.0.0.1"]`); err != nil {
		t.Fatalf("insert command/player TShock user %q: %v", username, err)
	}
}

func TestFindActiveTShockBanTicketsClustersUUIDWithDirectIdentity(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "ClusteredPlayer", true)
	addCommandPlayerTShockTicket(t, fixture, 43, "uuid:clustered-player")

	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("load clustered player: %v", err)
	}
	tickets, err := findActiveTShockBanTickets(player)
	if err != nil {
		t.Fatalf("resolve clustered tickets: %v", err)
	}
	if len(tickets) != 2 || tickets[0] != 42 || tickets[1] != 43 {
		t.Fatalf("resolved tickets=%v, want [42 43]", tickets)
	}
}

func TestFindActiveTShockBanTicketsFailsClosedOnMixedPlayerCluster(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "ClusteredPlayer", true)
	addCommandPlayerTShockTicket(t, fixture, 43, "ip:198.51.100.43")

	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("load ambiguous player: %v", err)
	}
	if _, err := findActiveTShockBanTickets(player); !errors.Is(err, errPlayerTShockBanTicketsAmbiguous) {
		t.Fatalf("ambiguous cluster error=%v, want %v", err, errPlayerTShockBanTicketsAmbiguous)
	}
}

func TestFindActiveTShockBanTicketsBindsAccountTicketToUniqueUUIDUser(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "AccountBoundPlayer", true)
	addCommandPlayerTShockTicket(t, fixture, 43, "uuid:account-uuid")
	addCommandPlayerTShockTicket(t, fixture, 44, "acc:qa-account")
	addCommandPlayerTShockUser(t, fixture, "qa-account", "account-uuid")

	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("load account-bound player: %v", err)
	}
	tickets, err := findActiveTShockBanTickets(player)
	if err != nil {
		t.Fatalf("resolve account-bound tickets: %v", err)
	}
	if len(tickets) != 3 || tickets[0] != 42 || tickets[1] != 43 || tickets[2] != 44 {
		t.Fatalf("resolved account-bound tickets=%v, want [42 43 44]", tickets)
	}
}

func TestFindActiveTShockBanTicketsRejectsAccountTicketWithMismatchedUUIDUser(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "AccountMismatchPlayer", true)
	addCommandPlayerTShockTicket(t, fixture, 43, "uuid:actual-player-uuid")
	addCommandPlayerTShockTicket(t, fixture, 44, "acc:qa-account")
	addCommandPlayerTShockUser(t, fixture, "qa-account", "different-player-uuid")

	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("load account-mismatch player: %v", err)
	}
	if _, err := findActiveTShockBanTickets(player); !errors.Is(err, errPlayerTShockBanTicketsAmbiguous) {
		t.Fatalf("account mismatch error=%v, want %v", err, errPlayerTShockBanTicketsAmbiguous)
	}
}

func TestFindActiveTShockBanTicketsRejectsAccountTicketWithoutUniqueUUIDSibling(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "AccountNoUUIDPlayer", true)
	addCommandPlayerTShockTicket(t, fixture, 43, "acc:qa-account")
	addCommandPlayerTShockUser(t, fixture, "qa-account", "account-uuid")

	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("load account-without-uuid player: %v", err)
	}
	if _, err := findActiveTShockBanTickets(player); !errors.Is(err, errPlayerTShockBanTicketsAmbiguous) {
		t.Fatalf("account without UUID error=%v, want %v", err, errPlayerTShockBanTicketsAmbiguous)
	}
}

func commandPlayerTShockTicketSnapshot(t *testing.T, fixture *commandPlayerContractFixture, number int) tshockPlayerBanTicket {
	t.Helper()
	database, err := sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
	if err != nil {
		t.Fatalf("open command/player TShock database for snapshot: %v", err)
	}
	defer database.Close()
	var ticket tshockPlayerBanTicket
	if err := database.QueryRow(`
		SELECT TicketNumber, Identifier, Reason, BanningUser, Date
		FROM PlayerBans WHERE TicketNumber = ?
	`, number).Scan(&ticket.Number, &ticket.Identifier, &ticket.Reason, &ticket.BanningUser, &ticket.Date); err != nil {
		t.Fatalf("read command/player TShock ticket #%d: %v", number, err)
	}
	return ticket
}

func TestFindActiveTShockBanTicketsUsesDurableIdentityAfterPlayerIPChanges(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "DurableIdentityPlayer", true)
	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("load durable-identity player: %v", err)
	}
	if err := persistTShockBanTicketMappings(player, []tshockPlayerBanTicket{commandPlayerTShockTicketSnapshot(t, fixture, 42)}); err != nil {
		t.Fatalf("persist durable ticket identity: %v", err)
	}
	if _, err := db.DB.Exec("UPDATE players SET ip = ? WHERE id = ?", "198.51.100.77", fixture.playerID); err != nil {
		t.Fatalf("change panel player IP: %v", err)
	}
	player, err = getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("reload durable-identity player: %v", err)
	}
	tickets, err := findActiveTShockBanTickets(player)
	if err != nil {
		t.Fatalf("resolve durable ticket after IP change: %v", err)
	}
	if len(tickets) != 1 || tickets[0] != 42 {
		t.Fatalf("durable tickets=%v, want [42]", tickets)
	}
}

func TestFindActiveTShockBanTicketsRejectsDurableMetadataDrift(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "DurableDriftPlayer", true)
	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("load durable-drift player: %v", err)
	}
	if err := persistTShockBanTicketMappings(player, []tshockPlayerBanTicket{commandPlayerTShockTicketSnapshot(t, fixture, 42)}); err != nil {
		t.Fatalf("persist durable drift identity: %v", err)
	}
	database, err := sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
	if err != nil {
		t.Fatalf("open TShock database for metadata drift: %v", err)
	}
	if _, err := database.Exec("UPDATE PlayerBans SET Reason = ? WHERE TicketNumber = ?", "tampered", 42); err != nil {
		database.Close()
		t.Fatalf("tamper TShock ticket metadata: %v", err)
	}
	database.Close()
	if _, err := db.DB.Exec("UPDATE players SET ip = ? WHERE id = ?", "198.51.100.88", fixture.playerID); err != nil {
		t.Fatalf("change drift player IP: %v", err)
	}
	player, err = getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("reload durable-drift player: %v", err)
	}
	if _, err := findActiveTShockBanTickets(player); !errors.Is(err, errPlayerTShockBanTicketsAmbiguous) {
		t.Fatalf("metadata drift error=%v, want %v", err, errPlayerTShockBanTicketsAmbiguous)
	}
}

func TestFindActiveTShockBanTicketsUpgradesLegacySnapshotWhenDirectIdentityStillMatches(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "LegacyIdentityPlayer", true)
	snapshot := commandPlayerTShockTicketSnapshot(t, fixture, 42)
	if _, err := db.DB.Exec(`
		INSERT INTO player_tshock_ban_tickets (
			room_id, player_id, ticket_number, identifier, reason, banning_user,
			ban_date, database_identity
		) VALUES (?, ?, ?, ?, ?, ?, ?, '')
	`, fixture.room.ID, fixture.playerID, snapshot.Number, snapshot.Identifier,
		snapshot.Reason, snapshot.BanningUser, snapshot.Date); err != nil {
		t.Fatalf("seed legacy durable identity: %v", err)
	}
	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil {
		t.Fatalf("load legacy identity player: %v", err)
	}
	tickets, err := findActiveTShockBanTickets(player)
	if err != nil {
		t.Fatalf("upgrade legacy durable identity: %v", err)
	}
	if len(tickets) != 1 || tickets[0] != 42 {
		t.Fatalf("legacy durable tickets=%v, want [42]", tickets)
	}
	var identity string
	if err := db.DB.QueryRow(`
		SELECT database_identity FROM player_tshock_ban_tickets
		WHERE room_id = ? AND ticket_number = 42
	`, fixture.room.ID).Scan(&identity); err != nil {
		t.Fatalf("read upgraded database identity: %v", err)
	}
	if strings.TrimSpace(identity) == "" {
		t.Fatal("legacy durable ticket database identity was not upgraded")
	}
}

func TestMarkTShockBanTicketResolvedIsIdempotentAndRoomScoped(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "ResolvedTicketPlayer", true)
	if _, err := db.DB.Exec(`
		INSERT INTO player_tshock_ban_tickets (
			room_id, player_id, ticket_number, identifier, reason, banning_user, ban_date
		) VALUES (?, ?, 42, 'uuid:resolved-ticket', 'contract', 'QA', 42)
	`, fixture.room.ID, fixture.playerID); err != nil {
		t.Fatalf("seed durable ticket: %v", err)
	}
	if err := markTShockBanTicketResolved(fixture.room.ID, 42); err != nil {
		t.Fatalf("mark durable ticket resolved: %v", err)
	}
	var first sql.NullString
	if err := db.DB.QueryRow(`
		SELECT resolved_at FROM player_tshock_ban_tickets
		WHERE room_id = ? AND ticket_number = 42
	`, fixture.room.ID).Scan(&first); err != nil {
		t.Fatalf("read resolved durable ticket: %v", err)
	}
	if !first.Valid || first.String == "" {
		t.Fatal("resolved durable ticket has empty resolved_at")
	}
	if err := markTShockBanTicketResolved(fixture.room.ID, 42); err != nil {
		t.Fatalf("repeat mark durable ticket resolved: %v", err)
	}
	var second sql.NullString
	if err := db.DB.QueryRow(`
		SELECT resolved_at FROM player_tshock_ban_tickets
		WHERE room_id = ? AND ticket_number = 42
	`, fixture.room.ID).Scan(&second); err != nil {
		t.Fatalf("read repeated resolved durable ticket: %v", err)
	}
	if !second.Valid || second.String != first.String {
		t.Fatalf("idempotent resolved_at changed: first=%q second=%q", first.String, second.String)
	}
	if err := markTShockBanTicketResolved(fixture.room.ID+1, 42); err != nil {
		t.Fatalf("mark missing room ticket should be harmless: %v", err)
	}
	var otherRoomResolved sql.NullString
	if err := db.DB.QueryRow(`
		SELECT resolved_at FROM player_tshock_ban_tickets
		WHERE room_id = ? AND ticket_number = 42
	`, fixture.room.ID).Scan(&otherRoomResolved); err != nil {
		t.Fatalf("re-read room-scoped ticket: %v", err)
	}
	if !otherRoomResolved.Valid || otherRoomResolved.String != first.String {
		t.Fatalf("room-scoped ticket changed after missing-room mark: %#v", otherRoomResolved)
	}
}

func TestUnbanPlayerDispatchesEveryTShockTicketForOfflinePlayer(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OfflineBannedPlayer", true)
	addCommandPlayerTShockTicket(t, fixture, 43, "uuid:offline-banned-player")
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist offline unban process: %v", err)
	}

	response := performCommandPlayerRequest(
		UnbanPlayer,
		"POST",
		"/players/:id/unban",
		fmt.Sprintf("/players/%d/unban", fixture.playerID),
		"",
	)
	if response.Code != 200 {
		t.Fatalf("offline unban status=%d body=%s", response.Code, response.Body.String())
	}
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 2)
	if len(commands) < 2 || commands[0] != "/ban del 42" || commands[1] != "/ban del 43" {
		t.Fatalf("offline unban commands=%v, want [/ban del 42 /ban del 43]", commands)
	}
	assertPlayerActionState(t, fixture.playerID, false, 1)
	var completed int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE action = 'unban' AND status = ?`, playerCommandOutboxCompleted).Scan(&completed); err != nil {
		t.Fatalf("count completed unban outbox rows: %v", err)
	}
	if completed != 2 {
		t.Fatalf("completed unban rows=%d, want 2", completed)
	}
	var resolved int
	if err := db.DB.QueryRow(`
		SELECT COUNT(*) FROM player_tshock_ban_tickets
		WHERE room_id = ? AND player_id = ? AND resolved_at IS NOT NULL
	`, fixture.room.ID, fixture.playerID).Scan(&resolved); err != nil {
		t.Fatalf("count resolved durable tickets: %v", err)
	}
	if resolved != 2 {
		t.Fatalf("resolved durable tickets=%d, want 2", resolved)
	}
}

func TestUnbanPlayerKeepsBannedStateWhenRuntimeAcknowledgementIsUncertain(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "AckUncertainPlayer", true)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist uncertain-ack process: %v", err)
	}
	oldVerifier := verifyTShockBanTicketRuntime
	verifyTShockBanTicketRuntime = func(context.Context, int, int) error {
		return errors.New("test runtime did not emit a ban-del acknowledgement")
	}
	t.Cleanup(func() { verifyTShockBanTicketRuntime = oldVerifier })

	response := performCommandPlayerRequest(
		UnbanPlayer,
		"POST",
		"/players/:id/unban",
		fmt.Sprintf("/players/%d/unban", fixture.playerID),
		"",
	)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "acknowledgement is uncertain") {
		t.Fatalf("uncertain runtime ack status=%d body=%s", response.Code, response.Body.String())
	}
	assertPlayerActionState(t, fixture.playerID, true, 0)
	var status, outcome string
	if err := db.DB.QueryRow(`
		SELECT status, dispatch_outcome FROM player_command_outbox
		WHERE action = 'unban' ORDER BY id DESC LIMIT 1
	`).Scan(&status, &outcome); err != nil {
		t.Fatalf("read uncertain unban outbox: %v", err)
	}
	if status != playerCommandOutboxLocalPersistFailed || outcome != playerCommandOutboxDispatchLocalPersisted {
		t.Fatalf("uncertain unban outbox status=%q outcome=%q, want local_persist_failed/local_persist_failed", status, outcome)
	}
}

func TestWaitForTShockBanTicketResolutionAcceptsAlreadyExpiredTicket(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "ExpiredTicketPlayer", true)
	database, err := sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
	if err != nil {
		t.Fatalf("open expired-ticket TShock database: %v", err)
	}
	defer database.Close()
	if _, err := database.Exec(`
		UPDATE PlayerBans SET Expiration = ? WHERE TicketNumber = 42
	`, currentTShockTicks()-1); err != nil {
		t.Fatalf("expire TShock ticket fixture: %v", err)
	}
	if err := waitForTShockBanTicketResolution(context.Background(), fixture.room.ID, 42); err != nil {
		t.Fatalf("expired TShock ticket was not accepted: %v", err)
	}
}

func TestRemoveTShockBanDoesNotClaimSQLiteOnlySuccessWhileRoomIsRunning(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "RuntimeCachePlayer", true)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist runtime-cache process: %v", err)
	}
	database, err := sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
	if err != nil {
		t.Fatalf("open runtime-cache database: %v", err)
	}
	var before int64
	if err := database.QueryRow("SELECT Expiration FROM PlayerBans WHERE TicketNumber = 42").Scan(&before); err != nil {
		database.Close()
		t.Fatalf("read runtime-cache expiration: %v", err)
	}
	database.Close()

	router := gin.New()
	router.DELETE("/bans/:ticketNumber", RemoveTShockBan)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/bans/42?roomId="+fmt.Sprint(fixture.room.ID), nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("running-room DB-only unban status=%d body=%s", response.Code, response.Body.String())
	}
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
	if commands[0] != "/ban del 42" {
		t.Fatalf("running-room unban command=%q, want /ban del 42", commands[0])
	}
	database, err = sql.Open("sqlite", commandPlayerTShockDatabasePath(fixture))
	if err != nil {
		t.Fatalf("reopen runtime-cache database: %v", err)
	}
	defer database.Close()
	var after int64
	if err := database.QueryRow("SELECT Expiration FROM PlayerBans WHERE TicketNumber = 42").Scan(&after); err != nil {
		t.Fatalf("read runtime-cache expiration after uncertain sync: %v", err)
	}
	if after != before {
		t.Fatalf("SQLite expiration changed despite missing runtime acknowledgement: before=%d after=%d", before, after)
	}
}
