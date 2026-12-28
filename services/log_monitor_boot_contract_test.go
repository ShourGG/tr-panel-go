package services

import (
	"reflect"
	"testing"
	"time"
)

// Terraria 1.4.6.2 announces a socket it disconnects itself with
// CLI.ClientWasBooted, "{0} was booted: {1}" / "{0}已被踢出：{1}", and prints
// no ClientLostConnection line for it. The zh-Hans lines below were printed by
// the real server on the v1.5.6 QA host (a version-mismatch probe, a
// name-too-long probe and the console kick and ban of a joined player).
func TestParseLogMonitorEventRecognizesBootLines(t *testing.T) {
	testCases := []struct {
		name         string
		serverType   string
		line         string
		wantKind     logMonitorEventKind
		wantEndpoint string
		wantName     string
		wantSpeaker  string
	}{
		{
			name:         "version mismatch probe",
			serverType:   "vanilla",
			line:         "[STDOUT] 127.0.0.25:46119已被踢出：你使用的版本与此服务器不同。",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "127.0.0.25:46119",
		},
		{
			name:         "name too long probe",
			serverType:   "vanilla",
			line:         "[STDOUT] 127.0.0.26:57665已被踢出：名称太长。",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "127.0.0.26:57665",
		},
		{
			name:         "kick of a joined player names its endpoint",
			serverType:   "vanilla",
			line:         "[STDOUT] 127.0.0.71:40201已被踢出：已从服务器踢出。",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "127.0.0.71:40201",
		},
		{
			// The QA host printed it behind the console prompt, which
			// capture drops when it is its own write.
			name:         "ban of a joined player",
			serverType:   "vanilla",
			line:         "[STDOUT] 127.0.0.72:56045已被踢出：已从服务器封禁。",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "127.0.0.72:56045",
		},
		{
			name:         "English boot",
			serverType:   "vanilla",
			line:         "[STDOUT] 127.0.0.25:46119 was booted: You are not using the same version as this server.",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "127.0.0.25:46119",
		},
		{
			name:         "English boot on tModLoader",
			serverType:   "tmodloader",
			line:         "[STDOUT] 198.51.100.4:4000 was booted: Kicked from server.",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "198.51.100.4:4000",
		},
		{
			name:         "English boot with an empty reason",
			serverType:   "vanilla",
			line:         "[STDOUT] 198.51.100.4:4000 was booted: ",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "198.51.100.4:4000",
		},
		{
			name:         "reason with quotes and colons",
			serverType:   "vanilla",
			line:         `[STDOUT] 203.0.113.4:5000 was booted: Banned: "spam: links" (until 12:00)`,
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "203.0.113.4:5000",
		},
		{
			name:         "Chinese reason with an ASCII colon",
			serverType:   "vanilla",
			line:         `[STDOUT] 203.0.113.4:5000已被踢出：封禁原因: "刷屏: 链接"`,
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "203.0.113.4:5000",
		},
		{
			name:         "IPv6 endpoint",
			serverType:   "vanilla",
			line:         "[STDOUT] [2001:db8::7]:5000已被踢出：名称太长。",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "[2001:db8::7]:5000",
		},
		{
			name:         "TShock English boot keeps the speaker part for the chat check",
			serverType:   "tshock",
			line:         "[STDOUT] 198.51.100.7:7000 was booted: Invalid server password.",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "198.51.100.7:7000",
			wantSpeaker:  "198.51.100.7:7000 was booted",
		},
		{
			name:         "TShock Chinese boot without a colon in the reason",
			serverType:   "tshock",
			line:         "[STDOUT] 198.51.100.7:7000已被踢出：服务器已满。",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "198.51.100.7:7000",
		},
		{
			name:         "Terraria 1.4.4.9 Chinese boot without 被",
			serverType:   "tshock",
			line:         "[STDOUT] 127.0.0.60:43787已踢出：踢出：密码错误",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "127.0.0.60:43787",
		},
		{
			name:         "TShock Chinese boot with a colon in the reason",
			serverType:   "tshock",
			line:         "[STDOUT] 198.51.100.7:7000已被踢出：Banned: x",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "198.51.100.7:7000",
			wantSpeaker:  "198.51.100.7:7000已被踢出：Banned",
		},
		{
			// A boot that names a player instead of an endpoint is only
			// dropped from the pending connections, which never match it.
			name:         "boot naming a player",
			serverType:   "vanilla",
			line:         "[STDOUT] Bob已被踢出：已从服务器踢出。",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "Bob",
		},
		{
			name:         "English boot naming a player",
			serverType:   "tshock",
			line:         "[STDOUT] Bob was booted: Kicked from server.",
			wantKind:     logMonitorEventBooted,
			wantEndpoint: "Bob",
			wantSpeaker:  "Bob was booted",
		},
		{
			name:       "boot naming a player with spaces is no event",
			serverType: "vanilla",
			line:       "[STDOUT] Bob Smith已被踢出：已从服务器踢出。",
		},
		{
			name:       "vanilla chat cannot fake a boot",
			serverType: "vanilla",
			line:       "[STDOUT] <bob> 127.0.0.25:46119已被踢出：名称太长。",
		},
		{
			name:       "vanilla chat cannot fake an English boot",
			serverType: "vanilla",
			line:       "[STDOUT] <bob> 127.0.0.25:46119 was booted: x",
		},
		{
			name:       "vanilla chat by a player named like a boot cannot fake one",
			serverType: "vanilla",
			line:       "[STDOUT] <127.0.0.25:46119已被踢出：> 名称太长。",
		},
		{
			name:       "vanilla chat starting with the sentence cannot fake an English boot",
			serverType: "tmodloader",
			line:       "[STDOUT] <bob> was booted: x",
		},
		{
			name:       "TShock chat cannot fake a boot",
			serverType: "tshock",
			line:       "[STDOUT] bob: 127.0.0.25:46119已被踢出：名称太长。",
		},
		{
			name:       "TShock chat cannot fake an English boot",
			serverType: "tshock",
			line:       "[STDOUT] [VIP] bob: 127.0.0.25:46119 was booted: x",
		},
		{
			name:       "TShock chat starting with the sentence cannot fake an English boot",
			serverType: "tshock",
			line:       "[STDOUT] bob: was booted: x",
		},
		{
			// The line ends with the join sentence: it stays the join of a
			// player whose name holds the boot sentence.
			name:       "join of a player named like a boot",
			serverType: "vanilla",
			line:       "[STDOUT] 10.0.0.5:50000已被踢出：已加入。",
			wantKind:   logMonitorEventJoin,
			wantName:   "10.0.0.5:50000已被踢出：",
		},
		{
			name:       "leave of a player named like a boot",
			serverType: "tshock",
			line:       "[STDOUT] 10.0.0.5:50000已被踢出：x离开了游戏。",
			wantKind:   logMonitorEventLeave,
			wantName:   "10.0.0.5:50000已被踢出：x",
		},
		{
			name:         "connection line is unchanged",
			serverType:   "vanilla",
			line:         "[STDOUT] 127.0.0.27:41715正在连接……",
			wantKind:     logMonitorEventConnecting,
			wantEndpoint: "127.0.0.27:41715",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			event := parseRoomLogEventForTest(testCase.line, testCase.serverType)
			if event.kind != testCase.wantKind || event.endpoint != testCase.wantEndpoint ||
				event.playerName != testCase.wantName || event.chatSpeaker != testCase.wantSpeaker {
				t.Fatalf("parseLogMonitorEvent(%q, %q) = kind %d endpoint %q name %q speaker %q, want kind %d endpoint %q name %q speaker %q",
					testCase.line, testCase.serverType, event.kind, event.endpoint, event.playerName, event.chatSpeaker,
					testCase.wantKind, testCase.wantEndpoint, testCase.wantName, testCase.wantSpeaker)
			}
		})
	}
}

