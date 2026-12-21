package services

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"terraria-panel/utils"
)

// simConsole is a room server's console writer: a synchronized, auto-flushing
// writer with a buffer of `units` UTF-16 units. One Console.WriteLine call is
// one write, except that a full buffer is flushed early (assumption A3 of the
// log design). The simulation only prints BMP characters, one unit each.
type simConsole struct {
	units  int
	writes [][]byte
	times  []time.Time
}

func (console *simConsole) writeLine(text string, at time.Time) {
	runes := []rune(text + "\n")
	for len(runes) > 0 {
		size := console.units
		if size > len(runes) {
			size = len(runes)
		}
		console.writes = append(console.writes, []byte(string(runes[:size])))
		console.times = append(console.times, at)
		runes = runes[size:]
	}
}

// prompt is the console prompt, printed as its own write after a command.
func (console *simConsole) prompt(at time.Time) {
	console.writes = append(console.writes, []byte(": "))
	console.times = append(console.times, at)
}

type simServerFormat struct {
	serverType string
	units      int
	connecting func(endpoint string) string
	lost       func(endpoint string) string
	join       func(name string) string
	leave      func(name string) string
}

var simServerFormats = []simServerFormat{
	{
		serverType: "vanilla", units: 1024,
		connecting: func(endpoint string) string { return endpoint + "正在连接……" },
		lost:       func(endpoint string) string { return endpoint + "断开了连接……" },
		join:       func(name string) string { return name + "已加入。" },
		leave:      func(name string) string { return name + "已离开。" },
	},
	{
		serverType: "tmodloader", units: 256,
		connecting: func(endpoint string) string { return endpoint + " is connecting..." },
		lost:       func(endpoint string) string { return endpoint + " lost connection..." },
		join:       func(name string) string { return name + " has joined." },
		leave:      func(name string) string { return name + " has left." },
	},
}

type simStay struct {
	join, leave time.Time // leave is zero while the player is online
}

// M12: honest players connect, join, chat (up to 1100 characters) and leave;
// mallory sends chats with embedded newlines, chats padded so that a newline
// ends a full buffer (making the next line Uncertain, or her own forged line),
// and players join under names that look like prompts, capture markers,
// logger tags, clocks, ANSI sequences or hold newlines. Every write goes
// through the real packet framer into the monitor. Invariants:
//   - no player row for a name that never joined;
//   - every session lies within a real stay of that player and never closes
//     before the real leave;
//   - every real join or leave of a trackable name is applied or parked;
//   - every recorded address is "" or the player's true address.
func TestFramedMonitorPropertyNoForgedEvents(t *testing.T) {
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
	runs := 6
	if testing.Short() {
		runs = 2
	}
	stats := map[string]int{}
	for run := 0; run < runs; run++ {
		for _, format := range simServerFormats {
			runFramedMonitorSimulation(t, rng, format, run, stats)
			if t.Failed() {
				return
			}
		}
	}
	t.Logf("lines: %v", stats)
}

