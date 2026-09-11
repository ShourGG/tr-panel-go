package api

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"

	"terraria-panel/db"
)

// Durable runtime-finalization markers complement the in-memory generation
// guard. Older/custom test databases may not have the table yet; in that case
// callers retain the existing memory-only behavior and the error is logged
// rather than turning a read-only runtime reconciliation into a hard failure.
type durableRuntimeFinalization struct {
	PID           int
	Generation    uint64
	Finalized     bool
	RetryRequired bool
}

// Older databases may not have the marker table yet. Keep that situation
// soft for compatibility, but let callers distinguish it from a successful
// durable write so they do not clear retry intent prematurely.
var errRuntimeFinalizationPersistenceUnavailable = errors.New("房间收尾 marker 持久化不可用")

// Replaceable in contract tests so storage failures can be exercised without
// closing the shared SQLite handle underneath unrelated fixtures.
var persistDurableRuntimeFinalizationForRuntimeState = persistDurableRuntimeFinalization

// Replaceable in contract tests so a read-side SQLite failure can be checked
// without closing the shared database handle underneath other fixtures.
var loadDurableRuntimeFinalizationForRuntimeState = loadDurableRuntimeFinalizationWithError

// These hooks keep the lifecycle contracts deterministic when the database
// operation itself fails. Production always uses the concrete functions.
var clearDurableRuntimeFinalizationRetryForRuntimeState = clearDurableRuntimeFinalizationRetry
var deleteDurableRuntimeFinalizationForRuntimeState = deleteDurableRuntimeFinalization

// loadDurableRuntimeFinalization keeps the historical bool-only contract for
// callers that only need a best-effort read (for example diagnostics). Runtime
// lifecycle decisions use the error-returning variant below so a transient
// SQLite read failure cannot be mistaken for an absent completion receipt.
func loadDurableRuntimeFinalization(roomID int) (durableRuntimeFinalization, bool) {
	marker, exists, err := loadDurableRuntimeFinalizationWithError(roomID)
	if err != nil && !isSoftRuntimeFinalizationPersistenceError(err) {
		log.Printf("[WARN] 读取房间 %d 持久化收尾 marker 失败: %v", roomID, err)
	}
	return marker, exists
}

func loadDurableRuntimeFinalizationWithError(roomID int) (durableRuntimeFinalization, bool, error) {
	if roomID <= 0 || db.DB == nil {
		if roomID > 0 && db.DB == nil {
			return durableRuntimeFinalization{}, false, errRuntimeFinalizationPersistenceUnavailable
		}
		return durableRuntimeFinalization{}, false, nil
	}
	// A failed invalidation is a durable-cleanup uncertainty, not evidence
	// that the old marker still belongs to the current room generation. The
	// lifecycle layer keeps this tombstone until a neutralization/delete or a
	// successful new marker write completes.
	if runtimeFinalizationInvalidationIsPending(roomID) {
		return durableRuntimeFinalization{}, false, nil
	}
	var marker durableRuntimeFinalization
	var finalized, retryRequired int
	err := db.DB.QueryRow(`
		SELECT pid, generation, finalized, retry_required
		FROM room_runtime_finalization
		WHERE room_id = ?
	`, roomID).Scan(&marker.PID, &marker.Generation, &finalized, &retryRequired)
	if errors.Is(err, sql.ErrNoRows) {
		return durableRuntimeFinalization{}, false, nil
	}
	if err != nil {
		if isMissingRuntimeFinalizationTable(err) {
			return durableRuntimeFinalization{}, false, errRuntimeFinalizationPersistenceUnavailable
		}
		return durableRuntimeFinalization{}, false, fmt.Errorf("读取房间 %d 持久化收尾 marker 失败: %w", roomID, err)
	}
	marker.Finalized = finalized != 0
	marker.RetryRequired = retryRequired != 0
	return marker, true, nil
}

func persistDurableRuntimeFinalization(roomID, pid int, generation uint64, finalized, retryRequired bool) error {
	if roomID <= 0 {
		return nil
	}
	if db.DB == nil {
		return errRuntimeFinalizationPersistenceUnavailable
	}
	_, err := db.DB.Exec(`
		INSERT INTO room_runtime_finalization (
			room_id, pid, generation, finalized, retry_required, updated_at
		) VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(room_id) DO UPDATE SET
			pid = excluded.pid,
			generation = excluded.generation,
			finalized = excluded.finalized,
			retry_required = excluded.retry_required,
			updated_at = CURRENT_TIMESTAMP
	`, roomID, pid, generation, boolToSQLiteInt(finalized), boolToSQLiteInt(retryRequired))
	if err == nil {
		return nil
	}
	if isMissingRuntimeFinalizationTable(err) {
		return errRuntimeFinalizationPersistenceUnavailable
	}
	log.Printf("[WARN] 保存房间 %d 持久化收尾 marker 失败: %v", roomID, err)
	return err
}

