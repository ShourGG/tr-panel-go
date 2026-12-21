package services

import (
	"bufio"
	"database/sql"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/storage"
	"terraria-panel/utils"
	"time"
)

type LogMonitor struct {
	db                    *sql.DB
	roomStorage           storage.RoomStorage
	sessionStorage        storage.PlayerSessionStorage
	statsStorage          storage.PlayerStatsStorage
	dailyStatsStorage     storage.PlayerDailyStatsStorage
	playerNameToID        map[string]int
	pendingPlayerIPs      map[int][]pendingPlayerConnection
	activeRooms           map[int]bool
	mu                    sync.RWMutex
	lastReadPos           map[string]int64
	lastReadGeneration    map[int]uint64
	positionMutex         sync.RWMutex
	stopChan              chan struct{}
	stopOnce              sync.Once
	wg                    sync.WaitGroup
	roomRuntimeActive     func(*models.Room) bool
	roomRuntimeGeneration func(*models.Room) uint64
	roomRuntimeLogStart   func(*models.Room) (int64, bool)
	// roomRuntimeLineArrivals returns when each line of the room log (keyed
	// by the offset just past it) reached the panel, or nil when unknown.
	roomRuntimeLineArrivals func(*models.Room) func(endOffset int64) (time.Time, bool)
	// roomTShockJoinAnnouncements reports what a TShock room adds to its join
	// lines. It reads the room's TShock config and is only asked when a line
	// depends on it.
	roomTShockJoinAnnouncements func(roomID int) tshockJoinAnnouncements
	// lastJoinLine is the join line each room printed last, kept while only
	// connection lines follow it; see applyTShockAddressLine.
	lastJoinLine map[int]roomJoinLine
}

// roomJoinLine is a join line without an address and the address of the
// pending connection it was given.
type roomJoinLine struct {
	playerName string
	ipAddress  string
}

// pendingPlayerConnection is a socket the server announced with
// "正在连接" / "is connecting" that has not produced a join line yet. Join
// lines without an address take the oldest one.
type pendingPlayerConnection struct {
	endpoint string
	ip       string
	seenAt   time.Time
}

// A connection normally joins within seconds; entering a server or account
// password can take a minute or two. Servers before Terraria 1.4.6 print no
// line when a socket closes before joining, so stale entries (port scanners,
// failed or abandoned attempts) are bounded by age and count instead.
const (
	pendingPlayerConnectionMaxAge = 3 * time.Minute
	pendingPlayerConnectionLimit  = 32
)

var statLogMonitorFile = os.Stat

var (
	ansiEscapeRegexp = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	// logConsolePrefixRegexp matches one prefix that is never part of a server
	// event: the panel's own pipe capture marker, or the ": " / "> " prompt that
	// the dedicated server leaves in front of asynchronous console output.
	logConsolePrefixRegexp = regexp.MustCompile(`^(?:\[STD(?:OUT|ERR)\]|[:>](?:\s|$))\s*`)
	// logLoggerPrefixRegexp matches one leading clock or known logger tag, for
	// example "[12:34:56.789]", "12:34:56 | ", "[Server thread/INFO]",
	// "[Terraria]:", "[tML]:" or "[Info]:". It must be followed by whitespace.
	// Arbitrary bracketed text is player content ("[VIP]x", "x[2]") and is
	// deliberately not listed.
	logLoggerPrefixRegexp = regexp.MustCompile(`^(?:` +
		`\[\d{1,2}:\d{2}:\d{2}(?:[.,]\d+)?\]` +
		`|\d{1,2}:\d{2}:\d{2}(?:[.,]\d+)?(?:\s*[:|\-])?` +
		`|\[[^\[\]/]{1,64}/(?i:TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL)\]:?` +
		`|\[(?i:Terraria|tML|tModLoader|TShock|Server API|Server|Trace|Debug|Info|Warn|Warning|Error|Fatal)\]:?` +
		`)(?:\s+|$)`)
	// logChatLineRegexp recognizes chat after normalization: vanilla and
	// tModLoader print "<Name> text", TShock prints "[prefix]Name[suffix]: text".
	// A join/leave sentence inside chat text must never be treated as an event.
	logChatLineRegexp = regexp.MustCompile(`^<[^>]+>|:\s`)

	// The patterns below follow the console strings of the servers the panel
	// runs. Player names are free text: they may contain spaces, brackets and
	// parentheses ("x(1)", "(a)b", "名字(测试)"), so a name is always everything
	// in front of the fixed sentence and nothing is cut from its end unless
	// the format itself puts something there.
	//
	// Terraria (vanilla, tModLoader and the server under TShock) announces each
	// accepted socket with Net.ClientConnecting, "{0} is connecting..." /
	// "{0}正在连接……", and since 1.4.6 a closed one with
	// Net.ClientLostConnection, "{0} lost connection..." / "{0}断开了连接……".
	// {0} is the remote endpoint, "203.0.113.9:5000" for TCP clients.
	playerConnectionRegexp = regexp.MustCompile(`^(\S+?)\s*(is connecting|lost connection|正在连接|断开了连接)(?:\.\.\.|…+)?$`)
	ipv4EndpointRegexp     = regexp.MustCompile(`^(\d{1,3}(?:\.\d{1,3}){3}):\d+$`)
	// A socket the server disconnects itself (wrong version or password, name
	// too long, banned, full, kicked) is announced with CLI.ClientWasBooted,
	// "{0} was booted: {1}" / "{0}已被踢出：{1}", and Terraria 1.4.6 prints no
	// ClientLostConnection line for it. {0} is the remote endpoint here too,
	// also when the socket belongs to a player who has joined: kicking one
	// prints the boot line and then the player's own leave line. {1} is the
	// reason, free text that may hold quotes and colons, so the sentence is
	// anchored at the start: the endpoint has no whitespace and, unlike a
	// vanilla chat line, never starts with "<". Groups: the text in front of
	// the reason, the endpoint.
	playerBootRegexp        = regexp.MustCompile(`^(([^\s<>]+?)(?i: was booted)):(?:\s|$)`)
	chinesePlayerBootRegexp = regexp.MustCompile(`^(([^\s<>]+?)已被踢出)：`)
	// Terraria LegacyMultiplayer.19/20: "{0} has joined." / "{0} has left."
	// (zh-Hans "{0}已加入。" / "{0}已离开。"). TShock replaces the join with
	// its own "{0} has joined." ("{0}进入了游戏。"), with GeoIP enabled
	// "{0} ({1}) has joined." ("{0}({1})加入了服务器。") where {1} is the
	// country, and with DisplayIPToAdmins adds "{0} has joined. IP: {1}"
	// ("{0}进入了游戏，IP：{1}。"). Its leave is "{0} has left."
	// ("{0}离开了游戏。"). The sentences are anchored at the end so that
	// "{0} has joined the red team." is not a join.
	//
	// No server prints "Name (203.0.113.9:5000) has joined.", which earlier
	// panel versions split into a name and an address. Room logs are recreated
	// at every start, so no such old line is read again, and the split let a
	// player named "Bob (::1:0)" join as Bob with an address of their choice.
	// Such a line is the join of the whole name, like every other join.
	playerJoinRegexp = regexp.MustCompile(`(?i)^(.+) has joined\.?$`)
	// Groups: the text in front of the address, the name, the address.
	playerJoinWithIPRegexp   = regexp.MustCompile(`(?i)^((.+) has joined\. IP): ([0-9A-Fa-f:.]+)$`)
	playerLeaveRegexp        = regexp.MustCompile(`(?i)^(.+) has left\.?$`)
	chinesePlayerJoinRegexp  = regexp.MustCompile(`^(.+)(已加入|进入了游戏|加入了服务器)。?$`)
	chineseJoinWithIPRegexp  = regexp.MustCompile(`^((.+)进入了游戏，IP)：([0-9A-Fa-f:.]+)。?$`)
	chinesePlayerLeaveRegexp = regexp.MustCompile(`^(.+)(?:已离开|离开了游戏)。?$`)
)

