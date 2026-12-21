package api

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// statusCommandTestClock drives the retry delay and the warning interval of a
// statusCommandProbe. The run deadlines stay on the real clock.
type statusCommandTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (clock *statusCommandTestClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *statusCommandTestClock) advance(d time.Duration) {
	clock.mu.Lock()
	clock.now = clock.now.Add(d)
	clock.mu.Unlock()
}

// newStatusCommandTestProbe returns a probe that uses run and a test clock.
func newStatusCommandTestProbe(timeout time.Duration, run func(context.Context, string, ...string) ([]byte, error)) (*statusCommandProbe, *statusCommandTestClock) {
	clock := &statusCommandTestClock{now: time.Unix(1_700_000_000, 0)}
	probe := newStatusCommandProbe("df", "测试", run)
	probe.timeout = timeout
	probe.now = clock.Now
	return probe, clock
}

func setStatusCommandProbeTimeout(probe *statusCommandProbe, timeout time.Duration) {
	probe.mu.Lock()
	probe.timeout = timeout
	probe.mu.Unlock()
}

// waitForStatusCommandIdle waits until no run is outstanding, i.e. the runner
// of the last run has returned and its result was recorded.
func waitForStatusCommandIdle(t *testing.T, probe *statusCommandProbe) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		probe.mu.Lock()
		idle := probe.inflight == nil
		probe.mu.Unlock()
		if idle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the status command run did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

