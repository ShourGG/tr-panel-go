package api

import (
	"errors"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"terraria-panel/models"
	"terraria-panel/scheduler"
)

type schedulerRollbackTaskStorage struct {
	created *models.ScheduledTask
	deleted []int
}

func (s *schedulerRollbackTaskStorage) GetAll() ([]models.ScheduledTask, error) {
	if s.created == nil {
		return nil, nil
	}
	return []models.ScheduledTask{*s.created}, nil
}

func (s *schedulerRollbackTaskStorage) GetByID(id int) (*models.ScheduledTask, error) {
	if s.created == nil || s.created.ID != id {
		return nil, errors.New("task not found")
	}
	task := *s.created
	return &task, nil
}

func (s *schedulerRollbackTaskStorage) GetEnabled() ([]models.ScheduledTask, error) {
	return nil, nil
}

func (s *schedulerRollbackTaskStorage) Create(task *models.ScheduledTask) error {
	// Simulate a post-insert mutation/corrupt value so AddTask rejects after
	// persistence; this exercises the API's database rollback path.
	task.ID = 77
	task.CronExpression = "not a cron expression"
	s.created = task
	return nil
}

func (s *schedulerRollbackTaskStorage) Update(task *models.ScheduledTask) error {
	s.created = task
	return nil
}

func (s *schedulerRollbackTaskStorage) Delete(id int) error {
	s.deleted = append(s.deleted, id)
	return nil
}

func (s *schedulerRollbackTaskStorage) CreateLog(*models.TaskExecutionLog) error { return nil }

func (s *schedulerRollbackTaskStorage) UpdateLog(*models.TaskExecutionLog) error { return nil }

func (s *schedulerRollbackTaskStorage) GetLogs(int, int) ([]models.TaskExecutionLog, error) {
	return nil, nil
}

func (s *schedulerRollbackTaskStorage) DeleteLogs(int) error { return nil }

func TestCreateTaskRollsBackStorageWhenSchedulerRejects(t *testing.T) {
	storage := &schedulerRollbackTaskStorage{}
	oldStorage, oldScheduler := taskStorage, taskScheduler
	taskStorage = storage
	taskScheduler = scheduler.NewScheduler(storage, nil)
	t.Cleanup(func() {
		taskStorage = oldStorage
		taskScheduler = oldScheduler
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/tasks", CreateTask)
	response := performTaskRequest(t, router, http.MethodPost, "/tasks", map[string]any{
		"name":           "rollback me",
		"type":           "backup",
		"cronExpression": "*/5 * * * * *",
	})
	assertTaskErrorResponse(t, response, http.StatusInternalServerError, "添加任务到调度器失败")

	if len(storage.deleted) != 1 || storage.deleted[0] != 77 {
		t.Fatalf("scheduler rejection should delete inserted task, deleted=%v", storage.deleted)
	}
}

func TestUpdateTaskRejectsInvalidCronBeforePersisting(t *testing.T) {
	storage := &fakeTaskStorage{
		getByIDTask: &models.ScheduledTask{
			ID:             42,
			Name:           "nightly",
			Type:           "backup",
			CronExpression: "0 0 * * *",
		},
	}
	oldStorage, oldScheduler := taskStorage, taskScheduler
	taskStorage = storage
	taskScheduler = nil
	t.Cleanup(func() {
		taskStorage = oldStorage
		taskScheduler = oldScheduler
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.PUT("/tasks/:id", UpdateTask)
	response := performTaskRequest(t, router, http.MethodPut, "/tasks/42", map[string]any{
		"cronExpression": "not a cron expression",
	})
	assertTaskErrorResponse(t, response, http.StatusBadRequest, "Cron 表达式无效")
	if storage.updateCalls != 0 {
		t.Fatalf("invalid cron must not persist, updateCalls=%d", storage.updateCalls)
	}
}

func TestCreateTaskRejectsInvalidCronBeforePersisting(t *testing.T) {
	storage := &fakeTaskStorage{}
	oldStorage, oldScheduler := taskStorage, taskScheduler
	taskStorage = storage
	taskScheduler = nil
	t.Cleanup(func() {
		taskStorage = oldStorage
		taskScheduler = oldScheduler
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/tasks", CreateTask)
	response := performTaskRequest(t, router, http.MethodPost, "/tasks", map[string]any{
		"name":           "invalid",
		"type":           "backup",
		"cronExpression": "not a cron expression",
	})
	assertTaskErrorResponse(t, response, http.StatusBadRequest, "Cron 表达式无效")
	if storage.createCalls != 0 {
		t.Fatalf("invalid cron must not persist, createCalls=%d", storage.createCalls)
	}
}
