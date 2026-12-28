package utils

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"terraria-panel/models"
)

func TestProcessLifecycleHelper(t *testing.T) {
	switch os.Getenv("GO_WANT_PROCESS_LIFECYCLE_HELPER") {
	case "exit":
		fmt.Fprintln(os.Stdout, "helper exiting")
	case "wait-for-exit":
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			if scanner.Text() == "exit" {
				return
			}
		}
	case "hold-open":
		// Deliberately never read stdin.  The parent uses a large command to
		// fill the OS pipe and prove that SendCommandContext is bounded.
		for {
			time.Sleep(time.Second)
		}
	case "spawn-stdio-holder":
		// The direct child exits immediately after starting a grandchild that
		// inherits the stdout/stderr pipe handles. This models a server wrapper
		// leaving descendants behind and lets the parent prove that its own
		// pipe readers do not wait for descendant EOF forever.
		pidFile := os.Getenv("GO_PROCESS_DESCENDANT_PID_FILE")
		child := exec.Command(os.Args[0], "-test.run=TestProcessLifecycleHelper", "--")
		child.Env = append(os.Environ(), "GO_WANT_PROCESS_LIFECYCLE_HELPER=stdio-holder")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(91)
		}
		if pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0644)
		}
	case "stdio-holder":
		// Keep the inherited output handles open without producing unbounded
		// output. The parent test kills this process after waitDone is observed.
		heartbeatFile := os.Getenv("GO_PROCESS_DESCENDANT_HEARTBEAT_FILE")
		for {
			if heartbeatFile != "" {
				_ = os.WriteFile(heartbeatFile, []byte(strconv.FormatInt(time.Now().UnixNano(), 10)), 0644)
			}
			time.Sleep(25 * time.Millisecond)
		}
	case "tmodloader-wait-for-exit":
		commandLog := os.Getenv("GO_TMOD_LIFECYCLE_COMMAND_LOG")
		marker := os.Getenv("GO_TMOD_LIFECYCLE_MARKER")
		delay := 6 * time.Second
		if rawDelay := os.Getenv("GO_TMOD_LIFECYCLE_DELAY_MS"); rawDelay != "" {
			if milliseconds, err := strconv.Atoi(rawDelay); err == nil && milliseconds >= 0 {
				delay = time.Duration(milliseconds) * time.Millisecond
			}
		}
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			command := scanner.Text()
			if commandLog != "" {
				file, err := os.OpenFile(commandLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
				if err == nil {
					_, _ = fmt.Fprintln(file, command)
					_ = file.Close()
				}
			}
			if command == "exit" {
				// This is deliberately longer than the legacy five-second
				// wait.  It models tModLoader's final world-save latency.
				time.Sleep(delay)
				if marker != "" {
					_ = os.WriteFile(marker, []byte("graceful-exit\n"), 0644)
				}
				return
			}
		}
	}
}

func TestSendCommandContextTimesOutWithoutHoldingProcessMutationLock(t *testing.T) {
	roomID := 97008
	removeProcessFixture(roomID)
	p, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "hold-open"},
		ioDiscardForProcessTest{},
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start hold-open helper: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, p)
	waitForProcessState(t, p, true)

	err, returnedAfter := expireBlockedProcessCommand(t, p, strings.Repeat("x", 4<<20))
	if !errors.Is(err, ErrProcessCommandTimeout) || !errors.Is(err, ErrProcessCommandOutcomeUnknown) {
		t.Fatalf("blocked command error=%v, want timeout+outcome-unknown", err)
	}
	if returnedAfter > blockedProcessCommandReturnBound {
		t.Fatalf("blocked command took %s to return after its deadline expired, want <= %s", returnedAfter, blockedProcessCommandReturnBound)
	}
	if !p.commandTransportClosed || !p.transport.isPoisoned() {
		t.Fatal("timed-out command left the command transport reusable")
	}
	assertProcessCommandLocksReleased(t, p)
	if !p.IsCurrent() {
		t.Fatal("timed-out command unexpectedly replaced its registered process")
	}

	// A transport that had to be closed for cancellation is poisoned.  A
	// second command must fail closed rather than racing a late write.
	secondErr := p.SendCommandContext(context.Background(), "save")
	if !errors.Is(secondErr, ErrProcessCommandTransportClosed) && !errors.Is(secondErr, ErrProcessCommandTimeout) {
		t.Fatalf("second command error=%v, want closed/timeout", secondErr)
	}
	assertProcessCommandNotDelivered(t, "second command", secondErr)
}

