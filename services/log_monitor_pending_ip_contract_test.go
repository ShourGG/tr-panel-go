package services

import (
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"terraria-panel/models"
)

type timedRoomLine struct {
	line  string
	after time.Duration
}

// feedTimed applies room log lines, each `after` later than the previous.
func (fixture *logMonitorLineFixture) feedTimed(room *models.Room, start time.Time, lines ...timedRoomLine) {
	at := start
	for _, line := range lines {
		at = at.Add(line.after)
		fixture.monitor.parseRoomLineAt(line.line, room.ID, room.ServerType, at)
	}
}

func (fixture *logMonitorLineFixture) sessionIPs(t *testing.T) map[string][]string {
	t.Helper()
	ips := make(map[string][]string)
	for _, session := range readLoggedSessions(t, fixture) {
		ips[session.playerName] = append(ips[session.playerName], session.ip)
	}
	return ips
}

// L2: a join gets an address only from a single waiting socket or from
// waiting sockets that agree; otherwise it gets "" until exact evidence
// proves the address.
func TestJoinAddressIsNeverGuessed(t *testing.T) {
	testCases := []struct {
		name         string
		serverType   string
		tshock       tshockJoinAnnouncements
		lines        []timedRoomLine
		want         map[string]logMonitorPlayerRow
		wantSessions map[string][]string
		wantPending  []string
	}{
		{
			// P1, the QA sequence P2-concurrent: Holder on .29 never joins.
			name:       "P1 a stuck socket's close line resolves the join, the next join gets its own address",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 127.0.0.29:50261正在连接……", 0},
				{"[STDOUT] 127.0.0.30:60597正在连接……", 100 * time.Millisecond},
				{"[STDOUT] P2Concurrent已加入。", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"P2Concurrent": online("")},
			wantSessions: map[string][]string{"P2Concurrent": {""}},
			wantPending:  []string{"127.0.0.29:50261", "127.0.0.30:60597"},
		},
		{
			name:       "P1 continued",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 127.0.0.29:50261正在连接……", 0},
				{"[STDOUT] 127.0.0.30:60597正在连接……", 100 * time.Millisecond},
				{"[STDOUT] P2Concurrent已加入。", time.Second},
				{"[STDOUT] 127.0.0.29:50261断开了连接……", 11 * time.Second},
				{"[STDOUT] 127.0.0.31:38361正在连接……", 2 * time.Second},
				{"[STDOUT] P2Next已加入。", time.Second},
			},
			want: map[string]logMonitorPlayerRow{
				"P2Concurrent": online("127.0.0.30"),
				"P2Next":       online("127.0.0.31"),
			},
			wantSessions: map[string][]string{"P2Concurrent": {"127.0.0.30"}, "P2Next": {"127.0.0.31"}},
		},
		{
			name:       "P2 two waiting sockets from one address give that address at once",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 203.0.113.5:1正在连接……", 0},
				{"[STDOUT] 203.0.113.5:2正在连接……", time.Second},
				{"[STDOUT] 玩家甲已加入。", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"玩家甲": online("203.0.113.5")},
			wantSessions: map[string][]string{"玩家甲": {"203.0.113.5"}},
			wantPending:  []string{"203.0.113.5:1", "203.0.113.5:2"},
		},
		{
			name:       "P2 a later close line of one port uses up the other",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 203.0.113.5:1正在连接……", 0},
				{"[STDOUT] 203.0.113.5:2正在连接……", time.Second},
				{"[STDOUT] 玩家甲已加入。", time.Second},
				{"[STDOUT] 203.0.113.5:1断开了连接……", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"玩家甲": online("203.0.113.5")},
			wantSessions: map[string][]string{"玩家甲": {"203.0.113.5"}},
		},
		{
			name:       "P3 two joins over two sockets from different addresses saturate them",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 198.51.100.1:1000正在连接……", 0},
				{"[STDOUT] 203.0.113.2:2000正在连接……", 50 * time.Millisecond},
				{"[STDOUT] A已加入。", time.Second},
				{"[STDOUT] B已加入。", 50 * time.Millisecond},
				{"[STDOUT] 192.0.2.3:3000正在连接……", 10 * time.Second},
				{"[STDOUT] C已加入。", time.Second},
			},
			want: map[string]logMonitorPlayerRow{
				"A": online(""),
				"B": online(""),
				"C": online("192.0.2.3"),
			},
			wantSessions: map[string][]string{"A": {""}, "B": {""}, "C": {"192.0.2.3"}},
		},
		{
			// P4: the kick prints the boot line with the kicked player's
			// endpoint, then the leave; neither says which waiting socket
			// was the player's.
			name:       "P4 a kick drops the endpoint and infers no address",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 198.51.100.1:1000正在连接……", 0},
				{"[STDOUT] 203.0.113.2:2000正在连接……", time.Second},
				{"[STDOUT] kickme已加入。", time.Second},
				{"[STDOUT] 203.0.113.2:2000已被踢出：已从服务器踢出。", 10 * time.Second},
				{"[STDOUT] kickme已离开。", 10 * time.Millisecond},
			},
			want:         map[string]logMonitorPlayerRow{"kickme": leftAfterOneSession("")},
			wantSessions: map[string][]string{"kickme": {""}},
			wantPending:  []string{"198.51.100.1:1000"},
		},
		{
			// P5: X joins over {a, b} and leaves; Y's own socket c and the
			// stuck b wait (a expired). b's close line resolves Y, whose
			// session is open, but not X, whose session has ended.
			name:       "P5 a close line only resolves joins whose session is open",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 198.51.100.1:1000正在连接……", 0},
				{"[STDOUT] 198.51.100.2:2000正在连接……", 2 * time.Minute},
				{"[STDOUT] X已加入。", time.Second},
				{"[STDOUT] X已离开。", 10 * time.Second},
				{"[STDOUT] 203.0.113.3:3000正在连接……", 50 * time.Second},
				{"[STDOUT] Y已加入。", time.Second},
				{"[STDOUT] 198.51.100.2:2000断开了连接……", 30 * time.Second},
			},
			want: map[string]logMonitorPlayerRow{
				"X": leftAfterOneSession(""),
				"Y": online("203.0.113.3"),
			},
			wantSessions: map[string][]string{"X": {""}, "Y": {"203.0.113.3"}},
		},
		{
			name:       "P6 TShock address line resolves the join and keeps the stale socket pending",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines: []timedRoomLine{
				{"[STDOUT] 198.51.100.1:1000 is connecting...", 0},
				{"[STDOUT] 203.0.113.5:5000 is connecting...", time.Second},
				{"[STDOUT] Bob has joined.", time.Second},
				{"[STDOUT] Bob has joined. IP: 203.0.113.5", time.Millisecond},
			},
			want:         map[string]logMonitorPlayerRow{"Bob": online("203.0.113.5")},
			wantSessions: map[string][]string{"Bob": {"203.0.113.5"}},
			wantPending:  []string{"198.51.100.1:1000"},
		},
		{
			// The entry is never handed out on its own. One join over one
			// socket saturates it, so it leaves the pending list.
			name:       "P8 the only waiting socket comes from an Uncertain line",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT?] 6.6.6.6:1正在连接……", 0},
				{"[STDOUT] 玩家甲已加入。", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"玩家甲": online("")},
			wantSessions: map[string][]string{"玩家甲": {""}},
		},
		{
			name:       "P8 an Uncertain socket from another address makes the join ambiguous",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 203.0.113.9:5000正在连接……", 0},
				{"[STDOUT?] 6.6.6.6:1正在连接……", time.Millisecond},
				{"[STDOUT] 玩家甲已加入。", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"玩家甲": online("")},
			wantSessions: map[string][]string{"玩家甲": {""}},
			wantPending:  []string{"203.0.113.9:5000", "6.6.6.6:1?"},
		},
		{
			name:       "P8 an Uncertain socket from the same address does not hide it",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 203.0.113.9:5000正在连接……", 0},
				{"[STDOUT?] 203.0.113.9:6000正在连接……", time.Millisecond},
				{"[STDOUT] 玩家甲已加入。", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"玩家甲": online("203.0.113.9")},
			wantSessions: map[string][]string{"玩家甲": {"203.0.113.9"}},
			wantPending:  []string{"203.0.113.9:5000", "203.0.113.9:6000?"},
		},
		{
			// alice's leave was parked, so her session is open although her
			// socket .1:5000 has closed; the same endpoint then reconnects.
			// That proves nothing about which socket was alice's.
			name:       "P11 a reused endpoint does not resolve a join whose leave is parked",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 198.51.100.1:5000正在连接……", 0},
				{"[STDOUT] 203.0.113.2:6000正在连接……", time.Second},
				{"[STDOUT] alice已加入。", time.Second},
				{"[STDOUT?] alice已离开。", time.Minute},
				{"[STDOUT] 198.51.100.1:5000正在连接……", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"alice": online("")},
			wantSessions: map[string][]string{"alice": {""}},
			wantPending:  []string{"203.0.113.2:6000", "198.51.100.1:5000"},
		},
		{
			name:       "P11 the reused endpoint's close line is about the new socket only",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 198.51.100.1:5000正在连接……", 0},
				{"[STDOUT] 203.0.113.2:6000正在连接……", time.Second},
				{"[STDOUT] alice已加入。", time.Second},
				{"[STDOUT?] alice已离开。", time.Minute},
				{"[STDOUT?] 198.51.100.1:5000正在连接……", time.Second},
				{"[STDOUT] 198.51.100.1:5000正在连接……", time.Second},
				{"[STDOUT] 198.51.100.1:5000断开了连接……", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"alice": online("")},
			wantSessions: map[string][]string{"alice": {""}},
			wantPending:  []string{"203.0.113.2:6000"},
		},
		{
			name:       "P11 the close line of the stuck socket still resolves the join",
			serverType: "vanilla",
			lines: []timedRoomLine{
				{"[STDOUT] 198.51.100.1:5000正在连接……", 0},
				{"[STDOUT] 203.0.113.2:6000正在连接……", time.Second},
				{"[STDOUT] alice已加入。", time.Second},
				{"[STDOUT?] alice已离开。", time.Minute},
				{"[STDOUT] 198.51.100.1:5000正在连接……", time.Second},
				{"[STDOUT] 203.0.113.2:6000断开了连接……", time.Second},
			},
			want:         map[string]logMonitorPlayerRow{"alice": online("198.51.100.1")},
			wantSessions: map[string][]string{"alice": {"198.51.100.1"}},
			wantPending:  []string{"198.51.100.1:5000"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newLogMonitorLineFixture(t, testCase.serverType, 1)
			room := fixture.rooms[0]
			writeRoomTShockConfig(t, room.ID, testCase.tshock)
			fixture.feedTimed(room, testBaseTime(), testCase.lines...)
			if got := fixture.playerRows(t); !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("players=%+v, want %+v", got, testCase.want)
			}
			if got := fixture.sessionIPs(t); !reflect.DeepEqual(got, testCase.wantSessions) {
				t.Fatalf("session addresses=%v, want %v", got, testCase.wantSessions)
			}
			if got := pendingEndpoints(fixture.pending(room)); len(got) != len(testCase.wantPending) || (len(got) > 0 && !reflect.DeepEqual(got, testCase.wantPending)) {
				t.Fatalf("pending=%v, want %v", got, testCase.wantPending)
			}
		})
	}
}

