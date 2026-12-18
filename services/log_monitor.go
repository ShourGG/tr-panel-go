package services

import (
	"bufio"
	"database/sql"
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
	pendingPlayerIPs      map[int][]string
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
}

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
	// "127.0.0.1:4124正在连接……" precedes Chinese join lines without an address.
	playerConnectingRegexp = regexp.MustCompile(`([0-9]{1,3}(?:\.[0-9]{1,3}){3}):(\d+)正在连接`)
	playerJoinRegexp       = regexp.MustCompile(`(?i)^(?:Player\s+)?(.+?)(?:\s*\(([0-9A-Fa-f:.]+):\d+\))?\s+has joined\b`)
	playerLeaveRegexp      = regexp.MustCompile(`(?i)^(?:Player\s+)?(.+?)\s+has left\b`)
	// TShock's Chinese localization uses "加入了服务器" / "离开了游戏"
	// and may include the unauthenticated account marker "(N/A)". Keep the
	// older concise "已加入" / "已离开" forms for existing servers.
	chinesePlayerJoinRegexp  = regexp.MustCompile(`^(.+?)(?:\s*\([^)]*\))?\s*(?:已加入|加入了服务器)。?$`)
	chinesePlayerLeaveRegexp = regexp.MustCompile(`^(.+?)(?:\s*\([^)]*\))?\s*(?:已离开|离开了游戏)。?$`)
)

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
		pendingPlayerIPs:   make(map[int][]string),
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
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		m.parseRoomLine(line, roomID, currentRoom.ServerType)
	}
	if err := scanner.Err(); err != nil {
		log.Printf("Error reading log file %s: %v", logFile, err)
	}
	m.positionMutex.Lock()
	m.lastReadPos[logFile] = currentSize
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
	m.mu.Unlock()
}

type logMonitorEventKind int

const (
	logMonitorEventNone logMonitorEventKind = iota
	logMonitorEventConnecting
	logMonitorEventJoin
	logMonitorEventLeave
)

// logMonitorEvent is the room-independent interpretation of one console line.
// pendingIP marks join formats that carry no address; their IP comes from the
// preceding "正在连接" line of the same room.
type logMonitorEvent struct {
	kind       logMonitorEventKind
	playerName string
	ipAddress  string
	pendingIP  bool
}

func parseLogMonitorEvent(line, serverType string) logMonitorEvent {
	normalizedLine := normalizeLogMonitorLineForServer(line, serverType)
	if normalizedLine == "" || logChatLineRegexp.MatchString(normalizedLine) {
		return logMonitorEvent{}
	}

	if matches := playerConnectingRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		return logMonitorEvent{kind: logMonitorEventConnecting, ipAddress: matches[1]}
	}

	if matches := playerJoinRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		ipAddress := ""
		if len(matches) > 2 {
			ipAddress = strings.TrimSpace(matches[2])
		}
		return newLogMonitorPlayerEvent(logMonitorEventJoin, matches[1], ipAddress, false)
	}

	if matches := chinesePlayerJoinRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		return newLogMonitorPlayerEvent(logMonitorEventJoin, matches[1], "", true)
	}

	if matches := playerLeaveRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		return newLogMonitorPlayerEvent(logMonitorEventLeave, matches[1], "", false)
	}

	if matches := chinesePlayerLeaveRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		return newLogMonitorPlayerEvent(logMonitorEventLeave, matches[1], "", false)
	}
	return logMonitorEvent{}
}

func newLogMonitorPlayerEvent(kind logMonitorEventKind, rawName, ipAddress string, pendingIP bool) logMonitorEvent {
	playerName := strings.TrimSpace(rawName)
	if playerName == "" {
		return logMonitorEvent{}
	}
	return logMonitorEvent{kind: kind, playerName: playerName, ipAddress: ipAddress, pendingIP: pendingIP}
}

func (m *LogMonitor) parseLine(line string, roomID int) {
	m.parseRoomLine(line, roomID, "")
}

func (m *LogMonitor) parseRoomLine(line string, roomID int, serverType string) {
	event := parseLogMonitorEvent(line, serverType)
	switch event.kind {
	case logMonitorEventConnecting:
		m.enqueuePendingPlayerIP(roomID, event.ipAddress)
	case logMonitorEventJoin:
		ipAddress := event.ipAddress
		if event.pendingIP {
			ipAddress = m.dequeuePendingPlayerIP(roomID)
		}
		m.handlePlayerJoin(event.playerName, ipAddress, roomID)
	case logMonitorEventLeave:
		m.handlePlayerLeave(event.playerName, roomID)
	}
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

func (m *LogMonitor) enqueuePendingPlayerIP(roomID int, ipAddress string) {
	ipAddress = strings.TrimSpace(ipAddress)
	if ipAddress == "" {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pendingPlayerIPs[roomID] = append(m.pendingPlayerIPs[roomID], ipAddress)
}

func (m *LogMonitor) dequeuePendingPlayerIP(roomID int) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	pending := m.pendingPlayerIPs[roomID]
	if len(pending) == 0 {
		return ""
	}

	ipAddress := pending[0]
	if len(pending) == 1 {
		delete(m.pendingPlayerIPs, roomID)
	} else {
		m.pendingPlayerIPs[roomID] = pending[1:]
	}

	return ipAddress
}
func (m *LogMonitor) handlePlayerJoin(playerName, ipAddress string, roomID int) {
	playerID := m.getOrCreatePlayerID(playerName, ipAddress, roomID)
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
		JoinTime:  time.Now(),
		IPAddress: ipAddress,
	}
	if err := m.sessionStorage.Create(session); err != nil {
		log.Printf("Failed to create session: %v", err)
		return
	}
	m.updatePlayerStatsOnJoin(playerID)
	m.updatePlayerConnection(playerID, roomID, ipAddress, "online")
	log.Printf("Player %s joined room %d", playerName, roomID)
}
func (m *LogMonitor) handlePlayerLeave(playerName string, roomID int) {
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
	leaveTime := time.Now()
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
	m.updatePlayerStatsOnLeave(playerID, duration)
	m.updatePlayerPresenceAfterLeave(playerID, roomID)
	log.Printf("Player %s left room %d (duration: %d seconds)", playerName, roomID, duration)
}
func (m *LogMonitor) getOrCreatePlayerID(playerName, ipAddress string, roomID int) int {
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
		FirstSeen: time.Now(),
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
func (m *LogMonitor) updatePlayerStatsOnJoin(playerID int) {
	now := time.Now()
	m.statsStorage.IncrementLoginCount(playerID)
	m.statsStorage.UpdateLastLogin(playerID, now)
}
func (m *LogMonitor) updatePlayerStatsOnLeave(playerID int, duration int) {
	now := time.Now()
	m.statsStorage.IncrementPlayTime(playerID, duration)
	m.statsStorage.UpdateLastLogout(playerID, now)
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
