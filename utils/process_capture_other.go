//go:build !linux

package utils

import "os"

// newPacketPipe is Linux-only. Other builds (developer machines) always use
// legacy byte-stream capture.
func newPacketPipe() (*os.File, *os.File, error) {
	return nil, nil, errPacketCaptureUnsupported
}

func fileHasPacketMode(*os.File) bool {
	return false
}
