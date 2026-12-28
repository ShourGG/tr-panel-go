package api

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"terraria-panel/models"
	"terraria-panel/storage"
	"time"

	"github.com/gin-gonic/gin"
)

var (
	sessionStorage    storage.PlayerSessionStorage
	statsStorage      storage.PlayerStatsStorage
	dailyStatsStorage storage.PlayerDailyStatsStorage
	statsDB           *sql.DB
	// statsNow is the clock activity counts and trend buckets end at.
	statsNow = time.Now
)

// activeSessionPlayTimeSQL is the play time of p's sessions in progress: the
// open sessions in a running or preparing room, the sessions that make a
// player online (livePlayerPresenceSQL). An open session of a stopped or
// deleted room is a leftover (see closeStalePlayerSessions) and adds nothing:
// otherwise it would keep growing until the next panel start closes it at the
// room's last activity.
//
// Each session counts its exact elapsed time rounded half up to whole
// seconds, like models.SessionSeconds does for closed sessions. julianday
// parses the mixed timestamp forms of player_sessions (see loadStatsSessions)
// with sub-second precision; strftime('%s') truncated both ends to whole
// seconds.
const activeSessionPlayTimeSQL = `
	COALESCE((
		SELECT SUM(
			CASE
				WHEN julianday('now') > julianday(active_session.join_time)
				THEN CAST(ROUND((julianday('now') - julianday(active_session.join_time)) * 86400.0) AS INTEGER)
				ELSE 0
			END
		)
		FROM player_sessions active_session
		JOIN rooms active_room ON active_room.id = active_session.room_id
		WHERE active_session.player_id = p.id AND active_session.leave_time IS NULL
			AND active_room.status IN ` + liveRoomStatusesSQL + `
	), 0)`

// statsPageOffset computes a LIMIT/OFFSET offset without allowing the page
// multiplication to wrap on either 32-bit or 64-bit builds.
func statsPageOffset(page, pageSize int) (int, error) {
	if page < 1 || pageSize < 1 {
		return 0, fmt.Errorf("分页参数必须是正整数")
	}
	maxInt := int(^uint(0) >> 1)
	if page-1 > maxInt/pageSize {
		return 0, fmt.Errorf("分页偏移量超出范围")
	}
	return (page - 1) * pageSize, nil
}

func InitStatsStorage(database *sql.DB) {
	statsDB = database
	sessionStorage = storage.NewSQLitePlayerSessionStorage(database)
	statsStorage = storage.NewSQLitePlayerStatsStorage(database)
	dailyStatsStorage = storage.NewSQLitePlayerDailyStatsStorage(database)
}

func startOfDay(t time.Time) time.Time {
	return localDateStart(t.Year(), t.Month(), t.Day(), t.Location())
}

