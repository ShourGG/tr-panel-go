package api

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/services"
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
	return closeRoomPlayerSessions(roomID, func(tx *sql.Tx) time.Time {
		return roomPlayerActivityEndTime(tx, roomID, roomPlayerActivityClock())
	})
}

// closeRoomPlayerSessions closes every open session of the room at the time
// endTime reports (never before a session's own join), adds the durations to
// the player stats and re-derives the presence of players shown in this room.
// A player whose last line in the tail of the room log is a leave the log
// monitor never applied closes at that leave instead, if it is earlier.
func closeRoomPlayerSessions(roomID int, endTime func(tx *sql.Tx) time.Time) error {
	if roomID <= 0 {
		return nil
	}
	if db.DB == nil {
		return fmt.Errorf("玩家数据库不可用")
	}
	logLeaves := roomLogTailPlayerLeaves(roomID)

	tx, err := db.DB.Begin()
	if err != nil {
		return fmt.Errorf("开始玩家会话清理事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	endedAt := endTime(tx)
	rows, err := tx.Query(`
		SELECT s.id, s.player_id, s.join_time, COALESCE(p.name, '')
		FROM player_sessions s
		LEFT JOIN players p ON p.id = s.player_id
		WHERE s.room_id = ? AND s.leave_time IS NULL
	`, roomID)
	if err != nil {
		return fmt.Errorf("查询房间 %d 活跃会话失败: %w", roomID, err)
	}

	type activeSession struct {
		id         int
		playerID   int
		joinTime   time.Time
		playerName string
	}

	sessions := make([]activeSession, 0)
	for rows.Next() {
		var session activeSession
		if err := rows.Scan(&session.id, &session.playerID, &session.joinTime, &session.playerName); err != nil {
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
		leaveTime := endedAt
		// Evidence order: a leave line in the log, then the room's exit
		// evidence (exit record, last heartbeat, now) that endTime reports.
		if leftAt, ok := logLeaves[session.playerName]; ok && leftAt.Before(leaveTime) {
			leaveTime = leftAt
		}
		// A join parsed just after the exit evidence (the monitor reads the log
		// a few seconds late) must not produce a negative session.
		if leaveTime.Before(session.joinTime) {
			leaveTime = session.joinTime
		}
		duration := models.SessionSeconds(session.joinTime, leaveTime)

		result, err := tx.Exec(`
			UPDATE player_sessions
			SET leave_time = ?, duration = ?
			WHERE id = ? AND leave_time IS NULL
		`, leaveTime, duration, session.id)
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

		// The leave time comes from exit evidence and can be older than a
		// logout the player has since made elsewhere (a leftover session closed
		// at startup, a crash finalized late); never move the last logout back.
		if _, err := tx.Exec(`
			UPDATE player_stats
			SET total_play_time = total_play_time + ?,
				last_logout_time = CASE
					WHEN last_logout_time IS NULL OR julianday(last_logout_time) IS NULL
						OR julianday(last_logout_time) < julianday(?) THEN ?
					ELSE last_logout_time
				END,
				updated_at = CURRENT_TIMESTAMP
			WHERE player_id = ?
		`, duration, leaveTime, leaveTime, session.playerID); err != nil {
			return fmt.Errorf("更新房间 %d 玩家 %d 统计失败: %w", roomID, session.playerID, err)
		}
	}

	// Every session of this room is closed above. A player row that still has
	// a live session in another room (room switch, or a same-named player
	// there) stays online and follows the newest such session instead. Open
	// sessions of stopped or deleted rooms are leftovers and do not count; see
	// getRoomOnlinePlayerCounts.
	if _, err := tx.Exec(`
		UPDATE players
		SET status = CASE WHEN EXISTS (
				SELECT 1 FROM player_sessions live_session
				JOIN rooms live_room ON live_room.id = live_session.room_id
				WHERE live_session.player_id = players.id AND live_session.leave_time IS NULL
					AND live_session.room_id != ? AND live_room.status IN ('running', 'preparing')
			) THEN 'online' ELSE 'offline' END,
			room_id = COALESCE((
				SELECT live_session.room_id FROM player_sessions live_session
				JOIN rooms live_room ON live_room.id = live_session.room_id
				WHERE live_session.player_id = players.id AND live_session.leave_time IS NULL
					AND live_session.room_id != ? AND live_room.status IN ('running', 'preparing')
				ORDER BY live_session.id DESC LIMIT 1
			), players.room_id),
			last_seen = CURRENT_TIMESTAMP
		WHERE room_id = ? AND status != 'offline'
	`, roomID, roomID, roomID); err != nil {
		return fmt.Errorf("清理房间 %d 玩家在线状态失败: %w", roomID, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交房间 %d 玩家会话清理事务失败: %w", roomID, err)
	}
	return nil
}

// roomLogTailPlayerLeaves re-reads the end of the room's log for leave lines
// the log monitor had not applied when the room stopped: it polls every few
// seconds and stops reading once the process is gone, and a panel crash or
// restart loses whatever it had not polled yet. A failure only costs that
// evidence, so it is logged and the exit evidence is used alone.
func roomLogTailPlayerLeaves(roomID int) map[string]time.Time {
	var serverType string
	err := db.DB.QueryRow(`SELECT COALESCE(server_type, '') FROM rooms WHERE id = ?`, roomID).Scan(&serverType)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("[WARN] 读取房间 %d 服务端类型失败，日志尾部按通用格式解析: %v", roomID, err)
	}
	leaves, err := services.PlayerLeavesInRoomLogTail(roomID, serverType, roomLogTailLineArrival(roomID))
	if err != nil {
		log.Printf("[WARN] 读取房间 %d 日志尾部失败，玩家会话按运行证据收尾: %v", roomID, err)
		return nil
	}
	return leaves
}

// roomLogTailLineArrival returns when each line of the room's log reached the
// panel, from the arrival journal of the exited process that wrote it, or nil
// when the exit record does not belong to the generation the room row
// persisted (another generation, or none after a panel restart); the tail
// then dates leaves by the log's last write.
func roomLogTailLineArrival(roomID int) func(endOffset int64) (time.Time, bool) {
	persisted, err := loadPersistedRoomRuntimeIdentity(db.DB, roomID)
	if err != nil {
		log.Printf("[WARN] 读取房间 %d 运行身份失败，日志尾部的离开行按日志修改时间计: %v", roomID, err)
		return nil
	}
	exit, ok := lastRoomProcessExit(roomID)
	if !ok || !roomRuntimeEvidenceMatches(persisted, exit.Identity) {
		return nil
	}
	return exit.LogLineArrival
}

// closeStalePlayerSessions runs once at panel startup and closes the open
// sessions that no lifecycle path will finalize any more: those of rooms that
// are neither running nor preparing (v1.0.0 never closed sessions on stop, a
// finalizer can fail after the stopped state was saved, a join can be read
// just after a stop) and those of deleted rooms. Presence and room counts
// already ignore them, but left open they would keep adding in-progress play
// time, and a stopped room that is started again would show them as players
// of its new run.
//
// Active rooms are not touched: the runtime sync finalizes a dead one with
// its own exit evidence, and a live one still owns its sessions.
func closeStalePlayerSessions(now time.Time) error {
	if db.DB == nil {
		return nil
	}
	rows, err := db.DB.Query(`
		SELECT DISTINCT stale_session.room_id
		FROM player_sessions stale_session
		LEFT JOIN rooms stale_room ON stale_room.id = stale_session.room_id
		WHERE stale_session.leave_time IS NULL
			AND (stale_room.id IS NULL OR stale_room.status NOT IN ('running', 'preparing'))
	`)
	if err != nil {
		return fmt.Errorf("查询遗留玩家会话失败: %w", err)
	}
	var roomIDs []sql.NullInt64
	for rows.Next() {
		var roomID sql.NullInt64
		if err := rows.Scan(&roomID); err != nil {
			_ = rows.Close()
			return fmt.Errorf("读取遗留玩家会话失败: %w", err)
		}
		roomIDs = append(roomIDs, roomID)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("遍历遗留玩家会话失败: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("关闭遗留玩家会话结果集失败: %w", err)
	}

	var errs []error
	for _, roomID := range roomIDs {
		if roomID.Valid && roomID.Int64 > 0 {
			if err := closeStaleRoomPlayerSessions(int(roomID.Int64), now); err != nil {
				errs = append(errs, err)
			}
		}
	}
	// Last: recovering a pending room deletion while taking a room's lock
	// above can detach that room's sessions.
	if err := closeDetachedPlayerSessions(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func closeStaleRoomPlayerSessions(roomID int, now time.Time) error {
	unlock, err := roomcoord.Default.AcquireLifecycle(roomID)
	if err != nil {
		return fmt.Errorf("房间 %d 遗留玩家会话收尾无法获取 lifecycle lock: %w", roomID, err)
	}
	defer unlock()

	// A start that won the lock after the scan owns the room's sessions now.
	var status string
	err = db.DB.QueryRow(`SELECT status FROM rooms WHERE id = ?`, roomID).Scan(&status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("读取房间 %d 状态失败: %w", roomID, err)
	}
	if err == nil && isRoomActiveStatus(status) {
		return nil
	}
	if err := closeRoomPlayerSessions(roomID, func(tx *sql.Tx) time.Time {
		return staleRoomActivityEndTime(tx, roomID, now)
	}); err != nil {
		return fmt.Errorf("收尾房间 %d 的遗留玩家会话失败: %w", roomID, err)
	}
	return nil
}

// closeDetachedPlayerSessions closes open sessions whose room was deleted
// and detached (room_id NULL). Nothing records when such a room stopped, so
// they close empty; the deletion already reset the players shown in it.
func closeDetachedPlayerSessions() error {
	if _, err := db.DB.Exec(`
		UPDATE player_sessions
		SET leave_time = join_time, duration = 0
		WHERE leave_time IS NULL AND (room_id IS NULL OR room_id <= 0)
	`); err != nil {
		return fmt.Errorf("收尾已删除房间的遗留玩家会话失败: %w", err)
	}
	return nil
}
