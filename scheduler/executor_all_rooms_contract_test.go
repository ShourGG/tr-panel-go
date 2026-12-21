package scheduler

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"terraria-panel/models"
)

// roomCommandOutcomes answers SendBroadcast and ExecuteCommand per room the
// way the real handlers do and records which rooms were asked.
type roomCommandOutcomes struct {
	results map[int]error
	rooms   []int
}

func (h *roomCommandOutcomes) SendBroadcast(roomID int, _ string) error {
	h.rooms = append(h.rooms, roomID)
	return h.results[roomID]
}

func (h *roomCommandOutcomes) ExecuteCommand(roomID int, _ string) error {
	h.rooms = append(h.rooms, roomID)
	return h.results[roomID]
}

func stoppedRoomError(roomID int, status string) error {
	return &roomNotRunningError{roomID: roomID, status: status}
}

func deletedRoomError(roomID int) error {
	return &roomNotFoundError{roomID: roomID}
}

type roomCommandTaskRun struct {
	name string
	run  func(*TaskExecutor, map[string]interface{}) error
	key  string
	// failure is how the run names a room that failed.
	failure string
}

var roomCommandTaskRuns = []roomCommandTaskRun{
	{name: "broadcast", key: "message", failure: "failed to send broadcast to room %d",
		run: func(e *TaskExecutor, params map[string]interface{}) error { return e.executeBroadcast(params) }},
	{name: "custom_command", key: "command", failure: "failed to execute command on room %d",
		run: func(e *TaskExecutor, params map[string]interface{}) error { return e.executeCustomCommand(params) }},
}

func newRoomCommandExecutor(handler *roomCommandOutcomes, roomIDs ...int) *TaskExecutor {
	store := &backupContractRoomStorage{}
	for _, roomID := range roomIDs {
		store.rooms = append(store.rooms, models.Room{ID: roomID})
	}
	return &TaskExecutor{roomStorage: store, broadcastHandler: handler, customCommandHandler: handler}
}

// v1.5.6 QA R5: with rooms 16 (running), 17 and 18 (stopped), a broadcast or
// custom_command task for all rooms reached room 16, failed with "room 17 is
// not running" and never tried room 18. All rooms means every running room.
// This test is a variant, not a replay of R5: a stopped room comes first and
// a preparing room last, around rooms 17 and 18 that take the command, so
// the old loop failed at room 16 before it tried any other room.
func TestAllRoomsCommandTasksSkipRoomsThatAreNotRunning(t *testing.T) {
	for _, task := range roomCommandTaskRuns {
		t.Run(task.name, func(t *testing.T) {
			handler := &roomCommandOutcomes{results: map[int]error{
				16: stoppedRoomError(16, "stopped"),
				19: stoppedRoomError(19, "preparing"),
			}}
			executor := newRoomCommandExecutor(handler, 16, 17, 18, 19)
			err := task.run(executor, map[string]interface{}{"roomIds": []interface{}{float64(0)}, task.key: "save"})
			if err != nil {
				t.Fatalf("all-room %s with stopped rooms failed: %v", task.name, err)
			}
			if !reflect.DeepEqual(handler.rooms, []int{16, 17, 18, 19}) {
				t.Fatalf("%s reached rooms %v, want every room [16 17 18 19]", task.name, handler.rooms)
			}
		})
	}
}

func TestAllRoomsCommandTasksStillFailForRunningRoomsAfterTryingEveryRoom(t *testing.T) {
	for _, task := range roomCommandTaskRuns {
		t.Run(task.name, func(t *testing.T) {
			handler := &roomCommandOutcomes{results: map[int]error{
				16: errors.New("process not found for room 16"),
				17: stoppedRoomError(17, "stopped"),
				19: errors.New("failed to send command: broken pipe"),
			}}
			executor := newRoomCommandExecutor(handler, 16, 17, 18, 19)
			err := task.run(executor, map[string]interface{}{"roomIds": []interface{}{float64(0)}, task.key: "save"})
			if err == nil {
				t.Fatalf("all-room %s with failing running rooms succeeded", task.name)
			}
			if !reflect.DeepEqual(handler.rooms, []int{16, 17, 18, 19}) {
				t.Fatalf("%s reached rooms %v, want every room [16 17 18 19]", task.name, handler.rooms)
			}
			message := err.Error()
			for _, want := range []string{
				fmt.Sprintf(task.failure, 16) + ": process not found for room 16",
				fmt.Sprintf(task.failure, 19) + ": failed to send command: broken pipe",
			} {
				if !strings.Contains(message, want) {
					t.Fatalf("error %q does not report %q", message, want)
				}
			}
			if strings.Contains(message, "room 17") || errors.Is(err, ErrRoomNotRunning) {
				t.Fatalf("error %q reports the skipped stopped room", message)
			}
		})
	}
}

