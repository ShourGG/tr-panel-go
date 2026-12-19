package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"terraria-panel/db"
)

// TShock's ban command deliberately creates one ticket per identifier (for
// example, UUID and IP).  The command for revoking a ban accepts the numeric
// ticket only; passing a player name is rejected by TShock and, worse, can
// leave the panel's local banned flag out of sync with the running server.
var (
	errPlayerTShockBanTicketsNotFound  = errors.New("未找到与玩家身份匹配的 TShock 活跃封禁票据")
	errPlayerTShockBanTicketsAmbiguous = errors.New("TShock 活跃封禁票据关联不唯一，已拒绝自动解封")
	errPlayerTShockBanTicketLookup     = errors.New("无法读取 TShock 活跃封禁票据")
	errPlayerTShockUnbanTicketActive   = errors.New("TShock 封禁票据仍处于活跃状态")
	errPlayerTShockUnbanEvidenceDrift  = errors.New("TShock 解封证据 metadata 或数据库身份已变化")
)

const (
	tshockBanTicketClusterWindowTicks int64 = 5 * tshockTicksPerSecond
	tshockBanTicketRuntimeAckTimeout        = 3 * time.Second
)

var verifyTShockBanTicketRuntime = waitForTShockBanTicketResolution

type tshockPlayerBanTicket struct {
	Number      int
	Identifier  string
	Reason      string
	BanningUser string
	Date        int64
}

type tshockUnbanResolutionEvidence struct {
	RoomID           int
	PlayerID         int
	Ticket           tshockPlayerBanTicket
	DatabaseIdentity string
}

func currentTShockSQLiteIdentity(roomID int) (string, string, error) {
	if roomID <= 0 {
		return "", "", fmt.Errorf("无效的 TShock 房间身份")
	}
	status, err := getTShockBootstrapStatusForRoom(roomID)
	if err != nil {
		return "", "", fmt.Errorf("读取 TShock 配置失败: %w", err)
	}
	if status.StorageType != "sqlite" || !status.DBExists || !status.SchemaReady || strings.TrimSpace(status.DBPath) == "" {
		return "", "", fmt.Errorf("TShock SQLite 尚未就绪")
	}
	identity, supported, err := tshockSQLiteFileIdentity(status.DBPath)
	if err != nil {
		return "", "", fmt.Errorf("读取 TShock SQLite 文件身份失败: %w", err)
	}
	if !supported || strings.TrimSpace(identity) == "" {
		return "", "", fmt.Errorf("当前平台不支持稳定的 TShock SQLite 文件身份")
	}
	return identity, status.DBPath, nil
}

func tshockIdentifierValue(identifier, prefix string) (string, bool) {
	value := strings.TrimSpace(identifier)
	if len(value) < len(prefix) || !strings.EqualFold(value[:len(prefix)], prefix) {
		return "", false
	}
	value = strings.TrimSpace(value[len(prefix):])
	if value == "" {
		return "", false
	}
	return value, true
}

