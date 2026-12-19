package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/utils"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
)

type PlayerListItem struct {
	ID           int        `json:"id"`
	Name         string     `json:"name"`
	IP           string     `json:"ip"`
	RoomID       int        `json:"roomId"`
	RoomName     string     `json:"roomName"`
	RoomType     string     `json:"roomType"`
	RoomTypeText string     `json:"roomTypeText"`
	LoginCount   int        `json:"loginCount"`
	PlayTime     int        `json:"playTime"`
	Status       string     `json:"status"`
	Online       bool       `json:"online"`
	Banned       bool       `json:"banned"`
	LastSeen     *time.Time `json:"lastSeen,omitempty"`
	JoinTime     *time.Time `json:"joinTime,omitempty"`
	BanReason    string     `json:"banReason,omitempty"`
	BanTime      string     `json:"banTime,omitempty"`
	Operator     string     `json:"operator,omitempty"`
}

type playerActionTarget struct {
	ID       int
	Name     string
	IP       string
	RoomID   int
	RoomName string
	RoomType string
	Status   string
	IsBanned bool
}

func GetPlayers(c *gin.Context) {
	statusFilter := strings.TrimSpace(strings.ToLower(c.DefaultQuery("status", "online")))
	roomID, err := parseOptionalRoomID(c.Query("roomId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间ID"))
		return
	}

	players, err := queryPlayers(statusFilter, roomID)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}

	c.JSON(http.StatusOK, models.SuccessResponse(players))
}

func GetBannedPlayers(c *gin.Context) {
	roomID, err := parseOptionalRoomID(c.Query("roomId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间ID"))
		return
	}

	players, err := queryPlayers("banned", roomID)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}

	c.JSON(http.StatusOK, models.SuccessResponse(players))
}

func KickPlayer(c *gin.Context) {
	player, room, unlock, err := lockPlayerActionTarget(c.Param("id"), c.Query("roomId"))
	if err != nil {
		writePlayerActionError(c, err)
		return
	}
	defer unlock()

	if err := validatePlayerCommandField("玩家名", player.Name); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}
	// Online in the room the player list shows (getPlayerActionTargetInRoom).
	if player.Status != "online" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("玩家当前不在线"))
		return
	}

	process, err := activePlayerRoomProcess(player, room)
	if err != nil {
		writePlayerActionFailure(c, "目标房间进程不可用", err)
		return
	}
	pid := process.GetPID()
	generation := process.Generation()
	command, err := buildPlayerKickCommand(player)
	if err != nil {
		writePlayerActionFailure(c, "未能构造服务器踢出命令", err)
		return
	}
	if err := executePlayerCommandWithOutbox(
		player,
		room,
		pid,
		generation,
		"kick",
		command,
		"面板操作",
		nil,
		func() error {
			return dispatchPlayerCommandForIdentity(c.Request.Context(), player, room, process, pid, generation, command)
		},
		func(tx *sql.Tx) error {
			return insertPlayerKickActivityTx(tx, player)
		},
	); err != nil {
		prefix := "发送踢出命令失败"
		if errors.Is(err, ErrPlayerCommandAppliedStateUncertain) {
			prefix = "踢出命令已发送但活动日志写入失败，本地状态持久化不确定"
		}
		writePlayerActionFailure(c, prefix, err)
		return
	}
	c.JSON(http.StatusOK, models.MessageResponse("已发送踢出命令: "+player.Name))
}

func BanPlayer(c *gin.Context) {
	var req struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&req)
	if containsCommandSeparator(req.Reason) {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("封禁原因不能包含换行符或空字符"))
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "面板封禁"
	}

	player, room, unlock, err := lockPlayerActionTarget(c.Param("id"), c.Query("roomId"))
	if err != nil {
		writePlayerActionError(c, err)
		return
	}
	defer unlock()
	if err := validatePlayerCommandField("玩家名", player.Name); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}

	var dispatch func() error
	var process *utils.Process
	var command string
	var pid int
	var generation uint64
	message := "玩家 " + player.Name + " 已标记为封禁"
	if player.Status == "online" {
		var processErr error
		process, processErr = activePlayerRoomProcess(player, room)
		if processErr != nil {
			writePlayerActionFailure(c, "未能同步服务器封禁命令", processErr)
			return
		}
		command, processErr = buildPlayerBanCommand(player, reason)
		if processErr != nil {
			writePlayerActionFailure(c, "未能构造服务器封禁命令", processErr)
			return
		}
		pid = process.GetPID()
		generation = process.Generation()
		dispatch = func() error {
			return dispatchPlayerCommandForIdentity(c.Request.Context(), player, room, process, pid, generation, command)
		}
		message += "，并已同步到运行中的服务器"
	} else {
		message += "，目标玩家当前不在线"
	}

	var actionErr error
	if process != nil {
		desiredBanned := true
		actionErr = executePlayerCommandWithOutbox(
			player,
			room,
			pid,
			generation,
			"ban",
			command,
			reason,
			&desiredBanned,
			dispatch,
			func(tx *sql.Tx) error {
				return persistPlayerBanStateTx(tx, player, true, reason)
			},
		)
	} else {
		actionErr = applyPlayerBanState(player, true, reason, nil)
	}
	if actionErr != nil {
		prefix := "更新封禁状态失败"
		if errors.Is(actionErr, ErrPlayerCommandAppliedStateUncertain) {
			prefix = "封禁命令已发送但本地状态持久化不确定"
		}
		writePlayerActionFailure(c, prefix, actionErr)
		return
	}
	if process != nil && normalizeRoomRuntimeType(player.RoomType) == "tshock" {
		if captureErr := captureTShockBanTicketIdentity(player); captureErr != nil {
			// The command and local ban state are already durable in the outbox;
			// ticket capture is a best-effort identity snapshot for future offline
			// unban operations. A race with TShock's SQLite commit must not turn a
			// successful ban into a false API failure.
			log.Printf("[WARN] 玩家 %d TShock 封禁票据身份捕获失败: %v", player.ID, captureErr)
		}
	}
	c.JSON(http.StatusOK, models.MessageResponse(message))
}

