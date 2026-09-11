package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/robfig/cron/v3"
	"log"
	"runtime/debug"
	"strings"
	"sync"
	"terraria-panel/models"
	"terraria-panel/storage"
	"time"
)

var ErrTaskExecutionInProgress = errors.New("task execution is already in progress")

type Scheduler struct {
	cron        *cron.Cron
	taskStorage storage.TaskStorage
	executor    *TaskExecutor
	entryMap    map[int]cron.EntryID
	mu          sync.RWMutex
	executionMu sync.Mutex
	executing   map[int]struct{}
}

func NewScheduler(taskStorage storage.TaskStorage, executor *TaskExecutor) *Scheduler {
	return &Scheduler{
		cron: cron.New(
			cron.WithSeconds(),
			cron.WithChain(cron.Recover(cron.DefaultLogger)),
		),
		taskStorage: taskStorage,
		executor:    executor,
		entryMap:    make(map[int]cron.EntryID),
		executing:   make(map[int]struct{}),
	}
}

// NormalizeCronExpression accepts both the six-field form used by the live
// scheduler and the legacy five-field form used by older stored tasks. The
// latter is interpreted as minute/hour/day/month/weekday and gets an explicit
// zero seconds field before it reaches robfig/cron.
func NormalizeCronExpression(expression string) (string, error) {
	expression = strings.TrimSpace(expression)
	if strings.HasPrefix(expression, "@") {
		return expression, nil
	}
	fields := strings.Fields(expression)
	if len(fields) == 5 {
		return "0 " + strings.Join(fields, " "), nil
	}
	if len(fields) == 6 {
		return strings.Join(fields, " "), nil
	}
	return "", fmt.Errorf("cron expression must contain five or six fields")
}

// ValidateCronExpression uses the same normalization and parser as the live
// scheduler so API validation cannot accept an expression that AddTask will
// reject.
func ValidateCronExpression(expression string) error {
	normalized, err := NormalizeCronExpression(expression)
	if err != nil {
		return err
	}
	probe := cron.New(cron.WithSeconds())
	defer probe.Stop()
	_, err = probe.AddFunc(normalized, func() {})
	return err
}

