package services

import (
	"database/sql"
	"errors"
	"log"
	"time"

	"terraria-panel/models"
	"terraria-panel/utils"
)

// Parked events (L1). A join or leave on a line the capture layer marked
// Uncertain ("[STDOUT?] ") may be real: the server printed it right after a
// write that filled the console buffer, such as a long chat. It may also be
// text a player aligned with the buffer so that it starts a write of its
// own. Such a line is parked, by player name, with its arrival time, and
// applied only when a later Whole line proves it:
//
//   - C1, a rejoin proves the leave: Terraria refuses a second player whose
//     name is online, so a Whole join of a player whose session is still open
//     means that session ended. If a leave of the player is parked at or
//     after the session's join, the session closes at the parked time.
//   - C2, a leave proves the join: a Whole leave of a player without an open
//     session means the player was in the room. If a join of the player is
//     parked after the player's last leave in the room, a session from the
//     parked join to the leave is recorded, without an address.
//
// Nothing else applies a parked event: an injected line can only be
// confirmed by a real line of the same player, and then only within the
// player's real stay. Parked events are kept for the whole process
// generation, at most roomParkedEventLimit names of each kind, and are never
// used by the room-stop finalizer: a leave that stays parked closes with the
// room's exit evidence (later than the real leave, never earlier), and a
// join that stays parked is not recorded.
const roomParkedEventLimit = 256

// parkPlayerEvent parks an Uncertain join or leave, keeping the latest time
// per player.
func (m *LogMonitor) parkPlayerEvent(roomID int, kind logMonitorEventKind, playerName string, at time.Time) {
	if playerName == "" {
		return
	}
	m.mu.Lock()
	evidence := m.roomEvidenceLocked(roomID)
	events := &evidence.parkedLeaves
	what := "离开"
	if kind == logMonitorEventJoin {
		events = &evidence.parkedJoins
		what = "加入"
	}
	parkEventLocked(events, playerName, at)
	m.mu.Unlock()
	log.Printf("[INFO] 房间 %d 暂存边界无法确认的%s行（玩家 %q，%s），等待后续完整行确认", roomID, what, playerName, at.Format(time.RFC3339Nano))
}

func parkEventLocked(events *map[string]time.Time, playerName string, at time.Time) {
	if *events == nil {
		*events = make(map[string]time.Time)
	}
	if parkedAt, exists := (*events)[playerName]; exists {
		if at.After(parkedAt) {
			(*events)[playerName] = at
		}
		return
	}
	if len(*events) >= roomParkedEventLimit {
		oldestName, oldestAt, first := "", time.Time{}, true
		for name, parkedAt := range *events {
			if first || parkedAt.Before(oldestAt) || (parkedAt.Equal(oldestAt) && name < oldestName) {
				oldestName, oldestAt, first = name, parkedAt, false
			}
		}
		delete(*events, oldestName)
	}
	(*events)[playerName] = at
}

// parkedEvent returns the latest parked join or leave of the player.
func (m *LogMonitor) parkedEvent(roomID int, kind logMonitorEventKind, playerName string) (time.Time, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	evidence := m.roomEvidence[roomID]
	if evidence == nil {
		return time.Time{}, false
	}
	events := evidence.parkedLeaves
	if kind == logMonitorEventJoin {
		events = evidence.parkedJoins
	}
	at, parked := events[playerName]
	return at, parked
}

// roomParkedJoinNameMatches reports whether a player with a parked join in
// the room has a name that matches.
func (m *LogMonitor) roomParkedJoinNameMatches(roomID int, matches func(name string) bool) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	evidence := m.roomEvidence[roomID]
	if evidence == nil {
		return false
	}
	for name := range evidence.parkedJoins {
		if name != "" && matches(name) {
			return true
		}
	}
	return false
}

func (m *LogMonitor) forgetParkedEvent(roomID int, kind logMonitorEventKind, playerName string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	evidence := m.roomEvidence[roomID]
	if evidence == nil {
		return
	}
	if kind == logMonitorEventJoin {
		delete(evidence.parkedJoins, playerName)
	} else {
		delete(evidence.parkedLeaves, playerName)
	}
}

