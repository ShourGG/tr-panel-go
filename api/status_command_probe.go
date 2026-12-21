package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"sync"
	"time"
)

const (
	// statusCommandTimeout bounds one run of a status command.
	statusCommandTimeout = 5 * time.Second
	// statusCommandRetryDelay is how long output does not start a status
	// command again after it timed out. The dashboard polls /api/system/info
	// every 5s; a mount that stays hung then costs one wait per delay instead
	// of one per poll. outputNow ignores it.
	statusCommandRetryDelay = 30 * time.Second
	// statusCommandWarningRepeatInterval is how long the timeout warning of a
	// status command stays quiet after it was logged, like
	// roomRuntimeWarningRepeatInterval.
	statusCommandWarningRepeatInterval = 10 * time.Minute
)

// errStatusCommandTimedOut is returned when a status command did not answer
// within its timeout, or was not started because an earlier run timed out.
var errStatusCommandTimedOut = errors.New("status command did not answer in time")

// statusCommandProbe runs a short read-only external command (df, dotnet
// --list-runtimes) for request paths that the dashboard polls every few
// seconds, so that a command which hangs (a stale NFS/CIFS mount, a stalled
// dotnet host) cannot hold those requests:
//
//   - A caller waits at most timeout; the command is killed at that point
//     (see runStatusCommand).
//   - At most one run is outstanding. A caller that arrives while it runs
//     shares its result and waits only until its deadline. A killed process
//     that cannot be reaped (uninterruptible sleep on a dead mount) keeps that
//     run outstanding: every caller then fails at once and no second copy is
//     started until it has exited.
//   - After a run timed out, output does not start the command again for
//     retryDelay and fails at once meanwhile. That is for polls only: a check
//     that gates an action (starting a room) uses outputNow, which starts the
//     command again at once, so one slow poll cannot refuse the action. An
//     answer ends the retry delay early.
//   - The timeout warning is logged the first time and then at most once per
//     statusCommandWarningRepeatInterval with the number of repeats. The
//     first answer after a timeout is logged too.
//
// Every caller of one probe must run the same command.
type statusCommandProbe struct {
	label      string // names the command in log lines
	effect     string // what a timeout means for the panel, for the log
	timeout    time.Duration
	retryDelay time.Duration
	run        func(ctx context.Context, name string, args ...string) ([]byte, error)
	now        func() time.Time // clock for the retry delay and the warnings

	mu         sync.Mutex
	inflight   *statusCommandRun
	retryAfter time.Time
	warnedAt   time.Time
	suppressed int
}

type statusCommandRun struct {
	deadline time.Time
	done     chan struct{}
	output   []byte
	err      error
}

func newStatusCommandProbe(label, effect string, run func(context.Context, string, ...string) ([]byte, error)) *statusCommandProbe {
	return &statusCommandProbe{
		label:      label,
		effect:     effect,
		timeout:    statusCommandTimeout,
		retryDelay: statusCommandRetryDelay,
		run:        run,
		now:        time.Now,
	}
}

// output runs the command, or joins the run that is outstanding, and returns
// its output. It returns errStatusCommandTimedOut instead of waiting past the
// run's deadline, and at once during the retry delay after a timeout. For
// request paths the dashboard polls.
func (probe *statusCommandProbe) output(name string, args ...string) ([]byte, error) {
	return probe.outputAfterRetryDelay(true, name, args)
}

// outputNow is output without the retry delay: it starts the command even
// right after a run timed out. For checks that gate an action, which must not
// be refused because an earlier poll was slow. It still joins a run that is
// outstanding instead of starting a second copy, so it fails at once only
// while a run is stuck past its deadline (killed but not yet reaped).
func (probe *statusCommandProbe) outputNow(name string, args ...string) ([]byte, error) {
	return probe.outputAfterRetryDelay(false, name, args)
}

