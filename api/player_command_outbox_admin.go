package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"terraria-panel/db"
	"terraria-panel/models"
)

// Reconciliation is deliberately metadata-only.  It records an operator's
// decision about an already-delivered (or potentially delivered) command; it
// never sends the command again and never changes the player state implicitly.
const (
	PlayerCommandOutboxResolutionConfirmedApplied    = "confirmed_applied"
	PlayerCommandOutboxResolutionConfirmedNotApplied = "confirmed_not_applied"
	PlayerCommandOutboxResolutionDeferred            = "deferred"

	maxPlayerCommandOutboxPageSize     = 100
	maxPlayerCommandOutboxNoteSize     = 2000
	maxPlayerCommandOutboxOperatorSize = 256
)

var playerCommandOutboxResolutions = map[string]struct{}{
	PlayerCommandOutboxResolutionConfirmedApplied:    {},
	PlayerCommandOutboxResolutionConfirmedNotApplied: {},
	PlayerCommandOutboxResolutionDeferred:            {},
}

type playerCommandOutboxRetryParent struct {
	ID                   int64
	RoomID               sql.NullInt64
	PlayerID             sql.NullInt64
	RoomNameSnapshot     sql.NullString
	ServerTypeSnapshot   sql.NullString
	PlayerName           sql.NullString
	Command              sql.NullString
	Action               sql.NullString
	Reason               sql.NullString
	DesiredBanned        sql.NullBool
	WrittenBytes         sql.NullInt64
	Status               sql.NullString
	DispatchOutcome      sql.NullString
	SentAt               sql.NullString
	ReconciliationStatus sql.NullString
}

type playerCommandOutboxRetryExistsError struct {
	ParentID int64
	ChildID  int64
}

func (e *playerCommandOutboxRetryExistsError) Error() string {
	if e == nil {
		return "player command outbox retry already exists"
	}
	return fmt.Sprintf("player command outbox %d already has retry child %d", e.ParentID, e.ChildID)
}

// Only states in which no in-flight worker can still append a runtime write
// may be closed by an operator. In particular, pending/dispatching rows are
// not safe to annotate: a worker can claim them after the metadata update and
// deliver a command that contradicts a prior "not applied" decision. Startup
// reconciliation converts an abandoned pending row to failed and an abandoned
// sent row to local_persist_failed first.
func isPlayerCommandOutboxManuallyResolvableStatus(status string) bool {
	switch status {
	case playerCommandOutboxFailed, playerCommandOutboxUncertain, playerCommandOutboxLocalPersistFailed:
		return true
	default:
		return false
	}
}

// validatePlayerCommandOutboxResolutionEvidence prevents an operator-facing
// label from contradicting evidence already made durable by the dispatch
// state machine. A known failure proves that the command was not delivered;
// a local persistence failure proves that the runtime write completed. Only
// an uncertain write may legitimately be resolved in either direction after
// independent inspection. Deferred records no delivery conclusion.
func validatePlayerCommandOutboxResolutionEvidence(status, dispatchOutcome, resolution string) error {
	canonicalStatus, canonicalOutcome, err := canonicalPlayerCommandOutboxState(status, dispatchOutcome, false)
	if err != nil {
		return err
	}
	if !isPlayerCommandOutboxManuallyResolvableStatus(canonicalStatus) {
		return fmt.Errorf("outbox status %q cannot be reconciled manually", canonicalStatus)
	}
	switch resolution {
	case PlayerCommandOutboxResolutionDeferred:
		return nil
	case PlayerCommandOutboxResolutionConfirmedApplied:
		if canonicalOutcome == playerCommandOutboxDispatchKnownFailure {
			return fmt.Errorf("known dispatch failure cannot be confirmed as applied")
		}
		return nil
	case PlayerCommandOutboxResolutionConfirmedNotApplied:
		if canonicalOutcome == playerCommandOutboxDispatchLocalPersisted {
			return fmt.Errorf("completed runtime write cannot be confirmed as not applied")
		}
		return nil
	default:
		return fmt.Errorf("unsupported reconciliation resolution %q", resolution)
	}
}

// PlayerCommandOutboxItem is the audit-safe representation exposed to an
// administrator.  Room/player IDs remain nullable because room deletion uses
// ON DELETE SET NULL; snapshots keep the original target identifiable.
type PlayerCommandOutboxItem struct {
	ID                   int64  `json:"id"`
	RoomID               *int64 `json:"roomId,omitempty"`
	PlayerID             *int64 `json:"playerId,omitempty"`
	RoomNameSnapshot     string `json:"roomName"`
	ServerTypeSnapshot   string `json:"serverType"`
	PlayerName           string `json:"playerName"`
	Action               string `json:"action"`
	Command              string `json:"command"`
	Reason               string `json:"reason,omitempty"`
	DesiredBanned        *bool  `json:"desiredBanned,omitempty"`
	PID                  int    `json:"pid"`
	Generation           uint64 `json:"generation"`
	WrittenBytes         int    `json:"writtenBytes"`
	DispatchOutcome      string `json:"dispatchOutcome"`
	Status               string `json:"status"`
	Attempts             int    `json:"attempts"`
	AttemptStartedAt     string `json:"attemptStartedAt,omitempty"`
	SentAt               string `json:"sentAt,omitempty"`
	ResolvedAt           string `json:"resolvedAt,omitempty"`
	LastError            string `json:"lastError,omitempty"`
	ReconciliationStatus string `json:"reconciliationStatus,omitempty"`
	ReconciliationNote   string `json:"reconciliationNote,omitempty"`
	ReconciledBy         string `json:"reconciledBy,omitempty"`
	ReconciledAt         string `json:"reconciledAt,omitempty"`
	RetryOfID            *int64 `json:"retryOfId,omitempty"`
	RetryConfirmed       bool   `json:"retryConfirmed,omitempty"`
	RetryRequestedBy     string `json:"retryRequestedBy,omitempty"`
	RetryNote            string `json:"retryNote,omitempty"`
	RetryRequestedAt     string `json:"retryRequestedAt,omitempty"`
	CreatedAt            string `json:"createdAt"`
	UpdatedAt            string `json:"updatedAt"`
}

