package api

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"
)

// useRoomRuntimeWarningClock isolates the package-global warning limiters and
// drives their clock. Real log output is captured so the assertions count
// what an operator would actually see.
func useRoomRuntimeWarningClock(t *testing.T) (*time.Time, *bytes.Buffer) {
	t.Helper()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	oldNow := roomRuntimeWarningNow
	roomRuntimeWarningNow = func() time.Time { return now }
	roomRuntimeSyncWarnings.reset()
	roomRuntimeMonitorWarnings.reset()
	var output bytes.Buffer
	oldOutput := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&output)
	log.SetFlags(0)
	t.Cleanup(func() {
		roomRuntimeWarningNow = oldNow
		roomRuntimeSyncWarnings.reset()
		roomRuntimeMonitorWarnings.reset()
		log.SetOutput(oldOutput)
		log.SetFlags(oldFlags)
	})
	return &now, &output
}

func logLinesContaining(output *bytes.Buffer, needle string) []string {
	var lines []string
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.Contains(line, needle) {
			lines = append(lines, line)
		}
	}
	return lines
}

// A room stuck in one reconciliation error (here a persisted PID that now
// belongs to an unrelated live process) used to log two WARN lines on every
// 20s monitor pass, about 8,640 lines a day per room.
func TestRoomRuntimeMonitorRateLimitsRepeatedReconciliationWarnings(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const persistedPID = 707077
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist running room state: %v", err)
	}
	probeState := persistedRoomProcessAlive
	var probeErr error
	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		if pid != persistedPID {
			t.Fatalf("probe PID=%d, want %d", pid, persistedPID)
		}
		return probeState, probeErr
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })
	now, output := useRoomRuntimeWarningClock(t)
	pidText := fmt.Sprintf("PID %d", persistedPID)

	// Ten minutes of monitor passes, one every 20 seconds.
	for pass := 0; pass < 30; pass++ {
		syncActiveRoomRuntimeStates()
		*now = now.Add(roomRuntimeMonitorInterval)
	}
	if lines := logLinesContaining(output, pidText); len(lines) != 2 {
		t.Fatalf("30 passes over 10 minutes logged %d lines for the stuck room, want the 2 first-occurrence lines:\n%s", len(lines), output.String())
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil || room.Status != "running" || room.PID != persistedPID {
		t.Fatalf("rate limiting changed the fail-closed room state: room=%#v err=%v", room, err)
	}

	// After the quiet period the same warnings come back once, with a count.
	syncActiveRoomRuntimeStates()
	lines := logLinesContaining(output, pidText)
	if len(lines) != 4 {
		t.Fatalf("pass after 10 minutes logged %d lines in total, want 4:\n%s", len(lines), output.String())
	}
	for _, line := range lines[2:] {
		if !strings.HasPrefix(line, "[WARN] ") || !strings.Contains(line, "自上次记录以来又出现 29 次") {
			t.Fatalf("repeated warning does not report the suppressed count: %q", line)
		}
	}

	// A different error is a new warning and is never hidden behind the old one.
	*now = now.Add(roomRuntimeMonitorInterval)
	probeState, probeErr = persistedRoomProcessUnknown, errors.New("probe failed")
	syncActiveRoomRuntimeStates()
	lines = logLinesContaining(output, pidText)
	if len(lines) != 6 || !strings.Contains(lines[4], "probe failed") || !strings.Contains(lines[5], "probe failed") {
		t.Fatalf("changed reconciliation error was not logged at once:\n%s", output.String())
	}
}

func TestRoomRuntimeWarningLimiterLogsNewWarningsAndRecovery(t *testing.T) {
	now, output := useRoomRuntimeWarningClock(t)
	limiter := &roomRuntimeWarningLimiter{}

	limiter.warn(5, "房间 %d 同步失败: %s", 5, "A")
	limiter.warn(5, "房间 %d 同步失败: %s", 5, "A")
	limiter.warn(6, "房间 %d 同步失败: %s", 6, "A")
	limiter.warn(5, "房间 %d 同步失败: %s", 5, "B")
	*now = now.Add(roomRuntimeWarningRepeatInterval - time.Second)
	limiter.warn(5, "房间 %d 同步失败: %s", 5, "A")
	want := []string{"[WARN] 房间 5 同步失败: A", "[WARN] 房间 6 同步失败: A", "[WARN] 房间 5 同步失败: B"}
	if got := logLinesContaining(output, "同步失败"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("logged %q, want %q", got, want)
	}

	// Recovery is a state change: it is noted once, and the next occurrence
	// of the old warning is logged immediately.
	limiter.forgetRoom(5)
	limiter.forgetRoom(5)
	if got := logLinesContaining(output, "已恢复"); len(got) != 1 || got[0] != "[INFO] 房间 5 运行状态同步已恢复正常" {
		t.Fatalf("recovery lines = %q", got)
	}
	limiter.warn(5, "房间 %d 同步失败: %s", 5, "A")
	if got := logLinesContaining(output, "房间 5 同步失败: A"); len(got) != 2 || got[1] != "[WARN] 房间 5 同步失败: A" {
		t.Fatalf("warning after recovery was not logged as new: %q", got)
	}
	// Room 6 is unaffected by room 5's recovery.
	limiter.warn(6, "房间 %d 同步失败: %s", 6, "A")
	if got := logLinesContaining(output, "房间 6 同步失败: A"); len(got) != 1 {
		t.Fatalf("room 6 warning repeated inside its quiet period: %q", got)
	}
}
