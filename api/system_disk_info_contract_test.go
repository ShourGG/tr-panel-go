package api

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	statusCommandHelperEnv      = "TR_PANEL_STATUS_COMMAND_HELPER"
	statusCommandHelperReadyEnv = "TR_PANEL_STATUS_COMMAND_HELPER_READY"
)

// TestStatusCommandHelperProcess stands in for a df stuck on a hung mount or
// a stalled dotnet host. It is only ever run as the child of
// TestStatusCommandRunnersKillAHungCommand.
func TestStatusCommandHelperProcess(t *testing.T) {
	if os.Getenv(statusCommandHelperEnv) != "1" {
		return
	}
	if readyPath := os.Getenv(statusCommandHelperReadyEnv); readyPath != "" {
		if err := os.WriteFile(readyPath, []byte("ready\n"), 0600); err != nil {
			os.Exit(3)
		}
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

type statusCommandCall struct {
	name        string
	args        []string
	deadline    time.Time
	hasDeadline bool
	calledAt    time.Time
}

func recordStatusCommandCall(ctx context.Context, name string, args []string) statusCommandCall {
	deadline, hasDeadline := ctx.Deadline()
	return statusCommandCall{name: name, args: args, deadline: deadline, hasDeadline: hasDeadline, calledAt: time.Now()}
}

// useStatusCommandProbe installs a fresh probe with the given timeout and
// runner in *target, so no retry delay or warning state leaks between tests.
func useStatusCommandProbe(t *testing.T, target **statusCommandProbe, timeout time.Duration, run func(context.Context, string, ...string) ([]byte, error)) *statusCommandProbe {
	t.Helper()
	previous := *target
	probe := newStatusCommandProbe(previous.label, previous.effect, run)
	probe.timeout = timeout
	*target = probe
	t.Cleanup(func() { *target = previous })
	return probe
}

func useDiskInfoProbe(t *testing.T, timeout time.Duration, run func(context.Context, string, ...string) ([]byte, error)) *statusCommandProbe {
	t.Helper()
	return useStatusCommandProbe(t, &diskInfoProbe, timeout, run)
}

func captureSystemInfoLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &logs
}

func assertDiskInfoCommandCall(t *testing.T, call statusCommandCall, timeout time.Duration) {
	t.Helper()
	if call.name != "df" || !slices.Equal(call.args, []string{"-B1", "-PT"}) {
		t.Fatalf("disk info command = %q %q, want df -B1 -PT", call.name, call.args)
	}
	if !call.hasDeadline || call.deadline.Sub(call.calledAt) > timeout {
		t.Fatalf("disk info command deadline=%v (set=%v) at %v, want one within %s", call.deadline, call.hasDeadline, call.calledAt, timeout)
	}
}

// A df stuck in statfs() on a dead NFS/CIFS server used to hold
// /api/system/info forever. The request now answers without disk data once
// the bounded df run has been killed, and says why in the log.
func TestSystemInfoAnswersWithoutDisksWhenDFHangs(t *testing.T) {
	usePublicIPLookupFixture(t)
	logs := captureSystemInfoLog(t)
	const timeout = 100 * time.Millisecond
	calls := make(chan statusCommandCall, 1)
	useDiskInfoProbe(t, timeout, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls <- recordStatusCommandCall(ctx, name, args)
		// Like the real runner, return only once the context has ended and
		// the stuck command has been killed.
		<-ctx.Done()
		return nil, errors.New("signal: killed")
	})

	data := getSystemInfoWithin(t, 5*time.Second)
	if disks, ok := data["disks"].([]any); !ok || len(disks) != 0 {
		t.Fatalf("disks = %#v, want an empty list", data["disks"])
	}
	if data["disk"] != float64(0) {
		t.Fatalf("disk usage = %#v, want 0", data["disk"])
	}
	assertDiskInfoCommandCall(t, <-calls, timeout)
	if got := logs.String(); !strings.Contains(got, "[WARN] df 在 100ms 内没有返回") {
		t.Fatalf("log = %q, want the df timeout warning", got)
	}
}

