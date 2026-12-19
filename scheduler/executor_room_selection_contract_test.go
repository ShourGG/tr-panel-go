package scheduler

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"
	"testing"

	"terraria-panel/models"
)

// selectionRecorder implements every task handler and records which room each
// call targeted, so a test can see exactly what a run touched.
type selectionRecorder struct{ calls []string }

func (r *selectionRecorder) record(kind string, roomID int) error {
	r.calls = append(r.calls, fmt.Sprintf("%s:%d", kind, roomID))
	return nil
}
func (r *selectionRecorder) CreateBackup(roomID int, _, _ string) error {
	return r.record("backup", roomID)
}
func (r *selectionRecorder) RestartRoom(roomID int) error { return r.record("restart", roomID) }
func (r *selectionRecorder) CleanupOldBackups(roomID, _ int) error {
	return r.record("cleanup_backup", roomID)
}
func (r *selectionRecorder) CleanupOldLogs(roomID, _ int) error {
	return r.record("cleanup_log", roomID)
}
func (r *selectionRecorder) SendBroadcast(roomID int, _ string) error {
	return r.record("broadcast", roomID)
}
func (r *selectionRecorder) ExecuteCommand(roomID int, _ string) error {
	return r.record("custom_command", roomID)
}

func newSelectionExecutor(roomIDs ...int) (*TaskExecutor, *selectionRecorder) {
	rooms := make([]models.Room, 0, len(roomIDs))
	for _, roomID := range roomIDs {
		rooms = append(rooms, models.Room{ID: roomID})
	}
	recorder := &selectionRecorder{}
	return &TaskExecutor{
		roomStorage:          &backupContractRoomStorage{rooms: rooms},
		backupHandler:        recorder,
		restartHandler:       recorder,
		cleanupBackupHandler: recorder,
		cleanupLogHandler:    recorder,
		broadcastHandler:     recorder,
		customCommandHandler: recorder,
	}, recorder
}

// taskPayloadExtras are the non-room params each task type needs to run.
var taskPayloadExtras = map[string]string{
	"backup":         `"backupType":"full"`,
	"restart":        ``,
	"cleanup_backup": `"daysToKeep":7`,
	"cleanup_log":    `"daysToKeep":7`,
	"broadcast":      `"message":"hello"`,
	"custom_command": `"command":"save"`,
}

func taskParams(taskType, roomSelection string) string {
	fields := make([]string, 0, 2)
	if roomSelection != "" {
		fields = append(fields, roomSelection)
	}
	if extra := taskPayloadExtras[taskType]; extra != "" {
		fields = append(fields, extra)
	}
	return "{" + strings.Join(fields, ",") + "}"
}

// The schedule page's "全部房间" option must reach every room whatever the task
// type. roomIds:[0] is what the page sends for it; tasks stored by v1.5.5 and
// earlier have no room field at all for backup and both cleanup types (the only
// types that page let run on all rooms), and must keep meaning all rooms.
func TestScheduledAllRoomsSelectionCoversEveryRoomForEveryTaskType(t *testing.T) {
	want := map[string][]string{
		"backup":  {"backup:3", "backup:8"},
		"restart": {"restart:3", "restart:8"},
		// Room 0 is the whole backup directory for backup cleanup.
		"cleanup_backup": {"cleanup_backup:0"},
		// Room 0 is the panel log; all rooms also cleans every room log.
		"cleanup_log":    {"cleanup_log:0", "cleanup_log:3", "cleanup_log:8"},
		"broadcast":      {"broadcast:3", "broadcast:8"},
		"custom_command": {"custom_command:3", "custom_command:8"},
	}
	selections := map[string][]string{
		`"roomIds":[0]`:       {"backup", "restart", "cleanup_backup", "cleanup_log", "broadcast", "custom_command"},
		``:                    {"backup", "cleanup_backup", "cleanup_log"},
		`"roomIds":null`:      {"backup", "cleanup_backup", "cleanup_log"},
		`"roomId":0`:          {"backup", "cleanup_backup", "cleanup_log"},
		`"roomIds":[0,0]`:     {"backup", "cleanup_log"},
		`"roomIds":["0"]`:     {"backup"},
		`"roomIds":0`:         {"cleanup_log"},
		`"roomIds":[0.0]`:     {"restart"},
		`"roomIds":[0],"x":1`: {"broadcast"},
	}
	for selection, taskTypes := range selections {
		for _, taskType := range taskTypes {
			params := taskParams(taskType, selection)
			t.Run(taskType+" "+params, func(t *testing.T) {
				executor, recorder := newSelectionExecutor(3, 8)
				if err := executor.Execute(&models.ScheduledTask{ID: 1, Type: taskType, Params: params}); err != nil {
					t.Fatalf("execute: %v", err)
				}
				if !reflect.DeepEqual(recorder.calls, want[taskType]) {
					t.Fatalf("calls=%v, want %v", recorder.calls, want[taskType])
				}
			})
		}
	}
}