type playerCommandOutboxListFilter struct {
	Status     string
	Resolution string
	RoomID     *int64
	PlayerID   *int64
	Page       int
	PageSize   int
	Offset     int
}

// GetPlayerCommandOutbox returns durable command attempts for administrative
// inspection.  It is intentionally read-only: no row is claimed or replayed
// by a GET request.
func GetPlayerCommandOutbox(c *gin.Context) {
	filter, err := parsePlayerCommandOutboxListFilter(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}
	items, total, err := listPlayerCommandOutbox(filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取玩家命令 outbox 失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"items":      items,
		"total":      total,
		"page":       filter.Page,
		"pageSize":   filter.PageSize,
		"status":     filter.Status,
		"resolution": filter.Resolution,
	}))
}

// GetPlayerCommandOutboxItem returns one durable command attempt by ID.
func GetPlayerCommandOutboxItem(c *gin.Context) {
	id, err := parsePositivePlayerCommandOutboxID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}
	item, err := queryPlayerCommandOutboxItem(id)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, models.ErrorResponse("玩家命令 outbox 记录不存在"))
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取玩家命令 outbox 失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, models.SuccessResponse(item))
}

// ResolvePlayerCommandOutbox records an explicit operator decision for a
// non-completed row.  This endpoint cannot make a runtime command true or
// false; it only closes the audit loop after the operator has checked the
// server and local state through an independent channel.
func ResolvePlayerCommandOutbox(c *gin.Context) {
	id, err := parsePositivePlayerCommandOutboxID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}
	var req struct {
		Resolution string `json:"resolution"`
		Note       string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误: "+err.Error()))
		return
	}
	req.Resolution = strings.ToLower(strings.TrimSpace(req.Resolution))
	if _, ok := playerCommandOutboxResolutions[req.Resolution]; !ok {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的 reconciliation resolution"))
		return
	}
	req.Note = strings.TrimSpace(req.Note)
	if req.Note == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("reconciliation note 不能为空"))
		return
	}
	if containsCommandSeparator(req.Note) {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("reconciliation note 不能包含换行符或空字符"))
		return
	}
	if len([]rune(req.Note)) > maxPlayerCommandOutboxNoteSize {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(fmt.Sprintf("reconciliation note 不能超过 %d 个字符", maxPlayerCommandOutboxNoteSize)))
		return
	}
	operator := strings.TrimSpace(c.GetString("username"))
	if operator == "" {
		c.JSON(http.StatusUnauthorized, models.ErrorResponse("缺少操作员身份"))
		return
	}
	if containsCommandSeparator(operator) || len([]rune(operator)) > 256 {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("操作员身份无效"))
		return
	}

	if db.DB == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("数据库未初始化"))
		return
	}
	tx, err := db.DB.Begin()
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("开始 reconciliation 事务失败: "+err.Error()))
		return
	}
	defer func() { _ = tx.Rollback() }()
	var currentStatus, currentOutcome, currentResolution sql.NullString
	var currentWrittenBytes sql.NullInt64
	var currentSentAt sql.NullString
	if err := tx.QueryRow(`
		SELECT status, dispatch_outcome, COALESCE(reconciliation_status, ''),
		       written_bytes, sent_at
		FROM player_command_outbox WHERE id = ?
	`, id).Scan(&currentStatus, &currentOutcome, &currentResolution, &currentWrittenBytes, &currentSentAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, models.ErrorResponse("玩家命令 outbox 记录不存在"))
			return
		}
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("检查 outbox 状态失败: "+err.Error()))
		return
	}
	if !currentStatus.Valid || !currentOutcome.Valid {
		c.JSON(http.StatusConflict, models.ErrorResponse("outbox 状态不完整，拒绝 reconciliation"))
		return
	}
	if _, _, stateErr := canonicalPlayerCommandOutboxState(currentStatus.String, currentOutcome.String, false); stateErr != nil {
		c.JSON(http.StatusConflict, models.ErrorResponse("outbox 状态矛盾，拒绝 reconciliation: "+stateErr.Error()))
		return
	}
	if evidenceErr := validatePlayerCommandOutboxDeliveryEvidence(
		currentStatus.String, currentOutcome.String, currentWrittenBytes, currentSentAt,
	); evidenceErr != nil {
		c.JSON(http.StatusConflict, models.ErrorResponse("outbox 状态与投递证据矛盾，拒绝 reconciliation: "+evidenceErr.Error()))
		return
	}
	if !isPlayerCommandOutboxManuallyResolvableStatus(currentStatus.String) {
		c.JSON(http.StatusConflict, models.ErrorResponse("当前 outbox 状态仍可能有执行者，必须先完成启动恢复或等待状态进入 terminal"))
		return
	}
	if evidenceErr := validatePlayerCommandOutboxResolutionEvidence(
		currentStatus.String, currentOutcome.String, req.Resolution,
	); evidenceErr != nil {
		c.JSON(http.StatusConflict, models.ErrorResponse("reconciliation 结论与投递证据矛盾: "+evidenceErr.Error()))
		return
	}
	if strings.TrimSpace(currentResolution.String) != "" {
		c.JSON(http.StatusConflict, models.ErrorResponse("玩家命令 outbox 已被其他操作员 reconciliation"))
		return
	}
	result, err := tx.Exec(`
		UPDATE player_command_outbox
		SET reconciliation_status = ?, reconciliation_note = ?,
			reconciled_by = ?, reconciled_at = CURRENT_TIMESTAMP,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
		  AND status = ?
		  AND dispatch_outcome = ?
		  AND status <> ?
		  AND TRIM(COALESCE(reconciliation_status, '')) = ''
	`, req.Resolution, req.Note, operator, id, currentStatus.String, currentOutcome.String, playerCommandOutboxCompleted)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("写入 reconciliation 失败: "+err.Error()))
		return
	}
	rows, err := result.RowsAffected()
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("检查 reconciliation 写入结果失败: "+err.Error()))
		return
	}
	if rows != 1 {
		var status, resolution string
		lookupErr := tx.QueryRow(`
			SELECT status, COALESCE(reconciliation_status, '')
			FROM player_command_outbox WHERE id = ?
		`, id).Scan(&status, &resolution)
		if errors.Is(lookupErr, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, models.ErrorResponse("玩家命令 outbox 记录不存在"))
			return
		}
		if lookupErr != nil {
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("检查 reconciliation 状态失败: "+lookupErr.Error()))
			return
		}
		if status == playerCommandOutboxCompleted {
			c.JSON(http.StatusConflict, models.ErrorResponse("已完成的玩家命令不能再次 reconciliation"))
			return
		}
		if strings.TrimSpace(resolution) != "" {
			c.JSON(http.StatusConflict, models.ErrorResponse("玩家命令 outbox 已被其他操作员 reconciliation"))
			return
		}
		c.JSON(http.StatusConflict, models.ErrorResponse("玩家命令 outbox 状态已变化，请重新读取"))
		return
	}
	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("提交 reconciliation 失败: "+err.Error()))
		return
	}
	item, err := queryPlayerCommandOutboxItem(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取 reconciliation 结果失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, models.SuccessResponse(item))
}

