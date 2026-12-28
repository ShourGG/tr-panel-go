package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

// pinStatsClock fixes the "now" the stats handlers bucket against.
func pinStatsClock(t *testing.T, now time.Time) {
	t.Helper()
	oldNow := statsNow
	statsNow = func() time.Time { return now }
	t.Cleanup(func() { statsNow = oldNow })
}

// pinServerLocal makes the panel process run in zone for the test.
func pinServerLocal(t *testing.T, zone *time.Location) {
	t.Helper()
	oldLocal := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = oldLocal })
}

func insertStatsTimePlayer(t *testing.T, name string, roomID int) int {
	t.Helper()
	result, err := db.DB.Exec(`INSERT INTO players (name, room_id, status) VALUES (?, ?, 'offline')`, name, roomID)
	if err != nil {
		t.Fatalf("insert player %s: %v", name, err)
	}
	id, _ := result.LastInsertId()
	return int(id)
}

// insertRawStatsSession stores join/leave exactly as given, so a test can
// reproduce every timestamp representation found in player_sessions.
func insertRawStatsSession(t *testing.T, playerID, roomID int, joinTime string, leaveTime interface{}) {
	t.Helper()
	if _, err := db.DB.Exec(`
		INSERT INTO player_sessions (player_id, room_id, join_time, leave_time)
		VALUES (?, ?, ?, ?)
	`, playerID, roomID, joinTime, leaveTime); err != nil {
		t.Fatalf("insert session %s..%v: %v", joinTime, leaveTime, err)
	}
}

func getStatsJSON(t *testing.T, route, target string, handler gin.HandlerFunc, data interface{}) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET(route, handler)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", target, response.Code, response.Body.String())
	}
	payload := struct {
		Success bool        `json:"success"`
		Data    interface{} `json:"data"`
	}{Data: data}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %s: %v body=%s", target, err, response.Body.String())
	}
	if !payload.Success {
		t.Fatalf("GET %s success=false body=%s", target, response.Body.String())
	}
}

func getStatsTrend(t *testing.T, query string) models.TrendData {
	t.Helper()
	var trend models.TrendData
	getStatsJSON(t, "/trends", "/trends?"+query, GetTrends, &trend)
	if len(trend.Dates) != len(trend.ActivePlayers) || len(trend.Dates) != len(trend.TotalPlayTime) {
		t.Fatalf("trend arrays differ in length: %#v", trend)
	}
	return trend
}

// assertTrendBuckets checks the play time of every bucket: the listed labels
// carry the given seconds (and one active player), all others are empty.
func assertTrendBuckets(t *testing.T, trend models.TrendData, want map[string]int) {
	t.Helper()
	seen := make(map[string]bool)
	for i, label := range trend.Dates {
		seconds, listed := want[label]
		seen[label] = listed
		wantActive := 0
		if listed {
			wantActive = 1
		}
		if trend.TotalPlayTime[i] != seconds || trend.ActivePlayers[i] != wantActive {
			t.Fatalf("bucket %s: active=%d playtime=%d, want active=%d playtime=%d (dates=%v playtime=%v)",
				label, trend.ActivePlayers[i], trend.TotalPlayTime[i], wantActive, seconds, trend.Dates, trend.TotalPlayTime)
		}
	}
	for label := range want {
		if !seen[label] {
			t.Fatalf("bucket %s missing from %v", label, trend.Dates)
		}
	}
}