func TestScheduledExplicitRoomSelectionTargetsOnlyThoseRooms(t *testing.T) {
	selections := map[string][]int{
		`"roomIds":[8]`:            {8},
		`"roomIds":[8,3,8]`:        {8, 3},
		`"roomIds":["8"]`:          {8},
		`"roomIds":[8.0]`:          {8},
		`"roomId":8`:               {8},
		`"roomId":"8"`:             {8},
		`"roomIds":[3],"roomId":8`: {3},
	}
	for selection, rooms := range selections {
		for taskType := range taskPayloadExtras {
			params := taskParams(taskType, selection)
			t.Run(taskType+" "+params, func(t *testing.T) {
				executor, recorder := newSelectionExecutor(3, 8)
				if err := executor.Execute(&models.ScheduledTask{ID: 1, Type: taskType, Params: params}); err != nil {
					t.Fatalf("execute: %v", err)
				}
				want := make([]string, 0, len(rooms))
				for _, roomID := range rooms {
					want = append(want, fmt.Sprintf("%s:%d", taskType, roomID))
				}
				if !reflect.DeepEqual(recorder.calls, want) {
					t.Fatalf("calls=%v, want %v", recorder.calls, want)
				}
			})
		}
	}
}

// An invalid selection used to be filtered down to nothing and then treated as
// "all rooms", so a typo restarted or broadcast to every server. It must fail
// the run instead, before any room is touched.
func TestScheduledInvalidRoomSelectionFailsWithoutTouchingAnyRoom(t *testing.T) {
	invalid := []string{
		`"roomIds":["abc"]`,
		`"roomIds":["all"]`,
		`"roomIds":[-1]`,
		`"roomIds":[3,-1]`,
		`"roomIds":[0,3]`,
		`"roomIds":[3,"abc"]`,
		`"roomIds":[3.5]`,
		`"roomIds":[]`,
		`"roomIds":[true]`,
		`"roomIds":[null]`,
		`"roomIds":[[3]]`,
		`"roomIds":"abc"`,
		`"roomIds":-3`,
		`"roomIds":{"id":3}`,
		`"roomIds":true`,
		`"roomIds":[1e100]`,
		`"roomId":"abc"`,
		`"roomId":-2`,
		`"roomId":2.5`,
		`"roomId":[3]`,
		`"roomId":true`,
		// Rooms that no longer exist (deleted after the task was saved).
		`"roomIds":[99]`,
		`"roomIds":[3,99]`,
		`"roomId":99`,
	}
	for _, selection := range invalid {
		for taskType := range taskPayloadExtras {
			params := taskParams(taskType, selection)
			t.Run(taskType+" "+params, func(t *testing.T) {
				executor, recorder := newSelectionExecutor(3, 8)
				err := executor.Execute(&models.ScheduledTask{ID: 1, Type: taskType, Params: params})
				if err == nil {
					t.Fatalf("invalid selection ran: calls=%v", recorder.calls)
				}
				if len(recorder.calls) != 0 {
					t.Fatalf("invalid selection touched rooms %v (err=%v)", recorder.calls, err)
				}
			})
		}
	}
}

// Restart, broadcast and custom command never had an implicit "all rooms":
// without a room they must keep failing rather than hit every server.
func TestScheduledRoomTasksStillRequireAnExplicitSelection(t *testing.T) {
	for _, taskType := range []string{"restart", "broadcast", "custom_command"} {
		for _, selection := range []string{``, `"roomId":0`, `"roomIds":null`, `"roomId":null`} {
			params := taskParams(taskType, selection)
			t.Run(taskType+" "+params, func(t *testing.T) {
				executor, recorder := newSelectionExecutor(3, 8)
				err := executor.Execute(&models.ScheduledTask{ID: 1, Type: taskType, Params: params})
				if err == nil || len(recorder.calls) != 0 {
					t.Fatalf("err=%v calls=%v, want a failure without touching rooms", err, recorder.calls)
				}
			})
		}
	}
}

