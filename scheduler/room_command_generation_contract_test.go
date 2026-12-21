package scheduler

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"terraria-panel/models"
	"terraria-panel/storage"
	"terraria-panel/utils"
)

const schedulerCommandContractTimeout = 10 * time.Second

// The child consumes stdin and records commands so the tests can distinguish a
// command that was accepted by the runtime from one rejected before dispatch.
func TestSchedulerCommandProcessHelper(t *testing.T) {
	if os.Getenv("GO_WANT_SCHEDULER_COMMAND_HELPER") != "1" {
		return
	}
	logPath := os.Getenv("GO_SCHEDULER_COMMAND_LOG")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := scanner.Text()
		if logPath != "" {
			file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err == nil {
				_, _ = fmt.Fprintln(file, line)
				_ = file.Close()
			}
		}
		if line == "exit" {
			return
		}
	}
}

type schedulerCommandRoomStorage struct {
	room models.Room
}

func (s *schedulerCommandRoomStorage) GetAll() ([]models.Room, error) {
	return []models.Room{s.room}, nil
}

func (s *schedulerCommandRoomStorage) GetByID(id int) (*models.Room, error) {
	if s == nil || s.room.ID != id {
		return nil, nil
	}
	room := s.room
	return &room, nil
}

func (*schedulerCommandRoomStorage) Create(*models.Room) error { return nil }
func (*schedulerCommandRoomStorage) Update(*models.Room) error { return nil }
func (*schedulerCommandRoomStorage) Delete(int) error          { return nil }
func (*schedulerCommandRoomStorage) UpdateStatus(int, string, int) error {
	return nil
}
func (*schedulerCommandRoomStorage) UpdateAdminToken(int, string) error { return nil }

var _ storage.RoomStorage = (*schedulerCommandRoomStorage)(nil)

func startSchedulerCommandProcess(t *testing.T, roomID int) (*utils.Process, string) {
	t.Helper()
	if previous, exists := utils.GetProcess(roomID); exists && previous != nil {
		_ = utils.StopProcess(roomID)
	}
	logPath := filepath.Join(t.TempDir(), "commands.log")
	process, err := utils.StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=^TestSchedulerCommandProcessHelper$", "--"},
		"",
		map[string]string{
			"GO_WANT_SCHEDULER_COMMAND_HELPER": "1",
			"GO_SCHEDULER_COMMAND_LOG":         logPath,
		},
		io.Discard,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start scheduler command helper: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(roomID); exists && current == process {
			_ = utils.StopProcessForIdentity(roomID, process.Identity())
		}
	})
	deadline := time.Now().Add(schedulerCommandContractTimeout)
	for !process.IsRunning() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !process.IsRunning() {
		t.Fatalf("scheduler command helper exited before test")
	}
	return process, logPath
}

func waitForSchedulerCommandLines(t *testing.T, path string, want int) []string {
	t.Helper()
	// The transport write can complete before the helper process is scheduled
	// to drain its stdin pipe. Keep this bounded, but allow full-suite/race CI
	// contention without misclassifying a delayed child read as a lost command.
	deadline := time.Now().Add(schedulerCommandContractTimeout)
	for {
		lines := readSchedulerCommandLines(path)
		if len(lines) == want || !time.Now().Before(deadline) {
			return lines
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// readSchedulerCommandLines returns the complete lines in the helper's command
// log. The helper creates the file before it writes a line into it, so an empty
// file holds no command yet (splitting "" would yield one empty "line") and a
// line still missing its newline is not complete.
func readSchedulerCommandLines(path string) []string {
	payload, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	end := strings.LastIndexByte(string(payload), '\n')
	if end < 0 {
		return nil
	}
	return strings.Split(string(payload[:end]), "\n")
}

func TestScheduledRoomCommandsRequirePersistedProcessGeneration(t *testing.T) {
	cases := []struct {
		name string
		send func(BroadcastHandler, CustomCommandHandler) error
		want string
	}{
		{name: "broadcast", send: func(b BroadcastHandler, _ CustomCommandHandler) error {
			return b.SendBroadcast(98001, "hello")
		}, want: "say hello"},
		{name: "custom command", send: func(_ BroadcastHandler, c CustomCommandHandler) error {
			return c.ExecuteCommand(98002, "save")
		}, want: "save"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			roomID := 98001
			if testCase.name == "custom command" {
				roomID = 98002
			}
			process, logPath := startSchedulerCommandProcess(t, roomID)
			store := &schedulerCommandRoomStorage{room: models.Room{
				ID:                roomID,
				ServerType:        "vanilla",
				Status:            "running",
				PID:               process.GetPID(),
				ProcessGeneration: process.Generation(),
			}}
			broadcast := NewBroadcastHandler(store)
			command := NewCustomCommandHandler(store)

			if err := testCase.send(broadcast, command); err != nil {
				t.Fatalf("matching generation command rejected: %v", err)
			}
			lines := waitForSchedulerCommandLines(t, logPath, 1)
			if len(lines) != 1 || lines[0] != testCase.want {
				t.Fatalf("runtime commands=%q, want [%q]", lines, testCase.want)
			}

			store.room.ProcessGeneration++
			err := testCase.send(broadcast, command)
			if err == nil || !strings.Contains(err.Error(), "process identity mismatch") {
				t.Fatalf("mismatched generation error=%v, want process identity mismatch", err)
			}
			// The helper reads stdin in order: had the rejected command been
			// written, it would be logged before this marker sent to the live
			// generation, so waiting for the marker replaces guessing how long
			// a late line might take to show up.
			const marker = "scheduler-contract-marker"
			if err := process.SendCommandContextForGeneration(context.Background(), process.Generation(), marker); err != nil {
				t.Fatalf("send marker command: %v", err)
			}
			lines = waitForSchedulerCommandLines(t, logPath, 2)
			if want := []string{testCase.want, marker}; !slices.Equal(lines, want) {
				t.Fatalf("mismatched generation reached runtime: commands=%q, want %q", lines, want)
			}
		})
	}
}