func TestSendCommandContextTimesOutAndPoisonsRealPTY(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creack/pty has no Windows backend; this contract runs in the Linux race gate")
	}

	const roomID = 97016
	removeProcessFixture(roomID)
	p, err := StartProcessWithPTY(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "hold-open"},
		ioDiscardForProcessTest{},
		"tshock",
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unsupported") {
			t.Skipf("PTY is unavailable on this platform: %v", err)
		}
		t.Fatalf("start PTY hold-open helper: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, p)
	waitForProcessState(t, p, true)

	err, returnedAfter := expireBlockedProcessCommand(t, p, strings.Repeat("x", 4<<20))
	if !errors.Is(err, ErrProcessCommandTimeout) || !errors.Is(err, ErrProcessCommandOutcomeUnknown) {
		t.Fatalf("blocked PTY command error=%v, want timeout+outcome-unknown", err)
	}
	if returnedAfter > blockedProcessCommandReturnBound {
		t.Fatalf("blocked PTY command took %s to return after its deadline expired, want <= %s", returnedAfter, blockedProcessCommandReturnBound)
	}
	if !p.commandTransportClosed || !p.transport.isPoisoned() {
		t.Fatal("timed-out PTY command left the command transport reusable")
	}
	assertProcessCommandLocksReleased(t, p)
	if !p.IsCurrent() {
		t.Fatal("timed-out PTY command unexpectedly replaced its registered process")
	}

	// Closing the PTY master to cancel the write also hangs up the helper's
	// controlling terminal, so the helper can die of SIGHUP and be reaped
	// before this command runs its identity checks. Either way it must fail
	// closed without writing anything: ErrProcessCommandTransportClosed while
	// the helper is still alive, ErrProcessNotRunning once the reaper has
	// observed its exit.
	secondErr := p.SendCommandContext(context.Background(), "save")
	if !errors.Is(secondErr, ErrProcessCommandTransportClosed) && !errors.Is(secondErr, ErrProcessNotRunning) {
		t.Fatalf("second PTY command error=%v, want closed transport or process not running", secondErr)
	}
	assertProcessCommandNotDelivered(t, "second PTY command", secondErr)
	if !p.commandTransportClosed || !p.transport.isPoisoned() {
		t.Fatal("rejected second PTY command left the command transport reusable")
	}
}

func TestSendCommandContextCancellationWhileProcessMutexIsHeld(t *testing.T) {
	roomID := 97009
	removeProcessFixture(roomID)
	p, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "hold-open"},
		ioDiscardForProcessTest{},
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start mutex helper: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, p)
	waitForProcessState(t, p, true)

	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- p.SendCommandContext(ctx, "save") }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrProcessCommandTimeout) {
			t.Fatalf("mutex-held command error=%v, want timeout", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("command remained blocked while process mutex was held")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("mutex-held command exceeded bounded cancellation: %s", elapsed)
	}
}

