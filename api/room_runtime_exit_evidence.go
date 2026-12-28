package api

import (
	"database/sql"
	"errors"
	"log"
	"os"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/utils"
)

// These hooks are replaceable in contract tests so a crash at T can be
// finalized "an hour later" without sleeping.
var (
	roomPlayerActivityClock = time.Now
	lastRoomProcessExit     = utils.LastProcessExit
)

type roomRuntimeHeartbeat struct {
	Identity utils.ProcessIdentity
	SeenAt   time.Time
}

// recordRoomRuntimeHeartbeat persists that the panel saw this exact room
// process generation alive at seenAt. After a panel restart the in-memory
// exit record is gone; the heartbeat is then the evidence used to close the
// sessions the dead generation left open.
func recordRoomRuntimeHeartbeat(roomID int, identity utils.ProcessIdentity, seenAt time.Time) error {
	if db.DB == nil || roomID <= 0 || identity.PID <= 0 {
		return nil
	}
	_, err := db.DB.Exec(`
		INSERT INTO room_runtime_heartbeats (room_id, pid, generation, seen_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(room_id) DO UPDATE SET
			pid = excluded.pid,
			generation = excluded.generation,
			seen_at = excluded.seen_at
	`, roomID, identity.PID, int64(identity.Generation), seenAt)
	return err
}

func loadRoomRuntimeHeartbeat(tx *sql.Tx, roomID int) (roomRuntimeHeartbeat, bool, error) {
	var heartbeat roomRuntimeHeartbeat
	var generation int64
	err := tx.QueryRow(`
		SELECT pid, generation, seen_at FROM room_runtime_heartbeats WHERE room_id = ?
	`, roomID).Scan(&heartbeat.Identity.PID, &generation, &heartbeat.SeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return roomRuntimeHeartbeat{}, false, nil
	}
	if err != nil {
		return roomRuntimeHeartbeat{}, false, err
	}
	if generation > 0 {
		heartbeat.Identity.Generation = uint64(generation)
	}
	return heartbeat, true, nil
}

func roomLogFileModTime(roomID int) (time.Time, bool) {
	info, err := os.Stat(config.RoomLogFile(roomID))
	if err != nil || !info.Mode().IsRegular() {
		return time.Time{}, false
	}
	return info.ModTime(), true
}

// roomRowQueryer is a *sql.DB or a *sql.Tx.
type roomRowQueryer interface {
	QueryRow(query string, args ...interface{}) *sql.Row
}

// loadPersistedRoomRuntimeIdentity reads the process identity (PID and
// generation) the room row last persisted. A missing room has none.
func loadPersistedRoomRuntimeIdentity(queryer roomRowQueryer, roomID int) (utils.ProcessIdentity, error) {
	var persisted utils.ProcessIdentity
	var generation int64
	err := queryer.QueryRow(`
		SELECT COALESCE(pid, 0), COALESCE(process_generation, 0) FROM rooms WHERE id = ?
	`, roomID).Scan(&persisted.PID, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return utils.ProcessIdentity{}, nil
	}
	if err != nil {
		return utils.ProcessIdentity{}, err
	}
	if generation > 0 {
		persisted.Generation = uint64(generation)
	}
	return persisted, nil
}

// roomRuntimeEvidenceMatches reports whether exit evidence describes the
// generation persisted for the room. A row that an explicit stop already
// reset to PID 0 carries no identity; the evidence then belongs to the last
// generation this room ran.
func roomRuntimeEvidenceMatches(persisted, evidence utils.ProcessIdentity) bool {
	if persisted.PID <= 0 {
		return true
	}
	if evidence.PID != persisted.PID {
		return false
	}
	return persisted.Generation == 0 || evidence.Generation == persisted.Generation
}

// roomPlayerActivityEndTime returns the best evidence of when the room's
// server process stopped, never later than now. Closing sessions at the time
// the exit is noticed counts a crash found an hour later, or the downtime
// around a panel restart, as play time.
//
//  1. The reaper's exit record of the generation that owned the room (exact).
//  2. After a panel restart there is no exit record. The last heartbeat that
//     saw that generation alive, moved forward to the room log's last write
//     when the server printed something afterwards, bounds the exit to within
//     one monitor interval.
//  3. Without either, now (the previous behaviour). In particular the first
//     start after upgrading has no heartbeat; the rooms were stopped by that
//     restart moments earlier, so now is accurate there.
func roomPlayerActivityEndTime(tx *sql.Tx, roomID int, now time.Time) time.Time {
	persisted, err := loadPersistedRoomRuntimeIdentity(tx, roomID)
	if err != nil {
		log.Printf("[WARN] 读取房间 %d 运行身份失败，玩家会话按当前时间收尾: %v", roomID, err)
		return now
	}

	if exit, ok := lastRoomProcessExit(roomID); ok && roomRuntimeEvidenceMatches(persisted, exit.Identity) {
		return earliestRoomActivityEnd(exit.ExitedAt, now)
	}

	heartbeat, ok, err := loadRoomRuntimeHeartbeat(tx, roomID)
	if err != nil {
		log.Printf("[WARN] 读取房间 %d 运行心跳失败，玩家会话按当前时间收尾: %v", roomID, err)
		return now
	}
	if !ok || !roomRuntimeEvidenceMatches(persisted, heartbeat.Identity) {
		return now
	}
	endedAt := heartbeat.SeenAt
	if lastWrite, ok := roomLogFileModTime(roomID); ok && lastWrite.After(endedAt) {
		endedAt = lastWrite
	}
	return earliestRoomActivityEnd(endedAt, now)
}

// staleRoomActivityEndTime bounds the leftover sessions of a room that is no
// longer running (or no longer exists) when the panel starts. Nobody saw that
// room stop, but its last heartbeat and its log's last write (the join line
// itself is in the log) show when it was last active. Without either, the
// zero time is returned and the sessions close empty at their join time:
// charging everything since the join, possibly months, as play time is the
// inflation the evidence exists to avoid.
func staleRoomActivityEndTime(tx *sql.Tx, roomID int, now time.Time) time.Time {
	var endedAt time.Time
	heartbeat, ok, err := loadRoomRuntimeHeartbeat(tx, roomID)
	if err != nil {
		log.Printf("[WARN] 读取房间 %d 运行心跳失败，遗留玩家会话按日志时间收尾: %v", roomID, err)
	} else if ok {
		endedAt = heartbeat.SeenAt
	}
	if lastWrite, ok := roomLogFileModTime(roomID); ok && lastWrite.After(endedAt) {
		endedAt = lastWrite
	}
	if endedAt.After(now) {
		return now
	}
	return endedAt
}

func earliestRoomActivityEnd(evidence, now time.Time) time.Time {
	if evidence.IsZero() || evidence.After(now) {
		return now
	}
	return evidence
}
