package services

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"terraria-panel/config"
)

// writeRoomTShockConfig lays out the room's TShock directory the way the
// panel does (DataDir/rooms/room-N/tshock, its working directory and
// -configpath) with the join settings of announcements. GeoIP needs both
// EnableGeoIP and GeoIP.dat, which TShock releases ship. TShock 5.2.4
// defaults to neither setting, 6.2.1 to both.
func writeRoomTShockConfig(t *testing.T, roomID int, announcements tshockJoinAnnouncements) {
	t.Helper()
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })
	tshockDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock")
	if err := os.MkdirAll(tshockDir, 0755); err != nil {
		t.Fatalf("create room TShock directory: %v", err)
	}
	settings := fmt.Sprintf(`{
  "Settings": {
    "ServerPassword": "",
    "ServerPort": 7777,
    "MaxSlots": 8,
    "EnableGeoIP": %t,
    "DisplayIPToAdmins": %t,
    "ChatFormat": "{1}{2}{3}: {4}",
    "StorageType": "sqlite",
    "SqliteDBPath": "tshock.sqlite"
  }
}`, announcements.country, announcements.address)
	if err := os.WriteFile(filepath.Join(tshockDir, "config.json"), []byte(settings), 0644); err != nil {
		t.Fatalf("write TShock config: %v", err)
	}
	if announcements.country {
		if err := os.WriteFile(filepath.Join(tshockDir, "GeoIP.dat"), []byte("geoip"), 0644); err != nil {
			t.Fatalf("write GeoIP database: %v", err)
		}
	}
}

// Bob is online from 198.51.100.5. Eve connects from 203.0.113.66 with the
// name "Bob (::1:0)", joins and leaves; then Carol joins without a waiting
// connection. Eve was recorded as Bob with the address ::1, her own address
// stayed queued and went to Carol.
var (
	spoofedAddressJoinLines = []string{
		"[STDOUT] 198.51.100.5:4000 is connecting...",
		"[STDOUT] Bob has joined.",
		"[STDOUT] 203.0.113.66:5000 is connecting...",
		"[STDOUT] Bob (::1:0) has joined.",
		"[STDOUT] Bob (::1:0) has left.",
		"[STDOUT] Carol has joined.",
	}
	spoofedAddressJoinWant = map[string]logMonitorPlayerRow{
		"Bob":         online("198.51.100.5"),
		"Bob (::1:0)": leftAfterOneSession("203.0.113.66"),
		"Carol":       online(""),
	}
)

var (
	tshockGeoIP           = tshockJoinAnnouncements{country: true}
	tshockAddress         = tshockJoinAnnouncements{address: true}
	tshockGeoIPAndAddress = tshockJoinAnnouncements{country: true, address: true}
)

// logMonitorPlayerRow is the part of a player row these tests check.
type logMonitorPlayerRow struct {
	status   string
	ip       string
	sessions int
	open     int
}

func (fixture *logMonitorLineFixture) playerRows(t *testing.T) map[string]logMonitorPlayerRow {
	t.Helper()
	rows, err := fixture.monitor.db.Query(`
		SELECT p.name, p.status, COALESCE(p.ip, ''),
			(SELECT COUNT(*) FROM player_sessions s WHERE s.player_id = p.id),
			(SELECT COUNT(*) FROM player_sessions s WHERE s.player_id = p.id AND s.leave_time IS NULL)
		FROM players p
	`)
	if err != nil {
		t.Fatalf("read players: %v", err)
	}
	defer rows.Close()
	players := make(map[string]logMonitorPlayerRow)
	for rows.Next() {
		var name string
		var row logMonitorPlayerRow
		if err := rows.Scan(&name, &row.status, &row.ip, &row.sessions, &row.open); err != nil {
			t.Fatalf("scan player: %v", err)
		}
		players[name] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate players: %v", err)
	}
	return players
}

func online(ip string) logMonitorPlayerRow {
	return logMonitorPlayerRow{status: "online", ip: ip, sessions: 1, open: 1}
}

