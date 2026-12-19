package api

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"

	"terraria-panel/db"
)

var (
	errTShockUnbanOutboxRecoveryNotEligible = errors.New("TShock unban outbox 不满足 late-ACK recovery 条件")
	errTShockUnbanOutboxRecoverySuperseded  = errors.New("存在更新的 ban/unban outbox 意图")
)

type TShockUnbanOutboxRecoveryResult struct {
	OutboxID             int64 `json:"outboxId"`
	TicketNumber         int   `json:"ticketNumber"`
	PlayerStateFinalized bool  `json:"playerStateFinalized"`
}

func recoverVerifiedTShockUnbanLateAcknowledgements() (int, int, error) {
	if db.DB == nil {
		return 0, 0, fmt.Errorf("玩家命令 outbox 数据库未初始化")
	}
	rows, err := db.DB.Query(`
		SELECT id FROM player_command_outbox
		WHERE status = ? AND dispatch_outcome = ?
		  AND action = 'unban' AND desired_banned = 0
		  AND TRIM(COALESCE(reconciliation_status, '')) = ''
		ORDER BY id ASC
	`, playerCommandOutboxLocalPersistFailed, playerCommandOutboxDispatchLocalPersisted)
	if err != nil {
		return 0, 0, err
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, 0, err
	}
	recovered, deferred := 0, 0
	for _, id := range ids {
		if _, err := recoverTShockUnbanOutbox(id, "system-startup", "verified late TShock ACK during startup"); err != nil {
			deferred++
			log.Printf("[WARN] TShock unban outbox %d late-ACK recovery deferred: %v", id, err)
			continue
		}
		recovered++
	}
	return recovered, deferred, nil
}

type tshockUnbanOutboxRecoveryCandidate struct {
	ID                 int64
	RoomID             sql.NullInt64
	PlayerID           sql.NullInt64
	RoomNameSnapshot   sql.NullString
	ServerTypeSnapshot sql.NullString
	PlayerName         sql.NullString
	Action             sql.NullString
	Command            sql.NullString
	DesiredBanned      sql.NullBool
	PID                sql.NullInt64
	Generation         sql.NullInt64
	WrittenBytes       sql.NullInt64
	Status             sql.NullString
	DispatchOutcome    sql.NullString
	SentAt             sql.NullString
	Reconciliation     sql.NullString
}

func loadTShockUnbanOutboxRecoveryCandidate(id int64) (tshockUnbanOutboxRecoveryCandidate, error) {
	var candidate tshockUnbanOutboxRecoveryCandidate
	if db.DB == nil || id <= 0 {
		return candidate, errTShockUnbanOutboxRecoveryNotEligible
	}
	candidate.ID = id
	err := db.DB.QueryRow(`
		SELECT room_id, player_id, room_name_snapshot, server_type_snapshot,
		       player_name, action, command, desired_banned, pid, generation,
		       written_bytes, status, dispatch_outcome, sent_at,
		       COALESCE(reconciliation_status, '')
		FROM player_command_outbox WHERE id = ?
	`, id).Scan(
		&candidate.RoomID, &candidate.PlayerID, &candidate.RoomNameSnapshot,
		&candidate.ServerTypeSnapshot, &candidate.PlayerName, &candidate.Action,
		&candidate.Command, &candidate.DesiredBanned, &candidate.PID,
		&candidate.Generation, &candidate.WrittenBytes, &candidate.Status,
		&candidate.DispatchOutcome, &candidate.SentAt, &candidate.Reconciliation,
	)
	if err != nil {
		return candidate, err
	}
	return candidate, validateTShockUnbanOutboxRecoveryCandidate(candidate)
}