// verifyTShockAccountTicket proves an acc:<account> row using the UUID row
// created by TSPlayer.Ban and the room-scoped Users table.  The panel player
// model deliberately does not guess an account name from a character name;
// account tickets are accepted only when exactly one UUID sibling exists and
// that UUID belongs to exactly one Users row with the ticket's account name.
// Missing/ambiguous account evidence is a hard failure rather than a reason
// to revoke a syntactically valid but potentially unrelated ticket.
func verifyTShockAccountTicket(database *sql.DB, accountTicket tshockPlayerBanTicket, cluster []tshockPlayerBanTicket) (bool, error) {
	if database == nil {
		return false, fmt.Errorf("%w: TShock Users 数据库连接为空", errPlayerTShockBanTicketLookup)
	}
	accountName, ok := tshockIdentifierValue(accountTicket.Identifier, "acc:")
	if !ok {
		return false, nil
	}
	uuidValues := make([]string, 0, 1)
	for _, ticket := range cluster {
		if uuid, isUUID := tshockIdentifierValue(ticket.Identifier, "uuid:"); isUUID {
			uuidValues = append(uuidValues, uuid)
		}
	}
	if len(uuidValues) != 1 {
		// A normal online-account ban has one UUID sibling.  Zero means the
		// account was not proven; more than one means the metadata cluster may
		// contain multiple players and must not be guessed.
		return false, nil
	}
	rows, err := database.Query(`
		SELECT COALESCE(Username, ''), COALESCE(UUID, '')
		FROM Users
		WHERE lower(Username) = lower(?)
	`, accountName)
	if err != nil {
		if isTShockSQLiteBusy(err) {
			return false, fmt.Errorf("%w: 查询 TShock Users 忙: %v", errPlayerTShockBanTicketLookup, err)
		}
		return false, fmt.Errorf("%w: 查询 TShock Users: %v", errPlayerTShockBanTicketLookup, err)
	}
	defer rows.Close()
	matched := 0
	for rows.Next() {
		var username, uuid string
		if err := rows.Scan(&username, &uuid); err != nil {
			return false, fmt.Errorf("%w: 读取 TShock Users: %v", errPlayerTShockBanTicketLookup, err)
		}
		if strings.EqualFold(strings.TrimSpace(username), accountName) &&
			strings.EqualFold(strings.TrimSpace(uuid), uuidValues[0]) {
			matched++
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("%w: 遍历 TShock Users: %v", errPlayerTShockBanTicketLookup, err)
	}
	return matched == 1, nil
}

// persistTShockBanTicketMappings records the exact room-scoped TShock ticket
// metadata observed after a ban command.  The panel-side row is only an
// identity snapshot; active/resolved truth remains in TShock's PlayerBans
// table, which is checked again before an unban command is emitted.
func persistTShockBanTicketMappings(player *playerActionTarget, tickets []tshockPlayerBanTicket) error {
	if db.DB == nil || player == nil || player.RoomID <= 0 || player.ID <= 0 || len(tickets) == 0 {
		return fmt.Errorf("无法持久化 TShock 封禁票据身份")
	}
	if !sqliteTableExists(db.DB, "player_tshock_ban_tickets") {
		return nil
	}
	databaseIdentity, _, err := currentTShockSQLiteIdentity(player.RoomID)
	if err != nil {
		return fmt.Errorf("读取 TShock 封禁票据数据库身份失败: %w", err)
	}
	tx, err := db.DB.Begin()
	if err != nil {
		return fmt.Errorf("开始 TShock 封禁票据身份事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, ticket := range tickets {
		if ticket.Number <= 0 || strings.TrimSpace(ticket.Identifier) == "" || ticket.Date <= 0 {
			return fmt.Errorf("TShock 封禁票据身份无效: #%d", ticket.Number)
		}
		_, err := tx.Exec(`
			INSERT INTO player_tshock_ban_tickets (
				room_id, player_id, ticket_number, identifier, reason, banning_user, ban_date, database_identity,
				captured_at, resolved_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, NULL)
			ON CONFLICT(room_id, ticket_number) DO UPDATE SET
				player_id = excluded.player_id,
				identifier = excluded.identifier,
				reason = excluded.reason,
				banning_user = excluded.banning_user,
				ban_date = excluded.ban_date,
				database_identity = excluded.database_identity,
				captured_at = CURRENT_TIMESTAMP,
				resolved_at = NULL
		`, player.RoomID, player.ID, ticket.Number, ticket.Identifier, ticket.Reason, ticket.BanningUser, ticket.Date, databaseIdentity)
		if err != nil {
			return fmt.Errorf("写入 TShock 封禁票据 #%d: %w", ticket.Number, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 TShock 封禁票据身份失败: %w", err)
	}
	return nil
}

// markTShockBanTicketResolved records a server-side expiry that has already
// been observed by the caller.  It is deliberately idempotent and never
// creates a mapping: old databases and direct TShock DB mutations may have no
// panel snapshot, in which case there is nothing to reconcile on this side.
func markTShockBanTicketResolved(roomID, ticketNumber int) error {
	if roomID <= 0 || ticketNumber <= 0 {
		return fmt.Errorf("无效的 TShock 封禁票据收尾身份")
	}
	if db.DB == nil {
		// Direct TShock DB API fixtures and plugin-server-only callers may not
		// initialize the panel database. There is no panel snapshot to update;
		// the already-observed TShock expiry remains authoritative.
		return nil
	}
	if !sqliteTableExists(db.DB, "player_tshock_ban_tickets") {
		return nil
	}
	if _, err := db.DB.Exec(`
		UPDATE player_tshock_ban_tickets
		SET resolved_at = COALESCE(resolved_at, CURRENT_TIMESTAMP)
		WHERE room_id = ? AND ticket_number = ?
	`, roomID, ticketNumber); err != nil {
		return fmt.Errorf("记录 TShock 封禁票据 #%d 已解除失败: %w", ticketNumber, err)
	}
	return nil
}

// waitForTShockBanTicketResolution observes the room-scoped TShock database
// after /ban del has been written to the live process. SQLite expiry is the
// durable acknowledgement exposed by TShock; a successful console write alone
// is insufficient because TShock keeps PlayerBans in memory while running.
func waitForTShockBanTicketResolution(ctx context.Context, roomID, ticketNumber int) error {
	if roomID <= 0 || ticketNumber <= 0 {
		return fmt.Errorf("无效的 TShock 解封观测身份")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	status, err := getTShockBootstrapStatusForRoom(roomID)
	if err != nil {
		return fmt.Errorf("读取 TShock 配置失败: %w", err)
	}
	if status.StorageType != "sqlite" || !status.DBExists || !status.SchemaReady || strings.TrimSpace(status.DBPath) == "" {
		return fmt.Errorf("TShock SQLite 尚未就绪")
	}
	database, err := openTShockSQLite(status.DBPath)
	if err != nil {
		return fmt.Errorf("打开 TShock 数据库失败: %w", err)
	}
	defer database.Close()
	if !sqliteTableExists(database, "PlayerBans") {
		return fmt.Errorf("TShock PlayerBans 表不存在")
	}
	deadline := time.Now().Add(tshockBanTicketRuntimeAckTimeout)
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("等待 TShock 封禁票据 #%d 解除被取消: %w", ticketNumber, err)
		}
		var expiration int64
		err := database.QueryRow("SELECT Expiration FROM PlayerBans WHERE TicketNumber = ?", ticketNumber).Scan(&expiration)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil
		case err != nil && isTShockSQLiteBusy(err):
			// The busy timeout is bounded; retry within the acknowledgement window
			// so a short TShock SQLite write does not become a false negative.
		case err != nil:
			return fmt.Errorf("读取 TShock 封禁票据 #%d 失败: %w", ticketNumber, err)
		case expiration > 0 && expiration <= currentTShockTicks():
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("等待 TShock 封禁票据 #%d 过期超时", ticketNumber)
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("等待 TShock 封禁票据 #%d 解除被取消: %w", ticketNumber, ctx.Err())
		case <-timer.C:
		}
	}
}

func confirmTShockBanTicketResolved(ctx context.Context, player *playerActionTarget, ticketNumber int) (*tshockUnbanResolutionEvidence, error) {
	if player == nil || player.RoomID <= 0 || player.ID <= 0 || ticketNumber <= 0 {
		return nil, fmt.Errorf("%w: TShock 解封证据身份无效", ErrPlayerCommandAppliedStateUncertain)
	}
	if verifyTShockBanTicketRuntime == nil {
		return nil, fmt.Errorf("%w: TShock runtime ACK verifier is unavailable", ErrPlayerCommandRuntimeAckUncertain)
	}
	if err := verifyTShockBanTicketRuntime(ctx, player.RoomID, ticketNumber); err != nil {
		return nil, fmt.Errorf("%w: TShock 封禁票据 #%d 尚未确认解除: %v", ErrPlayerCommandRuntimeAckUncertain, ticketNumber, err)
	}
	evidence, err := loadTShockUnbanResolutionEvidence(player, ticketNumber)
	if err != nil {
		if errors.Is(err, errPlayerTShockUnbanTicketActive) {
			return nil, fmt.Errorf("%w: TShock 封禁票据 #%d 仍处于活跃状态", ErrPlayerCommandRuntimeAckUncertain, ticketNumber)
		}
		return nil, fmt.Errorf("%w: TShock 封禁票据 #%d ACK 后证据校验失败: %v", ErrPlayerCommandAppliedStateUncertain, ticketNumber, err)
	}
	return evidence, nil
}

// loadTShockUnbanResolutionEvidence requires the original ticket row to remain
// present and expired. Row absence alone is not proof: a replacement database
// or ticket-number reuse can otherwise look like a successful late ACK.
func loadTShockUnbanResolutionEvidence(player *playerActionTarget, ticketNumber int) (*tshockUnbanResolutionEvidence, error) {
	if db.DB == nil || player == nil || player.RoomID <= 0 || player.ID <= 0 || ticketNumber <= 0 {
		return nil, errPlayerTShockUnbanEvidenceDrift
	}
	databaseIdentity, databasePath, err := currentTShockSQLiteIdentity(player.RoomID)
	if err != nil {
		return nil, err
	}
	database, err := openTShockSQLite(databasePath)
	if err != nil {
		return nil, fmt.Errorf("打开 TShock SQLite 失败: %w", err)
	}
	defer database.Close()
	var live tshockPlayerBanTicket
	var expiration int64
	if err := database.QueryRow(`
		SELECT TicketNumber, Identifier, Reason, BanningUser, Date, Expiration
		FROM PlayerBans WHERE TicketNumber = ?
	`, ticketNumber).Scan(&live.Number, &live.Identifier, &live.Reason, &live.BanningUser, &live.Date, &expiration); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: TShock PlayerBans 中缺少票据 #%d", errPlayerTShockUnbanEvidenceDrift, ticketNumber)
		}
		return nil, fmt.Errorf("读取 TShock 票据 #%d 失败: %w", ticketNumber, err)
	}
	if expiration <= 0 || expiration > currentTShockTicks() {
		return nil, fmt.Errorf("%w: #%d", errPlayerTShockUnbanTicketActive, ticketNumber)
	}
	var snapshot tshockPlayerBanTicket
	var snapshotIdentity string
	var snapshotPlayerID sql.NullInt64
	if err := db.DB.QueryRow(`
		SELECT ticket_number, identifier, reason, banning_user, ban_date,
		       database_identity, player_id
		FROM player_tshock_ban_tickets
		WHERE room_id = ? AND ticket_number = ?
	`, player.RoomID, ticketNumber).Scan(
		&snapshot.Number, &snapshot.Identifier, &snapshot.Reason, &snapshot.BanningUser,
		&snapshot.Date, &snapshotIdentity, &snapshotPlayerID,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: panel 缺少 durable 票据 #%d", errPlayerTShockUnbanEvidenceDrift, ticketNumber)
		}
		return nil, fmt.Errorf("读取 durable TShock 票据 #%d 失败: %w", ticketNumber, err)
	}
	if !snapshotPlayerID.Valid || int(snapshotPlayerID.Int64) != player.ID ||
		strings.TrimSpace(snapshotIdentity) == "" || snapshotIdentity != databaseIdentity ||
		!strings.EqualFold(strings.TrimSpace(snapshot.Identifier), strings.TrimSpace(live.Identifier)) ||
		snapshot.Reason != live.Reason || snapshot.BanningUser != live.BanningUser || snapshot.Date != live.Date {
		return nil, fmt.Errorf("%w: durable 票据 #%d 与当前 TShock 行不一致", errPlayerTShockUnbanEvidenceDrift, ticketNumber)
	}
	return &tshockUnbanResolutionEvidence{
		RoomID:           player.RoomID,
		PlayerID:         player.ID,
		Ticket:           snapshot,
		DatabaseIdentity: databaseIdentity,
	}, nil
}