func UnbanPlayer(c *gin.Context) {
	player, room, unlock, err := lockPlayerActionTarget(c.Param("id"), c.Query("roomId"))
	if err != nil {
		writePlayerActionError(c, err)
		return
	}
	defer unlock()
	if err := validatePlayerCommandField("玩家名", player.Name); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}

	var process *utils.Process
	var unbanTickets []int
	var pid int
	var generation uint64
	message := "玩家 " + player.Name + " 已解除封禁标记"
	// A TShock ban immediately kicks the player, so the panel often observes
	// the target as offline by the time an operator clicks Unban.  Runtime
	// dispatch is owned by the room process, not by the player's current
	// presence flag: while the room is running we must resolve and revoke the
	// numeric tickets even for an offline/banned player.  A stopped room has no
	// live cache to synchronize and therefore keeps the local-only path below.
	if strings.EqualFold(strings.TrimSpace(room.Status), "running") {
		var processErr error
		process, processErr = activePlayerRoomProcess(player, room)
		if processErr != nil {
			writePlayerActionFailure(c, "未能同步服务器解封命令", processErr)
			return
		}
		if normalizeRoomRuntimeType(player.RoomType) != "tshock" {
			_, processErr = buildPlayerUnbanCommandForTicket(player, 0)
			if processErr != nil {
				writePlayerActionFailure(c, "未能构造服务器解封命令", processErr)
				return
			}
		}
		// TShock's /ban del grammar accepts a numeric ticket number, not a
		// player name. Resolve all active tickets belonging to this player
		// before enqueueing any command; refusing to guess is safer than
		// sending a syntactically valid command for the wrong ban.
		unbanTickets, processErr = findActiveTShockBanTickets(player)
		if processErr != nil {
			writePlayerActionFailure(c, "未能解析服务器封禁票据", processErr)
			return
		}
		if len(unbanTickets) == 0 {
			writePlayerActionFailure(c, "未能同步服务器解封命令", errPlayerTShockBanTicketsNotFound)
			return
		}
		pid = process.GetPID()
		generation = process.Generation()
		message += fmt.Sprintf("，将同步 %d 条服务器封禁票据", len(unbanTickets))
	}

	var actionErr error
	if process != nil {
		actionErr = executePlayerUnbanTicketsWithOutbox(c, player, room, process, pid, generation, unbanTickets)
	} else {
		actionErr = applyPlayerBanState(player, false, "", nil)
	}
	if actionErr != nil {
		prefix := "更新解封状态失败"
		if errors.Is(actionErr, ErrPlayerCommandAppliedStateUncertain) {
			prefix = "解封命令已发送但本地状态持久化不确定"
		}
		writePlayerActionFailure(c, prefix, actionErr)
		return
	}
	c.JSON(http.StatusOK, models.MessageResponse(message))
}

var (
	errInvalidPlayerID           = fmt.Errorf("无效的玩家ID")
	errInvalidPlayerActionRoomID = fmt.Errorf("无效的房间ID")
	errPlayerNotFound            = fmt.Errorf("玩家不存在")
	errPlayerRoomNotFound        = fmt.Errorf("房间不存在")
	errPlayerRoomUnavailable     = fmt.Errorf("玩家当前不在可操作的房间中")
	errPlayerRoomChanged         = fmt.Errorf("玩家所在房间已变化，请重试")
	errPlayerRoomNotRunning      = fmt.Errorf("目标房间当前未运行")
	errPlayerProcessMissing      = fmt.Errorf("目标房间进程不可用")
	errPlayerProcessMismatch     = fmt.Errorf("目标房间进程身份不匹配")
	// These sentinels make the command-vs-database crash window explicit.  A
	// runtime command cannot be rolled back by SQLite, so callers must surface
	// the state as reconciliation-required instead of reporting a generic
	// successful/failed mutation.
	ErrPlayerCommandNotApplied = errors.New("player runtime command was not applied")
	// ErrPlayerCommandDispatchUncertain means the console transport may have
	// accepted all or part of a command, but its final outcome could not be
	// observed. It is intentionally distinct from ErrPlayerCommandNotApplied:
	// callers must not tell an operator that a command definitely did not run.
	ErrPlayerCommandDispatchUncertain     = errors.New("player runtime command dispatch outcome is uncertain")
	ErrPlayerCommandAppliedStateUncertain = errors.New("player runtime command was applied but local state persistence is uncertain")
	ErrPlayerCommandRuntimeAckUncertain   = errors.New("player runtime command acknowledgement is uncertain")
)

func parseOptionalRoomID(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	roomID, err := strconv.Atoi(raw)
	if err != nil || roomID < 0 {
		return 0, errInvalidPlayerID
	}
	return roomID, nil
}

