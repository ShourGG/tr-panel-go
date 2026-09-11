//go:build windows

package api

import (
	"errors"
	"fmt"
	"syscall"
)

const windowsErrorInvalidParameter syscall.Errno = 87

type persistedRoomWindowsProbeOps struct {
	open  func(desiredAccess uint32, inheritHandle bool, pid uint32) (syscall.Handle, error)
	wait  func(handle syscall.Handle, milliseconds uint32) (uint32, error)
	close func(handle syscall.Handle) error
}

var persistedRoomWindowsSystemProbeOps = persistedRoomWindowsProbeOps{
	open:  syscall.OpenProcess,
	wait:  syscall.WaitForSingleObject,
	close: syscall.CloseHandle,
}

func probePersistedRoomProcessOS(pid int) (persistedRoomProcessState, error) {
	return probePersistedRoomProcessWindows(pid, persistedRoomWindowsSystemProbeOps)
}

func probePersistedRoomProcessWindows(pid int, ops persistedRoomWindowsProbeOps) (persistedRoomProcessState, error) {
	if pid <= 0 {
		return persistedRoomProcessNone, nil
	}
	if uint64(pid) > uint64(^uint32(0)) {
		return persistedRoomProcessDead, nil
	}
	if ops.open == nil || ops.wait == nil || ops.close == nil {
		return persistedRoomProcessUnknown, errors.New("incomplete Windows process probe operations")
	}

	handle, err := ops.open(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windowsErrorInvalidParameter) || errors.Is(err, syscall.ERROR_NOT_FOUND) {
			return persistedRoomProcessDead, nil
		}
		return persistedRoomProcessUnknown, fmt.Errorf("open persisted process %d: %w", pid, err)
	}
	if handle == 0 {
		return persistedRoomProcessUnknown, fmt.Errorf("open persisted process %d returned an empty handle", pid)
	}
	defer func() {
		_ = ops.close(handle)
	}()

	waitResult, err := ops.wait(handle, 0)
	if err != nil {
		return persistedRoomProcessUnknown, fmt.Errorf("poll persisted process %d: %w", pid, err)
	}
	switch waitResult {
	case syscall.WAIT_TIMEOUT:
		return persistedRoomProcessAlive, nil
	case syscall.WAIT_OBJECT_0:
		return persistedRoomProcessDead, nil
	default:
		return persistedRoomProcessUnknown, fmt.Errorf("poll persisted process %d returned wait status %#x", pid, waitResult)
	}
}