// RecoverPlayerCommandOutbox performs the only supported state-changing
// reconciliation: a numeric TShock unban whose already-delivered runtime ACK
// can be independently proven. It never writes to the process transport.
func RecoverPlayerCommandOutbox(c *gin.Context) {
	id, err := parsePositivePlayerCommandOutboxID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Note    string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误: "+err.Error()))
		return
	}
	if !req.Confirm {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("late-ACK recovery 必须显式 confirm=true"))
		return
	}
	operator := strings.TrimSpace(c.GetString("username"))
	if operator == "" {
		c.JSON(http.StatusUnauthorized, models.ErrorResponse("缺少操作员身份"))
		return
	}
	result, err := recoverTShockUnbanOutbox(id, operator, req.Note)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, sql.ErrNoRows):
			status = http.StatusNotFound
		case errors.Is(err, errTShockUnbanOutboxRecoveryNotEligible),
			errors.Is(err, errTShockUnbanOutboxRecoverySuperseded),
			errors.Is(err, errPlayerTShockUnbanTicketActive),
			errors.Is(err, errPlayerTShockUnbanEvidenceDrift):
			status = http.StatusConflict
		}
		c.JSON(status, models.ErrorResponse(err.Error()))
		return
	}
	item, err := queryPlayerCommandOutboxItem(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取 late-ACK recovery 结果失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{"recovery": result, "outbox": item}))
}