func queryPlayers(statusFilter string, roomID int) ([]PlayerListItem, error) {
	filters := make([]string, 0, 3)
	args := make([]interface{}, 0, 3)

	// Online means the shared presence predicate (see livePlayerPresenceSQL),
	// so this list, its online flags, the dashboard and the room and stats
	// counts agree. A banned player who is still connected is online too: they
	// occupy a slot in the room count and must stay visible to be kicked.
	switch statusFilter {
	case "", "online":
		if roomID > 0 {
			filters = append(filters, "EXISTS (SELECT 1 FROM player_presence WHERE player_presence.player_id = p.id AND player_presence.room_id = ?)")
			args = append(args, roomID)
		} else {
			filters = append(filters, "online_player.player_id IS NOT NULL")
		}
	case "all":
		filters = append(filters, "COALESCE(p.is_banned, 0) = 0")
	case "banned":
		filters = append(filters, "COALESCE(p.is_banned, 0) = 1")
	case "offline":
		filters = append(filters, "online_player.player_id IS NULL", "COALESCE(p.is_banned, 0) = 0")
	default:
		return nil, fmt.Errorf("无效的玩家状态过滤条件")
	}
	if roomID > 0 && statusFilter != "" && statusFilter != "online" {
		filters = append(filters, "p.room_id = ?")
		args = append(args, roomID)
	}

	// The room a row shows, and the join time of the session there. The
	// players row keeps one room per name, which lags behind a room switch
	// and is shared by same-named players in two rooms, so an online player
	// is shown in the room of their newest live session (playerLiveRoomSQL),
	// and in the online list of one room in that room, where the filter
	// found them online. A player who is not online keeps the last room.
	shownRoomSQL := `COALESCE(` + playerLiveRoomSQL + `, p.room_id, 0)`
	var shownRoomArgs []interface{}
	if (statusFilter == "" || statusFilter == "online") && roomID > 0 {
		shownRoomSQL = `CAST(? AS INTEGER)`
		shownRoomArgs = append(shownRoomArgs, roomID)
	}
	args = append(shownRoomArgs, args...)

	query := `
		WITH ` + playerPresenceCTE + `,
		listed_player AS (
			SELECT p.id AS player_id, ` + shownRoomSQL + ` AS shown_room_id
			FROM players p
		)
		SELECT
			p.id,
			p.name,
			COALESCE(p.ip, ''),
			listed_player.shown_room_id,
			COALESCE(r.name, ''),
			COALESCE(r.server_type, ''),
			COALESCE(ps.login_count, 0),
			COALESCE(ps.total_play_time, 0) + ` + activeSessionPlayTimeSQL + `,
			CASE WHEN online_player.player_id IS NULL THEN 'offline' ELSE 'online' END,
			COALESCE(p.is_banned, 0),
			COALESCE(p.last_seen, p.created_at),
			(
				SELECT shown_session.join_time
				FROM player_sessions shown_session
				JOIN rooms shown_session_room ON shown_session_room.id = shown_session.room_id
				WHERE shown_session.player_id = p.id AND shown_session.leave_time IS NULL
					AND shown_session.room_id = listed_player.shown_room_id
					AND shown_session_room.status IN ` + liveRoomStatusesSQL + `
				ORDER BY julianday(shown_session.join_time) DESC, shown_session.id DESC
				LIMIT 1
			)
		FROM players p
		JOIN listed_player ON listed_player.player_id = p.id
		LEFT JOIN online_player ON online_player.player_id = p.id
		LEFT JOIN rooms r ON r.id = listed_player.shown_room_id
		LEFT JOIN player_stats ps ON p.id = ps.player_id
	`
	if len(filters) > 0 {
		query += " WHERE " + strings.Join(filters, " AND ")
	}
	// Times are compared as instants: last_login_time is written with the
	// server's offset, last_seen/created_at as CURRENT_TIMESTAMP UTC.
	query += `
		ORDER BY
			CASE WHEN online_player.player_id IS NULL THEN 1 ELSE 0 END,
			julianday(COALESCE(ps.last_login_time, p.last_seen, p.created_at)) DESC,
			p.name COLLATE NOCASE ASC
	`

	rows, err := db.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	players := make([]PlayerListItem, 0)
	for rows.Next() {
		var item PlayerListItem
		var isBanned bool
		var lastSeenRaw sql.NullString
		var joinTimeRaw sql.NullString
		if err := rows.Scan(
			&item.ID,
			&item.Name,
			&item.IP,
			&item.RoomID,
			&item.RoomName,
			&item.RoomType,
			&item.LoginCount,
			&item.PlayTime,
			&item.Status,
			&isBanned,
			&lastSeenRaw,
			&joinTimeRaw,
		); err != nil {
			return nil, err
		}

		item.Banned = isBanned
		item.Online = item.Status == "online"
		if parsed, ok := parsePlayerTime(lastSeenRaw.String); ok {
			item.LastSeen = parsed
		}
		if parsed, ok := parsePlayerTime(joinTimeRaw.String); ok {
			item.JoinTime = parsed
		}
		item.RoomTypeText = formatPlayerRoomType(item.RoomType)
		if item.Banned {
			item.BanReason, item.BanTime = getLatestBanInfo(item.Name)
		}
		players = append(players, item)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return players, nil
}

func parsePlayerTime(raw string) (*time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	// SQLite's CURRENT_TIMESTAMP (used by players.last_seen and created_at)
	// stores a UTC timestamp without an offset. Parse that representation as
	// UTC before converting it to the process-local display zone; otherwise a
	// value such as "08:30" is incorrectly labelled as 08:30+08 instead of
	// the actual 16:30+08 instant. Explicitly zoned values retain their zone.
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return &parsed, true
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"} {
		if parsed, err := time.ParseInLocation(layout, raw, time.UTC); err == nil {
			local := parsed.In(time.Local)
			return &local, true
		}
	}
	return nil, false
}

func getLatestBanInfo(playerName string) (string, string) {
	var description sql.NullString
	var createdAt sql.NullTime
	err := db.DB.QueryRow(`
		SELECT description, created_at
		FROM activity_logs
		WHERE type = ? AND player_name = ?
		ORDER BY created_at DESC
		LIMIT 1
	`, models.ActivityTypePlayerBan, playerName).Scan(&description, &createdAt)
	if err != nil {
		return "", ""
	}

	reason := strings.TrimSpace(description.String)
	reason = strings.TrimPrefix(reason, "原因: ")
	banTime := ""
	if createdAt.Valid {
		banTime = createdAt.Time.Format("2006-01-02 15:04:05")
	}
	return reason, banTime
}

