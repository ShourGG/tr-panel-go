package scheduler

import (
	"errors"
	"sync"
	"testing"
	"time"

	"terraria-panel/models"
)

type schedulerContractTaskStorage struct {
	mu        sync.Mutex
	tasks     map[int]models.ScheduledTask
	updateErr error
	logs      []models.TaskExecutionLog
}

func newSchedulerContractTaskStorage(tasks ...models.ScheduledTask) *schedulerContractTaskStorage {
	store := &schedulerContractTaskStorage{tasks: make(map[int]models.ScheduledTask)}
	for _, task := range tasks {
		store.tasks[task.ID] = task
	}
	return store
}

func (s *schedulerContractTaskStorage) GetAll() ([]models.ScheduledTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]models.ScheduledTask, 0, len(s.tasks))
	for _, task := range s.tasks {
		result = append(result, task)
	}
	return result, nil
}

func (s *schedulerContractTaskStorage) GetByID(id int) (*models.ScheduledTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[id]
	if !ok {
		return nil, errors.New("task not found")
	}
	return &task, nil
}

func (s *schedulerContractTaskStorage) GetEnabled() ([]models.ScheduledTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]models.ScheduledTask, 0, len(s.tasks))
	for _, task := range s.tasks {
		if task.Enabled {
			result = append(result, task)
		}
	}
	return result, nil
}

func (s *schedulerContractTaskStorage) Create(task *models.ScheduledTask) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if task.ID == 0 {
		task.ID = 1
	}
	s.tasks[task.ID] = *task
	return nil
}

func (s *schedulerContractTaskStorage) Update(task *models.ScheduledTask) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updateErr != nil {
		return s.updateErr
	}
	s.tasks[task.ID] = *task
	return nil
}

func (s *schedulerContractTaskStorage) Delete(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tasks, id)
	return nil
}

func (s *schedulerContractTaskStorage) CreateLog(log *models.TaskExecutionLog) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	log.ID = len(s.logs) + 1
	s.logs = append(s.logs, *log)
	return nil
}

func (s *schedulerContractTaskStorage) UpdateLog(log *models.TaskExecutionLog) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.logs {
		if s.logs[index].ID == log.ID && s.logs[index].TaskID == log.TaskID {
			s.logs[index] = *log
			return nil
		}
	}
	return errors.New("task execution log not found")
}

func (s *schedulerContractTaskStorage) GetLogs(taskID int, limit int) ([]models.TaskExecutionLog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]models.TaskExecutionLog, 0)
	for _, log := range s.logs {
		if log.TaskID == taskID {
			result = append(result, log)
		}
	}
	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (s *schedulerContractTaskStorage) DeleteLogs(taskID int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	filtered := s.logs[:0]
	for _, log := range s.logs {
		if log.TaskID != taskID {
			filtered = append(filtered, log)
		}
	}
	s.logs = filtered
	return nil
}

func (s *schedulerContractTaskStorage) task(id int) models.ScheduledTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tasks[id]
}

type schedulerContractCommandHandler struct {
	called chan int
}

type blockingSchedulerContractCommandHandler struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	calls   int
}

func (h *schedulerContractCommandHandler) ExecuteCommand(roomID int, _ string) error {
	select {
	case h.called <- roomID:
	default:
	}
	return nil
}

func (h *blockingSchedulerContractCommandHandler) ExecuteCommand(int, string) error {
	h.mu.Lock()
	h.calls++
	h.mu.Unlock()
	h.once.Do(func() { close(h.started) })
	<-h.release
	return nil
}

func (h *blockingSchedulerContractCommandHandler) callCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

func TestCronExpressionSupportsFiveAndSixFields(t *testing.T) {
	tests := []struct {
		name       string
		expression string
		want       string
	}{
		{name: "five fields", expression: "*/5 * * * *", want: "0 */5 * * * *"},
		{name: "six fields", expression: "*/5 * * * * *", want: "*/5 * * * * *"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := NormalizeCronExpression(test.expression)
			if err != nil {
				t.Fatalf("normalize cron: %v", err)
			}
			if got != test.want {
				t.Fatalf("normalized cron=%q, want %q", got, test.want)
			}
			if err := ValidateCronExpression(test.expression); err != nil {
				t.Fatalf("validate cron: %v", err)
			}
		})
	}

	for _, expression := range []string{"", "* * * *", "* * * * * * *", "61 * * * *"} {
		if err := ValidateCronExpression(expression); err == nil {
			t.Fatalf("invalid cron %q was accepted", expression)
		}
	}
}

func TestAddTaskRejectsInvalidReplacementWithoutDroppingExistingEntry(t *testing.T) {
	store := newSchedulerContractTaskStorage()
	scheduler := NewScheduler(store, nil)
	task := &models.ScheduledTask{ID: 9, Name: "daily", Enabled: true, CronExpression: "0 0 0 1 1 *"}
	if err := scheduler.AddTask(task); err != nil {
		t.Fatalf("add initial task: %v", err)
	}
	oldEntryID := scheduler.entryMap[task.ID]

	task.CronExpression = "invalid cron"
	if err := scheduler.AddTask(task); err == nil {
		t.Fatal("invalid replacement cron was accepted")
	}
	if got := scheduler.entryMap[task.ID]; got != oldEntryID {
		t.Fatalf("existing entry was dropped: got %d want %d", got, oldEntryID)
	}
	if entries := scheduler.cron.Entries(); len(entries) != 1 {
		t.Fatalf("unexpected cron entry count after rejected replacement: %d", len(entries))
	}
}