// Session times are written by the SQLite driver as local time with an offset
// ("2026-01-02 00:00:00+08:00"), but the column also holds values written in
// another offset (the server's zone changed, or DST), SQLite
// CURRENT_TIMESTAMP-style UTC values and RFC3339 values. Comparing them as
// text gives wrong answers; they must be compared as instants.
func TestActivityStatsCompareMixedFormatSessionTimesAsInstants(t *testing.T) {
	shanghai := time.FixedZone("CST", 8*60*60)
	// The query window is bound as "2026-01-02 00:00:00+08:00" ..
	// "2026-01-02 01:00:00+08:00", i.e. 2026-01-01 16:00Z .. 17:00Z.
	start := time.Date(2026, time.January, 2, 0, 0, 0, 0, shanghai)
	end := start.Add(time.Hour)
	berlinWinter := time.FixedZone("CET", 60*60)
	// Berlin fall-back night: [2026-10-25 01:00Z, 02:00Z).
	fallBackStart := time.Date(2026, time.October, 25, 2, 0, 0, 0, berlinWinter)

	for _, tc := range []struct {
		name        string
		start       time.Time
		end         time.Time
		joinTime    string
		leaveTime   interface{}
		wantActive  int
		wantSeconds int
	}{
		{
			// Text: "2026-01-01 16:30:00+00:00" > "2026-01-02 00:00:00+08:00" is false.
			name: "offset written while the server ran in UTC", start: start, end: end,
			joinTime: "2026-01-01 15:30:00+00:00", leaveTime: "2026-01-01 16:30:00+00:00",
			wantActive: 1, wantSeconds: 30 * 60,
		},
		{
			name: "RFC3339 UTC", start: start, end: end,
			joinTime: "2026-01-01T15:40:00Z", leaveTime: "2026-01-01T16:20:00Z",
			wantActive: 1, wantSeconds: 20 * 60,
		},
		{
			name: "CURRENT_TIMESTAMP style UTC without offset", start: start, end: end,
			joinTime: "2026-01-01 15:50:00", leaveTime: "2026-01-01 16:10:00",
			wantActive: 1, wantSeconds: 10 * 60,
		},
		{
			name: "open session joined in another offset", start: start, end: end,
			// 14m59.877s inside the window, rounded half up (v1.5.7).
			joinTime: "2026-01-01 16:45:00.123456789+00:00", leaveTime: nil,
			wantActive: 1, wantSeconds: 15 * 60,
		},
		{
			// 2026-01-01 15:40Z..15:50Z ends before the window, but as text
			// "2026-01-02 00:40:00+09:00" sorts inside it.
			name: "earlier session in a larger offset", start: start, end: end,
			joinTime: "2026-01-02 00:40:00+09:00", leaveTime: "2026-01-02 00:50:00+09:00",
			wantActive: 0, wantSeconds: 0,
		},
		{
			// The summer-time hour before a fall-back (00:30Z..00:50Z) reads
			// later than the winter-time window start "02:00:00+01:00" (01:00Z).
			name: "summer-time session before a DST fall-back", start: fallBackStart, end: fallBackStart.Add(time.Hour),
			joinTime: "2026-10-25 02:30:00+02:00", leaveTime: "2026-10-25 02:50:00+02:00",
			wantActive: 0, wantSeconds: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupLivePlayerStatsContractDB(t)
			room := createLivePlayerStatsRoom(t, "mixed-format-room")
			// v1.5.6: an open session is in progress only while its room runs.
			setOnlineCountRoomStatus(t, room.ID, "running")
			playerID := insertStatsTimePlayer(t, "Mixed", room.ID)
			insertRawStatsSession(t, playerID, room.ID, tc.joinTime, tc.leaveTime)

			sessions, err := loadStatsSessions(tc.start, tc.end)
			if err != nil {
				t.Fatalf("load sessions: %v", err)
			}
			active, seconds := summarizeActivity(sessions, tc.start, tc.end)
			if active != tc.wantActive || seconds != tc.wantSeconds {
				t.Fatalf("active=%d playtime=%ds, want active=%d playtime=%ds", active, seconds, tc.wantActive, tc.wantSeconds)
			}
		})
	}
}