// L6 on Terraria 1.4.6: a socket the server boots before it joins must not
// hand its address to the next player, and a boot never ends a session.
func TestBootedConnectionDoesNotLendItsAddress(t *testing.T) {
	testCases := []struct {
		name       string
		serverType string
		tshock     tshockJoinAnnouncements
		lines      []string
		want       map[string]logMonitorPlayerRow
	}{
		{
			name:       "vanilla Chinese probes booted before two joins (v1.5.6 QA round 1)",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 127.0.0.25:46119正在连接……",
				"[STDOUT] 127.0.0.25:46119已被踢出：你使用的版本与此服务器不同。",
				"[STDOUT] 127.0.0.26:57665正在连接……",
				"[STDOUT] 127.0.0.26:57665已被踢出：名称太长。",
				"[STDOUT] 127.0.0.27:41715正在连接……",
				"[STDOUT] P2AfterBoot已加入。",
				"[STDOUT] P2AfterBoot已离开。",
				"[STDOUT] 127.0.0.28:57557正在连接……",
				"[STDOUT] P2AfterBoot2已加入。",
				"[STDOUT] P2AfterBoot2已离开。",
			},
			want: map[string]logMonitorPlayerRow{
				"P2AfterBoot":  leftAfterOneSession("127.0.0.27"),
				"P2AfterBoot2": leftAfterOneSession("127.0.0.28"),
			},
		},
		{
			name:       "vanilla English boot before a join",
			serverType: "tmodloader",
			lines: []string{
				"[STDOUT] 198.51.100.1:1000 is connecting...",
				"[STDOUT] 198.51.100.1:1000 was booted: Incorrect password.",
				"[STDOUT] 203.0.113.3:3000 is connecting...",
				"[STDOUT] Carol has joined.",
			},
			want: map[string]logMonitorPlayerRow{"Carol": online("203.0.113.3")},
		},
		{
			name:       "boot out of order matches the endpoint",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 198.51.100.1:48416正在连接……",
				"[STDOUT] 203.0.113.2:48424正在连接……",
				"[STDOUT] 198.51.100.1:48416已被踢出：名称太长。",
				"[STDOUT] 玩家乙已加入。",
			},
			want: map[string]logMonitorPlayerRow{"玩家乙": online("203.0.113.2")},
		},
		{
			// Recorded on the QA host: the kick prints the boot line with the
			// endpoint and then the leave line, which ends the session.
			name:       "kick of a joined player ends its session through the leave line",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 127.0.0.71:40201正在连接……",
				"[STDOUT] kickme已加入。",
				"[STDOUT] 127.0.0.71:40201已被踢出：已从服务器踢出。",
				"[STDOUT] kickme已离开。",
				"[STDOUT] 127.0.0.73:40300正在连接……",
				"[STDOUT] next已加入。",
			},
			want: map[string]logMonitorPlayerRow{
				"kickme": leftAfterOneSession("127.0.0.71"),
				"next":   online("127.0.0.73"),
			},
		},
		{
			name:       "boot of a joined player leaves the next connection alone",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 198.51.100.4:4000正在连接……",
				"[STDOUT] 玩家甲已加入。",
				"[STDOUT] 203.0.113.5:5000正在连接……",
				"[STDOUT] 198.51.100.4:4000已被踢出：已从服务器踢出。",
				"[STDOUT] 玩家乙已加入。",
			},
			want: map[string]logMonitorPlayerRow{
				// The boot line alone does not end 玩家甲's session.
				"玩家甲": online("198.51.100.4"),
				"玩家乙": online("203.0.113.5"),
			},
		},
		{
			name:       "boot naming a joined player keeps the session and the queue",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 198.51.100.4:4000 is connecting...",
				"[STDOUT] Bob has joined.",
				"[STDOUT] 203.0.113.5:5000 is connecting...",
				"[STDOUT] Bob was booted: Kicked from server.",
				"[STDOUT] Eve has joined.",
			},
			want: map[string]logMonitorPlayerRow{
				"Bob": online("198.51.100.4"),
				"Eve": online("203.0.113.5"),
			},
		},
		{
			name:       "TShock boot whose reason holds a colon",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 198.51.100.9:9000 is connecting...",
				"[STDOUT] a has joined.",
				"[STDOUT] 198.51.100.10:9001 is connecting...",
				"[STDOUT] was has joined.",
				"[STDOUT] 198.51.100.7:7000 is connecting...",
				"[STDOUT] 198.51.100.7:7000 was booted: You are banned: spam",
				"[STDOUT] 198.51.100.6:6000正在连接……",
				"[STDOUT] 198.51.100.6:6000已被踢出：封禁原因: 刷屏",
				"[STDOUT] 203.0.113.8:8000 is connecting...",
				"[STDOUT] Guest has joined.",
			},
			want: map[string]logMonitorPlayerRow{
				// Online players whose short names occur in the boot line do
				// not make it look like chat.
				"a":     online("198.51.100.9"),
				"was":   online("198.51.100.10"),
				"Guest": online("203.0.113.8"),
			},
		},
		{
			// Every English boot line holds ": ", so on TShock it is checked
			// against the online names. A name that holds the sentence but no
			// endpoint cannot type the boot of a waiting connection; it must
			// not turn off boot handling for the whole room.
			name:       "TShock English boot while a player named was booted is online",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 10.0.0.9:50001 is connecting...",
				"[STDOUT] was booted has joined.",
				"[STDOUT] 198.51.100.1:1000 is connecting...",
				"[STDOUT] 198.51.100.1:1000 was booted: You are not using the same version as this server.",
				"[STDOUT] 203.0.113.3:3000 is connecting...",
				"[STDOUT] Victim has joined.",
			},
			want: map[string]logMonitorPlayerRow{
				"was booted": online("10.0.0.9"),
				"Victim":     online("203.0.113.3"),
			},
		},
		{
			name:       "TShock English boot while a player named like the endpoint's tail is online",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 10.0.0.9:50001 is connecting...",
				"[STDOUT] 0 was booted has joined.",
				"[STDOUT] 198.51.100.1:1000 is connecting...",
				"[STDOUT] 198.51.100.1:1000 was booted: You are not using the same version as this server.",
				"[STDOUT] 203.0.113.3:3000 is connecting...",
				"[STDOUT] Victim has joined.",
			},
			want: map[string]logMonitorPlayerRow{
				"0 was booted": online("10.0.0.9"),
				"Victim":       online("203.0.113.3"),
			},
		},
		{
			name:       "TShock Chinese boot with a colon while a player named 已被踢出 is online",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 10.0.0.9:50001正在连接……",
				"[STDOUT] 已被踢出进入了游戏。",
				"[STDOUT] 198.51.100.1:1000正在连接……",
				"[STDOUT] 198.51.100.1:1000已被踢出：封禁原因: 刷屏",
				"[STDOUT] 203.0.113.3:3000正在连接……",
				"[STDOUT] Victim进入了游戏。",
			},
			want: map[string]logMonitorPlayerRow{
				"已被踢出":   online("10.0.0.9"),
				"Victim": online("203.0.113.3"),
			},
		},
		{
			// TShock chat is "Name: text". A player named like a boot line
			// can type the rest of one; it must not drop another player's
			// connection.
			name:       "TShock chat by a player named like a boot",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 10.0.0.9:50001正在连接……",
				"[STDOUT] 10.0.0.5:50000已被踢出：x进入了游戏。",
				"[STDOUT] 10.0.0.5:50000正在连接……",
				"[STDOUT] 10.0.0.5:50000已被踢出：x: hi",
				"[STDOUT] Victim进入了游戏。",
			},
			want: map[string]logMonitorPlayerRow{
				"10.0.0.5:50000已被踢出：x": online("10.0.0.9"),
				"Victim":               online("10.0.0.5"),
			},
		},
		{
			name:       "TShock chat by a player named like an English boot",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 10.0.0.9:50001 is connecting...",
				"[STDOUT] 1.2.3.4:5 was booted has joined.",
				"[STDOUT] 1.2.3.4:5 is connecting...",
				"[STDOUT] 1.2.3.4:5 was booted: hi",
				"[STDOUT] Victim has joined.",
			},
			want: map[string]logMonitorPlayerRow{
				"1.2.3.4:5 was booted": online("10.0.0.9"),
				"Victim":               online("1.2.3.4"),
			},
		},
		{
			name:       "vanilla chat cannot drop a connection",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 198.51.100.4:4000正在连接……",
				"[STDOUT] bob已加入。",
				"[STDOUT] 203.0.113.5:5000正在连接……",
				"[STDOUT] <bob> 203.0.113.5:5000已被踢出：x",
				"[STDOUT] <bob> 203.0.113.5:5000 was booted: x",
				"[STDOUT] carol已加入。",
			},
			want: map[string]logMonitorPlayerRow{
				"bob":   online("198.51.100.4"),
				"carol": online("203.0.113.5"),
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newLogMonitorLineFixture(t, testCase.serverType, 1)
			room := fixture.rooms[0]
			writeRoomTShockConfig(t, room.ID, testCase.tshock)
			for _, line := range testCase.lines {
				fixture.monitor.parseRoomLine(line, room.ID, room.ServerType)
			}
			if got := fixture.playerRows(t); !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("players after %q =\n%+v\nwant\n%+v", testCase.lines, got, testCase.want)
			}
		})
	}
}