// A retroactive address only updates players.ip when the session is the
// player's newest; "" never overwrites it.
func TestRetroactiveAddressKeepsTheNewestPlayerAddress(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 1)
	room := fixture.rooms[0]
	fixture.feedTimed(room, testBaseTime(),
		timedRoomLine{"[STDOUT] 203.0.113.7:7000正在连接……", 0},
		timedRoomLine{"[STDOUT] 玩家甲已加入。", time.Second},
		timedRoomLine{"[STDOUT] 玩家甲已离开。", time.Minute},
		// The second stay is ambiguous; the stored address stays .7.
		timedRoomLine{"[STDOUT] 198.51.100.1:1000正在连接……", time.Second},
		timedRoomLine{"[STDOUT] 203.0.113.8:8000正在连接……", time.Second},
		timedRoomLine{"[STDOUT] 玩家甲已加入。", time.Second},
	)
	if got := fixture.playerRows(t)["玩家甲"]; got.ip != "203.0.113.7" || got.open != 1 {
		t.Fatalf("player=%+v, want the last known address 203.0.113.7 while the new stay is ambiguous", got)
	}
	fixture.feedTimed(room, testBaseTime().Add(10*time.Minute),
		timedRoomLine{"[STDOUT] 198.51.100.1:1000断开了连接……", 0},
	)
	if got := fixture.playerRows(t)["玩家甲"]; got.ip != "203.0.113.8" {
		t.Fatalf("player=%+v, want the resolved address of the newest session", got)
	}
	if got := fixture.sessionIPs(t)["玩家甲"]; !reflect.DeepEqual(got, []string{"203.0.113.7", "203.0.113.8"}) {
		t.Fatalf("session addresses=%v", got)
	}
}

