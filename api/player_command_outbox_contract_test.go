package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"terraria-panel/db"
	"terraria-panel/utils"
)

type playerCommandSQLiteBusyContractError struct{}

func (playerCommandSQLiteBusyContractError) Error() string { return "injected SQLITE_BUSY" }
func (playerCommandSQLiteBusyContractError) Code() int     { return sqliteBusyPrimaryCode }

func TestPlayerCommandOutboxPersistsAttemptBeforeDispatchAndCompletesAtomically(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxSuccess", false)
	player := &playerActionTarget{
		ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID,
		RoomName: fixture.room.Name, RoomType: fixture.room.ServerType,
	}
	desired := true
	dispatchObserved := false
	err := executePlayerCommandWithOutbox(
		player, fixture.room, 1234, 9, "ban", "/ban add OutboxSuccess contract", "contract", &desired,
		func() error {
			dispatchObserved = true
			var status string
			var attempts int
			if err := db.DB.QueryRow(`
				SELECT status, attempts FROM player_command_outbox
				WHERE player_id = ? ORDER BY id DESC LIMIT 1
			`, fixture.playerID).Scan(&status, &attempts); err != nil {
				return fmt.Errorf("inspect durable attempt from dispatch: %w", err)
			}
			if status != playerCommandOutboxDispatching || attempts != 1 {
				return fmt.Errorf("dispatch observed outbox status=%q attempts=%d, want dispatching/1", status, attempts)
			}
			return nil
		},
		func(tx *sql.Tx) error {
			return persistPlayerBanStateTx(tx, player, true, "contract")
		},
	)
	if err != nil {
		t.Fatalf("execute successful outbox command: %v", err)
	}
	if !dispatchObserved {
		t.Fatal("dispatch callback was not invoked")
	}
	var status string
	var attempts int
	var sentAt, resolvedAt sql.NullString
	var writtenBytes int
	var dispatchOutcome string
	if err := db.DB.QueryRow(`
		SELECT status, attempts, sent_at, resolved_at, written_bytes, dispatch_outcome FROM player_command_outbox
		WHERE player_id = ? ORDER BY id DESC LIMIT 1
	`, fixture.playerID).Scan(&status, &attempts, &sentAt, &resolvedAt, &writtenBytes, &dispatchOutcome); err != nil {
		t.Fatalf("read successful outbox row: %v", err)
	}
	if status != playerCommandOutboxCompleted || attempts != 1 || !sentAt.Valid || !resolvedAt.Valid ||
		writtenBytes != len([]byte("/ban add OutboxSuccess contract"))+1 || dispatchOutcome != playerCommandOutboxDispatchSent {
		t.Fatalf("successful outbox row status=%q attempts=%d sent=%v resolved=%v written=%d outcome=%q", status, attempts, sentAt.Valid, resolvedAt.Valid, writtenBytes, dispatchOutcome)
	}
	assertPlayerActionState(t, fixture.playerID, true, 1)
}

func TestPlayerCommandOutboxRetriesSQLiteBusyFinalizationWithoutRedispatch(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxBusyRecovery", false)
	player := &playerActionTarget{
		ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID,
		RoomName: fixture.room.Name, RoomType: fixture.room.ServerType,
	}
	id, err := enqueuePlayerCommandOutbox(player, fixture.room, 1234, 15, "kick", "kick OutboxBusyRecovery", "contract", nil)
	if err != nil {
		t.Fatalf("enqueue busy-recovery fixture: %v", err)
	}

	ctx := context.Background()
	busyConnection, err := db.DB.Conn(ctx)
	if err != nil {
		t.Fatalf("pin busy writer connection: %v", err)
	}
	defer busyConnection.Close()

	dispatchCalls, finalizeCalls := 0, 0
	err = executePlayerCommandOutboxIntent(
		id,
		"kick OutboxBusyRecovery",
		func() error {
			dispatchCalls++
			return nil
		},
		func(tx *sql.Tx) error {
			finalizeCalls++
			if finalizeCalls == 1 {
				if _, lockErr := busyConnection.ExecContext(ctx, "BEGIN IMMEDIATE"); lockErr != nil {
					return fmt.Errorf("acquire injected SQLite writer: %w", lockErr)
				}
				insertErr := insertPlayerKickActivityTx(tx, player)
				if _, rollbackErr := busyConnection.ExecContext(ctx, "ROLLBACK"); rollbackErr != nil {
					return fmt.Errorf("release injected SQLite writer: %w", rollbackErr)
				}
				if !isSQLiteBusy(insertErr) {
					return fmt.Errorf("first finalization error=%v, want SQLite busy", insertErr)
				}
				return insertErr
			}
			return insertPlayerKickActivityTx(tx, player)
		},
	)
	if err != nil {
		t.Fatalf("recover transient SQLite busy finalization: %v", err)
	}
	if dispatchCalls != 1 || finalizeCalls != 2 {
		t.Fatalf("busy recovery calls dispatch=%d finalize=%d, want 1/2", dispatchCalls, finalizeCalls)
	}
	assertLatestPlayerOutboxStatus(t, fixture.playerID, playerCommandOutboxCompleted, 1)
	assertPlayerActionState(t, fixture.playerID, false, 1)
}