func (s *Scheduler) Start() error {
	log.Println("[Scheduler] Starting scheduler...")
	tasks, err := s.taskStorage.GetEnabled()
	if err != nil {
		return fmt.Errorf("failed to load tasks: %w", err)
	}
	log.Printf("[Scheduler] Loaded %d enabled tasks", len(tasks))
	for _, task := range tasks {
		if err := s.AddTask(&task); err != nil {
			log.Printf("[Scheduler] Failed to add task %d: %v", task.ID, err)
		}
	}
	s.cron.Start()
	log.Println("[Scheduler] Scheduler started successfully")
	return nil
}
func (s *Scheduler) Stop() {
	log.Println("[Scheduler] Stopping scheduler...")
	s.cron.Stop()
	log.Println("[Scheduler] Scheduler stopped")
}
func (s *Scheduler) AddTask(task *models.ScheduledTask) error {
	if task == nil {
		return fmt.Errorf("task is nil")
	}
	normalizedExpression, err := NormalizeCronExpression(task.CronExpression)
	if err != nil {
		return fmt.Errorf("invalid cron expression: %w", err)
	}
	if err := ValidateCronExpression(normalizedExpression); err != nil {
		return fmt.Errorf("invalid cron expression: %w", err)
	}
	previousNextRunAt := task.NextRunAt

	s.mu.Lock()
	defer s.mu.Unlock()
	var previous cron.Entry
	var hadPrevious bool
	if entryID, exists := s.entryMap[task.ID]; exists {
		previous = s.cron.Entry(entryID)
		hadPrevious = previous.Schedule != nil
		s.cron.Remove(entryID)
		delete(s.entryMap, task.ID)
	}
	entryID, err := s.cron.AddFunc(normalizedExpression, func() {
		s.executeTask(task.ID)
	})
	if err != nil {
		if hadPrevious {
			restoredID := s.cron.Schedule(previous.Schedule, previous.Job)
			s.entryMap[task.ID] = restoredID
		}
		return fmt.Errorf("failed to add cron job: %w", err)
	}
	s.entryMap[task.ID] = entryID
	entry := s.cron.Entry(entryID)
	nextRunAt := entry.Next
	if nextRunAt.IsZero() {
		nextRunAt = entry.Schedule.Next(time.Now())
	}
	task.NextRunAt = &nextRunAt
	if s.taskStorage == nil {
		s.cron.Remove(entryID)
		delete(s.entryMap, task.ID)
		task.NextRunAt = previousNextRunAt
		if hadPrevious {
			restoredID := s.cron.Schedule(previous.Schedule, previous.Job)
			s.entryMap[task.ID] = restoredID
		}
		return fmt.Errorf("failed to persist scheduled task: task storage is nil")
	}
	if err := s.taskStorage.Update(task); err != nil {
		s.cron.Remove(entryID)
		delete(s.entryMap, task.ID)
		task.NextRunAt = previousNextRunAt
		if hadPrevious {
			restoredID := s.cron.Schedule(previous.Schedule, previous.Job)
			s.entryMap[task.ID] = restoredID
		}
		return fmt.Errorf("failed to persist scheduled task: %w", err)
	}
	log.Printf("[Scheduler] Added task %d (%s) with cron expression: %s", task.ID, task.Name, task.CronExpression)
	return nil
}
func (s *Scheduler) RemoveTask(taskID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entryID, exists := s.entryMap[taskID]; exists {
		s.cron.Remove(entryID)
		delete(s.entryMap, taskID)
		log.Printf("[Scheduler] Removed task %d", taskID)
	}
}
func (s *Scheduler) ExecuteTaskNow(taskID int) error {
	if !s.beginTaskExecution(taskID) {
		return ErrTaskExecutionInProgress
	}
	go s.executeTaskReserved(taskID)
	return nil
}

func (s *Scheduler) executeTask(taskID int) {
	if !s.beginTaskExecution(taskID) {
		log.Printf("[Scheduler] Skipping overlapping execution for task %d", taskID)
		return
	}
	s.executeTaskReserved(taskID)
}

func (s *Scheduler) beginTaskExecution(taskID int) bool {
	if s == nil || taskID <= 0 {
		return false
	}
	s.executionMu.Lock()
	defer s.executionMu.Unlock()
	if _, exists := s.executing[taskID]; exists {
		return false
	}
	s.executing[taskID] = struct{}{}
	return true
}

func (s *Scheduler) finishTaskExecution(taskID int) {
	if s == nil {
		return
	}
	s.executionMu.Lock()
	delete(s.executing, taskID)
	s.executionMu.Unlock()
}