// waitForStatusCommandCalls waits until the runner has been entered want
// times. A run's goroutine may be scheduled only after its caller gave up.
func waitForStatusCommandCalls(t *testing.T, calls *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for calls.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("the status command ran %d times, want %d", calls.Load(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

type statusCommandResult struct {
	output []byte
	err    error
}

// statusCommandOutputWithin calls probe.output and fails the test if it does
// not return within limit.
func statusCommandOutputWithin(t *testing.T, probe *statusCommandProbe, limit time.Duration) statusCommandResult {
	t.Helper()
	return statusCommandCallWithin(t, probe.output, limit)
}

// statusCommandOutputNowWithin is statusCommandOutputWithin for outputNow.
func statusCommandOutputNowWithin(t *testing.T, probe *statusCommandProbe, limit time.Duration) statusCommandResult {
	t.Helper()
	return statusCommandCallWithin(t, probe.outputNow, limit)
}

func statusCommandCallWithin(t *testing.T, call func(string, ...string) ([]byte, error), limit time.Duration) statusCommandResult {
	t.Helper()
	done := make(chan statusCommandResult, 1)
	go func() {
		output, err := call("df", "-B1", "-PT")
		done <- statusCommandResult{output: output, err: err}
	}()
	select {
	case result := <-done:
		return result
	case <-time.After(limit):
		t.Fatalf("status command did not return within %s", limit)
		return statusCommandResult{}
	}
}

func countStatusCommandWarnings(logs string) int {
	return strings.Count(logs, "[WARN] df 在 ")
}

// After a timeout a hung mount costs one wait per retry delay, not one per
// dashboard poll: until the delay has passed callers fail at once and no new
// df is started.
func TestStatusCommandProbeDoesNotRerunATimedOutCommandDuringItsRetryDelay(t *testing.T) {
	logs := captureSystemInfoLog(t)
	var calls atomic.Int32
	var answer atomic.Bool
	probe, clock := newStatusCommandTestProbe(50*time.Millisecond, func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		calls.Add(1)
		if answer.Load() {
			return []byte("df output"), nil
		}
		<-ctx.Done()
		return nil, errors.New("signal: killed")
	})

	if result := statusCommandOutputWithin(t, probe, 30*time.Second); !errors.Is(result.err, errStatusCommandTimedOut) {
		t.Fatalf("hung command error = %v, want a timeout", result.err)
	}
	waitForStatusCommandIdle(t, probe)

	// Within the retry delay a call must neither start df again nor wait:
	// with a one-minute timeout either would hold it past the limit.
	setStatusCommandProbeTimeout(probe, time.Minute)
	answer.Store(true)
	clock.advance(probe.retryDelay - time.Second)
	if result := statusCommandOutputWithin(t, probe, 30*time.Second); !errors.Is(result.err, errStatusCommandTimedOut) {
		t.Fatalf("call during the retry delay error = %v, want a timeout", result.err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("df ran %d times during the retry delay, want 1", got)
	}

	clock.advance(time.Second)
	result := statusCommandOutputWithin(t, probe, 30*time.Second)
	if result.err != nil || string(result.output) != "df output" {
		t.Fatalf("call after the retry delay = %q, %v, want the df output", result.output, result.err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("df ran %d times, want a second run after the retry delay", got)
	}
	got := logs.String()
	if countStatusCommandWarnings(got) != 1 {
		t.Fatalf("log = %q, want one timeout warning", got)
	}
	if !strings.Contains(got, "[INFO] df 已恢复响应") {
		t.Fatalf("log = %q, want the recovery noted", got)
	}
}

// A killed df that cannot be reaped (uninterruptible sleep on a dead mount)
// keeps its run outstanding. Callers must not wait for it and no second copy
// may pile up next to it.
func TestStatusCommandProbeNeverStartsASecondCopyOfAStuckCommand(t *testing.T) {
	captureSystemInfoLog(t)
	var calls atomic.Int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseRun := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseRun)
	probe, clock := newStatusCommandTestProbe(50*time.Millisecond, func(context.Context, string, ...string) ([]byte, error) {
		calls.Add(1)
		// Ignores its context, like a process the kill cannot reach.
		<-release
		return nil, errors.New("signal: killed")
	})

	if result := statusCommandOutputWithin(t, probe, 30*time.Second); !errors.Is(result.err, errStatusCommandTimedOut) {
		t.Fatalf("stuck command error = %v, want a timeout", result.err)
	}
	waitForStatusCommandCalls(t, &calls, 1)

	// Long past the retry delay, and with a timeout that would hold any new
	// run past the limit, concurrent callers still fail at once.
	setStatusCommandProbeTimeout(probe, time.Minute)
	clock.advance(time.Hour)
	const callers = 8
	results := make(chan statusCommandResult, callers)
	for range callers {
		go func() {
			output, err := probe.output("df", "-B1", "-PT")
			results <- statusCommandResult{output: output, err: err}
		}()
	}
	giveUp := time.After(30 * time.Second)
	for range callers {
		select {
		case result := <-results:
			if !errors.Is(result.err, errStatusCommandTimedOut) {
				t.Fatalf("call next to a stuck command error = %v, want a timeout", result.err)
			}
		case <-giveUp:
			t.Fatal("a call waited for the stuck command")
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("df ran %d times while the first one was stuck, want 1", got)
	}

	// Once the stuck process is finally reaped the retry delay starts.
	releaseRun()
	waitForStatusCommandIdle(t, probe)
	if result := statusCommandOutputWithin(t, probe, 30*time.Second); !errors.Is(result.err, errStatusCommandTimedOut) {
		t.Fatalf("call right after the stuck command ended error = %v, want a timeout during the retry delay", result.err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("df ran %d times during the retry delay, want 1", got)
	}
}

// One stuck mount must not write a warning line per dashboard poll.
func TestStatusCommandProbeRateLimitsTheTimeoutWarning(t *testing.T) {
	logs := captureSystemInfoLog(t)
	var answer atomic.Bool
	probe, clock := newStatusCommandTestProbe(20*time.Millisecond, func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		if answer.Load() {
			return []byte("df output"), nil
		}
		<-ctx.Done()
		return nil, errors.New("signal: killed")
	})
	probe.retryDelay = 0
	timeOut := func() {
		t.Helper()
		if result := statusCommandOutputWithin(t, probe, 30*time.Second); !errors.Is(result.err, errStatusCommandTimedOut) {
			t.Fatalf("hung command error = %v, want a timeout", result.err)
		}
		waitForStatusCommandIdle(t, probe)
	}

	for range 3 {
		timeOut()
	}
	if got := logs.String(); countStatusCommandWarnings(got) != 1 || !strings.Contains(got, "[WARN] df 在 20ms 内没有返回，已终止") {
		t.Fatalf("log after three timeouts = %q, want one warning", got)
	}

	clock.advance(statusCommandWarningRepeatInterval)
	timeOut()
	if got := logs.String(); countStatusCommandWarnings(got) != 2 || !strings.Contains(got, "又出现 2 次") {
		t.Fatalf("log after the repeat interval = %q, want a second warning counting the 2 quiet repeats", got)
	}

	// A generous timeout, so a slow machine cannot turn the answer into a
	// timeout.
	setStatusCommandProbeTimeout(probe, time.Minute)
	answer.Store(true)
	if result := statusCommandOutputWithin(t, probe, 30*time.Second); result.err != nil {
		t.Fatalf("answering command error = %v", result.err)
	}
	waitForStatusCommandIdle(t, probe)
	if got := logs.String(); strings.Count(got, "[INFO] df 已恢复响应") != 1 {
		t.Fatalf("log after recovery = %q, want one recovery line", got)
	}

	// A new hang after the recovery is reported at once.
	setStatusCommandProbeTimeout(probe, 20*time.Millisecond)
	answer.Store(false)
	timeOut()
	if got := logs.String(); countStatusCommandWarnings(got) != 3 {
		t.Fatalf("log after a new hang = %q, want it reported at once", got)
	}
}

// A command that answers, even with an error, is not a timeout.
func TestStatusCommandProbeReturnsTheCommandResult(t *testing.T) {
	logs := captureSystemInfoLog(t)
	failure := errors.New("exit status 1")
	probe, _ := newStatusCommandTestProbe(time.Minute, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("partial"), failure
	})
	result := statusCommandOutputWithin(t, probe, 30*time.Second)
	if !errors.Is(result.err, failure) || errors.Is(result.err, errStatusCommandTimedOut) || string(result.output) != "partial" {
		t.Fatalf("result = %q, %v, want the command's own output and error", result.output, result.err)
	}
	waitForStatusCommandIdle(t, probe)
	if result := statusCommandOutputWithin(t, probe, 30*time.Second); !errors.Is(result.err, failure) {
		t.Fatalf("second call error = %v, want the command to run again without a retry delay", result.err)
	}
	if strings.Contains(logs.String(), "[WARN]") {
		t.Fatalf("log = %q, want no warning for a command that answered", logs.String())
	}
}

// A check that gates an action (starting a room) must not be refused because
// an earlier poll timed out: outputNow runs the command again during the
// retry delay. It fails at once only while a run is still stuck, and its
// answer ends the retry delay for the polls too.
func TestStatusCommandProbeOutputNowIgnoresTheRetryDelayButNotAStuckRun(t *testing.T) {
	logs := captureSystemInfoLog(t)
	var calls atomic.Int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseRun := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseRun)
	probe, _ := newStatusCommandTestProbe(50*time.Millisecond, func(context.Context, string, ...string) ([]byte, error) {
		if calls.Add(1) == 1 {
			// Ignores its context, like a process the kill cannot reach.
			<-release
			return nil, errors.New("signal: killed")
		}
		return []byte("df output"), nil
	})

	if result := statusCommandOutputWithin(t, probe, 30*time.Second); !errors.Is(result.err, errStatusCommandTimedOut) {
		t.Fatalf("hung command error = %v, want a timeout", result.err)
	}
	waitForStatusCommandCalls(t, &calls, 1)

	// While that run is stuck, outputNow fails at once instead of waiting
	// or starting a second copy: with a one-minute timeout either would hold
	// it past the limit.
	setStatusCommandProbeTimeout(probe, time.Minute)
	if result := statusCommandOutputNowWithin(t, probe, 30*time.Second); !errors.Is(result.err, errStatusCommandTimedOut) {
		t.Fatalf("outputNow next to a stuck command error = %v, want a timeout", result.err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("df ran %d times while the first one was stuck, want 1", got)
	}

	// Once it has been reaped the polls still wait out the retry delay ...
	releaseRun()
	waitForStatusCommandIdle(t, probe)
	if result := statusCommandOutputWithin(t, probe, 30*time.Second); !errors.Is(result.err, errStatusCommandTimedOut) {
		t.Fatalf("poll during the retry delay error = %v, want a timeout", result.err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("df ran %d times for a poll during the retry delay, want 1", got)
	}

	// ... but outputNow runs the command again.
	if result := statusCommandOutputNowWithin(t, probe, 30*time.Second); result.err != nil || string(result.output) != "df output" {
		t.Fatalf("outputNow during the retry delay = %q, %v, want the df output", result.output, result.err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("df ran %d times, want outputNow to run it again", got)
	}
	waitForStatusCommandIdle(t, probe)

	// Its answer ended the retry delay: the next poll runs the command.
	if result := statusCommandOutputWithin(t, probe, 30*time.Second); result.err != nil || string(result.output) != "df output" {
		t.Fatalf("poll after the answer = %q, %v, want the df output", result.output, result.err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("df ran %d times, want the poll after the answer to run it", got)
	}
	if got := logs.String(); !strings.Contains(got, "[INFO] df 已恢复响应") {
		t.Fatalf("log = %q, want the recovery noted", got)
	}
}