func startOfWeek(t time.Time) time.Time {
	weekday := int(t.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	return localDateStart(t.Year(), t.Month(), t.Day()-(weekday-1), t.Location())
}

func startOfMonth(t time.Time) time.Time {
	return localDateStart(t.Year(), t.Month(), 1, t.Location())
}

// localDateStart is the first instant of the local calendar date
// year-month-day in loc (out-of-range days and months are normalized as by
// time.Date). Usually that is midnight, but a few zones change the clock at
// midnight: when DST starts there (America/Santiago, Asia/Beirut, ...)
// midnight does not exist, time.Date normalizes it to a time of the previous
// or the same date, and the date really starts at the transition. Day, week
// and month buckets are built from these starts, so they stay contiguous
// with one bucket per date.
func localDateStart(year int, month time.Month, day int, loc *time.Location) time.Time {
	date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	localDate := func(instant time.Time) time.Time {
		local := instant.In(loc)
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	}
	guess := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	if localDate(guess).Equal(date) && localDate(guess.Add(-time.Second)).Before(date) {
		return guess
	}
	// The local date never decreases with time, and a clock change moves
	// midnight by hours, so the start lies within a day of the guess. Zone
	// transitions happen at whole seconds.
	lo, hi := guess.Add(-26*time.Hour).Unix(), guess.Add(26*time.Hour).Unix()
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		if localDate(time.Unix(mid, 0)).Before(date) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return time.Unix(hi, 0).In(loc)
}

// statsSession is a player session as an interval of instants; leaveTime is
// unused while the session is open.
type statsSession struct {
	playerID  int
	joinTime  time.Time
	leaveTime time.Time
	open      bool
}

// loadStatsSessions returns the sessions overlapping [start, end).
//
// player_sessions mixes timestamp representations: the SQLite driver writes Go
// times as local time with an offset ("2026-01-02 00:00:00+08:00"), so the
// offset follows the server's zone and DST, and other rows hold
// CURRENT_TIMESTAMP-style UTC ("2026-01-01 16:00:00") or RFC3339
// ("2026-01-01T16:00:00Z") values. As text they sort wrongly against each
// other and against the bound window, so julianday() compares instants. The
// driver parses every one of these forms back into the right instant.
//
// Only an open session in a running or preparing room is in progress (see
// activeSessionPlayTimeSQL). An open session of a stopped or deleted room is a
// leftover that the next panel start closes at the room's last activity; until
// then it counts as joined at its join time, without play time, instead of
// growing with every request.
func loadStatsSessions(start, end time.Time) ([]statsSession, error) {
	if statsDB == nil || !end.After(start) {
		return nil, nil
	}

	rows, err := statsDB.Query(`
		SELECT stats_session.player_id, stats_session.join_time, stats_session.leave_time,
			CASE WHEN stats_room.status IN `+liveRoomStatusesSQL+` THEN 1 ELSE 0 END
		FROM player_sessions stats_session
		LEFT JOIN rooms stats_room ON stats_room.id = stats_session.room_id
		WHERE julianday(stats_session.join_time) < julianday(?)
			AND (stats_session.leave_time IS NULL OR julianday(stats_session.leave_time) > julianday(?))
	`, end.UTC(), start.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	sessions := make([]statsSession, 0)
	for rows.Next() {
		var session statsSession
		var leaveTime sql.NullTime
		var roomLive bool
		if err := rows.Scan(&session.playerID, &session.joinTime, &leaveTime, &roomLive); err != nil {
			return nil, err
		}
		switch {
		case leaveTime.Valid:
			session.leaveTime = leaveTime.Time
		case roomLive:
			session.open = true
		default:
			session.leaveTime = session.joinTime
		}
		sessions = append(sessions, session)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sessions, nil
}

// overlap reports whether the session was active in [start, end) and the
// exact time it played there. Callers add these up and round the sum once
// (models.RoundedSeconds), so a session split across buckets, or several
// short sessions, are not each truncated.
func (session statsSession) overlap(start, end time.Time) (bool, time.Duration) {
	if !end.After(start) || !session.joinTime.Before(end) || (!session.open && !session.leaveTime.After(start)) {
		return false, 0
	}
	effectiveStart := start
	if session.joinTime.After(effectiveStart) {
		effectiveStart = session.joinTime
	}
	effectiveEnd := end
	if !session.open && session.leaveTime.Before(effectiveEnd) {
		effectiveEnd = session.leaveTime
	}
	if !effectiveEnd.After(effectiveStart) {
		return true, 0
	}
	return true, effectiveEnd.Sub(effectiveStart)
}

// summarizeActivity counts the distinct players active in [start, end) and
// their play time inside it.
func summarizeActivity(sessions []statsSession, start, end time.Time) (int, int) {
	activePlayers := make(map[int]struct{})
	var totalPlayTime time.Duration
	for _, session := range sessions {
		if active, played := session.overlap(start, end); active {
			activePlayers[session.playerID] = struct{}{}
			totalPlayTime += played
		}
	}
	return len(activePlayers), models.RoundedSeconds(totalPlayTime)
}

// summarizeTrendBuckets is summarizeActivity for every bucket. Buckets are
// ordered and contiguous, so each session only visits the buckets it spans.
func summarizeTrendBuckets(sessions []statsSession, starts, ends []time.Time) ([]int, []int) {
	activePlayers := make([]int, len(starts))
	playTime := make([]time.Duration, len(starts))
	seen := make([]map[int]struct{}, len(starts))
	for _, session := range sessions {
		first := sort.Search(len(ends), func(i int) bool { return ends[i].After(session.joinTime) })
		for i := first; i < len(starts) && (session.open || session.leaveTime.After(starts[i])); i++ {
			active, played := session.overlap(starts[i], ends[i])
			if !active {
				continue
			}
			if seen[i] == nil {
				seen[i] = make(map[int]struct{})
			}
			if _, counted := seen[i][session.playerID]; !counted {
				seen[i][session.playerID] = struct{}{}
				activePlayers[i]++
			}
			playTime[i] += played
		}
	}
	// Round the running total once per bucket and give each bucket the
	// difference. The buckets then add up to the rounded exact total, and
	// each is within a second of its own exact play time; rounding every
	// bucket on its own drifts by up to half a second per bucket.
	totalPlayTime := make([]int, len(starts))
	var cumulative time.Duration
	roundedSoFar := 0
	for i, played := range playTime {
		cumulative += played
		rounded := models.RoundedSeconds(cumulative)
		totalPlayTime[i] = rounded - roundedSoFar
		roundedSoFar = rounded
	}
	return activePlayers, totalPlayTime
}

func GetStatsOverview(c *gin.Context) {
	var totalPlayers int
	err := statsDB.QueryRow("SELECT COUNT(*) FROM players").Scan(&totalPlayers)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to get total players"))
		return
	}
	onlinePlayers, err := countOnlinePlayers(statsDB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to get online players"))
		return
	}
	// Today, this week and this month are the requester's.
	now := statsNow().In(statsRequestLocation(c))
	todayStart, weekStart, monthStart := startOfDay(now), startOfWeek(now), startOfMonth(now)
	earliest := weekStart
	if monthStart.Before(earliest) {
		earliest = monthStart
	}
	todayActive, weekActive, monthActive := 0, 0, 0
	if sessions, err := loadStatsSessions(earliest, now); err != nil {
		log.Printf("[WARN] 读取玩家活跃统计失败: %v", err)
	} else {
		todayActive, _ = summarizeActivity(sessions, todayStart, now)
		weekActive, _ = summarizeActivity(sessions, weekStart, now)
		monthActive, _ = summarizeActivity(sessions, monthStart, now)
	}
	var bannedPlayers int
	err = statsDB.QueryRow("SELECT COUNT(*) FROM players WHERE is_banned = 1").Scan(&bannedPlayers)
	if err != nil {
		bannedPlayers = 0
	}
	overview := models.StatsOverview{
		TotalPlayers:  totalPlayers,
		OnlinePlayers: onlinePlayers,
		TodayActive:   todayActive,
		WeekActive:    weekActive,
		MonthActive:   monthActive,
		BannedPlayers: bannedPlayers,
	}
	c.JSON(http.StatusOK, models.SuccessResponse(overview))
}
func GetRankings(c *gin.Context) {
	rankType := c.DefaultQuery("type", "playtime")
	limitStr := c.DefaultQuery("limit", "10")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 || limit > 100 {
		limit = 10
	}
	rankings := []*models.PlayerRanking{}
	if statsStorage == nil {
		c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
			"rankings": rankings,
			"type":     rankType,
		}))
		return
	}
	if rankType == "playtime" {
		rankings, err = getLivePlaytimeRankings(limit)
		if err != nil {
			c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
				"rankings": rankings,
				"type":     rankType,
			}))
			return
		}
	} else if rankType == "logincount" {
		statsList, err := statsStorage.GetTopByLoginCount(limit)
		if err != nil {
			c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
				"rankings": rankings,
				"type":     rankType,
			}))
			return
		}
		for i, stats := range statsList {
			rankings = append(rankings, &models.PlayerRanking{
				Rank:       i + 1,
				PlayerID:   stats.PlayerID,
				PlayerName: stats.PlayerName,
				Value:      stats.LoginCount,
				ValueStr:   strconv.Itoa(stats.LoginCount) + " 次",
			})
		}
	} else if rankType == "recent" {
		statsList, err := statsStorage.GetRecentActive(limit)
		if err != nil {
			c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
				"rankings": rankings,
				"type":     rankType,
			}))
			return
		}
		for i, stats := range statsList {
			valueStr := "从未登录"
			if stats.LastLoginTime != nil {
				// With its offset, so the browser shows it in its own zone.
				valueStr = stats.LastLoginTime.Format(time.RFC3339)
			}
			rankings = append(rankings, &models.PlayerRanking{
				Rank:       i + 1,
				PlayerID:   stats.PlayerID,
				PlayerName: stats.PlayerName,
				Value:      0,
				ValueStr:   valueStr,
			})
		}
	}
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"rankings": rankings,
		"type":     rankType,
	}))
}

