package api

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/utils"
	"time"
)

// Player command delivery crosses two different durability domains: the game
// process accepts bytes through stdin/PTY while the panel records state in
// SQLite.  The outbox makes the intent and the recovery state durable before
// any irreversible console write is attempted.
const (
	playerCommandOutboxPending            = "pending"
	playerCommandOutboxDispatching        = "dispatching"
	playerCommandOutboxSent               = "sent"
	playerCommandOutboxFailed             = "failed"
	playerCommandOutboxUncertain          = "uncertain"
	playerCommandOutboxLocalPersistFailed = "local_persist_failed"
	playerCommandOutboxCompleted          = "completed"

	// Keep the old in-package name as a source-compatible alias while the
	// persisted status is migrated from applied to completed.
	playerCommandOutboxApplied       = playerCommandOutboxCompleted
	playerCommandOutboxLegacyApplied = "applied"
)

const (
	playerCommandOutboxDispatchNotAttempted   = "not_attempted"
	playerCommandOutboxDispatchAttempting     = "attempting"
	playerCommandOutboxDispatchSent           = "sent"
	playerCommandOutboxDispatchKnownFailure   = "known_failure"
	playerCommandOutboxDispatchUnknown        = "unknown"
	playerCommandOutboxDispatchLocalPersisted = "local_persist_failed"
)

const (
	playerCommandOutboxFinalizeMaxAttempts = 3
	playerCommandOutboxFinalizeRetryDelay  = 20 * time.Millisecond
)

var (
	errPlayerCommandOutboxInvalid              = errors.New("invalid player command outbox intent")
	errPlayerCommandOutboxClaimed              = errors.New("player command outbox intent is no longer pending")
	errPlayerCommandOutboxRetryNotEligible     = errors.New("player command outbox retry is not eligible")
	errPlayerCommandOutboxRetryIdentityChanged = errors.New("player command outbox retry identity changed")
)

// validatePlayerCommandOutboxIdentity binds a durable command intent to the
// runtime identity captured by the caller.  A zero persisted PID or
// generation is retained for legacy/stopped-room fixtures, but an existing
// non-zero value is an ownership proof and must match exactly.  Without this
// check a stale room snapshot could enqueue a command for a replacement
// process while still looking structurally valid to the outbox state machine.
func validatePlayerCommandOutboxIdentity(room *models.Room, pid int, generation uint64) error {
	if room == nil || pid <= 0 || generation == 0 {
		return errPlayerCommandOutboxInvalid
	}
	if room.PID != 0 && room.PID != pid {
		return fmt.Errorf(
			"%w: persisted room PID %d does not match command PID %d",
			errPlayerCommandOutboxInvalid, room.PID, pid,
		)
	}
	if room.ProcessGeneration != 0 && room.ProcessGeneration != generation {
		return fmt.Errorf(
			"%w: persisted room generation %d does not match command generation %d",
			errPlayerCommandOutboxInvalid, room.ProcessGeneration, generation,
		)
	}
	return nil
}

// PlayerCommandOutboxReconcileReport describes startup recovery.  A
// dispatching row means the process may have accepted bytes before the panel
// stopped; it is therefore conservatively moved to uncertain instead of being
// replayed automatically. A pending row is known not to have been claimed by
// this process, so startup closes it as a known, not-attempted failure. A new
// command must be issued only after the operator has revalidated the current
// runtime identity; startup never replays an old intent.
type PlayerCommandOutboxReconcileReport struct {
	Pending                  int
	Dispatching              int
	MarkedUncertain          int
	Sent                     int
	MarkedLocalPersistFailed int
	MarkedPendingFailed      int
	Uncertain                int
	Failed                   int
	LocalPersistFailed       int
	Completed                int
	RecoveredLateAck         int
	DeferredLateAck          int
	// Applied is retained for callers compiled against the earlier report.
	// It always mirrors Completed.
	Applied int
}

// executePlayerCommandWithOutbox implements the command/mutation state
// machine used by online player actions:
//
//	pending (committed) -> dispatching (claimed) -> sent (write completed) ->
//	completed (local mutation and outbox resolution committed together)
//
// A known transport failure becomes failed. Any outcome-unknown transport
// result becomes uncertain. A local commit failure after a successful write
// becomes local_persist_failed. Neither state is silently replayed.
func executePlayerCommandWithOutbox(
	player *playerActionTarget,
	room *models.Room,
	pid int,
	generation uint64,
	action string,
	command string,
	reason string,
	desiredBanned *bool,
	dispatch func() error,
	finalize func(*sql.Tx) error,
	beforeFinalize ...func() error,
) error {
	if player == nil || room == nil || db.DB == nil || dispatch == nil || finalize == nil {
		return errPlayerCommandOutboxInvalid
	}
	if len(beforeFinalize) > 1 {
		return errPlayerCommandOutboxInvalid
	}
	if player.ID <= 0 || player.RoomID <= 0 || room.ID != player.RoomID || pid <= 0 || generation == 0 {
		return errPlayerCommandOutboxInvalid
	}
	if err := validatePlayerCommandOutboxIdentity(room, pid, generation); err != nil {
		return err
	}
	if err := validatePersistedPlayerCommandRoomIdentity(room, pid, generation); err != nil {
		return err
	}
	if strings.TrimSpace(action) == "" || strings.TrimSpace(command) == "" || containsCommandSeparator(command) {
		return errPlayerCommandOutboxInvalid
	}
	if err := validatePlayerCommandField("玩家名", player.Name); err != nil || containsCommandSeparator(reason) {
		return errPlayerCommandOutboxInvalid
	}

	id, err := enqueuePlayerCommandOutbox(player, room, pid, generation, action, command, reason, desiredBanned)
	if err != nil {
		return err
	}
	return executePlayerCommandOutboxIntent(id, command, dispatch, finalize, beforeFinalize...)
}