// "Recently active" rankings, the stats player list sorted by last login and
// the players page order by the latest time, which mixes driver-written
// offsets with CURRENT_TIMESTAMP UTC values.
func TestStatsAndPlayerListOrderMixedFormatTimesByInstant(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "order-room")

	// Earlier: 2026-01-01 02:00Z, written in +08:00.
	earlier := insertStatsTimePlayer(t, "Earlier", room.ID)
	// Later: 2026-01-01 05:00Z, written in UTC.
	later := insertStatsTimePlayer(t, "Later", room.ID)
	mustExecPlayerContractSQL(t, `
		INSERT INTO player_stats (player_id, login_count, last_login_time) VALUES
			(?, 1, '2026-01-01 10:00:00+08:00'),
			(?, 1, '2026-01-01 05:00:00+00:00')
	`, earlier, later)
	// Latest: no stats row; last_seen is CURRENT_TIMESTAMP-style UTC 06:00Z.
	latest := insertStatsTimePlayer(t, "Latest", room.ID)
	mustExecPlayerContractSQL(t, `UPDATE players SET last_seen = '2026-01-01 06:00:00', created_at = '2026-01-01 00:00:00' WHERE id = ?`, latest)

	var rankings struct {
		Rankings []models.PlayerRanking `json:"rankings"`
	}
	getStatsJSON(t, "/rankings", "/rankings?type=recent", GetRankings, &rankings)
	if len(rankings.Rankings) != 2 || rankings.Rankings[0].PlayerID != later || rankings.Rankings[1].PlayerID != earlier {
		t.Fatalf("recent rankings=%+v, want Later (05:00Z) before Earlier (02:00Z)", rankings.Rankings)
	}
	for _, ranking := range rankings.Rankings {
		// The browser formats the value in its own zone; it must carry the offset.
		parsed, err := time.Parse(time.RFC3339, ranking.ValueStr)
		if err != nil {
			t.Fatalf("recent ranking valueStr=%q is not RFC3339: %v", ranking.ValueStr, err)
		}
		want := time.Date(2026, time.January, 1, 2, 0, 0, 0, time.UTC)
		if ranking.PlayerID == later {
			want = time.Date(2026, time.January, 1, 5, 0, 0, 0, time.UTC)
		}
		if !parsed.Equal(want) {
			t.Fatalf("recent ranking %d valueStr=%q, want instant %s", ranking.PlayerID, ranking.ValueStr, want)
		}
	}

	var statsList struct {
		Players []models.PlayerDetail `json:"players"`
	}
	getStatsJSON(t, "/players", "/players?sortBy=lastLogin&order=desc", GetPlayerList, &statsList)
	if len(statsList.Players) != 3 || statsList.Players[0].ID != later || statsList.Players[1].ID != earlier {
		t.Fatalf("stats players by last login=%+v, want Later before Earlier", statsList.Players)
	}

	var players []PlayerListItem
	getStatsJSON(t, "/players", "/players?status=all", GetPlayers, &players)
	order := make([]int, 0, len(players))
	for _, player := range players {
		order = append(order, player.ID)
	}
	if len(order) != 3 || order[0] != latest || order[1] != later || order[2] != earlier {
		t.Fatalf("players order=%v, want Latest %d, Later %d, Earlier %d", order, latest, later, earlier)
	}
}

// The join time shown for a player online in two rooms is the newest open
// session, compared as an instant.
func TestPlayerListJoinTimeIsNewestOpenSessionByInstant(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	first := createLivePlayerStatsRoom(t, "join-first")
	second := createLivePlayerStatsRoom(t, "join-second")
	setOnlineCountRoomStatus(t, first.ID, "running")
	setOnlineCountRoomStatus(t, second.ID, "running")
	playerID := insertStatsTimePlayer(t, "Twin", first.ID)
	insertRawStatsSession(t, playerID, first.ID, "2026-01-01 10:00:00+08:00", nil)  // 02:00Z
	insertRawStatsSession(t, playerID, second.ID, "2026-01-01 03:00:00+00:00", nil) // 03:00Z

	var players []PlayerListItem
	getStatsJSON(t, "/players", "/players?status=all", GetPlayers, &players)
	if len(players) != 1 || players[0].JoinTime == nil {
		t.Fatalf("players=%+v, want Twin with a join time", players)
	}
	if want := time.Date(2026, time.January, 1, 3, 0, 0, 0, time.UTC); !players[0].JoinTime.Equal(want) {
		t.Fatalf("join time=%s, want newest open session %s", players[0].JoinTime, want)
	}
}