func TestAllRoomsCommandTaskWithOneFailingRoomReportsThatRoom(t *testing.T) {
	handler := &roomCommandOutcomes{results: map[int]error{
		8: errors.New("process identity mismatch for room 8"),
	}}
	executor := newRoomCommandExecutor(handler, 3, 8, 9)
	err := executor.executeBroadcast(map[string]interface{}{"roomIds": []interface{}{float64(0)}, "message": "hi"})
	want := "failed to send broadcast to room 8: process identity mismatch for room 8"
	if err == nil || err.Error() != want {
		t.Fatalf("error=%v, want %q", err, want)
	}
	if !reflect.DeepEqual(handler.rooms, []int{3, 8, 9}) {
		t.Fatalf("broadcast reached rooms %v, want [3 8 9]", handler.rooms)
	}
}

// An explicitly selected room that is not running still fails the run, as
// before; so does the first failing room of an explicit list.
func TestSelectedRoomThatIsNotRunningStillFailsCommandTasks(t *testing.T) {
	for _, task := range roomCommandTaskRuns {
		t.Run(task.name, func(t *testing.T) {
			handler := &roomCommandOutcomes{results: map[int]error{17: stoppedRoomError(17, "stopped")}}
			executor := newRoomCommandExecutor(handler, 16, 17, 18)
			err := task.run(executor, map[string]interface{}{"roomIds": []interface{}{float64(17)}, task.key: "save"})
			want := fmt.Sprintf(task.failure, 17) + ": room 17 is not running (status: stopped)"
			if err == nil || err.Error() != want {
				t.Fatalf("selected stopped room: error=%v, want %q", err, want)
			}

			handler.rooms = nil
			err = task.run(executor, map[string]interface{}{"roomIds": []interface{}{float64(17), float64(18)}, task.key: "save"})
			if err == nil || err.Error() != want {
				t.Fatalf("selected rooms: error=%v, want %q", err, want)
			}
			if !reflect.DeepEqual(handler.rooms, []int{17}) {
				t.Fatalf("selected rooms reached %v, want only [17]", handler.rooms)
			}
		})
	}
}

// The real handlers mark the refusal of a room that is not running and the
// lookup of a room that no longer exists, keep their messages, and do not
// mark other failures.
func TestRoomCommandHandlersMarkRoomsThatAreNotRunning(t *testing.T) {
	store := &backupContractRoomStorage{rooms: []models.Room{
		{ID: 98041, ServerType: "vanilla", Status: "stopped"},
		{ID: 98042, ServerType: "vanilla", Status: "preparing"},
		{ID: 98043, ServerType: "vanilla", Status: "running"},
	}}
	broadcast := NewBroadcastHandler(store)
	command := NewCustomCommandHandler(store)
	for _, testCase := range []struct {
		roomID     int
		wantError  string
		notRunning bool
		notFound   bool
	}{
		{roomID: 98041, wantError: "room 98041 is not running (status: stopped)", notRunning: true},
		{roomID: 98042, wantError: "room 98042 is not running (status: preparing)", notRunning: true},
		{roomID: 98043, wantError: "process not found for room 98043"},
		{roomID: 98049, wantError: "room 98049 not found", notFound: true},
	} {
		for name, err := range map[string]error{
			"broadcast": broadcast.SendBroadcast(testCase.roomID, "hello"),
			"command":   command.ExecuteCommand(testCase.roomID, "save"),
		} {
			notRunning, notFound := errors.Is(err, ErrRoomNotRunning), errors.Is(err, ErrRoomNotFound)
			if err == nil || err.Error() != testCase.wantError || notRunning != testCase.notRunning || notFound != testCase.notFound {
				t.Errorf("%s to room %d: error=%v (not running: %v, not found: %v), want %q (not running: %v, not found: %v)",
					name, testCase.roomID, err, notRunning, notFound, testCase.wantError, testCase.notRunning, testCase.notFound)
			}
		}
	}
}

// roomsDeletedAfterListing lists its rooms once and then loses the deleted
// ones: a room deleted while a task runs is listed, but gone by the time its
// handler looks it up under the room's mutation lock.
type roomsDeletedAfterListing struct {
	backupContractRoomStorage
	deleted map[int]bool
}

func (s *roomsDeletedAfterListing) GetAll() ([]models.Room, error) {
	listed, err := s.backupContractRoomStorage.GetAll()
	kept := make([]models.Room, 0, len(s.rooms))
	for _, room := range s.rooms {
		if !s.deleted[room.ID] {
			kept = append(kept, room)
		}
	}
	s.rooms = kept
	return listed, err
}

