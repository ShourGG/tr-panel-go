package scheduler

import (
	"database/sql"
	"strings"
	"testing"

	"terraria-panel/models"
)

type cronContractTaskStorage struct {
	updated []*models.ScheduledTask
}

func (s *cronContractTaskStorage) GetAll() ([]models.ScheduledTask, error) { return nil, nil }
func (s *cronContractTaskStorage) GetByID(int) (*models.ScheduledTask, error) {
	return nil, sql.ErrNoRows
}
func (s *cronContractTaskStorage) GetEnabled() ([]models.ScheduledTask, error) { return nil, nil }
func (s *cronContractTaskStorage) Create(*models.ScheduledTask) error          { return nil }
func (s *cronContractTaskStorage) Update(task *models.ScheduledTask) error {
	copy := *task
	s.updated = append(s.updated, &copy)
	return nil
}
func (s *cronContractTaskStorage) Delete(int) error { return nil }
func (s *cronContractTaskStorage) CreateLog(*models.TaskExecutionLog) error {
	return nil
}
func (s *cronContractTaskStorage) UpdateLog(*models.TaskExecutionLog) error {
	return nil
}
func (s *cronContractTaskStorage) GetLogs(int, int) ([]models.TaskExecutionLog, error) {
	return nil, nil
}
func (s *cronContractTaskStorage) DeleteLogs(int) error { return nil }

func TestNormalizeCronExpressionAcceptsLegacyFiveFieldAndSixField(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "legacy five field", input: "0 6 * * *", want: "0 0 6 * * *"},
		{name: "six field", input: "*/5 * * * * *", want: "*/5 * * * * *"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeCronExpression(tt.input)
			if err != nil {
				t.Fatalf("NormalizeCronExpression(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("NormalizeCronExpression(%q)=%q, want %q", tt.input, got, tt.want)
			}
			if err := ValidateCronExpression(tt.input); err != nil {
				t.Fatalf("ValidateCronExpression(%q): %v", tt.input, err)
			}
		})
	}
}

func TestValidateCronExpressionRejectsWrongFieldCountAndSyntax(t *testing.T) {
	for _, expression := range []string{"", "0 0 * *", "0 0 0 * * * *", "0 61 * * *", "not-a-cron"} {
		if err := ValidateCronExpression(expression); err == nil {
			t.Fatalf("ValidateCronExpression(%q) unexpectedly succeeded", expression)
		}
	}
}

func TestSchedulerAddTaskRunsLegacyFiveFieldExpression(t *testing.T) {
	storage := &cronContractTaskStorage{}
	scheduler := NewScheduler(storage, nil)
	task := &models.ScheduledTask{
		ID:             7,
		Name:           "legacy schedule",
		CronExpression: "0 6 * * *",
	}
	if err := scheduler.AddTask(task); err != nil {
		t.Fatalf("AddTask: %v", err)
	}
	t.Cleanup(scheduler.Stop)
	if task.NextRunAt == nil {
		t.Fatal("AddTask did not calculate NextRunAt")
	}
	if len(storage.updated) != 1 {
		t.Fatalf("storage updates=%d, want 1", len(storage.updated))
	}
	if !strings.Contains(storage.updated[0].CronExpression, "0 6 * * *") {
		t.Fatalf("stored expression changed unexpectedly: %q", storage.updated[0].CronExpression)
	}
}
