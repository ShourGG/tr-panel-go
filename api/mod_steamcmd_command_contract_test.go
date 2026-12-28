package api

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const modSteamCMDHelperEnv = "TR_PANEL_MOD_STEAMCMD_HELPER"

// TestModSteamCMDHelperProcess is used only as the child process for the
// command-lifecycle contracts below. It is never part of the application path.
func TestModSteamCMDHelperProcess(t *testing.T) {
	if os.Getenv(modSteamCMDHelperEnv) != "1" {
		return
	}
	mode := os.Getenv(modSteamCMDHelperHelperModeEnv)
	switch mode {
	case "nonzero":
		_, _ = os.Stdout.WriteString("Downloading item 2619954303\n")
		_, _ = os.Stderr.WriteString("ERROR: Workshop item failed\n")
		os.Exit(23)
	case "timeout":
		_, _ = os.Stdout.WriteString("Downloading item 2619954303\n")
		_, _ = os.Stderr.WriteString("waiting for Steam Workshop\n")
		time.Sleep(10 * time.Second)
		return
	case "zero-exit-failure":
		_, _ = os.Stdout.WriteString("Downloading item 2619954303 ...\n")
		_, _ = os.Stdout.WriteString("ERROR! Download item 2619954303 failed (I/O Operation Failed).\n")
		return
	default:
		os.Exit(24)
	}
}

func TestRunModSteamCMDCommandRejectsFailureTextWithZeroExit(t *testing.T) {
	useModSteamCMDHelper(t, "zero-exit-failure")
	stdoutLog := &commandLogBuffer{}
	err := runModSteamCMDCommand(
		context.Background(),
		"unused-steamcmd",
		[]string{"+quit"},
		stdoutLog,
		&commandLogBuffer{},
		nil,
		nil,
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "I/O Operation Failed") {
		t.Fatalf("runModSteamCMDCommand error=%v, want SteamCMD failure text", err)
	}
}

const modSteamCMDHelperHelperModeEnv = "TR_PANEL_MOD_STEAMCMD_HELPER_MODE"

func useModSteamCMDHelper(t *testing.T, mode string) {
	t.Helper()
	oldFactory := modSteamCMDCommandContext
	t.Setenv(modSteamCMDHelperEnv, "1")
	t.Setenv(modSteamCMDHelperHelperModeEnv, mode)
	modSteamCMDCommandContext = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], "-test.run=TestModSteamCMDHelperProcess", "--")
	}
	t.Cleanup(func() { modSteamCMDCommandContext = oldFactory })
}

func TestRunModSteamCMDCommandCapturesNonZeroExitAndOutput(t *testing.T) {
	useModSteamCMDHelper(t, "nonzero")
	stdoutLog := &commandLogBuffer{}
	stderrLog := &commandLogBuffer{}
	var started bool
	err := runModSteamCMDCommand(
		context.Background(),
		"unused-steamcmd",
		[]string{"+quit"},
		stdoutLog,
		stderrLog,
		func() { started = true },
		nil,
		nil,
	)
	if !started {
		t.Fatal("SteamCMD command did not report started")
	}
	if err == nil || !strings.Contains(err.Error(), "exit status 23") {
		t.Fatalf("runModSteamCMDCommand error=%v, want non-zero exit", err)
	}
	if got := stdoutLog.LastRelevant(); !strings.Contains(got, "Downloading item") {
		t.Fatalf("stdout diagnostics=%q, want helper output", got)
	}
	if got := stderrLog.LastRelevant(); !strings.Contains(got, "Workshop item failed") {
		t.Fatalf("stderr diagnostics=%q, want helper output", got)
	}
}

// manualDeadlineContext expires with context.DeadlineExceeded when the test
// calls expire instead of when a wall-clock timer fires. Code under test
// cannot tell it apart from an expired context.WithTimeout.
type manualDeadlineContext struct {
	done      chan struct{}
	once      sync.Once
	mu        sync.Mutex
	err       error
	expiredAt time.Time
}

func newManualDeadlineContext() *manualDeadlineContext {
	return &manualDeadlineContext{done: make(chan struct{})}
}

func (*manualDeadlineContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *manualDeadlineContext) Done() <-chan struct{}     { return c.done }
func (*manualDeadlineContext) Value(any) any               { return nil }

func (c *manualDeadlineContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *manualDeadlineContext) expire() {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = context.DeadlineExceeded
		c.expiredAt = time.Now()
		c.mu.Unlock()
		close(c.done)
	})
}

func (c *manualDeadlineContext) sinceExpired() (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		return 0, false
	}
	return time.Since(c.expiredAt), true
}

func TestRunModSteamCMDCommandKillsStuckProcessOnTimeout(t *testing.T) {
	useModSteamCMDHelper(t, "timeout")
	helperFactory := modSteamCMDCommandContext
	var command *exec.Cmd
	modSteamCMDCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		command = helperFactory(ctx, name, args...)
		return command
	}
	// The deadline expires once the helper has printed both pre-timeout lines
	// and is sleeping. A fixed short timeout would also have to cover starting
	// a fresh test binary, which takes seconds on a loaded machine, and then
	// kills the helper before it has printed anything.
	ctx := newManualDeadlineContext()
	var sawStdout, sawStderr atomic.Bool
	expireOncePrinted := func() {
		if sawStdout.Load() && sawStderr.Load() {
			ctx.expire()
		}
	}
	onStdout := func(line string) {
		if strings.Contains(line, "Downloading item") {
			sawStdout.Store(true)
			expireOncePrinted()
		}
	}
	onStderr := func(line string) {
		if strings.Contains(line, "waiting") {
			sawStderr.Store(true)
			expireOncePrinted()
		}
	}
	stdoutLog := &commandLogBuffer{}
	stderrLog := &commandLogBuffer{}
	err := runModSteamCMDCommand(ctx, "unused-steamcmd", []string{"+quit"}, stdoutLog, stderrLog, nil, onStdout, onStderr)
	returnedAfter, expired := ctx.sinceExpired()
	if !expired {
		t.Fatalf("helper exited before printing its pre-timeout lines: error=%v", err)
	}
	if !errors.Is(err, errModSteamCMDTimeout) {
		t.Fatalf("runModSteamCMDCommand error=%v, want timeout classification", err)
	}
	// Left alone the helper sleeps for 10s and then exits 0.
	if command == nil || command.ProcessState == nil {
		t.Fatal("SteamCMD command was not started and waited for")
	}
	if command.ProcessState.Success() {
		t.Fatalf("stuck SteamCMD exited on its own instead of being killed: state=%v", command.ProcessState)
	}
	if returnedAfter > 4*time.Second {
		t.Fatalf("stuck SteamCMD was not terminated promptly: returned %s after the deadline", returnedAfter)
	}
	if got := stdoutLog.LastRelevant(); !strings.Contains(got, "Downloading item") {
		t.Fatalf("stdout diagnostics=%q, want pre-timeout output", got)
	}
	if got := stderrLog.LastRelevant(); !strings.Contains(got, "waiting") {
		t.Fatalf("stderr diagnostics=%q, want pre-timeout output", got)
	}
}