// confirmParkedJoin is C2: a Whole leave of a player who has no open session
// in the room confirms the player's parked join, if it was parked after the
// player's last leave in the room. The session is recorded closed, from the
// parked join to the leave, with no address: the join line's socket is not
// known.
func (m *LogMonitor) confirmParkedJoin(playerName string, playerID, roomID int, leftAt time.Time) {
	joinedAt, parked := m.parkedEvent(roomID, logMonitorEventJoin, playerName)
	if !parked || joinedAt.After(leftAt) {
		return
	}
	if playerID != 0 {
		lastLeave, known, err := m.lastSessionLeaveTime(playerID, roomID)
		if err != nil {
			log.Printf("Failed to read the last leave of %s: %v", playerName, err)
			return
		}
		if known && !joinedAt.After(lastLeave) {
			// Parked during an earlier stay that has already ended.
			return
		}
	}
	m.forgetParkedEvent(roomID, logMonitorEventJoin, playerName)
	playerID = m.getOrCreatePlayerIDAt(playerName, "", roomID, joinedAt)
	if playerID == 0 {
		return
	}
	duration := models.SessionSeconds(joinedAt, leftAt)
	leaveTime := leftAt
	session := &models.PlayerSession{
		PlayerID:  playerID,
		RoomID:    roomID,
		JoinTime:  joinedAt,
		LeaveTime: &leaveTime,
		Duration:  duration,
	}
	if err := m.sessionStorage.Create(session); err != nil {
		log.Printf("Failed to create session: %v", err)
		return
	}
	m.updatePlayerStatsOnJoin(playerID, joinedAt)
	m.updatePlayerStatsOnLeave(playerID, duration, leftAt)
	m.updatePlayerPresenceAfterLeave(playerID, roomID)
	log.Printf("[INFO] 房间 %d 玩家 %s 的离开行确认了暂存的加入行：记录会话 %s 至 %s（%d 秒），IP 未知",
		roomID, playerName, joinedAt.Format(time.RFC3339Nano), leftAt.Format(time.RFC3339Nano), duration)
}

// lastSessionLeaveTime returns when the player's last closed session in the
// room ended.
func (m *LogMonitor) lastSessionLeaveTime(playerID, roomID int) (time.Time, bool, error) {
	var leftAt sql.NullTime
	err := m.db.QueryRow(`
		SELECT leave_time FROM player_sessions
		WHERE player_id = ? AND room_id = ? AND leave_time IS NOT NULL
		ORDER BY julianday(leave_time) DESC, id DESC
		LIMIT 1
	`, playerID, roomID).Scan(&leftAt)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return leftAt.Time, leftAt.Valid, nil
}

// roomLogModeState is the mode a room's log is read in for one process
// generation.
type roomLogModeState struct {
	generation uint64
	mode       roomLogMode
	// legacyFrom is the log offset from which lines are read in legacy mode
	// once mode is roomLogLegacy. Lines in front of it were captured while
	// the framing was trusted and keep their classes.
	legacyFrom int64
}

// readsAsLegacy reports whether the line that starts at log offset
// lineStart is handled as Whole whatever its class.
func (state roomLogModeState) readsAsLegacy(lineStart int64) bool {
	return state.mode == roomLogLegacy && lineStart >= state.legacyFrom
}

// refreshRoomLogMode updates the mode of the room's current generation from
// its capture trust and returns it. The mode only ever falls back from
// roomLogFramed to roomLogLegacy within a generation, and that is logged once
// per generation. Legacy mode applies from the log offset the trust dropped
// at, so lines the trusted framing classified keep their classes even when
// the monitor reads them after the drop; when that offset is unknown it
// applies from unreadFrom, the first line not read yet.
func (m *LogMonitor) refreshRoomLogMode(room *models.Room, generation uint64, unreadFrom int64) roomLogModeState {
	if room == nil {
		return roomLogModeState{}
	}
	var trust utils.CaptureTrustState
	known := false
	if m.roomRuntimeCaptureTrust != nil {
		trust, known = m.roomRuntimeCaptureTrust(room)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.roomLogModes == nil {
		m.roomLogModes = make(map[int]roomLogModeState)
	}
	state, exists := m.roomLogModes[room.ID]
	if !exists || state.generation != generation {
		state = roomLogModeState{generation: generation}
	}
	if known && roomLogModeForTrust(trust.Trust) == roomLogLegacy && state.mode != roomLogLegacy {
		state.mode = roomLogLegacy
		state.legacyFrom = unreadFrom
		if trust.FromKnown && trust.From > unreadFrom {
			state.legacyFrom = trust.From
		}
		if trust.Trust == utils.CaptureTrustLegacy {
			log.Printf("[WARN] 房间 %d 日志监控 mode=legacy trust=%s (generation=%d)：输出捕获不带分帧信息，玩家加入/离开行按完整行处理", room.ID, trust.Trust, generation)
		} else {
			log.Printf("[ERROR] 房间 %d 日志监控 mode=legacy trust=%s (generation=%d, from=%d)：分帧信息不可信，此后的玩家加入/离开行按完整行处理，聊天中换行伪造的事件无法识别", room.ID, trust.Trust, generation, state.legacyFrom)
		}
	}
	m.roomLogModes[room.ID] = state
	return state
}

// roomLogModeOf returns the mode the room's log is read in.
func (m *LogMonitor) roomLogModeOf(roomID int) roomLogMode {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.roomLogModes[roomID].mode
}