func leftAfterOneSession(ip string) logMonitorPlayerRow {
	return logMonitorPlayerRow{status: "offline", ip: ip, sessions: 1, open: 0}
}

// The formats come from the servers themselves: Terraria 1.4.6.2
// (LegacyMultiplayer.19/20, Net.ClientConnecting/ClientLostConnection, en-US
// and zh-Hans) and TShock 5.2.4 / 6.2.1 (TShock.cs OnGreetPlayer/OnLeave and
// i18n/zh_CN). Each sequence must give one player per person, under the same
// name for the join and the leave. tshock is what the room's TShock config
// adds to join lines (nothing: TShock 5.2.4's defaults).
func TestParseRoomLineRecognizesRealServerJoinLeaveFormats(t *testing.T) {
	testCases := []struct {
		name       string
		serverType string
		tshock     tshockJoinAnnouncements
		lines      []string
		want       map[string]logMonitorPlayerRow
	}{
		// L1: TShock zh-CN plain join ("{0}进入了游戏。") and leave.
		{
			name:       "TShock Chinese join takes the address of its connection line",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 203.0.113.9:5000正在连接……",
				"[STDOUT] 玩家甲进入了游戏。",
			},
			want: map[string]logMonitorPlayerRow{"玩家甲": online("203.0.113.9")},
		},
		{
			name:       "TShock Chinese join and leave pair up",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 203.0.113.9:5000正在连接……",
				"[STDOUT] 玩家甲进入了游戏。",
				"[STDOUT] 玩家甲离开了游戏。",
			},
			want: map[string]logMonitorPlayerRow{"玩家甲": leftAfterOneSession("203.0.113.9")},
		},
		// L1: DisplayIPToAdmins adds "{0}进入了游戏，IP：{1}。" after the plain
		// join; on its own it is a silent join of a waiting connection.
		{
			name:       "TShock Chinese silent join with its address",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.10:5000正在连接……",
				"[STDOUT] 玩家乙进入了游戏，IP：203.0.113.10。",
			},
			want: map[string]logMonitorPlayerRow{"玩家乙": online("203.0.113.10")},
		},
		{
			name:       "TShock Chinese plain and address join lines are one session",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.11:5001正在连接……",
				"[STDOUT] 玩家丙进入了游戏。",
				"[STDOUT] 玩家丙进入了游戏，IP：203.0.113.11。",
				"[STDOUT] 玩家丙离开了游戏。",
			},
			want: map[string]logMonitorPlayerRow{"玩家丙": leftAfterOneSession("203.0.113.11")},
		},
		{
			name:       "TShock Chinese chat cannot fake the address join",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines:      []string{"[STDOUT] bob: alice进入了游戏，IP：203.0.113.12。"},
			want:       map[string]logMonitorPlayerRow{},
		},
		// L2: names that end with "(...)" keep it.
		{
			name:       "vanilla Chinese name ending with a number in parentheses",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 127.0.0.1:51004正在连接……",
				"[STDOUT] x(1)已加入。",
				"[STDOUT] x(1)已离开。",
			},
			want: map[string]logMonitorPlayerRow{"x(1)": leftAfterOneSession("127.0.0.1")},
		},
		{
			name:       "vanilla Chinese name starting with parentheses",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] (a)b已加入。", "[STDOUT] (a)b已离开。"},
			want:       map[string]logMonitorPlayerRow{"(a)b": leftAfterOneSession("")},
		},
		{
			name:       "vanilla Chinese name with a Chinese parenthesized part",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] 名字(测试)已加入。", "[STDOUT] 名字(测试)已离开。"},
			want:       map[string]logMonitorPlayerRow{"名字(测试)": leftAfterOneSession("")},
		},
		{
			name:       "vanilla Chinese name is not confused with a player named without the suffix",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] x已加入。", "[STDOUT] x(1)已加入。", "[STDOUT] x(1)已离开。"},
			want: map[string]logMonitorPlayerRow{
				"x":    online(""),
				"x(1)": leftAfterOneSession(""),
			},
		},
		// L2: the optional group was TShock's GeoIP country ("{0}({1})加入了服务器。").
		{
			name:       "TShock GeoIP Chinese join removes only the country",
			serverType: "tshock",
			lines:      []string{"[STDOUT] x(1)(N/A)加入了服务器。", "[STDOUT] x(1)离开了游戏。"},
			want:       map[string]logMonitorPlayerRow{"x(1)": leftAfterOneSession("")},
		},
		// F4: only "Name (address:port)" after a space is the legacy address.
		{
			name:       "vanilla English name ending with a colon pair in parentheses",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] Lv(1:2) has joined.", "[STDOUT] Lv(1:2) has left."},
			want:       map[string]logMonitorPlayerRow{"Lv(1:2)": leftAfterOneSession("")},
		},
		{
			name:       "TShock English name ending with hex and a port-like number",
			serverType: "tshock",
			lines:      []string{"[STDOUT] Cafe(be:7) has joined.", "[STDOUT] Cafe(be:7) has left."},
			want:       map[string]logMonitorPlayerRow{"Cafe(be:7)": leftAfterOneSession("")},
		},
		{
			name:       "English name with a spaced pair that is not an address",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] Bob (1:2) has joined.", "[STDOUT] Bob (1:2) has left."},
			want:       map[string]logMonitorPlayerRow{"Bob (1:2)": leftAfterOneSession("")},
		},
		// No server prints "Name (address:port) has joined."; earlier versions
		// split it, so a player could pick a name ending in an address and be
		// recorded as another player with an address of their choice.
		{
			name:       "English name ending with an address in parentheses keeps it",
			serverType: "tshock",
			lines:      []string{"[STDOUT] Bob (198.51.100.7:4123) has joined.", "[STDOUT] Bob (198.51.100.7:4123) has left."},
			want:       map[string]logMonitorPlayerRow{"Bob (198.51.100.7:4123)": leftAfterOneSession("")},
		},
		{
			name:       "tModLoader name ending with an address is not an online player's join",
			serverType: "tmodloader",
			lines:      spoofedAddressJoinLines,
			want:       spoofedAddressJoinWant,
		},
		{
			name:       "vanilla name ending with an address is not an online player's join",
			serverType: "vanilla",
			lines:      spoofedAddressJoinLines,
			want:       spoofedAddressJoinWant,
		},
		{
			name:       "TShock name ending with an address is not an online player's join",
			serverType: "tshock",
			lines:      spoofedAddressJoinLines,
			want:       spoofedAddressJoinWant,
		},
		{
			name:       "TShock GeoIP Chinese join of a name with Chinese parentheses",
			serverType: "tshock",
			lines:      []string{"[STDOUT] 名字(测试)(China)加入了服务器。", "[STDOUT] 名字(测试)离开了游戏。"},
			want:       map[string]logMonitorPlayerRow{"名字(测试)": leftAfterOneSession("")},
		},
		{
			name:       "TShock GeoIP Chinese join with a country containing parentheses",
			serverType: "tshock",
			lines:      []string{"[STDOUT] p(Holy See (Vatican City State))加入了服务器。", "[STDOUT] p离开了游戏。"},
			want:       map[string]logMonitorPlayerRow{"p": leftAfterOneSession("")},
		},
		// L3: no "Player " prefix exists in any server format.
		{
			name:       "player named Player One keeps the whole name",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] Player One has joined.", "[STDOUT] Player One has left."},
			want:       map[string]logMonitorPlayerRow{"Player One": leftAfterOneSession("")},
		},
		// L3: TShock GeoIP "{0} ({1}) has joined." followed by the plain leave.
		{
			name:       "TShock GeoIP English join pairs with the leave",
			serverType: "tshock",
			tshock:     tshockGeoIP,
			lines:      []string{"[STDOUT] Alice (United States) has joined.", "[STDOUT] Alice has left."},
			want:       map[string]logMonitorPlayerRow{"Alice": leftAfterOneSession("")},
		},
		{
			name:       "TShock GeoIP English join and a later plain join are one player",
			serverType: "tshock",
			tshock:     tshockGeoIP,
			lines: []string{
				"[STDOUT] Alice (United States) has joined.",
				"[STDOUT] Alice has left.",
				"[STDOUT] Alice has joined.",
			},
			want: map[string]logMonitorPlayerRow{"Alice": {status: "online", sessions: 2, open: 1}},
		},
		{
			name:       "TShock GeoIP English join with an unknown country",
			serverType: "tshock",
			tshock:     tshockGeoIP,
			lines:      []string{"[STDOUT] Eng(1) (N/A) has joined.", "[STDOUT] Eng(1) has left."},
			want:       map[string]logMonitorPlayerRow{"Eng(1)": leftAfterOneSession("")},
		},
		{
			name:       "TShock GeoIP English join of a name ending with a country",
			serverType: "tshock",
			tshock:     tshockGeoIP,
			lines:      []string{"[STDOUT] Bob (China) (Germany) has joined.", "[STDOUT] Bob (China) has left."},
			want:       map[string]logMonitorPlayerRow{"Bob (China)": leftAfterOneSession("")},
		},
		{
			name:       "TShock English name ending with parentheses that are not a country",
			serverType: "tshock",
			tshock:     tshockGeoIP,
			lines:      []string{"[STDOUT] Bob (AFK) has joined.", "[STDOUT] Bob (AFK) has left."},
			want:       map[string]logMonitorPlayerRow{"Bob (AFK)": leftAfterOneSession("")},
		},
		// F2: with GeoIP off (TShock 5.2.4's default) no country is printed,
		// so a name that ends like one is the whole name.
		{
			name:       "TShock without GeoIP keeps a name ending with a country",
			serverType: "tshock",
			lines:      []string{"[STDOUT] Bob (China) has joined.", "[STDOUT] Bob (China) has left."},
			want:       map[string]logMonitorPlayerRow{"Bob (China)": leftAfterOneSession("")},
		},
		{
			name:       "TShock without GeoIP does not put a guest under an existing player",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines: []string{
				"[STDOUT] 198.51.100.20:2000 is connecting...",
				"[STDOUT] Admin has joined.",
				"[STDOUT] Admin has joined. IP: 198.51.100.20",
				"[STDOUT] Admin has left.",
				"[STDOUT] 203.0.113.21:2100 is connecting...",
				"[STDOUT] Admin (N/A) has joined.",
				"[STDOUT] Admin (N/A) has joined. IP: 203.0.113.21",
			},
			want: map[string]logMonitorPlayerRow{
				"Admin":       leftAfterOneSession("198.51.100.20"),
				"Admin (N/A)": online("203.0.113.21"),
			},
		},
		{
			name:       "vanilla never prints a country",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] Bob (China) has joined.", "[STDOUT] Bob (China) has left."},
			want:       map[string]logMonitorPlayerRow{"Bob (China)": leftAfterOneSession("")},
		},
		// L3: GeoIP join plus DisplayIPToAdmins is one person, not two.
		{
			name:       "TShock GeoIP and address join lines are one player",
			serverType: "tshock",
			tshock:     tshockGeoIPAndAddress,
			lines: []string{
				"[STDOUT] 203.0.113.12:5002 is connecting...",
				"[STDOUT] Player One (Germany) has joined.",
				"[STDOUT] Player One has joined. IP: 203.0.113.12",
				"[STDOUT] Player One has left.",
			},
			want: map[string]logMonitorPlayerRow{"Player One": leftAfterOneSession("203.0.113.12")},
		},
		{
			name:       "TShock English chat cannot fake the address join",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines:      []string{"[STDOUT] bob: alice has joined. IP: 203.0.113.12"},
			want:       map[string]logMonitorPlayerRow{},
		},
		// TShock chat is "{prefix}{name}{suffix}: {text}"; text that starts
		// with the sentence leaves only "bob:" in front of " has joined.".
		{
			name:       "TShock English chat starting with the address join sentence is not a join",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines:      []string{"[STDOUT] bob: has joined. IP: 203.0.113.12"},
			want:       map[string]logMonitorPlayerRow{},
		},
		{
			name:       "TShock English chat with a group prefix starting with the address join sentence is not a join",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines:      []string{"[STDOUT] [Admin]bob: has joined. IP: 203.0.113.12"},
			want:       map[string]logMonitorPlayerRow{},
		},
		{
			name:       "TShock English chat naming a pending address does not take it from the joining player",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.12:5002 is connecting...",
				"[STDOUT] bob: has joined. IP: 203.0.113.12",
				"[STDOUT] Alice has joined.",
			},
			want: map[string]logMonitorPlayerRow{"Alice": online("203.0.113.12")},
		},
		{
			name:       "vanilla chat starting with the address join sentence is not a join",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] <bob> has joined. IP: 203.0.113.12"},
			want:       map[string]logMonitorPlayerRow{},
		},
		{
			name:       "team change is not a join",
			serverType: "vanilla",
			lines:      []string{"[STDOUT] Alice has joined the red team."},
			want:       map[string]logMonitorPlayerRow{},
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
				t.Fatalf("%s players after %q =\n%+v\nwant\n%+v", testCase.serverType, testCase.lines, got, testCase.want)
			}
		})
	}
}