func TestProcessCommandGenerationRejectsReplacedProcess(t *testing.T) {
	roomID := 97010
	removeProcessFixture(roomID)
	oldProcess, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "hold-open"},
		ioDiscardForProcessTest{},
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start old generation helper: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, oldProcess)
	waitForProcessState(t, oldProcess, true)
	oldGeneration := oldProcess.Generation()
	if oldGeneration == 0 {
		t.Fatal("old process generation was not assigned")
	}
	if err := oldProcess.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill old generation helper: %v", err)
	}
	waitForProcessState(t, oldProcess, false)

	newProcess, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "hold-open"},
		ioDiscardForProcessTest{},
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start new generation helper: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, newProcess)
	waitForProcessState(t, newProcess, true)
	if newProcess.Generation() <= oldGeneration {
		t.Fatalf("generation did not advance: old=%d new=%d", oldGeneration, newProcess.Generation())
	}
	if err := oldProcess.SendCommandContextForGeneration(context.Background(), oldGeneration, "save"); !errors.Is(err, ErrProcessGenerationMismatch) {
		t.Fatalf("stale process command error=%v, want generation mismatch", err)
	}
	if err := newProcess.SendCommandContextForGeneration(context.Background(), oldGeneration, "save"); !errors.Is(err, ErrProcessGenerationMismatch) {
		t.Fatalf("old generation token accepted by new process: %v", err)
	}
}

func TestSeedProcessGenerationRaisesMonotonicFloor(t *testing.T) {
	const roomID = 97999
	processMu.Lock()
	oldGeneration, hadGeneration := processGenerations[roomID]
	oldProcess, hadProcess := processes[roomID]
	processGenerations[roomID] = 0
	delete(processes, roomID)
	processMu.Unlock()
	t.Cleanup(func() {
		processMu.Lock()
		if hadGeneration {
			processGenerations[roomID] = oldGeneration
		} else {
			delete(processGenerations, roomID)
		}
		if hadProcess {
			processes[roomID] = oldProcess
		} else {
			delete(processes, roomID)
		}
		processMu.Unlock()
	})

	SeedProcessGeneration(roomID, 41)
	SeedProcessGeneration(roomID, 17)
	processMu.Lock()
	got := processGenerations[roomID]
	next := nextProcessGenerationLocked(roomID)
	processMu.Unlock()
	if got != 41 || next != 42 {
		t.Fatalf("generation floor=%d next=%d, want 41/42", got, next)
	}
}

func TestProcessGenerationExhaustionFailsClosedWithoutWraparound(t *testing.T) {
	const roomID = 97998
	processMu.Lock()
	oldGeneration, hadGeneration := processGenerations[roomID]
	oldProcess, hadProcess := processes[roomID]
	processGenerations[roomID] = ^uint64(0)
	delete(processes, roomID)
	processMu.Unlock()
	t.Cleanup(func() {
		processMu.Lock()
		if hadGeneration {
			processGenerations[roomID] = oldGeneration
		} else {
			delete(processGenerations, roomID)
		}
		if hadProcess {
			processes[roomID] = oldProcess
		} else {
			delete(processes, roomID)
		}
		processMu.Unlock()
	})

	processMu.Lock()
	if got := nextProcessGenerationLocked(roomID); got != 0 {
		processMu.Unlock()
		t.Fatalf("maximum generation wrapped to %d", got)
	}
	processMu.Unlock()

	generation, unlock, err := lockProcessStart(roomID)
	if !errors.Is(err, ErrProcessGenerationExhausted) {
		t.Fatalf("generation exhaustion error=%v, want ErrProcessGenerationExhausted", err)
	}
	if generation != 0 || unlock != nil {
		t.Fatalf("generation exhaustion returned generation=%d unlock=%v", generation, unlock != nil)
	}
}

func TestProcessGenerationExhaustionAtSQLiteLimitFailsClosed(t *testing.T) {
	const roomID = 97997
	processMu.Lock()
	oldGeneration, hadGeneration := processGenerations[roomID]
	oldProcess, hadProcess := processes[roomID]
	processGenerations[roomID] = models.MaxPersistedProcessGeneration
	delete(processes, roomID)
	processMu.Unlock()
	t.Cleanup(func() {
		processMu.Lock()
		if hadGeneration {
			processGenerations[roomID] = oldGeneration
		} else {
			delete(processGenerations, roomID)
		}
		if hadProcess {
			processes[roomID] = oldProcess
		} else {
			delete(processes, roomID)
		}
		processMu.Unlock()
	})

	processMu.Lock()
	if got := nextProcessGenerationLocked(roomID); got != 0 {
		processMu.Unlock()
		t.Fatalf("SQLite-limit generation advanced to %d", got)
	}
	processMu.Unlock()

	generation, unlock, err := lockProcessStart(roomID)
	if !errors.Is(err, ErrProcessGenerationExhausted) {
		t.Fatalf("SQLite-limit exhaustion error=%v, want ErrProcessGenerationExhausted", err)
	}
	if generation != 0 || unlock != nil {
		t.Fatalf("SQLite-limit exhaustion returned generation=%d unlock=%v", generation, unlock != nil)
	}
	if _, exists := GetProcess(roomID); exists {
		t.Fatal("generation exhaustion left a process registered")
	}
}

