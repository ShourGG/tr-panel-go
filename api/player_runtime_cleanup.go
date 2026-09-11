package api

import (
	"fmt"
	"log"
	"time"

	"terraria-panel/db"
)

// finalizeRoomPlayerActivityOnce joins the runtime watcher and explicit room
// lifecycle paths. The caller must hold the room lifecycle lock. A successful
// finalizer is remembered until a new runtime generation is published or the
// room deletion is committed, so retrying a later status/stage operation does
// not repeat player-session/stat updates.
func finalizeRoomPlayerActivityOnce(roomID int, identityPID int, expectedGeneration ...uint64) error {
	var generation uint64
	if len(expectedGeneration) > 0 {
		generation = expectedGeneration[0]
	}
	// runtimeFinalizationWasCompletedForStoppedRoom may normalize a durable
	// positive-PID marker and make one persistence attempt itself. Do not issue
	// that same write a second time in this call; a later lifecycle retry will
	// use retryRuntimeFinalizationDurability instead.
	durabilityPendingBefore := false
	if identityPID == 0 {
		_, durabilityPendingBefore = runtimeFinalizationDurabilityPendingFor(roomID)
	}
	var completed bool
	var markerReadErr error
	if identityPID == 0 {
		completed, markerReadErr = runtimeFinalizationWasCompletedForStoppedRoomWithError(roomID)
	} else if generation != 0 {
		completed, markerReadErr = runtimeFinalizationWasCompletedWithIdentityError(roomID, identityPID, generation, true)
	} else {
		completed, markerReadErr = runtimeFinalizationWasCompletedWithError(roomID, identityPID)
	}
	if markerReadErr != nil && !isSoftRuntimeFinalizationPersistenceError(markerReadErr) {
		// A durable read failure is not evidence that finalization has not run.
		// Stop/restart callers must retry the lifecycle operation instead of
		// running player accounting a second time against an unreadable receipt.
		return fmt.Errorf("读取房间 %d 收尾 marker 失败: %w", roomID, markerReadErr)
	}
	if completed {
		if durabilityPendingBefore {
			if err := retryRuntimeFinalizationDurability(roomID); err != nil {
				// The player/session finalizer already completed. A receipt retry is
				// deliberately best-effort in this lifecycle call: returning the
				// persistence error here would make callers retry the whole stop
				// operation, while the in-memory durability intent already prevents
				// the accounting side effects from running again. Keep the pending
				// intent and let the next lifecycle pass retry the receipt.
				log.Printf("[WARN] 房间 %d 收尾 marker 补写待后续生命周期重试: %v", roomID, err)
			}
		}
		if identityPID == 0 {
			// Keep a retry intent while the completed receipt is still only
			// memory-resident (for example, an older database without the new
			// table). A durable receipt is required before clearing it.
			if _, pending := runtimeFinalizationDurabilityPendingFor(roomID); !pending {
				forgetRuntimeFinalizationRetryMemory(roomID)
			}
		}
		return nil
	}
	if err := finalizeRoomPlayerActivityForRuntimeState(roomID); err != nil {
		if identityPID == 0 {
			if markErr := rememberRuntimeFinalizationRetry(roomID); markErr != nil && !isSoftRuntimeFinalizationPersistenceError(markErr) {
				return fmt.Errorf("%w; 保存房间 %d 收尾重试意图失败: %v", err, roomID, markErr)
			}
		}
		return err
	}
	if generation != 0 {
		return rememberRuntimeFinalizationWithIdentity(roomID, identityPID, generation)
	}
	return rememberRuntimeFinalization(roomID, identityPID)
}

func finalizeRoomPlayerActivity(roomID int) error {
	if roomID <= 0 {
		return nil
	}
	if db.DB == nil {
		return fmt.Errorf("玩家数据库不可用")
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return fmt.Errorf("开始玩家会话清理事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now()
	rows, err := tx.Query(`
		SELECT id, player_id, join_time
		FROM player_sessions
		WHERE room_id = ? AND leave_time IS NULL
	`, roomID)
	if err != nil {
		return fmt.Errorf("查询房间 %d 活跃会话失败: %w", roomID, err)
	}

	type activeSession struct {
		id       int
		playerID int
		joinTime time.Time
	}

	sessions := make([]activeSession, 0)
	for rows.Next() {
		var session activeSession
		if err := rows.Scan(&session.id, &session.playerID, &session.joinTime); err != nil {
			_ = rows.Close()
			return fmt.Errorf("读取房间 %d 活跃会话失败: %w", roomID, err)
		}
		sessions = append(sessions, session)
	}

	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("遍历房间 %d 活跃会话失败: %w", roomID, err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("关闭房间 %d 会话结果集失败: %w", roomID, err)
	}

	for _, session := range sessions {
		duration := int(now.Sub(session.joinTime).Seconds())
		if duration < 0 {
			duration = 0
		}

		result, err := tx.Exec(`
			UPDATE player_sessions
			SET leave_time = ?, duration = ?
			WHERE id = ? AND leave_time IS NULL
		`, now, duration, session.id)
		if err != nil {
			return fmt.Errorf("更新房间 %d 会话 %d 离线时间失败: %w", roomID, session.id, err)
		}
		rowsAffected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("读取房间 %d 会话 %d 收尾结果失败: %w", roomID, session.id, err)
		}
		// A concurrent log-monitor leave may have claimed this session after
		// the snapshot above.  Only the claimant may add play-time stats.
		if rowsAffected != 1 {
			continue
		}

		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO player_stats (player_id, total_play_time, login_count, first_seen)
			VALUES (?, 0, 0, CURRENT_TIMESTAMP)
		`, session.playerID); err != nil {
			return fmt.Errorf("初始化房间 %d 玩家 %d 统计失败: %w", roomID, session.playerID, err)
		}

		if _, err := tx.Exec(`
			UPDATE player_stats
			SET total_play_time = total_play_time + ?, last_logout_time = ?, updated_at = CURRENT_TIMESTAMP
			WHERE player_id = ?
		`, duration, now, session.playerID); err != nil {
			return fmt.Errorf("更新房间 %d 玩家 %d 统计失败: %w", roomID, session.playerID, err)
		}
	}

	if _, err := tx.Exec(`
		UPDATE players
		SET status = 'offline', last_seen = CURRENT_TIMESTAMP
		WHERE room_id = ? AND status != 'offline'
	`, roomID); err != nil {
		return fmt.Errorf("清理房间 %d 玩家在线状态失败: %w", roomID, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交房间 %d 玩家会话清理事务失败: %w", roomID, err)
	}
	return nil
}