// F1-bis: TShock prints "{0} has joined. IP: {1}" only with DisplayIPToAdmins
// and right after the join broadcast. Chat is "{prefix}{name}{suffix}: {text}"
// (default ChatFormat "{1}{2}{3}: {4}"), so a player named
// "Bob has joined. IP" who types an address prints the same line; that must
// not change Bob's address, create a player, or use up a pending connection.
func TestTShockAddressLineIsOnlyTrustedRightAfterItsJoin(t *testing.T) {
	testCases := []struct {
		name       string
		serverType string // "tshock" when empty
		tshock     tshockJoinAnnouncements
		lines      []string
		want       map[string]logMonitorPlayerRow
	}{
		{
			name: "without DisplayIPToAdmins every address line is chat",
			lines: []string{
				"[STDOUT] 203.0.113.9:5000 is connecting...",
				"[STDOUT] Bob has joined.",
				"[STDOUT] Bob has joined. IP: 198.51.100.66",
				"[STDOUT] Admin has joined. IP: 198.51.100.66",
			},
			want: map[string]logMonitorPlayerRow{"Bob": online("203.0.113.9")},
		},
		{
			name:   "the address line directly after the join is that join's address",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.9:5000 is connecting...",
				"[STDOUT] Bob has joined.",
				"[STDOUT] 198.51.100.3:3000 is connecting...",
				"[STDOUT] Bob has joined. IP: 203.0.113.9",
				"[STDOUT] Carol has joined.",
			},
			want: map[string]logMonitorPlayerRow{
				"Bob":   online("203.0.113.9"),
				"Carol": online("198.51.100.3"),
			},
		},
		{
			name:   "a player named after the sentence cannot change an online player's address",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.9:5000 is connecting...",
				"[STDOUT] Bob has joined.",
				"[STDOUT] Bob has joined. IP: 203.0.113.9",
				"[STDOUT] 198.51.100.66:6000 is connecting...",
				"[STDOUT] Bob has joined. IP has joined.",
				"[STDOUT] Bob has joined. IP has joined. IP: 198.51.100.66",
				"[STDOUT] Bob has joined. IP: 203.0.113.77",
			},
			want: map[string]logMonitorPlayerRow{
				"Bob":                online("203.0.113.9"),
				"Bob has joined. IP": online("198.51.100.66"),
			},
		},
		{
			name:   "a player named after the sentence cannot create a player without a connection",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 198.51.100.7:4000 is connecting...",
				"[STDOUT] Admin has joined. IP has joined.",
				"[STDOUT] Admin has joined. IP has joined. IP: 198.51.100.7",
				"[STDOUT] Admin has joined. IP: 203.0.113.66",
			},
			want: map[string]logMonitorPlayerRow{"Admin has joined. IP": online("198.51.100.7")},
		},
		{
			name:   "a player named after the sentence cannot create a player with a second connection of their own",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 198.51.100.7:4000 is connecting...",
				"[STDOUT] Admin has joined. IP has joined.",
				"[STDOUT] Admin has joined. IP has joined. IP: 198.51.100.7",
				"[STDOUT] 198.51.100.7:4001 is connecting...",
				"[STDOUT] Admin has joined. IP: 198.51.100.7",
				"[STDOUT] 203.0.113.8:8000 is connecting...",
				"[STDOUT] Guest has joined.",
				"[STDOUT] Guest has joined. IP: 203.0.113.8",
			},
			want: map[string]logMonitorPlayerRow{
				"Admin has joined. IP": online("198.51.100.7"),
				"Guest":                online("203.0.113.8"),
			},
		},
		{
			// The attacker's own join line was Uncertain, so it is parked and
			// no session is open, yet the attacker is online and can chat.
			name:   "a player whose join is parked cannot type a silent join",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.9:5000 is connecting...",
				"[STDOUT] alice has joined.",
				"[STDOUT] 198.51.100.7:4000 is connecting...",
				"[STDOUT?] bob has joined. IP has joined.",
				"[STDOUT] 198.51.100.7:4001 is connecting...",
				"[STDOUT] bob has joined. IP: 198.51.100.7",
			},
			want: map[string]logMonitorPlayerRow{"alice": online("203.0.113.9")},
		},
		{
			name:   "a group prefix in front of the typed sentence changes nothing",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 198.51.100.7:4000 is connecting...",
				"[STDOUT] Admin has joined. IP has joined.",
				"[STDOUT] 198.51.100.7:4001 is connecting...",
				"[STDOUT] [Guest] Admin has joined. IP: 198.51.100.7",
			},
			want: map[string]logMonitorPlayerRow{"Admin has joined. IP": online("198.51.100.7")},
		},
		{
			name:   "a line between the join and the address line breaks the pair",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.9:5000 is connecting...",
				"[STDOUT] Bob has joined.",
				"[STDOUT] Saving world...",
				"[STDOUT] Bob has joined. IP: 198.51.100.66",
			},
			want: map[string]logMonitorPlayerRow{"Bob": online("203.0.113.9")},
		},
		// F3: a connection that closed silently (Terraria 1.4.5 prints no
		// close line) is still waiting, so the plain join cannot tell it from
		// the player's own and gets no address. The address line gives the
		// player's address and uses up the own connection; Carol's own
		// connection waits next to the stale one, so she gets none either.
		{
			name:   "the address line corrects a join that took a stale connection",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 198.51.100.1:1000 is connecting...",
				"[STDOUT] 203.0.113.5:5000 is connecting...",
				"[STDOUT] Bob has joined.",
				"[STDOUT] Bob has joined. IP: 203.0.113.5",
				"[STDOUT] 203.0.113.6:6000 is connecting...",
				"[STDOUT] Carol has joined.",
			},
			want: map[string]logMonitorPlayerRow{
				"Bob":   online("203.0.113.5"),
				"Carol": online(""),
			},
		},
		{
			name:   "the Chinese address line corrects a join that took a stale connection",
			tshock: tshockAddress,
			lines: []string{
				"[STDOUT] 198.51.100.1:1000正在连接……",
				"[STDOUT] 203.0.113.5:5000正在连接……",
				"[STDOUT] 玩家甲进入了游戏。",
				"[STDOUT] 玩家甲进入了游戏，IP：203.0.113.5。",
				"[STDOUT] 203.0.113.6:6000正在连接……",
				"[STDOUT] 玩家乙进入了游戏。",
				"[STDOUT] 玩家乙进入了游戏，IP：203.0.113.6。",
			},
			want: map[string]logMonitorPlayerRow{
				"玩家甲": online("203.0.113.5"),
				"玩家乙": online("203.0.113.6"),
			},
		},
		{
			name:       "vanilla never prints an address line",
			serverType: "vanilla",
			tshock:     tshockAddress,
			lines: []string{
				"[STDOUT] 203.0.113.9:5000 is connecting...",
				"[STDOUT] Bob has joined.",
				"[STDOUT] Bob has joined. IP: 198.51.100.66",
				"[STDOUT] Bob进入了游戏，IP：198.51.100.66。",
			},
			want: map[string]logMonitorPlayerRow{"Bob": online("203.0.113.9")},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			serverType := testCase.serverType
			if serverType == "" {
				serverType = "tshock"
			}
			fixture := newLogMonitorLineFixture(t, serverType, 1)
			room := fixture.rooms[0]
			writeRoomTShockConfig(t, room.ID, testCase.tshock)
			for _, line := range testCase.lines {
				fixture.monitor.parseRoomLine(line, room.ID, room.ServerType)
			}
			if got := fixture.playerRows(t); !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("players after %q =\n%+v\nwant\n%+v", testCase.lines, got, testCase.want)
			}
			for name, want := range testCase.want {
				if got := fixture.openSessionIP(t, name); want.open > 0 && got != want.ip {
					t.Fatalf("open session of %s has address %q, want %q", name, got, want.ip)
				}
			}
		})
	}
}

