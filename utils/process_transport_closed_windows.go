//go:build windows

package utils

import (
	"errors"
	"io"
	"os"
	"syscall"
)

func isProcessTransportClosedError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrClosed) {
		return true
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	// ERROR_BROKEN_PIPE, ERROR_NO_DATA, ERROR_PIPE_NOT_CONNECTED and
	// ERROR_INVALID_HANDLE are the Windows outcomes used when a process stdin
	// handle has been closed or detached before a zero-byte write.
	switch uint32(errno) {
	case 109, 232, 233, 6:
		return true
	default:
		return false
	}
}