func TestDiskInfoParsesDFOutputWithinTheTimeout(t *testing.T) {
	logs := captureSystemInfoLog(t)
	calls := make(chan statusCommandCall, 1)
	useDiskInfoProbe(t, statusCommandTimeout, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls <- recordStatusCommandCall(ctx, name, args)
		return []byte(strings.Join([]string{
			"Filesystem     Type         1-blocks         Used    Available Capacity Mounted on",
			"/dev/vda1      ext4     42949672960  10737418240  32212254720      25% /",
			"tmpfs          tmpfs     2147483648            0   2147483648       0% /dev/shm",
			"/dev/vda15     vfat       109422592      6291456    103131136       6% /boot/efi",
			"/dev/vdb1      xfs     107374182400  85899345920  21474836480      80% /data",
			"/dev/loop0     ext4       536870912    268435456    268435456      50% /small",
		}, "\n") + "\n"), nil
	})

	disks, rootUsage := getDiskInfo()
	assertDiskInfoCommandCall(t, <-calls, statusCommandTimeout)
	if len(disks) != 2 || disks[0]["mountpoint"] != "/" || disks[1]["mountpoint"] != "/data" {
		t.Fatalf("disks = %v, want / and /data only", disks)
	}
	if disks[1]["total"] != uint64(107374182400) || disks[1]["used"] != uint64(85899345920) || disks[1]["free"] != uint64(21474836480) {
		t.Fatalf("/data = %v, want the df byte counts", disks[1])
	}
	if rootUsage != 25 {
		t.Fatalf("root usage = %v, want 25", rootUsage)
	}
	if strings.Contains(logs.String(), "[WARN] df") {
		t.Fatalf("log = %q, want no df warning for a df that answered", logs.String())
	}
}

func TestDiskInfoCommandFailureIsNotReportedAsATimeout(t *testing.T) {
	logs := captureSystemInfoLog(t)
	useDiskInfoProbe(t, statusCommandTimeout, func(context.Context, string, ...string) ([]byte, error) {
		return nil, exec.ErrNotFound
	})
	if disks, rootUsage := getDiskInfo(); len(disks) != 0 || rootUsage != 0 {
		t.Fatalf("getDiskInfo() = %v, %v, want no disks", disks, rootUsage)
	}
	if strings.Contains(logs.String(), "[WARN] df") {
		t.Fatalf("log = %q, want no timeout warning for a missing df", logs.String())
	}
}

// The real runners must kill the command when its context ends instead of
// waiting for it to finish on its own.
func TestStatusCommandRunnersKillAHungCommand(t *testing.T) {
	for _, runner := range []struct {
		name string
		run  func(context.Context, string, ...string) ([]byte, error)
	}{
		{name: "stdout", run: runStatusCommand},
		{name: "combined", run: runStatusCommandCombined},
	} {
		t.Run(runner.name, func(t *testing.T) {
			assertStatusCommandRunnerKillsAHungCommand(t, runner.run)
		})
	}
}

func assertStatusCommandRunnerKillsAHungCommand(t *testing.T, run func(context.Context, string, ...string) ([]byte, error)) {
	t.Helper()
	readyPath := filepath.Join(t.TempDir(), "ready")
	t.Setenv(statusCommandHelperEnv, "1")
	t.Setenv(statusCommandHelperReadyEnv, readyPath)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		output []byte
		err    error
	}
	done := make(chan result, 1)
	go func() {
		output, err := run(ctx, os.Args[0], "-test.run=^TestStatusCommandHelperProcess$", "--")
		done <- result{output: output, err: err}
	}()

	// Cancel only once the helper is running, so the kill is what is tested
	// and not a context that ended before the process had started. Starting
	// a fresh test binary can take seconds on a loaded machine.
	startDeadline := time.Now().Add(2 * time.Minute)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		select {
		case early := <-done:
			t.Fatalf("helper ended before it was ready: output=%q err=%v", early.output, early.err)
		default:
		}
		if time.Now().After(startDeadline) {
			t.Fatal("helper did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	canceledAt := time.Now()
	cancel()

	// Left alone the helper sleeps for a minute and then exits 0.
	select {
	case finished := <-done:
		var exitErr *exec.ExitError
		if !errors.As(finished.err, &exitErr) || exitErr.ProcessState.Success() {
			t.Fatalf("hung command error=%v, want it killed", finished.err)
		}
		if elapsed := time.Since(canceledAt); elapsed > 30*time.Second {
			t.Fatalf("hung command returned %s after its context ended", elapsed)
		}
	case <-time.After(45 * time.Second):
		t.Fatal("hung command was not killed when its context ended")
	}
}