func formatPlayerRoomType(roomType string) string {
	switch strings.ToLower(strings.TrimSpace(roomType)) {
	case "vanilla":
		return "原版"
	case "tmodloader", "tmod":
		return "tModLoader"
	case "tshock":
		return "TShock"
	default:
		return roomType
	}
}

func parsePlayerActionID(rawID string) (int, error) {
	id, err := strconv.Atoi(strings.TrimSpace(rawID))
	if err != nil || id <= 0 {
		return 0, errInvalidPlayerID
	}
	return id, nil
}

func getPlayerActionTargetByID(id int) (*playerActionTarget, error) {
	return getPlayerActionTargetInRoom(id, 0)
}

// getPlayerActionTargetInRoom resolves the player id for kick, ban and unban
// from the list row of room requestedRoomID (0: a request without a room).
func getPlayerActionTargetInRoom(id int, requestedRoomID int) (*playerActionTarget, error) {
	target := &playerActionTarget{}
	if db.DB == nil {
		return nil, fmt.Errorf("玩家数据库未初始化")
	}
	// Kick, ban and unban act on the room the player list shows the player in
	// (see queryPlayers and playerActionRoomForSQL): the requested room while
	// the player is online in it, else the room of their newest live session,
	// else the last room of the players row. Status is the shared presence
	// predicate in that room, not players.status, which can lag behind a live
	// session or still say online after the room stopped.
	err := db.DB.QueryRow(`
		SELECT action_player.id, action_player.name, COALESCE(action_player.ip, ''), action_player.action_room_id,
			COALESCE(r.name, ''), COALESCE(r.server_type, ''),
			CASE WHEN `+playerPresentInRoomSQL("action_player.id", "action_player.action_room_id")+`
				THEN 'online' ELSE 'offline' END,
			COALESCE(action_player.is_banned, 0)
		FROM (
			SELECT p.id, p.name, p.ip, p.is_banned, `+playerActionRoomForSQL(requestedRoomID)+` AS action_room_id
			FROM players p
			WHERE p.id = ?
		) action_player
		LEFT JOIN rooms r ON r.id = action_player.action_room_id
	`, id).Scan(&target.ID, &target.Name, &target.IP, &target.RoomID, &target.RoomName, &target.RoomType, &target.Status, &target.IsBanned)
	if err == sql.ErrNoRows {
		return nil, errPlayerNotFound
	}
	if err != nil {
		return nil, err
	}
	return target, nil
}

// lockPlayerActionTarget resolves the player rawID for kick, ban and unban
// and takes the mutation lock of the room the action goes to. rawRoomID is
// the request's roomId, the room of the list row the action was clicked in
// (empty: no room). A player who is no longer in that room is refused with
// errPlayerRoomChanged rather than acted on in another room.
func lockPlayerActionTarget(rawID string, rawRoomID string) (*playerActionTarget, *models.Room, func(), error) {
	id, err := parsePlayerActionID(rawID)
	if err != nil {
		return nil, nil, nil, err
	}
	requestedRoomID, err := parseOptionalRoomID(rawRoomID)
	if err != nil {
		return nil, nil, nil, errInvalidPlayerActionRoomID
	}
	snapshot, err := getPlayerActionTargetInRoom(id, requestedRoomID)
	if err != nil {
		return nil, nil, nil, err
	}
	if snapshot.RoomID <= 0 {
		return nil, nil, nil, errPlayerRoomUnavailable
	}
	if requestedRoomID > 0 && snapshot.RoomID != requestedRoomID {
		return nil, nil, nil, errPlayerRoomChanged
	}

	lockedRoomID := snapshot.RoomID
	unlock, lockErr := acquireRoomMutation(lockedRoomID)
	if lockErr != nil {
		return nil, nil, nil, fmt.Errorf("获取目标房间 mutation lock 失败: %w", lockErr)
	}
	releaseOnError := true
	defer func() {
		if releaseOnError {
			unlock()
		}
	}()

	current, err := getPlayerActionTargetInRoom(id, requestedRoomID)
	if err != nil {
		return nil, nil, nil, err
	}
	if current.RoomID <= 0 {
		return nil, nil, nil, errPlayerRoomUnavailable
	}
	if current.RoomID != lockedRoomID {
		return nil, nil, nil, errPlayerRoomChanged
	}
	if roomStorage == nil {
		return nil, nil, nil, fmt.Errorf("房间存储未初始化")
	}
	room, err := roomStorage.GetByID(lockedRoomID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("读取目标房间失败: %w", err)
	}
	if room == nil {
		return nil, nil, nil, errPlayerRoomNotFound
	}

	current.RoomName = room.Name
	current.RoomType = room.ServerType
	releaseOnError = false
	return current, room, unlock, nil
}

func writePlayerActionError(c *gin.Context, err error) {
	c.JSON(playerActionErrorStatus(err), models.ErrorResponse(err.Error()))
}

func writePlayerActionFailure(c *gin.Context, prefix string, err error) {
	c.JSON(playerActionErrorStatus(err), models.ErrorResponse(prefix+": "+err.Error()))
}