// A session at 2026-01-01T23:30Z is on 2026-01-02 in Shanghai and on
// 2026-01-01 in UTC. Without a usable zone the server's zone applies.
func TestTrendBucketsUseRequestedTimeZone(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	pinServerLocal(t, time.FixedZone("QA-05", -5*60*60))
	pinStatsClock(t, time.Date(2026, time.January, 3, 12, 0, 0, 0, time.UTC))
	room := createLivePlayerStatsRoom(t, "tz-room")
	playerID := insertStatsTimePlayer(t, "Night Owl", room.ID)
	insertRawStatsSession(t, playerID, room.ID, "2026-01-01T23:30:00Z", "2026-01-01T23:50:00Z")

	for _, tc := range []struct {
		name  string
		query string
		want  string
	}{
		{"IANA Asia/Shanghai", "tz=" + url.QueryEscape("Asia/Shanghai"), "2026-01-02"},
		{"IANA UTC", "tz=UTC", "2026-01-01"},
		{"IANA zone wins over offset", "tz=" + url.QueryEscape("Asia/Shanghai") + "&tzOffset=0", "2026-01-02"},
		{"offset minutes only", "tzOffset=480", "2026-01-02"},
		{"unknown zone falls back to offset", "tz=" + url.QueryEscape("Mars/Olympus_Mons") + "&tzOffset=480", "2026-01-02"},
		{"absent zone uses server zone", "", "2026-01-01"},
		{"unknown zone uses server zone", "tz=" + url.QueryEscape("Mars/Olympus_Mons"), "2026-01-01"},
		{"path-like zone uses server zone", "tz=" + url.QueryEscape("../../etc/passwd"), "2026-01-01"},
		{"over-long zone uses server zone", "tz=" + strings.Repeat("A", 300), "2026-01-01"},
		{"control characters use server zone", "tz=" + url.QueryEscape("Asia/Shang\nhai"), "2026-01-01"},
		{"non-numeric offset uses server zone", "tzOffset=east", "2026-01-01"},
		{"out-of-range offset uses server zone", "tzOffset=100000", "2026-01-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trend := getStatsTrend(t, "range=7d&granularity=day&"+tc.query)
			if len(trend.Dates) != 7 {
				t.Fatalf("dates=%v, want 7 day buckets", trend.Dates)
			}
			assertTrendBuckets(t, trend, map[string]int{tc.want: 20 * 60})
		})
	}
}

// "Today" on the overview is the requester's day as well.
func TestStatsOverviewActiveCountsUseRequestedTimeZone(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	pinServerLocal(t, time.UTC)
	// 2026-01-02 09:00 in Shanghai, 01:00 in UTC.
	pinStatsClock(t, time.Date(2026, time.January, 2, 1, 0, 0, 0, time.UTC))
	room := createLivePlayerStatsRoom(t, "overview-tz-room")
	playerID := insertStatsTimePlayer(t, "Early Bird", room.ID)
	insertRawStatsSession(t, playerID, room.ID, "2026-01-01T23:30:00Z", "2026-01-01T23:50:00Z")

	for query, wantToday := range map[string]int{
		"tz=" + url.QueryEscape("Asia/Shanghai"): 1,
		"tz=UTC":                                 0,
		"":                                       0,
	} {
		var overview models.StatsOverview
		getStatsJSON(t, "/overview", "/overview?"+query, GetStatsOverview, &overview)
		if overview.TodayActive != wantToday {
			t.Fatalf("overview?%s todayActive=%d, want %d", query, overview.TodayActive, wantToday)
		}
	}
}

// In America/New_York 2026-03-08 has 23 hours (EST -> EDT at 02:00). A
// session from 23:30 EDT to 00:30 EDT is split at local midnight (04:00Z),
// not at a fixed-offset midnight (05:00Z).
func TestTrendDayBucketsFollowDaylightSavingTime(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	pinServerLocal(t, time.UTC)
	pinStatsClock(t, time.Date(2026, time.March, 10, 12, 0, 0, 0, time.UTC))
	room := createLivePlayerStatsRoom(t, "dst-day-room")
	playerID := insertStatsTimePlayer(t, "Midnight", room.ID)
	insertRawStatsSession(t, playerID, room.ID, "2026-03-09T03:30:00Z", "2026-03-09T04:30:00Z")

	trend := getStatsTrend(t, "range=7d&granularity=day&tz="+url.QueryEscape("America/New_York"))
	assertTrendBuckets(t, trend, map[string]int{"2026-03-08": 30 * 60, "2026-03-09": 30 * 60})
}