// A room deleted after a task for all rooms listed the rooms used to fail
// the run with "room N not found", although every room that still exists got
// the broadcast or command. All rooms means every room that still exists.
func TestAllRoomsCommandTasksSkipRoomsDeletedAfterListing(t *testing.T) {
	for _, task := range roomCommandTaskRuns {
		t.Run(task.name, func(t *testing.T) {
			handler := &roomCommandOutcomes{results: map[int]error{17: deletedRoomError(17)}}
			executor := newRoomCommandExecutor(handler, 16, 17, 18)
			if err := task.run(executor, map[string]interface{}{"roomIds": []interface{}{float64(0)}, task.key: "save"}); err != nil {
				t.Fatalf("all-room %s with a deleted room failed: %v", task.name, err)
			}
			if !reflect.DeepEqual(handler.rooms, []int{16, 17, 18}) {
				t.Fatalf("%s reached rooms %v, want every room [16 17 18]", task.name, handler.rooms)
			}

			// A real failure of another room still fails the run, without
			// the deleted room.
			handler.rooms = nil
			handler.results[18] = errors.New("failed to send command: broken pipe")
			err := task.run(executor, map[string]interface{}{"roomIds": []interface{}{float64(0)}, task.key: "save"})
			want := fmt.Sprintf(task.failure, 18) + ": failed to send command: broken pipe"
			if err == nil || err.Error() != want || errors.Is(err, ErrRoomNotFound) {
				t.Fatalf("all-room %s with a deleted and a failing room: error=%v, want %q", task.name, err, want)
			}

			// A selected room deleted after the selection was checked still
			// fails the run.
			handler.rooms = nil
			err = task.run(executor, map[string]interface{}{"roomIds": []interface{}{float64(17), float64(16)}, task.key: "save"})
			want = fmt.Sprintf(task.failure, 17) + ": room 17 not found"
			if err == nil || err.Error() != want {
				t.Fatalf("selected deleted room: error=%v, want %q", err, want)
			}
			if !reflect.DeepEqual(handler.rooms, []int{17}) {
				t.Fatalf("selected rooms reached %v, want only [17]", handler.rooms)
			}
		})
	}
}

// End to end through the real handlers and storage that loses a room after
// listing it.
func TestAllRoomsCommandThroughRealHandlersSkipsARoomDeletedAfterListing(t *testing.T) {
	newExecutor := func() *TaskExecutor {
		store := &roomsDeletedAfterListing{
			backupContractRoomStorage: backupContractRoomStorage{rooms: []models.Room{
				{ID: 98061, ServerType: "vanilla", Status: "stopped"},
				{ID: 98062, ServerType: "vanilla", Status: "running"},
			}},
			deleted: map[int]bool{98062: true},
		}
		return &TaskExecutor{
			roomStorage:          store,
			broadcastHandler:     NewBroadcastHandler(store),
			customCommandHandler: NewCustomCommandHandler(store),
		}
	}
	for _, task := range roomCommandTaskRuns {
		t.Run(task.name, func(t *testing.T) {
			if err := task.run(newExecutor(), map[string]interface{}{"roomIds": []interface{}{float64(0)}, task.key: "save"}); err != nil {
				t.Fatalf("all-room %s with a room deleted after listing failed: %v", task.name, err)
			}
			err := task.run(newExecutor(), map[string]interface{}{"roomIds": []interface{}{float64(98062)}, task.key: "save"})
			want := fmt.Sprintf(task.failure, 98062) + ": room 98062 not found"
			if err == nil || err.Error() != want {
				t.Fatalf("selected room deleted after the check: error=%v, want %q", err, want)
			}
		})
	}
}

// End to end through the real handlers: a stopped room with a lower ID no
// longer keeps a scheduled all-room command from the running room after it.
func TestAllRoomsCommandReachesTheRunningRoomBehindAStoppedOne(t *testing.T) {
	const stoppedRoomID, runningRoomID = 98051, 98052
	process, logPath := startSchedulerCommandProcess(t, runningRoomID)
	store := &backupContractRoomStorage{rooms: []models.Room{
		{ID: stoppedRoomID, ServerType: "vanilla", Status: "stopped"},
		{
			ID:                runningRoomID,
			ServerType:        "vanilla",
			Status:            "running",
			PID:               process.GetPID(),
			ProcessGeneration: process.Generation(),
		},
	}}
	executor := &TaskExecutor{
		roomStorage:          store,
		broadcastHandler:     NewBroadcastHandler(store),
		customCommandHandler: NewCustomCommandHandler(store),
	}
	if err := executor.executeBroadcast(map[string]interface{}{"roomIds": []interface{}{float64(0)}, "message": "hello"}); err != nil {
		t.Fatalf("all-room broadcast: %v", err)
	}
	if err := executor.executeCustomCommand(map[string]interface{}{"roomIds": []interface{}{float64(0)}, "command": "save"}); err != nil {
		t.Fatalf("all-room command: %v", err)
	}
	if lines := waitForSchedulerCommandLines(t, logPath, 2); !reflect.DeepEqual(lines, []string{"say hello", "save"}) {
		t.Fatalf("running room received %v, want [say hello save]", lines)
	}
}