// TShock's GeoIP join puts the country in parentheses after the name.
const chineseGeoIPJoinSuffix = "加入了服务器"

func NewLogMonitor(
	db *sql.DB,
	roomStorage storage.RoomStorage,
	sessionStorage storage.PlayerSessionStorage,
	statsStorage storage.PlayerStatsStorage,
	dailyStatsStorage storage.PlayerDailyStatsStorage,
) *LogMonitor {
	return &LogMonitor{
		db:                 db,
		roomStorage:        roomStorage,
		sessionStorage:     sessionStorage,
		statsStorage:       statsStorage,
		dailyStatsStorage:  dailyStatsStorage,
		playerNameToID:     make(map[string]int),
		pendingPlayerIPs:   make(map[int][]pendingPlayerConnection),
		activeRooms:        make(map[int]bool),
		lastReadPos:        make(map[string]int64),
		lastReadGeneration: make(map[int]uint64),
		stopChan:           make(chan struct{}),
		roomRuntimeActive: func(room *models.Room) bool {
			process, exists := utils.GetProcess(roomIDForLogMonitorRuntime(room))
			return exists && roomRuntimeProcessIdentityMatches(room, process)
		},
		roomRuntimeGeneration: func(room *models.Room) uint64 {
			process, exists := utils.GetProcess(roomIDForLogMonitorRuntime(room))
			if !exists || !roomRuntimeProcessIdentityMatches(room, process) {
				return 0
			}
			return process.Generation()
		},
		roomRuntimeLogStart: func(room *models.Room) (int64, bool) {
			process, exists := utils.GetProcess(roomIDForLogMonitorRuntime(room))
			if !exists || !roomRuntimeProcessIdentityMatches(room, process) {
				return 0, false
			}
			return process.LogStartOffset()
		},
		roomRuntimeLineArrivals: func(room *models.Room) func(int64) (time.Time, bool) {
			process, exists := utils.GetProcess(roomIDForLogMonitorRuntime(room))
			if !exists || !roomRuntimeProcessIdentityMatches(room, process) {
				return nil
			}
			return process.LogLineArrival
		},
		roomTShockJoinAnnouncements: readRoomTShockJoinAnnouncements,
		lastJoinLine:                make(map[int]roomJoinLine),
	}
}

func roomIDForLogMonitorRuntime(room *models.Room) int {
	if room == nil {
		return 0
	}
	return room.ID
}