// A player's session history (GET /stats/sessions/:id) is newest first by
// instant. join_time is written with the server's offset at the time, so the
// fall-back hour of a DST zone (or a changed server zone) stores mixed
// offsets, and the text order put an older session first.
func TestPlayerSessionHistoryIsNewestFirstByInstant(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	room := createLivePlayerStatsRoom(t, "session-order-room")
	playerID := insertStatsTimePlayer(t, "Fallback", room.ID)
	for _, session := range []struct{ join, leave string }{
		{"2026-11-01 01:30:00-04:00", "2026-11-01 01:40:00-04:00"}, // 05:30Z, older
		{"2026-11-01 01:10:00-05:00", "2026-11-01 01:20:00-05:00"}, // 06:10Z, newer
		{"2026-10-31 23:00:00-04:00", "2026-10-31 23:10:00-04:00"}, // 03:00Z, oldest
	} {
		if _, err := db.DB.Exec(`
			INSERT INTO player_sessions (player_id, room_id, join_time, leave_time, duration, ip_address)
			VALUES (?, ?, ?, ?, 600, '')
		`, playerID, room.ID, session.join, session.leave); err != nil {
			t.Fatalf("insert session %s: %v", session.join, err)
		}
	}

	var page struct {
		Sessions []models.PlayerSession `json:"sessions"`
		Total    int                    `json:"total"`
	}
	getStatsJSON(t, "/stats/sessions/:id", "/stats/sessions/"+strconv.Itoa(playerID), GetPlayerSessions, &page)
	want := []time.Time{
		time.Date(2026, time.November, 1, 6, 10, 0, 0, time.UTC),
		time.Date(2026, time.November, 1, 5, 30, 0, 0, time.UTC),
		time.Date(2026, time.November, 1, 3, 0, 0, 0, time.UTC),
	}
	if page.Total != 3 || len(page.Sessions) != 3 {
		t.Fatalf("sessions=%+v total=%d, want 3", page.Sessions, page.Total)
	}
	for i, session := range page.Sessions {
		if !session.JoinTime.Equal(want[i]) {
			var got []string
			for _, listed := range page.Sessions {
				got = append(got, listed.JoinTime.UTC().Format(time.RFC3339))
			}
			t.Fatalf("session history order = %v, want newest first by instant", got)
		}
	}
}

// Some zones start DST at midnight, so that midnight does not exist. Day
// buckets were built by shifting the first instant: in Asia/Beirut (DST from
// Sun 2026-03-29 00:00) two buckets overlapped by an hour and a session in
// it was counted twice; in America/Santiago (DST from Sun 2026-09-06 00:00)
// a bucket was missing an hour, 09-05 was listed twice, 09-06 not at all, and
// a session on 09-06 was lost.
func TestTrendDayBucketsWhenDaylightSavingTimeStartsAtMidnight(t *testing.T) {
	for _, tc := range []struct {
		zone, now, join, leave string
		wantDates              []string
		want                   map[string]int
	}{
		{
			// 2026-03-30 00:10 .. 00:50 local (+03:00).
			zone: "Asia/Beirut", now: "2026-04-01T09:00:00Z", join: "2026-03-29T21:10:00Z", leave: "2026-03-29T21:50:00Z",
			wantDates: []string{"2026-03-26", "2026-03-27", "2026-03-28", "2026-03-29", "2026-03-30", "2026-03-31", "2026-04-01"},
			want:      map[string]int{"2026-03-30": 40 * 60},
		},
		{
			// 2026-09-06 23:10 .. 23:50 local (-03:00).
			zone: "America/Santiago", now: "2026-09-09T15:00:00Z", join: "2026-09-07T02:10:00Z", leave: "2026-09-07T02:50:00Z",
			wantDates: []string{"2026-09-03", "2026-09-04", "2026-09-05", "2026-09-06", "2026-09-07", "2026-09-08", "2026-09-09"},
			want:      map[string]int{"2026-09-06": 40 * 60},
		},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			setupLivePlayerStatsContractDB(t)
			pinServerLocal(t, time.UTC)
			now, err := time.Parse(time.RFC3339, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			pinStatsClock(t, now)
			room := createLivePlayerStatsRoom(t, "dst-midnight-room")
			playerID := insertStatsTimePlayer(t, "Midnight", room.ID)
			insertRawStatsSession(t, playerID, room.ID, tc.join, tc.leave)

			trend := getStatsTrend(t, "range=7d&granularity=day&tz="+url.QueryEscape(tc.zone))
			if strings.Join(trend.Dates, ",") != strings.Join(tc.wantDates, ",") {
				t.Fatalf("dates=%v, want %v", trend.Dates, tc.wantDates)
			}
			assertTrendBuckets(t, trend, tc.want)
		})
	}
}