// RetryPlayerCommandOutbox explicitly replays only a command whose previous
// transport failure proved that zero bytes were written. The retry is a new
// outbox row linked to the original attempt; uncertain and local-persist-failed
// rows remain metadata-only reconciliation cases.
func RetryPlayerCommandOutbox(c *gin.Context) {
	id, err := parsePositivePlayerCommandOutboxID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Note    string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误: "+err.Error()))
		return
	}
	if !req.Confirm {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("retry 必须显式 confirm=true"))
		return
	}
	req.Note = strings.TrimSpace(req.Note)
	if req.Note == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("retry note 不能为空"))
		return
	}
	if containsCommandSeparator(req.Note) {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("retry note 不能包含换行符或空字符"))
		return
	}
	if len([]rune(req.Note)) > maxPlayerCommandOutboxNoteSize {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(fmt.Sprintf("retry note 不能超过 %d 个字符", maxPlayerCommandOutboxNoteSize)))
		return
	}
	operator := strings.TrimSpace(c.GetString("username"))
	if operator == "" {
		c.JSON(http.StatusUnauthorized, models.ErrorResponse("缺少操作员身份"))
		return
	}
	if containsCommandSeparator(operator) || len([]rune(operator)) > maxPlayerCommandOutboxOperatorSize {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("操作员身份无效"))
		return
	}

	parent, err := loadPlayerCommandOutboxRetryParent(id)
	if err != nil {
		writePlayerCommandOutboxRetryError(c, err)
		return
	}
	if err := validatePlayerCommandOutboxRetryParent(parent); err != nil {
		writePlayerCommandOutboxRetryError(c, err)
		return
	}
	roomID, playerID := int(parent.RoomID.Int64), int(parent.PlayerID.Int64)
	// An explicit retry is rare and irreversible once its runtime bytes are
	// written. Use the room's cross-process exclusive lease so two panel
	// instances cannot race the same retry child transaction or lifecycle.
	unlock, err := acquireRoomLifecycle(roomID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("获取房间 retry 排他锁失败: "+err.Error()))
		return
	}
	defer unlock()

	// Re-read every identity-bearing value after taking the room lease. This
	// closes the local race with player movement, room deletion, and a process
	// replacement before the child intent is inserted.
	parent, err = loadPlayerCommandOutboxRetryParent(id)
	if err != nil {
		writePlayerCommandOutboxRetryError(c, err)
		return
	}
	if err := validatePlayerCommandOutboxRetryParent(parent); err != nil {
		writePlayerCommandOutboxRetryError(c, err)
		return
	}
	if int(parent.RoomID.Int64) != roomID || int(parent.PlayerID.Int64) != playerID {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: outbox target IDs changed", errPlayerCommandOutboxRetryIdentityChanged))
		return
	}
	// The player as the original action resolved them: in the outbox row's
	// room, while they are online in it or it is still their default room.
	player, err := getPlayerActionTargetInRoom(playerID, roomID)
	if err != nil {
		writePlayerCommandOutboxRetryError(c, err)
		return
	}
	if player == nil || player.ID != playerID || player.RoomID != roomID ||
		!parent.PlayerName.Valid || player.Name != parent.PlayerName.String {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: 玩家 ID、房间或名称已变化", errPlayerCommandOutboxRetryIdentityChanged))
		return
	}
	if err := validatePlayerCommandField("玩家名", player.Name); err != nil {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryIdentityChanged, err))
		return
	}
	// A TShock ban kicks the player, so an unban retry must remain eligible
	// after the player has transitioned offline.  Kick/ban retries still need a
	// live online identity because their command targets the current session.
	if parent.Action.String != "unban" && !strings.EqualFold(strings.TrimSpace(player.Status), "online") {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: 玩家当前不在线", errPlayerCommandOutboxRetryIdentityChanged))
		return
	}
	if roomStorage == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("房间存储未初始化"))
		return
	}
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取房间失败: "+err.Error()))
		return
	}
	if room == nil || room.ID != roomID {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: 房间不存在", errPlayerCommandOutboxRetryIdentityChanged))
		return
	}
	if parent.RoomNameSnapshot.Valid && strings.TrimSpace(parent.RoomNameSnapshot.String) != "" &&
		room.Name != parent.RoomNameSnapshot.String {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: 房间名称已变化", errPlayerCommandOutboxRetryIdentityChanged))
		return
	}
	if parent.ServerTypeSnapshot.Valid && strings.TrimSpace(parent.ServerTypeSnapshot.String) != "" &&
		normalizeRoomRuntimeType(room.ServerType) != normalizeRoomRuntimeType(parent.ServerTypeSnapshot.String) {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: 房间运行时类型已变化", errPlayerCommandOutboxRetryIdentityChanged))
		return
	}
	if !strings.EqualFold(strings.TrimSpace(room.Status), "running") {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: 房间当前未运行", errPlayerCommandOutboxRetryIdentityChanged))
		return
	}
	process, err := activePlayerRoomProcess(player, room)
	if err != nil {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryIdentityChanged, err))
		return
	}
	pid, generation := process.GetPID(), process.Generation()
	if pid <= 0 || generation == 0 || room.PID != pid || room.ProcessGeneration == 0 ||
		room.ProcessGeneration != generation || !process.IsCurrent() {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: PID/generation 已变化", errPlayerCommandOutboxRetryIdentityChanged))
		return
	}
	if err := validatePersistedPlayerCommandRoomIdentity(room, pid, generation); err != nil {
		writePlayerCommandOutboxRetryError(c, fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryIdentityChanged, err))
		return
	}

	command, desiredBanned, err := buildPlayerCommandOutboxRetryCommand(parent, player)
	if err != nil {
		writePlayerCommandOutboxRetryError(c, err)
		return
	}
	childID, err := createPlayerCommandOutboxRetry(parent, player, room, pid, generation, command, operator, req.Note, desiredBanned)
	if err != nil {
		writePlayerCommandOutboxRetryError(c, err)
		return
	}

	var finalize func(*sql.Tx) error
	var beforeFinalize func() error
	switch parent.Action.String {
	case "kick":
		finalize = func(tx *sql.Tx) error { return insertPlayerKickActivityTx(tx, player) }
	case "ban":
		finalize = func(tx *sql.Tx) error { return persistPlayerBanStateTx(tx, player, true, parent.Reason.String) }
	case "unban":
		ticketNumber, parseErr := parsePlayerUnbanTicketCommand(command)
		if parseErr != nil {
			writePlayerCommandOutboxRetryError(c, parseErr)
			return
		}
		var resolutionEvidence *tshockUnbanResolutionEvidence
		finalize = func(tx *sql.Tx) error {
			if resolutionEvidence == nil {
				return fmt.Errorf("TShock 解封 retry finalizer 缺少 runtime ACK 证据")
			}
			_, err := finalizeTShockUnbanEvidenceTx(tx, player, resolutionEvidence)
			return err
		}
		beforeFinalize = func() error {
			evidence, err := confirmTShockBanTicketResolved(c.Request.Context(), player, ticketNumber)
			if err == nil {
				resolutionEvidence = evidence
			}
			return err
		}
	default:
		// buildPlayerCommandOutboxRetryCommand already rejects this; keep the
		// guard here so a future action cannot create a child without a finalizer.
		writePlayerCommandOutboxRetryError(c, errPlayerCommandOutboxRetryNotEligible)
		return
	}
	dispatch := func() error {
		return dispatchPlayerCommandForIdentity(c.Request.Context(), player, room, process, pid, generation, command)
	}
	if err := executePlayerCommandOutboxIntent(childID, command, dispatch, finalize, beforeFinalize); err != nil {
		item, itemErr := queryPlayerCommandOutboxItem(childID)
		if itemErr == nil {
			c.JSON(playerActionErrorStatus(err), gin.H{"success": false, "error": err.Error(), "outbox": item})
			return
		}
		c.JSON(playerActionErrorStatus(err), models.ErrorResponse(err.Error()))
		return
	}
	item, err := queryPlayerCommandOutboxItem(childID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取 retry 结果失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, models.SuccessResponse(item))
}