// roomRuntimeProcessIdentityMatches is the single ownership check used by
// log consumption and generation-boundary tracking. A PID-only match is not
// sufficient: the operating system can recycle a PID while an exited process
// object remains in the registry, and a zero persisted generation carries no
// proof that the live registry entry owns the room row.
func roomRuntimeProcessIdentityMatches(room *models.Room, process *utils.Process) bool {
	if room == nil || process == nil || room.Status != "running" || room.ID <= 0 ||
		room.PID <= 0 || room.ProcessGeneration == 0 {
		return false
	}
	return process.IsCurrent() && process.IsRunning() &&
		process.GetPID() == room.PID && process.Generation() == room.ProcessGeneration
}
func (m *LogMonitor) Start() {
	log.Println("Starting log monitor service...")
	m.loadPlayerNameCache()
	m.wg.Add(1)
	go m.monitorLoop()
	log.Println("Log monitor service started")
}
func (m *LogMonitor) Stop() {
	log.Println("Stopping log monitor service...")
	m.stopOnce.Do(func() { close(m.stopChan) })
	m.wg.Wait()
	log.Println("Log monitor service stopped")
}
func (m *LogMonitor) loadPlayerNameCache() {
	query := `SELECT id, name FROM players`
	rows, err := m.db.Query(query)
	if err != nil {
		log.Printf("Failed to load player name cache: %v", err)
		return
	}
	defer rows.Close()
	m.mu.Lock()
	defer m.mu.Unlock()
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			continue
		}
		m.playerNameToID[name] = id
	}
	log.Printf("Loaded %d player names into cache", len(m.playerNameToID))
}
func (m *LogMonitor) monitorLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopChan:
			return
		case <-ticker.C:
			m.checkLogs()
		}
	}
}
func (m *LogMonitor) checkLogs() {
	rooms, err := m.roomStorage.GetAll()
	if err != nil {
		log.Printf("Failed to get rooms: %v", err)
		return
	}
	for _, room := range rooms {
		if room.Status == "running" {
			m.processRoomLog(&room)
		}
	}
}
func (m *LogMonitor) processRoomLog(room *models.Room) {
	if room == nil || m.roomStorage == nil {
		return
	}
	roomID := room.ID
	unlock, lockErr := roomcoord.AcquireMutation(roomID)
	if lockErr != nil {
		log.Printf("Failed to acquire room %d log mutation lock: %v", roomID, lockErr)
		return
	}
	defer unlock()

	currentRoom, err := m.roomStorage.GetByID(roomID)
	if err != nil {
		log.Printf("Failed to recheck room %d before reading its log: %v", roomID, err)
		return
	}
	if currentRoom == nil || currentRoom.Status != "running" {
		m.clearRoomReadState(roomID)
		return
	}
	if m.roomRuntimeActive == nil || !m.roomRuntimeActive(currentRoom) {
		return
	}

	logFile := config.RoomLogFile(roomID)
	fileInfo, err := statLogMonitorFile(logFile)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Failed to stat log file %s: %v", logFile, err)
		}
		return
	}
	currentSize := fileInfo.Size()
	m.positionMutex.RLock()
	lastPos, exists := m.lastReadPos[logFile]
	previousGeneration, generationKnown := m.lastReadGeneration[roomID]
	m.positionMutex.RUnlock()
	generation := uint64(0)
	boundaryKnown := false
	if m.roomRuntimeGeneration != nil {
		generation = m.roomRuntimeGeneration(currentRoom)
	}
	if generation > 0 {
		if generationKnown && previousGeneration != generation {
			// A restarted runtime may reuse the same log path. Prefer the byte
			// boundary captured by StartProcess before the new child was started;
			// this keeps new lines written before the next monitor poll while
			// skipping an old append-only tail. If no trustworthy boundary exists,
			// retain the historical conservative skip behavior rather than replaying
			// stale joins from a prior generation.
			if m.roomRuntimeLogStart != nil {
				if boundary, known := m.roomRuntimeLogStart(currentRoom); known && boundary >= 0 {
					if boundary <= currentSize {
						lastPos = boundary
						boundaryKnown = true
					} else {
						lastPos = 0
						boundaryKnown = true
					}
				}
			}
			if !boundaryKnown {
				if exists && currentSize >= lastPos {
					lastPos = currentSize
				} else {
					lastPos = 0
				}
			}
			m.mu.Lock()
			delete(m.pendingPlayerIPs, roomID)
			delete(m.lastJoinLine, roomID)
			m.mu.Unlock()
		}
		m.positionMutex.Lock()
		m.lastReadGeneration[roomID] = generation
		if generationKnown && previousGeneration != generation {
			// Persist either the captured or conservative fallback boundary before
			// the equality fast path below; otherwise the next poll would reuse the
			// previous generation's offset.
			m.lastReadPos[logFile] = lastPos
		}
		m.positionMutex.Unlock()
	}
	if currentSize < lastPos {
		lastPos = 0
	}
	if exists && currentSize == lastPos {
		return
	}
	file, err := os.Open(logFile)
	if err != nil {
		log.Printf("Failed to open log file %s: %v", logFile, err)
		return
	}
	defer file.Close()
	if lastPos > 0 {
		file.Seek(lastPos, 0)
	}
	// Read only up to the size observed above and only whole lines. Lines
	// appended after the stat are read by the next poll instead of twice, and
	// a line the server is still writing is not split into two halves that
	// both fail to parse.
	var lineArrival func(int64) (time.Time, bool)
	if m.roomRuntimeLineArrivals != nil {
		lineArrival = m.roomRuntimeLineArrivals(currentRoom)
	}
	readPos := lastPos
	reader := bufio.NewReader(io.LimitReader(file, currentSize-lastPos))
	for {
		rawLine, readErr := reader.ReadString('\n')
		if !strings.HasSuffix(rawLine, "\n") {
			if readErr != nil && readErr != io.EOF {
				log.Printf("Error reading log file %s: %v", logFile, readErr)
			}
			break
		}
		readPos += int64(len(rawLine))
		// The monitor polls, so a line can be read seconds (or, behind a
		// room lifecycle lock, minutes) after the server printed it. Date
		// the event by the time the panel received the line.
		arrivedAt := time.Now()
		if lineArrival != nil {
			if receivedAt, known := lineArrival(readPos); known {
				arrivedAt = receivedAt
			}
		}
		m.parseRoomLineAt(strings.TrimRight(rawLine, "\r\n"), roomID, currentRoom.ServerType, arrivedAt)
		if readErr != nil {
			break
		}
	}
	m.positionMutex.Lock()
	m.lastReadPos[logFile] = readPos
	m.positionMutex.Unlock()
}

func (m *LogMonitor) clearRoomReadState(roomID int) {
	if m == nil || roomID <= 0 {
		return
	}
	logFile := config.RoomLogFile(roomID)
	m.positionMutex.Lock()
	delete(m.lastReadPos, logFile)
	delete(m.lastReadGeneration, roomID)
	m.positionMutex.Unlock()
	m.mu.Lock()
	delete(m.pendingPlayerIPs, roomID)
	delete(m.lastJoinLine, roomID)
	m.mu.Unlock()
}

type logMonitorEventKind int

const (
	logMonitorEventNone logMonitorEventKind = iota
	logMonitorEventConnecting
	logMonitorEventDisconnected
	// logMonitorEventBooted is a socket the server disconnected itself. It
	// ends only a connection that has not joined; a joined player's leave
	// line follows it.
	logMonitorEventBooted
	logMonitorEventJoin
	logMonitorEventLeave
)