func TestSeedProcessGenerationClampsBeyondSQLiteLimit(t *testing.T) {
	const roomID = 97996
	processMu.Lock()
	oldGeneration, hadGeneration := processGenerations[roomID]
	oldProcess, hadProcess := processes[roomID]
	processGenerations[roomID] = 0
	delete(processes, roomID)
	processMu.Unlock()
	t.Cleanup(func() {
		processMu.Lock()
		if hadGeneration {
			processGenerations[roomID] = oldGeneration
		} else {
			delete(processGenerations, roomID)
		}
		if hadProcess {
			processes[roomID] = oldProcess
		} else {
			delete(processes, roomID)
		}
		processMu.Unlock()
	})

	SeedProcessGeneration(roomID, models.MaxPersistedProcessGeneration+1)
	processMu.Lock()
	got := processGenerations[roomID]
	next := nextProcessGenerationLocked(roomID)
	processMu.Unlock()
	if got != models.MaxPersistedProcessGeneration || next != 0 {
		t.Fatalf("clamped generation floor=%d next=%d, want %d/0", got, next, models.MaxPersistedProcessGeneration)
	}
}

func TestProcessCapturesLogStartOffsetBeforeChildWrites(t *testing.T) {
	roomID := 97014
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	logPath := filepath.Join(t.TempDir(), "append-only-room.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0644)
	if err != nil {
		t.Fatalf("open append-only log: %v", err)
	}
	prefix := []byte("previous generation\n")
	if _, err := logFile.Write(prefix); err != nil {
		_ = logFile.Close()
		t.Fatalf("write previous generation prefix: %v", err)
	}

	p, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "hold-open"},
		logFile,
		"vanilla",
	)
	if err != nil {
		_ = logFile.Close()
		t.Fatalf("start append-only helper: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, p)
	waitForProcessState(t, p, true)

	offset, known := p.LogStartOffset()
	if !known {
		t.Fatal("process did not expose a file-backed log start offset")
	}
	if want := int64(len(prefix)); offset != want {
		t.Fatalf("log start offset=%d, want %d", offset, want)
	}
}

// ioDiscardForProcessTest avoids closing os.Stdout in tests while still
// giving process output readers a valid writer.
type ioDiscardForProcessTest struct{}

func (ioDiscardForProcessTest) Write(p []byte) (int, error) { return len(p), nil }

// manualDeadlineContext expires with context.DeadlineExceeded when the test
// calls expire instead of when a wall-clock timer fires. SendCommandContext
// cannot tell it apart from an expired context.WithTimeout: Done closes and
// Err reports DeadlineExceeded.
type manualDeadlineContext struct {
	done chan struct{}
	once sync.Once
	mu   sync.Mutex
	err  error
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
		c.mu.Unlock()
		close(c.done)
	})
}

// blockedProcessCommandReturnBound is how long SendCommandContext may take to
// return once the deadline of a write blocked in the transport has expired:
// the cancellation path closes the transport (bounded by
// processCommandCloseTimeout) and then waits for the writer to drain (bounded
// by processCommandCancelDrainTimeout).
const blockedProcessCommandReturnBound = processCommandCloseTimeout + processCommandCancelDrainTimeout

func processCommandWriteInFlight(p *Process) bool {
	p.transport.mu.Lock()
	defer p.transport.mu.Unlock()
	return p.transport.writeInFlight > 0
}