func writePlayerCommandOutboxRetryError(c *gin.Context, err error) error {
	status := http.StatusInternalServerError
	var duplicate *playerCommandOutboxRetryExistsError
	switch {
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, errPlayerNotFound), errors.Is(err, errPlayerRoomNotFound):
		status = http.StatusNotFound
	case errors.As(err, &duplicate):
		status = http.StatusConflict
	case errors.Is(err, errPlayerCommandOutboxRetryNotEligible), errors.Is(err, errPlayerCommandOutboxRetryIdentityChanged):
		status = http.StatusConflict
	case errors.Is(err, errPlayerCommandOutboxInvalid):
		status = http.StatusBadRequest
	}
	c.JSON(status, models.ErrorResponse(err.Error()))
	return err
}

func loadPlayerCommandOutboxRetryParent(id int64) (playerCommandOutboxRetryParent, error) {
	var parent playerCommandOutboxRetryParent
	if db.DB == nil {
		return parent, fmt.Errorf("数据库未初始化")
	}
	parent.ID = id
	err := db.DB.QueryRow(`
		SELECT room_id, player_id, room_name_snapshot, server_type_snapshot,
		       player_name, command, action, reason, desired_banned, written_bytes,
		       status, dispatch_outcome, sent_at, reconciliation_status
		FROM player_command_outbox WHERE id = ?
	`, id).Scan(
		&parent.RoomID, &parent.PlayerID, &parent.RoomNameSnapshot, &parent.ServerTypeSnapshot,
		&parent.PlayerName, &parent.Command, &parent.Action, &parent.Reason, &parent.DesiredBanned,
		&parent.WrittenBytes, &parent.Status, &parent.DispatchOutcome, &parent.SentAt,
		&parent.ReconciliationStatus,
	)
	return parent, err
}

func validatePlayerCommandOutboxRetryParent(parent playerCommandOutboxRetryParent) error {
	if parent.ID <= 0 || !parent.RoomID.Valid || parent.RoomID.Int64 <= 0 ||
		!parent.PlayerID.Valid || parent.PlayerID.Int64 <= 0 {
		return fmt.Errorf("%w: outbox 缺少有效 room_id/player_id", errPlayerCommandOutboxRetryNotEligible)
	}
	if !parent.Status.Valid || !parent.DispatchOutcome.Valid {
		return fmt.Errorf("%w: outbox 状态不完整", errPlayerCommandOutboxRetryNotEligible)
	}
	if _, _, err := canonicalPlayerCommandOutboxState(parent.Status.String, parent.DispatchOutcome.String, false); err != nil {
		return fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryNotEligible, err)
	}
	if parent.Status.String != playerCommandOutboxFailed || parent.DispatchOutcome.String != playerCommandOutboxDispatchKnownFailure {
		return fmt.Errorf("%w: 仅允许 failed/known_failure 记录", errPlayerCommandOutboxRetryNotEligible)
	}
	if !parent.WrittenBytes.Valid || parent.WrittenBytes.Int64 != 0 {
		return fmt.Errorf("%w: written_bytes 必须为 0", errPlayerCommandOutboxRetryNotEligible)
	}
	if parent.SentAt.Valid {
		return fmt.Errorf("%w: sent_at 已存在投递证据", errPlayerCommandOutboxRetryNotEligible)
	}
	if strings.TrimSpace(parent.ReconciliationStatus.String) != "" {
		return fmt.Errorf("%w: 记录已经完成 reconciliation", errPlayerCommandOutboxRetryNotEligible)
	}
	if !parent.PlayerName.Valid {
		return fmt.Errorf("%w: 玩家名称缺失", errPlayerCommandOutboxRetryNotEligible)
	}
	if err := validatePlayerCommandField("玩家名", parent.PlayerName.String); err != nil {
		return fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryNotEligible, err)
	}
	if !parent.Action.Valid || strings.TrimSpace(parent.Action.String) != parent.Action.String {
		return fmt.Errorf("%w: action 无效", errPlayerCommandOutboxRetryNotEligible)
	}
	switch parent.Action.String {
	case "kick":
		if parent.DesiredBanned.Valid {
			return fmt.Errorf("%w: kick 记录不应带 desired_banned", errPlayerCommandOutboxRetryNotEligible)
		}
	case "ban":
		if !parent.DesiredBanned.Valid || !parent.DesiredBanned.Bool {
			return fmt.Errorf("%w: ban 记录 desired_banned 不一致", errPlayerCommandOutboxRetryNotEligible)
		}
	case "unban":
		if !parent.DesiredBanned.Valid || parent.DesiredBanned.Bool {
			return fmt.Errorf("%w: unban 记录 desired_banned 不一致", errPlayerCommandOutboxRetryNotEligible)
		}
		if !parent.Command.Valid {
			return fmt.Errorf("%w: unban 记录缺少命令", errPlayerCommandOutboxRetryNotEligible)
		}
		if _, err := parsePlayerUnbanTicketCommand(parent.Command.String); err != nil {
			return fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryNotEligible, err)
		}
	default:
		return fmt.Errorf("%w: 不支持的 action %q", errPlayerCommandOutboxRetryNotEligible, parent.Action.String)
	}
	if strings.ContainsAny(parent.Reason.String, "\r\n\x00") {
		return fmt.Errorf("%w: reason 包含无效分隔符", errPlayerCommandOutboxRetryNotEligible)
	}
	return nil
}