// logMonitorEvent is the room-independent interpretation of one console line.
// pendingIP marks join formats that carry no address; their IP comes from the
// preceding "正在连接" / "is connecting" line of the same room. endpoint is the
// remote address of a connection line.
type logMonitorEvent struct {
	kind       logMonitorEventKind
	playerName string
	ipAddress  string
	endpoint   string
	pendingIP  bool
	// nameWithoutCountry is set for a TShock English join whose name ends
	// with " (Country)". With GeoIP on, TShock added that country and the
	// player is nameWithoutCountry; otherwise it is part of the name.
	nameWithoutCountry string
	// addressLine marks TShock's DisplayIPToAdmins line, and lineHead is its
	// text in front of the address; see applyTShockAddressLine.
	addressLine bool
	lineHead    string
	// chatSpeaker is set for a TShock boot line that holds ": " (every
	// English one, and a Chinese one whose reason holds it): the text in
	// front of the first one, where a chat line has the speaker; see
	// roomPlayerCouldHaveSpokenBoot.
	chatSpeaker string
}

// joinName is the player a join line names, given what the room's TShock
// adds to its join lines.
func (event logMonitorEvent) joinName(announcements tshockJoinAnnouncements) string {
	if event.nameWithoutCountry != "" && announcements.country {
		return event.nameWithoutCountry
	}
	return event.playerName
}

func parseLogMonitorEvent(line, serverType string) logMonitorEvent {
	normalizedLine := normalizeLogMonitorLineForServer(line, serverType)
	if normalizedLine == "" {
		return logMonitorEvent{}
	}
	tshock := logMonitorServerIsTShock(serverType)
	// Only TShock prints "Name has joined. IP: 203.0.113.9". It contains ": "
	// by format, so the chat rule is applied to the text in front of the
	// address: TShock chat is "Name: text", and a chat line that quotes this
	// sentence, even one whose text starts with "has joined.", keeps "Name: "
	// in front of it. A player named "Name has joined. IP" can still type the
	// whole line; applyTShockAddressLine decides whether it is real.
	if tshock {
		if matches := playerJoinWithIPRegexp.FindStringSubmatch(normalizedLine); matches != nil {
			if logChatLineRegexp.MatchString(matches[1]) {
				return logMonitorEvent{}
			}
			return newTShockAddressLineEvent(matches[1], matches[2], matches[3])
		}
	}
	boot, isBoot := parseLogMonitorBootLine(normalizedLine)
	if logChatLineRegexp.MatchString(normalizedLine) {
		// The English boot sentence holds ": " by format and any reason may
		// hold it, so the chat rule is applied to the text in front of the
		// reason, as for the TShock address line above: TShock chat keeps
		// "Name: " in front of a quoted boot sentence. Only a TShock player
		// whose own name holds the endpoint and the sentence can still type
		// such a line.
		if !isBoot {
			return logMonitorEvent{}
		}
		if tshock {
			// The line does not start with "<", so the match is the first
			// ": " and what precedes it is where TShock chat names its speaker.
			boot.chatSpeaker = normalizedLine[:logChatLineRegexp.FindStringIndex(normalizedLine)[0]]
		}
		return boot
	}

	if matches := playerConnectionRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		event := logMonitorEvent{kind: logMonitorEventConnecting, endpoint: matches[1]}
		if matches[2] == "lost connection" || matches[2] == "断开了连接" {
			event.kind = logMonitorEventDisconnected
		}
		if address := ipv4EndpointRegexp.FindStringSubmatch(matches[1]); address != nil {
			event.ipAddress = address[1]
		}
		return event
	}

	if tshock {
		if matches := chineseJoinWithIPRegexp.FindStringSubmatch(normalizedLine); matches != nil {
			return newTShockAddressLineEvent(matches[1], matches[2], matches[3])
		}
	}

	if matches := playerJoinRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		event := newLogMonitorPlayerEvent(logMonitorEventJoin, matches[1], "", true)
		if tshock && event.kind == logMonitorEventJoin {
			event.nameWithoutCountry = tshockEnglishNameWithoutCountry(event.playerName)
		}
		return event
	}

	if matches := chinesePlayerJoinRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		playerName := matches[1]
		if matches[2] == chineseGeoIPJoinSuffix {
			// This sentence only exists as TShock's GeoIP join, so the final
			// parenthesized group is always the country, never the name.
			if name, _, ok := splitTrailingParenthesizedGroup(playerName); ok {
				playerName = name
			}
		}
		return newLogMonitorPlayerEvent(logMonitorEventJoin, playerName, "", true)
	}

	if matches := playerLeaveRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		return newLogMonitorPlayerEvent(logMonitorEventLeave, matches[1], "", false)
	}

	if matches := chinesePlayerLeaveRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		return newLogMonitorPlayerEvent(logMonitorEventLeave, matches[1], "", false)
	}
	// A line that ends with a join or leave sentence stays that event, as
	// before boot lines were read: a player's name may hold "已被踢出：",
	// while no reason the server gives ends with such a sentence.
	if isBoot {
		return boot
	}
	return logMonitorEvent{}
}

// parseLogMonitorBootLine recognizes CLI.ClientWasBooted. The text in front
// of the reason must not look like chat: "x: was booted: y" is TShock chat.
func parseLogMonitorBootLine(normalizedLine string) (logMonitorEvent, bool) {
	matches := playerBootRegexp.FindStringSubmatch(normalizedLine)
	if matches == nil {
		matches = chinesePlayerBootRegexp.FindStringSubmatch(normalizedLine)
	}
	if matches == nil || logChatLineRegexp.MatchString(matches[1]) {
		return logMonitorEvent{}, false
	}
	return logMonitorEvent{kind: logMonitorEventBooted, endpoint: matches[2]}, true
}