func TestPlayerCommandOutboxBoundsPersistentSQLiteBusyWithoutRedispatch(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxBusyFailure", false)
	player := &playerActionTarget{
		ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID,
		RoomName: fixture.room.Name, RoomType: fixture.room.ServerType,
	}
	id, err := enqueuePlayerCommandOutbox(player, fixture.room, 1234, 16, "kick", "kick OutboxBusyFailure", "contract", nil)
	if err != nil {
		t.Fatalf("enqueue persistent-busy fixture: %v", err)
	}

	dispatchCalls, finalizeCalls := 0, 0
	err = executePlayerCommandOutboxIntent(
		id,
		"kick OutboxBusyFailure",
		func() error {
			dispatchCalls++
			return nil
		},
		func(*sql.Tx) error {
			finalizeCalls++
			return playerCommandSQLiteBusyContractError{}
		},
	)
	if err == nil || !errors.Is(err, ErrPlayerCommandAppliedStateUncertain) {
		t.Fatalf("persistent busy error=%v, want applied-state-uncertain", err)
	}
	if dispatchCalls != 1 || finalizeCalls != playerCommandOutboxFinalizeMaxAttempts {
		t.Fatalf("persistent busy calls dispatch=%d finalize=%d, want 1/%d", dispatchCalls, finalizeCalls, playerCommandOutboxFinalizeMaxAttempts)
	}
	assertLatestPlayerOutboxStatus(t, fixture.playerID, playerCommandOutboxLocalPersistFailed, 1)
	assertPlayerActionState(t, fixture.playerID, false, 0)
}

func TestPlayerCommandOutboxRejectsMissingProcessIdentity(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxInvalidIdentity", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	for _, test := range []struct {
		name       string
		pid        int
		generation uint64
	}{
		{name: "missing pid", pid: 0, generation: 1},
		{name: "missing generation", pid: 1234, generation: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			dispatchCalls := 0
			err := executePlayerCommandWithOutbox(
				player, fixture.room, test.pid, test.generation, "kick", "kick OutboxInvalidIdentity", "contract", nil,
				func() error { dispatchCalls++; return nil },
				func(*sql.Tx) error { return nil },
			)
			if !errors.Is(err, errPlayerCommandOutboxInvalid) {
				t.Fatalf("invalid identity error=%v, want errPlayerCommandOutboxInvalid", err)
			}
			if dispatchCalls != 0 {
				t.Fatalf("invalid identity dispatched %d times", dispatchCalls)
			}
		})
	}
}

func TestPlayerCommandOutboxRejectsPersistedPIDMismatchBeforeDispatch(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxStalePID", false)
	fixture.room.PID = 9876
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	dispatchCalls := 0
	err := executePlayerCommandWithOutbox(
		player, fixture.room, 1234, 1, "kick", "kick OutboxStalePID", "contract", nil,
		func() error { dispatchCalls++; return nil },
		func(*sql.Tx) error { return nil },
	)
	if !errors.Is(err, errPlayerCommandOutboxInvalid) {
		t.Fatalf("stale persisted PID error=%v, want errPlayerCommandOutboxInvalid", err)
	}
	if dispatchCalls != 0 {
		t.Fatalf("stale persisted PID dispatched %d times", dispatchCalls)
	}
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox`).Scan(&count); err != nil {
		t.Fatalf("count outbox rows after stale PID rejection: %v", err)
	}
	if count != 0 {
		t.Fatalf("stale persisted PID inserted %d outbox rows", count)
	}
}

func TestPlayerCommandOutboxRejectsPersistedGenerationMismatchAtEnqueue(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxStaleGeneration", false)
	fixture.room.ProcessGeneration = 9
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	if _, err := enqueuePlayerCommandOutbox(
		player, fixture.room, 1234, 10, "kick", "kick OutboxStaleGeneration", "contract", nil,
	); !errors.Is(err, errPlayerCommandOutboxInvalid) {
		t.Fatalf("stale persisted generation error=%v, want errPlayerCommandOutboxInvalid", err)
	}
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox`).Scan(&count); err != nil {
		t.Fatalf("count outbox rows after stale generation rejection: %v", err)
	}
	if count != 0 {
		t.Fatalf("stale persisted generation inserted %d outbox rows", count)
	}
}

