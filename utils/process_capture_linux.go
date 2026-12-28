//go:build linux

package utils

import (
	"os"
	"syscall"
)

const (
	// fcntl commands that the syscall package does not name.
	linuxFcntlSetPipeSize = 1031 // F_SETPIPE_SZ
	// packetPipeSize gives a pipe 256 packet slots instead of the default
	// 16: every packet occupies one page-sized slot however short it is.
	packetPipeSize = 1 << 20
)

// newPacketPipe creates a pipe in packet mode (pipe2 with O_DIRECT, Linux
// 3.4+). Each write of at most PIPE_BUF bytes becomes one packet that is
// never merged with another, and each read returns at most one packet, so
// the reader sees the child's write boundaries. The read end is non-blocking
// and therefore registered with the runtime poller: Close releases a blocked
// Read, which the bounded drain after the child's exit relies on.
func newPacketPipe() (*os.File, *os.File, error) {
	var fds [2]int
	if err := syscall.Pipe2(fds[:], syscall.O_CLOEXEC|syscall.O_DIRECT); err != nil {
		return nil, nil, err // EINVAL before Linux 3.4: the caller falls back to legacy capture
	}
	// Best effort; an unprivileged process is capped by
	// /proc/sys/fs/pipe-max-size, and a smaller pipe only means the child
	// blocks earlier while the panel is behind.
	_, _, _ = syscall.Syscall(syscall.SYS_FCNTL, uintptr(fds[0]), linuxFcntlSetPipeSize, packetPipeSize)
	if err := syscall.SetNonblock(fds[0], true); err != nil {
		_ = syscall.Close(fds[0])
		_ = syscall.Close(fds[1])
		return nil, nil, err
	}
	return os.NewFile(uintptr(fds[0]), "|0"), os.NewFile(uintptr(fds[1]), "|1"), nil
}

// fileStatusFlags returns F_GETFL of an open file. It goes through
// SyscallConn because Fd would put a pollable file into blocking mode.
func fileStatusFlags(file *os.File) (int, bool) {
	if file == nil {
		return 0, false
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return 0, false
	}
	var flags uintptr
	var errno syscall.Errno
	if err := raw.Control(func(fd uintptr) {
		flags, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETFL, 0)
	}); err != nil || errno != 0 {
		return 0, false
	}
	return int(flags), true
}

// fileHasPacketMode reports whether a pipe end still has O_DIRECT.
func fileHasPacketMode(file *os.File) bool {
	flags, ok := fileStatusFlags(file)
	return ok && flags&syscall.O_DIRECT != 0
}