// tshockEnglishNameWithoutCountry returns the name in front of a trailing
// " (Country)", or "" when the name does not end with one. TShock's GeoIP
// join "{0} ({1}) has joined." is otherwise the same sentence as its plain
// join, so the caller removes the country only when the room has GeoIP on;
// a player really named "Bob (China)" keeps the whole name everywhere else.
// Only a value TShock can print there counts, so "Bob (AFK)" is never cut.
func tshockEnglishNameWithoutCountry(playerName string) string {
	name, country, ok := splitTrailingParenthesizedGroup(playerName)
	if !ok || !strings.HasSuffix(name, " ") || !isTShockGeoIPCountry(country) {
		return ""
	}
	return strings.TrimSpace(name)
}

// splitTrailingParenthesizedGroup splits "name(group)" at the parenthesis
// that opens the final group, so a country such as "Holy See (Vatican City
// State)" stays whole while "x(1)(N/A)" yields "x(1)". The parentheses are
// ASCII and never part of a multi-byte UTF-8 sequence.
func splitTrailingParenthesizedGroup(value string) (head, group string, ok bool) {
	if !strings.HasSuffix(value, ")") {
		return "", "", false
	}
	depth := 0
	for index := len(value) - 1; index >= 0; index-- {
		switch value[index] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				return value[:index], value[index+1 : len(value)-1], true
			}
		}
	}
	return "", "", false
}

func logMonitorServerIsTShock(serverType string) bool {
	return strings.EqualFold(strings.TrimSpace(serverType), "tshock")
}

func newLogMonitorPlayerEvent(kind logMonitorEventKind, rawName, ipAddress string, pendingIP bool) logMonitorEvent {
	playerName := strings.TrimSpace(rawName)
	if playerName == "" {
		return logMonitorEvent{}
	}
	return logMonitorEvent{kind: kind, playerName: playerName, ipAddress: ipAddress, pendingIP: pendingIP}
}

func newTShockAddressLineEvent(lineHead, rawName, ipAddress string) logMonitorEvent {
	event := newLogMonitorPlayerEvent(logMonitorEventJoin, rawName, ipAddress, false)
	if event.kind == logMonitorEventJoin {
		event.addressLine = true
		event.lineHead = lineHead
	}
	return event
}

func (m *LogMonitor) parseLine(line string, roomID int) {
	m.parseRoomLine(line, roomID, "")
}

func (m *LogMonitor) parseRoomLine(line string, roomID int, serverType string) {
	m.parseRoomLineAt(line, roomID, serverType, time.Now())
}

// parseRoomLineAt applies one room log line that reached the panel at
// arrivedAt. Join and leave times come from arrivedAt, not from when the
// line happens to be parsed.
func (m *LogMonitor) parseRoomLineAt(line string, roomID int, serverType string, arrivedAt time.Time) {
	event := parseLogMonitorEvent(line, serverType)
	previousJoin := m.takeLastJoinLine(roomID, event.kind)
	switch event.kind {
	case logMonitorEventConnecting:
		m.enqueuePendingConnection(roomID, event.endpoint, event.ipAddress, arrivedAt)
	case logMonitorEventDisconnected:
		m.dropPendingConnection(roomID, arrivedAt, func(pending pendingPlayerConnection) bool {
			return pending.endpoint == event.endpoint
		})
	case logMonitorEventBooted:
		// The boot of a joined player's socket matches no pending connection
		// unless that join took another one; either way the socket is gone.
		// The player's session ends with the leave line the server prints
		// next, so a boot line never ends a session itself.
		if event.chatSpeaker != "" && m.roomPlayerCouldHaveSpokenBoot(roomID, event.endpoint, event.chatSpeaker) {
			return
		}
		m.dropPendingConnection(roomID, arrivedAt, func(pending pendingPlayerConnection) bool {
			return pending.endpoint == event.endpoint
		})
	case logMonitorEventJoin:
		if event.addressLine {
			m.applyTShockAddressLine(event, roomID, arrivedAt, previousJoin)
			return
		}
		playerName := event.playerName
		if event.nameWithoutCountry != "" {
			playerName = event.joinName(m.tshockJoinAnnouncementsOf(roomID))
		}
		ipAddress := event.ipAddress
		if event.pendingIP {
			ipAddress = m.dequeuePendingPlayerIP(roomID, arrivedAt)
		}
		m.handlePlayerJoinAt(playerName, ipAddress, roomID, arrivedAt)
		if event.pendingIP {
			m.rememberLastJoinLine(roomID, roomJoinLine{playerName: playerName, ipAddress: ipAddress})
		}
	case logMonitorEventLeave:
		m.handlePlayerLeaveAt(event.playerName, roomID, arrivedAt)
	}
}

// takeLastJoinLine returns the join line the room printed before this line,
// ignoring connection lines, and forgets it unless this is a connection line.
// The server announces sockets from its listener thread, so those lines can
// come between the two lines of one greeting; nothing a player does can (see
// applyTShockAddressLine). Any other line breaks the pair, which only costs
// the address line.
func (m *LogMonitor) takeLastJoinLine(roomID int, kind logMonitorEventKind) roomJoinLine {
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.lastJoinLine[roomID]
	if kind != logMonitorEventConnecting && kind != logMonitorEventDisconnected {
		delete(m.lastJoinLine, roomID)
	}
	return previous
}

func (m *LogMonitor) rememberLastJoinLine(roomID int, join roomJoinLine) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastJoinLine == nil {
		m.lastJoinLine = make(map[int]roomJoinLine)
	}
	m.lastJoinLine[roomID] = join
}

func (m *LogMonitor) tshockJoinAnnouncementsOf(roomID int) tshockJoinAnnouncements {
	if m.roomTShockJoinAnnouncements == nil {
		return tshockJoinAnnouncements{}
	}
	return m.roomTShockJoinAnnouncements(roomID)
}