func getLivePlaytimeRankings(limit int) ([]*models.PlayerRanking, error) {
	if statsDB == nil {
		return []*models.PlayerRanking{}, nil
	}

	rows, err := statsDB.Query(`
		SELECT
			p.id,
			p.name,
			COALESCE(player_stats.total_play_time, 0) + `+activeSessionPlayTimeSQL+` AS total_play_time
		FROM players p
		LEFT JOIN player_stats ON player_stats.player_id = p.id
		ORDER BY total_play_time DESC, p.name COLLATE NOCASE ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	rankings := make([]*models.PlayerRanking, 0, limit)
	for rows.Next() {
		var playerID, playTime int
		var playerName string
		if err := rows.Scan(&playerID, &playerName, &playTime); err != nil {
			return nil, err
		}
		rankings = append(rankings, &models.PlayerRanking{
			Rank:       len(rankings) + 1,
			PlayerID:   playerID,
			PlayerName: playerName,
			Value:      playTime,
			ValueStr:   formatDuration(playTime),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return rankings, nil
}
func GetPlayerList(c *gin.Context) {
	pageStr := c.DefaultQuery("page", "1")
	pageSizeStr := c.DefaultQuery("pageSize", "20")
	sortBy := c.DefaultQuery("sortBy", "totalPlayTime")
	order := c.DefaultQuery("order", "desc")
	search := strings.TrimSpace(c.DefaultQuery("search", ""))
	page, err := strconv.Atoi(pageStr)
	if err != nil || page <= 0 {
		page = 1
	}
	pageSize, err := strconv.Atoi(pageSizeStr)
	if err != nil || pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	offset, offsetErr := statsPageOffset(page, pageSize)
	if offsetErr != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(offsetErr.Error()))
		return
	}

	filters := make([]string, 0, 1)
	filterArgs := make([]interface{}, 0, 1)
	if search != "" {
		filters = append(filters, "p.name LIKE ? COLLATE NOCASE")
		filterArgs = append(filterArgs, "%"+search+"%")
	}

	query := `
		WITH ` + playerPresenceCTE + `
		SELECT
			p.id, p.name, COALESCE(p.ip, ''), p.room_id,
			CASE WHEN online_player.player_id IS NULL THEN 'offline' ELSE 'online' END,
			p.is_banned, CAST(p.created_at AS TEXT),
			r.name as room_name,
			COALESCE(ps.total_play_time, 0) + ` + activeSessionPlayTimeSQL + ` as total_play_time,
			COALESCE(ps.login_count, 0) as login_count,
			ps.last_login_time,
			ps.last_logout_time,
			CAST(COALESCE(ps.first_seen, p.created_at) AS TEXT) as first_seen
		FROM players p
		LEFT JOIN online_player ON online_player.player_id = p.id
		LEFT JOIN rooms r ON p.room_id = r.id
		LEFT JOIN player_stats ps ON p.id = ps.player_id
	`
	if len(filters) > 0 {
		query += " WHERE " + strings.Join(filters, " AND ")
	}
	orderClause := " ORDER BY "
	switch sortBy {
	case "totalPlayTime":
		orderClause += "total_play_time"
	case "loginCount":
		orderClause += "login_count"
	case "lastLogin":
		// An instant, not text; see loadStatsSessions.
		orderClause += "julianday(ps.last_login_time)"
	case "name":
		orderClause += "p.name"
	default:
		orderClause += "total_play_time"
	}
	if order == "asc" {
		orderClause += " ASC"
	} else {
		orderClause += " DESC"
	}
	query += orderClause + " LIMIT ? OFFSET ?"

	queryArgs := append(append([]interface{}{}, filterArgs...), pageSize, offset)
	var total int
	countQuery := `SELECT COUNT(*) FROM players p`
	if len(filters) > 0 {
		countQuery += " WHERE " + strings.Join(filters, " AND ")
	}
	err = statsDB.QueryRow(countQuery, filterArgs...).Scan(&total)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to get total count"))
		return
	}
	rows, err := statsDB.Query(query, queryArgs...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to get players"))
		return
	}
	defer rows.Close()
	players := []*models.PlayerDetail{}
	for rows.Next() {
		player := &models.PlayerDetail{}
		var roomName sql.NullString
		var createdAtRaw sql.NullString
		var firstSeenRaw sql.NullString
		err := rows.Scan(
			&player.ID,
			&player.Name,
			&player.IP,
			&player.RoomID,
			&player.Status,
			&player.IsBanned,
			&createdAtRaw,
			&roomName,
			&player.TotalPlayTime,
			&player.LoginCount,
			&player.LastLoginTime,
			&player.LastLogoutTime,
			&firstSeenRaw,
		)
		if err != nil {
			log.Printf("[ERROR] 读取玩家统计记录失败: %v", err)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取玩家统计记录失败: "+err.Error()))
			return
		}
		if roomName.Valid {
			player.RoomName = roomName.String
		}
		firstSeenValue := firstSeenRaw.String
		if firstSeenValue == "" {
			firstSeenValue = createdAtRaw.String
		}
		if parsed, ok := parsePlayerTime(firstSeenValue); ok {
			player.FirstSeen = *parsed
		}
		player.PlayTimeStr = formatDuration(player.TotalPlayTime)
		players = append(players, player)
	}
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"players":  players,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	}))
}
func GetTrends(c *gin.Context) {
	// Buckets are the requester's hours, days, weeks and months.
	now := statsNow().In(statsRequestLocation(c))
	rangeValue, granularity, bucketStarts := buildTrendBuckets(now, c.Query("range"), c.Query("granularity"), c.Query("days"))
	trend := &models.TrendData{
		Dates:         make([]string, 0, len(bucketStarts)),
		ActivePlayers: make([]int, len(bucketStarts)),
		TotalPlayTime: make([]int, len(bucketStarts)),
		Range:         rangeValue,
		Granularity:   granularity,
	}
	bucketEnds := make([]time.Time, 0, len(bucketStarts))
	for _, bucketStart := range bucketStarts {
		bucketEnd := nextTrendBucket(bucketStart, granularity)
		if bucketEnd.After(now) {
			bucketEnd = now
		}
		bucketEnds = append(bucketEnds, bucketEnd)
		trend.Dates = append(trend.Dates, formatTrendBucket(bucketStart, granularity))
	}
	if len(bucketStarts) > 0 {
		sessions, err := loadStatsSessions(bucketStarts[0], now)
		if err != nil {
			log.Printf("[WARN] 读取玩家趋势统计失败: %v", err)
		} else {
			trend.ActivePlayers, trend.TotalPlayTime = summarizeTrendBuckets(sessions, bucketStarts, bucketEnds)
		}
	}
	c.JSON(http.StatusOK, models.SuccessResponse(trend))
}

func buildTrendBuckets(now time.Time, rangeRaw, granularityRaw, legacyDaysRaw string) (string, string, []time.Time) {
	rangeRaw = strings.ToLower(strings.TrimSpace(rangeRaw))
	granularity := strings.ToLower(strings.TrimSpace(granularityRaw))

	if rangeRaw == "" {
		days, err := strconv.Atoi(strings.TrimSpace(legacyDaysRaw))
		if err != nil || days <= 0 || days > 90 {
			days = 7
		}
		rangeRaw = strconv.Itoa(days) + "d"
		if granularity == "" {
			granularity = "day"
		}
	}

	count := 0
	unit := ""
	if len(rangeRaw) >= 2 {
		unit = rangeRaw[len(rangeRaw)-1:]
		count, _ = strconv.Atoi(rangeRaw[:len(rangeRaw)-1])
	}
	validRange := count > 0 && ((unit == "h" && count <= 168) || (unit == "d" && count <= 366) || (unit == "w" && count <= 104) || (unit == "m" && count <= 60))
	if !validRange {
		rangeRaw = "7d"
		unit = "d"
		count = 7
	}

	if granularity == "" {
		switch unit {
		case "h":
			granularity = "hour"
		case "w":
			granularity = "week"
		case "m":
			granularity = "month"
		default:
			granularity = "day"
		}
	}
	if granularity != "hour" && granularity != "day" && granularity != "week" && granularity != "month" {
		granularity = "day"
	}

	bucketCount := count
	switch unit {
	case "h":
		if granularity != "hour" {
			bucketCount = 1
		}
	case "d":
		switch granularity {
		case "hour":
			bucketCount = count * 24
		case "week", "month":
			bucketCount = 1
		}
	case "w", "m":
		if (unit == "w" && granularity != "week") || (unit == "m" && granularity != "month") {
			bucketCount = 1
		}
	}

	currentStart := trendBucketStart(now, granularity)
	starts := make([]time.Time, 0, bucketCount)
	for i := bucketCount - 1; i >= 0; i-- {
		starts = append(starts, addTrendBuckets(currentStart, granularity, -i))
	}
	return rangeRaw, granularity, starts
}

func trendBucketStart(value time.Time, granularity string) time.Time {
	switch granularity {
	case "hour":
		// The start of the local hour. Truncate(time.Hour) rounds the UTC
		// clock and misses it in zones with a half-hour offset; time.Date can
		// pick the wrong one of two identical wall-clock hours after a DST
		// fall-back.
		return value.Add(-(time.Duration(value.Minute())*time.Minute +
			time.Duration(value.Second())*time.Second + time.Duration(value.Nanosecond())))
	case "week":
		return startOfWeek(value)
	case "month":
		return startOfMonth(value)
	default:
		return startOfDay(value)
	}
}

// addTrendBuckets moves a bucket start by count buckets. Day, week and month
// starts move by calendar date (localDateStart), not by shifting the instant:
// after a clock change at midnight the shifted instant fell an hour into the
// next or previous date, leaving a gap or an overlap between two buckets and
// two buckets with the same label.
func addTrendBuckets(value time.Time, granularity string, count int) time.Time {
	switch granularity {
	case "hour":
		return value.Add(time.Duration(count) * time.Hour)
	case "week":
		return localDateStart(value.Year(), value.Month(), value.Day()+count*7, value.Location())
	case "month":
		return localDateStart(value.Year(), value.Month()+time.Month(count), value.Day(), value.Location())
	default:
		return localDateStart(value.Year(), value.Month(), value.Day()+count, value.Location())
	}
}

func nextTrendBucket(value time.Time, granularity string) time.Time {
	return addTrendBuckets(value, granularity, 1)
}

func formatTrendBucket(value time.Time, granularity string) string {
	switch granularity {
	case "hour":
		return value.Format("2006-01-02 15:00")
	case "month":
		return value.Format("2006-01")
	default:
		return value.Format("2006-01-02")
	}
}
func GetDistribution(c *gin.Context) {
	// The same per-room counts as GET /rooms.
	counts, err := queryRoomOnlinePlayerCounts(statsDB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to get distribution"))
		return
	}
	rows, err := statsDB.Query(`SELECT id, name FROM rooms`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to get distribution"))
		return
	}
	defer rows.Close()
	distribution := []*models.RoomDistribution{}
	for rows.Next() {
		dist := &models.RoomDistribution{}
		err := rows.Scan(&dist.RoomID, &dist.RoomName)
		if err != nil {
			continue
		}
		dist.PlayerCount = counts[dist.RoomID]
		distribution = append(distribution, dist)
	}
	sort.SliceStable(distribution, func(i, j int) bool {
		if distribution[i].PlayerCount != distribution[j].PlayerCount {
			return distribution[i].PlayerCount > distribution[j].PlayerCount
		}
		return distribution[i].RoomID < distribution[j].RoomID
	})
	c.JSON(http.StatusOK, models.SuccessResponse(distribution))
}
func GetPlayerSessions(c *gin.Context) {
	playerIDStr := c.Param("id")
	pageStr := c.DefaultQuery("page", "1")
	pageSizeStr := c.DefaultQuery("pageSize", "20")
	playerID, err := strconv.Atoi(playerIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid player ID"))
		return
	}
	page, err := strconv.Atoi(pageStr)
	if err != nil || page <= 0 {
		page = 1
	}
	pageSize, err := strconv.Atoi(pageSizeStr)
	if err != nil || pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	offset, offsetErr := statsPageOffset(page, pageSize)
	if offsetErr != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(offsetErr.Error()))
		return
	}
	sessions, total, err := sessionStorage.GetByPlayerID(playerID, pageSize, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to get sessions"))
		return
	}
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"sessions": sessions,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	}))
}
func formatDuration(seconds int) string {
	if seconds < 60 {
		return "< 1分钟"
	}
	minutes := seconds / 60
	hours := minutes / 60
	days := hours / 24
	if days > 0 {
		remainingHours := hours % 24
		if remainingHours > 0 {
			return strconv.Itoa(days) + "天" + strconv.Itoa(remainingHours) + "小时"
		}
		return strconv.Itoa(days) + "天"
	}
	if hours > 0 {
		remainingMinutes := minutes % 60
		if remainingMinutes > 0 {
			return strconv.Itoa(hours) + "小时" + strconv.Itoa(remainingMinutes) + "分钟"
		}
		return strconv.Itoa(hours) + "小时"
	}
	return strconv.Itoa(minutes) + "分钟"
}