// P7, the eviction guard: a flood of waiting sockets that pushes a joiner's
// own entry out of the pending list must not leave only the attacker's
// address for the join.
func TestPendingFloodCannotLendAnAddress(t *testing.T) {
	testCases := []struct {
		name          string
		victimFirst   bool
		floodAddress  func(int) string
		wantGuardOnly bool
	}{
		{name: "33 sockets from one address, then the victim", floodAddress: func(int) string { return "198.51.100.66" }},
		{name: "the victim, then 33 sockets from one address", victimFirst: true, floodAddress: func(int) string { return "198.51.100.66" }},
		{name: "33 sockets from many addresses, then the victim", floodAddress: func(index int) string { return fmt.Sprintf("198.51.100.%d", index+1) }},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newLogMonitorLineFixture(t, "vanilla", 1)
			room := fixture.rooms[0]
			var lines []timedRoomLine
			victim := timedRoomLine{"[STDOUT] 203.0.113.9:5000正在连接……", time.Second}
			if testCase.victimFirst {
				lines = append(lines, victim)
			}
			for index := 0; index < pendingPlayerConnectionLimit+1; index++ {
				lines = append(lines, timedRoomLine{fmt.Sprintf("[STDOUT] %s:%d正在连接……", testCase.floodAddress(index), 10000+index), time.Second})
			}
			if !testCase.victimFirst {
				lines = append(lines, victim)
			}
			lines = append(lines, timedRoomLine{"[STDOUT] Victim已加入。", time.Second})
			fixture.feedTimed(room, testBaseTime(), lines...)
			if got := fixture.playerRows(t)["Victim"]; got != online("") {
				t.Fatalf("Victim=%+v, want online without an address", got)
			}
		})
	}

	t.Run("the guard ends after the age limit", func(t *testing.T) {
		fixture := newLogMonitorLineFixture(t, "vanilla", 1)
		room := fixture.rooms[0]
		var lines []timedRoomLine
		for index := 0; index < pendingPlayerConnectionLimit+1; index++ {
			lines = append(lines, timedRoomLine{fmt.Sprintf("[STDOUT] 198.51.100.66:%d正在连接……", 10000+index), time.Millisecond})
		}
		lines = append(lines,
			timedRoomLine{"[STDOUT] 203.0.113.9:5000正在连接……", pendingPlayerConnectionMaxAge + time.Second},
			timedRoomLine{"[STDOUT] Later已加入。", time.Second},
		)
		fixture.feedTimed(room, testBaseTime(), lines...)
		if got := fixture.playerRows(t)["Later"]; got != online("203.0.113.9") {
			t.Fatalf("Later=%+v, want its own address once the flood expired", got)
		}
	})
}