func TestPlayerCommandOutboxRechecksPersistedRunningIdentityBeforeEnqueue(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxPersistedIdentity", false)
	fixture.room.Status = "running"
	fixture.room.PID = 1234
	fixture.room.ProcessGeneration = 9
	if _, err := db.DB.Exec(`
		UPDATE rooms SET status = 'running', pid = ?, process_generation = ? WHERE id = ?
	`, 9876, fixture.room.ProcessGeneration, fixture.room.ID); err != nil {
		t.Fatalf("update persisted room identity: %v", err)
	}
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	dispatchCalls := 0
	err := executePlayerCommandWithOutbox(
		player, fixture.room, fixture.room.PID, fixture.room.ProcessGeneration,
		"kick", "kick OutboxPersistedIdentity", "contract", nil,
		func() error { dispatchCalls++; return nil },
		func(*sql.Tx) error { return nil },
	)
	if !errors.Is(err, errPlayerProcessMismatch) {
		t.Fatalf("persisted identity mismatch error=%v, want errPlayerProcessMismatch", err)
	}
	if dispatchCalls != 0 {
		t.Fatalf("persisted identity mismatch dispatched %d times", dispatchCalls)
	}
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox`).Scan(&count); err != nil {
		t.Fatalf("count outbox rows after persisted identity mismatch: %v", err)
	}
	if count != 0 {
		t.Fatalf("persisted identity mismatch inserted %d outbox rows", count)
	}
}

func TestPlayerCommandOutboxClaimFailureDoesNotOverwriteCompetingDispatch(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxClaimRace", false)
	if _, err := db.DB.Exec(`
		CREATE TRIGGER player_command_outbox_claim_race
		AFTER INSERT ON player_command_outbox
		BEGIN
			UPDATE player_command_outbox
			SET status = 'dispatching', attempts = 1, dispatch_outcome = 'attempting'
			WHERE id = NEW.id;
		END
	`); err != nil {
		t.Fatalf("create claim-race trigger: %v", err)
	}

	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	dispatchCalls := 0
	err := executePlayerCommandWithOutbox(
		player, fixture.room, 1234, 1, "kick", "kick OutboxClaimRace", "contract", nil,
		func() error {
			dispatchCalls++
			return nil
		},
		func(*sql.Tx) error { return nil },
	)
	if !errors.Is(err, ErrPlayerCommandAppliedStateUncertain) {
		t.Fatalf("claim race error=%v, want durable-state uncertainty", err)
	}
	if dispatchCalls != 0 {
		t.Fatalf("claim race dispatched %d times", dispatchCalls)
	}
	var status, outcome string
	var attempts int
	if err := db.DB.QueryRow(`
		SELECT status, dispatch_outcome, attempts
		FROM player_command_outbox WHERE player_id = ? ORDER BY id DESC LIMIT 1
	`, fixture.playerID).Scan(&status, &outcome, &attempts); err != nil {
		t.Fatalf("read claim-race outbox row: %v", err)
	}
	if status != playerCommandOutboxDispatching || outcome != playerCommandOutboxDispatchAttempting || attempts != 1 {
		t.Fatalf("claim race overwrote competing dispatch: status=%q outcome=%q attempts=%d", status, outcome, attempts)
	}
}

func TestPlayerCommandOutboxDispatchFailureDoesNotOverwriteCompetingSentState(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxDispatchRace", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	finalizeCalls := 0
	err := executePlayerCommandWithOutbox(
		player, fixture.room, 1234, 2, "kick", "kick OutboxDispatchRace", "contract", nil,
		func() error {
			var id int64
			if err := db.DB.QueryRow(`SELECT id FROM player_command_outbox WHERE player_id = ? ORDER BY id DESC LIMIT 1`, fixture.playerID).Scan(&id); err != nil {
				return fmt.Errorf("read dispatch-race outbox id: %w", err)
			}
			if _, err := db.DB.Exec(`
				UPDATE player_command_outbox
				SET status = ?, dispatch_outcome = ?, sent_at = CURRENT_TIMESTAMP,
					written_bytes = ?, updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND status = ?
			`, playerCommandOutboxSent, playerCommandOutboxDispatchSent, len([]byte("kick OutboxDispatchRace"))+1, id, playerCommandOutboxDispatching); err != nil {
				return fmt.Errorf("simulate competing sent transition: %w", err)
			}
			// The competing worker has already observed the process write. Return a
			// known local error from this worker and verify it cannot overwrite sent.
			return utils.ErrProcessCommandTimeout
		},
		func(*sql.Tx) error {
			finalizeCalls++
			return nil
		},
	)
	if !errors.Is(err, ErrPlayerCommandAppliedStateUncertain) {
		t.Fatalf("dispatch race error=%v, want local-state uncertainty", err)
	}
	if finalizeCalls != 0 {
		t.Fatalf("dispatch race invoked finalize %d times", finalizeCalls)
	}
	var status, outcome string
	var attempts, writtenBytes int
	var sentAt sql.NullString
	if err := db.DB.QueryRow(`
		SELECT status, dispatch_outcome, attempts, written_bytes, sent_at
		FROM player_command_outbox WHERE player_id = ? ORDER BY id DESC LIMIT 1
	`, fixture.playerID).Scan(&status, &outcome, &attempts, &writtenBytes, &sentAt); err != nil {
		t.Fatalf("read dispatch-race outbox row: %v", err)
	}
	if status != playerCommandOutboxSent || outcome != playerCommandOutboxDispatchSent || attempts != 1 || writtenBytes == 0 || !sentAt.Valid {
		t.Fatalf("dispatch race overwrote competing sent row: status=%q outcome=%q attempts=%d written=%d sent=%v", status, outcome, attempts, writtenBytes, sentAt.Valid)
	}
}

func TestPlayerCommandOutboxDispatchPersistenceFailureRecordsDeliveryEvidence(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxReceiptFailure", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	id, err := enqueuePlayerCommandOutbox(player, fixture.room, 1234, 3, "kick", "kick OutboxReceiptFailure", "contract", nil)
	if err != nil {
		t.Fatalf("enqueue receipt-failure fixture: %v", err)
	}
	if err := claimPlayerCommandOutbox(id); err != nil {
		t.Fatalf("claim receipt-failure fixture: %v", err)
	}
	if err := markPlayerCommandOutboxFromExpectedStatus(id, playerCommandOutboxLocalPersistFailed, errors.New("sent receipt unavailable"), len([]byte("kick OutboxReceiptFailure"))+1, playerCommandOutboxDispatching); err != nil {
		t.Fatalf("mark dispatch persistence failure: %v", err)
	}
	var status, outcome string
	var sentAt sql.NullString
	if err := db.DB.QueryRow(`
		SELECT status, dispatch_outcome, sent_at
		FROM player_command_outbox WHERE id = ?
	`, id).Scan(&status, &outcome, &sentAt); err != nil {
		t.Fatalf("read receipt-failure row: %v", err)
	}
	if status != playerCommandOutboxLocalPersistFailed || outcome != playerCommandOutboxDispatchLocalPersisted || !sentAt.Valid {
		t.Fatalf("receipt-failure row lost delivery evidence: status=%q outcome=%q sent=%v", status, outcome, sentAt.Valid)
	}
}

func TestPlayerCommandOutboxLocalMutationFailureRequiresSentState(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxMutationState", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	id, err := enqueuePlayerCommandOutbox(player, fixture.room, 1234, 4, "kick", "kick OutboxMutationState", "contract", nil)
	if err != nil {
		t.Fatalf("enqueue mutation-state fixture: %v", err)
	}
	if err := claimPlayerCommandOutbox(id); err != nil {
		t.Fatalf("claim mutation-state fixture: %v", err)
	}
	if err := markPlayerCommandOutboxFromExpectedStatus(id, playerCommandOutboxLocalPersistFailed, errors.New("mutation failed"), 0, playerCommandOutboxSent); err == nil {
		t.Fatal("local mutation failure overwrote a dispatching row")
	}
	var status string
	if err := db.DB.QueryRow(`SELECT status FROM player_command_outbox WHERE id = ?`, id).Scan(&status); err != nil {
		t.Fatalf("read mutation-state status: %v", err)
	}
	if status != playerCommandOutboxDispatching {
		t.Fatalf("local mutation failure changed dispatching row to %q", status)
	}
}

func TestFinalizePlayerCommandOutboxRequiresSentState(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxFinalizeState", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	id, err := enqueuePlayerCommandOutbox(player, fixture.room, 1234, 9, "kick", "kick OutboxFinalizeState", "contract", nil)
	if err != nil {
		t.Fatalf("enqueue finalize-state fixture: %v", err)
	}
	if err := claimPlayerCommandOutbox(id); err != nil {
		t.Fatalf("claim finalize-state fixture: %v", err)
	}
	finalizeCalled := false
	err = finalizePlayerCommandOutbox(id, func(*sql.Tx) error {
		finalizeCalled = true
		return nil
	})
	if err == nil {
		t.Fatal("dispatching outbox row unexpectedly finalized")
	}
	if finalizeCalled {
		t.Fatal("dispatch callback ran before sent-state check")
	}
	var status string
	if err := db.DB.QueryRow(`SELECT status FROM player_command_outbox WHERE id = ?`, id).Scan(&status); err != nil {
		t.Fatalf("read finalize-state status: %v", err)
	}
	if status != playerCommandOutboxDispatching {
		t.Fatalf("dispatching row status=%q changed during rejected finalize", status)
	}
}

func TestPlayerCommandOutboxSentTransitionRejectsContradictoryDispatchOutcome(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxSentPair", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	id, err := enqueuePlayerCommandOutbox(player, fixture.room, 1234, 11, "kick", "kick OutboxSentPair", "contract", nil)
	if err != nil {
		t.Fatalf("enqueue sent-pair fixture: %v", err)
	}
	if err := claimPlayerCommandOutbox(id); err != nil {
		t.Fatalf("claim sent-pair fixture: %v", err)
	}
	if _, err := db.DB.Exec(`
		UPDATE player_command_outbox
		SET dispatch_outcome = ?
		WHERE id = ?
	`, playerCommandOutboxDispatchKnownFailure, id); err != nil {
		t.Fatalf("corrupt sent-pair outcome: %v", err)
	}
	if err := markPlayerCommandOutboxSentWithBytes(id, 7); err == nil {
		t.Fatal("sent transition accepted a contradictory dispatch outcome")
	}
	var status, outcome string
	if err := db.DB.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE id = ?`, id).Scan(&status, &outcome); err != nil {
		t.Fatalf("read sent-pair state: %v", err)
	}
	if status != playerCommandOutboxDispatching || outcome != playerCommandOutboxDispatchKnownFailure {
		t.Fatalf("contradictory sent transition rewrote state: status=%q outcome=%q", status, outcome)
	}
}

