package scheduler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
)

func withCleanupLogLifecyclePaths(t *testing.T) {
	t.Helper()
	oldLogsDir := config.LogsDir
	config.LogsDir = filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
}

func writeOldRoomLog(t *testing.T, roomID int) string {
	t.Helper()
	path := config.RoomLogFile(roomID)
	if err := os.WriteFile(path, []byte("old room log"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCleanupOldLogsWaitsForDeleteThenRechecksMissingRoom(t *testing.T) {
	withCleanupLogLifecyclePaths(t)
	const roomID = 84201
	rooms := &backupLifecycleRoomStorage{room: &models.Room{ID: roomID, Name: "cleanup-delete"}}
	logPath := writeOldRoomLog(t, roomID)
	handler := NewCleanupLogHandler(rooms).(*CleanupLogHandlerImpl)

	releaseDelete := roomcoord.LockLifecycle(roomID)
	done := make(chan error, 1)
	go func() { done <- handler.CleanupOldLogs(roomID, 1) }()
	waitForRoomWaiters(t, roomID, 1)
	rooms.setRoom(nil)
	releaseDelete()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("cleanup error=%v, want deleted room failure", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup did not resume after DELETE lifecycle lock released")
	}
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("DELETE-first cleanup removed room log: %v", err)
	}
}

func TestCleanupOldLogsHoldsMutationLockBeforeDelete(t *testing.T) {
	withCleanupLogLifecyclePaths(t)
	const roomID = 84202
	rooms := &backupLifecycleRoomStorage{room: &models.Room{ID: roomID, Name: "cleanup-first"}}
	logPath := writeOldRoomLog(t, roomID)
	handler := NewCleanupLogHandler(rooms).(*CleanupLogHandlerImpl)
	removeEntered := make(chan struct{})
	releaseRemove := make(chan struct{})
	handler.removeFile = func(path string) error {
		close(removeEntered)
		<-releaseRemove
		return os.Remove(path)
	}

	cleanupDone := make(chan error, 1)
	go func() { cleanupDone <- handler.CleanupOldLogs(roomID, 1) }()
	select {
	case <-removeEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup did not acquire mutation lock and reach removal")
	}

	deleteAcquired := make(chan struct{})
	go func() {
		unlock := roomcoord.LockLifecycle(roomID)
		close(deleteAcquired)
		unlock()
	}()
	waitForRoomWaiters(t, roomID, 1)
	select {
	case <-deleteAcquired:
		t.Fatal("DELETE lifecycle writer acquired while log cleanup held mutation lock")
	default:
	}

	close(releaseRemove)
	select {
	case err := <-cleanupDone:
		if err != nil {
			t.Fatalf("cleanup failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup did not complete after removal release")
	}
	select {
	case <-deleteAcquired:
	case <-time.After(2 * time.Second):
		t.Fatal("DELETE lifecycle writer did not acquire after cleanup unlocked")
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove old room log: %v", err)
	}
}

func TestCleanupOldLogsGlobalPanelPathDoesNotRequireRoomStorage(t *testing.T) {
	withCleanupLogLifecyclePaths(t)
	panelLog := config.PanelLogFile()
	if err := os.WriteFile(panelLog, []byte("old panel log"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(panelLog, old, old); err != nil {
		t.Fatal(err)
	}

	if err := NewCleanupLogHandler(nil).CleanupOldLogs(0, 1); err != nil {
		t.Fatalf("global panel cleanup with nil room storage: %v", err)
	}
	if _, err := os.Stat(panelLog); !os.IsNotExist(err) {
		t.Fatalf("global cleanup did not remove old panel log: %v", err)
	}
}

func TestRestartHandlerWithoutLifecycleCallbackFailsClosed(t *testing.T) {
	store := &restartContractRoomStorage{room: &models.Room{ID: 84203, Name: "no-callback", ServerType: "vanilla", Status: "running"}}
	err := NewRestartHandler(store).RestartRoom(84203)
	if err == nil || !strings.Contains(err.Error(), "callback") {
		t.Fatalf("restart error=%v, want lifecycle callback failure", err)
	}
	if len(store.statusUpdates) != 0 {
		t.Fatalf("fail-closed restart wrote legacy status updates: %v", store.statusUpdates)
	}
}
