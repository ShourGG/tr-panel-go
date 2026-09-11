package api

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const persistedRoomProcessHelperEnv = "GO_WANT_PERSISTED_ROOM_PROCESS_HELPER"

func TestPersistedRoomProcessProbeHelper(t *testing.T) {
	if os.Getenv(persistedRoomProcessHelperEnv) != "1" {
		return
	}

	readyPath := os.Getenv("GO_PERSISTED_ROOM_PROCESS_READY")
	ackPath := os.Getenv("GO_PERSISTED_ROOM_PROCESS_ACK")
	if readyPath == "" || ackPath == "" {
		os.Exit(2)
	}
	if err := os.WriteFile(readyPath, []byte("ready\n"), 0600); err != nil {
		os.Exit(3)
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch scanner.Text() {
		case "ping":
			if err := os.WriteFile(ackPath, []byte("alive after probe\n"), 0600); err != nil {
				os.Exit(4)
			}
		case "exit":
			return
		}
	}
	if err := scanner.Err(); err != nil {
		os.Exit(5)
	}
}

func TestProbePersistedRoomProcessRealChildTransitionsFromAliveToDead(t *testing.T) {
	readyPath := filepath.Join(t.TempDir(), "ready")
	ackPath := filepath.Join(filepath.Dir(readyPath), "ack")
	command := exec.Command(os.Args[0], "-test.run=^TestPersistedRoomProcessProbeHelper$")
	command.Env = append(os.Environ(),
		persistedRoomProcessHelperEnv+"=1",
		"GO_PERSISTED_ROOM_PROCESS_READY="+readyPath,
		"GO_PERSISTED_ROOM_PROCESS_ACK="+ackPath,
	)
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatalf("create helper stdin: %v", err)
	}
	if err := command.Start(); err != nil {
		t.Fatalf("start external helper: %v", err)
	}
	waited := false
	t.Cleanup(func() {
		_ = stdin.Close()
		if !waited {
			_ = command.Wait()
		}
	})

	waitForPersistedRoomProcessHelper(t, readyPath, command, 5*time.Second)
	pid := command.Process.Pid
	state, err := probePersistedRoomProcess(pid)
	if err != nil {
		t.Fatalf("probe live external child %d: %v", pid, err)
	}
	if state != persistedRoomProcessAlive {
		t.Fatalf("probe live external child %d state=%s, want %s", pid, state, persistedRoomProcessAlive)
	}
	if _, err := fmt.Fprintln(stdin, "ping"); err != nil {
		t.Fatalf("ping external child after probe: %v", err)
	}
	waitForPersistedRoomProcessHelper(t, ackPath, command, 5*time.Second)
	if ack, err := os.ReadFile(ackPath); err != nil || string(ack) != "alive after probe\n" {
		t.Fatalf("external child did not acknowledge after probe: ack=%q err=%v", string(ack), err)
	}
	state, err = probePersistedRoomProcess(pid)
	if err != nil || state != persistedRoomProcessAlive {
		t.Fatalf("second live probe state=%s error=%v, want alive; probe must not terminate child", state, err)
	}

	if _, err := fmt.Fprintln(stdin, "exit"); err != nil {
		t.Fatalf("request external helper exit: %v", err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatalf("close external helper stdin: %v", err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("wait for external helper: %v", err)
	}
	waited = true

	state, err = probePersistedRoomProcess(pid)
	if err != nil {
		t.Fatalf("probe reaped external child %d: %v", pid, err)
	}
	if state != persistedRoomProcessDead {
		t.Fatalf("probe reaped external child %d state=%s, want %s", pid, state, persistedRoomProcessDead)
	}
}

func TestProbePersistedRoomProcessMissingPIDContract(t *testing.T) {
	for _, pid := range []int{0, -1} {
		state, err := probePersistedRoomProcess(pid)
		if err != nil {
			t.Fatalf("probe missing PID %d: %v", pid, err)
		}
		if state != persistedRoomProcessNone {
			t.Fatalf("probe missing PID %d state=%s, want %s", pid, state, persistedRoomProcessNone)
		}
	}
}

func TestPersistedRoomProcessStateStringContract(t *testing.T) {
	tests := []struct {
		state persistedRoomProcessState
		want  string
	}{
		{persistedRoomProcessUnknown, "unknown"},
		{persistedRoomProcessNone, "none"},
		{persistedRoomProcessDead, "dead"},
		{persistedRoomProcessAlive, "alive"},
		{persistedRoomProcessState(255), "unknown"},
	}
	for _, test := range tests {
		if got := test.state.String(); got != test.want {
			t.Fatalf("state %d string=%q, want %q", test.state, got, test.want)
		}
	}
}

func waitForPersistedRoomProcessHelper(t *testing.T, readyPath string, command *exec.Cmd, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyPath); err == nil {
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stat helper readiness marker: %v", err)
		}
		if command.ProcessState != nil {
			t.Fatalf("external helper exited before readiness: %v", command.ProcessState)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for external helper readiness")
}