// applyTShockAddressLine handles TShock's DisplayIPToAdmins line, "{0} has
// joined. IP: {1}" ("{0}进入了游戏，IP：{1}。"). TShock.OnGreetPlayer prints it
// only with DisplayIPToAdmins on, right after the join broadcast and in the
// same call on the server's main thread, where chat is handled too: a line
// directly after the same player's join line is that join's address.
//
// Anything else is either a silent join (a plugin set SilentJoinInProgress,
// so no broadcast came first) or chat: TShock prints chat as
// "{prefix}{name}{suffix}: {text}", so a player named "Bob has joined. IP"
// who types an address prints exactly this line. It is taken as a silent
// join only when no player in the room could have typed it and a pending
// connection from that address is waiting.
func (m *LogMonitor) applyTShockAddressLine(event logMonitorEvent, roomID int, arrivedAt time.Time, previousJoin roomJoinLine) {
	if !m.tshockJoinAnnouncementsOf(roomID).address {
		return
	}
	if previousJoin.playerName != "" && previousJoin.playerName == event.playerName {
		m.correctJoinAddress(previousJoin, event.ipAddress, roomID, arrivedAt)
		return
	}
	if m.roomPlayerIsOnline(roomID, event.playerName) || m.roomPlayerCouldHaveTyped(roomID, event.lineHead) {
		return
	}
	if !m.dropPendingConnection(roomID, arrivedAt, func(pending pendingPlayerConnection) bool {
		return pending.ip == event.ipAddress
	}) {
		return
	}
	m.handlePlayerJoinAt(event.playerName, event.ipAddress, roomID, arrivedAt)
}

// correctJoinAddress records the address TShock printed for the join line
// just before it. That join took the oldest pending connection, which can be
// a socket that closed without a line; then the player's own connection is
// still pending and must not go to the next player.
func (m *LogMonitor) correctJoinAddress(join roomJoinLine, ipAddress string, roomID int, at time.Time) {
	if join.ipAddress == ipAddress {
		return
	}
	m.dropPendingConnection(roomID, at, func(pending pendingPlayerConnection) bool {
		return pending.ip == ipAddress
	})
	playerID := m.getPlayerID(join.playerName)
	if playerID == 0 {
		return
	}
	if _, err := m.db.Exec(
		`UPDATE player_sessions SET ip_address = ? WHERE player_id = ? AND room_id = ? AND leave_time IS NULL`,
		ipAddress, playerID, roomID,
	); err != nil {
		log.Printf("Failed to update session address: %v", err)
	}
	m.updatePlayerConnection(playerID, roomID, ipAddress, "online")
}

// roomPlayerIsOnline reports whether the player has an open session in the
// room. It answers true when that cannot be checked.
func (m *LogMonitor) roomPlayerIsOnline(roomID int, playerName string) bool {
	playerID := m.getPlayerID(playerName)
	if playerID == 0 {
		return false
	}
	activeSession, err := m.sessionStorage.GetActiveSession(playerID, roomID)
	if err != nil {
		log.Printf("Failed to check active session: %v", err)
		return true
	}
	return activeSession != nil
}

// roomPlayerCouldHaveTyped reports whether a player with an open session in
// the room has a name inside lineHead, the part of an address line where a
// chat line has the speaker's prefix, name and suffix. A chatting player's
// own join line was recorded, so their name is known. It answers true when
// that cannot be checked.
func (m *LogMonitor) roomPlayerCouldHaveTyped(roomID int, lineHead string) bool {
	return m.roomOnlinePlayerNameMatches(roomID, func(name string) bool {
		return strings.Contains(lineHead, name)
	})
}

// roomPlayerCouldHaveSpokenBoot reports whether a TShock chat line could
// look like the boot of endpoint whose reason holds ": ". The endpoint has
// no whitespace and the chat text follows ": ", so the endpoint and the boot
// sentence of such a chat line are in front of it, in the speaker's prefix,
// name and suffix, with the endpoint at the start: only a player whose own
// name holds both can type it. A name that holds only the sentence, such as
// "was booted" or "0 was booted", cannot name an endpoint that is waiting to
// join, and must not keep real boots from being read. It answers true when
// that cannot be checked.
func (m *LogMonitor) roomPlayerCouldHaveSpokenBoot(roomID int, endpoint, speaker string) bool {
	return m.roomOnlinePlayerNameMatches(roomID, func(name string) bool {
		holdsSentence := strings.Contains(name, "已被踢出") || strings.Contains(strings.ToLower(name), "was booted")
		return holdsSentence && strings.Contains(name, endpoint) && strings.Contains(speaker, name)
	})
}

// roomOnlinePlayerNameMatches reports whether a player with an open session
// in the room has a name that matches. It answers true when that cannot be
// checked.
func (m *LogMonitor) roomOnlinePlayerNameMatches(roomID int, matches func(name string) bool) bool {
	rows, err := m.db.Query(`
		SELECT DISTINCT p.name FROM player_sessions s
		JOIN players p ON p.id = s.player_id
		WHERE s.room_id = ? AND s.leave_time IS NULL
	`, roomID)
	if err != nil {
		log.Printf("Failed to read online players: %v", err)
		return true
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			log.Printf("Failed to read online player: %v", err)
			return true
		}
		if name != "" && matches(name) {
			return true
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("Failed to read online players: %v", err)
		return true
	}
	return false
}

func normalizeLogMonitorLine(line string) string {
	return normalizeLogMonitorLineForServer(line, "")
}

// normalizeLogMonitorLineForServer removes only prefixes that are known to be
// added in front of a server console line, anchored at the start of the line.
// Text after them is the event itself and is kept verbatim, so player names
// such as "x[2]" or "[VIP]x" and the brackets inside chat messages survive.
func normalizeLogMonitorLineForServer(line, serverType string) string {
	trimmed := strings.TrimSpace(ansiEscapeRegexp.ReplaceAllString(line, ""))
	trimmed = stripLogMonitorPrefixes(trimmed, logConsolePrefixRegexp)
	if logMonitorServerUsesLoggerPrefixes(serverType) {
		trimmed = stripLogMonitorPrefixes(trimmed, logLoggerPrefixRegexp)
	}
	return strings.TrimSpace(trimmed)
}

