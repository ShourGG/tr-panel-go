package services

import (
	"bufio"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/storage"
	"terraria-panel/utils"
)

// arrivalRoomLog is a room log written by the test together with the time
// each line reached the panel, the way utils.Process records it.
type arrivalRoomLog struct {
	path     string
	size     int64
	arrivals map[int64]time.Time
}

func newArrivalLogMonitorFixture(t *testing.T, serverType string) (*logMonitorLineFixture, *models.Room, *arrivalRoomLog) {
	t.Helper()
	fixture := newLogMonitorLineFixture(t, serverType, 1)
	oldLogsDir := config.LogsDir
	config.LogsDir = t.TempDir()
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
	room := fixture.rooms[0]
	roomLog := &arrivalRoomLog{path: config.RoomLogFile(room.ID), arrivals: make(map[int64]time.Time)}
	if err := os.WriteFile(roomLog.path, nil, 0644); err != nil {
		t.Fatalf("create room log: %v", err)
	}
	monitor := fixture.monitor
	monitor.roomRuntimeActive = func(*models.Room) bool { return true }
	monitor.roomRuntimeGeneration = func(*models.Room) uint64 { return 1 }
	monitor.roomRuntimeLineArrivals = func(*models.Room) func(int64) (time.Time, bool) {
		return func(end int64) (time.Time, bool) {
			at, known := roomLog.arrivals[end]
			return at, known
		}
	}
	return fixture, room, roomLog
}

func (roomLog *arrivalRoomLog) write(t *testing.T, line string, arrivedAt time.Time) {
	t.Helper()
	file, err := os.OpenFile(roomLog.path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open room log: %v", err)
	}
	defer file.Close()
	text := "[STDOUT] " + line + "\n"
	if _, err := file.WriteString(text); err != nil {
		t.Fatalf("append room log: %v", err)
	}
	roomLog.size += int64(len(text))
	roomLog.arrivals[roomLog.size] = arrivedAt
}

type loggedSession struct {
	playerName string
	ip         string
	joinTime   time.Time
	leaveTime  sql.NullTime
	duration   int
}

func readLoggedSessions(t *testing.T, fixture *logMonitorLineFixture) []loggedSession {
	t.Helper()
	rows, err := fixture.monitor.db.Query(`
		SELECT p.name, COALESCE(s.ip_address, ''), s.join_time, s.leave_time, COALESCE(s.duration, 0)
		FROM player_sessions s JOIN players p ON p.id = s.player_id
		ORDER BY s.id
	`)
	if err != nil {
		t.Fatalf("read sessions: %v", err)
	}
	defer rows.Close()
	var sessions []loggedSession
	for rows.Next() {
		var session loggedSession
		if err := rows.Scan(&session.playerName, &session.ip, &session.joinTime, &session.leaveTime, &session.duration); err != nil {
			t.Fatalf("scan session: %v", err)
		}
		sessions = append(sessions, session)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate sessions: %v", err)
	}
	return sessions
}

// L4 + L5: the vanilla zh-CN sequence connecting (with address) -> join ->
// leave, read by one poll long after it happened, gives one player with the
// connection's address and one session dated by when the lines arrived.
func TestVanillaChineseConnectJoinLeaveIsDatedByLineArrival(t *testing.T) {
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	connectedAt := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	joinedAt := connectedAt.Add(2 * time.Second)
	leftAt := joinedAt.Add(10 * time.Minute)
	roomLog.write(t, "127.0.0.1:40056正在连接……", connectedAt.Add(-time.Second))
	roomLog.write(t, "127.0.0.1:40056断开了连接……", connectedAt.Add(-time.Second))
	roomLog.write(t, "203.0.113.9:5000正在连接……", connectedAt)
	roomLog.write(t, "玩家甲已加入。", joinedAt)
	roomLog.write(t, "本次跨平台会话的自动端口转发失败。主机需启用 UPnP 路由。", joinedAt.Add(time.Second))
	roomLog.write(t, "玩家甲已离开。", leftAt)

	fixture.monitor.processRoomLog(room)

	if got := fixture.playerRows(t); len(got) != 1 || got["玩家甲"] != leftAfterOneSession("203.0.113.9") {
		t.Fatalf("players=%+v, want only 玩家甲 offline with 203.0.113.9 and one closed session", got)
	}
	sessions := readLoggedSessions(t, fixture)
	if len(sessions) != 1 {
		t.Fatalf("sessions=%+v, want exactly one", sessions)
	}
	session := sessions[0]
	if session.ip != "203.0.113.9" || !session.joinTime.Equal(joinedAt) || !session.leaveTime.Valid ||
		!session.leaveTime.Time.Equal(leftAt) || session.duration != 600 {
		t.Fatalf("session=%+v, want 203.0.113.9 joined %s left %s duration 600", session, joinedAt, leftAt)
	}

	var loginCount, totalPlayTime int
	var firstSeen, lastLogin, lastLogout time.Time
	if err := fixture.monitor.db.QueryRow(`
		SELECT st.login_count, st.total_play_time, st.first_seen, st.last_login_time, st.last_logout_time
		FROM player_stats st JOIN players p ON p.id = st.player_id WHERE p.name = ?
	`, "玩家甲").Scan(&loginCount, &totalPlayTime, &firstSeen, &lastLogin, &lastLogout); err != nil {
		t.Fatalf("read player stats: %v", err)
	}
	if loginCount != 1 || totalPlayTime != 600 || !firstSeen.Equal(joinedAt) ||
		!lastLogin.Equal(joinedAt) || !lastLogout.Equal(leftAt) {
		t.Fatalf("stats login=%d total=%d first=%s login=%s logout=%s, want 1/600/%s/%s/%s",
			loginCount, totalPlayTime, firstSeen, lastLogin, lastLogout, joinedAt, joinedAt, leftAt)
	}
}