func (s *Scheduler) executeTaskReserved(taskID int) {
	defer s.finishTaskExecution(taskID)
	var logEntry *models.TaskExecutionLog
	defer func() {
		if recovered := recover(); recovered != nil {
			s.recordTaskPanic(taskID, recovered, logEntry)
		}
	}()
	log.Printf("[Scheduler] Executing task %d...", taskID)
	task, err := s.taskStorage.GetByID(taskID)
	if err != nil {
		log.Printf("[Scheduler] Failed to get task %d: %v", taskID, err)
		return
	}
	if task == nil {
		log.Printf("[Scheduler] Task %d no longer exists", taskID)
		return
	}
	now := time.Now()
	task.LastRunAt = &now
	task.LastRunStatus = "running"
	s.taskStorage.Update(task)
	logEntry = &models.TaskExecutionLog{
		TaskID:    taskID,
		Status:    "running",
		StartedAt: now,
	}
	if err := s.taskStorage.CreateLog(logEntry); err != nil {
		log.Printf("[Scheduler] Failed to persist running execution log for task %d: %v", taskID, err)
		logEntry.ID = 0
	}
	startTime := time.Now()
	if s.executor == nil {
		err = fmt.Errorf("task executor is unavailable")
	} else {
		err = s.executor.Execute(task)
	}
	duration := int(time.Since(startTime).Milliseconds())
	finishedAt := time.Now()
	logEntry.FinishedAt = &finishedAt
	logEntry.Duration = duration
	if err != nil {
		task.LastRunStatus = "failed"
		task.LastRunError = err.Error()
		task.FailedCount++
		logEntry.Status = "failed"
		logEntry.ErrorMessage = err.Error()
		log.Printf("[Scheduler] Task %d failed: %v", taskID, err)
	} else {
		task.LastRunStatus = "success"
		task.LastRunError = ""
		task.SuccessCount++
		logEntry.Status = "success"
		log.Printf("[Scheduler] Task %d completed successfully in %dms", taskID, duration)
	}
	task.RunCount++
	s.mu.RLock()
	if entryID, exists := s.entryMap[taskID]; exists {
		entry := s.cron.Entry(entryID)
		nextRunAt := entry.Next
		task.NextRunAt = &nextRunAt
	}
	s.mu.RUnlock()
	// Publish the terminal execution state before the task's success/failure
	// counters. Readers that observe a terminal task state must be able to find
	// the same execution identity finalized instead of a permanent running row.
	var logErr error
	if logEntry.ID > 0 {
		logErr = s.taskStorage.UpdateLog(logEntry)
	} else {
		logErr = s.taskStorage.CreateLog(logEntry)
	}
	if logErr != nil {
		log.Printf("[Scheduler] Failed to persist terminal execution log for task %d: %v", taskID, logErr)
	}
	if err := s.taskStorage.Update(task); err != nil {
		log.Printf("[Scheduler] Failed to persist terminal task state for task %d: %v", taskID, err)
	}
}

func (s *Scheduler) recordTaskPanic(taskID int, recovered interface{}, logEntry *models.TaskExecutionLog) {
	panicMessage := fmt.Sprintf("task panicked: %v", recovered)
	log.Printf("[Scheduler] Task %d panic: %s\n%s", taskID, panicMessage, debug.Stack())
	if s == nil || s.taskStorage == nil {
		return
	}
	task, err := s.taskStorage.GetByID(taskID)
	if err != nil || task == nil {
		return
	}
	now := time.Now()
	task.LastRunAt = &now
	task.LastRunStatus = "failed"
	task.LastRunError = panicMessage
	task.FailedCount++
	task.RunCount++
	if logEntry == nil {
		logEntry = &models.TaskExecutionLog{TaskID: taskID, StartedAt: now}
	}
	logEntry.Status = "failed"
	logEntry.ErrorMessage = panicMessage
	logEntry.FinishedAt = &now
	logEntry.Duration = int(now.Sub(logEntry.StartedAt).Milliseconds())
	var logErr error
	if logEntry.ID > 0 {
		logErr = s.taskStorage.UpdateLog(logEntry)
	} else {
		logErr = s.taskStorage.CreateLog(logEntry)
	}
	if logErr != nil {
		log.Printf("[Scheduler] Failed to persist panic execution log for task %d: %v", taskID, logErr)
	}
	if err := s.taskStorage.Update(task); err != nil {
		log.Printf("[Scheduler] Failed to persist panic task state for task %d: %v", taskID, err)
	}
}
func (s *Scheduler) ReloadTask(taskID int) error {
	task, err := s.taskStorage.GetByID(taskID)
	if err != nil {
		return err
	}
	if task.Enabled {
		return s.AddTask(task)
	} else {
		s.RemoveTask(taskID)
		return nil
	}
}
func ParseTaskParams(paramsJSON string) (map[string]interface{}, error) {
	var params map[string]interface{}
	if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil {
		return nil, err
	}
	return params, nil
}
