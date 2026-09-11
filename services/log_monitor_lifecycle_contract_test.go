package services

import (
	"bufio"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/storage"
	"terraria-panel/utils"
)

func newLifecycleLogMonitorFixture(t *testing.T) (*LogMonitor, *storage.SQLiteRoomStorage, *models.Room, *os.File) {
	t.Helper()
	oldDB := db.DB
	if err := db.Init(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatalf("initialize temporary database: %v", err)
	}
	testDB := db.DB
	t.Cleanup(func() {
		_ = testDB.Close()
		db.DB = oldDB
	})

	oldLogsDir := config.LogsDir
	config.LogsDir = filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		t.Fatalf("create log directory: %v", err)
	}
	t.Cleanup(func() { config.LogsDir = oldLogsDir })

	roomStore := storage.NewSQLiteRoomStorage(testDB)
	room := &models.Room{
		Name:       "log-lifecycle-room",
		ServerType: "vanilla",
		WorldFile:  "log-lifecycle.wld",
		Port:       17661,
		MaxPlayers: 8,
		Status:     "running",
		PID:        4242,
	}
	if err := roomStore.Create(room); err != nil {
		t.Fatalf("create room: %v", err)
	}
	logPath := config.RoomLogFile(room.ID)
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create room log: %v", err)
	}
	if _, err := logFile.WriteString("[Terraria]: Player LifecycleAlice has joined.\n"); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	if err := logFile.Close(); err != nil {
		t.Fatalf("close room log: %v", err)
	}

	monitor := NewLogMonitor(
		testDB,
		roomStore,
		storage.NewSQLitePlayerSessionStorage(testDB),
		storage.NewSQLitePlayerStatsStorage(testDB),
		storage.NewSQLitePlayerDailyStatsStorage(testDB),
	)
	return monitor, roomStore, room, logFile
}

func TestLogMonitorWaitsForDeleteAndRechecksMissingRoom(t *testing.T) {
	monitor, roomStore, room, _ := newLifecycleLogMonitorFixture(t)
	monitor.roomRuntimeActive = func(*models.Room) bool { return true }
	releaseDelete := roomcoord.LockLifecycle(room.ID)
	if err := roomStore.Delete(room.ID); err != nil {
		releaseDelete()
		t.Fatalf("delete room row: %v", err)
	}

	done := make(chan struct{})
	go func() {
		monitor.processRoomLog(room)
		close(done)
	}()
	waitForSharedRoomCoordinatorState(t, room.ID, true, 1)
	select {
	case <-done:
		t.Fatal("log monitor completed while DELETE lifecycle lock was held")
	default:
	}
	releaseDelete()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("log monitor did not resume after DELETE released")
	}

	var playerCount int
	if err := monitor.db.QueryRow(`SELECT COUNT(*) FROM players WHERE name = ?`, "LifecycleAlice").Scan(&playerCount); err != nil {
		t.Fatalf("count players: %v", err)
	}
	if playerCount != 0 {
		t.Fatalf("stale log event recreated player after DELETE: count=%d", playerCount)
	}
}

func TestLogMonitorStatErrorDoesNotDereferenceMissingFileInfo(t *testing.T) {
	monitor, _, room, _ := newLifecycleLogMonitorFixture(t)
	monitor.roomRuntimeActive = func(*models.Room) bool { return true }
	oldStat := statLogMonitorFile
	statLogMonitorFile = func(string) (os.FileInfo, error) {
		return nil, errors.New("injected stat failure")
	}
	t.Cleanup(func() { statLogMonitorFile = oldStat })

	monitor.processRoomLog(room)
}

func TestLogMonitorStopIsIdempotent(t *testing.T) {
	monitor, _, _, _ := newLifecycleLogMonitorFixture(t)

	// Shutdown can be reached from both the main defer and an explicit service
	// stop path. Repeated calls must wait for the same worker set without
	// closing an already-closed channel.
	monitor.Stop()
	monitor.Stop()
}

const logMonitorRuntimeIdentityHelperEnv = "GO_WANT_LOG_MONITOR_RUNTIME_IDENTITY_HELPER"

func TestLogMonitorRuntimeIdentityHelper(t *testing.T) {
	if os.Getenv(logMonitorRuntimeIdentityHelperEnv) != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if strings.EqualFold(strings.TrimSpace(scanner.Text()), "exit") {
			return
		}
	}
}