// expireBlockedProcessCommand sends payload to a helper that never reads its
// console and expires the command deadline only once the write is blocked in
// the transport. It returns the command error and how long the call took to
// return after the expiry.
//
// A short real context.WithTimeout cannot pin that order. On a loaded machine
// the deadline can pass while SendCommandContext is still copying the payload
// or taking its locks; the command then fails as a known zero-byte timeout
// that rightly leaves the transport usable, which is not the in-flight
// timeout these contracts verify (and lets a second command through).
//
// The manual context has no deadline of its own, so SendCommandContext only
// puts its 5s default bound on the transport, and the expiry takes the
// cancel-and-close path. A real pipe whose OS write deadline fires first is
// covered by TestProcessCommandRealPipeWriteDeadlineIsAnInFlightTimeout.
func expireBlockedProcessCommand(t *testing.T, p *Process, payload string) (error, time.Duration) {
	t.Helper()
	const attempts = 3
attempt:
	for range attempts {
		ctx := newManualDeadlineContext()
		result := make(chan error, 1)
		go func() { result <- p.SendCommandContext(ctx, payload) }()
		for !processCommandWriteInFlight(p) {
			select {
			case err := <-result:
				// ctx was never expired, so SendCommandContext's own
				// defaultProcessCommandTimeout ended the call: the test
				// process was starved for that long.
				if p.transport.isPoisoned() {
					// The bound expired after the writer had started, which is
					// the in-flight outcome the caller verifies.
					return err, 0
				}
				// The bound expired before the writer started. That failure
				// must be a zero-byte timeout that leaves the transport usable.
				if !errors.Is(err, ErrProcessCommandTimeout) {
					t.Fatalf("command returned before the write started: %v", err)
				}
				assertProcessCommandNotDelivered(t, "pre-write timeout", err)
				continue attempt
			case <-time.After(time.Millisecond):
			}
		}
		expiredAt := time.Now()
		ctx.expire()
		select {
		case err := <-result:
			return err, time.Since(expiredAt)
		case <-time.After(30 * time.Second):
			t.Fatal("blocked command did not return after its deadline expired")
		}
	}
	t.Fatalf("SendCommandContext's own %s bound expired before the write started in %d attempts", defaultProcessCommandTimeout, attempts)
	return nil, 0
}

