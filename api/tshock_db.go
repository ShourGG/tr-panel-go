package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"terraria-panel/config"
	"terraria-panel/services"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/glebarez/go-sqlite"
	"golang.org/x/crypto/bcrypt"
)

var tshockUniqueUsernameErrorPattern = regexp.MustCompile(`Username.*not unique|UNIQUE constraint failed: Users\.Username`)

const (
	sqliteBusyPrimaryCode        = 5
	tshockTicksOffset      int64 = 621355968000000000
	tshockTicksPerSecond   int64 = 10_000_000
	tshockTicksPerMinute   int64 = 60 * tshockTicksPerSecond
	maxTShockDateTimeTicks int64 = 3155378975999999999
	// Zero is the permanent-ban sentinel. Finite values are capped at the
	// largest whole-minute duration that cannot overflow Go's Duration type.
	maxTShockBanDurationMinutes int64 = (1<<63 - 1) / int64(time.Minute)
)

type sqliteCodeError interface {
	Code() int
}

func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	var codeError sqliteCodeError
	return errors.As(err, &codeError) && codeError.Code()&0xff == sqliteBusyPrimaryCode
}

func isTShockSQLiteBusy(err error) bool {
	return isSQLiteBusy(err)
}

func respondTShockSQLiteBusy(c *gin.Context, err error) bool {
	if !isTShockSQLiteBusy(err) {
		return false
	}
	c.Header("Retry-After", "1")
	c.JSON(http.StatusServiceUnavailable, gin.H{
		"success":   false,
		"code":      "TSHOCK_DB_BUSY",
		"message":   "TShock 数据库正在处理其他写入，请稍后重试。",
		"retryable": true,
	})
	return true
}

func timeToTShockTicks(value time.Time) int64 {
	return value.Unix()*tshockTicksPerSecond + int64(value.Nanosecond()/100) + tshockTicksOffset
}

func currentTShockTicks() int64 {
	return timeToTShockTicks(time.Now())
}

func tshockBanExpirationTicks(now time.Time, durationMinutes int64) (int64, error) {
	if durationMinutes < 0 || durationMinutes > maxTShockBanDurationMinutes {
		return 0, fmt.Errorf("封禁时长必须在 0 到 %d 分钟之间，0 表示永久封禁", maxTShockBanDurationMinutes)
	}
	if durationMinutes == 0 {
		return timeToTShockTicks(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)), nil
	}

	nowTicks := timeToTShockTicks(now)
	durationTicks := durationMinutes * tshockTicksPerMinute
	if nowTicks > maxTShockDateTimeTicks-durationTicks {
		return 0, fmt.Errorf("封禁结束时间超出 TShock 支持范围")
	}
	return nowTicks + durationTicks, nil
}

func requestedTShockRoomID(c *gin.Context) (int, error) {
	raw := strings.TrimSpace(c.Query("roomId"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	roomID, err := strconv.Atoi(raw)
	if err != nil || roomID <= 0 {
		return 0, fmt.Errorf("无效的 roomId")
	}
	if roomStorage == nil {
		return 0, fmt.Errorf("房间存储尚未初始化")
	}
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		return 0, fmt.Errorf("读取房间失败: %w", err)
	}
	if room == nil {
		return 0, fmt.Errorf("房间不存在")
	}
	if room.ServerType != "tshock" {
		return 0, fmt.Errorf("房间不是 TShock 类型")
	}
	return roomID, nil
}

func tshockDBScope(roomID int) string {
	if roomID > 0 {
		return "room"
	}
	return "plugin-server"
}

const maxTShockPageSize = 500

// parseTShockPagination keeps all database list endpoints from accepting
// negative LIMIT/OFFSET values or overflowing the offset calculation.  A
// bounded page size also prevents a malformed browser request from forcing a
// full-table read on a large TShock database.
func parseTShockPagination(c *gin.Context, defaultPageSize int) (page, pageSize, offset int, err error) {
	page = 1
	pageSize = defaultPageSize
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		page, err = strconv.Atoi(raw)
		if err != nil || page < 1 {
			return 0, 0, 0, fmt.Errorf("page 必须是大于 0 的整数")
		}
	}
	if raw := strings.TrimSpace(c.Query("pageSize")); raw != "" {
		pageSize, err = strconv.Atoi(raw)
		if err != nil || pageSize < 1 {
			return 0, 0, 0, fmt.Errorf("pageSize 必须是大于 0 的整数")
		}
	}
	if pageSize > maxTShockPageSize {
		return 0, 0, 0, fmt.Errorf("pageSize 不能超过 %d", maxTShockPageSize)
	}
	// Avoid an integer wrap on 32-bit builds as well as on 64-bit builds.
	maxInt := int(^uint(0) >> 1)
	if page > 1 && page-1 > maxInt/pageSize {
		return 0, 0, 0, fmt.Errorf("分页偏移量超出范围")
	}
	offset = (page - 1) * pageSize
	return page, pageSize, offset, nil
}

func respondTShockPaginationError(c *gin.Context, err error) {
	c.JSON(http.StatusBadRequest, gin.H{
		"success": false,
		"code":    "TSHOCK_INVALID_PAGINATION",
		"message": err.Error(),
	})
}

func databaseValueString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []byte:
		return string(typed)
	case time.Time:
		return typed.Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(typed)
	}
}