func buildPlayerCommandOutboxRetryCommand(parent playerCommandOutboxRetryParent, player *playerActionTarget) (string, *bool, error) {
	if player == nil {
		return "", nil, fmt.Errorf("%w: 玩家不存在", errPlayerCommandOutboxRetryIdentityChanged)
	}
	switch parent.Action.String {
	case "kick":
		command, err := buildPlayerKickCommand(player)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryNotEligible, err)
		}
		return command, nil, nil
	case "ban":
		desired := true
		command, err := buildPlayerBanCommand(player, parent.Reason.String)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryNotEligible, err)
		}
		return command, &desired, nil
	case "unban":
		desired := false
		ticketNumber, err := parsePlayerUnbanTicketCommand(parent.Command.String)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryNotEligible, err)
		}
		command, err := buildPlayerUnbanCommandForTicket(player, ticketNumber)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %v", errPlayerCommandOutboxRetryNotEligible, err)
		}
		return command, &desired, nil
	default:
		return "", nil, fmt.Errorf("%w: 不支持的 action %q", errPlayerCommandOutboxRetryNotEligible, parent.Action.String)
	}
}

func createPlayerCommandOutboxRetry(parent playerCommandOutboxRetryParent, player *playerActionTarget, room *models.Room, pid int, generation uint64, command, operator, note string, desiredBanned *bool) (int64, error) {
	if db.DB == nil || player == nil || room == nil || parent.ID <= 0 || pid <= 0 || generation == 0 {
		return 0, errPlayerCommandOutboxInvalid
	}
	if err := validatePlayerCommandOutboxRetryParent(parent); err != nil {
		return 0, err
	}
	if player.ID <= 0 || player.RoomID != room.ID || room.ID != int(parent.RoomID.Int64) || player.ID != int(parent.PlayerID.Int64) {
		return 0, fmt.Errorf("%w: retry target identity mismatch", errPlayerCommandOutboxRetryIdentityChanged)
	}
	if command == "" || containsCommandSeparator(command) || containsCommandSeparator(operator) || containsCommandSeparator(note) {
		return 0, errPlayerCommandOutboxInvalid
	}
	var desired interface{}
	if desiredBanned != nil {
		desired = *desiredBanned
	}
	// Online in the room the player is acted on in (getPlayerActionTargetInRoom).
	playerStatusPredicate := "AND " + playerPresentInRoomSQL("p.id", strconv.Itoa(player.RoomID))
	if parent.Action.String == "unban" {
		// TShock ban enforcement kicks the target, so an unban retry is valid
		// against the durable player row even after it has gone offline.
		playerStatusPredicate = ""
	}
	tx, err := db.DB.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin player command retry transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.Exec(fmt.Sprintf(`
		INSERT INTO player_command_outbox (
			room_id, player_id, room_name_snapshot, server_type_snapshot,
			player_name, action, command, reason, desired_banned, pid, generation,
			written_bytes, dispatch_outcome, status, attempts, attempt_started_at,
			sent_at, resolved_at, last_error, reconciliation_status,
			reconciliation_note, reconciled_by, reconciled_at, retry_of_id,
			retry_confirmed, retry_requested_by, retry_note, retry_requested_at,
			created_at, updated_at
		)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 0, NULL, NULL, NULL,
		       '', '', '', '', NULL, ?, 1, ?, ?, CURRENT_TIMESTAMP,
		       CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		FROM player_command_outbox
		WHERE id = ?
		  AND status = ?
		  AND dispatch_outcome = ?
		  AND written_bytes = 0
		  AND sent_at IS NULL
		  AND TRIM(COALESCE(reconciliation_status, '')) = ''
		  AND room_id = ?
		  AND player_id = ?
		  AND player_name = ?
		  AND action = ?
		  AND (TRIM(COALESCE(room_name_snapshot, '')) = '' OR room_name_snapshot = ?)
		  AND (TRIM(COALESCE(server_type_snapshot, '')) = '' OR server_type_snapshot = ?)
		  AND EXISTS (
			  SELECT 1
			  FROM rooms current_room
			  WHERE current_room.id = ?
				AND current_room.name = ?
				AND current_room.server_type = ?
				AND LOWER(TRIM(COALESCE(current_room.status, ''))) = 'running'
				AND current_room.pid = ?
				AND COALESCE(current_room.process_generation, 0) = ?
		  )
		  AND EXISTS (
			  SELECT 1
			  FROM players p
			  WHERE p.id = ?
				AND `+playerActionRoomForSQL(player.RoomID)+` = ?
				AND p.name = ?
				%s
		  )
		  AND NOT EXISTS (
			  SELECT 1 FROM player_command_outbox child WHERE child.retry_of_id = ?
		  )
	`, playerStatusPredicate), room.ID, player.ID, room.Name, room.ServerType, player.Name, parent.Action.String,
		command, parent.Reason.String, desired, pid, generation,
		playerCommandOutboxDispatchNotAttempted, playerCommandOutboxPending,
		parent.ID, operator, note, parent.ID, playerCommandOutboxFailed, playerCommandOutboxDispatchKnownFailure,
		room.ID, player.ID, player.Name, parent.Action.String,
		room.Name, room.ServerType,
		room.ID, room.Name, room.ServerType, pid, int64(generation),
		player.ID, player.RoomID, player.Name,
		parent.ID)
	if err != nil {
		// End this transaction before looking for the winner. Querying through
		// the losing transaction retains its old WAL snapshot and can keep the
		// winning worker's post-dispatch finalization blocked until busy_timeout.
		_ = tx.Rollback()
		childID, lookupErr := loadPlayerCommandOutboxRetryChildID(parent.ID)
		if lookupErr == nil {
			return 0, &playerCommandOutboxRetryExistsError{ParentID: parent.ID, ChildID: childID}
		}
		return 0, fmt.Errorf("insert player command retry intent: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("inspect player command retry insert: %w", err)
	}
	if rows != 1 {
		_ = tx.Rollback()
		if childID, lookupErr := loadPlayerCommandOutboxRetryChildID(parent.ID); lookupErr == nil {
			return 0, &playerCommandOutboxRetryExistsError{ParentID: parent.ID, ChildID: childID}
		}
		return 0, fmt.Errorf("%w: parent 状态或身份已变化", errPlayerCommandOutboxRetryNotEligible)
	}
	childID, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read player command retry id: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit player command retry intent: %w", err)
	}
	return childID, nil
}