func playerActionErrorStatus(err error) int {
	switch {
	case errors.Is(err, errInvalidPlayerID), errors.Is(err, errInvalidPlayerActionRoomID):
		return http.StatusBadRequest
	case errors.Is(err, errPlayerNotFound), errors.Is(err, errPlayerRoomNotFound):
		return http.StatusNotFound
	case errors.Is(err, errPlayerRoomNotRunning), errors.Is(err, errPlayerProcessMissing):
		return http.StatusBadRequest
	case errors.Is(err, errPlayerRoomUnavailable), errors.Is(err, errPlayerRoomChanged), errors.Is(err, errPlayerProcessMismatch):
		return http.StatusConflict
	case errors.Is(err, errPlayerTShockBanTicketsNotFound):
		return http.StatusConflict
	case errors.Is(err, errPlayerTShockBanTicketsAmbiguous):
		return http.StatusConflict
	case errors.Is(err, errPlayerTShockBanTicketLookup):
		return http.StatusServiceUnavailable
	// OutcomeUnknown can also wrap a timeout/cancellation from the bounded
	// transport write. Check the dispatch uncertainty first so a potentially
	// delivered command is never reported as an ordinary retryable timeout.
	case errors.Is(err, ErrPlayerCommandDispatchUncertain), errors.Is(err, utils.ErrProcessCommandOutcomeUnknown):
		return http.StatusServiceUnavailable
	// The process write succeeded, but the local SQLite mutation or its outbox
	// receipt is not durable. This is a reconciliation state, not a transport
	// timeout, even when the underlying database error happens to wrap one.
	case errors.Is(err, ErrPlayerCommandAppliedStateUncertain):
		return http.StatusServiceUnavailable
	case errors.Is(err, ErrPlayerCommandRuntimeAckUncertain):
		return http.StatusServiceUnavailable
	case errors.Is(err, utils.ErrProcessCommandInvalid):
		return http.StatusBadRequest
	case errors.Is(err, utils.ErrProcessCommandTimeout):
		return http.StatusGatewayTimeout
	case errors.Is(err, utils.ErrProcessCommandCanceled):
		return http.StatusRequestTimeout
	case errors.Is(err, utils.ErrProcessGenerationMismatch), errors.Is(err, utils.ErrProcessNotRunning),
		errors.Is(err, utils.ErrProcessRegistryIdentityChanged), errors.Is(err, utils.ErrProcessCommandTransportClosed):
		return http.StatusConflict
	case errors.Is(err, utils.ErrProcessCommandShortWrite), errors.Is(err, utils.ErrProcessCommandTransportStuck):
		return http.StatusServiceUnavailable
	case errors.Is(err, ErrPlayerCommandNotApplied):
		// A bare not-applied result is a known command-delivery failure without a
		// more specific identity/timeout cause. Keep it distinct from a generic
		// 500 so clients can surface a retry/reconciliation action consistently.
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

func validatePlayerCommandField(label, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s不能为空", label)
	}
	if containsCommandSeparator(value) {
		return fmt.Errorf("%s不能包含换行符或空字符", label)
	}
	// Player names are identity-bearing values. Do not silently trim a value
	// read from SQLite and then send a command for a different name; callers
	// can refresh the player record or repair the stored value explicitly.
	if label == "玩家名" && value != strings.TrimSpace(value) {
		return fmt.Errorf("%s不能包含首尾空白", label)
	}
	return nil
}

func activePlayerRoomProcess(player *playerActionTarget, room *models.Room) (*utils.Process, error) {
	if player == nil || room == nil || player.RoomID <= 0 || player.RoomID != room.ID {
		return nil, errPlayerRoomUnavailable
	}
	if room.Status != "running" {
		return nil, errPlayerRoomNotRunning
	}
	process, exists := utils.GetProcess(player.RoomID)
	if !exists || process == nil || !process.IsRunning() {
		return nil, errPlayerProcessMissing
	}
	// A running room without a persisted generation has no ownership proof.
	// PID-only matching is unsafe because the operating system can recycle a PID
	// while the registry still contains an exited or replaced process object.
	if room.PID <= 0 || room.ProcessGeneration == 0 ||
		process.GetPID() != room.PID || process.Generation() != room.ProcessGeneration {
		return nil, errPlayerProcessMismatch
	}
	return process, nil
}

// validatePersistedPlayerCommandRoomIdentity re-reads the room runtime
// identity immediately before a player command is dispatched.  The in-memory
// Room value is protected by the process-local coordinator, but another panel
// process (or an operator editing SQLite) can still change the row between the
// initial lookup and the command write.  Only the running path needs this
// check; stopped-room fixtures and offline ban/unban mutations deliberately do
// not carry a runtime identity.
func validatePersistedPlayerCommandRoomIdentity(room *models.Room, expectedPID int, expectedGeneration uint64) error {
	if room == nil || room.ID <= 0 || expectedPID <= 0 || expectedGeneration == 0 {
		return errPlayerProcessMismatch
	}
	if !strings.EqualFold(strings.TrimSpace(room.Status), "running") {
		return nil
	}
	if db.DB == nil {
		return fmt.Errorf("%w: 玩家数据库未初始化", errPlayerProcessMismatch)
	}
	var status string
	var persistedPID int64
	var persistedGeneration sql.NullInt64
	if err := db.DB.QueryRow(`
		SELECT COALESCE(status, ''), COALESCE(pid, 0),
		       COALESCE(process_generation, 0)
		FROM rooms WHERE id = ?
	`, room.ID).Scan(&status, &persistedPID, &persistedGeneration); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errPlayerRoomNotFound
		}
		return fmt.Errorf("%w: 读取房间运行身份失败: %v", errPlayerProcessMismatch, err)
	}
	if !strings.EqualFold(strings.TrimSpace(status), "running") {
		return errPlayerRoomNotRunning
	}
	if persistedPID <= 0 || persistedPID > int64(^uint(0)>>1) {
		return fmt.Errorf("%w: 持久化 PID 无效: %d", errPlayerProcessMismatch, persistedPID)
	}
	if !persistedGeneration.Valid || persistedGeneration.Int64 <= 0 ||
		uint64(persistedGeneration.Int64) != expectedGeneration ||
		int(persistedPID) != expectedPID {
		return errPlayerProcessMismatch
	}
	return nil
}

func dispatchPlayerCommand(ctx context.Context, player *playerActionTarget, room *models.Room, process *utils.Process, command string) error {
	if process == nil {
		return errPlayerProcessMismatch
	}
	return dispatchPlayerCommandForIdentity(ctx, player, room, process, process.GetPID(), process.Generation(), command)
}