func databaseValueInt64(value any) (int64, bool, error) {
	switch typed := value.(type) {
	case nil:
		return 0, false, nil
	case int:
		return int64(typed), true, nil
	case int8:
		return int64(typed), true, nil
	case int16:
		return int64(typed), true, nil
	case int32:
		return int64(typed), true, nil
	case int64:
		return typed, true, nil
	case uint:
		return int64(typed), true, nil
	case uint8:
		return int64(typed), true, nil
	case uint16:
		return int64(typed), true, nil
	case uint32:
		return int64(typed), true, nil
	case uint64:
		if typed > uint64(^uint64(0)>>1) {
			return 0, false, fmt.Errorf("整数值超出范围")
		}
		return int64(typed), true, nil
	case []byte:
		return databaseValueInt64(string(typed))
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0, false, err
		}
		return parsed, true, nil
	default:
		return 0, false, fmt.Errorf("不支持的整数类型 %T", value)
	}
}

func getTShockDBPath() string {
	storageType, dbPath, _, _ := getTShockStorageInfo()
	if storageType == "sqlite" && dbPath != "" {
		return dbPath
	}
	return filepath.Join(services.GetGlobalTShockDir(), "tshock.sqlite")
}
func fileExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

type TShockUser struct {
	ID           int    `json:"id"`
	Username     string `json:"username"`
	Password     string `json:"-"`
	UUID         string `json:"uuid"`
	Usergroup    string `json:"usergroup"`
	Registered   string `json:"registered"`
	LastAccessed string `json:"lastAccessed"`
	KnownIPs     string `json:"knownIPs"`
}
type TShockBan struct {
	TicketNumber  int    `json:"ticketNumber"`
	Identifier    string `json:"identifier"`
	Reason        string `json:"reason"`
	BanningUser   string `json:"banningUser"`
	Date          int64  `json:"date"`
	Expiration    int64  `json:"expiration"`
	DateStr       string `json:"dateStr"`
	ExpirationStr string `json:"expirationStr"`
	IsActive      bool   `json:"isActive"`
	BanType       string `json:"banType"`
}
type TShockRegion struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// TShock 6 stores WorldID as text (usually a world GUID), while older
	// schemas used an integer. Keep both representations when serializing.
	WorldID any    `json:"worldId"`
	Z       int    `json:"z"`
	Owner   string `json:"owner"`
	Groups  string `json:"groups"`
	Users   string `json:"users"`
	Locked  int    `json:"locked"`
}
type TShockWarp struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	// Older TShock databases expose a numeric world id; TShock 6 uses text.
	WorldID any `json:"worldId"`
}
type TShockLog struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	IP       string `json:"ip"`
	Command  string `json:"command"`
	Date     string `json:"date"`
}

func GetTShockUsers(c *gin.Context) {
	db, status, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	page, pageSize, offset, paginationErr := parseTShockPagination(c, 20)
	if paginationErr != nil {
		respondTShockPaginationError(c, paginationErr)
		return
	}
	search := c.Query("search")
	group := c.Query("group")
	query := "SELECT ID, COALESCE(Username, ''), COALESCE(Password, ''), COALESCE(UUID, ''), COALESCE(Usergroup, ''), COALESCE(Registered, ''), COALESCE(LastAccessed, ''), COALESCE(KnownIPs, '') FROM Users WHERE 1=1"
	countQuery := "SELECT COUNT(*) FROM Users WHERE 1=1"
	args := []interface{}{}
	if search != "" {
		query += " AND (Username LIKE ? OR UUID LIKE ?)"
		countQuery += " AND (Username LIKE ? OR UUID LIKE ?)"
		searchPattern := "%" + search + "%"
		args = append(args, searchPattern, searchPattern)
	}
	if group != "" {
		query += " AND Usergroup = ?"
		countQuery += " AND Usergroup = ?"
		args = append(args, group)
	}
	var total int
	countArgs := args
	err := db.QueryRow(countQuery, countArgs...).Scan(&total)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "查询失败: " + err.Error()})
		return
	}
	query += " ORDER BY ID DESC LIMIT ? OFFSET ?"
	args = append(args, pageSize, offset)
	rows, err := db.Query(query, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "查询失败: " + err.Error()})
		return
	}
	defer rows.Close()
	users, err := scanTShockUsers(rows)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "读取用户失败: " + err.Error()})
		return
	}
	roomID := status.RoomID
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"users":    users,
			"total":    total,
			"page":     page,
			"pageSize": pageSize,
			"roomId":   roomID,
			"scope":    tshockDBScope(roomID),
		},
	})
}