func validateTShockUnbanOutboxRecoveryCandidate(candidate tshockUnbanOutboxRecoveryCandidate) error {
	if candidate.ID <= 0 || !candidate.RoomID.Valid || candidate.RoomID.Int64 <= 0 ||
		!candidate.PlayerID.Valid || candidate.PlayerID.Int64 <= 0 ||
		!candidate.RoomNameSnapshot.Valid || strings.TrimSpace(candidate.RoomNameSnapshot.String) == "" ||
		!candidate.ServerTypeSnapshot.Valid || normalizeRoomRuntimeType(candidate.ServerTypeSnapshot.String) != "tshock" ||
		!candidate.PlayerName.Valid || strings.TrimSpace(candidate.PlayerName.String) == "" ||
		!candidate.Action.Valid || candidate.Action.String != "unban" ||
		!candidate.Command.Valid || !candidate.DesiredBanned.Valid || candidate.DesiredBanned.Bool ||
		!candidate.PID.Valid || candidate.PID.Int64 <= 0 ||
		!candidate.Generation.Valid || candidate.Generation.Int64 <= 0 ||
		!candidate.WrittenBytes.Valid || !candidate.SentAt.Valid || strings.TrimSpace(candidate.SentAt.String) == "" ||
		!candidate.Status.Valid || candidate.Status.String != playerCommandOutboxLocalPersistFailed ||
		!candidate.DispatchOutcome.Valid || candidate.DispatchOutcome.String != playerCommandOutboxDispatchLocalPersisted ||
		!candidate.Reconciliation.Valid || strings.TrimSpace(candidate.Reconciliation.String) != "" {
		return errTShockUnbanOutboxRecoveryNotEligible
	}
	ticketNumber, err := parsePlayerUnbanTicketCommand(candidate.Command.String)
	if err != nil {
		return fmt.Errorf("%w: %v", errTShockUnbanOutboxRecoveryNotEligible, err)
	}
	canonical, err := buildPlayerUnbanTicketCommand(ticketNumber)
	if err != nil || canonical != candidate.Command.String || candidate.WrittenBytes.Int64 != int64(len([]byte(canonical))+1) {
		return fmt.Errorf("%w: command 或 written_bytes 不一致", errTShockUnbanOutboxRecoveryNotEligible)
	}
	return nil
}

func validateTShockUnbanRecoveryCurrentIdentity(candidate tshockUnbanOutboxRecoveryCandidate, player *playerActionTarget) error {
	if player == nil || player.ID != int(candidate.PlayerID.Int64) || player.RoomID != int(candidate.RoomID.Int64) ||
		player.Name != candidate.PlayerName.String || player.RoomName != candidate.RoomNameSnapshot.String ||
		normalizeRoomRuntimeType(player.RoomType) != "tshock" ||
		normalizeRoomRuntimeType(player.RoomType) != normalizeRoomRuntimeType(candidate.ServerTypeSnapshot.String) {
		return fmt.Errorf("%w: 玩家、房间、名称或 server type identity 已变化", errTShockUnbanOutboxRecoveryNotEligible)
	}
	if !player.IsBanned {
		return fmt.Errorf("%w: 玩家当前已不是 banned 状态", errTShockUnbanOutboxRecoveryNotEligible)
	}
	return nil
}

func hasLaterPlayerBanIntent(query interface {
	QueryRow(query string, args ...any) *sql.Row
}, candidate tshockUnbanOutboxRecoveryCandidate) (bool, error) {
	var count int
	if err := query.QueryRow(`
		SELECT COUNT(*) FROM player_command_outbox
		WHERE room_id = ? AND player_id = ? AND id > ?
		  AND LOWER(TRIM(action)) IN ('ban', 'unban')
	`, candidate.RoomID.Int64, candidate.PlayerID.Int64, candidate.ID).Scan(&count); err != nil {
		return false, err
	}
	return count != 0, nil
}