// The lifecycle contracts above expire a blocked write through its context,
// which closes the transport. This one pins the other real-transport path:
// the OS write deadline of a real pipe fires before the context reports its
// expiry, so the write itself fails with os.ErrDeadlineExceeded. That is
// still an in-flight timeout whose outcome is unknown, and the transport must
// not be reused.
func TestProcessCommandRealPipeWriteDeadlineIsAnInFlightTimeout(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create pipe: %v", err)
	}
	t.Cleanup(func() {
		reader.Close()
		writer.Close()
	})
	if err := writer.SetWriteDeadline(time.Time{}); err != nil {
		t.Skipf("pipes have no write deadline on %s: %v", runtime.GOOS, err)
	}

	process := &Process{pid: 41, generation: 1}
	// A real context.WithTimeout. Its own expiry is far away, so the pipe
	// deadline moved to now below is what ends the write, deterministically.
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	type writeResult struct {
		n      int
		err    error
		closed bool
	}
	done := make(chan writeResult, 1)
	go func() {
		// Nothing reads the pipe, so the write blocks once its buffer is full.
		n, err, closed := process.writeProcessCommand(ctx, writer, writer.Close, []byte(strings.Repeat("x", 4<<20)))
		done <- writeResult{n: n, err: err, closed: closed}
	}()

	// writeProcessCommand puts the context deadline on the pipe before it
	// starts the write; move it to now only after that.
	startDeadline := time.Now().Add(30 * time.Second)
	for !processCommandWriteInFlight(process) {
		select {
		case result := <-done:
			t.Fatalf("command returned before its write started: %d bytes, %v", result.n, result.err)
		default:
		}
		if time.Now().After(startDeadline) {
			t.Fatal("the pipe write did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if err := writer.SetWriteDeadline(time.Now()); err != nil {
		t.Fatalf("expire the pipe write deadline: %v", err)
	}

	select {
	case result := <-done:
		if !errors.Is(result.err, os.ErrDeadlineExceeded) {
			t.Fatalf("command error=%v, want the pipe's own os.ErrDeadlineExceeded", result.err)
		}
		if !errors.Is(result.err, ErrProcessCommandTimeout) || !errors.Is(result.err, ErrProcessCommandOutcomeUnknown) {
			t.Fatalf("command error=%v, want timeout+outcome-unknown", result.err)
		}
		if ctx.Err() != nil {
			t.Fatalf("context expired too (%v), so the OS deadline was not what ended the write", ctx.Err())
		}
		if !result.closed || !process.transport.isPoisoned() {
			t.Fatal("a write that hit the pipe deadline left the transport reusable")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the blocked pipe write did not return after its OS deadline")
	}
}

// assertProcessCommandLocksReleased proves that a command which has returned
// no longer holds the process mutation lock or its command lease.
func assertProcessCommandLocksReleased(t *testing.T, p *Process) {
	t.Helper()
	if !p.mu.TryLock() {
		t.Fatal("returned command still holds the process mutation lock")
	}
	p.mu.Unlock()
	if !p.commandLease.TryLock() {
		t.Fatal("returned command still holds its command lease")
	}
	p.commandLease.Unlock()
}

// assertProcessCommandNotDelivered requires a known zero-byte failure: nothing
// reached the transport, so the outcome is not unknown.
func assertProcessCommandNotDelivered(t *testing.T, label string, err error) {
	t.Helper()
	var commandErr *ProcessCommandError
	if !errors.As(err, &commandErr) {
		t.Fatalf("%s error=%v, want *ProcessCommandError", label, err)
	}
	if commandErr.Written != 0 || errors.Is(err, ErrProcessCommandOutcomeUnknown) {
		t.Fatalf("%s error=%v (written=%d), want a zero-byte failure with a known outcome", label, err, commandErr.Written)
	}
}

func cleanupProcessForLifecycleTest(t *testing.T, roomID int, p *Process) {
	t.Helper()
	t.Cleanup(func() {
		if p != nil && p.cmd != nil && p.cmd.Process != nil && p.IsRunning() {
			_ = p.cmd.Process.Kill()
		}
		if p != nil {
			_ = p.waitForExit(2 * time.Second)
		}
		removeProcessFixture(roomID)
	})
}

func TestExitedProcessIsReapedAndClosesLogWriter(t *testing.T) {
	roomID := 97001
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	logFile, err := os.Create(filepath.Join(t.TempDir(), "room.log"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "exit"},
		logFile,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start helper: %v", err)
	}
	waitForProcessState(t, p, false)
	if _, err := logFile.Write([]byte("must fail after process-owned log close")); err == nil {
		t.Fatal("process-owned log file remained open after child exit")
	}
	if err := StopProcess(roomID); err != nil {
		t.Fatalf("stop an already reaped process: %v", err)
	}
}

func TestNonPTYReaperDoesNotWaitForDescendantPipeEOF(t *testing.T) {
	roomID := 97013
	removeProcessFixture(roomID)
	tempDir := t.TempDir()
	pidFile := filepath.Join(tempDir, "descendant.pid")
	heartbeatFile := filepath.Join(tempDir, "descendant.heartbeat")
	var descendant *os.Process
	t.Cleanup(func() {
		if descendant != nil {
			_ = descendant.Kill()
		}
		removeProcessFixture(roomID)
	})

	process, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{
			"GO_WANT_PROCESS_LIFECYCLE_HELPER":     "spawn-stdio-holder",
			"GO_PROCESS_DESCENDANT_PID_FILE":       pidFile,
			"GO_PROCESS_DESCENDANT_HEARTBEAT_FILE": heartbeatFile,
		},
		ioDiscardForProcessTest{},
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start descendant-pipe helper: %v", err)
	}

	waitForFileContent(t, pidFile, "", 2*time.Second)
	rawPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read descendant pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid descendant pid %q: %v", rawPID, err)
	}
	descendant, err = os.FindProcess(pid)
	if err != nil {
		t.Fatalf("find descendant process %d: %v", pid, err)
	}
	waitForFileContent(t, heartbeatFile, "", time.Second)
	beforeHeartbeat, err := os.ReadFile(heartbeatFile)
	if err != nil {
		t.Fatalf("read descendant heartbeat before reap: %v", err)
	}

	started := time.Now()
	if !process.waitForExit(4 * time.Second) {
		t.Fatalf("reaper did not publish waitDone while descendant %d held stdout/stderr; elapsed=%s", pid, time.Since(started))
	}
	if elapsed := time.Since(started); elapsed >= ptyOutputDrainTimeout+1500*time.Millisecond {
		t.Fatalf("reaper exceeded bounded descendant-pipe drain: %s", elapsed)
	}
	if process.IsRunning() {
		t.Fatal("direct child still reported running after waitDone")
	}
	time.Sleep(100 * time.Millisecond)
	afterHeartbeat, err := os.ReadFile(heartbeatFile)
	if err != nil {
		t.Fatalf("read descendant heartbeat after reap: %v", err)
	}
	if string(beforeHeartbeat) == string(afterHeartbeat) {
		t.Fatalf("descendant %d stopped heartbeating before the parent reaper completed", pid)
	}
}

