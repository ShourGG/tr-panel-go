//go:build !windows

package utils

import (
	"errors"
	"io"
	"os"
)

func isProcessTransportClosedError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrClosed)
}