// executePlayerCommandOutboxIntent runs the claim/dispatch/finalize portion for
// an already durable intent. Retry requests use the same state machine as new
// player actions after creating a child row linked to the original attempt.
func executePlayerCommandOutboxIntent(id int64, command string, dispatch func() error, finalize func(*sql.Tx) error, beforeFinalize ...func() error) error {
	if db.DB == nil || id <= 0 || dispatch == nil || finalize == nil ||
		strings.TrimSpace(command) == "" || containsCommandSeparator(command) {
		return errPlayerCommandOutboxInvalid
	}
	if len(beforeFinalize) > 1 {
		return errPlayerCommandOutboxInvalid
	}
	if err := claimPlayerCommandOutbox(id); err != nil {
		// Claim failure does not prove that no command was attempted: another
		// worker may have claimed this durable intent between the INSERT and our
		// conditional UPDATE. Only transition a still-pending row; never use the
		// broader terminal marker here, or it could overwrite that worker's
		// dispatching/sent state.
		if markErr := markPlayerCommandOutboxClaimFailure(id, err); markErr != nil {
			return fmt.Errorf("%w: claim=%v; record failure=%v", ErrPlayerCommandAppliedStateUncertain, err, markErr)
		}
		return err
	}

	if dispatchErr := dispatch(); dispatchErr != nil {
		mapped := wrapPlayerCommandDispatchError(dispatchErr)
		status := playerCommandOutboxFailed
		if errors.Is(mapped, ErrPlayerCommandDispatchUncertain) {
			status = playerCommandOutboxUncertain
		}
		if markErr := markPlayerCommandOutboxFromExpectedStatus(id, status, mapped, playerCommandWrittenBytes(command, mapped), playerCommandOutboxDispatching); markErr != nil {
			// The command result itself is known, but inability to persist the
			// terminal state leaves the durable row in dispatching. Surface a
			// reconciliation error; startup recovery will fail closed.
			return fmt.Errorf("%w: command=%v; record status=%v", ErrPlayerCommandAppliedStateUncertain, mapped, markErr)
		}
		return mapped
	}
	if err := markPlayerCommandOutboxSentWithBytes(id, len([]byte(command))+1); err != nil {
		// The process write completed, but the durable receipt could not be
		// recorded. Make a best-effort transition to the explicit local
		// persistence failure state. If SQLite is unavailable, dispatching is
		// deliberately left for startup reconciliation as outcome-unknown.
		if markErr := markPlayerCommandOutboxFromExpectedStatus(id, playerCommandOutboxLocalPersistFailed, err, len([]byte(command))+1, playerCommandOutboxDispatching); markErr != nil {
			return fmt.Errorf("%w: record sent=%v; record local persistence failure=%v", ErrPlayerCommandAppliedStateUncertain, err, markErr)
		}
		return fmt.Errorf("%w: record sent: %v", ErrPlayerCommandAppliedStateUncertain, err)
	}

	// Some runtime mutations have an acknowledgement that is observable only
	// after the process has consumed the command (for example TShock removing a
	// PlayerBans row). Run that bounded observation before opening the local
	// finalization transaction. A failed observation deliberately leaves the row
	// in sent state: bytes reached the runtime, but the panel must not claim the
	// local mutation completed until the runtime result is independently proven.
	if len(beforeFinalize) == 1 && beforeFinalize[0] != nil {
		if err := beforeFinalize[0](); err != nil {
			// The runtime write is already durable evidence. Move immediately to a
			// terminal reconciliation state so an operator or startup recovery can
			// inspect a late acknowledgement without waiting for a panel restart.
			// Never replay this command: the runtime may consume it after the
			// bounded acknowledgement window closes.
			if markErr := markPlayerCommandOutboxFromExpectedStatus(
				id,
				playerCommandOutboxLocalPersistFailed,
				err,
				len([]byte(command))+1,
				playerCommandOutboxSent,
			); markErr != nil {
				return fmt.Errorf("%w: runtime acknowledgement=%v; record reconciliation state=%v", ErrPlayerCommandAppliedStateUncertain, err, markErr)
			}
			return err
		}
	}

	if err := finalizePlayerCommandOutbox(id, finalize); err != nil {
		// A successful process write cannot be rolled back. Keep the row in an
		// explicit compensation state rather than conflating it with an
		// outcome-unknown transport write.
		if markErr := markPlayerCommandOutboxFromExpectedStatus(id, playerCommandOutboxLocalPersistFailed, err, len([]byte(command))+1, playerCommandOutboxSent); markErr != nil {
			return fmt.Errorf("%w: local mutation=%v; record local persistence failure=%v", ErrPlayerCommandAppliedStateUncertain, err, markErr)
		}
		return fmt.Errorf("%w: local mutation: %v", ErrPlayerCommandAppliedStateUncertain, err)
	}
	return nil
}