func TestExitedPTYProcessIsReapedAndClosesLogWriter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creack/pty has no Windows backend; Linux release PTY behavior is verified in the Linux gate")
	}

	roomID := 97004
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	logPath := filepath.Join(t.TempDir(), "pty-room.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	p, err := StartProcessWithPTY(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "exit"},
		logFile,
		"tshock",
	)
	if err != nil {
		_ = logFile.Close()
		if strings.Contains(strings.ToLower(err.Error()), "unsupported") {
			t.Skipf("PTY is unavailable on this platform: %v", err)
		}
		t.Fatalf("start PTY helper: %v", err)
	}
	waitForProcessState(t, p, false)
	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read PTY log: %v", err)
	}
	if !strings.Contains(string(content), "helper exiting") {
		t.Fatalf("PTY output was not drained before close: %q", string(content))
	}
	if _, err := logFile.Write([]byte("must fail after PTY process-owned log close")); err == nil {
		t.Fatal("PTY process-owned log file remained open after child exit")
	}
	if err := StopProcess(roomID); err != nil {
		t.Fatalf("stop an already reaped PTY process: %v", err)
	}
}

func TestStopProcessUsesSingleReaper(t *testing.T) {
	roomID := 97002
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	p, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "wait-for-exit"},
		os.Stdout,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start helper: %v", err)
	}
	if !p.IsRunning() {
		t.Fatal("helper was not running before StopProcess")
	}
	if err := StopProcess(roomID); err != nil {
		t.Fatalf("stop helper: %v", err)
	}
	waitForProcessState(t, p, false)
}

func TestStopProcessAllowsTModLoaderWorldSaveBeforeKillFallback(t *testing.T) {
	roomID := 97003
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	tempDir := t.TempDir()
	commandLog := filepath.Join(tempDir, "commands.log")
	marker := filepath.Join(tempDir, "graceful-exit.marker")
	_, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{
			"GO_WANT_PROCESS_LIFECYCLE_HELPER": "tmodloader-wait-for-exit",
			"GO_TMOD_LIFECYCLE_COMMAND_LOG":    commandLog,
			"GO_TMOD_LIFECYCLE_MARKER":         marker,
		},
		os.Stdout,
		"tmodloader",
	)
	if err != nil {
		t.Fatalf("start tModLoader helper: %v", err)
	}
	started := time.Now()
	if err := StopProcess(roomID); err != nil {
		t.Fatalf("stop tModLoader helper: %v", err)
	}
	if elapsed := time.Since(started); elapsed < 5*time.Second {
		t.Fatalf("tModLoader stop returned too early (%s), likely used the legacy five-second kill timeout", elapsed)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("tModLoader helper did not reach graceful exit marker: %v", err)
	}
	commands, err := os.ReadFile(commandLog)
	if err != nil {
		t.Fatalf("read tModLoader command log: %v", err)
	}
	if got := strings.TrimSpace(string(commands)); got != "exit" {
		t.Fatalf("unexpected tModLoader shutdown commands %q; only exit should initiate the final save", got)
	}
}