func (fixture *logMonitorLineFixture) openSessionIP(t *testing.T, playerName string) string {
	t.Helper()
	var ipAddress string
	err := fixture.monitor.db.QueryRow(`
		SELECT COALESCE(s.ip_address, '') FROM player_sessions s
		JOIN players p ON p.id = s.player_id
		WHERE p.name = ? AND s.leave_time IS NULL
	`, playerName).Scan(&ipAddress)
	if err != nil {
		t.Fatalf("read open session of %s: %v", playerName, err)
	}
	return ipAddress
}

// The settings come from the room's own TShock directory; GeoIP is only on
// with GeoIP.dat, which TShock opens at startup.
func TestReadTShockJoinAnnouncements(t *testing.T) {
	write := func(t *testing.T, content string, geoIPData bool) string {
		dir := t.TempDir()
		if content != "" {
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(content), 0644); err != nil {
				t.Fatalf("write config: %v", err)
			}
		}
		if geoIPData {
			if err := os.WriteFile(filepath.Join(dir, "GeoIP.dat"), []byte("geoip"), 0644); err != nil {
				t.Fatalf("write GeoIP database: %v", err)
			}
		}
		return dir
	}
	both := `{"Settings": {"EnableGeoIP": true, "DisplayIPToAdmins": true}}`
	testCases := []struct {
		name      string
		content   string
		geoIPData bool
		want      tshockJoinAnnouncements
	}{
		{name: "missing config assumes nothing", geoIPData: true},
		{name: "TShock 5.2.4 defaults", content: `{"Settings": {"EnableGeoIP": false, "DisplayIPToAdmins": false}}`, geoIPData: true},
		{name: "TShock 6.2.1 defaults", content: both, geoIPData: true, want: tshockGeoIPAndAddress},
		{name: "GeoIP without its database prints no country", content: both, want: tshockAddress},
		{name: "byte order mark", content: "\ufeff" + both, geoIPData: true, want: tshockGeoIPAndAddress},
		{name: "unreadable config assumes nothing", content: `{"Settings": {`, geoIPData: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := write(t, testCase.content, testCase.geoIPData)
			if got := readTShockJoinAnnouncements(dir); got != testCase.want {
				t.Fatalf("announcements=%+v, want %+v", got, testCase.want)
			}
		})
	}
}