func TestLogMonitorDefaultRuntimeRequiresPersistedGeneration(t *testing.T) {
	monitor, roomStore, room, _ := newLifecycleLogMonitorFixture(t)
	process, err := utils.StartProcess(
		room.ID,
		os.Args[0],
		[]string{"-test.run=^TestLogMonitorRuntimeIdentityHelper$", "--"},
		"",
		map[string]string{logMonitorRuntimeIdentityHelperEnv: "1"},
		io.Discard,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start runtime identity helper: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(room.ID); exists && current == process {
			_ = utils.StopProcess(room.ID)
		}
	})
	if !process.IsRunning() || process.Generation() == 0 {
		t.Fatalf("runtime identity helper is not live: pid=%d generation=%d", process.GetPID(), process.Generation())
	}
	if err := roomStore.UpdateStatusWithGeneration(room.ID, "running", process.GetPID(), process.Generation()); err != nil {
		t.Fatalf("persist runtime identity: %v", err)
	}
	room.PID = process.GetPID()
	room.ProcessGeneration = process.Generation()

	if !monitor.roomRuntimeActive(room) {
		t.Fatal("matching persisted PID/generation was rejected as inactive")
	}
	if got := monitor.roomRuntimeGeneration(room); got != process.Generation() {
		t.Fatalf("matching runtime generation=%d, want %d", got, process.Generation())
	}

	wrongGeneration := *room
	wrongGeneration.ProcessGeneration++
	if monitor.roomRuntimeActive(&wrongGeneration) {
		t.Fatal("mismatched persisted generation was accepted as active")
	}
	if got := monitor.roomRuntimeGeneration(&wrongGeneration); got != 0 {
		t.Fatalf("mismatched runtime generation=%d, want 0", got)
	}

	legacyIdentity := *room
	legacyIdentity.ProcessGeneration = 0
	if monitor.roomRuntimeActive(&legacyIdentity) {
		t.Fatal("PID-only persisted identity was accepted as active")
	}
}

func TestLogMonitorProcessLifecycleHelper(t *testing.T) {
	if os.Getenv("GO_WANT_LOG_MONITOR_EXIT_HELPER") == "1" {
		return
	}
}

func TestLogMonitorRejectsExitedProcessStillPresentInRegistry(t *testing.T) {
	monitor, roomStore, room, _ := newLifecycleLogMonitorFixture(t)
	process, err := utils.StartProcess(
		room.ID,
		os.Args[0],
		[]string{"-test.run=^TestLogMonitorProcessLifecycleHelper$", "--"},
		"",
		map[string]string{"GO_WANT_LOG_MONITOR_EXIT_HELPER": "1"},
		io.Discard,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start short-lived room process: %v", err)
	}
	t.Cleanup(func() {
		if _, exists := utils.GetProcess(room.ID); exists {
			_ = utils.StopProcess(room.ID)
		}
	})

	room.PID = process.GetPID()
	if err := roomStore.UpdateStatus(room.ID, "running", room.PID); err != nil {
		t.Fatalf("persist short-lived process identity: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for process.IsRunning() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if process.IsRunning() {
		t.Fatal("short-lived room process did not exit")
	}
	registered, exists := utils.GetProcess(room.ID)
	if !exists || registered != process || registered.GetPID() != room.PID {
		t.Fatalf("exited process was not retained with matching identity: exists=%v process=%p registered=%p", exists, process, registered)
	}

	monitor.processRoomLog(room)
	for table := range map[string]struct{}{
		"players":         {},
		"player_sessions": {},
		"player_stats":    {},
	} {
		var count int
		if err := monitor.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("stale log mutated %s after process exit: count=%d", table, count)
		}
	}
}

func TestLogMonitorSkipsOldLogTailWhenRuntimeGenerationChanges(t *testing.T) {
	monitor, _, room, _ := newLifecycleLogMonitorFixture(t)
	monitor.roomRuntimeActive = func(*models.Room) bool { return true }
	var generation uint64 = 1
	monitor.roomRuntimeGeneration = func(*models.Room) uint64 { return generation }

	monitor.processRoomLog(room)
	var playerID int
	if err := monitor.db.QueryRow(`SELECT id FROM players WHERE name = ?`, "LifecycleAlice").Scan(&playerID); err != nil {
		t.Fatalf("initial generation did not process join: %v", err)
	}

	logPath := config.RoomLogFile(room.ID)
	file, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open room log for stale-tail fixture: %v", err)
	}
	if _, err := file.WriteString("[Terraria]: Player LifecycleAlice has joined.\n"); err != nil {
		_ = file.Close()
		t.Fatalf("append stale join: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close stale-tail fixture: %v", err)
	}

	generation = 2
	monitor.processRoomLog(room)
	var sessions int
	if err := monitor.db.QueryRow(`SELECT COUNT(*) FROM player_sessions WHERE player_id = ?`, playerID).Scan(&sessions); err != nil {
		t.Fatalf("count sessions after generation boundary: %v", err)
	}
	if sessions != 1 {
		t.Fatalf("stale previous-generation join was consumed: sessions=%d, want 1", sessions)
	}

	file, err = os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("reopen room log for current-generation event: %v", err)
	}
	if _, err := file.WriteString("[Terraria]: Player LifecycleAlice has left.\n"); err != nil {
		_ = file.Close()
		t.Fatalf("append current-generation leave: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close current-generation fixture: %v", err)
	}
	monitor.processRoomLog(room)

	var leaveTime sql.NullTime
	if err := monitor.db.QueryRow(`SELECT leave_time FROM player_sessions WHERE player_id = ?`, playerID).Scan(&leaveTime); err != nil {
		t.Fatalf("read current-generation leave: %v", err)
	}
	if !leaveTime.Valid {
		t.Fatal("current-generation event was skipped after stale-tail boundary")
	}
}