func TestPlayerCommandOutboxTerminalIdempotenceRequiresMatchingOutcome(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxTerminalPair", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	id, err := enqueuePlayerCommandOutbox(player, fixture.room, 1234, 12, "kick", "kick OutboxTerminalPair", "contract", nil)
	if err != nil {
		t.Fatalf("enqueue terminal-pair fixture: %v", err)
	}
	if err := claimPlayerCommandOutbox(id); err != nil {
		t.Fatalf("claim terminal-pair fixture: %v", err)
	}
	if _, err := db.DB.Exec(`
		UPDATE player_command_outbox
		SET status = ?, dispatch_outcome = ?
		WHERE id = ?
	`, playerCommandOutboxFailed, playerCommandOutboxDispatchSent, id); err != nil {
		t.Fatalf("corrupt terminal-pair state: %v", err)
	}
	if err := markPlayerCommandOutboxFromExpectedStatus(id, playerCommandOutboxFailed, errors.New("known failure"), 0, playerCommandOutboxDispatching); err == nil {
		t.Fatal("terminal transition accepted a contradictory existing outcome")
	}
	var status, outcome string
	if err := db.DB.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE id = ?`, id).Scan(&status, &outcome); err != nil {
		t.Fatalf("read terminal-pair state: %v", err)
	}
	if status != playerCommandOutboxFailed || outcome != playerCommandOutboxDispatchSent {
		t.Fatalf("terminal-pair state changed unexpectedly: status=%q outcome=%q", status, outcome)
	}
}

func TestFinalizePlayerCommandOutboxRejectsContradictorySentOutcome(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxFinalizePair", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	id, err := enqueuePlayerCommandOutbox(player, fixture.room, 1234, 13, "kick", "kick OutboxFinalizePair", "contract", nil)
	if err != nil {
		t.Fatalf("enqueue finalize-pair fixture: %v", err)
	}
	if err := claimPlayerCommandOutbox(id); err != nil {
		t.Fatalf("claim finalize-pair fixture: %v", err)
	}
	if err := markPlayerCommandOutboxSentWithBytes(id, 7); err != nil {
		t.Fatalf("mark finalize-pair sent: %v", err)
	}
	if _, err := db.DB.Exec(`
		UPDATE player_command_outbox
		SET dispatch_outcome = ?
		WHERE id = ?
	`, playerCommandOutboxDispatchKnownFailure, id); err != nil {
		t.Fatalf("corrupt finalize-pair outcome: %v", err)
	}
	finalizeCalled := false
	if err := finalizePlayerCommandOutbox(id, func(*sql.Tx) error {
		finalizeCalled = true
		return nil
	}); err == nil {
		t.Fatal("finalize accepted a sent row with contradictory outcome")
	}
	if finalizeCalled {
		t.Fatal("finalize callback ran for contradictory sent state")
	}
	var status, outcome string
	if err := db.DB.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE id = ?`, id).Scan(&status, &outcome); err != nil {
		t.Fatalf("read finalize-pair state: %v", err)
	}
	if status != playerCommandOutboxSent || outcome != playerCommandOutboxDispatchKnownFailure {
		t.Fatalf("finalize-pair state changed unexpectedly: status=%q outcome=%q", status, outcome)
	}
}