// dispatchRoomCommandForIdentity is the player-independent transport path for
// room-scoped TShock administrative commands (for example `/ban del 42`).
// It keeps the same PID/generation and persisted-room checks as player
// actions, but does not require a currently connected player row.
func dispatchRoomCommandForIdentity(ctx context.Context, room *models.Room, process *utils.Process, expectedPID int, expectedGeneration uint64, command string) error {
	if room == nil || process == nil || expectedPID <= 0 || expectedGeneration == 0 {
		return errPlayerProcessMismatch
	}
	if err := validatePersistedPlayerCommandRoomIdentity(room, expectedPID, expectedGeneration); err != nil {
		return err
	}
	current, exists := utils.GetProcess(room.ID)
	if !exists || current == nil || current != process || !process.IsRunning() || !process.IsCurrent() ||
		process.GetPID() != expectedPID || process.Generation() != expectedGeneration ||
		room.PID != expectedPID || room.ProcessGeneration != expectedGeneration {
		return errPlayerProcessMismatch
	}
	if strings.TrimSpace(command) == "" || containsCommandSeparator(command) {
		return fmt.Errorf("玩家命令包含无效分隔符")
	}
	if len([]rune(command)) > maxRoomCommandLength {
		return fmt.Errorf("玩家命令长度不能超过 %d 个字符", maxRoomCommandLength)
	}
	if err := process.SendCommandContextForGeneration(ctx, expectedGeneration, command); err != nil {
		return wrapPlayerCommandDispatchError(err)
	}
	return nil
}

// dispatchPlayerCommandForIdentity keeps the command transport bound to the
// same PID/generation snapshot that was durably recorded before dispatch. A
// process object can be reused or replaced between the initial room lookup and
// the actual write; in that case fail closed instead of sending an old intent
// to a new runtime.
func dispatchPlayerCommandForIdentity(ctx context.Context, player *playerActionTarget, room *models.Room, process *utils.Process, expectedPID int, expectedGeneration uint64, command string) error {
	if expectedPID <= 0 || expectedGeneration == 0 {
		return errPlayerProcessMismatch
	}
	if err := validatePersistedPlayerCommandRoomIdentity(room, expectedPID, expectedGeneration); err != nil {
		return err
	}
	_, unbanParseErr := parsePlayerUnbanTicketCommand(command)
	allowOfflineTarget := normalizeRoomRuntimeType(room.ServerType) == "tshock" && unbanParseErr == nil
	if err := validatePersistedPlayerCommandTargetIdentity(player, room, expectedPID, expectedGeneration, allowOfflineTarget); err != nil {
		return err
	}
	current, err := activePlayerRoomProcess(player, room)
	if err != nil {
		return err
	}
	if process == nil || current != process || process.GetPID() != expectedPID ||
		process.GetPID() != room.PID || process.Generation() != expectedGeneration ||
		(room.ProcessGeneration != 0 && expectedGeneration != room.ProcessGeneration) {
		return errPlayerProcessMismatch
	}
	if strings.TrimSpace(command) == "" || containsCommandSeparator(command) {
		return fmt.Errorf("玩家命令包含无效分隔符")
	}
	if len([]rune(command)) > maxRoomCommandLength {
		return fmt.Errorf("玩家命令长度不能超过 %d 个字符", maxRoomCommandLength)
	}
	if err := process.SendCommandContextForGeneration(ctx, expectedGeneration, command); err != nil {
		return wrapPlayerCommandDispatchError(err)
	}
	return nil
}

// validatePersistedPlayerCommandTargetIdentity closes the final database
// window between the handler's target lookup and the process write. The room
// coordinator protects cooperating panel paths, while this query also fails
// closed if a direct SQLite writer (or a second process that has not yet
// acquired its local coordinator) changes the player/room identity.
func validatePersistedPlayerCommandTargetIdentity(player *playerActionTarget, room *models.Room, expectedPID int, expectedGeneration uint64, allowOfflineTarget bool) error {
	if player == nil || room == nil || player.ID <= 0 || room.ID <= 0 || player.RoomID != room.ID || expectedPID <= 0 || expectedGeneration == 0 {
		return errPlayerProcessMismatch
	}
	if db.DB == nil {
		return fmt.Errorf("%w: 玩家数据库未初始化", errPlayerProcessMismatch)
	}
	var (
		persistedPlayerName, persistedPlayerStatus                string
		persistedRoomName, persistedRoomType, persistedRoomStatus string
		persistedRoomID, persistedPID                             int64
		persistedGeneration                                       sql.NullInt64
	)
	// The player's room and status as getPlayerActionTargetInRoom derives them
	// for a request naming the room the command goes to: the player must still
	// be online in it, or it must still be their default action room.
	err := db.DB.QueryRow(`
		SELECT action_player.name,
		       CASE WHEN `+playerPresentInRoomSQL("action_player.id", "action_player.action_room_id")+`
		            THEN 'online' ELSE 'offline' END,
		       COALESCE(r.id, 0), COALESCE(r.name, ''), COALESCE(r.server_type, ''),
		       COALESCE(r.status, ''), COALESCE(r.pid, 0), COALESCE(r.process_generation, 0)
		FROM (
			SELECT p.id, p.name, `+playerActionRoomForSQL(room.ID)+` AS action_room_id
			FROM players p
			WHERE p.id = ?
		) action_player
		LEFT JOIN rooms r ON r.id = action_player.action_room_id
	`, player.ID).Scan(
		&persistedPlayerName, &persistedPlayerStatus,
		&persistedRoomID, &persistedRoomName, &persistedRoomType,
		&persistedRoomStatus, &persistedPID, &persistedGeneration,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errPlayerNotFound
		}
		return fmt.Errorf("%w: 读取玩家目标身份失败: %v", errPlayerProcessMismatch, err)
	}
	if persistedPlayerName != player.Name || persistedRoomID != int64(room.ID) ||
		persistedRoomName != room.Name ||
		(strings.TrimSpace(room.ServerType) != "" && normalizeRoomRuntimeType(persistedRoomType) != normalizeRoomRuntimeType(room.ServerType)) ||
		(!allowOfflineTarget && !strings.EqualFold(strings.TrimSpace(persistedPlayerStatus), "online")) ||
		!strings.EqualFold(strings.TrimSpace(persistedRoomStatus), "running") ||
		persistedPID != int64(expectedPID) || !persistedGeneration.Valid ||
		persistedGeneration.Int64 != int64(expectedGeneration) {
		return errPlayerProcessMismatch
	}
	return nil
}