// Day, week and month buckets are contiguous, start on their own local date
// and carry distinct labels in every zone, for every "now" of a year,
// including zones whose clocks change at midnight.
func TestTrendCalendarBucketsAreContiguousAcrossClockChanges(t *testing.T) {
	zones := []string{"Asia/Beirut", "America/Santiago", "Africa/Cairo", "America/Havana",
		"Asia/Tehran", "America/Sao_Paulo", "America/Asuncion", "Asia/Gaza", "America/New_York", "Asia/Shanghai"}
	for _, zoneName := range zones {
		zone, err := time.LoadLocation(zoneName)
		if err != nil {
			t.Fatalf("load %s: %v", zoneName, err)
		}
		for _, year := range []int{2016, 2021, 2026} {
			for day := 0; day < 366; day += 2 {
				now := time.Date(year, time.January, 1, 12, 0, 0, 0, time.UTC).AddDate(0, 0, day).In(zone)
				for _, request := range [][2]string{{"30d", "day"}, {"12w", "week"}, {"12m", "month"}} {
					_, granularity, starts := buildTrendBuckets(now, request[0], request[1], "")
					labels := make(map[string]bool, len(starts))
					for i, start := range starts {
						label := formatTrendBucket(start, granularity)
						if labels[label] {
							t.Fatalf("%s now=%s %s: duplicate label %s", zoneName, now, granularity, label)
						}
						labels[label] = true
						start = start.In(zone)
						if before := start.Add(-time.Second).In(zone); before.Year() == start.Year() && before.YearDay() == start.YearDay() {
							t.Fatalf("%s now=%s %s: bucket %s does not start its local date", zoneName, now, granularity, start)
						}
						if i+1 < len(starts) && !nextTrendBucket(start, granularity).Equal(starts[i+1]) {
							t.Fatalf("%s now=%s %s: bucket %s ends at %s, next starts at %s", zoneName, now, granularity,
								start, nextTrendBucket(start, granularity), starts[i+1])
						}
					}
					if last := starts[len(starts)-1]; last.After(now) || !nextTrendBucket(last, granularity).After(now) {
						t.Fatalf("%s now=%s %s: last bucket %s does not contain now", zoneName, now, granularity, last)
					}
				}
			}
		}
	}
}

// Hour buckets across the spring-forward gap are contiguous real hours: the
// local 02:00 hour does not exist.
func TestTrendHourBucketsAcrossSpringForward(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	pinServerLocal(t, time.UTC)
	// 2026-03-08 08:00 EDT.
	pinStatsClock(t, time.Date(2026, time.March, 8, 12, 0, 0, 0, time.UTC))
	room := createLivePlayerStatsRoom(t, "dst-hour-room")
	playerID := insertStatsTimePlayer(t, "Gap", room.ID)
	// 01:30 EST .. 03:30 EDT is one real hour.
	insertRawStatsSession(t, playerID, room.ID, "2026-03-08T06:30:00Z", "2026-03-08T07:30:00Z")

	trend := getStatsTrend(t, "range=24h&granularity=hour&tz="+url.QueryEscape("America/New_York"))
	if len(trend.Dates) != 24 {
		t.Fatalf("dates=%v, want 24 hour buckets", trend.Dates)
	}
	seen := make(map[string]bool)
	for _, label := range trend.Dates {
		if seen[label] {
			t.Fatalf("duplicate hour bucket %s in %v", label, trend.Dates)
		}
		seen[label] = true
	}
	if seen["2026-03-08 02:00"] {
		t.Fatalf("nonexistent local hour 02:00 listed: %v", trend.Dates)
	}
	if last := trend.Dates[len(trend.Dates)-1]; last != "2026-03-08 08:00" {
		t.Fatalf("last bucket=%s, want 2026-03-08 08:00", last)
	}
	assertTrendBuckets(t, trend, map[string]int{"2026-03-08 01:00": 30 * 60, "2026-03-08 03:00": 30 * 60})
}

