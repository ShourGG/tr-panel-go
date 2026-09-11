package scheduler

import (
	"strings"
	"testing"

	"terraria-panel/models"
)

func TestTaskExecutorFailsClosedForNilExecutorAndTask(t *testing.T) {
	var nilExecutor *TaskExecutor
	if err := nilExecutor.Execute(&models.ScheduledTask{Type: "custom_command"}); err == nil || !strings.Contains(err.Error(), "task executor is unavailable") {
		t.Fatalf("nil executor error=%v, want unavailable", err)
	}
	if err := (&TaskExecutor{}).Execute(nil); err == nil || !strings.Contains(err.Error(), "task is nil") {
		t.Fatalf("nil task error=%v, want task is nil", err)
	}
}

func TestTaskExecutorFailsClosedForMissingHandlers(t *testing.T) {
	tests := []struct {
		name string
		task models.ScheduledTask
		want string
	}{
		{name: "backup", task: models.ScheduledTask{Type: "backup", Params: `{"roomIds":[1]}`}, want: "backup handler is unavailable"},
		{name: "restart", task: models.ScheduledTask{Type: "restart", Params: `{"roomId":1}`}, want: "restart handler is unavailable"},
		{name: "cleanup backup", task: models.ScheduledTask{Type: "cleanup_backup", Params: `{"roomId":1}`}, want: "cleanup backup handler is unavailable"},
		{name: "cleanup log", task: models.ScheduledTask{Type: "cleanup_log", Params: `{"roomId":1}`}, want: "cleanup log handler is unavailable"},
		{name: "broadcast", task: models.ScheduledTask{Type: "broadcast", Params: `{"roomId":1,"message":"hello"}`}, want: "broadcast handler is unavailable"},
		{name: "custom command", task: models.ScheduledTask{Type: "custom_command", Params: `{"roomId":1,"command":"save"}`}, want: "custom command handler is unavailable"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			err := (&TaskExecutor{}).Execute(&testCase.task)
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error=%v, want %q", err, testCase.want)
			}
		})
	}
}

func TestTaskExecutorAllRoomResolutionFailsClosedWithoutStorage(t *testing.T) {
	executor := &TaskExecutor{}
	if err := executor.executeBroadcast(map[string]interface{}{
		"roomIds": []interface{}{float64(0)},
		"message": "hello",
	}); err == nil || !strings.Contains(err.Error(), "broadcast handler is unavailable") {
		t.Fatalf("all-room broadcast error=%v, want missing handler before room lookup", err)
	}

	executor.broadcastHandler = &multiRoomBroadcastHandler{}
	if err := executor.executeBroadcast(map[string]interface{}{
		"roomIds": []interface{}{float64(0)},
		"message": "hello",
	}); err == nil || !strings.Contains(err.Error(), "room storage is unavailable") {
		t.Fatalf("all-room broadcast error=%v, want room storage unavailable", err)
	}
}