// P10: a simulated server with known socket ownership. Sockets connect,
// wait (some forever, some typing a password), join, leave, close before
// joining with or without a close line, get booted or kicked, and players
// inject Uncertain connection, close and boot lines. In half of the runs
// closed sockets' endpoints are reused by later sockets and some real leaves
// arrive Uncertain (parked, so the session stays open although the player's
// socket is gone). Every address the monitor records must be "" or the
// player's true address.
func TestJoinAddressPropertyNeverRecordsAWrongAddress(t *testing.T) {
	seed := time.Now().UnixNano()
	if value := os.Getenv("LOG_MONITOR_PROPERTY_SEED"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			t.Fatalf("LOG_MONITOR_PROPERTY_SEED=%q: %v", value, err)
		}
		seed = parsed
	}
	t.Logf("seed %d (rerun with LOG_MONITOR_PROPERTY_SEED=%d)", seed, seed)
	rng := rand.New(rand.NewSource(seed))
	runs := 24
	if testing.Short() {
		runs = 8
	}
	resolvedTotal, emptyTotal := 0, 0
	for run := 0; run < runs; run++ {
		closeLines := run%2 == 0
		serverType := "vanilla"
		if run%3 == 2 {
			serverType = "tshock"
		}
		reuse := run%4 >= 2
		resolved, empty := runJoinAddressSimulation(t, rng, serverType, closeLines, reuse, run)
		resolvedTotal += resolved
		emptyTotal += empty
		if t.Failed() {
			return
		}
	}
	t.Logf("sessions with an address: %d, without: %d", resolvedTotal, emptyTotal)
}