func TestPlayerCommandOutboxKnownTransportFailureIsFailed(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxKnownFailure", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	dispatchCalls := 0
	err := executePlayerCommandWithOutbox(
		player, fixture.room, 1234, 1, "kick", "kick OutboxKnownFailure", "contract", nil,
		func() error {
			dispatchCalls++
			return utils.ErrProcessCommandTimeout
		},
		func(*sql.Tx) error { return errors.New("must not finalize after failed dispatch") },
	)
	if !errors.Is(err, ErrPlayerCommandNotApplied) || errors.Is(err, ErrPlayerCommandDispatchUncertain) {
		t.Fatalf("known dispatch error=%v, want not-applied only", err)
	}
	if dispatchCalls != 1 {
		t.Fatalf("dispatch calls=%d want=1", dispatchCalls)
	}
	assertLatestPlayerOutboxStatus(t, fixture.playerID, playerCommandOutboxFailed, 1)
	assertPlayerActionState(t, fixture.playerID, false, 0)
}

func TestPlayerCommandOutboxPreCanceledOrExpiredZeroByteFailureIsRetryEligible(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "pre-canceled", err: utils.ErrProcessCommandCanceled},
		{name: "pre-expired", err: utils.ErrProcessCommandTimeout},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxPreDispatchFailure", false)
			player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
			finalizeCalls := 0
			err := executePlayerCommandWithOutbox(
				player, fixture.room, 1234, 21, "kick", "kick OutboxPreDispatchFailure", "contract", nil,
				func() error { return test.err },
				func(*sql.Tx) error {
					finalizeCalls++
					return nil
				},
			)
			if !errors.Is(err, ErrPlayerCommandNotApplied) || errors.Is(err, ErrPlayerCommandDispatchUncertain) {
				t.Fatalf("pre-dispatch %s error=%v, want known not-applied only", test.name, err)
			}
			if finalizeCalls != 0 {
				t.Fatalf("pre-dispatch %s invoked finalize %d times", test.name, finalizeCalls)
			}

			var status, outcome, lastError string
			var writtenBytes int
			var sentAt sql.NullString
			if err := db.DB.QueryRow(`
				SELECT status, dispatch_outcome, written_bytes, sent_at, last_error
				FROM player_command_outbox WHERE player_id = ? ORDER BY id DESC LIMIT 1
			`, fixture.playerID).Scan(&status, &outcome, &writtenBytes, &sentAt, &lastError); err != nil {
				t.Fatalf("read pre-dispatch %s outbox row: %v", test.name, err)
			}
			if status != playerCommandOutboxFailed || outcome != playerCommandOutboxDispatchKnownFailure ||
				writtenBytes != 0 || sentAt.Valid || strings.TrimSpace(lastError) == "" {
				t.Fatalf("pre-dispatch %s state=%q/%q written=%d sent=%v error=%q, want failed/known_failure/0/no sent evidence", test.name, status, outcome, writtenBytes, sentAt.Valid, lastError)
			}

			var id int64
			if err := db.DB.QueryRow(`SELECT id FROM player_command_outbox WHERE player_id = ? ORDER BY id DESC LIMIT 1`, fixture.playerID).Scan(&id); err != nil {
				t.Fatalf("read pre-dispatch %s outbox id: %v", test.name, err)
			}
			parent, err := loadPlayerCommandOutboxRetryParent(id)
			if err != nil {
				t.Fatalf("load pre-dispatch %s retry parent: %v", test.name, err)
			}
			if err := validatePlayerCommandOutboxRetryParent(parent); err != nil {
				t.Fatalf("pre-dispatch %s failure was not retry-eligible: %v", test.name, err)
			}
			assertPlayerActionState(t, fixture.playerID, false, 0)
		})
	}
}

