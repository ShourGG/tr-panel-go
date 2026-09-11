package db

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"terraria-panel/roomcoord"
)

const dbInitHelperEnv = "TERRARIA_DB_INIT_HELPER"

// TestDBInitHelper is launched by TestInitWaitsForPeerMigrationLock. It must
// remain a test helper so the parent can hold the shared namespace lock before
// the child enters Init.
func TestDBInitHelper(t *testing.T) {
	if os.Getenv(dbInitHelperEnv) != "1" {
		return
	}
	databasePath := os.Getenv("TERRARIA_DB_INIT_PATH")
	if databasePath == "" {
		fmt.Fprintln(os.Stderr, "database init helper path is empty")
		os.Exit(2)
	}
	if err := Init(databasePath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	_, _ = fmt.Fprintln(os.Stdout, "initialized")
}

func TestInitWaitsForPeerMigrationLock(t *testing.T) {
	dataDir := t.TempDir()
	databasePath := filepath.Join(dataDir, "panel.db")
	lockDir := filepath.Join(dataDir, ".room-locks")
	if err := roomcoord.ConfigureProcessLockDirectory(lockDir); err != nil {
		t.Fatalf("configure database lock directory: %v", err)
	}
	t.Cleanup(func() { _ = roomcoord.ConfigureProcessLockDirectory("") })

	release, err := roomcoord.AcquireProcessNamespaceLock("database-init")
	if err != nil {
		t.Fatalf("acquire peer database init lock: %v", err)
	}

	command := exec.Command(os.Args[0], "-test.run=^TestDBInitHelper$", "-test.v=false")
	command.Env = append(os.Environ(),
		dbInitHelperEnv+"=1",
		"TERRARIA_DB_INIT_PATH="+databasePath,
	)
	stdout, err := command.StdoutPipe()
	if err != nil {
		release()
		t.Fatalf("create helper stdout pipe: %v", err)
	}
	if err := command.Start(); err != nil {
		release()
		t.Fatalf("start database init helper: %v", err)
	}
	cleanupHelper := true
	t.Cleanup(func() {
		if cleanupHelper {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})

	initialized := make(chan string, 1)
	go func() {
		line, readErr := bufio.NewReader(stdout).ReadString('\n')
		if readErr != nil {
			initialized <- "read error: " + readErr.Error()
			return
		}
		initialized <- strings.TrimSpace(line)
	}()
	select {
	case line := <-initialized:
		release()
		t.Fatalf("peer initialized while migration lock was held: %s", line)
	case <-time.After(200 * time.Millisecond):
	}

	release()
	select {
	case line := <-initialized:
		if line != "initialized" {
			t.Fatalf("database init helper output=%q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("database init helper did not continue after migration lock release")
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("database init helper failed: %v", err)
	}
	cleanupHelper = false
}
