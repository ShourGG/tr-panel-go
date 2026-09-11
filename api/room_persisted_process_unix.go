//go:build !windows

package api

import (
	"errors"
	"fmt"
	"syscall"
)

const maxUnixProcessID = int64(1<<31 - 1)

func probePersistedRoomProcessOS(pid int) (persistedRoomProcessState, error) {
	return probePersistedRoomProcessUnix(pid, func(candidate int) error {
		return syscall.Kill(candidate, 0)
	})
}

func probePersistedRoomProcessUnix(pid int, signalZero func(int) error) (persistedRoomProcessState, error) {
	if pid <= 0 {
		return persistedRoomProcessNone, nil
	}
	if uint64(pid) > uint64(maxUnixProcessID) {
		return persistedRoomProcessDead, nil
	}
	if signalZero == nil {
		return persistedRoomProcessUnknown, errors.New("missing Unix process probe operation")
	}

	err := signalZero(pid)
	switch {
	case err == nil:
		return persistedRoomProcessAlive, nil
	case errors.Is(err, syscall.ESRCH):
		return persistedRoomProcessDead, nil
	default:
		return persistedRoomProcessUnknown, fmt.Errorf("signal-zero persisted process %d: %w", pid, err)
	}
}