func (probe *statusCommandProbe) outputAfterRetryDelay(honorRetryDelay bool, name string, args []string) ([]byte, error) {
	probe.mu.Lock()
	run := probe.inflight
	if run == nil {
		if honorRetryDelay && probe.now().Before(probe.retryAfter) {
			probe.mu.Unlock()
			probe.warnTimeout()
			return nil, errStatusCommandTimedOut
		}
		run = probe.startLocked(name, args)
	}
	probe.mu.Unlock()

	wait := time.NewTimer(time.Until(run.deadline))
	defer wait.Stop()
	select {
	case <-run.done:
		if errors.Is(run.err, errStatusCommandTimedOut) {
			probe.warnTimeout()
		}
		return run.output, run.err
	case <-wait.C:
		probe.warnTimeout()
		return nil, errStatusCommandTimedOut
	}
}

func (probe *statusCommandProbe) startLocked(name string, args []string) *statusCommandRun {
	ctx, cancel := context.WithTimeout(context.Background(), probe.timeout)
	deadline, _ := ctx.Deadline()
	run := &statusCommandRun{deadline: deadline, done: make(chan struct{})}
	probe.inflight = run
	go func() {
		defer cancel()
		output, err := probe.run(ctx, name, args...)
		// Judged by the deadline as well as by ctx: ctx.Err() is set only
		// once the context's own timer has fired, which can be later than
		// the callers' timers for the same deadline. A run that failed at or
		// after its deadline counts as a timeout either way; its callers
		// have already given up on it.
		if err != nil && (ctx.Err() != nil || !time.Now().Before(deadline)) {
			// Killed at the deadline; its exit status says nothing about the
			// host.
			output, err = nil, errStatusCommandTimedOut
		}
		probe.finish(run, output, err)
	}()
	return run
}

func (probe *statusCommandProbe) finish(run *statusCommandRun, output []byte, err error) {
	probe.mu.Lock()
	run.output, run.err = output, err
	if probe.inflight == run {
		probe.inflight = nil
	}
	recovered := false
	if errors.Is(err, errStatusCommandTimedOut) {
		probe.retryAfter = probe.now().Add(probe.retryDelay)
	} else {
		// The command answers again (an outputNow run can end during the
		// retry delay), so polls need not wait the delay out.
		probe.retryAfter = time.Time{}
		if !probe.warnedAt.IsZero() {
			probe.warnedAt, probe.suppressed = time.Time{}, 0
			recovered = true
		}
	}
	probe.mu.Unlock()
	if recovered {
		log.Printf("[INFO] %s 已恢复响应", probe.label)
	}
	close(run.done)
}

func (probe *statusCommandProbe) warnTimeout() {
	probe.mu.Lock()
	now := probe.now()
	if !probe.warnedAt.IsZero() && now.Sub(probe.warnedAt) < statusCommandWarningRepeatInterval {
		probe.suppressed++
		probe.mu.Unlock()
		return
	}
	suppressed := probe.suppressed
	probe.warnedAt, probe.suppressed = now, 0
	message := fmt.Sprintf("%s 在 %s 内没有返回，已终止，状态轮询 %s 内不再重新执行；%s", probe.label, probe.timeout, probe.retryDelay, probe.effect)
	probe.mu.Unlock()

	if suppressed > 0 {
		log.Printf("[WARN] %s（自上次记录以来又出现 %d 次；同一警告每 %d 分钟最多记录一次）",
			message, suppressed, int(statusCommandWarningRepeatInterval/time.Minute))
		return
	}
	log.Printf("[WARN] %s", message)
}

// runStatusCommand returns the command's stdout. The command is killed when
// ctx ends; WaitDelay keeps Wait from blocking on an output pipe that
// something else still holds open after the kill.
func runStatusCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return newStatusCommand(ctx, name, args).Output()
}

// runStatusCommandCombined is runStatusCommand with stderr in the output.
func runStatusCommandCombined(ctx context.Context, name string, args ...string) ([]byte, error) {
	return newStatusCommand(ctx, name, args).CombinedOutput()
}

func newStatusCommand(ctx context.Context, name string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd
}