func TestLogMonitorUsesCapturedGenerationBoundaryBeforeNextPoll(t *testing.T) {
	monitor, _, room, _ := newLifecycleLogMonitorFixture(t)
	monitor.roomRuntimeActive = func(*models.Room) bool { return true }
	var generation uint64 = 1
	monitor.roomRuntimeGeneration = func(*models.Room) uint64 { return generation }
	var generationStart int64
	monitor.roomRuntimeLogStart = func(*models.Room) (int64, bool) { return generationStart, true }

	monitor.processRoomLog(room)
	var playerID int
	if err := monitor.db.QueryRow(`SELECT id FROM players WHERE name = ?`, "LifecycleAlice").Scan(&playerID); err != nil {
		t.Fatalf("initial generation did not process join: %v", err)
	}

	logPath := config.RoomLogFile(room.ID)
	file, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open room log for pre-restart tail: %v", err)
	}
	if _, err := file.WriteString("[Terraria]: Player LifecycleAlice has joined.\n"); err != nil {
		_ = file.Close()
		t.Fatalf("append previous-generation tail: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close previous-generation tail: %v", err)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat log before new generation: %v", err)
	}
	// StartProcess captures this size before the restarted child can append.
	generationStart = info.Size()

	file, err = os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("reopen room log for early current-generation event: %v", err)
	}
	if _, err := file.WriteString("[Terraria]: Player LifecycleAlice has left.\n"); err != nil {
		_ = file.Close()
		t.Fatalf("append early current-generation leave: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close early current-generation event: %v", err)
	}

	generation = 2
	monitor.processRoomLog(room)

	var sessions int
	if err := monitor.db.QueryRow(`SELECT COUNT(*) FROM player_sessions WHERE player_id = ?`, playerID).Scan(&sessions); err != nil {
		t.Fatalf("count sessions after captured boundary: %v", err)
	}
	if sessions != 1 {
		t.Fatalf("previous-generation tail was replayed: sessions=%d, want 1", sessions)
	}
	var leaveTime sql.NullTime
	if err := monitor.db.QueryRow(`SELECT leave_time FROM player_sessions WHERE player_id = ?`, playerID).Scan(&leaveTime); err != nil {
		t.Fatalf("read early current-generation leave: %v", err)
	}
	if !leaveTime.Valid {
		t.Fatal("current-generation event written before the first poll was skipped")
	}
}

func TestLogMonitorReadsTruncatedLogForNewRuntimeGeneration(t *testing.T) {
	monitor, _, room, _ := newLifecycleLogMonitorFixture(t)
	monitor.roomRuntimeActive = func(*models.Room) bool { return true }
	var generation uint64 = 1
	monitor.roomRuntimeGeneration = func(*models.Room) uint64 { return generation }
	monitor.processRoomLog(room)

	logPath := config.RoomLogFile(room.ID)
	if err := os.WriteFile(logPath, []byte("[Terraria]: Player LifecycleBob has joined.\n"), 0644); err != nil {
		t.Fatalf("replace truncated room log: %v", err)
	}
	generation = 2
	monitor.processRoomLog(room)
	var count int
	if err := monitor.db.QueryRow(`SELECT COUNT(*) FROM players WHERE name = ?`, "LifecycleBob").Scan(&count); err != nil {
		t.Fatalf("count new-generation player: %v", err)
	}
	if count != 1 {
		t.Fatalf("truncated new-generation log was not read: count=%d", count)
	}
}

func TestLogMonitorClearsReadStateWhenRoomIsDeleted(t *testing.T) {
	monitor, roomStore, room, _ := newLifecycleLogMonitorFixture(t)
	monitor.roomRuntimeActive = func(*models.Room) bool { return true }
	monitor.roomRuntimeGeneration = func(*models.Room) uint64 { return 1 }
	monitor.enqueuePendingPlayerIP(room.ID, "127.0.0.1")
	monitor.processRoomLog(room)
	if err := roomStore.Delete(room.ID); err != nil {
		t.Fatalf("delete room for read-state cleanup: %v", err)
	}
	monitor.processRoomLog(room)
	monitor.positionMutex.RLock()
	_, offsetExists := monitor.lastReadPos[config.RoomLogFile(room.ID)]
	_, generationExists := monitor.lastReadGeneration[room.ID]
	monitor.positionMutex.RUnlock()
	monitor.mu.RLock()
	_, pendingExists := monitor.pendingPlayerIPs[room.ID]
	monitor.mu.RUnlock()
	if offsetExists || generationExists || pendingExists {
		t.Fatalf("deleted room retained log monitor state: offset=%v generation=%v pending=%v", offsetExists, generationExists, pendingExists)
	}
}

func waitForSharedRoomCoordinatorState(t *testing.T, roomID int, wantHeld bool, wantWaiters int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		held, waiters := roomcoord.StateForTesting(roomID)
		if held == wantHeld && waiters == wantWaiters {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("room coordinator held=%v waiters=%d, want held=%v waiters=%d", held, waiters, wantHeld, wantWaiters)
		}
		time.Sleep(time.Millisecond)
	}
}