type simSocket struct {
	endpoint    string
	ip          string
	connectedAt time.Time
	// joinBy is when the socket joins; zero for a socket that never joins.
	joinBy time.Time
	player string
}

func runJoinAddressSimulation(t *testing.T, rng *rand.Rand, serverType string, closeLines, reuse bool, run int) (resolvedSessions, emptySessions int) {
	t.Helper()
	fixture := newLogMonitorLineFixture(t, serverType, 1)
	room := fixture.rooms[0]
	tshock := serverType == "tshock"
	announcements := tshockJoinAnnouncements{address: tshock && run%2 == 1}
	writeRoomTShockConfig(t, room.ID, announcements)
	addresses := []string{"198.51.100.1", "198.51.100.2", "203.0.113.3", "203.0.113.4", "192.0.2.5"}
	now := testBaseTime()
	trueIP := make(map[string]string)
	var waiting, joined []*simSocket
	// freed holds the endpoints of closed sockets that a later socket may
	// reuse (reuse runs only).
	var freed []string
	nextPort, nextPlayer := 1000, 0
	emit := func(line string) {
		fixture.monitor.parseRoomLineAt(line, room.ID, room.ServerType, now)
	}
	connecting := func(endpoint string) string {
		if tshock {
			return endpoint + " is connecting..."
		}
		return endpoint + "正在连接……"
	}
	lost := func(endpoint string) string {
		if tshock {
			return endpoint + " lost connection..."
		}
		return endpoint + "断开了连接……"
	}
	booted := func(endpoint string) string {
		if tshock {
			return endpoint + " was booted: Invalid server password."
		}
		return endpoint + "已被踢出：名称太长。"
	}
	joinLine := func(name string) string {
		if tshock {
			return name + " has joined."
		}
		return name + "已加入。"
	}
	leaveLine := func(name string) string {
		if tshock {
			return name + " has left."
		}
		return name + "已离开。"
	}
	removeSocket := func(list []*simSocket, socket *simSocket) []*simSocket {
		for index, candidate := range list {
			if candidate == socket {
				return append(list[:index], list[index+1:]...)
			}
		}
		return list
	}

	for step := 0; step < 160; step++ {
		now = now.Add(time.Duration(50+rng.Intn(4000)) * time.Millisecond)
		// Sockets whose loading or password time is up join first, so
		// every join comes within the age limit of its own connection line
		// (a step advances the clock by at most 24 s).
		var due []*simSocket
		for _, socket := range waiting {
			if !socket.joinBy.IsZero() && !now.Before(socket.joinBy) {
				due = append(due, socket)
			}
		}
		for _, socket := range due {
			waiting = removeSocket(waiting, socket)
			nextPlayer++
			socket.player = fmt.Sprintf("P%d", nextPlayer)
			trueIP[socket.player] = socket.ip
			joined = append(joined, socket)
			emit("[STDOUT] " + joinLine(socket.player))
			if announcements.address {
				emit(fmt.Sprintf("[STDOUT] %s has joined. IP: %s", socket.player, socket.ip))
			}
			now = now.Add(time.Millisecond)
		}
		if len(due) > 0 {
			continue
		}
		switch action := rng.Intn(100); {
		case action < 30 && len(waiting) < 40:
			nextPort++
			socket := &simSocket{
				endpoint:    fmt.Sprintf("%s:%d", addresses[rng.Intn(len(addresses))], nextPort),
				connectedAt: now,
			}
			if reuse && len(freed) > 0 && rng.Intn(2) == 0 {
				index := rng.Intn(len(freed))
				socket.endpoint = freed[index]
				freed = append(freed[:index], freed[index+1:]...)
			}
			socket.ip = socket.endpoint[:strings.LastIndex(socket.endpoint, ":")]
			if rng.Intn(4) != 0 {
				// Joins after loading or typing a password, within the
				// age limit.
				socket.joinBy = now.Add(time.Duration(rng.Int63n(int64(pendingPlayerConnectionMaxAge - 40*time.Second))))
			}
			waiting = append(waiting, socket)
			emit("[STDOUT] " + connecting(socket.endpoint))
		case action < 42 && len(waiting) > 0:
			// A socket that never joined closes (or is booted).
			socket := waiting[rng.Intn(len(waiting))]
			waiting = removeSocket(waiting, socket)
			switch {
			case rng.Intn(3) == 0:
				emit("[STDOUT] " + booted(socket.endpoint))
			case closeLines:
				emit("[STDOUT] " + lost(socket.endpoint))
			}
			freed = append(freed, socket.endpoint)
		case action < 60 && len(joined) > 0:
			// A player leaves; a joined socket closes without a close line.
			socket := joined[rng.Intn(len(joined))]
			joined = removeSocket(joined, socket)
			if rng.Intn(4) == 0 {
				emit("[STDOUT] " + booted(socket.endpoint)) // kicked
			}
			if reuse && rng.Intn(3) == 0 {
				// Printed right after a long chat: parked, and the session
				// stays open although the socket has closed.
				emit("[STDOUT?] " + leaveLine(socket.player))
			} else {
				emit("[STDOUT] " + leaveLine(socket.player))
			}
			freed = append(freed, socket.endpoint)
		case action < 75:
			// Injected lines: Uncertain connection, close and boot lines
			// with endpoints of the attacker's choice, often real ones.
			endpoint := fmt.Sprintf("%s:%d", addresses[rng.Intn(len(addresses))], 60000+rng.Intn(10))
			if len(waiting) > 0 && rng.Intn(2) == 0 {
				endpoint = waiting[rng.Intn(len(waiting))].endpoint
			}
			switch rng.Intn(3) {
			case 0:
				emit("[STDOUT?] " + connecting(endpoint))
			case 1:
				emit("[STDOUT?] " + lost(endpoint))
			default:
				emit("[STDOUT?] " + booted(endpoint))
			}
		default:
			// Quiet time; stuck sockets age.
			now = now.Add(time.Duration(rng.Intn(20)) * time.Second)
		}
	}

	for _, session := range readLoggedSessions(t, fixture) {
		want := trueIP[session.playerName]
		if session.ip != "" && session.ip != want {
			t.Errorf("run %d (%s, close lines %v): session of %s has %q, true address %q", run, serverType, closeLines, session.playerName, session.ip, want)
		}
		if session.ip == "" {
			emptySessions++
		} else {
			resolvedSessions++
		}
	}
	for name, row := range fixture.playerRows(t) {
		if row.ip != "" && row.ip != trueIP[name] {
			t.Errorf("run %d (%s): player %s has %q, true address %q", run, serverType, name, row.ip, trueIP[name])
		}
	}
	return resolvedSessions, emptySessions
}