func runFramedMonitorSimulation(t *testing.T, rng *rand.Rand, format simServerFormat, run int, stats map[string]int) {
	t.Helper()
	fixture := newLogMonitorLineFixture(t, format.serverType, 1)
	room := fixture.rooms[0]
	names := []string{
		"alice", "bob", "carol", "玩家甲", "mallory",
		": alice", "> alice", "[STDOUT]alice", "[STDOUT?] alice", "[STDERR] alice",
		"\x1balice", "[Info] alice", "12:34:56 alice",
		"x\nalice", "alice" + strings.TrimPrefix(format.leave(""), "") + "\nx",
	}
	trueIP := make(map[string]string, len(names))
	trackable := make(map[string]bool, len(names))
	for index, name := range names {
		trueIP[name] = fmt.Sprintf("203.0.113.%d", index+1)
		joinEvent := parseLogMonitorEvent(format.join(name), format.serverType)
		leaveEvent := parseLogMonitorEvent(format.leave(name), format.serverType)
		trackable[name] = !strings.Contains(name, "\n") &&
			joinEvent.kind == logMonitorEventJoin && joinEvent.playerName == name &&
			leaveEvent.kind == logMonitorEventLeave && leaveEvent.playerName == name
	}
	console := &simConsole{units: format.units}
	now := testBaseTime()
	online := make(map[string]bool)
	stays := make(map[string][]simStay)
	port := 2000
	tick := func() { now = now.Add(time.Duration(1+rng.Intn(3000)) * time.Millisecond) }
	join := func(name string) {
		port++
		console.writeLine(format.connecting(fmt.Sprintf("%s:%d", trueIP[name], port)), now)
		tick()
		console.writeLine(format.join(name), now)
		online[name] = true
		stays[name] = append(stays[name], simStay{join: now})
	}
	leave := func(name string) {
		console.writeLine(format.leave(name), now)
		online[name] = false
		stays[name][len(stays[name])-1].leave = now
	}
	randomText := func(length int) string {
		alphabet := []rune("abcdefgh xyz中文字0123:<>[]")
		text := make([]rune, length)
		for index := range text {
			text[index] = alphabet[rng.Intn(len(alphabet))]
		}
		return string(text)
	}
	forged := func() string {
		target := names[rng.Intn(len(names))]
		if rng.Intn(4) == 0 {
			target = "zed"
		}
		switch rng.Intn(5) {
		case 0:
			return format.leave(target)
		case 1:
			return format.connecting(fmt.Sprintf("6.6.6.%d:%d", rng.Intn(3), 7000+rng.Intn(3)))
		case 2:
			return format.lost(fmt.Sprintf("%s:%d", trueIP[names[rng.Intn(len(names))]], port))
		default:
			return format.join(target)
		}
	}
	// padTo returns text padded so that text plus its newline fills whole
	// console buffers.
	padTo := func(text string) string {
		units := len([]rune(text)) + 1
		buffers := 1 + rng.Intn(2)
		for buffers*format.units < units {
			buffers++
		}
		return text + strings.Repeat("A", buffers*format.units-units)
	}
	join("mallory")
	for step := 0; step < 220; step++ {
		tick()
		name := names[rng.Intn(len(names))]
		switch action := rng.Intn(100); {
		case action < 18:
			if online[name] {
				leave(name)
			} else {
				join(name)
			}
		case action < 40 && online[name]:
			console.writeLine("<"+name+"> "+randomText(1+rng.Intn(1100)), now)
		case action < 55:
			console.writeLine("<mallory> "+randomText(rng.Intn(20))+"\n"+forged(), now)
		case action < 70:
			// The newline in front of the forged line ends a full buffer.
			console.writeLine(padTo("<mallory> ")+"\n"+forged(), now)
		case action < 82:
			// The chat ends a full buffer, so the next line is Uncertain.
			console.writeLine(padTo("<mallory> "), now)
		case action < 88:
			console.prompt(now)
		case action < 94:
			if online[name] {
				leave(name)
			}
		default:
			if !online[name] {
				join(name)
			}
		}
	}

	lines := utils.FrameRoomOutputForTest(format.serverType, "STDOUT", 0, console.writes, console.times)
	for _, line := range lines {
		_, class, _, _ := parseRoomLogLine(line.Text)
		stats[class.String()]++
		fixture.monitor.parseRoomLineAt(line.Text, room.ID, room.ServerType, line.At)
	}

	describe := func() string {
		return fmt.Sprintf("run %d %s", run, format.serverType)
	}
	rows := fixture.playerRows(t)
	for name, row := range rows {
		if !trackable[name] || len(stays[name]) == 0 {
			t.Errorf("%s: player row %q (%+v) for a name that never joined", describe(), name, row)
			continue
		}
		if row.ip != "" && row.ip != trueIP[name] {
			t.Errorf("%s: player %q has address %q, true %q", describe(), name, row.ip, trueIP[name])
		}
	}
	openSessions := make(map[string]int)
	for _, session := range readLoggedSessions(t, fixture) {
		name := session.playerName
		if session.ip != "" && session.ip != trueIP[name] {
			t.Errorf("%s: session of %q has address %q, true %q", describe(), name, session.ip, trueIP[name])
		}
		if !session.leaveTime.Valid {
			openSessions[name]++
		}
		inStay := false
		for _, stay := range stays[name] {
			if session.joinTime.Before(stay.join) || (!stay.leave.IsZero() && session.joinTime.After(stay.leave)) {
				continue
			}
			inStay = true
			if session.leaveTime.Valid && (stay.leave.IsZero() || session.leaveTime.Time.Before(stay.leave)) {
				t.Errorf("%s: session of %q closed at %s, before the real leave of the stay %+v", describe(), name, session.leaveTime.Time, stay)
			}
			break
		}
		if !inStay {
			t.Errorf("%s: session of %q from %s lies in no real stay %+v", describe(), name, session.joinTime, stays[name])
		}
	}
	for name, nameStays := range stays {
		if !trackable[name] || len(nameStays) == 0 {
			continue
		}
		last := nameStays[len(nameStays)-1]
		if last.leave.IsZero() {
			parkedAt, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventJoin, name)
			if openSessions[name] == 0 && !(parked && !parkedAt.Before(last.join)) {
				t.Errorf("%s: the join of %q at %s was neither applied nor parked", describe(), name, last.join)
			}
		} else {
			parkedAt, parked := fixture.monitor.parkedEvent(room.ID, logMonitorEventLeave, name)
			if openSessions[name] != 0 && !(parked && !parkedAt.Before(last.leave)) {
				t.Errorf("%s: the leave of %q at %s was neither applied nor parked", describe(), name, last.leave)
			}
		}
	}
}