func scanTShockUsers(rows *sql.Rows) ([]TShockUser, error) {
	users := []TShockUser{}
	for rows.Next() {
		var user TShockUser
		if err := rows.Scan(&user.ID, &user.Username, &user.Password, &user.UUID,
			&user.Usergroup, &user.Registered, &user.LastAccessed, &user.KnownIPs); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return users, nil
}

// tshockTableColumns returns the actual column names from a TShock table.
// TShock 6 renamed several Regions/Warps columns while older installations
// still use the legacy names, so those endpoints must select by schema rather
// than assuming one version's layout.
func tshockTableColumns(db *sql.DB, table string) (map[string]struct{}, error) {
	var pragma string
	switch table {
	case "Regions", "Warps", "Logs":
		pragma = "PRAGMA table_info(" + table + ")"
	default:
		return nil, fmt.Errorf("unsupported TShock table %q", table)
	}
	rows, err := db.Query(pragma)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := make(map[string]struct{})
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, primaryKey int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return nil, err
		}
		columns[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return columns, nil
}

func hasTShockColumns(columns map[string]struct{}, names ...string) bool {
	for _, name := range names {
		if _, ok := columns[strings.ToLower(name)]; !ok {
			return false
		}
	}
	return true
}

func tshockRegionsQuery(db *sql.DB) (string, error) {
	columns, err := tshockTableColumns(db, "Regions")
	if err != nil {
		return "", err
	}
	// TShock 6: Id, X1, Y1, width, height, RegionName, WorldID,
	// UserIds, Protected, Groups, Owner, Z.
	if hasTShockColumns(columns, "id", "x1", "y1", "width", "height", "regionname", "worldid", "userids", "protected", "groups", "owner", "z") {
		return "SELECT COALESCE(Id, 0) AS ID, COALESCE(RegionName, '') AS Name, COALESCE(X1, 0) AS X, COALESCE(Y1, 0) AS Y, COALESCE(width, 0) AS Width, COALESCE(height, 0) AS Height, COALESCE(WorldID, '') AS WorldID, COALESCE(Z, 0) AS Z, COALESCE(Owner, '') AS Owner, COALESCE(Groups, '') AS Groups, COALESCE(UserIds, '') AS Users, COALESCE(Protected, 0) AS Locked FROM Regions ORDER BY Id DESC", nil
	}
	// TShock 5 and fixture databases use the older names.
	if hasTShockColumns(columns, "id", "name", "x", "y", "width", "height", "z", "owner", "groups", "users", "locked") {
		return "SELECT COALESCE(ID, 0), COALESCE(Name, ''), COALESCE(X, 0), COALESCE(Y, 0), COALESCE(Width, 0), COALESCE(Height, 0), '' AS WorldID, COALESCE(Z, 0), COALESCE(Owner, ''), COALESCE(Groups, ''), COALESCE(Users, ''), COALESCE(Locked, 0) FROM Regions ORDER BY ID DESC", nil
	}
	return "", fmt.Errorf("unsupported TShock Regions schema")
}

func tshockWarpsQuery(db *sql.DB) (string, error) {
	columns, err := tshockTableColumns(db, "Warps")
	if err != nil {
		return "", err
	}
	// TShock 6 renamed Name to WarpName and added Private.
	if hasTShockColumns(columns, "id", "warpname", "x", "y", "worldid") {
		// Keep the result shape identical to the legacy query. The sqlite
		// driver scans by column position, so the alias is part of the
		// compatibility contract rather than cosmetic SQL.
		return "SELECT COALESCE(Id, 0) AS ID, COALESCE(WarpName, '') AS Name, COALESCE(X, 0), COALESCE(Y, 0), COALESCE(WorldID, '') FROM Warps ORDER BY WarpName", nil
	}
	if hasTShockColumns(columns, "id", "name", "x", "y", "worldid") {
		return "SELECT COALESCE(ID, 0), COALESCE(Name, ''), COALESCE(X, 0), COALESCE(Y, 0), COALESCE(WorldID, '') FROM Warps ORDER BY Name", nil
	}
	return "", fmt.Errorf("unsupported TShock Warps schema")
}

type tshockNullableRegion struct {
	id, x, y, width, height, z sql.NullInt64
	name, owner, groups, users sql.NullString
	worldID                    any
	locked                     sql.NullInt64
}

func scanTShockRegions(rows *sql.Rows) ([]TShockRegion, error) {
	regions := []TShockRegion{}
	for rows.Next() {
		var raw tshockNullableRegion
		if err := rows.Scan(&raw.id, &raw.name, &raw.x, &raw.y, &raw.width, &raw.height, &raw.worldID, &raw.z, &raw.owner, &raw.groups, &raw.users, &raw.locked); err != nil {
			return nil, err
		}
		regions = append(regions, TShockRegion{
			ID: int(raw.id.Int64), Name: raw.name.String, X: int(raw.x.Int64), Y: int(raw.y.Int64),
			Width: int(raw.width.Int64), Height: int(raw.height.Int64), WorldID: normalizeTShockWorldID(raw.worldID), Z: int(raw.z.Int64),
			Owner: raw.owner.String, Groups: raw.groups.String,
			Users: raw.users.String, Locked: int(raw.locked.Int64),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return regions, nil
}

type tshockNullableWarp struct {
	id, x, y sql.NullInt64
	name     sql.NullString
	worldID  any
}

func scanTShockWarps(rows *sql.Rows) ([]TShockWarp, error) {
	warps := []TShockWarp{}
	for rows.Next() {
		var raw tshockNullableWarp
		if err := rows.Scan(&raw.id, &raw.name, &raw.x, &raw.y, &raw.worldID); err != nil {
			return nil, err
		}
		warps = append(warps, TShockWarp{ID: int(raw.id.Int64), Name: raw.name.String, X: int(raw.x.Int64), Y: int(raw.y.Int64), WorldID: normalizeTShockWorldID(raw.worldID)})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return warps, nil
}

func normalizeTShockWorldID(value any) any {
	switch typed := value.(type) {
	case nil:
		return ""
	case int:
		return typed
	case int8:
		return int(typed)
	case int16:
		return int(typed)
	case int32:
		return int(typed)
	case int64:
		return int(typed)
	case uint:
		return int(typed)
	case uint8:
		return int(typed)
	case uint16:
		return int(typed)
	case uint32:
		return int(typed)
	case uint64:
		return int(typed)
	case []byte:
		return string(typed)
	default:
		return typed
	}
}

func GetTShockBans(c *gin.Context) {
	db, status, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	roomID := status.RoomID
	page, pageSize, offset, paginationErr := parseTShockPagination(c, 20)
	if paginationErr != nil {
		respondTShockPaginationError(c, paginationErr)
		return
	}
	if !sqliteTableExists(db, "PlayerBans") {
		c.JSON(http.StatusOK, gin.H{
			"success":       true,
			"data":          gin.H{"bans": []TShockBan{}, "total": 0, "page": page, "pageSize": pageSize, "roomId": roomID, "scope": tshockDBScope(roomID)},
			"message":       "当前 TShock 数据库没有 PlayerBans 表，封禁接口返回空状态。",
			"missingTables": []string{"PlayerBans"},
		})
		return
	}
	activeOnly := c.DefaultQuery("activeOnly", "false") == "true"
	banType := c.Query("banType")
	query := "SELECT TicketNumber, Identifier, Reason, BanningUser, Date, Expiration FROM PlayerBans WHERE 1=1"
	countQuery := "SELECT COUNT(*) FROM PlayerBans WHERE 1=1"
	args := []interface{}{}
	if activeOnly {
		now := currentTShockTicks()
		query += " AND Expiration > ?"
		countQuery += " AND Expiration > ?"
		args = append(args, now)
	}
	if banType != "" {
		query += " AND Identifier LIKE ?"
		countQuery += " AND Identifier LIKE ?"
		args = append(args, banType+":%")
	}
	var total int
	countArgs := args
	err := db.QueryRow(countQuery, countArgs...).Scan(&total)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_NOT_READY", "error": "查询失败: " + err.Error()})
		return
	}
	query += " ORDER BY Date DESC LIMIT ? OFFSET ?"
	args = append(args, pageSize, offset)
	rows, err := db.Query(query, args...)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_NOT_READY", "error": "查询失败: " + err.Error()})
		return
	}
	defer rows.Close()
	bans := []TShockBan{}
	for rows.Next() {
		var (
			ticketNumber, date, expiration  any
			identifier, reason, banningUser any
		)
		err := rows.Scan(&ticketNumber, &identifier, &reason,
			&banningUser, &date, &expiration)
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_SCAN_FAILED", "message": "PlayerBans 表读取失败。", "error": err.Error(), "data": gin.H{"roomId": roomID, "scope": tshockDBScope(roomID)}})
			return
		}
		ticketValue, _, ticketErr := databaseValueInt64(ticketNumber)
		dateValue, dateValid, dateErr := databaseValueInt64(date)
		expirationValue, expirationValid, expirationErr := databaseValueInt64(expiration)
		if ticketErr != nil || dateErr != nil || expirationErr != nil {
			err := ticketErr
			if err == nil {
				err = dateErr
			}
			if err == nil {
				err = expirationErr
			}
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_SCAN_FAILED", "message": "PlayerBans 表整数列读取失败。", "error": err.Error(), "data": gin.H{"roomId": roomID, "scope": tshockDBScope(roomID)}})
			return
		}
		ban := TShockBan{
			TicketNumber: int(ticketValue),
			Identifier:   databaseValueString(identifier),
			Reason:       databaseValueString(reason),
			BanningUser:  databaseValueString(banningUser),
			Date:         dateValue,
			Expiration:   expirationValue,
		}
		if dateValid {
			ban.DateStr = ticksToTime(ban.Date).Format("2006-01-02 15:04:05")
		}
		expirationTime := ticksToTime(ban.Expiration)
		if !expirationValid || ban.Expiration == 0 || expirationTime.Year() > 9000 {
			ban.ExpirationStr = "永久"
		} else {
			ban.ExpirationStr = expirationTime.Format("2006-01-02 15:04:05")
		}
		ban.IsActive = expirationValid && expirationTime.After(time.Now())
		identifierLower := strings.ToLower(ban.Identifier)
		switch {
		case strings.HasPrefix(identifierLower, "ip:"):
			ban.BanType = "ip"
		case strings.HasPrefix(identifierLower, "uuid:"):
			ban.BanType = "uuid"
		case strings.HasPrefix(identifierLower, "name:"):
			ban.BanType = "name"
		case strings.HasPrefix(identifierLower, "acc:"):
			ban.BanType = "acc"
		}
		bans = append(bans, ban)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_SCAN_FAILED", "message": "PlayerBans 表读取失败。", "error": err.Error(), "data": gin.H{"roomId": roomID, "scope": tshockDBScope(roomID)}})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"bans":     bans,
			"total":    total,
			"page":     page,
			"pageSize": pageSize,
			"roomId":   roomID,
			"scope":    tshockDBScope(roomID),
		},
	})
}
func GetTShockRegions(c *gin.Context) {
	db, _, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	roomID, _ := requestedTShockRoomID(c)
	if !sqliteTableExists(db, "Regions") {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    gin.H{"regions": []TShockRegion{}, "total": 0, "roomId": roomID, "scope": tshockDBScope(roomID)},
			"message": "Regions表不存在",
		})
		return
	}
	query, err := tshockRegionsQuery(db)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_SCHEMA_UNSUPPORTED", "message": "Regions表结构不兼容", "error": err.Error()})
		return
	}
	rows, err := db.Query(query)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "Regions查询失败", "error": err.Error()})
		return
	}
	defer rows.Close()
	regions, err := scanTShockRegions(rows)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_SCAN_FAILED", "message": "Regions读取失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"regions": regions,
			"total":   len(regions),
			"roomId":  roomID,
			"scope":   tshockDBScope(roomID),
		},
	})
}
func GetTShockWarps(c *gin.Context) {
	db, _, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	roomID, _ := requestedTShockRoomID(c)
	if !sqliteTableExists(db, "Warps") {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    gin.H{"warps": []TShockWarp{}, "total": 0, "roomId": roomID, "scope": tshockDBScope(roomID)},
			"message": "Warps表不存在",
		})
		return
	}
	query, err := tshockWarpsQuery(db)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_SCHEMA_UNSUPPORTED", "message": "Warps表结构不兼容", "error": err.Error()})
		return
	}
	rows, err := db.Query(query)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "Warps查询失败", "error": err.Error()})
		return
	}
	defer rows.Close()
	warps, err := scanTShockWarps(rows)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_SCAN_FAILED", "message": "Warps读取失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"warps":  warps,
			"total":  len(warps),
			"roomId": roomID,
			"scope":  tshockDBScope(roomID),
		},
	})
}
func GetTShockLogs(c *gin.Context) {
	db, status, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	roomID := status.RoomID
	page, pageSize, offset, paginationErr := parseTShockPagination(c, 50)
	if paginationErr != nil {
		respondTShockPaginationError(c, paginationErr)
		return
	}
	username := c.Query("username")
	baseData := gin.H{
		"logs":     []TShockLog{},
		"total":    0,
		"page":     page,
		"pageSize": pageSize,
		"roomId":   roomID,
		"scope":    tshockDBScope(roomID),
	}
	if !sqliteTableExists(db, "Logs") {
		c.JSON(http.StatusOK, gin.H{
			"success":       true,
			"data":          baseData,
			"message":       "当前 TShock 数据库没有 Logs 表，日志接口返回空状态。",
			"missingTables": []string{"Logs"},
		})
		return
	}
	columns, err := tshockTableColumns(db, "Logs")
	if err != nil || !hasTShockColumns(columns, "id", "username", "ip", "command", "date") {
		if err == nil {
			err = fmt.Errorf("unsupported TShock Logs schema")
		}
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_SCHEMA_UNSUPPORTED",
			"message": "Logs 表结构不兼容。",
			"error":   err.Error(),
			"data": gin.H{
				"bootstrap": status,
				"roomId":    roomID,
				"scope":     tshockDBScope(roomID),
			},
		})
		return
	}
	query := "SELECT ID, Username, IP, Command, Date FROM Logs WHERE 1=1"
	countQuery := "SELECT COUNT(*) FROM Logs WHERE 1=1"
	args := []interface{}{}
	if username != "" {
		query += " AND Username LIKE ?"
		countQuery += " AND Username LIKE ?"
		args = append(args, "%"+username+"%")
	}
	var total int
	countArgs := args
	err = db.QueryRow(countQuery, countArgs...).Scan(&total)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_QUERY_FAILED",
			"message": "Logs 表查询失败。",
			"error":   err.Error(),
			"data":    gin.H{"bootstrap": status, "roomId": roomID, "scope": tshockDBScope(roomID)},
		})
		return
	}
	query += " ORDER BY ID DESC LIMIT ? OFFSET ?"
	args = append(args, pageSize, offset)
	rows, err := db.Query(query, args...)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_QUERY_FAILED",
			"message": "Logs 表查询失败。",
			"error":   err.Error(),
			"data":    gin.H{"bootstrap": status, "roomId": roomID, "scope": tshockDBScope(roomID)},
		})
		return
	}
	defer rows.Close()
	logs := []TShockLog{}
	for rows.Next() {
		var (
			id                               any
			usernameValue, ip, command, date any
		)
		err := rows.Scan(&id, &usernameValue, &ip, &command, &date)
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{
				"success": false,
				"code":    "TSHOCK_DB_SCAN_FAILED",
				"message": "Logs 表读取失败。",
				"error":   err.Error(),
				"data":    gin.H{"bootstrap": status, "roomId": roomID, "scope": tshockDBScope(roomID)},
			})
			return
		}
		idValue, _, idErr := databaseValueInt64(id)
		if idErr != nil {
			c.JSON(http.StatusConflict, gin.H{
				"success": false,
				"code":    "TSHOCK_DB_SCAN_FAILED",
				"message": "Logs 表 ID 列读取失败。",
				"error":   idErr.Error(),
				"data":    gin.H{"bootstrap": status, "roomId": roomID, "scope": tshockDBScope(roomID)},
			})
			return
		}
		logs = append(logs, TShockLog{ID: int(idValue), Username: databaseValueString(usernameValue), IP: databaseValueString(ip), Command: databaseValueString(command), Date: databaseValueString(date)})
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_SCAN_FAILED",
			"message": "Logs 表读取失败。",
			"error":   err.Error(),
			"data":    gin.H{"bootstrap": status, "roomId": roomID, "scope": tshockDBScope(roomID)},
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"logs":     logs,
			"total":    total,
			"page":     page,
			"pageSize": pageSize,
			"roomId":   roomID,
			"scope":    tshockDBScope(roomID),
		},
	})
}
func lockTShockWriteRoomLifecycle(c *gin.Context) (func(), bool) {
	rawRoomID := strings.TrimSpace(c.Query("roomId"))
	if rawRoomID == "" || rawRoomID == "0" {
		return func() {}, true
	}

	roomID, err := strconv.Atoi(rawRoomID)
	if err != nil || roomID <= 0 {
		respondTShockDBStateError(c, http.StatusBadRequest, "TSHOCK_ROOM_ID_INVALID", "无效的 roomId", getTShockBootstrapStatus())
		return nil, false
	}

	return lockRoomMutation(roomID), true
}