// L6: a connection that closes before joining must not hand its address to
// the next player. The first sequence is the one recorded on the v1.5.5 QA
// host (two probe connections, then IpBob from 203.0.113.9), where IpBob was
// stored with 127.0.0.1.
func TestPendingConnectionIsDroppedWhenItClosesBeforeJoining(t *testing.T) {
	testCases := []struct {
		name       string
		serverType string
		tshock     tshockJoinAnnouncements
		lines      []string
		want       map[string]logMonitorPlayerRow
	}{
		{
			name:       "vanilla Chinese probe connections before a join",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 127.0.0.1:33504正在连接……",
				"[STDOUT] 127.0.0.1:33504断开了连接……",
				"[STDOUT] 127.0.0.1:33512正在连接……",
				"[STDOUT] 127.0.0.1:33512断开了连接……",
				"[STDOUT] 203.0.113.9:5000正在连接……",
				"[STDOUT] IpBob已加入。",
				"[STDOUT] 203.0.113.10:5001正在连接……",
				"[STDOUT] IpCarol已加入。",
			},
			want: map[string]logMonitorPlayerRow{
				"IpBob":   online("203.0.113.9"),
				"IpCarol": online("203.0.113.10"),
			},
		},
		{
			name:       "vanilla Chinese close out of order matches the endpoint",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 198.51.100.1:48416正在连接……",
				"[STDOUT] 203.0.113.2:48424正在连接……",
				"[STDOUT] 198.51.100.1:48416断开了连接……",
				"[STDOUT] 玩家乙已加入。",
			},
			want: map[string]logMonitorPlayerRow{"玩家乙": online("203.0.113.2")},
		},
		{
			name:       "English connection lines",
			serverType: "tmodloader",
			lines: []string{
				"[STDOUT] 198.51.100.1:1000 is connecting...",
				"[STDOUT] 198.51.100.1:1000 lost connection...",
				"[STDOUT] 203.0.113.3:3000 is connecting...",
				"[STDOUT] Carol has joined.",
			},
			want: map[string]logMonitorPlayerRow{"Carol": online("203.0.113.3")},
		},
		{
			name:       "the close of a joined player leaves the next connection alone",
			serverType: "vanilla",
			lines: []string{
				"[STDOUT] 198.51.100.4:4000正在连接……",
				"[STDOUT] 玩家甲已加入。",
				"[STDOUT] 203.0.113.5:5000正在连接……",
				"[STDOUT] 玩家甲已离开。",
				"[STDOUT] 198.51.100.4:4000断开了连接……",
				"[STDOUT] 玩家乙已加入。",
			},
			want: map[string]logMonitorPlayerRow{
				"玩家甲": leftAfterOneSession("198.51.100.4"),
				"玩家乙": online("203.0.113.5"),
			},
		},
		// The reused endpoint replaces the socket that closed silently, so
		// two connections from different addresses wait for two joins: each
		// join could own either, and neither gets a guessed address.
		{
			name:       "a reused endpoint replaces the socket that closed silently",
			serverType: "tshock",
			lines: []string{
				"[STDOUT] 198.51.100.6:6000正在连接……",
				"[STDOUT] 203.0.113.7:7000正在连接……",
				"[STDOUT] 198.51.100.6:6000正在连接……",
				"[STDOUT] 玩家丁进入了游戏。",
				"[STDOUT] 玩家戊进入了游戏。",
			},
			want: map[string]logMonitorPlayerRow{
				"玩家丁": online(""),
				"玩家戊": online(""),
			},
		},
		{
			name:       "a silent TShock join with its address uses up its connection",
			serverType: "tshock",
			tshock:     tshockAddress,
			lines: []string{
				"[STDOUT] 198.51.100.8:8000 is connecting...",
				"[STDOUT] Admin has joined. IP: 198.51.100.8",
				"[STDOUT] 203.0.113.9:9000 is connecting...",
				"[STDOUT] Guest has joined.",
			},
			want: map[string]logMonitorPlayerRow{
				"Admin": online("198.51.100.8"),
				"Guest": online("203.0.113.9"),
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
