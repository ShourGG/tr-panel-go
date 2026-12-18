package api

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// roomRuntimeWarningRepeatInterval is how long an identical runtime
// reconciliation warning for the same room stays quiet after it was logged.
//
// The background monitor (every 20s) and GET /rooms (every 5s while a room
// list is open) reconcile the same rooms over and over. A room stuck in one
// reconciliation error, for example a persisted PID that now belongs to an
// unrelated live process, would otherwise repeat the same lines thousands of
// times a day.
const roomRuntimeWarningRepeatInterval = 10 * time.Minute

var (
	roomRuntimeWarningNow  = time.Now
	roomRuntimeWarningLogf = log.Printf
)

type roomRuntimeWarningKey struct {
	roomID  int
	message string
}

type roomRuntimeWarningEntry struct {
	lastLogged time.Time
	suppressed int
}

// roomRuntimeWarningLimiter logs a warning the first time it occurs for a
// room, then at most once per interval while it keeps recurring. A warning
// with a different text is a new warning and is logged at once, so a changed
// error is never hidden behind an older one.
type roomRuntimeWarningLimiter struct {
	mu      sync.Mutex
	entries map[roomRuntimeWarningKey]*roomRuntimeWarningEntry
}

// roomRuntimeSyncWarnings covers syncRoomRuntimeState and everything it logs;
// a successful sync of the room ends its quiet period (see forgetRoom).
var roomRuntimeSyncWarnings = &roomRuntimeWarningLimiter{}

// roomRuntimeMonitorWarnings covers the monitor's own failures (reading the
// room list, recording heartbeats), which a successful sync says nothing about.
var roomRuntimeMonitorWarnings = &roomRuntimeWarningLimiter{}

func (limiter *roomRuntimeWarningLimiter) warn(roomID int, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	now := roomRuntimeWarningNow()
	key := roomRuntimeWarningKey{roomID: roomID, message: message}

	limiter.mu.Lock()
	if limiter.entries == nil {
		limiter.entries = map[roomRuntimeWarningKey]*roomRuntimeWarningEntry{}
	}
	entry := limiter.entries[key]
	if entry != nil && now.Sub(entry.lastLogged) < roomRuntimeWarningRepeatInterval {
		entry.suppressed++
		limiter.mu.Unlock()
		return
	}
	suppressed := 0
	if entry != nil {
		suppressed = entry.suppressed
	}
	// Entries of other warnings that have been quiet for a whole interval
	// would be logged again on their next occurrence anyway.
	for otherKey, other := range limiter.entries {
		if otherKey != key && other.suppressed == 0 && now.Sub(other.lastLogged) >= roomRuntimeWarningRepeatInterval {
			delete(limiter.entries, otherKey)
		}
	}
	limiter.entries[key] = &roomRuntimeWarningEntry{lastLogged: now}
	limiter.mu.Unlock()

	if suppressed > 0 {
		roomRuntimeWarningLogf("[WARN] %s（自上次记录以来又出现 %d 次；同一警告每 %d 分钟最多记录一次）",
			message, suppressed, int(roomRuntimeWarningRepeatInterval/time.Minute))
		return
	}
	roomRuntimeWarningLogf("[WARN] %s", message)
}

// forgetRoom forgets every warning of the room, so the next occurrence is logged
// immediately, and notes the recovery if a warning had been logged.
func (limiter *roomRuntimeWarningLimiter) forgetRoom(roomID int) {
	limiter.mu.Lock()
	hadWarnings := false
	for key := range limiter.entries {
		if key.roomID == roomID {
			hadWarnings = true
			delete(limiter.entries, key)
		}
	}
	limiter.mu.Unlock()
	if hadWarnings {
		roomRuntimeWarningLogf("[INFO] 房间 %d 运行状态同步已恢复正常", roomID)
	}
}

func (limiter *roomRuntimeWarningLimiter) reset() {
	limiter.mu.Lock()
	limiter.entries = nil
	limiter.mu.Unlock()
}
