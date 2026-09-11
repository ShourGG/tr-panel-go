//go:build !windows

package api

import (
	"errors"
	"strings"
	"syscall"
	"testing"
)

func TestProbePersistedRoomProcessUnixInjectedContract(t *testing.T) {
	permissionError := syscall.EPERM
	unexpectedError := syscall.EINVAL
	tests := []struct {
		name       string
		probeErr   error
		want       persistedRoomProcessState
		wantErr    error
		wantDetail string
	}{
		{name: "signal zero succeeds", want: persistedRoomProcessAlive},
		{name: "process missing", probeErr: syscall.ESRCH, want: persistedRoomProcessDead},
		{name: "permission denied", probeErr: permissionError, want: persistedRoomProcessUnknown, wantErr: permissionError, wantDetail: "signal-zero persisted process 1234"},
		{name: "unexpected kernel error", probeErr: unexpectedError, want: persistedRoomProcessUnknown, wantErr: unexpectedError, wantDetail: "signal-zero persisted process 1234"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called := false
			state, err := probePersistedRoomProcessUnix(1234, func(pid int) error {
				called = true
				if pid != 1234 {
					t.Fatalf("signal-zero PID=%d, want 1234", pid)
				}
				return test.probeErr
			})
			if !called {
				t.Fatal("signal-zero probe was not called")
			}
			if state != test.want {
				t.Fatalf("state=%s, want %s (error=%v)", state, test.want, err)
			}
			if test.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("error=%v does not preserve %v", err, test.wantErr)
			}
			if test.wantDetail != "" && !strings.Contains(err.Error(), test.wantDetail) {
				t.Fatalf("error=%q does not include detail %q", err, test.wantDetail)
			}
		})
	}
}

func TestProbePersistedRoomProcessUnixInvalidStoredPIDDoesNotSignal(t *testing.T) {
	called := false
	state, err := probePersistedRoomProcessUnix(-1, func(int) error {
		called = true
		return nil
	})
	if err != nil || state != persistedRoomProcessNone {
		t.Fatalf("negative PID state=%s error=%v, want none without error", state, err)
	}
	if called {
		t.Fatal("negative PID reached kill(pid, 0)")
	}
}
