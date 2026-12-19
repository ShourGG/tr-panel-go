package scheduler

import (
	"os"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
)

// A running room's log is the live file its server process writes through an
// open handle; an old mtime only means the server has been quiet. Unlinking it
// leaves the process writing to a deleted inode and blinds the log monitor,
// console history and exit evidence until the next start.
func TestCleanupOldLogsKeepsTheLogOfARunningRoom(t *testing.T) {
	cases := []struct {
		name          string
		status        string
		processActive bool
		wantDeleted   bool
	}{
		{name: "running", status: "running", wantDeleted: false},
		{name: "preparing", status: "preparing", wantDeleted: false},
		// Status can lag behind the process registry; a live process wins.
		{name: "stopped status with live process", status: "stopped", processActive: true, wantDeleted: false},
		{name: "stopped", status: "stopped", wantDeleted: true},
	}
	for index, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			withCleanupLogLifecyclePaths(t)
			roomID := 84310 + index
			logPath := writeOldRoomLog(t, roomID)
			rooms := &backupLifecycleRoomStorage{room: &models.Room{ID: roomID, Name: "cleanup-running", Status: testCase.status}}
			handler := NewCleanupLogHandler(rooms).(*CleanupLogHandlerImpl)
			var askedRoom int
			handler.roomProcessActive = func(id int) bool {
				askedRoom = id
				return testCase.processActive
			}

			if err := handler.CleanupOldLogs(roomID, 1); err != nil {
				t.Fatalf("cleanup: %v", err)
			}
			_, statErr := os.Stat(logPath)
			if deleted := os.IsNotExist(statErr); deleted != testCase.wantDeleted {
				t.Fatalf("room log deleted=%v (stat err=%v), want deleted=%v", deleted, statErr, testCase.wantDeleted)
			}
			if !isScheduledRoomStatusActive(testCase.status) && askedRoom != roomID {
				t.Fatalf("process registry was asked about room %d, want %d", askedRoom, roomID)
			}
		})
	}
}

// v1.5.5 stored "清理旧日志 / 全部房间" as {daysToKeep:N}. Since that now covers
// every room log as well as the panel log, an upgraded nightly task must not
// delete the log of a room that is still running.
func TestLegacyAllRoomsLogCleanupSkipsRunningRooms(t *testing.T) {
	withCleanupLogLifecyclePaths(t)
	const runningRoom, stoppedRoom = 84299, 84298
	runningLog := writeOldRoomLog(t, runningRoom)
	stoppedLog := writeOldRoomLog(t, stoppedRoom)
	panelLog := config.PanelLogFile()
	if err := os.WriteFile(panelLog, []byte("old panel log"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(panelLog, old, old); err != nil {
		t.Fatal(err)
	}

	rooms := &backupContractRoomStorage{rooms: []models.Room{
		{ID: runningRoom, Name: "running", Status: "running"},
		{ID: stoppedRoom, Name: "stopped", Status: "stopped"},
	}}
	executor := NewTaskExecutor(rooms, nil, nil, nil, nil, NewCleanupLogHandler(rooms), nil, nil)
	if err := executor.Execute(&models.ScheduledTask{ID: 1, Type: "cleanup_log", Params: `{"daysToKeep":1}`}); err != nil {
		t.Fatalf("execute legacy all-rooms log cleanup: %v", err)
	}

	if _, err := os.Stat(runningLog); err != nil {
		t.Fatalf("running room %d log was deleted by a legacy all-rooms cleanup task: %v", runningRoom, err)
	}
	for _, path := range []string{stoppedLog, panelLog} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("old log %s was not cleaned: %v", path, err)
		}
	}
	if content, err := os.ReadFile(runningLog); err != nil || !strings.Contains(string(content), "old room log") {
		t.Fatalf("running room log content=%q err=%v, want it untouched", content, err)
	}
}