// logMonitorServerUsesLoggerPrefixes reports whether clocks and logger tags
// may precede events. Vanilla and tModLoader chat always starts with "<Name>",
// so such prefixes cannot come from a player there. TShock prints join/leave
// broadcasts without them, while its chat starts with the player's own name
// ("Name: text"); a player named "[Terraria]" must not be able to turn chat
// into an event, so TShock lines keep everything after the console prefix.
func logMonitorServerUsesLoggerPrefixes(serverType string) bool {
	return !strings.EqualFold(strings.TrimSpace(serverType), "tshock")
}

func stripLogMonitorPrefixes(line string, prefix *regexp.Regexp) string {
	for {
		match := prefix.FindStringIndex(line)
		if match == nil || match[1] == 0 {
			return line
		}
		line = line[match[1]:]
	}
}

func (m *LogMonitor) enqueuePendingConnection(roomID int, endpoint, ipAddress string, seenAt time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending := prunePendingPlayerConnections(m.pendingPlayerIPs[roomID], seenAt)
	// A TCP endpoint is unique while it is connected, so an older entry with
	// the same endpoint is a socket that closed without a "lost connection"
	// line.
	pending = removePendingPlayerConnection(pending, func(entry pendingPlayerConnection) bool {
		return entry.endpoint == endpoint
	})
	pending = append(pending, pendingPlayerConnection{
		endpoint: endpoint,
		ip:       strings.TrimSpace(ipAddress),
		seenAt:   seenAt,
	})
	if len(pending) > pendingPlayerConnectionLimit {
		pending = append([]pendingPlayerConnection(nil), pending[len(pending)-pendingPlayerConnectionLimit:]...)
	}
	m.storePendingPlayerConnections(roomID, pending)
}

// dequeuePendingPlayerIP hands the oldest still-plausible pending connection
// to a join line that carries no address.
func (m *LogMonitor) dequeuePendingPlayerIP(roomID int, joinedAt time.Time) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending := prunePendingPlayerConnections(m.pendingPlayerIPs[roomID], joinedAt)
	if len(pending) == 0 {
		m.storePendingPlayerConnections(roomID, nil)
		return ""
	}
	ipAddress := pending[0].ip
	m.storePendingPlayerConnections(roomID, pending[1:])
	return ipAddress
}

// dropPendingConnection removes the oldest pending connection that matches,
// for a socket that closed or joined without taking its entry, and reports
// whether there was one.
func (m *LogMonitor) dropPendingConnection(roomID int, at time.Time, matches func(pendingPlayerConnection) bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending := prunePendingPlayerConnections(m.pendingPlayerIPs[roomID], at)
	kept := removePendingPlayerConnection(pending, matches)
	m.storePendingPlayerConnections(roomID, kept)
	return len(kept) != len(pending)
}

// storePendingPlayerConnections must be called with m.mu held.
func (m *LogMonitor) storePendingPlayerConnections(roomID int, pending []pendingPlayerConnection) {
	if len(pending) == 0 {
		delete(m.pendingPlayerIPs, roomID)
		return
	}
	m.pendingPlayerIPs[roomID] = pending
}

func prunePendingPlayerConnections(pending []pendingPlayerConnection, at time.Time) []pendingPlayerConnection {
	for len(pending) > 0 && at.Sub(pending[0].seenAt) > pendingPlayerConnectionMaxAge {
		pending = pending[1:]
	}
	return pending
}

func removePendingPlayerConnection(pending []pendingPlayerConnection, matches func(pendingPlayerConnection) bool) []pendingPlayerConnection {
	for index, entry := range pending {
		if matches(entry) {
			kept := make([]pendingPlayerConnection, 0, len(pending)-1)
			kept = append(kept, pending[:index]...)
			return append(kept, pending[index+1:]...)
		}
	}
	return pending
}

func (m *LogMonitor) handlePlayerJoin(playerName, ipAddress string, roomID int) {
	m.handlePlayerJoinAt(playerName, ipAddress, roomID, time.Now())
}

// handlePlayerJoinAt records a join that happened at joinedAt. A repeated
// join line of a player who is already in the room keeps that session.
func (m *LogMonitor) handlePlayerJoinAt(playerName, ipAddress string, roomID int, joinedAt time.Time) {
	playerID := m.getOrCreatePlayerIDAt(playerName, ipAddress, roomID, joinedAt)
	if playerID == 0 {
		return
	}
	activeSession, err := m.sessionStorage.GetActiveSession(playerID, roomID)
	if err != nil {
		log.Printf("Failed to check active session: %v", err)
		return
	}
	if activeSession != nil {
		m.updatePlayerConnection(playerID, roomID, ipAddress, "online")
		return
	}
	session := &models.PlayerSession{
		PlayerID:  playerID,
		RoomID:    roomID,
		JoinTime:  joinedAt,
		IPAddress: ipAddress,
	}
	if err := m.sessionStorage.Create(session); err != nil {
		log.Printf("Failed to create session: %v", err)
		return
	}
	m.updatePlayerStatsOnJoin(playerID, joinedAt)
	m.updatePlayerConnection(playerID, roomID, ipAddress, "online")
	log.Printf("Player %s joined room %d", playerName, roomID)
}

func (m *LogMonitor) handlePlayerLeaveAt(playerName string, roomID int, leftAt time.Time) {
	playerID := m.getPlayerID(playerName)
	if playerID == 0 {
		return
	}
	activeSession, err := m.sessionStorage.GetActiveSession(playerID, roomID)
	if err != nil {
		log.Printf("Failed to get active session: %v", err)
		return
	}
	if activeSession == nil {
		return
	}
	leaveTime := leftAt
	if leaveTime.Before(activeSession.JoinTime) {
		leaveTime = activeSession.JoinTime
	}
	duration := int(leaveTime.Sub(activeSession.JoinTime).Seconds())
	claimed := true
	if closer, ok := m.sessionStorage.(storage.ActivePlayerSessionCloser); ok {
		var err error
		claimed, err = closer.UpdateLeaveTimeIfActive(activeSession.ID, leaveTime, duration)
		if err != nil {
			log.Printf("Failed to update session: %v", err)
			return
		}
	} else {
		// Keep compatibility with legacy stores. The SQLite production store
		// implements the conditional closer above; this fallback cannot prove
		// ownership and therefore remains best-effort for external adapters.
		if err := m.sessionStorage.UpdateLeaveTime(activeSession.ID, leaveTime, duration); err != nil {
			log.Printf("Failed to update session: %v", err)
			return
		}
	}
	if !claimed {
		// Room shutdown or another duplicate leave already closed the session.
		return
	}
	m.updatePlayerStatsOnLeave(playerID, duration, leaveTime)
	m.updatePlayerPresenceAfterLeave(playerID, roomID)
	log.Printf("Player %s left room %d (duration: %d seconds)", playerName, roomID, duration)
}
func (m *LogMonitor) getOrCreatePlayerID(playerName, ipAddress string, roomID int) int {
	return m.getOrCreatePlayerIDAt(playerName, ipAddress, roomID, time.Now())
}

