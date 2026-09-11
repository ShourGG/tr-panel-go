package scheduler

import (
	"strings"
	"testing"
	"time"

	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/storage"
)

type schedulerLifecycleRoomStorage struct {
	storage.RoomStorage
	room         *models.Room
	getByIDCalls int
}

func (store *schedulerLifecycleRoomStorage) GetByID(int) (*models.Room, error) {
	store.getByIDCalls++
	if store.room == nil {
		return nil, nil
	}
	copy := *store.room
	return &copy, nil
}

func TestRoomCommandHandlersFailClosedForDeletedRoomAndSeparators(t *testing.T) {
	for _, testCase := range []struct {
		name           string
		wantError      string
		wantRoomLookup bool
		run            func(BroadcastHandler, CustomCommandHandler) error
	}{
		{name: "missing broadcast room", wantError: "not found", wantRoomLookup: true, run: func(b BroadcastHandler, _ CustomCommandHandler) error { return b.SendBroadcast(71, "hello") }},
		{name: "missing command room", wantError: "not found", wantRoomLookup: true, run: func(_ BroadcastHandler, c CustomCommandHandler) error { return c.ExecuteCommand(71, "save") }},
		{name: "broadcast separator", wantError: "separator", run: func(b BroadcastHandler, _ CustomCommandHandler) error { return b.SendBroadcast(71, "hello\nexit") }},
		{name: "command separator", wantError: "separator", run: func(_ BroadcastHandler, c CustomCommandHandler) error { return c.ExecuteCommand(71, "save\r\nexit") }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store := &schedulerLifecycleRoomStorage{}
			err := testCase.run(NewBroadcastHandler(store), NewCustomCommandHandler(store))
			if err == nil || !strings.Contains(err.Error(), testCase.wantError) {
				t.Fatalf("error=%v, want error containing %q", err, testCase.wantError)
			}
			if gotLookup := store.getByIDCalls > 0; gotLookup != testCase.wantRoomLookup {
				t.Fatalf("room lookup=%v (%d calls), want %v", gotLookup, store.getByIDCalls, testCase.wantRoomLookup)
			}
		})
	}
}

func TestRoomCommandHandlersFailClosedWhenStorageIsUnavailable(t *testing.T) {
	var nilBroadcast *BroadcastHandlerImpl
	var nilCommand *CustomCommandHandlerImpl
	tests := []struct {
		name string
		run  func() error
	}{
		{
			name: "broadcast constructor with nil storage",
			run:  func() error { return NewBroadcastHandler(nil).SendBroadcast(72, "hello") },
		},
		{
			name: "broadcast nil receiver",
			run:  func() error { return nilBroadcast.SendBroadcast(73, "hello") },
		},
		{
			name: "command constructor with nil storage",
			run:  func() error { return NewCustomCommandHandler(nil).ExecuteCommand(74, "save") },
		},
		{
			name: "command nil receiver",
			run:  func() error { return nilCommand.ExecuteCommand(75, "save") },
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.run()
			if err == nil || !strings.Contains(err.Error(), "room storage is unavailable") {
				t.Fatalf("error=%v, want room storage unavailable", err)
			}
		})
	}
}

func TestRoomCommandHandlerWaitsForLifecycleWriterThenRechecksRoom(t *testing.T) {
	const roomID = 72001
	store := &schedulerLifecycleRoomStorage{}
	handler := NewCustomCommandHandler(store)
	releaseWriter := roomcoord.LockLifecycle(roomID)

	done := make(chan error, 1)
	go func() { done <- handler.ExecuteCommand(roomID, "save") }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, waiters := roomcoord.StateForTesting(roomID)
		if waiters == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("room command did not wait behind lifecycle writer")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("room command completed before lifecycle writer released: %v", err)
	default:
	}

	releaseWriter()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("room command did not fail closed after DELETE ordering: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("room command did not resume after lifecycle writer released")
	}
}

type panicThenSuccessCommandHandler struct{}

func (*panicThenSuccessCommandHandler) ExecuteCommand(_ int, command string) error {
	if command == "panic" {
		panic("injected scheduler handler panic")
	}
	return nil
}

func TestSchedulerContainsHandlerPanicAndRunsLaterTask(t *testing.T) {
	store := newSchedulerContractTaskStorage(
		models.ScheduledTask{ID: 81, Name: "panic", Type: "custom_command", Params: `{"roomId":1,"command":"panic"}`},
		models.ScheduledTask{ID: 82, Name: "later", Type: "custom_command", Params: `{"roomId":1,"command":"save"}`},
	)
	executor := &TaskExecutor{customCommandHandler: &panicThenSuccessCommandHandler{}}
	taskScheduler := NewScheduler(store, executor)

	taskScheduler.executeTask(81)
	failed := store.task(81)
	if failed.LastRunStatus != "failed" || failed.FailedCount != 1 || !strings.Contains(failed.LastRunError, "injected scheduler handler panic") {
		t.Fatalf("panicking task was not persisted as failed: %+v", failed)
	}
	failedLogs, err := store.GetLogs(81, 10)
	if err != nil {
		t.Fatalf("get panic task logs: %v", err)
	}
	if len(failedLogs) != 1 || failedLogs[0].Status != "failed" || failedLogs[0].FinishedAt == nil {
		t.Fatalf("panic execution log was not finalized in place: %+v", failedLogs)
	}
	taskScheduler.executeTask(81)
	failed = store.task(81)
	if failed.RunCount != 2 || failed.FailedCount != 2 {
		t.Fatalf("panic leaked the task execution reservation: %+v", failed)
	}
	failedLogs, err = store.GetLogs(81, 10)
	if err != nil {
		t.Fatalf("get repeated panic task logs: %v", err)
	}
	if len(failedLogs) != 2 || failedLogs[0].ID == failedLogs[1].ID {
		t.Fatalf("repeated panic did not get a distinct stable log identity: %+v", failedLogs)
	}

	taskScheduler.executeTask(82)
	later := store.task(82)
	if later.LastRunStatus != "success" || later.SuccessCount != 1 {
		t.Fatalf("scheduler did not remain usable after panic: %+v", later)
	}
	laterLogs, err := store.GetLogs(82, 10)
	if err != nil {
		t.Fatalf("get later task logs: %v", err)
	}
	if len(laterLogs) != 1 || laterLogs[0].Status != "success" || laterLogs[0].FinishedAt == nil {
		t.Fatalf("later execution log was not finalized in place: %+v", laterLogs)
	}
}