// finalizeTShockUnbanEvidenceTx commits the ticket mapping and, only after all
// durable tickets for this player are resolved, the local player state and
// activity row. The caller commits the outbox completion in the same panel DB
// transaction.
func finalizeTShockUnbanEvidenceTx(tx *sql.Tx, player *playerActionTarget, evidence *tshockUnbanResolutionEvidence) (bool, error) {
	if tx == nil || player == nil || evidence == nil || evidence.RoomID != player.RoomID || evidence.PlayerID != player.ID {
		return false, fmt.Errorf("无效的 TShock 解封 finalizer 证据")
	}
	result, err := tx.Exec(`
		UPDATE player_tshock_ban_tickets
		SET resolved_at = COALESCE(resolved_at, CURRENT_TIMESTAMP)
		WHERE room_id = ? AND player_id = ? AND ticket_number = ?
		  AND identifier = ? AND reason = ? AND banning_user = ? AND ban_date = ?
		  AND database_identity = ?
	`, evidence.RoomID, evidence.PlayerID, evidence.Ticket.Number,
		evidence.Ticket.Identifier, evidence.Ticket.Reason, evidence.Ticket.BanningUser,
		evidence.Ticket.Date, evidence.DatabaseIdentity)
	if err != nil {
		return false, fmt.Errorf("收尾 durable TShock 票据 #%d 失败: %w", evidence.Ticket.Number, err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("检查 durable TShock 票据 #%d 收尾结果失败: %w", evidence.Ticket.Number, err)
	}
	if rows != 1 {
		return false, fmt.Errorf("durable TShock 票据 #%d identity 已变化", evidence.Ticket.Number)
	}
	var unresolved int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM player_tshock_ban_tickets
		WHERE room_id = ? AND player_id = ? AND resolved_at IS NULL
	`, evidence.RoomID, evidence.PlayerID).Scan(&unresolved); err != nil {
		return false, fmt.Errorf("检查同一玩家未解除 TShock 票据失败: %w", err)
	}
	if unresolved != 0 {
		return false, nil
	}
	var currentName string
	var currentRoomID int
	var currentlyBanned bool
	// The room as getPlayerActionTargetInRoom derives it for a request naming
	// the room the unban went to. The players row keeps only the room of the
	// latest join, which differs while a same-named player is in another room.
	if err := tx.QueryRow(`SELECT p.name, `+playerActionRoomForSQL(player.RoomID)+`, p.is_banned FROM players p WHERE p.id = ?`, player.ID).Scan(&currentName, &currentRoomID, &currentlyBanned); err != nil {
		return false, fmt.Errorf("重读解封玩家失败: %w", err)
	}
	if currentRoomID != player.RoomID || currentName != player.Name {
		return false, fmt.Errorf("解封玩家 identity 已变化")
	}
	if !currentlyBanned {
		return false, nil
	}
	if err := persistPlayerBanStateTx(tx, player, false, ""); err != nil {
		return false, err
	}
	return true, nil
}

// loadDurableTShockBanTicketRows returns mappings whose live TShock row still
// exactly matches the captured metadata.  A ticket-number reuse, manual DB
// edit, or other metadata drift is an ambiguity, never a reason to guess.
func loadDurableTShockBanTicketRows(player *playerActionTarget, active []tshockPlayerBanTicket) ([]tshockPlayerBanTicket, bool, error) {
	if db.DB == nil || player == nil || player.RoomID <= 0 || player.ID <= 0 || len(active) == 0 {
		return nil, false, nil
	}
	if !sqliteTableExists(db.DB, "player_tshock_ban_tickets") {
		return nil, false, nil
	}
	databaseIdentity, _, identityErr := currentTShockSQLiteIdentity(player.RoomID)
	if identityErr != nil {
		return nil, false, identityErr
	}
	activeByNumber := make(map[int]tshockPlayerBanTicket, len(active))
	for _, ticket := range active {
		activeByNumber[ticket.Number] = ticket
	}
	rows, err := db.DB.Query(`
		SELECT ticket_number, identifier, reason, banning_user, ban_date, database_identity
		FROM player_tshock_ban_tickets
		WHERE room_id = ? AND player_id = ? AND resolved_at IS NULL
		ORDER BY ticket_number ASC
	`, player.RoomID, player.ID)
	if err != nil {
		return nil, false, fmt.Errorf("读取 TShock 封禁票据身份失败: %w", err)
	}
	defer rows.Close()
	selected := make([]tshockPlayerBanTicket, 0)
	for rows.Next() {
		var snapshot tshockPlayerBanTicket
		var snapshotIdentity string
		if err := rows.Scan(&snapshot.Number, &snapshot.Identifier, &snapshot.Reason, &snapshot.BanningUser, &snapshot.Date, &snapshotIdentity); err != nil {
			return nil, false, fmt.Errorf("读取 TShock 封禁票据身份行失败: %w", err)
		}
		live, ok := activeByNumber[snapshot.Number]
		if !ok {
			continue
		}
		if strings.TrimSpace(snapshotIdentity) == "" {
			// Pre-identity migrations cannot authenticate the database file.
			// Ignore this legacy shortcut and let the current direct identity /
			// cluster path prove the ticket, then persist a fresh file-bound
			// snapshot. A changed player IP/name still fails closed below.
			continue
		}
		if snapshotIdentity != databaseIdentity ||
			!strings.EqualFold(strings.TrimSpace(live.Identifier), strings.TrimSpace(snapshot.Identifier)) ||
			live.Reason != snapshot.Reason || live.BanningUser != snapshot.BanningUser || live.Date != snapshot.Date {
			return nil, false, errPlayerTShockBanTicketsAmbiguous
		}
		selected = append(selected, live)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("遍历 TShock 封禁票据身份失败: %w", err)
	}
	if len(selected) == 0 {
		return nil, false, nil
	}
	return selected, true, nil
}

// captureTShockBanTicketIdentity polls briefly because TShock writes the
// PlayerBans rows after consuming the console command.  Failure is returned to
// the caller as a warning opportunity; the ban itself already has durable
// outbox/local-state evidence and must not be reported as failed solely because
// this best-effort identity snapshot raced the server's SQLite commit.
func captureTShockBanTicketIdentity(player *playerActionTarget) error {
	if player == nil || normalizeRoomRuntimeType(player.RoomType) != "tshock" {
		return nil
	}
	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		rows, err := findActiveTShockBanTicketRows(player)
		if err == nil && len(rows) > 0 {
			return persistTShockBanTicketMappings(player, rows)
		}
		lastErr = err
		if attempt < 9 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return errPlayerTShockBanTicketsNotFound
}

// findActiveTShockBanTickets resolves every ticket created for a player ban.
// TShock's default `ban add <player>` creates separate UUID/IP (and sometimes
// account/name) rows.  The panel stores the player's name and last IP, so the
// direct identifier row is used as an anchor and sibling rows from the same
// command are selected by exact reason/operator and a very small timestamp
// window.  If no direct identity can be proven, fail closed instead of sending
// `/ban del` for an unrelated ticket.
func findActiveTShockBanTicketRows(player *playerActionTarget) ([]tshockPlayerBanTicket, error) {
	if player == nil || player.RoomID <= 0 || normalizeRoomRuntimeType(player.RoomType) != "tshock" {
		return nil, fmt.Errorf("%w: 目标不是可解析的 TShock 玩家", errPlayerTShockBanTicketLookup)
	}
	status, configErr := getTShockBootstrapStatusForRoom(player.RoomID)
	if configErr != nil {
		return nil, fmt.Errorf("%w: TShock 配置解析失败: %v", errPlayerTShockBanTicketLookup, configErr)
	}
	if status.StorageType != "sqlite" || !status.DBExists || !status.SchemaReady || strings.TrimSpace(status.DBPath) == "" {
		return nil, fmt.Errorf("%w: TShock SQLite 尚未就绪", errPlayerTShockBanTicketLookup)
	}
	database, err := openTShockSQLite(status.DBPath)
	if err != nil {
		return nil, fmt.Errorf("%w: 打开数据库: %v", errPlayerTShockBanTicketLookup, err)
	}
	defer database.Close()
	if !sqliteTableExists(database, "PlayerBans") {
		return nil, fmt.Errorf("%w: PlayerBans 表不存在", errPlayerTShockBanTicketLookup)
	}

	rows, err := database.Query(`
		SELECT TicketNumber, Identifier, Reason, BanningUser, Date
		FROM PlayerBans
		WHERE Expiration > ?
		ORDER BY TicketNumber ASC
	`, currentTShockTicks())
	if err != nil {
		if isTShockSQLiteBusy(err) {
			return nil, fmt.Errorf("%w: TShock SQLite 忙: %v", errPlayerTShockBanTicketLookup, err)
		}
		return nil, fmt.Errorf("%w: 查询 PlayerBans: %v", errPlayerTShockBanTicketLookup, err)
	}
	defer rows.Close()

	all := make([]tshockPlayerBanTicket, 0)
	for rows.Next() {
		var ticketNumber, identifier, reason, banningUser, date any
		if err := rows.Scan(&ticketNumber, &identifier, &reason, &banningUser, &date); err != nil {
			return nil, fmt.Errorf("%w: 读取 PlayerBans 行: %v", errPlayerTShockBanTicketLookup, err)
		}
		number, _, numberErr := databaseValueInt64(ticketNumber)
		dateValue, _, dateErr := databaseValueInt64(date)
		if numberErr != nil || dateErr != nil || number <= 0 || number > int64(^uint(0)>>1) {
			if numberErr == nil {
				numberErr = dateErr
			}
			return nil, fmt.Errorf("%w: PlayerBans 整数列无效: %v", errPlayerTShockBanTicketLookup, numberErr)
		}
		all = append(all, tshockPlayerBanTicket{
			Number:      int(number),
			Identifier:  databaseValueString(identifier),
			Reason:      databaseValueString(reason),
			BanningUser: databaseValueString(banningUser),
			Date:        dateValue,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: 遍历 PlayerBans: %v", errPlayerTShockBanTicketLookup, err)
	}

	identities := make([]string, 0, 2)
	if ip := strings.TrimSpace(player.IP); ip != "" {
		identities = append(identities, "ip:"+ip)
	}
	if name := strings.TrimSpace(player.Name); name != "" {
		identities = append(identities, "name:"+name)
	}
	if durable, found, durableErr := loadDurableTShockBanTicketRows(player, all); durableErr != nil {
		return nil, durableErr
	} else if found {
		return durable, nil
	}
	if len(identities) == 0 {
		return nil, errPlayerTShockBanTicketsNotFound
	}

	matchesIdentity := func(identifier string) bool {
		for _, expected := range identities {
			if strings.EqualFold(strings.TrimSpace(identifier), expected) {
				return true
			}
		}
		return false
	}
	isDirectIdentity := func(identifier string) bool {
		lower := strings.ToLower(strings.TrimSpace(identifier))
		return strings.HasPrefix(lower, "ip:") || strings.HasPrefix(lower, "name:")
	}
	anchors := make([]tshockPlayerBanTicket, 0, len(all))
	for _, ticket := range all {
		if matchesIdentity(ticket.Identifier) {
			anchors = append(anchors, ticket)
		}
	}
	if len(anchors) == 0 {
		return nil, errPlayerTShockBanTicketsNotFound
	}
	selected := make(map[int]tshockPlayerBanTicket, len(anchors))
	sameCluster := func(ticket, anchor tshockPlayerBanTicket) bool {
		if ticket.Number == anchor.Number {
			return true
		}
		if ticket.Reason != anchor.Reason || ticket.BanningUser != anchor.BanningUser || ticket.Date <= 0 || anchor.Date <= 0 {
			return false
		}
		delta := ticket.Date - anchor.Date
		if delta < 0 {
			delta = -delta
		}
		return delta <= tshockBanTicketClusterWindowTicks
	}
	for _, anchor := range anchors {
		cluster := make([]tshockPlayerBanTicket, 0, len(all))
		for _, ticket := range all {
			if sameCluster(ticket, anchor) {
				cluster = append(cluster, ticket)
			}
		}
		for _, ticket := range cluster {
			if _, isAccount := tshockIdentifierValue(ticket.Identifier, "acc:"); isAccount {
				bound, verifyErr := verifyTShockAccountTicket(database, ticket, cluster)
				if verifyErr != nil {
					return nil, verifyErr
				}
				if !bound {
					return nil, errPlayerTShockBanTicketsAmbiguous
				}
			}
		}
		for _, ticket := range all {
			// The anchor itself is always part of its cluster. Sibling rows
			// must match the reason/operator and the tiny creation window;
			// otherwise two independent bans for the same player would be
			// merged merely because they share an IP/name identifier.
			if !sameCluster(ticket, anchor) {
				continue
			}
			if isDirectIdentity(ticket.Identifier) && !matchesIdentity(ticket.Identifier) {
				// A second IP/name row in the same metadata/time cluster is
				// evidence that the cluster may belong to another player's ban.
				// Do not guess which numeric ticket is safe to revoke.
				return nil, errPlayerTShockBanTicketsAmbiguous
			}
			selected[ticket.Number] = ticket
		}
	}
	if len(selected) == 0 {
		return nil, errPlayerTShockBanTicketsNotFound
	}

	tickets := make([]tshockPlayerBanTicket, 0, len(selected))
	for _, ticket := range selected {
		tickets = append(tickets, ticket)
	}
	sort.Slice(tickets, func(i, j int) bool { return tickets[i].Number < tickets[j].Number })
	// Capture the exact identity for future offline unban attempts. A schema
	// migration may not have created the table in old in-memory fixtures, so a
	// persistence failure is surfaced here and the caller can decide whether to
	// fall back or fail closed.
	if err := persistTShockBanTicketMappings(player, tickets); err != nil && sqliteTableExists(db.DB, "player_tshock_ban_tickets") {
		return nil, err
	}
	return tickets, nil
}

func findActiveTShockBanTickets(player *playerActionTarget) ([]int, error) {
	rows, err := findActiveTShockBanTicketRows(player)
	if err != nil {
		return nil, err
	}
	tickets := make([]int, 0, len(rows))
	for _, row := range rows {
		tickets = append(tickets, row.Number)
	}
	return tickets, nil
}

func buildPlayerUnbanTicketCommand(ticketNumber int) (string, error) {
	if ticketNumber <= 0 {
		return "", fmt.Errorf("无效的 TShock 封禁票据编号")
	}
	command := "/ban del " + strconv.Itoa(ticketNumber)
	if len([]rune(command)) > maxRoomCommandLength {
		return "", fmt.Errorf("玩家命令长度不能超过 %d 个字符", maxRoomCommandLength)
	}
	return command, nil
}

// parsePlayerUnbanTicketCommand validates the persisted command before an
// operator retry can replay it.  Legacy name-based `/ban del Alice` rows are
// rejected because TShock interprets the argument as an integer ticket.
func parsePlayerUnbanTicketCommand(command string) (int, error) {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) != 3 || fields[0] != "/ban" || fields[1] != "del" {
		return 0, fmt.Errorf("TShock 解封命令必须是 /ban del <ticketNumber>")
	}
	ticket, err := strconv.Atoi(fields[2])
	if err != nil || ticket <= 0 || strconv.Itoa(ticket) != fields[2] {
		return 0, fmt.Errorf("TShock 解封命令的 ticketNumber 无效")
	}
	return ticket, nil
}
