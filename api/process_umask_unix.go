//go:build !windows

package api

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// processUmask is the file mode creation mask the panel runs with (a
// systemd UMask=, for example). It is read once at start: Linux reports it
// in /proc/self/status; elsewhere it can only be read by setting it, which
// is done before any goroutine of the panel creates files.
var processUmask = readProcessUmask()

func readProcessUmask() os.FileMode {
	if mask, ok := procStatusUmask(); ok {
		return mask
	}
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	return os.FileMode(mask) & os.ModePerm
}

func procStatusUmask() (os.FileMode, bool) {
	file, err := os.Open("/proc/self/status")
	if err != nil {
		return 0, false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		value, found := strings.CutPrefix(scanner.Text(), "Umask:")
		if !found {
			continue
		}
		mask, err := strconv.ParseUint(strings.TrimSpace(value), 8, 32)
		if err != nil {
			return 0, false
		}
		return os.FileMode(mask) & os.ModePerm, true
	}
	return 0, false
}