// The v1.5.6 QA sequences read from the room log the way the monitor polls
// it, with the arrival times the QA host recorded. Before boot lines were
// read, round 1 stored P2AfterBoot and P2AfterBoot2 with .25 and .26, and
// round 2 shifted every join by one connection until a join came more than
// three minutes after the boot.
func TestBootedProbesThenJoinsGetTheirOwnAddresses(t *testing.T) {
	type roomLogLine struct {
		text  string
		after time.Duration
	}
	testCases := []struct {
		name  string
		lines []roomLogLine
		want  map[string]string
	}{
		{
			name: "round 1: two boots, then two joins",
			lines: []roomLogLine{
				{"127.0.0.25:46119正在连接……", 0},
				{"127.0.0.25:46119已被踢出：你使用的版本与此服务器不同。", 50 * time.Millisecond},
				{"127.0.0.26:57665正在连接……", 800 * time.Millisecond},
				{"127.0.0.26:57665已被踢出：名称太长。", 50 * time.Millisecond},
				{"127.0.0.27:41715正在连接……", 900 * time.Millisecond},
				{"P2AfterBoot已加入。", 200 * time.Millisecond},
				{"P2AfterBoot已离开。", 8 * time.Second},
				{"正在保存世界数据： 100%", time.Second},
				{"127.0.0.28:57557正在连接……", 9 * time.Second},
				{"P2AfterBoot2已加入。", 200 * time.Millisecond},
				{"P2AfterBoot2已离开。", 8 * time.Second},
			},
			want: map[string]string{"P2AfterBoot": "127.0.0.27", "P2AfterBoot2": "127.0.0.28"},
		},
		{
			name: "round 2: one boot, then joins 32 seconds apart",
			lines: []roomLogLine{
				{"127.0.0.35:43177正在连接……", 0},
				{"127.0.0.35:43177已被踢出：你使用的版本与此服务器不同。", 50 * time.Millisecond},
				{"127.0.0.36:48919正在连接……", 100 * time.Millisecond},
				{"Cas1已加入。", 100 * time.Millisecond},
				{"Cas1已离开。", 5 * time.Second},
				{"正在备份世界文件", time.Second},
				{"127.0.0.37:51011正在连接……", 26 * time.Second},
				{"Cas2已加入。", 100 * time.Millisecond},
				{"Cas2已离开。", 5 * time.Second},
				{"正在备份世界文件", time.Second},
				{"127.0.0.38:34305正在连接……", 26 * time.Second},
				{"Cas3已加入。", 100 * time.Millisecond},
				{"Cas3已离开。", 5 * time.Second},
			},
			want: map[string]string{"Cas1": "127.0.0.36", "Cas2": "127.0.0.37", "Cas3": "127.0.0.38"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, room, roomLog := newArrivalLogMonitorFixture(t, "vanilla")
			arrivedAt := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
			for _, line := range testCase.lines {
				arrivedAt = arrivedAt.Add(line.after)
				roomLog.write(t, line.text, arrivedAt)
			}

			fixture.monitor.processRoomLog(room)

			got := make(map[string]string)
			for _, session := range readLoggedSessions(t, fixture) {
				if !session.leaveTime.Valid {
					t.Fatalf("session %+v is still open", session)
				}
				got[session.playerName] = session.ip
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("session addresses=%v, want %v", got, testCase.want)
			}
			fixture.monitor.mu.RLock()
			pending := fixture.monitor.pendingPlayerIPs[room.ID]
			fixture.monitor.mu.RUnlock()
			if len(pending) != 0 {
				t.Fatalf("pending connections after the sequence=%+v, want none", pending)
			}
		})
	}
}