func markDurableRuntimeFinalizationRetry(roomID int) error {
	if roomID <= 0 {
		return nil
	}
	if db.DB == nil {
		return errRuntimeFinalizationPersistenceUnavailable
	}
	_, err := db.DB.Exec(`
		INSERT INTO room_runtime_finalization (
			room_id, pid, generation, finalized, retry_required, updated_at
		) VALUES (?, 0, 0, 0, 1, CURRENT_TIMESTAMP)
		ON CONFLICT(room_id) DO UPDATE SET
			pid = 0,
			generation = 0,
			finalized = 0,
			retry_required = 1,
			updated_at = CURRENT_TIMESTAMP
	`, roomID)
	if err == nil {
		return nil
	}
	if isMissingRuntimeFinalizationTable(err) {
		return errRuntimeFinalizationPersistenceUnavailable
	}
	log.Printf("[WARN] 保存房间 %d 收尾重试 marker 失败: %v", roomID, err)
	return fmt.Errorf("保存房间 %d 收尾重试 marker 失败: %w", roomID, err)
}

func clearDurableRuntimeFinalizationRetry(roomID int) error {
	if roomID <= 0 {
		return nil
	}
	if db.DB == nil {
		return errRuntimeFinalizationPersistenceUnavailable
	}
	_, err := db.DB.Exec(`
		UPDATE room_runtime_finalization
		SET retry_required = 0, updated_at = CURRENT_TIMESTAMP
		WHERE room_id = ?
	`, roomID)
	if err != nil {
		if isMissingRuntimeFinalizationTable(err) {
			return errRuntimeFinalizationPersistenceUnavailable
		}
		log.Printf("[WARN] 清除房间 %d 收尾重试 marker 失败: %v", roomID, err)
		return fmt.Errorf("清除房间 %d 收尾重试 marker 失败: %w", roomID, err)
	}
	// Remove the now-inert row as a housekeeping step. Callers only forget the
	// in-memory retry intent after both operations succeed, so a failure here
	// cannot turn a known retry into a silent success.
	if _, err := db.DB.Exec(`
		DELETE FROM room_runtime_finalization
		WHERE room_id = ? AND finalized = 0 AND retry_required = 0
	`, roomID); err != nil {
		if isMissingRuntimeFinalizationTable(err) {
			return errRuntimeFinalizationPersistenceUnavailable
		}
		log.Printf("[WARN] 清理房间 %d 空收尾 marker 失败: %v", roomID, err)
		return fmt.Errorf("清理房间 %d 空收尾 marker 失败: %w", roomID, err)
	}
	return nil
}

func deleteDurableRuntimeFinalization(roomID int) error {
	if roomID <= 0 {
		return nil
	}
	if db.DB == nil {
		return errRuntimeFinalizationPersistenceUnavailable
	}
	// Neutralize first. If the subsequent DELETE is interrupted, an old
	// finalized=true row must not remain capable of suppressing a new room
	// generation that reuses the numeric room ID.
	if _, err := db.DB.Exec(`
		UPDATE room_runtime_finalization
		SET pid = 0, generation = 0, finalized = 0, retry_required = 0,
			updated_at = CURRENT_TIMESTAMP
		WHERE room_id = ?
	`, roomID); err != nil {
		if isMissingRuntimeFinalizationTable(err) {
			return errRuntimeFinalizationPersistenceUnavailable
		}
		log.Printf("[WARN] 使房间 %d 持久化收尾 marker 失效失败: %v", roomID, err)
		return fmt.Errorf("使房间 %d 持久化收尾 marker 失效失败: %w", roomID, err)
	}
	if _, err := db.DB.Exec(`DELETE FROM room_runtime_finalization WHERE room_id = ?`, roomID); err != nil {
		if isMissingRuntimeFinalizationTable(err) {
			return errRuntimeFinalizationPersistenceUnavailable
		}
		log.Printf("[WARN] 删除房间 %d 持久化收尾 marker 失败: %v", roomID, err)
		return fmt.Errorf("删除房间 %d 持久化收尾 marker 失败: %w", roomID, err)
	}
	return nil
}

func boolToSQLiteInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func isMissingRuntimeFinalizationTable(err error) bool {
	return err != nil && (errors.Is(err, sql.ErrNoRows) ||
		containsRuntimeFinalizationTableError(err.Error()))
}

func containsRuntimeFinalizationTableError(message string) bool {
	return strings.Contains(message, "room_runtime_finalization")
}