func TestPlayerCommandOutboxUnknownTransportFailureIsUncertain(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxUnknownFailure", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	raw := errors.Join(utils.ErrProcessCommandOutcomeUnknown, utils.ErrProcessCommandCanceled)
	err := executePlayerCommandWithOutbox(
		player, fixture.room, 1234, 1, "kick", "kick OutboxUnknownFailure", "contract", nil,
		func() error { return raw },
		func(*sql.Tx) error { return errors.New("must not finalize after uncertain dispatch") },
	)
	if !errors.Is(err, ErrPlayerCommandDispatchUncertain) || errors.Is(err, ErrPlayerCommandNotApplied) {
		t.Fatalf("unknown dispatch error=%v, want uncertain only", err)
	}
	assertLatestPlayerOutboxStatus(t, fixture.playerID, playerCommandOutboxUncertain, 1)
	assertPlayerActionState(t, fixture.playerID, false, 0)
}

func TestPlayerCommandOutboxLocalPersistenceFailureIsExplicit(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "OutboxLocalFailure", false)
	player := &playerActionTarget{ID: fixture.playerID, Name: fixture.playerName, RoomID: fixture.room.ID}
	dispatchCalls := 0
	err := executePlayerCommandWithOutbox(
		player, fixture.room, 1234, 1, "kick", "kick OutboxLocalFailure", "contract", nil,
		func() error { dispatchCalls++; return nil },
		func(*sql.Tx) error { return errors.New("injected local commit failure") },
	)
	if !errors.Is(err, ErrPlayerCommandAppliedStateUncertain) {
		t.Fatalf("local persistence error=%v, want ErrPlayerCommandAppliedStateUncertain", err)
	}
	if dispatchCalls != 1 {
		t.Fatalf("dispatch calls=%d want=1", dispatchCalls)
	}
	assertLatestPlayerOutboxStatus(t, fixture.playerID, playerCommandOutboxLocalPersistFailed, 1)
	assertPlayerActionState(t, fixture.playerID, false, 0)
}