// recoverTShockUnbanOutbox never sends a runtime command. It accepts only an
// already-delivered numeric TShock unban whose original durable ticket still
// exists, exactly matches its snapshot, belongs to the same SQLite file, and
// is now expired. Room lifecycle ownership serializes the CAS across panel
// processes and blocks concurrent player/room mutations during finalization.
func recoverTShockUnbanOutbox(id int64, operator, note string) (TShockUnbanOutboxRecoveryResult, error) {
	var result TShockUnbanOutboxRecoveryResult
	operator = strings.TrimSpace(operator)
	note = strings.TrimSpace(note)
	if operator == "" || note == "" || containsCommandSeparator(operator) || containsCommandSeparator(note) ||
		len([]rune(operator)) > maxPlayerCommandOutboxOperatorSize || len([]rune(note)) > maxPlayerCommandOutboxNoteSize {
		return result, fmt.Errorf("%w: operator 或 note 无效", errTShockUnbanOutboxRecoveryNotEligible)
	}
	candidate, err := loadTShockUnbanOutboxRecoveryCandidate(id)
	if err != nil {
		return result, err
	}
	roomID := int(candidate.RoomID.Int64)
	unlock, err := acquireRoomLifecycle(roomID)
	if err != nil {
		return result, fmt.Errorf("获取 late-ACK room lifecycle writer 失败: %w", err)
	}
	defer unlock()

	// Re-read the complete candidate after taking the cross-process writer.
	candidate, err = loadTShockUnbanOutboxRecoveryCandidate(id)
	if err != nil {
		return result, err
	}
	// The player as the unban resolved them: in the outbox row's room, while
	// they are online in it or it is still their default room.
	player, err := getPlayerActionTargetInRoom(int(candidate.PlayerID.Int64), roomID)
	if err != nil {
		return result, err
	}
	if err := validateTShockUnbanRecoveryCurrentIdentity(candidate, player); err != nil {
		return result, err
	}
	later, err := hasLaterPlayerBanIntent(db.DB, candidate)
	if err != nil {
		return result, fmt.Errorf("检查更新的 ban/unban outbox 意图失败: %w", err)
	}
	if later {
		return result, errTShockUnbanOutboxRecoverySuperseded
	}
	ticketNumber, _ := parsePlayerUnbanTicketCommand(candidate.Command.String)
	evidence, err := loadTShockUnbanResolutionEvidence(player, ticketNumber)
	if err != nil {
		return result, err
	}

	tx, err := db.DB.Begin()
	if err != nil {
		return result, fmt.Errorf("开始 late-ACK recovery 事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Recheck the mutable panel-side identities in the same transaction that
	// commits the mapping, player state, activity, and outbox completion.
	var currentRoomName, currentServerType, currentPlayerName string
	var currentRoomID int
	var currentlyBanned bool
	if err := tx.QueryRow(`
		SELECT r.name, r.server_type, p.name, r.id, p.is_banned
		FROM players p JOIN rooms r ON r.id = `+playerActionRoomForSQL(roomID)+`
		WHERE p.id = ? AND r.id = ?
	`, candidate.PlayerID.Int64, candidate.RoomID.Int64).Scan(
		&currentRoomName, &currentServerType, &currentPlayerName, &currentRoomID, &currentlyBanned,
	); err != nil {
		return result, fmt.Errorf("事务内重读 late-ACK identity 失败: %w", err)
	}
	if currentRoomID != roomID || currentRoomName != candidate.RoomNameSnapshot.String ||
		currentPlayerName != candidate.PlayerName.String || normalizeRoomRuntimeType(currentServerType) != "tshock" ||
		!currentlyBanned {
		return result, fmt.Errorf("%w: 事务内 identity 已变化", errTShockUnbanOutboxRecoveryNotEligible)
	}
	if later, err = hasLaterPlayerBanIntent(tx, candidate); err != nil {
		return result, fmt.Errorf("事务内检查更新 outbox 意图失败: %w", err)
	} else if later {
		return result, errTShockUnbanOutboxRecoverySuperseded
	}
	playerStateFinalized, err := finalizeTShockUnbanEvidenceTx(tx, player, evidence)
	if err != nil {
		return result, err
	}
	update, err := tx.Exec(`
		UPDATE player_command_outbox
		SET status = ?, dispatch_outcome = ?, last_error = '',
			resolved_at = COALESCE(resolved_at, CURRENT_TIMESTAMP),
			reconciliation_status = ?, reconciliation_note = ?, reconciled_by = ?,
			reconciled_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND room_id = ? AND player_id = ?
		  AND room_name_snapshot = ? AND server_type_snapshot = ? AND player_name = ?
		  AND action = 'unban' AND command = ? AND desired_banned = 0
		  AND written_bytes = ? AND status = ? AND dispatch_outcome = ?
		  AND sent_at IS NOT NULL AND TRIM(COALESCE(reconciliation_status, '')) = ''
	`, playerCommandOutboxCompleted, playerCommandOutboxDispatchSent,
		PlayerCommandOutboxResolutionConfirmedApplied, note, operator,
		candidate.ID, candidate.RoomID.Int64, candidate.PlayerID.Int64,
		candidate.RoomNameSnapshot.String, candidate.ServerTypeSnapshot.String,
		candidate.PlayerName.String, candidate.Command.String, candidate.WrittenBytes.Int64,
		playerCommandOutboxLocalPersistFailed, playerCommandOutboxDispatchLocalPersisted)
	if err != nil {
		return result, fmt.Errorf("提交 late-ACK outbox completion 失败: %w", err)
	}
	rows, err := update.RowsAffected()
	if err != nil {
		return result, fmt.Errorf("检查 late-ACK outbox CAS 失败: %w", err)
	}
	if rows != 1 {
		return result, fmt.Errorf("%w: outbox 已被其他 worker 修改", errTShockUnbanOutboxRecoveryNotEligible)
	}
	if err := tx.Commit(); err != nil {
		return result, fmt.Errorf("提交 late-ACK recovery 事务失败: %w", err)
	}
	return TShockUnbanOutboxRecoveryResult{
		OutboxID:             candidate.ID,
		TicketNumber:         ticketNumber,
		PlayerStateFinalized: playerStateFinalized,
	}, nil
}
