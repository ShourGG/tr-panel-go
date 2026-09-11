package api

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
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

func TestRunModSteamCMDCommandKillsStuckProcessOnTimeout(t *testing.T) {
	useModSteamCMDHelper(t, "timeout")
	// Starting a fresh test binary costs more than a few scheduler ticks on
	// Windows; leave enough time for the helper to emit its pre-timeout lines.
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	stdoutLog := &commandLogBuffer{}
	stderrLog := &commandLogBuffer{}
	startedAt := time.Now()
	err := runModSteamCMDCommand(ctx, "unused-steamcmd", []string{"+quit"}, stdoutLog, stderrLog, nil, nil, nil)
	if !errors.Is(err, errModSteamCMDTimeout) {
		t.Fatalf("runModSteamCMDCommand error=%v, want timeout classification", err)
	}
	if elapsed := time.Since(startedAt); elapsed > 4*time.Second {
		t.Fatalf("stuck SteamCMD was not terminated promptly: %s", elapsed)
	}
	if got := stdoutLog.LastRelevant(); !strings.Contains(got, "Downloading item") {
		t.Fatalf("stdout diagnostics=%q, want pre-timeout output", got)
	}
	if got := stderrLog.LastRelevant(); !strings.Contains(got, "waiting") {
		t.Fatalf("stderr diagnostics=%q, want pre-timeout output", got)
	}
}