func TestReconcilePlayerCommandOutboxConservativelySeparatesUnknownAndSent(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxRecovery", false)
	for _, status := range []string{
		playerCommandOutboxPending,
		playerCommandOutboxDispatching,
		playerCommandOutboxSent,
		playerCommandOutboxFailed,
		playerCommandOutboxUncertain,
		playerCommandOutboxLocalPersistFailed,
		playerCommandOutboxCompleted,
	} {
		if _, err := db.DB.Exec(`
			INSERT INTO player_command_outbox (
				room_id, player_id, player_name, action, command, status, dispatch_outcome, attempts
			) VALUES (?, ?, ?, 'kick', 'kick OutboxRecovery', ?, ?, 1)
		`, fixture.room.ID, fixture.playerID, fixture.playerName, status, playerCommandOutboxDispatchOutcomeForStatus(status)); err != nil {
			t.Fatalf("insert %s recovery row: %v", status, err)
		}
	}
	report, err := ReconcilePlayerCommandOutbox()
	if err != nil {
		t.Fatalf("reconcile player command outbox: %v", err)
	}
	if report.Dispatching != 1 || report.Sent != 1 || report.MarkedPendingFailed != 1 || report.MarkedUncertain != 1 || report.MarkedLocalPersistFailed != 1 {
		t.Fatalf("unexpected reconciliation report: %#v", report)
	}
	var uncertain, localPersistFailed, pending, failed, completed int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE status = ?`, playerCommandOutboxUncertain).Scan(&uncertain); err != nil {
		t.Fatalf("count uncertain rows: %v", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE status = ?`, playerCommandOutboxLocalPersistFailed).Scan(&localPersistFailed); err != nil {
		t.Fatalf("count local-persistence rows: %v", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE status = ?`, playerCommandOutboxPending).Scan(&pending); err != nil {
		t.Fatalf("count pending rows: %v", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE status = ?`, playerCommandOutboxFailed).Scan(&failed); err != nil {
		t.Fatalf("count failed rows: %v", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE status = ?`, playerCommandOutboxCompleted).Scan(&completed); err != nil {
		t.Fatalf("count completed rows: %v", err)
	}
	if uncertain != 2 || localPersistFailed != 2 || pending != 0 || failed != 2 || completed != 1 {
		t.Fatalf("unexpected reconciled status counts: uncertain=%d localPersistFailed=%d pending=%d failed=%d completed=%d", uncertain, localPersistFailed, pending, failed, completed)
	}
	var pendingRecoveryError string
	var pendingRecoverySentAt, pendingRecoveryResolvedAt sql.NullString
	if err := db.DB.QueryRow(`
		SELECT last_error, sent_at, resolved_at
		FROM player_command_outbox
		WHERE status = ? AND last_error LIKE '%before command dispatch%'
		ORDER BY id DESC LIMIT 1
	`, playerCommandOutboxFailed).Scan(&pendingRecoveryError, &pendingRecoverySentAt, &pendingRecoveryResolvedAt); err != nil {
		t.Fatalf("read recovered pending row: %v", err)
	}
	if !strings.Contains(pendingRecoveryError, "panel restarted before command dispatch") || pendingRecoverySentAt.Valid || !pendingRecoveryResolvedAt.Valid {
		t.Fatalf("pending recovery lost not-attempted evidence: error=%q sent=%v resolved=%v", pendingRecoveryError, pendingRecoverySentAt.Valid, pendingRecoveryResolvedAt.Valid)
	}
	secondReport, err := ReconcilePlayerCommandOutbox()
	if err != nil {
		t.Fatalf("repeat player command outbox reconciliation: %v", err)
	}
	if secondReport.MarkedPendingFailed != 0 || secondReport.MarkedUncertain != 0 || secondReport.MarkedLocalPersistFailed != 0 || secondReport.Pending != 0 {
		t.Fatalf("repeat reconciliation changed terminal state: %#v", secondReport)
	}
	var pendingRecoveryErrorAfterRepeat string
	if err := db.DB.QueryRow(`
		SELECT last_error
		FROM player_command_outbox
		WHERE status = ? AND last_error LIKE '%before command dispatch%'
		ORDER BY id DESC LIMIT 1
	`, playerCommandOutboxFailed).Scan(&pendingRecoveryErrorAfterRepeat); err != nil {
		t.Fatalf("read pending recovery after repeat: %v", err)
	}
	if pendingRecoveryErrorAfterRepeat != pendingRecoveryError {
		t.Fatalf("repeat reconciliation rewrote pending recovery error: before=%q after=%q", pendingRecoveryError, pendingRecoveryErrorAfterRepeat)
	}
	if report.Applied != report.Completed {
		t.Fatalf("legacy Applied=%d does not mirror Completed=%d", report.Applied, report.Completed)
	}
}

func TestReconcilePlayerCommandOutboxRejectsMalformedStateWithoutMutation(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxMalformedState", false)
	result, err := db.DB.Exec(`
		INSERT INTO player_command_outbox (
			room_id, player_id, player_name, action, command, status, dispatch_outcome,
			attempts, last_error
		) VALUES (?, ?, ?, 'kick', 'kick OutboxMalformedState', ?, ?, 1, 'original')
	`, fixture.room.ID, fixture.playerID, fixture.playerName,
		playerCommandOutboxFailed, playerCommandOutboxDispatchSent)
	if err != nil {
		t.Fatalf("insert malformed outbox state: %v", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("read malformed outbox id: %v", err)
	}

	if _, err := ReconcilePlayerCommandOutbox(); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("malformed outbox reconciliation error=%v, want fail-closed conflict", err)
	}
	var status, outcome, lastError string
	if err := db.DB.QueryRow(`
		SELECT status, dispatch_outcome, last_error
		FROM player_command_outbox WHERE id = ?
	`, id).Scan(&status, &outcome, &lastError); err != nil {
		t.Fatalf("read malformed outbox after rejected reconciliation: %v", err)
	}
	if status != playerCommandOutboxFailed || outcome != playerCommandOutboxDispatchSent || lastError != "original" {
		t.Fatalf("malformed outbox was mutated after rejected reconciliation: status=%q outcome=%q lastError=%q", status, outcome, lastError)
	}
}

func TestCanonicalPlayerCommandOutboxStateEnforcesStatusOutcomePairs(t *testing.T) {
	tests := []struct {
		name          string
		status        string
		outcome       string
		allowLegacy   bool
		wantStatus    string
		wantOutcome   string
		wantErrorText string
	}{
		{name: "pending", status: playerCommandOutboxPending, outcome: playerCommandOutboxDispatchNotAttempted, wantStatus: playerCommandOutboxPending, wantOutcome: playerCommandOutboxDispatchNotAttempted},
		{name: "dispatching", status: playerCommandOutboxDispatching, outcome: playerCommandOutboxDispatchAttempting, wantStatus: playerCommandOutboxDispatching, wantOutcome: playerCommandOutboxDispatchAttempting},
		{name: "sent", status: playerCommandOutboxSent, outcome: playerCommandOutboxDispatchSent, wantStatus: playerCommandOutboxSent, wantOutcome: playerCommandOutboxDispatchSent},
		{name: "failed", status: playerCommandOutboxFailed, outcome: playerCommandOutboxDispatchKnownFailure, wantStatus: playerCommandOutboxFailed, wantOutcome: playerCommandOutboxDispatchKnownFailure},
		{name: "uncertain", status: playerCommandOutboxUncertain, outcome: playerCommandOutboxDispatchUnknown, wantStatus: playerCommandOutboxUncertain, wantOutcome: playerCommandOutboxDispatchUnknown},
		{name: "local persistence", status: playerCommandOutboxLocalPersistFailed, outcome: playerCommandOutboxDispatchLocalPersisted, wantStatus: playerCommandOutboxLocalPersistFailed, wantOutcome: playerCommandOutboxDispatchLocalPersisted},
		{name: "completed", status: playerCommandOutboxCompleted, outcome: playerCommandOutboxDispatchSent, wantStatus: playerCommandOutboxCompleted, wantOutcome: playerCommandOutboxDispatchSent},
		{name: "legacy applied", status: playerCommandOutboxLegacyApplied, outcome: playerCommandOutboxDispatchNotAttempted, allowLegacy: true, wantStatus: playerCommandOutboxCompleted, wantOutcome: playerCommandOutboxDispatchSent},
		{name: "empty status", status: "", outcome: playerCommandOutboxDispatchNotAttempted, wantErrorText: "status"},
		{name: "unknown status", status: "mystery", outcome: playerCommandOutboxDispatchNotAttempted, wantErrorText: "unsupported status"},
		{name: "empty outcome", status: playerCommandOutboxPending, outcome: "", wantErrorText: "empty dispatch_outcome"},
		{name: "unknown outcome", status: playerCommandOutboxPending, outcome: "maybe", wantErrorText: "conflicts"},
		{name: "contradictory outcome", status: playerCommandOutboxFailed, outcome: playerCommandOutboxDispatchSent, wantErrorText: "conflicts"},
		{name: "legacy rejected outside recovery", status: playerCommandOutboxLegacyApplied, outcome: playerCommandOutboxDispatchSent, wantErrorText: "legacy status"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, outcome, err := canonicalPlayerCommandOutboxState(test.status, test.outcome, test.allowLegacy)
			if test.wantErrorText != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErrorText) {
					t.Fatalf("canonical state error=%v, want text %q", err, test.wantErrorText)
				}
				return
			}
			if err != nil {
				t.Fatalf("canonical state unexpectedly failed: %v", err)
			}
			if status != test.wantStatus || outcome != test.wantOutcome {
				t.Fatalf("canonical state=(%q,%q), want (%q,%q)", status, outcome, test.wantStatus, test.wantOutcome)
			}
		})
	}
}

func assertLatestPlayerOutboxStatus(t *testing.T, playerID int, wantStatus string, wantAttempts int) {
	t.Helper()
	var status string
	var attempts int
	var lastError string
	if err := db.DB.QueryRow(`
		SELECT status, attempts, COALESCE(last_error, '')
		FROM player_command_outbox WHERE player_id = ? ORDER BY id DESC LIMIT 1
	`, playerID).Scan(&status, &attempts, &lastError); err != nil {
		t.Fatalf("read latest player outbox row: %v", err)
	}
	if status != wantStatus || attempts != wantAttempts {
		t.Fatalf("latest outbox status=%q attempts=%d error=%q, want status=%q attempts=%d", status, attempts, lastError, wantStatus, wantAttempts)
	}
	if lastError == "" && (wantStatus == playerCommandOutboxFailed || wantStatus == playerCommandOutboxUncertain || wantStatus == playerCommandOutboxLocalPersistFailed) {
		t.Fatalf("terminal failure status %q lost last_error", wantStatus)
	}
}

type fixedSQLiteInt64Scanner struct {
	value int64
	err   error
}

func (s fixedSQLiteInt64Scanner) Scan(dest ...interface{}) error {
	if s.err != nil {
		return s.err
	}
	if len(dest) != 1 {
		return fmt.Errorf("expected one scan destination, got %d", len(dest))
	}
	value, ok := dest[0].(*int64)
	if !ok || value == nil {
		return fmt.Errorf("scan destination is not *int64")
	}
	*value = s.value
	return nil
}

func TestScanSQLiteInt64AsIntRejectsNegativeAndPropagatesScanError(t *testing.T) {
	if _, err := scanSQLiteInt64AsInt(fixedSQLiteInt64Scanner{value: -1}, "attempts"); err == nil {
		t.Fatal("negative SQLite value was accepted as int")
	}
	scanErr := errors.New("synthetic scan failure")
	if _, err := scanSQLiteInt64AsInt(fixedSQLiteInt64Scanner{err: scanErr}, "total count"); !errors.Is(err, scanErr) {
		t.Fatalf("scan error=%v, want wrapped scan error", err)
	}
}

func TestSQLiteInt64ToIntAcceptsCurrentPlatformMaximum(t *testing.T) {
	maxInt := int64(^uint(0) >> 1)
	got, err := sqliteInt64ToInt(maxInt, "total count")
	if err != nil {
		t.Fatalf("maximum platform int rejected: %v", err)
	}
	if int64(got) != maxInt {
		t.Fatalf("maximum platform int=%d, want %d", got, maxInt)
	}
}
