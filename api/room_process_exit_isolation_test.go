package api

import (
	"io"
	"os"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/utils"
)

// isolateRoomProcessExitRecords gives a test a clean set of reaper exit
// records. They live in a process-global utils map keyed only by room ID,
// every fresh test database hands out room IDs from 1, and a stopped room row
// (PID 0) accepts any record as its exit evidence. Without this, a record
// left by an earlier test's real child process would silently become the
// leave time of this test's room. Every fixture that creates a fresh panel
// database calls it.
func isolateRoomProcessExitRecords(t *testing.T) {
	t.Helper()
	utils.ResetProcessExitsForTest()
	t.Cleanup(utils.ResetProcessExitsForTest)
}

// leaveProcessExitRecordForRoom plays the part of an earlier test: a real
// child process registered for roomID exits and leaves its exit record.
func leaveProcessExitRecordForRoom(t *testing.T, roomID int) utils.ProcessExit {
	t.Helper()
	t.Cleanup(utils.ResetProcessExitsForTest)
	// -test.run=^$ runs no test, so the child exits right away.
	process, err := utils.StartProcess(roomID, os.Args[0], []string{"-test.run=^$"}, "", nil, io.Discard, "vanilla")
	if err != nil {
		t.Fatalf("start short-lived child for room %d: %v", roomID, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if exit, ok := utils.LastProcessExit(roomID); ok && exit.Identity == process.Identity() {
			if current, exists := utils.GetProcess(roomID); exists && current == process {
				_ = utils.StopProcess(roomID)
			}
			return exit
		}
		if time.Now().After(deadline) {
			t.Fatalf("child for room %d left no exit record", roomID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFreshRoomFixturesDoNotInheritAnotherTestsProcessExit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T) int
	}{
		{name: "room fixture", setup: func(t *testing.T) int {
			return newRoomDeletionAPIFixture(t, "vanilla").room.ID
		}},
		{name: "player stats fixture", setup: func(t *testing.T) int {
			setupLivePlayerStatsContractDB(t)
			return insertLivePlayerStatsRoomForIsolationTest(t)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Fresh databases start room IDs at 1.
			const reusedRoomID = 1
			leaked := leaveProcessExitRecordForRoom(t, reusedRoomID)

			roomID := tc.setup(t)
			if roomID != reusedRoomID {
				t.Fatalf("fixture room ID=%d, want the reused ID %d", roomID, reusedRoomID)
			}
			if exit, ok := lastRoomProcessExit(roomID); ok {
				t.Fatalf("fresh fixture room %d sees the earlier child's exit record %+v (leaked %+v)", roomID, exit, leaked)
			}
		})
	}
}

func insertLivePlayerStatsRoomForIsolationTest(t *testing.T) int {
	t.Helper()
	result, err := db.DB.Exec(`
		INSERT INTO rooms (name, server_type, world_file, port, max_players, password, mod_profile, status)
		VALUES ('isolation', 'vanilla', 'isolation.wld', 18999, 8, '', '', 'stopped')
	`)
	if err != nil {
		t.Fatalf("insert room: %v", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("read inserted room ID: %v", err)
	}
	return int(id)
}