func (m *LogMonitor) getOrCreatePlayerIDAt(playerName, ipAddress string, roomID int, seenAt time.Time) int {
	m.mu.RLock()
	if id, exists := m.playerNameToID[playerName]; exists {
		m.mu.RUnlock()
		return id
	}
	m.mu.RUnlock()
	query := `SELECT id FROM players WHERE name = ?`
	var id int
	err := m.db.QueryRow(query, playerName).Scan(&id)
	if err == nil {
		m.mu.Lock()
		m.playerNameToID[playerName] = id
		m.mu.Unlock()
		return id
	}
	insertQuery := `INSERT INTO players (name, ip, room_id, status) VALUES (?, ?, ?, 'offline')`
	result, err := m.db.Exec(insertQuery, playerName, ipAddress, roomID)
	if err != nil {
		log.Printf("Failed to create player: %v", err)
		return 0
	}
	newID, err := result.LastInsertId()
	if err != nil {
		log.Printf("Failed to get new player ID: %v", err)
		return 0
	}
	id = int(newID)
	m.mu.Lock()
	m.playerNameToID[playerName] = id
	m.mu.Unlock()
	stats := &models.PlayerStats{
		PlayerID:  id,
		FirstSeen: seenAt,
	}
	m.statsStorage.Create(stats)
	return id
}
func (m *LogMonitor) getPlayerID(playerName string) int {
	m.mu.RLock()
	if id, exists := m.playerNameToID[playerName]; exists {
		m.mu.RUnlock()
		return id
	}
	m.mu.RUnlock()
	query := `SELECT id FROM players WHERE name = ?`
	var id int
	err := m.db.QueryRow(query, playerName).Scan(&id)
	if err != nil {
		return 0
	}
	m.mu.Lock()
	m.playerNameToID[playerName] = id
	m.mu.Unlock()
	return id
}
func (m *LogMonitor) updatePlayerStatsOnJoin(playerID int, joinedAt time.Time) {
	m.statsStorage.IncrementLoginCount(playerID)
	m.statsStorage.UpdateLastLogin(playerID, joinedAt)
}
func (m *LogMonitor) updatePlayerStatsOnLeave(playerID int, duration int, leftAt time.Time) {
	m.statsStorage.IncrementPlayTime(playerID, duration)
	m.statsStorage.UpdateLastLogout(playerID, leftAt)
}
func (m *LogMonitor) updatePlayerStatus(playerID, roomID int, status string) {
	query := `UPDATE players SET status = ?, room_id = ?, last_seen = CURRENT_TIMESTAMP WHERE id = ?`
	if _, err := m.db.Exec(query, status, roomID, playerID); err != nil {
		log.Printf("Failed to update player status: %v", err)
	}
}

// updatePlayerPresenceAfterLeave derives the presence row from the live
// sessions the player still has in other rooms. Player rows are keyed by
// name, so a room switch whose leave line is read after the next room's join
// line, or two same-named players in different rooms, leave another live
// session behind; the player then stays online and points at the room of the
// newest one. Otherwise the player goes offline in the room just left.
//
// A session is live while it is open and its room exists and is running or
// preparing. Open sessions of stopped or deleted rooms are leftovers (v1.0.0
// never closed sessions on stop) and must not pin a player online. Terraria
// rejects a second player with the same name on one server, so another open
// session in the room just left is a leftover as well.
func (m *LogMonitor) updatePlayerPresenceAfterLeave(playerID, roomID int) {
	query := `
		UPDATE players
		SET status = CASE WHEN EXISTS (
				SELECT 1 FROM player_sessions live_session
				JOIN rooms live_room ON live_room.id = live_session.room_id
				WHERE live_session.player_id = players.id AND live_session.leave_time IS NULL
					AND live_session.room_id != ? AND live_room.status IN ('running', 'preparing')
			) THEN 'online' ELSE 'offline' END,
			room_id = COALESCE((
				SELECT live_session.room_id FROM player_sessions live_session
				JOIN rooms live_room ON live_room.id = live_session.room_id
				WHERE live_session.player_id = players.id AND live_session.leave_time IS NULL
					AND live_session.room_id != ? AND live_room.status IN ('running', 'preparing')
				ORDER BY live_session.id DESC LIMIT 1
			), ?),
			last_seen = CURRENT_TIMESTAMP
		WHERE id = ?
	`
	if _, err := m.db.Exec(query, roomID, roomID, roomID, playerID); err != nil {
		log.Printf("Failed to update player status: %v", err)
	}
}

func (m *LogMonitor) updatePlayerConnection(playerID, roomID int, ipAddress, status string) {
	ipAddress = strings.TrimSpace(ipAddress)
	if ipAddress == "" {
		m.updatePlayerStatus(playerID, roomID, status)
		return
	}

	query := `UPDATE players SET ip = ?, status = ?, room_id = ?, last_seen = CURRENT_TIMESTAMP WHERE id = ?`
	if _, err := m.db.Exec(query, ipAddress, status, roomID, playerID); err != nil {
		log.Printf("Failed to update player connection: %v", err)
	}
}