func enqueuePlayerCommandOutbox(
	player *playerActionTarget,
	room *models.Room,
	pid int,
	generation uint64,
	action string,
	command string,
	reason string,
	desiredBanned *bool,
) (int64, error) {
	if db.DB == nil || player == nil || room == nil {
		return 0, errPlayerCommandOutboxInvalid
	}
	if player.ID <= 0 || player.RoomID <= 0 || room.ID != player.RoomID || pid <= 0 || generation == 0 {
		return 0, errPlayerCommandOutboxInvalid
	}
	if err := validatePlayerCommandOutboxIdentity(room, pid, generation); err != nil {
		return 0, err
	}
	if strings.TrimSpace(action) == "" || strings.TrimSpace(command) == "" || containsCommandSeparator(command) {
		return 0, errPlayerCommandOutboxInvalid
	}
	if err := validatePlayerCommandField("玩家名", player.Name); err != nil || containsCommandSeparator(reason) {
		return 0, errPlayerCommandOutboxInvalid
	}
	var desired interface{}
	if desiredBanned != nil {
		desired = *desiredBanned
	}
	tx, err := db.DB.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin player command outbox transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.Exec(`
		INSERT INTO player_command_outbox (
			room_id, player_id, room_name_snapshot, server_type_snapshot,
			player_name, action, command, reason, desired_banned, pid, generation,
			written_bytes, dispatch_outcome, status, attempts, last_error
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 0, '')
	`, room.ID, player.ID, room.Name, room.ServerType, player.Name, action, command, reason, desired, pid, generation, playerCommandOutboxDispatchNotAttempted, playerCommandOutboxPending)
	if err != nil {
		return 0, fmt.Errorf("insert player command outbox intent: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read player command outbox id: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit player command outbox intent: %w", err)
	}
	return id, nil
}

func claimPlayerCommandOutbox(id int64) error {
	if db.DB == nil || id <= 0 {
		return errPlayerCommandOutboxInvalid
	}
	result, err := db.DB.Exec(`
		UPDATE player_command_outbox
		SET status = ?, attempts = attempts + 1,
			attempt_started_at = CURRENT_TIMESTAMP,
			dispatch_outcome = ?,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = ?
	`, playerCommandOutboxDispatching, playerCommandOutboxDispatchAttempting, id, playerCommandOutboxPending)
	if err != nil {
		return fmt.Errorf("claim player command outbox intent: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect player command outbox claim: %w", err)
	}
	if rows != 1 {
		return errPlayerCommandOutboxClaimed
	}
	return nil
}

