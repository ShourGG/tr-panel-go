package roomcoord

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// The in-process coordinator is deliberately supplemented with an advisory
// file lock. A panel can be started twice against the same DATA_DIR; the Go
// mutex then exists twice and cannot protect the shared room/process state.
// The lock file is per room so unrelated rooms retain parallelism.
var processLockConfig struct {
	mu            sync.RWMutex
	directory     string
	directoryInfo os.FileInfo
}

// ConfigureProcessLockDirectory binds room lifecycle/mutation locks to the
// directory shared by panel instances. Passing an empty directory disables the
// OS lock and is intended only for isolated in-memory/unit-test use.
func ConfigureProcessLockDirectory(directory string) error {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		processLockConfig.mu.Lock()
		processLockConfig.directory = ""
		processLockConfig.directoryInfo = nil
		processLockConfig.mu.Unlock()
		return nil
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return fmt.Errorf("resolve room process lock directory: %w", err)
	}
	absolute = filepath.Clean(absolute)
	if err := os.MkdirAll(absolute, 0700); err != nil {
		return fmt.Errorf("create room process lock directory: %w", err)
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return fmt.Errorf("stat room process lock directory: %w", err)
	}
	if !processLockDirectoryTrusted(info) {
		return fmt.Errorf("room process lock path is not a directory: %s", absolute)
	}
	freezeProcessLockDirectoryInfo(info)
	processLockConfig.mu.Lock()
	processLockConfig.directory = absolute
	processLockConfig.directoryInfo = info
	processLockConfig.mu.Unlock()
	return nil
}

func configuredProcessLockDirectory() (string, os.FileInfo) {
	processLockConfig.mu.RLock()
	directory := processLockConfig.directory
	info := processLockConfig.directoryInfo
	processLockConfig.mu.RUnlock()
	return directory, info
}

func acquireConfiguredProcessLock(roomID int, exclusive bool) (func(), error) {
	if roomID < 0 {
		return nil, fmt.Errorf("room process lock ID cannot be negative: %d", roomID)
	}
	return acquireConfiguredProcessFileLock("room-"+strconv.Itoa(roomID)+".lock", exclusive)
}

// AcquireProcessNamespaceLock serializes a filesystem-backed state machine
// whose mutations span more than one room. It uses the same configured and
// identity-checked directory as room lifecycle locks, so two panel processes
// cannot silently enter different lock namespaces.
func AcquireProcessNamespaceLock(namespace string) (func(), error) {
	if err := validateProcessLockNamespace(namespace); err != nil {
		return nil, err
	}
	return acquireConfiguredProcessFileLock("namespace-"+namespace+".lock", true)
}

func validateProcessLockNamespace(namespace string) error {
	if namespace == "" || len(namespace) > 64 {
		return fmt.Errorf("process lock namespace length must be between 1 and 64 bytes")
	}
	for _, character := range []byte(namespace) {
		if character >= 'a' && character <= 'z' ||
			character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' ||
			character == '-' || character == '_' {
			continue
		}
		return fmt.Errorf("process lock namespace contains an invalid character: %q", character)
	}
	return nil
}

func acquireConfiguredProcessFileLock(filename string, exclusive bool) (func(), error) {
	directory, expectedInfo := configuredProcessLockDirectory()
	if directory == "" {
		return func() {}, nil
	}
	// The configured directory is part of the lock namespace. Recreating it
	// after deletion would let two panel instances acquire different locks for
	// the same room, so a missing or replaced directory must fail closed.
	if err := validateConfiguredProcessLockDirectory(directory, expectedInfo); err != nil {
		return nil, err
	}
	path := filepath.Join(directory, filename)
	// Recheck immediately before opening the lock file. A replacement between
	// the first validation and OpenFile is rejected instead of silently entering
	// a new lock namespace.
	if err := validateConfiguredProcessLockDirectory(directory, expectedInfo); err != nil {
		return nil, err
	}
	unlock, err := acquirePlatformProcessFileLock(path, exclusive)
	if err != nil {
		return nil, err
	}
	// Lock acquisition may block. Revalidate after it returns so a directory
	// replacement while waiting cannot make this process proceed on an orphaned
	// lock file while another panel enters a newly-created namespace.
	if err := validateConfiguredProcessLockDirectory(directory, expectedInfo); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func validateConfiguredProcessLockDirectory(directory string, expected os.FileInfo) error {
	if expected == nil {
		return fmt.Errorf("room process lock directory identity is not configured")
	}
	current, err := os.Lstat(directory)
	if err != nil {
		return fmt.Errorf("stat room process lock directory before acquire: %w", err)
	}
	if !processLockDirectoryTrusted(current) {
		return fmt.Errorf("room process lock path is not a trusted directory: %s", directory)
	}
	freezeProcessLockDirectoryInfo(current)
	if !os.SameFile(expected, current) {
		return fmt.Errorf("room process lock directory was replaced: %s", directory)
	}
	return nil
}