func TestAddTaskRollsBackCronWhenStorageUpdateFails(t *testing.T) {
	store := newSchedulerContractTaskStorage()
	store.updateErr = errors.New("storage unavailable")
	scheduler := NewScheduler(store, nil)
	task := &models.ScheduledTask{ID: 10, Name: "daily", Enabled: true, CronExpression: "0 0 0 1 1 *"}
	if err := scheduler.AddTask(task); err == nil {
		t.Fatal("storage update failure should be returned")
	}
	if _, exists := scheduler.entryMap[task.ID]; exists {
		t.Fatal("cron entry remained after storage update failure")
	}
	if entries := scheduler.cron.Entries(); len(entries) != 0 {
		t.Fatalf("unexpected cron entries after rollback: %d", len(entries))
	}
}

func TestAddTaskSetsNextRunBeforeSchedulerStart(t *testing.T) {
	store := newSchedulerContractTaskStorage()
	scheduler := NewScheduler(store, nil)
	task := &models.ScheduledTask{ID: 11, Name: "every five minutes", Enabled: true, CronExpression: "*/5 * * * *"}
	if err := scheduler.AddTask(task); err != nil {
		t.Fatalf("add five-field task: %v", err)
	}
	if task.NextRunAt == nil || task.NextRunAt.IsZero() {
		t.Fatal("AddTask should persist a non-zero next run time before Start")
	}
	if normalized, _ := NormalizeCronExpression(task.CronExpression); normalized != "0 */5 * * * *" {
		t.Fatalf("unexpected normalized expression: %q", normalized)
	}
}

func TestSchedulerRunsTaskOnRealCronTick(t *testing.T) {
	store := newSchedulerContractTaskStorage(models.ScheduledTask{
		ID:             12,
		Name:           "tick command",
		Type:           "custom_command",
		Enabled:        true,
		CronExpression: "*/1 * * * * *",
		Params:         `{"roomId":1,"command":"save"}`,
	})
	handler := &schedulerContractCommandHandler{called: make(chan int, 1)}
	executor := &TaskExecutor{customCommandHandler: handler}
	scheduler := NewScheduler(store, executor)
	if err := scheduler.Start(); err != nil {
		t.Fatalf("start scheduler: %v", err)
	}
	defer scheduler.Stop()

	select {
	case roomID := <-handler.called:
		if roomID != 1 {
			t.Fatalf("tick targeted room %d, want 1", roomID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("scheduler did not execute task on a real cron tick")
	}

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		task := store.task(12)
		if task.LastRunStatus == "success" && task.RunCount >= 1 && task.SuccessCount >= 1 {
			logs, _ := store.GetLogs(12, 10)
			if len(logs) != 1 {
				t.Fatalf("execution logs=%d, want one stable execution identity", len(logs))
			}
			if logs[0].ID == 0 || logs[0].Status != "success" || logs[0].FinishedAt == nil {
				t.Fatalf("execution log was not finalized in place: %+v", logs[0])
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	task := store.task(12)
	t.Fatalf("task did not reach success state: %+v", task)
}

func TestSchedulerPreventsOverlappingExecutionPerTask(t *testing.T) {
	store := newSchedulerContractTaskStorage(models.ScheduledTask{
		ID:     13,
		Name:   "single flight command",
		Type:   "custom_command",
		Params: `{"roomId":1,"command":"save"}`,
	})
	handler := &blockingSchedulerContractCommandHandler{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	taskScheduler := NewScheduler(store, &TaskExecutor{customCommandHandler: handler})
	if err := taskScheduler.ExecuteTaskNow(13); err != nil {
		t.Fatalf("start first execution: %v", err)
	}
	select {
	case <-handler.started:
	case <-time.After(time.Second):
		t.Fatal("first execution did not reach the blocking handler")
	}

	if err := taskScheduler.ExecuteTaskNow(13); !errors.Is(err, ErrTaskExecutionInProgress) {
		t.Fatalf("overlapping manual execution error=%v, want ErrTaskExecutionInProgress", err)
	}
	// The cron entry uses executeTask directly. It must share the same
	// reservation and skip without creating a second log or counter update.
	taskScheduler.executeTask(13)
	if handler.callCount() != 1 {
		t.Fatalf("overlapping execution reached handler %d times, want 1", handler.callCount())
	}
	logs, err := store.GetLogs(13, 10)
	if err != nil {
		t.Fatalf("get running execution log: %v", err)
	}
	if len(logs) != 1 || logs[0].Status != "running" {
		t.Fatalf("overlap created an extra or invalid execution log: %+v", logs)
	}

	close(handler.release)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		task := store.task(13)
		if task.LastRunStatus == "success" && task.RunCount == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	task := store.task(13)
	if task.RunCount != 1 || task.SuccessCount != 1 || task.FailedCount != 0 {
		t.Fatalf("single execution counters are inconsistent: %+v", task)
	}
	logs, err = store.GetLogs(13, 10)
	if err != nil {
		t.Fatalf("get completed execution logs: %v", err)
	}
	if len(logs) != 1 || logs[0].ID == 0 || logs[0].Status != "success" || logs[0].FinishedAt == nil {
		t.Fatalf("single execution log was not finalized in place: %+v", logs)
	}

	if err := taskScheduler.ExecuteTaskNow(13); err != nil {
		t.Fatalf("reservation was not released after completion: %v", err)
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if store.task(13).RunCount == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if task := store.task(13); task.RunCount != 2 || task.SuccessCount != 2 {
		t.Fatalf("later execution did not run after reservation release: %+v", task)
	}
	logs, err = store.GetLogs(13, 10)
	if err != nil {
		t.Fatalf("get later execution logs: %v", err)
	}
	if len(logs) != 2 || logs[0].ID == logs[1].ID {
		t.Fatalf("later execution did not receive a distinct stable log identity: %+v", logs)
	}
}
