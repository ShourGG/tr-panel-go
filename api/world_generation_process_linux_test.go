//go:build linux

package api

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The real launcher must keep stdin open while the server runs and Kill must
// end the whole process group (TerrariaServer is a shell wrapper).
func TestWorldGenerationExecProcessKeepsStdinOpenAndKillsProcessGroup(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not available")
	}
	dir := t.TempDir()
	output := &worldGenerationOutput{}
	process, err := startWorldGenerationExecProcess(worldGenerationLaunch{
		Command: "sh",
		Args:    []string{"-c", `sleep 60 & echo $! > child.pid; echo started; read line; echo "stdin closed"; wait`},
		Dir:     dir,
		Output:  output,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- process.Wait() }()

	deadline := time.Now().Add(10 * time.Second)
	var childPID int
	for childPID == 0 {
		if data, err := os.ReadFile(filepath.Join(dir, "child.pid")); err == nil {
			childPID, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		if time.Now().After(deadline) {
			t.Fatal("generator child did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if last, _ := output.state(); last != "started" {
		t.Fatalf("last output = %q; stdin must stay open while the server runs", last)
	}

	if err := process.Kill(); err != nil {
		t.Fatalf("kill: %v", err)
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("generator did not exit after Kill")
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		if err := syscall.Kill(childPID, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		// A killed child may briefly remain a zombie until init reaps it.
		if status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(childPID), "stat")); err == nil {
			fields := strings.Fields(string(status))
			if len(fields) > 2 && fields[2] == "Z" {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("child process %d of the generator survived Kill", childPID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