// markPlayerCommandOutboxClaimFailure records a claim/database failure only
// while the intent is still pending. A competing reconciler or retry worker
// may have already moved the row to dispatching/sent; those states must be
// left untouched because they carry a potentially real process write.
func markPlayerCommandOutboxClaimFailure(id int64, cause error) error {
	if db.DB == nil || id <= 0 {
		return errPlayerCommandOutboxInvalid
	}
	lastError := ""
	if cause != nil {
		lastError = cause.Error()
	}
	result, err := db.DB.Exec(`
		UPDATE player_command_outbox
		SET status = ?, last_error = ?, dispatch_outcome = ?,
			resolved_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = ? AND dispatch_outcome = ?
	`, playerCommandOutboxFailed, lastError, playerCommandOutboxDispatchKnownFailure, id, playerCommandOutboxPending, playerCommandOutboxDispatchNotAttempted)
	if err != nil {
		return fmt.Errorf("mark player command outbox claim failure: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect player command outbox claim failure: %w", err)
	}
	if rows == 1 {
		return nil
	}
	var existingStatus, existingOutcome sql.NullString
	if err := db.DB.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE id = ?`, id).Scan(&existingStatus, &existingOutcome); err != nil {
		return fmt.Errorf("inspect player command outbox claim failure status: %w", err)
	}
	if existingStatus.Valid && existingOutcome.Valid &&
		existingStatus.String == playerCommandOutboxFailed &&
		existingOutcome.String == playerCommandOutboxDispatchKnownFailure {
		return nil
	}
	return fmt.Errorf("player command outbox %d claim state changed to status=%q outcome=%q", id, nullableOutboxStatus(existingStatus), nullableOutboxStatus(existingOutcome))
}

func markPlayerCommandOutbox(id int64, status string, cause error) error {
	return markPlayerCommandOutboxWithDetails(id, status, cause, 0)
}

func markPlayerCommandOutboxWithDetails(id int64, status string, cause error, writtenBytes int) error {
	// This compatibility wrapper is used only by older in-package callers. The
	// safe default is the state immediately preceding a terminal dispatch
	// verdict; callers that know the precise phase should use
	// markPlayerCommandOutboxFromExpectedStatus directly.
	expectedStatus := playerCommandOutboxDispatching
	if status == playerCommandOutboxLocalPersistFailed {
		expectedStatus = playerCommandOutboxSent
	}
	return markPlayerCommandOutboxFromExpectedStatus(id, status, cause, writtenBytes, expectedStatus)
}

// markPlayerCommandOutboxFromExpectedStatus records a terminal outbox verdict
// only if the row is still in the phase owned by the caller. A broad
// pending/dispatching/sent predicate is unsafe: a competing worker may have
// already observed the process write and advanced the same intent. In that
// case the update must fail closed and preserve the competing state.
func markPlayerCommandOutboxFromExpectedStatus(id int64, status string, cause error, writtenBytes int, expectedStatus string) error {
	if db.DB == nil || id <= 0 {
		return errPlayerCommandOutboxInvalid
	}
	if status != playerCommandOutboxFailed &&
		status != playerCommandOutboxUncertain &&
		status != playerCommandOutboxLocalPersistFailed {
		return errPlayerCommandOutboxInvalid
	}
	if expectedStatus != playerCommandOutboxDispatching && expectedStatus != playerCommandOutboxSent {
		return errPlayerCommandOutboxInvalid
	}
	lastError := ""
	if cause != nil {
		lastError = cause.Error()
	}
	dispatchOutcome := playerCommandOutboxDispatchOutcomeForStatus(status)
	if writtenBytes < 0 {
		writtenBytes = 0
	}
	markSentAt := 0
	// A successful process write followed by a failed receipt update is still
	// delivery evidence, even though the row remains in dispatching until this
	// transition. Preserve that fact for reconciliation operators.
	if status == playerCommandOutboxLocalPersistFailed && expectedStatus == playerCommandOutboxDispatching {
		markSentAt = 1
	}
	result, err := db.DB.Exec(`
		UPDATE player_command_outbox
		SET status = ?, last_error = ?,
			written_bytes = CASE WHEN ? > 0 THEN ? ELSE COALESCE(written_bytes, 0) END,
			sent_at = CASE WHEN ? = 1 THEN COALESCE(sent_at, CURRENT_TIMESTAMP) ELSE sent_at END,
			dispatch_outcome = ?, resolved_at = CURRENT_TIMESTAMP,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = ? AND dispatch_outcome = ?
	`, status, lastError, writtenBytes, writtenBytes, markSentAt, dispatchOutcome, id, expectedStatus, playerCommandOutboxDispatchOutcomeForStatus(expectedStatus))
	if err != nil {
		return fmt.Errorf("mark player command outbox %s: %w", status, err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect player command outbox %s: %w", status, err)
	}
	if rows == 1 {
		return nil
	}
	// Idempotent recovery is useful after a process receives a duplicate
	// shutdown signal. Treat an already terminal row with the same status as
	// success; never overwrite a different terminal verdict.
	var existingStatus, existingOutcome sql.NullString
	if err := db.DB.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE id = ?`, id).Scan(&existingStatus, &existingOutcome); err != nil {
		return fmt.Errorf("inspect player command outbox status: %w", err)
	}
	if existingStatus.Valid && existingOutcome.Valid &&
		existingStatus.String == status &&
		existingOutcome.String == dispatchOutcome {
		return nil
	}
	return fmt.Errorf("player command outbox %d state changed from expected status=%q outcome=%q to status=%q outcome=%q",
		id, expectedStatus, playerCommandOutboxDispatchOutcomeForStatus(expectedStatus),
		nullableOutboxStatus(existingStatus), nullableOutboxStatus(existingOutcome))
}

func playerCommandOutboxDispatchOutcomeForStatus(status string) string {
	switch status {
	case playerCommandOutboxPending:
		return playerCommandOutboxDispatchNotAttempted
	case playerCommandOutboxDispatching:
		return playerCommandOutboxDispatchAttempting
	case playerCommandOutboxSent, playerCommandOutboxCompleted:
		return playerCommandOutboxDispatchSent
	case playerCommandOutboxFailed:
		return playerCommandOutboxDispatchKnownFailure
	case playerCommandOutboxUncertain:
		return playerCommandOutboxDispatchUnknown
	case playerCommandOutboxLocalPersistFailed:
		return playerCommandOutboxDispatchLocalPersisted
	default:
		return playerCommandOutboxDispatchNotAttempted
	}
}

// canonicalPlayerCommandOutboxState validates the persisted state pair before
// it is exposed or reconciled. The two columns are a single state machine:
// accepting one without the other can turn a delivered command into a false
// retry or hide a delivery receipt. The legacy applied alias is accepted only
// by startup reconciliation, where it is immediately converted to completed.
func canonicalPlayerCommandOutboxState(status, dispatchOutcome string, allowLegacyApplied bool) (string, string, error) {
	if strings.TrimSpace(status) == "" {
		return "", "", fmt.Errorf("player command outbox status 为空")
	}
	canonicalStatus := status
	if status == playerCommandOutboxLegacyApplied && allowLegacyApplied {
		canonicalStatus = playerCommandOutboxCompleted
	} else if status == playerCommandOutboxLegacyApplied {
		return "", "", fmt.Errorf("player command outbox contains legacy status %q", status)
	}
	if !isPlayerCommandOutboxStateStatus(canonicalStatus) {
		return "", "", fmt.Errorf("player command outbox contains unsupported status %q", status)
	}
	expectedOutcome := playerCommandOutboxDispatchOutcomeForStatus(canonicalStatus)
	if strings.TrimSpace(dispatchOutcome) == "" {
		return "", "", fmt.Errorf("player command outbox status %q has empty dispatch_outcome", status)
	}
	if status == playerCommandOutboxLegacyApplied && allowLegacyApplied && dispatchOutcome == playerCommandOutboxDispatchNotAttempted {
		// Intermediate builds could create an applied row before the outcome
		// column was populated. The applied status itself is delivery evidence;
		// preserve it as the canonical sent receipt during this one-time alias
		// migration.
		return canonicalStatus, playerCommandOutboxDispatchSent, nil
	}
	if dispatchOutcome != expectedOutcome {
		return "", "", fmt.Errorf(
			"player command outbox status=%q conflicts with dispatch_outcome=%q (want %q)",
			status, dispatchOutcome, expectedOutcome,
		)
	}
	return canonicalStatus, expectedOutcome, nil
}

