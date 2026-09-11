package roomcoord

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	processLockHelperEnv       = "ROOMCOORD_PROCESS_LOCK_HELPER"
	processLockHelperNamespace = "ROOMCOORD_PROCESS_LOCK_NAMESPACE"
)

func TestIndependentCoordinatorsShareLifecycleLock(t *testing.T) {
	directory := t.TempDir()
	if err := ConfigureProcessLockDirectory(directory); err != nil {
		t.Fatalf("configure process lock directory: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureProcessLockDirectory("") })

	first := New()
	second := New()
	const roomID = 92001
	firstUnlock := first.LockLifecycle(roomID)
	secondAcquired := make(chan struct{})
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		unlock := second.LockLifecycle(roomID)
		close(secondAcquired)
		unlock()
	}()
	select {
	case <-secondAcquired:
		t.Fatal("independent coordinator acquired an exclusive lock already held by another coordinator")
	case <-time.After(75 * time.Millisecond):
	}
	firstUnlock()
	select {
	case <-secondAcquired:
	case <-time.After(2 * time.Second):
		t.Fatal("independent coordinator did not acquire after the first lock released")
	}
	<-secondDone
}

func TestIndependentCoordinatorsShareMutationReadersAndBlockWriter(t *testing.T) {
	directory := t.TempDir()
	if err := ConfigureProcessLockDirectory(directory); err != nil {
		t.Fatalf("configure process lock directory: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureProcessLockDirectory("") })

	first := New()
	second := New()
	const roomID = 92002
	firstUnlock := first.LockMutation(roomID)
	secondUnlock := second.LockMutation(roomID)
	writerAcquired := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		unlock := second.LockLifecycle(roomID)
		close(writerAcquired)
		unlock()
	}()
	select {
	case <-writerAcquired:
		t.Fatal("cross-coordinator writer bypassed shared mutation readers")
	case <-time.After(75 * time.Millisecond):
	}
	secondUnlock()
	firstUnlock()
	select {
	case <-writerAcquired:
	case <-time.After(2 * time.Second):
		t.Fatal("cross-coordinator writer did not acquire after readers released")
	}
	<-writerDone
}

// TestProcessLockHelper is launched by TestIndependentProcessSharesLock. It
// deliberately holds the lock until the parent writes one byte to stdin.
func TestProcessLockHelper(t *testing.T) {
	if os.Getenv(processLockHelperEnv) != "1" {
		return
	}
	directory := os.Getenv("ROOMCOORD_PROCESS_LOCK_DIR")
	if err := ConfigureProcessLockDirectory(directory); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var unlock func()
	if namespace := os.Getenv(processLockHelperNamespace); namespace != "" {
		var lockErr error
		unlock, lockErr = AcquireProcessNamespaceLock(namespace)
		if lockErr != nil {
			fmt.Fprintln(os.Stderr, lockErr)
			os.Exit(3)
		}
	} else {
		unlock = New().LockLifecycle(92003)
	}
	defer unlock()
	_, _ = fmt.Fprintln(os.Stdout, "locked")
	_, _ = bufio.NewReader(os.Stdin).ReadByte()
}

func TestIndependentProcessSharesLock(t *testing.T) {
	directory := t.TempDir()
	if err := ConfigureProcessLockDirectory(directory); err != nil {
		t.Fatalf("configure process lock directory: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureProcessLockDirectory("") })

	command := exec.Command(os.Args[0], "-test.run=^TestProcessLockHelper$", "-test.v=false")
	command.Env = append(os.Environ(),
		processLockHelperEnv+"=1",
		"ROOMCOORD_PROCESS_LOCK_DIR="+directory,
	)
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatalf("create helper stdout pipe: %v", err)
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatalf("create helper stdin pipe: %v", err)
	}
	if err := command.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	cleanupHelper := true
	t.Cleanup(func() {
		if cleanupHelper {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	lineCh := make(chan string, 1)
	go func() {
		line, readErr := bufio.NewReader(stdout).ReadString('\n')
		if readErr != nil {
			lineCh <- "read error: " + readErr.Error()
			return
		}
		lineCh <- strings.TrimSpace(line)
	}()
	select {
	case line := <-lineCh:
		if line != "locked" {
			t.Fatalf("helper did not acquire process lock: %s", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not report process lock acquisition")
	}

	secondAcquired := make(chan struct{})
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		unlock := New().LockLifecycle(92003)
		close(secondAcquired)
		unlock()
	}()
	select {
	case <-secondAcquired:
		t.Fatal("parent acquired a lock held by an independent process")
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := stdin.Write([]byte{'x'}); err != nil {
		t.Fatalf("release helper lock: %v", err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("helper process failed: %v", err)
	}
	cleanupHelper = false
	select {
	case <-secondAcquired:
	case <-time.After(5 * time.Second):
		t.Fatal("parent did not acquire after helper process exited")
	}
	<-secondDone
}

func TestIndependentProcessSharesNamespaceLock(t *testing.T) {
	directory := t.TempDir()
	if err := ConfigureProcessLockDirectory(directory); err != nil {
		t.Fatalf("configure process lock directory: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureProcessLockDirectory("") })

	const namespace = "room-deletion"
	command := exec.Command(os.Args[0], "-test.run=^TestProcessLockHelper$", "-test.v=false")
	command.Env = append(os.Environ(),
		processLockHelperEnv+"=1",
		processLockHelperNamespace+"="+namespace,
		"ROOMCOORD_PROCESS_LOCK_DIR="+directory,
	)
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatalf("create namespace helper stdout pipe: %v", err)
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatalf("create namespace helper stdin pipe: %v", err)
	}
	if err := command.Start(); err != nil {
		t.Fatalf("start namespace helper: %v", err)
	}
	cleanupHelper := true
	t.Cleanup(func() {
		if cleanupHelper {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "locked" {
		t.Fatalf("namespace helper did not acquire lock: line=%q err=%v", line, err)
	}

	secondAcquired := make(chan struct{})
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		unlock, lockErr := AcquireProcessNamespaceLock(namespace)
		if lockErr != nil {
			return
		}
		close(secondAcquired)
		unlock()
	}()
	select {
	case <-secondAcquired:
		t.Fatal("parent acquired a namespace lock held by an independent process")
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := stdin.Write([]byte{'x'}); err != nil {
		t.Fatalf("release namespace helper lock: %v", err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("namespace helper process failed: %v", err)
	}
	cleanupHelper = false
	select {
	case <-secondAcquired:
	case <-time.After(5 * time.Second):
		t.Fatal("parent did not acquire namespace lock after helper exited")
	}
	<-secondDone
}

func TestProcessNamespaceLockRejectsUnsafeName(t *testing.T) {
	if _, err := AcquireProcessNamespaceLock("../room-deletion"); err == nil {
		t.Fatal("unsafe process lock namespace was accepted")
	}
}

func TestProcessLockDirectoryReplacementFailsClosed(t *testing.T) {
	directory := t.TempDir()
	if err := ConfigureProcessLockDirectory(directory); err != nil {
		t.Fatalf("configure process lock directory: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureProcessLockDirectory("") })

	replaced := directory + ".held"
	if err := os.Rename(directory, replaced); err != nil {
		t.Fatalf("hold configured lock directory: %v", err)
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatalf("replace configured lock directory: %v", err)
	}

	if _, err := acquireConfiguredProcessLock(92004, true); err == nil || !strings.Contains(err.Error(), "replaced") {
		t.Fatalf("lock acquisition accepted replaced directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "room-92004.lock")); !os.IsNotExist(err) {
		t.Fatalf("replaced lock directory was modified: %v", err)
	}
	if _, err := os.Stat(filepath.Join(replaced, "room-92004.lock")); !os.IsNotExist(err) {
		t.Fatalf("original lock directory unexpectedly acquired: %v", err)
	}
}

func TestProcessLockDirectoryRemovalFailsClosedWithoutRecreation(t *testing.T) {
	directory := t.TempDir()
	if err := ConfigureProcessLockDirectory(directory); err != nil {
		t.Fatalf("configure process lock directory: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureProcessLockDirectory("") })
	if err := os.RemoveAll(directory); err != nil {
		t.Fatalf("remove configured lock directory: %v", err)
	}

	if _, err := acquireConfiguredProcessLock(92005, true); err == nil {
		t.Fatal("lock acquisition recreated a removed directory")
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatalf("removed lock directory was recreated: %v", err)
	}
}

func TestProcessLockConfigurationRejectsSymlinkDirectory(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatalf("create target directory: %v", err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if err := ConfigureProcessLockDirectory(link); err == nil {
		t.Fatal("symlink lock directory was accepted")
	}
	_ = ConfigureProcessLockDirectory("")
}