func UpdateTShockUser(c *gin.Context) {
	unlock, ok := lockTShockWriteRoomLifecycle(c)
	if !ok {
		return
	}
	defer unlock()
	db, _, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	var req struct {
		ID        int    `json:"id"`
		UUID      string `json:"uuid"`
		Usergroup string `json:"usergroup"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}
	_, err := db.Exec("UPDATE Users SET UUID = ?, Usergroup = ? WHERE ID = ?",
		req.UUID, req.Usergroup, req.ID)
	if err != nil {
		if respondTShockSQLiteBusy(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "更新成功",
	})
}

func getTShockPasswordPolicy() (minLength int, workFactor int) {
	return getTShockPasswordPolicyFromConfig(filepath.Join(config.ServersDir, "tshock", "config.json"))
}

func getTShockPasswordPolicyFromConfig(configPath string) (minLength int, workFactor int) {
	minLength = 4
	workFactor = 7

	if !fileExists(configPath) {
		return minLength, workFactor
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return minLength, workFactor
	}

	var snapshot struct {
		Settings struct {
			MinimumPasswordLength int `json:"MinimumPasswordLength"`
			BCryptWorkFactor      int `json:"BCryptWorkFactor"`
		} `json:"Settings"`
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return minLength, workFactor
	}

	if snapshot.Settings.MinimumPasswordLength > minLength {
		minLength = snapshot.Settings.MinimumPasswordLength
	}

	if snapshot.Settings.BCryptWorkFactor >= bcrypt.MinCost && snapshot.Settings.BCryptWorkFactor <= bcrypt.MaxCost {
		workFactor = snapshot.Settings.BCryptWorkFactor
	}

	return minLength, workFactor
}

func CreateTShockUser(c *gin.Context) {
	unlock, ok := lockTShockWriteRoomLifecycle(c)
	if !ok {
		return
	}
	defer unlock()
	db, _, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()

	var req struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		UUID      string `json:"uuid"`
		Usergroup string `json:"usergroup"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "参数错误: " + err.Error()})
		return
	}

	req.Username = strings.TrimSpace(req.Username)
	req.Password = strings.TrimSpace(req.Password)
	req.UUID = strings.TrimSpace(req.UUID)
	req.Usergroup = strings.TrimSpace(req.Usergroup)

	if req.Username == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "用户名不能为空"})
		return
	}
	if len(req.Username) > 32 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "用户名不能超过 32 个字符"})
		return
	}
	if req.Usergroup == "" {
		req.Usergroup = "default"
	}

	passwordConfigPath := filepath.Join(config.ServersDir, "tshock", "config.json")
	roomID, _ := requestedTShockRoomID(c)
	if roomID > 0 {
		passwordConfigPath = filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock", "config.json")
	}
	minPasswordLength, workFactor := getTShockPasswordPolicyFromConfig(passwordConfigPath)
	if len([]rune(req.Password)) < minPasswordLength {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "密码长度不足，至少需要 " + strconv.Itoa(minPasswordLength) + " 个字符",
		})
		return
	}

	var existingUserCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM Users").Scan(&existingUserCount); err != nil {
		if respondTShockSQLiteBusy(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "读取用户数量失败: " + err.Error()})
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), workFactor)
	if err != nil {
		hashedPassword, err = bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "生成密码哈希失败: " + err.Error()})
			return
		}
	}

	_, err = db.Exec(
		"INSERT INTO Users (Username, Password, UUID, UserGroup, Registered) VALUES (?, ?, ?, ?, ?)",
		req.Username,
		string(hashedPassword),
		req.UUID,
		req.Usergroup,
		time.Now().UTC().Format("2006-01-02T15:04:05"),
	)
	if err != nil {
		if respondTShockSQLiteBusy(c, err) {
			return
		}
		if tshockUniqueUsernameErrorPattern.MatchString(err.Error()) {
			c.JSON(http.StatusConflict, gin.H{"success": false, "error": "该用户名已存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "创建用户失败: " + err.Error()})
		return
	}

	message := "TShock 用户创建成功"
	if existingUserCount == 0 {
		message = "首个 TShock 管理员已创建成功"
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": message,
		"data": gin.H{
			"username":  req.Username,
			"usergroup": req.Usergroup,
			"firstUser": existingUserCount == 0,
		},
	})
}

func DeleteTShockUser(c *gin.Context) {
	unlock, ok := lockTShockWriteRoomLifecycle(c)
	if !ok {
		return
	}
	defer unlock()
	db, _, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	id := c.Param("id")
	_, err := db.Exec("DELETE FROM Users WHERE ID = ?", id)
	if err != nil {
		if respondTShockSQLiteBusy(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "删除成功",
	})
}
func RemoveTShockBan(c *gin.Context) {
	unlock, ok := lockTShockWriteRoomLifecycle(c)
	if !ok {
		return
	}
	defer unlock()
	db, _, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	if !sqliteTableExists(db, "PlayerBans") {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_TABLE_MISSING", "message": "当前 TShock 数据库没有 PlayerBans 表。"})
		return
	}
	ticketNumber := c.Param("ticketNumber")
	if _, err := strconv.Atoi(ticketNumber); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "无效的封禁编号"})
		return
	}
	ticketID, _ := strconv.Atoi(ticketNumber)
	roomID, roomErr := requestedTShockRoomID(c)
	if roomErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": roomErr.Error()})
		return
	}
	// A live TShock process keeps PlayerBans in memory.  Updating SQLite alone
	// makes the panel claim success while the next reconnect is still rejected.
	// For a room-scoped running instance, send the canonical numeric command to
	// that exact PID/generation and wait for TShock to reflect the expiry.  If
	// the write or observation is uncertain, leave the row untouched and expose
	// an explicit reconciliation response instead of reporting a false success.
	if roomID > 0 {
		if roomStorage == nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "TSHOCK_ROOM_STORAGE_UNAVAILABLE", "error": "房间存储尚未初始化"})
			return
		}
		room, getErr := roomStorage.GetByID(roomID)
		if getErr != nil || room == nil {
			if getErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "TSHOCK_ROOM_LOOKUP_FAILED", "error": getErr.Error()})
			} else {
				c.JSON(http.StatusNotFound, gin.H{"success": false, "code": "TSHOCK_ROOM_NOT_FOUND", "error": "房间不存在"})
			}
			return
		}
		if strings.EqualFold(strings.TrimSpace(room.Status), "running") {
			playerTarget := &playerActionTarget{RoomID: room.ID, RoomType: room.ServerType}
			process, processErr := activePlayerRoomProcess(playerTarget, room)
			if processErr != nil {
				statusCode := playerActionErrorStatus(processErr)
				c.JSON(statusCode, gin.H{"success": false, "code": "TSHOCK_RUNTIME_SYNC_FAILED", "error": "运行时解封前进程校验失败: " + processErr.Error()})
				return
			}
			var beforeExpiration int64
			if err := db.QueryRow("SELECT Expiration FROM PlayerBans WHERE TicketNumber = ?", ticketID).Scan(&beforeExpiration); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "封禁记录不存在"})
					return
				}
				if respondTShockSQLiteBusy(c, err) {
					return
				}
				c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "TSHOCK_DB_READ_FAILED", "error": "读取封禁记录失败: " + err.Error()})
				return
			}
			if beforeExpiration > 0 && beforeExpiration <= currentTShockTicks() {
				if markErr := markTShockBanTicketResolved(room.ID, ticketID); markErr != nil {
					c.JSON(http.StatusServiceUnavailable, gin.H{
						"success": false,
						"code":    "TSHOCK_PANEL_MAPPING_UNCERTAIN",
						"error":   "服务器封禁已过期，但面板票据收尾记录失败: " + markErr.Error(),
					})
					return
				}
				c.JSON(http.StatusOK, gin.H{"success": true, "message": "封禁记录已经过期"})
				return
			}
			command, commandErr := buildPlayerUnbanTicketCommand(ticketID)
			if commandErr != nil {
				c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": commandErr.Error()})
				return
			}
			if dispatchErr := dispatchRoomCommandForIdentity(c.Request.Context(), room, process, process.GetPID(), process.Generation(), command); dispatchErr != nil {
				mapped := wrapPlayerCommandDispatchError(dispatchErr)
				statusCode := playerActionErrorStatus(mapped)
				c.JSON(statusCode, gin.H{"success": false, "code": "TSHOCK_RUNTIME_SYNC_FAILED", "error": "运行时解封命令未确认送达: " + mapped.Error()})
				return
			}
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				var expiration int64
				err := db.QueryRow("SELECT Expiration FROM PlayerBans WHERE TicketNumber = ?", ticketID).Scan(&expiration)
				if errors.Is(err, sql.ErrNoRows) || (err == nil && expiration > 0 && expiration <= currentTShockTicks()) {
					if markErr := markTShockBanTicketResolved(room.ID, ticketID); markErr != nil {
						c.JSON(http.StatusServiceUnavailable, gin.H{
							"success": false,
							"code":    "TSHOCK_PANEL_MAPPING_UNCERTAIN",
							"error":   "服务器封禁已解除，但面板票据收尾记录失败: " + markErr.Error(),
						})
						return
					}
					c.JSON(http.StatusOK, gin.H{"success": true, "message": "已通过运行中的 TShock 解封封禁票据"})
					return
				}
				if err != nil && respondTShockSQLiteBusy(c, err) {
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success": false,
				"code":    "TSHOCK_RUNTIME_SYNC_UNCERTAIN",
				"error":   "解封命令已写入运行中的 TShock，但尚未观察到封禁票据过期，请检查服务器日志后再决定是否重试",
			})
			return
		}
	}
	now := currentTShockTicks()
	result, err := db.Exec("UPDATE PlayerBans SET Expiration = ? WHERE TicketNumber = ?", now, ticketNumber)
	if err != nil {
		if respondTShockSQLiteBusy(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "解封失败: " + err.Error()})
		return
	}
	if affected, rowsErr := result.RowsAffected(); rowsErr == nil && affected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "封禁记录不存在"})
		return
	}
	if roomID > 0 {
		if markErr := markTShockBanTicketResolved(roomID, ticketID); markErr != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success": false,
				"code":    "TSHOCK_PANEL_MAPPING_UNCERTAIN",
				"error":   "服务器封禁已标记过期，但面板票据收尾记录失败: " + markErr.Error(),
			})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "解封成功",
	})
}
func AddTShockBan(c *gin.Context) {
	unlock, ok := lockTShockWriteRoomLifecycle(c)
	if !ok {
		return
	}
	defer unlock()
	db, _, ok := openReadyTShockSQLite(c)
	if !ok {
		return
	}
	defer db.Close()
	if !sqliteTableExists(db, "PlayerBans") {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_TABLE_MISSING", "message": "当前 TShock 数据库没有 PlayerBans 表。"})
		return
	}
	var req struct {
		Identifier  string `json:"identifier"`
		Reason      string `json:"reason"`
		BanningUser string `json:"banningUser"`
		Duration    int64  `json:"duration"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}
	req.Identifier = strings.TrimSpace(req.Identifier)
	req.Reason = strings.TrimSpace(req.Reason)
	req.BanningUser = strings.TrimSpace(req.BanningUser)
	if req.Identifier == "" || req.Reason == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "封禁对象和原因不能为空"})
		return
	}
	if len(req.Identifier) > 255 || len(req.Reason) > 1000 || len(req.BanningUser) > 255 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "封禁字段长度超出限制"})
		return
	}
	if req.BanningUser == "" {
		req.BanningUser = "Server"
	}
	now := time.Now()
	dateTicksSince1970 := timeToTShockTicks(now)
	expirationTicks, durationErr := tshockBanExpirationTicks(now, req.Duration)
	if durationErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "TSHOCK_BAN_DURATION_INVALID",
			"error":   durationErr.Error(),
		})
		return
	}
	_, err := db.Exec("INSERT INTO PlayerBans (Identifier, Reason, BanningUser, Date, Expiration) VALUES (?, ?, ?, ?, ?)",
		req.Identifier, req.Reason, req.BanningUser, dateTicksSince1970, expirationTicks)
	if err != nil {
		if respondTShockSQLiteBusy(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "添加封禁失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "封禁成功",
	})
}
func ticksToTime(ticks int64) time.Time {
	unixSeconds := (ticks - tshockTicksOffset) / 10000000
	return time.Unix(unixSeconds, 0)
}
func GetTShockStats(c *gin.Context) {
	status := getTShockBootstrapStatus()
	roomID, scopeErr := requestedTShockRoomID(c)
	if scopeErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_INVALID_SCOPE",
			"message": scopeErr.Error(),
		})
		return
	}
	if roomID > 0 {
		var configErr error
		status, configErr = getTShockBootstrapStatusForRoom(roomID)
		if configErr != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"code":    "TSHOCK_CONFIG_INVALID",
				"message": "房间 TShock 配置文件解析失败。",
				"data": gin.H{
					"bootstrap": status,
				},
			})
			return
		}
	}
	if status.StorageType != "sqlite" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_UNSUPPORTED_STORAGE",
			"message": "当前数据库类型不是 SQLite，暂不支持可视化管理。",
			"data": gin.H{
				"bootstrap": status,
			},
		})
		return
	}
	if !status.DBExists || !status.SchemaReady {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_NOT_READY",
			"message": "TShock 数据库尚未初始化完成，请先完成插件服首次启动。",
			"data": gin.H{
				"bootstrap": status,
			},
		})
		return
	}
	database, err := openTShockSQLite(status.DBPath)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_OPEN_FAILED",
			"message": "无法打开 TShock 数据库",
			"error":   err.Error(),
			"data": gin.H{
				"bootstrap": status,
			},
		})
		return
	}
	defer database.Close()
	stats := gin.H{}
	// Keep the browser contract stable: an installation with no missing
	// optional tables must serialize `missingTables` as [] rather than null.
	missingTables := append([]string{}, status.MissingTables...)
	markMissingTable := func(table string) {
		if !containsString(missingTables, table) {
			missingTables = append(missingTables, table)
		}
	}
	var userCount int
	if err := database.QueryRow("SELECT COUNT(*) FROM Users").Scan(&userCount); err != nil {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"code":    "TSHOCK_DB_NOT_READY",
			"message": "Users 表不可读。",
			"data": gin.H{
				"bootstrap": status,
			},
		})
		return
	}
	stats["userCount"] = userCount
	now := currentTShockTicks()
	var activeBanCount int
	if err := database.QueryRow("SELECT COUNT(*) FROM PlayerBans WHERE Expiration > ?", now).Scan(&activeBanCount); err != nil {
		if sqliteTableExists(database, "PlayerBans") {
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "PlayerBans 表查询失败。", "data": gin.H{"bootstrap": status}})
			return
		}
		markMissingTable("PlayerBans")
	}
	stats["activeBanCount"] = activeBanCount
	var totalBanCount int
	if err := database.QueryRow("SELECT COUNT(*) FROM PlayerBans").Scan(&totalBanCount); err != nil {
		if sqliteTableExists(database, "PlayerBans") {
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "PlayerBans 表查询失败。", "data": gin.H{"bootstrap": status}})
			return
		}
		markMissingTable("PlayerBans")
	}
	stats["totalBanCount"] = totalBanCount
	var regionCount int
	if err := database.QueryRow("SELECT COUNT(*) FROM Regions").Scan(&regionCount); err != nil {
		if sqliteTableExists(database, "Regions") {
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "Regions 表查询失败。", "data": gin.H{"bootstrap": status}})
			return
		}
		markMissingTable("Regions")
	}
	stats["regionCount"] = regionCount
	var warpCount int
	if err := database.QueryRow("SELECT COUNT(*) FROM Warps").Scan(&warpCount); err != nil {
		if sqliteTableExists(database, "Warps") {
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "Warps 表查询失败。", "data": gin.H{"bootstrap": status}})
			return
		}
		markMissingTable("Warps")
	}
	stats["warpCount"] = warpCount
	groupStats := []gin.H{}
	rows, err := database.Query("SELECT Usergroup, COUNT(*) as count FROM Users GROUP BY Usergroup")
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "Users 分组统计查询失败。", "data": gin.H{"bootstrap": status}})
		return
	}
	for rows.Next() {
		var group string
		var count int
		if scanErr := rows.Scan(&group, &count); scanErr != nil {
			rows.Close()
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "Users 分组统计读取失败。", "data": gin.H{"bootstrap": status}})
			return
		}
		groupStats = append(groupStats, gin.H{"group": group, "count": count})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "TSHOCK_DB_QUERY_FAILED", "message": "Users 分组统计读取失败。", "data": gin.H{"bootstrap": status}})
		return
	}
	rows.Close()
	stats["groupStats"] = groupStats
	stats["missingTables"] = missingTables
	stats["roomId"] = roomID
	stats["scope"] = tshockDBScope(roomID)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    stats,
	})
}