// validatePlayerCommandOutboxDeliveryEvidence keeps the durable delivery
// columns consistent with the state machine. In particular, a known failure
// is the only state that may be replayed, so it must never carry evidence that
// bytes reached the runtime. Partial writes are outcome-unknown and must be
// represented as uncertain instead of being downgraded to failed.
func validatePlayerCommandOutboxDeliveryEvidence(
	status string,
	dispatchOutcome string,
	writtenBytes sql.NullInt64,
	sentAt sql.NullString,
) error {
	canonicalStatus, _, err := canonicalPlayerCommandOutboxState(status, dispatchOutcome, false)
	if err != nil {
		return err
	}
	if writtenBytes.Valid && writtenBytes.Int64 < 0 {
		return fmt.Errorf("outbox written_bytes 为负数: %d", writtenBytes.Int64)
	}
	if canonicalStatus != playerCommandOutboxFailed {
		return nil
	}
	hasWrittenEvidence := writtenBytes.Valid && writtenBytes.Int64 != 0
	hasSentEvidence := sentAt.Valid && strings.TrimSpace(sentAt.String) != ""
	if hasWrittenEvidence || hasSentEvidence {
		return fmt.Errorf("failed/known_failure 状态携带投递证据 (written_bytes=%d sent_at=%t)，应标记为 uncertain", writtenBytes.Int64, hasSentEvidence)
	}
	return nil
}

func isPlayerCommandOutboxStateStatus(status string) bool {
	switch status {
	case playerCommandOutboxPending, playerCommandOutboxDispatching,
		playerCommandOutboxSent, playerCommandOutboxFailed,
		playerCommandOutboxUncertain, playerCommandOutboxLocalPersistFailed,
		playerCommandOutboxCompleted:
		return true
	default:
		return false
	}
}

func playerCommandWrittenBytes(command string, err error) int {
	var processErr *utils.ProcessCommandError
	if err != nil && errors.As(err, &processErr) && processErr != nil && processErr.Written > 0 {
		return processErr.Written
	}
	if err == nil {
		return len([]byte(command)) + 1
	}
	return 0
}

func markPlayerCommandOutboxSent(id int64) error {
	return markPlayerCommandOutboxSentWithBytes(id, 0)
}