func TestStopProcessAllowsTModLoaderWorldSaveThroughPTY(t *testing.T) {
	roomID := 97007
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	tempDir := t.TempDir()
	commandLog := filepath.Join(tempDir, "pty-commands.log")
	marker := filepath.Join(tempDir, "pty-graceful-exit.marker")
	p, err := StartProcessWithPTY(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{
			"GO_WANT_PROCESS_LIFECYCLE_HELPER": "tmodloader-wait-for-exit",
			"GO_TMOD_LIFECYCLE_COMMAND_LOG":    commandLog,
			"GO_TMOD_LIFECYCLE_MARKER":         marker,
			"GO_TMOD_LIFECYCLE_DELAY_MS":       "200",
		},
		os.Stdout,
		"tmodloader",
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unsupported") {
			t.Skipf("PTY is unavailable on this platform: %v", err)
		}
		t.Fatalf("start tModLoader PTY helper: %v", err)
	}
	if !p.IsRunning() {
		t.Fatal("tModLoader PTY helper exited before stop")
	}
	if err := StopProcess(roomID); err != nil {
		t.Fatalf("stop tModLoader PTY helper: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("tModLoader PTY helper did not reach graceful exit marker: %v", err)
	}
	commands, err := os.ReadFile(commandLog)
	if err != nil {
		t.Fatalf("read tModLoader PTY command log: %v", err)
	}
	if got := strings.TrimSpace(string(commands)); got != "exit" {
		t.Fatalf("unexpected tModLoader PTY shutdown commands %q; only exit is allowed", got)
	}
	waitForProcessState(t, p, false)
}

func TestStoppingTModLoaderDoesNotBlockOtherRoomProcessStarts(t *testing.T) {
	roomID := 97005
	otherRoomID := 97006
	removeProcessFixture(roomID)
	removeProcessFixture(otherRoomID)
	t.Cleanup(func() {
		if _, exists := GetProcess(roomID); exists {
			_ = StopProcess(roomID)
		}
		if _, exists := GetProcess(otherRoomID); exists {
			_ = StopProcess(otherRoomID)
		}
		removeProcessFixture(roomID)
		removeProcessFixture(otherRoomID)
	})

	tempDir := t.TempDir()
	commandLog := filepath.Join(tempDir, "commands.log")
	_, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{
			"GO_WANT_PROCESS_LIFECYCLE_HELPER": "tmodloader-wait-for-exit",
			"GO_TMOD_LIFECYCLE_COMMAND_LOG":    commandLog,
			"GO_TMOD_LIFECYCLE_DELAY_MS":       "2000",
		},
		os.Stdout,
		"tmodloader",
	)
	if err != nil {
		t.Fatalf("start slow tModLoader helper: %v", err)
	}
	stopDone := make(chan error, 1)
	go func() { stopDone <- StopProcess(roomID) }()
	waitForFileContent(t, commandLog, "exit", 2*time.Second)

	started := time.Now()
	other, err := StartProcess(
		otherRoomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "exit"},
		os.Stdout,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start unrelated room while tModLoader stops: %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("unrelated room start was blocked by tModLoader stop for %s", elapsed)
	}
	waitForProcessState(t, other, false)
	if err := <-stopDone; err != nil {
		t.Fatalf("stop slow tModLoader helper: %v", err)
	}
}

func waitForProcessState(t *testing.T, process *Process, wantRunning bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if process.IsRunning() == wantRunning {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process running=%v, want %v", process.IsRunning(), wantRunning)
}

func waitForFileContent(t *testing.T, path string, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		content, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(content), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s did not contain %q before timeout", path, want)
}

func removeProcessFixture(roomID int) {
	processMu.Lock()
	defer processMu.Unlock()
	delete(processes, roomID)
}