// Hour buckets start on the local hour also in zones with a half-hour offset.
func TestTrendHourBucketsAlignToLocalHourInHalfHourZone(t *testing.T) {
	setupLivePlayerStatsContractDB(t)
	pinServerLocal(t, time.UTC)
	// 15:37 in Kolkata (+05:30).
	pinStatsClock(t, time.Date(2026, time.January, 2, 10, 7, 0, 0, time.UTC))
	room := createLivePlayerStatsRoom(t, "half-hour-room")
	playerID := insertStatsTimePlayer(t, "Kolkata", room.ID)
	// 15:05 .. 15:25 local.
	insertRawStatsSession(t, playerID, room.ID, "2026-01-02T09:35:00Z", "2026-01-02T09:55:00Z")

	trend := getStatsTrend(t, "range=24h&granularity=hour&tz="+url.QueryEscape("Asia/Kolkata"))
	if last := trend.Dates[len(trend.Dates)-1]; last != "2026-01-02 15:00" {
		t.Fatalf("last bucket=%s, want 2026-01-02 15:00", last)
	}
	assertTrendBuckets(t, trend, map[string]int{"2026-01-02 15:00": 20 * 60})
}

// The per-bucket fast path must count exactly what summarizeActivity counts
// for each bucket on its own.
func TestSummarizeTrendBucketsMatchesPerBucketActivity(t *testing.T) {
	base := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	now := base.Add(48 * time.Hour).Add(-17 * time.Minute)
	starts := make([]time.Time, 0, 48)
	ends := make([]time.Time, 0, 48)
	for hour := 0; hour < 48; hour++ {
		start := base.Add(time.Duration(hour) * time.Hour)
		end := start.Add(time.Hour)
		if end.After(now) {
			end = now
		}
		starts, ends = append(starts, start), append(ends, end)
	}
	seed := uint32(20261218)
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	sessions := make([]statsSession, 0, 300)
	for i := 0; i < 300; i++ {
		join := base.Add(time.Duration(next(52*60)-120) * time.Minute).Add(time.Duration(next(60)) * time.Second)
		session := statsSession{playerID: next(12), joinTime: join, open: next(5) == 0}
		if !session.open {
			session.leaveTime = join.Add(time.Duration(next(6*60)) * time.Minute)
		}
		sessions = append(sessions, session)
	}

	active, playTime := summarizeTrendBuckets(sessions, starts, ends)
	for i := range starts {
		wantActive, wantPlayTime := summarizeActivity(sessions, starts[i], ends[i])
		if active[i] != wantActive || playTime[i] != wantPlayTime {
			t.Fatalf("bucket %d (%s): active=%d playtime=%d, want %d/%d", i, starts[i], active[i], playTime[i], wantActive, wantPlayTime)
		}
	}
}

func TestResolveStatsLocation(t *testing.T) {
	pinServerLocal(t, time.FixedZone("QA+03", 3*60*60))
	for _, tc := range []struct {
		name, tz, offset string
		wantName         string
		wantOffset       int
	}{
		{name: "IANA", tz: "Asia/Shanghai", wantName: "Asia/Shanghai", wantOffset: 8 * 60 * 60},
		{name: "IANA with surrounding spaces", tz: " Europe/Berlin ", wantName: "Europe/Berlin", wantOffset: 60 * 60},
		{name: "UTC", tz: "UTC", wantName: "UTC"},
		{name: "offset east", offset: "345", wantOffset: 345 * 60},
		{name: "offset west", offset: "-210", wantOffset: -210 * 60},
		{name: "empty", wantName: "QA+03", wantOffset: 3 * 60 * 60},
		{name: "Local is the server zone", tz: "Local", wantName: "QA+03", wantOffset: 3 * 60 * 60},
		{name: "absolute path", tz: "/etc/localtime", wantName: "QA+03", wantOffset: 3 * 60 * 60},
		{name: "backslash", tz: `Asia\Shanghai`, wantName: "QA+03", wantOffset: 3 * 60 * 60},
		{name: "offset too large", offset: "841", wantName: "QA+03", wantOffset: 3 * 60 * 60},
		{name: "fractional offset", offset: "60.5", wantName: "QA+03", wantOffset: 3 * 60 * 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			location := resolveStatsLocation(tc.tz, tc.offset)
			instant := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC).In(location)
			name, offset := instant.Zone()
			if offset != tc.wantOffset {
				t.Fatalf("offset=%d, want %d (location %s)", offset, tc.wantOffset, location)
			}
			if tc.wantName != "" && location.String() != tc.wantName && name != tc.wantName {
				t.Fatalf("location=%s zone=%s, want %s", location, name, tc.wantName)
			}
		})
	}
}