func markPlayerCommandOutboxSentWithBytes(id int64, writtenBytes int) error {
	if db.DB == nil || id <= 0 {
		return errPlayerCommandOutboxInvalid
	}
	if writtenBytes < 0 {
		return errPlayerCommandOutboxInvalid
	}
	result, err := db.DB.Exec(`
		UPDATE player_command_outbox
		SET status = ?, sent_at = COALESCE(sent_at, CURRENT_TIMESTAMP),
			written_bytes = CASE WHEN ? > 0 THEN ? ELSE COALESCE(written_bytes, 0) END,
			dispatch_outcome = ?,
			last_error = '', updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = ? AND dispatch_outcome = ?
	`, playerCommandOutboxSent, writtenBytes, writtenBytes, playerCommandOutboxDispatchSent, id, playerCommandOutboxDispatching, playerCommandOutboxDispatchAttempting)
	if err != nil {
		return fmt.Errorf("mark player command outbox sent: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect player command outbox sent: %w", err)
	}
	if rows == 1 {
		return nil
	}
	var existingStatus, existingOutcome sql.NullString
	if err := db.DB.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE id = ?`, id).Scan(&existingStatus, &existingOutcome); err != nil {
		return fmt.Errorf("inspect player command outbox status: %w", err)
	}
	if existingStatus.Valid && existingOutcome.Valid &&
		existingStatus.String == playerCommandOutboxSent &&
		existingOutcome.String == playerCommandOutboxDispatchSent {
		return nil
	}
	return fmt.Errorf("player command outbox %d state changed to status=%q outcome=%q",
		id, nullableOutboxStatus(existingStatus), nullableOutboxStatus(existingOutcome))
}

func finalizePlayerCommandOutbox(id int64, finalize func(*sql.Tx) error) error {
	if db.DB == nil || id <= 0 || finalize == nil {
		return errPlayerCommandOutboxInvalid
	}
	var err error
	for attempt := 1; attempt <= playerCommandOutboxFinalizeMaxAttempts; attempt++ {
		err = finalizePlayerCommandOutboxOnce(id, finalize)
		if err == nil || !isSQLiteBusy(err) {
			return err
		}
		if attempt < playerCommandOutboxFinalizeMaxAttempts {
			time.Sleep(time.Duration(attempt) * playerCommandOutboxFinalizeRetryDelay)
		}
	}
	return fmt.Errorf("finalize player command local mutation after %d SQLite busy attempts: %w", playerCommandOutboxFinalizeMaxAttempts, err)
}

func finalizePlayerCommandOutboxOnce(id int64, finalize func(*sql.Tx) error) error {
	tx, err := db.DB.Begin()
	if err != nil {
		return fmt.Errorf("begin player command local mutation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var currentStatus, currentOutcome sql.NullString
	if err := tx.QueryRow(`SELECT status, dispatch_outcome FROM player_command_outbox WHERE id = ?`, id).Scan(&currentStatus, &currentOutcome); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("player command outbox %d does not exist", id)
		}
		return fmt.Errorf("read player command outbox status: %w", err)
	}
	if !currentStatus.Valid || !currentOutcome.Valid ||
		currentStatus.String != playerCommandOutboxSent ||
		currentOutcome.String != playerCommandOutboxDispatchSent {
		return fmt.Errorf("player command outbox %d is not ready for completion (status=%q outcome=%q)", id, currentStatus.String, currentOutcome.String)
	}
	if err := finalize(tx); err != nil {
		return err
	}
	result, err := tx.Exec(`
		UPDATE player_command_outbox
		SET status = ?, sent_at = COALESCE(sent_at, CURRENT_TIMESTAMP),
			resolved_at = CURRENT_TIMESTAMP, last_error = '',
			updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = ? AND dispatch_outcome = ?
	`, playerCommandOutboxCompleted, id, playerCommandOutboxSent, playerCommandOutboxDispatchSent)
	if err != nil {
		return fmt.Errorf("mark player command outbox completed: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect player command outbox completed: %w", err)
	}
	if rows != 1 {
		return fmt.Errorf("player command outbox %d is no longer pending completion", id)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit player command local mutation: %w", err)
	}
	return nil
}

// ReconcilePlayerCommandOutbox is called after database initialization and
// before services begin accepting writes. A dispatching row has an ambiguous
// process-write outcome after a prior panel crash, so it is resolved to
// uncertain. A sent row proves the process write completed but not the local
// mutation, so it becomes local_persist_failed. A pending/not_attempted row was
// durably recorded before any transport claim; it is closed as failed with an
// explicit recovery reason so it cannot remain permanently unresolvable. None
// of these states is replayed automatically because a retry could affect a
// newly restarted process or a different player with the same name.
func ReconcilePlayerCommandOutbox() (PlayerCommandOutboxReconcileReport, error) {
	var report PlayerCommandOutboxReconcileReport
	if db.DB == nil {
		return report, fmt.Errorf("玩家命令 outbox 数据库未初始化")
	}
	tx, err := db.DB.Begin()
	if err != nil {
		return report, fmt.Errorf("begin player command outbox reconciliation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Validate the complete table before changing any row. This keeps a single
	// malformed status/outcome pair from being silently folded into uncertain or
	// local_persist_failed, and makes the reconciliation transaction all-or-
	// nothing from an operator's point of view.
	type outboxRecoveryState struct {
		id               int64
		status           string
		dispatchOutcome  string
		writtenBytes     sql.NullInt64
		sentAt           sql.NullString
		canonicalStatus  string
		canonicalOutcome string
	}
	recoveryRows, err := tx.Query(`
		SELECT id, status, dispatch_outcome, written_bytes, sent_at
		FROM player_command_outbox
		ORDER BY id
	`)
	if err != nil {
		return report, fmt.Errorf("读取 player command outbox 状态失败: %w", err)
	}
	recoveryStates := make([]outboxRecoveryState, 0)
	for recoveryRows.Next() {
		var id int64
		var status, dispatchOutcome sql.NullString
		var writtenBytes sql.NullInt64
		var sentAt sql.NullString
		if err := recoveryRows.Scan(&id, &status, &dispatchOutcome, &writtenBytes, &sentAt); err != nil {
			_ = recoveryRows.Close()
			return report, fmt.Errorf("扫描 player command outbox 状态失败: %w", err)
		}
		if !status.Valid || !dispatchOutcome.Valid {
			_ = recoveryRows.Close()
			return report, fmt.Errorf("player command outbox %d status/dispatch_outcome 不能为 NULL", id)
		}
		canonicalStatus, canonicalOutcome, err := canonicalPlayerCommandOutboxState(status.String, dispatchOutcome.String, true)
		if err != nil {
			_ = recoveryRows.Close()
			return report, fmt.Errorf("reconciliation 拒绝 outbox %d: %w", id, err)
		}
		if err := validatePlayerCommandOutboxDeliveryEvidence(status.String, dispatchOutcome.String, writtenBytes, sentAt); err != nil {
			_ = recoveryRows.Close()
			return report, fmt.Errorf("reconciliation 拒绝 outbox %d: %w", id, err)
		}
		recoveryStates = append(recoveryStates, outboxRecoveryState{
			id:               id,
			status:           status.String,
			dispatchOutcome:  dispatchOutcome.String,
			writtenBytes:     writtenBytes,
			sentAt:           sentAt,
			canonicalStatus:  canonicalStatus,
			canonicalOutcome: canonicalOutcome,
		})
	}
	if err := recoveryRows.Err(); err != nil {
		_ = recoveryRows.Close()
		return report, fmt.Errorf("遍历 player command outbox 状态失败: %w", err)
	}
	if err := recoveryRows.Close(); err != nil {
		return report, fmt.Errorf("关闭 player command outbox 状态结果失败: %w", err)
	}
	for _, state := range recoveryStates {
		if state.status == state.canonicalStatus && state.dispatchOutcome == state.canonicalOutcome {
			continue
		}
		result, err := tx.Exec(`
			UPDATE player_command_outbox
			SET status = ?, dispatch_outcome = ?,
				sent_at = COALESCE(sent_at, CURRENT_TIMESTAMP),
				resolved_at = COALESCE(resolved_at, CURRENT_TIMESTAMP),
				updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND status = ? AND dispatch_outcome = ?
		`, state.canonicalStatus, state.canonicalOutcome, state.id, state.status, state.dispatchOutcome)
		if err != nil {
			return report, fmt.Errorf("迁移 legacy player command outbox %d 失败: %w", state.id, err)
		}
		rowsAffected, err := result.RowsAffected()
		if err != nil {
			return report, fmt.Errorf("检查 legacy player command outbox %d 迁移结果失败: %w", state.id, err)
		}
		if rowsAffected != 1 {
			return report, fmt.Errorf("legacy player command outbox %d 状态已被其他 worker 改写，拒绝覆盖", state.id)
		}
	}
	var countErr error
	if report.Dispatching, countErr = scanSQLiteInt64AsInt(
		tx.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE status = ?`, playerCommandOutboxDispatching),
		"dispatching count",
	); countErr != nil {
		return report, fmt.Errorf("count dispatching player commands: %w", countErr)
	}
	if report.Sent, countErr = scanSQLiteInt64AsInt(
		tx.QueryRow(`SELECT COUNT(*) FROM player_command_outbox WHERE status = ?`, playerCommandOutboxSent),
		"sent count",
	); countErr != nil {
		return report, fmt.Errorf("count sent player commands: %w", countErr)
	}
	result, err := tx.Exec(`
		UPDATE player_command_outbox
		SET status = ?, resolved_at = CURRENT_TIMESTAMP,
			dispatch_outcome = ?,
			last_error = CASE
				WHEN TRIM(COALESCE(last_error, '')) = '' THEN 'panel restarted before local reconciliation'
				ELSE last_error || '; panel restarted before local reconciliation'
			END,
			updated_at = CURRENT_TIMESTAMP
		WHERE status = ? AND dispatch_outcome = ?
	`, playerCommandOutboxUncertain, playerCommandOutboxDispatchUnknown, playerCommandOutboxDispatching, playerCommandOutboxDispatchAttempting)
	if err != nil {
		return report, fmt.Errorf("reconcile dispatching player commands: %w", err)
	}
	markedUncertain, err := result.RowsAffected()
	if err != nil {
		return report, fmt.Errorf("inspect reconciled player commands: %w", err)
	}
	report.MarkedUncertain, err = sqliteInt64ToInt(markedUncertain, "marked uncertain count")
	if err != nil {
		return report, fmt.Errorf("inspect reconciled player commands: %w", err)
	}
	result, err = tx.Exec(`
		UPDATE player_command_outbox
		SET status = ?, resolved_at = CURRENT_TIMESTAMP,
			dispatch_outcome = ?,
			last_error = CASE
				WHEN TRIM(COALESCE(last_error, '')) = '' THEN 'panel restarted after command delivery before local reconciliation'
				ELSE last_error || '; panel restarted after command delivery before local reconciliation'
			END,
			updated_at = CURRENT_TIMESTAMP
		WHERE status = ? AND dispatch_outcome = ?
	`, playerCommandOutboxLocalPersistFailed, playerCommandOutboxDispatchLocalPersisted, playerCommandOutboxSent, playerCommandOutboxDispatchSent)
	if err != nil {
		return report, fmt.Errorf("reconcile sent player commands: %w", err)
	}
	markedLocalPersistFailed, err := result.RowsAffected()
	if err != nil {
		return report, fmt.Errorf("inspect reconciled sent player commands: %w", err)
	}
	report.MarkedLocalPersistFailed, err = sqliteInt64ToInt(markedLocalPersistFailed, "marked local-persist-failed count")
	if err != nil {
		return report, fmt.Errorf("inspect reconciled sent player commands: %w", err)
	}
	result, err = tx.Exec(`
		UPDATE player_command_outbox
		SET status = ?, resolved_at = CURRENT_TIMESTAMP,
			dispatch_outcome = ?,
			last_error = CASE
				WHEN TRIM(COALESCE(last_error, '')) = '' THEN 'panel restarted before command dispatch'
				ELSE last_error || '; panel restarted before command dispatch'
			END,
			updated_at = CURRENT_TIMESTAMP
		WHERE status = ? AND dispatch_outcome = ?
	`, playerCommandOutboxFailed, playerCommandOutboxDispatchKnownFailure, playerCommandOutboxPending, playerCommandOutboxDispatchNotAttempted)
	if err != nil {
		return report, fmt.Errorf("reconcile pending player commands: %w", err)
	}
	markedPendingFailed, err := result.RowsAffected()
	if err != nil {
		return report, fmt.Errorf("inspect reconciled pending player commands: %w", err)
	}
	report.MarkedPendingFailed, err = sqliteInt64ToInt(markedPendingFailed, "marked pending-failed count")
	if err != nil {
		return report, fmt.Errorf("inspect reconciled pending player commands: %w", err)
	}
	rows, err := tx.Query(`SELECT status, dispatch_outcome, COUNT(*) FROM player_command_outbox GROUP BY status, dispatch_outcome`)
	if err != nil {
		return report, fmt.Errorf("read player command outbox summary: %w", err)
	}
	for rows.Next() {
		var status, dispatchOutcome sql.NullString
		var count int64
		if err := rows.Scan(&status, &dispatchOutcome, &count); err != nil {
			_ = rows.Close()
			return report, fmt.Errorf("scan player command outbox summary: %w", err)
		}
		if count < 0 || count > int64(^uint(0)>>1) {
			_ = rows.Close()
			return report, fmt.Errorf("player command outbox status count out of range: %d", count)
		}
		statusValue := nullableOutboxStatus(status)
		outcomeValue := nullableOutboxStatus(dispatchOutcome)
		if !status.Valid || !dispatchOutcome.Valid {
			_ = rows.Close()
			return report, fmt.Errorf("player command outbox summary contains NULL state: status=%q outcome=%q", statusValue, outcomeValue)
		}
		if _, _, stateErr := canonicalPlayerCommandOutboxState(status.String, dispatchOutcome.String, false); stateErr != nil {
			_ = rows.Close()
			return report, fmt.Errorf("player command outbox summary state invalid: %w", stateErr)
		}
		countInt := int(count)
		switch statusValue {
		case playerCommandOutboxPending:
			report.Pending = countInt
		case playerCommandOutboxUncertain:
			report.Uncertain = countInt
		case playerCommandOutboxFailed:
			report.Failed = countInt
		case playerCommandOutboxLocalPersistFailed:
			report.LocalPersistFailed = countInt
		case playerCommandOutboxCompleted:
			report.Completed = countInt
			report.Applied = countInt
		default:
			_ = rows.Close()
			return report, fmt.Errorf("player command outbox contains unsupported status %q", statusValue)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return report, fmt.Errorf("iterate player command outbox summary: %w", err)
	}
	if err := rows.Close(); err != nil {
		return report, fmt.Errorf("close player command outbox summary: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return report, fmt.Errorf("commit player command outbox reconciliation: %w", err)
	}
	recoveredLateAck, deferredLateAck, err := recoverVerifiedTShockUnbanLateAcknowledgements()
	if err != nil {
		return report, fmt.Errorf("recover verified TShock unban late acknowledgements: %w", err)
	}
	report.RecoveredLateAck = recoveredLateAck
	report.DeferredLateAck = deferredLateAck
	if recoveredLateAck > 0 {
		report.LocalPersistFailed -= recoveredLateAck
		if report.LocalPersistFailed < 0 {
			report.LocalPersistFailed = 0
		}
		report.Completed += recoveredLateAck
		report.Applied = report.Completed
	}
	if report.MarkedUncertain > 0 || report.MarkedLocalPersistFailed > 0 || report.MarkedPendingFailed > 0 || report.Pending > 0 || report.Uncertain > 0 || report.LocalPersistFailed > 0 {
		log.Printf("[WARN] 玩家命令 outbox 需要人工 reconciliation: pending=%d dispatching=%d markedPendingFailed=%d markedUncertain=%d sent=%d markedLocalPersistFailed=%d uncertain=%d localPersistFailed=%d recoveredLateAck=%d deferredLateAck=%d", report.Pending, report.Dispatching, report.MarkedPendingFailed, report.MarkedUncertain, report.Sent, report.MarkedLocalPersistFailed, report.Uncertain, report.LocalPersistFailed, report.RecoveredLateAck, report.DeferredLateAck)
	}
	return report, nil
}

// playerCommandOutboxTime is kept local to this file so tests can decode
// nullable SQLite timestamps consistently without making the API payload part
// of the public contract.
func playerCommandOutboxTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time
	return &t
}

func nullableOutboxStatus(value sql.NullString) string {
	if !value.Valid {
		return "<null>"
	}
	return value.String
}

func sqliteInt64ToInt(value int64, field string) (int, error) {
	if value < 0 || value > int64(^uint(0)>>1) {
		return 0, fmt.Errorf("outbox %s 超出本机 int 范围: %d", field, value)
	}
	return int(value), nil
}

type sqliteInt64Scanner interface {
	Scan(dest ...interface{}) error
}

func scanSQLiteInt64AsInt(scanner sqliteInt64Scanner, field string) (int, error) {
	if scanner == nil {
		return 0, fmt.Errorf("outbox %s scanner 为空", field)
	}
	var value int64
	if err := scanner.Scan(&value); err != nil {
		return 0, err
	}
	return sqliteInt64ToInt(value, field)
}