// L5: without a recorded arrival (an older or wrapped writer) the monitor
// keeps the previous behaviour and dates the event when it reads the line.
func TestLineWithoutRecordedArrivalIsDatedWhenRead(t *testing.T) {
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	fixture.monitor.roomRuntimeLineArrivals = func(*models.Room) func(int64) (time.Time, bool) { return nil }
	roomLog.write(t, "Alice has joined.", time.Time{})
	before := time.Now()
	fixture.monitor.processRoomLog(room)
	sessions := readLoggedSessions(t, fixture)
	if len(sessions) != 1 || sessions[0].joinTime.Before(before.Add(-time.Second)) {
		t.Fatalf("sessions=%+v, want one session dated at the read (after %s)", sessions, before)
	}
}

// A poll can catch a line the server is still writing. Only whole lines are
// consumed, so the line is read again complete by the next poll instead of
// being split into two halves that both fail to parse.
func TestLogMonitorReadsOnlyWholeLines(t *testing.T) {
	fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
	file, err := os.OpenFile(roomLog.path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open room log: %v", err)
	}
	defer file.Close()
	if _, err := file.WriteString("[STDOUT] Alice Smith has jo"); err != nil {
		t.Fatalf("write partial line: %v", err)
	}
	fixture.monitor.processRoomLog(room)
	if _, err := file.WriteString("ined.\n"); err != nil {
		t.Fatalf("finish line: %v", err)
	}
	fixture.monitor.processRoomLog(room)
	if got := fixture.playerRows(t); got["Alice Smith"] != online("") || len(got) != 1 {
		t.Fatalf("players=%+v, want Alice Smith online from the completed line", got)
	}
}

// L6: entries for sockets that closed without a line (servers before 1.4.6
// print none) expire, and the queue is bounded.
func TestPendingConnectionsAreBoundedByAgeAndCount(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "tshock", 1)
	room := fixture.rooms[0]
	monitor := fixture.monitor
	start := time.Now().Add(-time.Hour).Truncate(time.Second)

	// A scanner connects and disappears; a player connects four minutes later.
	monitor.parseRoomLineAt("[STDOUT] 198.51.100.1:1000正在连接……", room.ID, room.ServerType, start)
	monitor.parseRoomLineAt("[STDOUT] 203.0.113.2:2000正在连接……", room.ID, room.ServerType, start.Add(4*time.Minute))
	monitor.parseRoomLineAt("[STDOUT] 玩家甲进入了游戏。", room.ID, room.ServerType, start.Add(4*time.Minute+5*time.Second))
	// Typing a password for two minutes still joins with the own address.
	monitor.parseRoomLineAt("[STDOUT] 203.0.113.3:3000正在连接……", room.ID, room.ServerType, start.Add(10*time.Minute))
	monitor.parseRoomLineAt("[STDOUT] 玩家乙进入了游戏。", room.ID, room.ServerType, start.Add(12*time.Minute))
	got := fixture.playerRows(t)
	if got["玩家甲"].ip != "203.0.113.2" || got["玩家乙"].ip != "203.0.113.3" {
		t.Fatalf("players=%+v, want 玩家甲 203.0.113.2 and 玩家乙 203.0.113.3", got)
	}

	burst := start.Add(20 * time.Minute)
	for index := 0; index < pendingPlayerConnectionLimit+8; index++ {
		monitor.parseRoomLineAt(fmt.Sprintf("[STDOUT] 198.51.100.%d:4000正在连接……", index+1), room.ID, room.ServerType, burst.Add(time.Duration(index)*time.Second))
	}
	monitor.mu.RLock()
	pending := append([]pendingPlayerConnection(nil), monitor.pendingPlayerIPs[room.ID]...)
	monitor.mu.RUnlock()
	if len(pending) != pendingPlayerConnectionLimit || pending[0].ip != "198.51.100.9" {
		t.Fatalf("pending=%d first=%+v, want the newest %d (from 198.51.100.9)", len(pending), pending, pendingPlayerConnectionLimit)
	}
	monitor.parseRoomLineAt("[STDOUT] 玩家丙进入了游戏。", room.ID, room.ServerType, burst.Add(pendingPlayerConnectionMaxAge+time.Hour))
	monitor.mu.RLock()
	_, stillPending := monitor.pendingPlayerIPs[room.ID]
	monitor.mu.RUnlock()
	if stillPending || fixture.playerRows(t)["玩家丙"].ip != "" {
		t.Fatalf("expired connections were handed out: pending=%v players=%+v", stillPending, fixture.playerRows(t))
	}
}