// QA v5e2-stale: an older unresolved ambiguity whose candidate sockets have
// all aged out of pending must not disable saturation for later joins.
func TestExpiredAmbiguityDoesNotBreakPendingSaturation(t *testing.T) {
	fixture := newLogMonitorLineFixture(t, "vanilla", 1)
	room := fixture.rooms[0]
	start := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)

	fixture.feedTimed(room, start,
		// Earlier unresolved ambiguity: .55 orphan + .56 Normal56.
		timedRoomLine{"[STDOUT] 127.0.0.55:1000正在连接……", 0},
		timedRoomLine{"[STDOUT] 127.0.0.56:1001正在连接……", 100 * time.Millisecond},
		timedRoomLine{"[STDOUT] Normal56已加入。", time.Second},
		// After pendingPlayerConnectionMaxAge (3m), both .55 and .56 have aged
		// out of pending. An uncertain connect line arrives for dan, dan joins
		// (saturating that uncertain entry), and then solostale connects and
		// joins alone.
		timedRoomLine{"[STDOUT?] 127.0.0.85:2000正在连接……", 4 * time.Minute},
		timedRoomLine{"[STDOUT] dan已加入。", time.Second},
		timedRoomLine{"[STDOUT] 127.0.0.84:2001正在连接……", 2 * time.Second},
		timedRoomLine{"[STDOUT] solostale已加入。", time.Second},
	)

	got := fixture.sessionIPs(t)
	if want := []string{""}; !reflect.DeepEqual(got["Normal56"], want) {
		t.Fatalf("Normal56 sessions = %v, want %v", got["Normal56"], want)
	}
	if want := []string{""}; !reflect.DeepEqual(got["dan"], want) {
		t.Fatalf("dan sessions = %v, want %v", got["dan"], want)
	}
	if want := []string{"127.0.0.84"}; !reflect.DeepEqual(got["solostale"], want) {
		t.Fatalf("solostale sessions = %v, want %v (stale ambiguity broke saturation)", got["solostale"], want)
	}
}