// wrapPlayerCommandDispatchError preserves the distinction between a command
// that is known not to have been delivered and one whose transport outcome is
// unknown after cancellation, timeout, or a late writer result. The latter is
// a reconciliation case and must retain the underlying process sentinel for
// diagnostics and stable HTTP mapping.
func wrapPlayerCommandDispatchError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrPlayerCommandDispatchUncertain) {
		return err
	}
	if errors.Is(err, utils.ErrProcessCommandOutcomeUnknown) {
		return fmt.Errorf("%w: %w", ErrPlayerCommandDispatchUncertain, err)
	}
	var processErr *utils.ProcessCommandError
	if errors.As(err, &processErr) && processErr != nil && processErr.Written > 0 {
		// Any non-zero write can have reached the runtime, even when a custom
		// writer reports only a timeout/cancellation or an otherwise opaque
		// error. The panel cannot prove non-delivery, so never expose a partial
		// write as a safe-to-retry not-applied result. Invalid commands are the
		// sole exception: they are rejected before a transport write by the
		// process contract and therefore cannot carry delivery evidence.
		if !errors.Is(err, utils.ErrProcessCommandInvalid) {
			return fmt.Errorf("%w: %w", ErrPlayerCommandDispatchUncertain, err)
		}
	}
	if errors.Is(err, ErrPlayerCommandNotApplied) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrPlayerCommandNotApplied, err)
}

func applyPlayerBanState(player *playerActionTarget, banned bool, reason string, dispatch func() error) error {
	if player == nil || db.DB == nil {
		return fmt.Errorf("玩家数据库未初始化")
	}
	// Sending a console command can block on a full pipe. Do that before
	// opening the SQLite write transaction so an unavailable child cannot hold
	// database writers or a DELETE lifecycle operation behind a transaction.
	// The remaining command/commit crash window requires a durable outbox or
	// compensation workflow and is intentionally not misrepresented as atomic.
	commandDispatched := dispatch != nil
	if commandDispatched {
		if err := dispatch(); err != nil {
			return wrapPlayerCommandDispatchError(err)
		}
	}

	tx, err := db.DB.Begin()
	if err != nil {
		if commandDispatched {
			return fmt.Errorf("%w: begin local persistence: %w", ErrPlayerCommandAppliedStateUncertain, err)
		}
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := persistPlayerBanStateTx(tx, player, banned, reason); err != nil {
		if commandDispatched {
			return fmt.Errorf("%w: local player state: %w", ErrPlayerCommandAppliedStateUncertain, err)
		}
		return err
	}

	if err := tx.Commit(); err != nil {
		if commandDispatched {
			return fmt.Errorf("%w: commit local player mutation: %w", ErrPlayerCommandAppliedStateUncertain, err)
		}
		return err
	}
	return nil
}

// persistPlayerBanStateTx applies the durable player mutation and audit row in
// the caller's transaction. It is shared by the plain local path and by the
// outbox finalizer so both paths have identical RowsAffected and logging
// semantics.
func persistPlayerBanStateTx(tx *sql.Tx, player *playerActionTarget, banned bool, reason string) error {
	if tx == nil || player == nil || player.ID <= 0 || player.RoomID <= 0 {
		return fmt.Errorf("无效的玩家封禁状态")
	}
	// The player must still be in the room the action was taken in, derived
	// as getPlayerActionTargetInRoom does for a request naming that room.
	result, err := tx.Exec(`
		UPDATE players SET is_banned = ?, last_seen = CURRENT_TIMESTAMP
		WHERE id = ? AND EXISTS (
			SELECT 1 FROM players p WHERE p.id = players.id AND `+playerActionRoomForSQL(player.RoomID)+` = ?
		)
	`, banned, player.ID, player.RoomID)
	if err != nil {
		return fmt.Errorf("update local player state: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect local player state update: %w", err)
	}
	if rowsAffected != 1 {
		return fmt.Errorf("玩家状态已变化，请重试")
	}

	logType := models.ActivityTypePlayerUnban
	title := fmt.Sprintf("玩家 \"%s\" 已被解封", player.Name)
	description := ""
	color := models.ColorGreen
	if banned {
		logType = models.ActivityTypePlayerBan
		title = fmt.Sprintf("玩家 \"%s\" 已被封禁", player.Name)
		description = fmt.Sprintf("原因: %s", reason)
		color = models.ColorRed
	}
	if _, err := tx.Exec(`
		INSERT INTO activity_logs (type, title, description, room_id, player_name, color)
		VALUES (?, ?, ?, ?, ?, ?)
	`, logType, title, description, player.RoomID, player.Name, color); err != nil {
		return fmt.Errorf("insert activity log: %w", err)
	}
	return nil
}

func insertPlayerKickActivityTx(tx *sql.Tx, player *playerActionTarget) error {
	if tx == nil || player == nil || player.RoomID <= 0 || strings.TrimSpace(player.Name) == "" {
		return fmt.Errorf("无效的玩家踢出活动")
	}
	_, err := tx.Exec(`
		INSERT INTO activity_logs (type, title, description, room_id, player_name, color)
		VALUES (?, ?, ?, ?, ?, ?)
	`, models.ActivityTypePlayerKick,
		fmt.Sprintf("玩家 \"%s\" 已被踢出", player.Name),
		fmt.Sprintf("房间: %s, 原因: %s", player.RoomName, "面板操作"),
		player.RoomID, player.Name, models.ColorOrange)
	if err != nil {
		return fmt.Errorf("insert activity log: %w", err)
	}
	return nil
}

func normalizeRoomRuntimeType(roomType string) string {
	switch strings.ToLower(strings.TrimSpace(roomType)) {
	case "tshock":
		return "tshock"
	case "tmodloader", "tmod":
		return "tmodloader"
	default:
		return "vanilla"
	}
}

// formatPlayerConsoleArgument keeps the existing wire format for ordinary
// names while quoting names that contain whitespace or parser metacharacters.
// The process transport is not a shell, but the game runtime still tokenizes
// console input; escaping here prevents a quote or backslash in a player name
// from changing the argument boundary.
func formatPlayerConsoleArgument(value string) string {
	if value == "" {
		return `""`
	}
	needsQuoting := false
	for _, r := range value {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune("_-.", r)) {
			needsQuoting = true
			break
		}
	}
	if !needsQuoting {
		return value
	}
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return `"` + value + `"`
}