func loadPlayerCommandOutboxRetryChildID(parentID int64) (int64, error) {
	var childID int64
	err := db.DB.QueryRow(`SELECT id FROM player_command_outbox WHERE retry_of_id = ?`, parentID).Scan(&childID)
	return childID, err
}

func parsePlayerCommandOutboxListFilter(c *gin.Context) (playerCommandOutboxListFilter, error) {
	filter := playerCommandOutboxListFilter{Page: 1, PageSize: 20, Status: "all", Resolution: "all"}
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			return filter, fmt.Errorf("page 必须是大于 0 的整数")
		}
		filter.Page = value
	}
	if raw := strings.TrimSpace(c.Query("pageSize")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxPlayerCommandOutboxPageSize {
			return filter, fmt.Errorf("pageSize 必须在 1 到 %d 之间", maxPlayerCommandOutboxPageSize)
		}
		filter.PageSize = value
	}
	filter.Status = strings.ToLower(strings.TrimSpace(c.Query("status")))
	if filter.Status == "" {
		filter.Status = "all"
	}
	if filter.Status != "all" && !isPlayerCommandOutboxStatus(filter.Status) {
		return filter, fmt.Errorf("无效的 outbox status")
	}
	filter.Resolution = strings.ToLower(strings.TrimSpace(c.Query("resolution")))
	if filter.Resolution == "" {
		filter.Resolution = "all"
	}
	if filter.Resolution != "all" && filter.Resolution != "unresolved" {
		if _, ok := playerCommandOutboxResolutions[filter.Resolution]; !ok {
			return filter, fmt.Errorf("无效的 reconciliation resolution")
		}
	}
	roomID, err := parseOptionalPositiveOutboxID(c.Query("roomId"))
	if err != nil {
		return filter, fmt.Errorf("无效的 roomId")
	}
	playerID, err := parseOptionalPositiveOutboxID(c.Query("playerId"))
	if err != nil {
		return filter, fmt.Errorf("无效的 playerId")
	}
	filter.RoomID = roomID
	filter.PlayerID = playerID
	maxInt := int(^uint(0) >> 1)
	if filter.Page-1 > maxInt/filter.PageSize {
		return filter, fmt.Errorf("page 超出范围")
	}
	filter.Offset = (filter.Page - 1) * filter.PageSize
	return filter, nil
}

func parsePositivePlayerCommandOutboxID(raw string) (int64, error) {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("无效的 outbox ID")
	}
	return value, nil
}

