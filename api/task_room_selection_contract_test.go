package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"terraria-panel/models"
	"terraria-panel/storage"

	"github.com/gin-gonic/gin"
)

type taskRoomSelectionRoomStorage struct {
	storage.RoomStorage
	rooms []models.Room
}

func (store *taskRoomSelectionRoomStorage) GetAll() ([]models.Room, error) {
	return append([]models.Room(nil), store.rooms...), nil
}

func useTaskRoomSelectionRooms(t *testing.T, roomIDs ...int) {
	t.Helper()
	rooms := make([]models.Room, 0, len(roomIDs))
	for _, roomID := range roomIDs {
		rooms = append(rooms, models.Room{ID: roomID})
	}
	previous := roomStorage
	roomStorage = &taskRoomSelectionRoomStorage{rooms: rooms}
	t.Cleanup(func() { roomStorage = previous })
}

func assertTaskRoomSelectionRejected(t *testing.T, status int, body []byte, wantCode string) {
	t.Helper()
	if status != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400; body=%s", status, body)
	}
	var payload struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode body %s: %v", body, err)
	}
	if payload.Success || payload.Code != wantCode || payload.Error == "" {
		t.Fatalf("payload=%+v, want code %s with a message", payload, wantCode)
	}
}

func TestCreateTaskRejectsInvalidRoomSelectionWithStableCodes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useTaskRoomSelectionRooms(t, 3, 8)

	cases := []struct {
		name     string
		taskType string
		params   map[string]any
		code     string
	}{
		{"non-numeric", "backup", map[string]any{"roomIds": []any{"abc"}}, "TASK_ROOM_IDS_INVALID"},
		{"negative", "cleanup_log", map[string]any{"roomIds": []any{-1}, "daysToKeep": 7}, "TASK_ROOM_IDS_INVALID"},
		{"all mixed with a room", "restart", map[string]any{"roomIds": []any{0, 3}}, "TASK_ROOM_IDS_INVALID"},
		{"empty list", "broadcast", map[string]any{"roomIds": []any{}, "message": "hi"}, "TASK_ROOM_IDS_INVALID"},
		{"fractional legacy roomId", "custom_command", map[string]any{"roomId": 2.5, "command": "save"}, "TASK_ROOM_IDS_INVALID"},
		{"not a list", "cleanup_backup", map[string]any{"roomIds": map[string]any{"id": 3}}, "TASK_ROOM_IDS_INVALID"},
		{"restart without a room", "restart", map[string]any{}, "TASK_ROOM_REQUIRED"},
		{"broadcast with legacy room 0", "broadcast", map[string]any{"roomId": 0, "message": "hi"}, "TASK_ROOM_REQUIRED"},
		{"deleted room", "backup", map[string]any{"roomIds": []any{3, 99}}, "TASK_ROOM_NOT_FOUND"},
		{"deleted legacy room", "custom_command", map[string]any{"roomId": 42, "command": "save"}, "TASK_ROOM_NOT_FOUND"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			tasks := &fakeTaskStorage{}
			restoreTaskGlobals(t, tasks)
			router := gin.New()
			router.POST("/tasks", CreateTask)
			response := performTaskRequest(t, router, http.MethodPost, "/tasks", map[string]any{
				"name":           "nightly",
				"type":           testCase.taskType,
				"cronExpression": "0 0 4 * * *",
				"params":         testCase.params,
				"enabled":        false,
			})
			assertTaskRoomSelectionRejected(t, response.Code, response.Body.Bytes(), testCase.code)
			if tasks.createCalls != 0 {
				t.Fatalf("rejected selection was stored, createCalls=%d", tasks.createCalls)
			}
		})
	}
}

func TestCreateTaskAcceptsAllRoomsSentinelAndExistingRooms(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useTaskRoomSelectionRooms(t, 3, 8)

	cases := []struct {
		taskType string
		params   map[string]any
	}{
		{"cleanup_log", map[string]any{"roomIds": []any{0}, "daysToKeep": 7}},
		{"restart", map[string]any{"roomIds": []any{0}}},
		{"broadcast", map[string]any{"roomIds": []any{8, 3}, "message": "hi"}},
		{"custom_command", map[string]any{"roomId": 3, "command": "save"}},
		// v1.5.5 pages stored "all rooms" without a room field for these.
		{"backup", map[string]any{"backupType": "full"}},
		{"cleanup_backup", map[string]any{"daysToKeep": 7}},
		{"backup", nil},
	}
	for _, testCase := range cases {
		tasks := &fakeTaskStorage{}
		restoreTaskGlobals(t, tasks)
		router := gin.New()
		router.POST("/tasks", CreateTask)
		response := performTaskRequest(t, router, http.MethodPost, "/tasks", map[string]any{
			"name":           "nightly",
			"type":           testCase.taskType,
			"cronExpression": "0 0 4 * * *",
			"params":         testCase.params,
			"enabled":        false,
		})
		if response.Code != http.StatusOK || tasks.createCalls != 1 {
			t.Fatalf("%s %v: status=%d createCalls=%d body=%s", testCase.taskType, testCase.params, response.Code, tasks.createCalls, response.Body.String())
		}
	}
}

func TestUpdateTaskValidatesTheRoomSelectionThatWouldBeStored(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useTaskRoomSelectionRooms(t, 3)

	stored := &models.ScheduledTask{ID: 42, Name: "nightly", Type: "backup", CronExpression: "0 0 4 * * *", Params: `{"backupType":"full"}`}
	cases := []struct {
		name string
		body map[string]any
		code string
	}{
		{"invalid params", map[string]any{"params": map[string]any{"roomIds": []any{"abc"}}}, "TASK_ROOM_IDS_INVALID"},
		{"deleted room", map[string]any{"params": map[string]any{"roomIds": []any{7}}}, "TASK_ROOM_NOT_FOUND"},
		// Changing only the type re-checks the stored params: an all-rooms
		// backup without a room field cannot silently become a restart.
		{"type change", map[string]any{"type": "restart"}, "TASK_ROOM_REQUIRED"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			tasks := &fakeTaskStorage{getByIDTask: stored}
			restoreTaskGlobals(t, tasks)
			router := gin.New()
			router.PUT("/tasks/:id", UpdateTask)
			response := performTaskRequest(t, router, http.MethodPut, "/tasks/42", testCase.body)
			assertTaskRoomSelectionRejected(t, response.Code, response.Body.Bytes(), testCase.code)
			if tasks.updateCalls != 0 {
				t.Fatalf("rejected selection was stored, updateCalls=%d", tasks.updateCalls)
			}
		})
	}
}