func buildPlayerBanCommand(player *playerActionTarget, reason string) (string, error) {
	if player == nil {
		return "", errPlayerCommandOutboxInvalid
	}
	if err := validatePlayerCommandField("玩家名", player.Name); err != nil {
		return "", err
	}
	if containsCommandSeparator(reason) {
		return "", fmt.Errorf("封禁原因不能包含换行符或空字符")
	}
	name := formatPlayerConsoleArgument(player.Name)
	command := "ban " + name
	if normalizeRoomRuntimeType(player.RoomType) == "tshock" {
		command = "/ban add " + name
		if trimmedReason := strings.TrimSpace(reason); trimmedReason != "" {
			command += " " + formatPlayerConsoleArgument(trimmedReason)
		}
	}
	if len([]rune(command)) > maxRoomCommandLength {
		return "", fmt.Errorf("玩家命令长度不能超过 %d 个字符", maxRoomCommandLength)
	}
	return command, nil
}

// buildPlayerKickCommand is shared by the live action and explicit retry
// paths.  Keeping validation and the length guard in one place prevents a
// malformed/oversized name from bypassing the player-command contract through
// the kick endpoint while ban/unban already use dedicated builders.
func buildPlayerKickCommand(player *playerActionTarget) (string, error) {
	if player == nil {
		return "", errPlayerCommandOutboxInvalid
	}
	if err := validatePlayerCommandField("玩家名", player.Name); err != nil {
		return "", err
	}
	command := "kick " + formatPlayerConsoleArgument(player.Name)
	if len([]rune(command)) > maxRoomCommandLength {
		return "", fmt.Errorf("玩家命令长度不能超过 %d 个字符", maxRoomCommandLength)
	}
	return command, nil
}

func buildPlayerUnbanCommandForTicket(player *playerActionTarget, ticketNumber int) (string, error) {
	if player == nil {
		return "", errPlayerCommandOutboxInvalid
	}
	if err := validatePlayerCommandField("玩家名", player.Name); err != nil {
		return "", err
	}
	if normalizeRoomRuntimeType(player.RoomType) != "tshock" {
		return "", fmt.Errorf("%s 当前不支持通过控制台命令在线解封，请改为手动处理 banlist", formatPlayerRoomType(player.RoomType))
	}
	return buildPlayerUnbanTicketCommand(ticketNumber)
}

func dispatchBanCommand(ctx context.Context, player *playerActionTarget, room *models.Room, process *utils.Process, reason string) error {
	command, err := buildPlayerBanCommand(player, reason)
	if err != nil {
		return err
	}
	return dispatchPlayerCommand(ctx, player, room, process, command)
}

// executePlayerUnbanTicketsWithOutbox keeps one durable outbox row per TShock
// ticket. The finalizer counts unresolved durable mappings in the same panel
// transaction, so only the last proven ticket commits is_banned=false and the
// activity row. If an earlier write fails, the player remains marked banned
// and completed sibling rows remain auditable for reconciliation/retry.
func executePlayerUnbanTicketsWithOutbox(c *gin.Context, player *playerActionTarget, room *models.Room, process *utils.Process, pid int, generation uint64, tickets []int) error {
	if c == nil || player == nil || room == nil || process == nil || len(tickets) == 0 {
		return errPlayerCommandOutboxInvalid
	}
	desiredBanned := false
	for _, ticketNumber := range tickets {
		command, err := buildPlayerUnbanCommandForTicket(player, ticketNumber)
		if err != nil {
			return err
		}
		dispatch := func() error {
			return dispatchPlayerCommandForIdentity(c.Request.Context(), player, room, process, pid, generation, command)
		}
		var resolutionEvidence *tshockUnbanResolutionEvidence
		finalize := func(tx *sql.Tx) error {
			if resolutionEvidence == nil {
				return fmt.Errorf("TShock 解封 finalizer 缺少 runtime ACK 证据")
			}
			_, err := finalizeTShockUnbanEvidenceTx(tx, player, resolutionEvidence)
			return err
		}
		beforeFinalize := func() error {
			evidence, err := confirmTShockBanTicketResolved(c.Request.Context(), player, ticketNumber)
			if err == nil {
				resolutionEvidence = evidence
			}
			return err
		}
		if err := executePlayerCommandWithOutbox(
			player,
			room,
			pid,
			generation,
			"unban",
			command,
			"",
			&desiredBanned,
			dispatch,
			finalize,
			beforeFinalize,
		); err != nil {
			return err
		}
	}
	return nil
}
