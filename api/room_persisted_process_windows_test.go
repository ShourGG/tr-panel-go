//go:build windows

package api

import (
	"errors"
	"strings"
	"syscall"
	"testing"
)

func TestProbePersistedRoomProcessWindowsInjectedContract(t *testing.T) {
	permissionError := syscall.ERROR_ACCESS_DENIED
	waitError := errors.New("injected wait failure")

	tests := []struct {
		name       string
		openHandle syscall.Handle
		openErr    error
		waitResult uint32
		waitErr    error
		want       persistedRoomProcessState
		wantErr    error
		wantDetail string
		wantWait   bool
	}{
		{name: "open invalid pid", openErr: windowsErrorInvalidParameter, want: persistedRoomProcessDead},
		{name: "open missing pid", openErr: syscall.ERROR_NOT_FOUND, want: persistedRoomProcessDead},
		{name: "open permission denied", openErr: permissionError, want: persistedRoomProcessUnknown, wantErr: permissionError, wantDetail: "open persisted process 1234"},
		{name: "open empty handle", want: persistedRoomProcessUnknown, wantErr: errors.New("empty handle"), wantDetail: "process 1234 returned an empty handle"},
		{name: "wait timeout", openHandle: 42, waitResult: syscall.WAIT_TIMEOUT, want: persistedRoomProcessAlive, wantWait: true},
		{name: "wait signaled", openHandle: 42, waitResult: syscall.WAIT_OBJECT_0, want: persistedRoomProcessDead, wantWait: true},
		{name: "wait failed", openHandle: 42, waitResult: syscall.WAIT_FAILED, waitErr: waitError, want: persistedRoomProcessUnknown, wantErr: waitError, wantDetail: "poll persisted process 1234", wantWait: true},
		{name: "unexpected wait status", openHandle: 42, waitResult: syscall.WAIT_ABANDONED, want: persistedRoomProcessUnknown, wantErr: errors.New("unexpected status"), wantDetail: "process 1234 returned wait status", wantWait: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			waitCalled := false
			closeCalled := false
			ops := persistedRoomWindowsProbeOps{
				open: func(desiredAccess uint32, inheritHandle bool, pid uint32) (syscall.Handle, error) {
					if desiredAccess != syscall.SYNCHRONIZE || inheritHandle || pid != 1234 {
						t.Fatalf("OpenProcess arguments access=%#x inherit=%t pid=%d", desiredAccess, inheritHandle, pid)
					}
					return test.openHandle, test.openErr
				},
				wait: func(handle syscall.Handle, milliseconds uint32) (uint32, error) {
					waitCalled = true
					if handle != test.openHandle || milliseconds != 0 {
						t.Fatalf("WaitForSingleObject arguments handle=%d timeout=%d", handle, milliseconds)
					}
					return test.waitResult, test.waitErr
				},
				close: func(handle syscall.Handle) error {
					closeCalled = true
					if handle != test.openHandle {
						t.Fatalf("CloseHandle handle=%d, want %d", handle, test.openHandle)
					}
					return nil
				},
			}

			state, err := probePersistedRoomProcessWindows(1234, ops)
			if state != test.want {
				t.Fatalf("state=%s, want %s (error=%v)", state, test.want, err)
			}
			if test.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if test.wantErr != nil && err == nil {
				t.Fatalf("expected an error")
			}
			if errors.Is(test.wantErr, permissionError) && !errors.Is(err, permissionError) {
				t.Fatalf("permission error was not preserved: %v", err)
			}
			if errors.Is(test.wantErr, waitError) && !errors.Is(err, waitError) {
				t.Fatalf("wait error was not preserved: %v", err)
			}
			if test.wantDetail != "" && !strings.Contains(err.Error(), test.wantDetail) {
				t.Fatalf("error=%q does not include detail %q", err, test.wantDetail)
			}
			if waitCalled != test.wantWait {
				t.Fatalf("wait called=%t, want %t", waitCalled, test.wantWait)
			}
			if closeCalled != (test.openHandle != 0 && test.openErr == nil) {
				t.Fatalf("close called=%t for handle=%d openErr=%v", closeCalled, test.openHandle, test.openErr)
			}
		})
	}
}

func TestProbePersistedRoomProcessWindowsInvalidStoredPIDDoesNotOpen(t *testing.T) {
	openCalled := false
	ops := persistedRoomWindowsProbeOps{
		open: func(uint32, bool, uint32) (syscall.Handle, error) {
			openCalled = true
			return 0, nil
		},
		wait:  func(syscall.Handle, uint32) (uint32, error) { return 0, nil },
		close: func(syscall.Handle) error { return nil },
	}

	state, err := probePersistedRoomProcessWindows(-1, ops)
	if err != nil || state != persistedRoomProcessNone {
		t.Fatalf("negative PID state=%s error=%v, want none without error", state, err)
	}
	if openCalled {
		t.Fatal("negative PID reached OpenProcess")
	}
}
