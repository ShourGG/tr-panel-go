package utils

import (
	"os"
	"testing"
	"time"
)

func forgetProcessExitFixture(roomID int) {
	processMu.Lock()
	defer processMu.Unlock()
	delete(processExits, roomID)
}

// The reaper records when a room process exited. Stop removes the registry
// entry, but the record must stay so player-session cleanup that runs later
// still closes sessions at the exit time; only the next generation clears it.
func TestReaperRecordsProcessExitTimeUntilNextGenerationStarts(t *testing.T) {
	roomID := 97101
	removeProcessFixture(roomID)
	forgetProcessExitFixture(roomID)
	t.Cleanup(func() {
		removeProcessFixture(roomID)
		forgetProcessExitFixture(roomID)
	})

	if _, recorded := LastProcessExit(roomID); recorded {
		t.Fatal("room has an exit record before any process ran")
	}
	startedAt := time.Now()
	process, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "exit"},
		ioDiscardForProcessTest{},
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start helper: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, process)
	waitForProcessState(t, process, false)
	observedAt := time.Now()

	exit, recorded := LastProcessExit(roomID)
	if !recorded {
		t.Fatal("reaper did not record the process exit")
	}
	if exit.Identity != process.Identity() {
		t.Fatalf("exit identity=%+v, want %+v", exit.Identity, process.Identity())
	}
	if exit.ExitedAt.Before(startedAt) || exit.ExitedAt.After(observedAt) {
		t.Fatalf("exit time=%s outside [%s, %s]", exit.ExitedAt, startedAt, observedAt)
	}

	if err := StopProcess(roomID); err != nil {
		t.Fatalf("stop an already reaped process: %v", err)
	}
	if _, exists := GetProcess(roomID); exists {
		t.Fatal("stopped process is still registered")
	}
	if afterStop, recorded := LastProcessExit(roomID); !recorded || afterStop != exit {
		t.Fatalf("exit record after Stop=%+v/%v, want %+v", afterStop, recorded, exit)
	}

	next, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "wait-for-exit"},
		ioDiscardForProcessTest{},
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start next generation: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, next)
	if stale, recorded := LastProcessExit(roomID); recorded {
		t.Fatalf("previous generation's exit record %+v survived the start of generation %d", stale, next.Generation())
	}
}