func TestSchedulerRecordsInvalidRoomSelectionAsFailedRun(t *testing.T) {
	var logs bytes.Buffer
	previousOutput := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousOutput) })

	store := newSchedulerContractTaskStorage(models.ScheduledTask{
		ID:     21,
		Name:   "typo backup",
		Type:   "backup",
		Params: `{"roomIds":["abc"],"backupType":"full"}`,
	})
	executor, recorder := newSelectionExecutor(3, 8)
	NewScheduler(store, executor).executeTask(21)

	task := store.task(21)
	if task.LastRunStatus != "failed" || task.FailedCount != 1 || task.SuccessCount != 0 {
		t.Fatalf("invalid selection was not recorded as a failed run: %+v", task)
	}
	if !strings.Contains(task.LastRunError, `"abc"`) {
		t.Fatalf("run error does not name the invalid value: %q", task.LastRunError)
	}
	runLogs, err := store.GetLogs(21, 10)
	if err != nil {
		t.Fatalf("get run logs: %v", err)
	}
	if len(runLogs) != 1 || runLogs[0].Status != "failed" || runLogs[0].ErrorMessage != task.LastRunError {
		t.Fatalf("execution log was not finalized as failed: %+v", runLogs)
	}
	if len(recorder.calls) != 0 {
		t.Fatalf("invalid selection touched rooms: %v", recorder.calls)
	}
	if !strings.Contains(logs.String(), "Task 21 failed") || !strings.Contains(logs.String(), `"abc"`) {
		t.Fatalf("failure was not logged: %q", logs.String())
	}
}

// The task API reports these codes when a task is saved; a run records the
// same message when it is rejected.
func TestParseTaskRoomSelectionReportsStableCodes(t *testing.T) {
	cases := []struct {
		taskType string
		params   map[string]interface{}
		code     string
	}{
		{"backup", map[string]interface{}{"roomIds": []interface{}{"abc"}}, TaskRoomIDsInvalidCode},
		{"backup", map[string]interface{}{"roomIds": []interface{}{}}, TaskRoomIDsInvalidCode},
		{"cleanup_log", map[string]interface{}{"roomIds": []interface{}{float64(0), float64(3)}}, TaskRoomIDsInvalidCode},
		{"restart", map[string]interface{}{"roomId": float64(-1)}, TaskRoomIDsInvalidCode},
		{"restart", map[string]interface{}{}, TaskRoomRequiredCode},
		{"broadcast", nil, TaskRoomRequiredCode},
		{"custom_command", map[string]interface{}{"roomId": float64(0)}, TaskRoomRequiredCode},
	}
	for _, testCase := range cases {
		_, err := ParseTaskRoomSelection(testCase.taskType, testCase.params)
		var selectionErr *TaskRoomSelectionError
		if !errors.As(err, &selectionErr) || selectionErr.Code != testCase.code || selectionErr.Message == "" {
			t.Fatalf("%s %v: err=%v, want code %s", testCase.taskType, testCase.params, err, testCase.code)
		}
	}

	selection, err := ParseTaskRoomSelection("restart", map[string]interface{}{"roomIds": []interface{}{float64(0)}})
	if err != nil || !selection.All || len(selection.RoomIDs) != 0 {
		t.Fatalf("[0] selection=%+v err=%v, want all rooms", selection, err)
	}
	selection, err = ParseTaskRoomSelection("cleanup_log", nil)
	if err != nil || !selection.All {
		t.Fatalf("legacy cleanup_log selection=%+v err=%v, want all rooms", selection, err)
	}

	store := &backupContractRoomStorage{rooms: []models.Room{{ID: 3}}}
	if err := CheckTaskRoomsExist(store, []int{3}); err != nil {
		t.Fatalf("existing room rejected: %v", err)
	}
	err = CheckTaskRoomsExist(store, []int{3, 99, 100})
	var selectionErr *TaskRoomSelectionError
	if !errors.As(err, &selectionErr) || selectionErr.Code != TaskRoomNotFoundCode || !strings.Contains(selectionErr.Message, "#99、#100") {
		t.Fatalf("missing rooms error=%v, want %s naming #99、#100", err, TaskRoomNotFoundCode)
	}
	if err := CheckTaskRoomsExist(nil, []int{3}); err == nil || errors.As(err, &selectionErr) {
		t.Fatalf("missing storage error=%v, want a plain failure", err)
	}
}
