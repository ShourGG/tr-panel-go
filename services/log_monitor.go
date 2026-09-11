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
	ansiEscapeRegexp   = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	logTimestampRegexp = regexp.MustCompile(`^\d{1,2}:\d{2}:\d{2}(?:\.\d+)?\s*[:|\-]?\s*`)
	playerJoinRegexp   = regexp.MustCompile(`(?i)^(?:Player\s+)?(.+?)(?:\s*\(([0-9A-Fa-f:.]+):\d+\))?\s+has joined\b`)
	playerLeaveRegexp  = regexp.MustCompile(`(?i)^(?:Player\s+)?(.+?)\s+has left\b`)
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
		m.parseLine(line, roomID)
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
func (m *LogMonitor) parseLine(line string, roomID int) {
	normalizedLine := normalizeLogMonitorLine(line)

	connectingPattern := regexp.MustCompile(`([0-9]{1,3}(?:\.[0-9]{1,3}){3}):(\d+)正在连接`)
	if matches := connectingPattern.FindStringSubmatch(normalizedLine); matches != nil {
		m.enqueuePendingPlayerIP(roomID, matches[1])
		return
	}

	if matches := playerJoinRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		playerName := strings.TrimSpace(matches[1])
		ipAddress := ""
		if len(matches) > 2 {
			ipAddress = strings.TrimSpace(matches[2])
		}
		m.handlePlayerJoin(playerName, ipAddress, roomID)
		return
	}

	if matches := chinesePlayerJoinRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		playerName := strings.TrimSpace(matches[1])
		ipAddress := m.dequeuePendingPlayerIP(roomID)
		m.handlePlayerJoin(playerName, ipAddress, roomID)
		return
	}

	if matches := playerLeaveRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		playerName := strings.TrimSpace(matches[1])
		m.handlePlayerLeave(playerName, roomID)
		return
	}

	if matches := chinesePlayerLeaveRegexp.FindStringSubmatch(normalizedLine); matches != nil {
		playerName := strings.TrimSpace(matches[1])
		m.handlePlayerLeave(playerName, roomID)
		return
	}
}

func normalizeLogMonitorLine(line string) string {
	trimmed := ansiEscapeRegexp.ReplaceAllString(strings.TrimSpace(line), "")
	for strings.HasPrefix(trimmed, "[STDOUT]") {
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "[STDOUT]"))
	}
	// Terraria, tModLoader and TShock prepend different logger prefixes. The
	// event itself is always after the last bracketed prefix when one exists.
	if lastBracket := strings.LastIndex(trimmed, "]"); lastBracket >= 0 {
		trimmed = trimmed[lastBracket+1:]
	}
	trimmed = logTimestampRegexp.ReplaceAllString(trimmed, "")
	trimmed = strings.TrimSpace(strings.TrimLeft(trimmed, ":|->"))
	return trimmed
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
	m.updatePlayerStatus(playerID, roomID, "offline")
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