const logMonitorArrivalHelperEnv = "GO_WANT_LOG_MONITOR_ARRIVAL_HELPER"

// TestLogMonitorArrivalHelper plays a vanilla zh-CN server: one player
// connects, joins, stays three seconds and leaves. It then waits for "exit".
func TestLogMonitorArrivalHelper(t *testing.T) {
	if os.Getenv(logMonitorArrivalHelperEnv) != "1" {
		return
	}
	fmt.Println("203.0.113.9:5000正在连接……")
	fmt.Println("玩家甲已加入。")
	time.Sleep(3 * time.Second)
	fmt.Println("玩家甲已离开。")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if strings.EqualFold(strings.TrimSpace(scanner.Text()), "exit") {
			return
		}
	}
}

// L5 end to end: a real child writes through the process pipe reader into
// the room log. The monitor reads join and leave in a single late poll, as
// it does whenever both happen between two polls or the poll is delayed, and
// the session still lasts as long as the player stayed.
func TestLogMonitorDatesRealProcessOutputByArrival(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 1)
	room := fixture.rooms[0]
	oldLogsDir := config.LogsDir
	config.LogsDir = t.TempDir()
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
	logPath := config.RoomLogFile(room.ID)
	logWriter, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create room log: %v", err)
	}
	process, err := utils.StartProcess(
		room.ID,
		os.Args[0],
		[]string{"-test.run=^TestLogMonitorArrivalHelper$", "--"},
		"",
		map[string]string{logMonitorArrivalHelperEnv: "1"},
		logWriter,
		"vanilla",
	)
	if err != nil {
		_ = logWriter.Close()
		t.Fatalf("start log helper: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(room.ID); exists && current == process {
			_ = utils.StopProcess(room.ID)
		}
	})
	roomStore := storage.NewSQLiteRoomStorage(fixture.monitor.db)
	if err := roomStore.UpdateStatusWithGeneration(room.ID, "running", process.GetPID(), process.Generation()); err != nil {
		t.Fatalf("persist runtime identity: %v", err)
	}

	deadline := time.Now().Add(30 * time.Second)
	for {
		content, _ := os.ReadFile(logPath)
		if strings.Contains(string(content), "玩家甲已离开。\n") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper output did not reach the room log: %q", content)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond)
	readAt := time.Now()
	persisted, err := roomStore.GetByID(room.ID)
	if err != nil || persisted == nil {
		t.Fatalf("load room: %#v %v", persisted, err)
	}
	fixture.monitor.processRoomLog(persisted)

	sessions := readLoggedSessions(t, fixture)
	if len(sessions) != 1 {
		t.Fatalf("sessions=%+v, want one", sessions)
	}
	session := sessions[0]
	if session.ip != "203.0.113.9" || !session.leaveTime.Valid {
		t.Fatalf("session=%+v, want a closed session from 203.0.113.9", session)
	}
	if session.duration < 2 || session.duration > 10 {
		t.Fatalf("duration=%d, want about the 3 seconds the player stayed, not the time between reads", session.duration)
	}
	if !session.leaveTime.Time.Before(readAt.Add(-time.Second)) {
		t.Fatalf("leave=%s, want the time the leave line arrived, before the read at %s", session.leaveTime.Time, readAt)
	}
}