func parseOptionalPositiveOutboxID(raw string) (*int64, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	value, err := parsePositivePlayerCommandOutboxID(raw)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func isPlayerCommandOutboxStatus(status string) bool {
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

func listPlayerCommandOutbox(filter playerCommandOutboxListFilter) ([]PlayerCommandOutboxItem, int, error) {
	if db.DB == nil {
		return nil, 0, fmt.Errorf("数据库未初始化")
	}
	where, args := playerCommandOutboxWhere(filter)
	total, err := scanSQLiteInt64AsInt(
		db.DB.QueryRow(`SELECT COUNT(*) FROM player_command_outbox`+where, args...),
		"total count",
	)
	if err != nil {
		return nil, 0, fmt.Errorf("统计 outbox 记录: %w", err)
	}
	rows, err := db.DB.Query(playerCommandOutboxSelect+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, filter.PageSize, filter.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("查询 outbox 记录: %w", err)
	}
	defer rows.Close()
	items := make([]PlayerCommandOutboxItem, 0)
	for rows.Next() {
		item, err := scanPlayerCommandOutboxItem(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("读取 outbox 记录: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("遍历 outbox 记录: %w", err)
	}
	return items, total, nil
}

const playerCommandOutboxSelect = `
	SELECT id, room_id, player_id, room_name_snapshot, server_type_snapshot,
		player_name, action, command, reason, desired_banned, pid, generation,
		written_bytes, dispatch_outcome, status, attempts, attempt_started_at, sent_at, resolved_at, last_error,
		reconciliation_status, reconciliation_note, reconciled_by, reconciled_at,
		retry_of_id, retry_confirmed, retry_requested_by, retry_note, retry_requested_at,
		created_at, updated_at
	FROM player_command_outbox`

func playerCommandOutboxWhere(filter playerCommandOutboxListFilter) (string, []interface{}) {
	clauses := make([]string, 0, 4)
	args := make([]interface{}, 0, 4)
	if filter.Status != "all" {
		clauses = append(clauses, "status = ?")
		args = append(args, filter.Status)
	}
	if filter.Resolution == "unresolved" {
		clauses = append(clauses, "TRIM(COALESCE(reconciliation_status, '')) = ''")
	} else if filter.Resolution != "all" {
		clauses = append(clauses, "reconciliation_status = ?")
		args = append(args, filter.Resolution)
	}
	if filter.RoomID != nil {
		clauses = append(clauses, "room_id = ?")
		args = append(args, *filter.RoomID)
	}
	if filter.PlayerID != nil {
		clauses = append(clauses, "player_id = ?")
		args = append(args, *filter.PlayerID)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

func queryPlayerCommandOutboxItem(id int64) (PlayerCommandOutboxItem, error) {
	var item PlayerCommandOutboxItem
	if db.DB == nil {
		return item, fmt.Errorf("数据库未初始化")
	}
	row := db.DB.QueryRow(playerCommandOutboxSelect+` WHERE id = ?`, id)
	return scanPlayerCommandOutboxItem(row)
}

type playerCommandOutboxScanner interface {
	Scan(dest ...interface{}) error
}

func scanPlayerCommandOutboxItem(scanner playerCommandOutboxScanner) (PlayerCommandOutboxItem, error) {
	var item PlayerCommandOutboxItem
	var roomID, playerID, retryOfID sql.NullInt64
	var desiredBanned sql.NullBool
	var retryConfirmed sql.NullBool
	var pid, generation, writtenBytes, attempts sql.NullInt64
	var status sql.NullString
	var roomNameSnapshot, serverTypeSnapshot, playerName, action, command, reason sql.NullString
	var dispatchOutcome sql.NullString
	var attemptStartedAt, sentAt, resolvedAt, reconciledAt sql.NullString
	var lastError, reconciliationStatus, reconciliationNote, reconciledBy sql.NullString
	var retryRequestedBy, retryNote sql.NullString
	var retryRequestedAt sql.NullString
	var createdAt, updatedAt sql.NullString
	if err := scanner.Scan(
		&item.ID, &roomID, &playerID, &roomNameSnapshot, &serverTypeSnapshot,
		&playerName, &action, &command, &reason, &desiredBanned,
		&pid, &generation, &writtenBytes, &dispatchOutcome, &status, &attempts, &attemptStartedAt,
		&sentAt, &resolvedAt, &lastError, &reconciliationStatus,
		&reconciliationNote, &reconciledBy, &reconciledAt,
		&retryOfID, &retryConfirmed, &retryRequestedBy, &retryNote, &retryRequestedAt,
		&createdAt, &updatedAt,
	); err != nil {
		return item, err
	}
	if item.ID <= 0 {
		return item, fmt.Errorf("outbox id 非法: %d", item.ID)
	}
	if roomID.Valid && roomID.Int64 < 0 {
		return item, fmt.Errorf("outbox room_id 为负数")
	}
	if playerID.Valid && playerID.Int64 < 0 {
		return item, fmt.Errorf("outbox player_id 为负数")
	}
	if retryOfID.Valid && retryOfID.Int64 <= 0 {
		return item, fmt.Errorf("outbox retry_of_id 非法")
	}
	if generation.Valid && generation.Int64 < 0 {
		return item, fmt.Errorf("outbox generation 为负数")
	}
	if pid.Valid {
		if pid.Int64 < 0 {
			return item, fmt.Errorf("outbox pid 为负数")
		}
		value, err := sqliteInt64ToInt(pid.Int64, "pid")
		if err != nil {
			return item, err
		}
		item.PID = value
	}
	if writtenBytes.Valid {
		if writtenBytes.Int64 < 0 {
			return item, fmt.Errorf("outbox written_bytes 为负数")
		}
		value, err := sqliteInt64ToInt(writtenBytes.Int64, "written_bytes")
		if err != nil {
			return item, err
		}
		item.WrittenBytes = value
	}
	if generation.Valid {
		item.Generation = uint64(generation.Int64)
	}
	item.RoomNameSnapshot = roomNameSnapshot.String
	item.ServerTypeSnapshot = serverTypeSnapshot.String
	item.PlayerName = playerName.String
	item.Action = action.String
	item.Command = command.String
	item.Reason = reason.String
	item.DispatchOutcome = dispatchOutcome.String
	item.Status = status.String
	if !status.Valid || !dispatchOutcome.Valid {
		return item, fmt.Errorf("outbox %d status/dispatch_outcome 不能为 NULL", item.ID)
	}
	if _, _, err := canonicalPlayerCommandOutboxState(status.String, dispatchOutcome.String, false); err != nil {
		return item, fmt.Errorf("outbox %d 状态无效: %w", item.ID, err)
	}
	if attempts.Valid {
		if attempts.Int64 < 0 {
			return item, fmt.Errorf("outbox attempts 为负数")
		}
		value, err := sqliteInt64ToInt(attempts.Int64, "attempts")
		if err != nil {
			return item, err
		}
		item.Attempts = value
	}
	if roomID.Valid {
		value := roomID.Int64
		item.RoomID = &value
	}
	if playerID.Valid {
		value := playerID.Int64
		item.PlayerID = &value
	}
	if retryOfID.Valid {
		value := retryOfID.Int64
		item.RetryOfID = &value
	}
	if desiredBanned.Valid {
		value := desiredBanned.Bool
		item.DesiredBanned = &value
	}
	item.AttemptStartedAt = attemptStartedAt.String
	item.SentAt = sentAt.String
	item.ResolvedAt = resolvedAt.String
	item.LastError = lastError.String
	item.ReconciliationStatus = reconciliationStatus.String
	item.ReconciliationNote = reconciliationNote.String
	item.ReconciledBy = reconciledBy.String
	item.ReconciledAt = reconciledAt.String
	item.RetryConfirmed = retryConfirmed.Valid && retryConfirmed.Bool
	item.RetryRequestedBy = retryRequestedBy.String
	item.RetryNote = retryNote.String
	item.RetryRequestedAt = retryRequestedAt.String
	if item.RetryConfirmed && item.RetryOfID == nil {
		return item, fmt.Errorf("outbox retry_confirmed 缺少 retry_of_id")
	}
	item.CreatedAt = createdAt.String
	item.UpdatedAt = updatedAt.String
	if err := validatePlayerCommandOutboxDeliveryEvidence(
		status.String, dispatchOutcome.String, writtenBytes, sentAt,
	); err != nil {
		return item, fmt.Errorf("outbox %d 投递证据无效: %w", item.ID, err)
	}
	return item, nil
}
