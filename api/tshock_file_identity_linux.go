//go:build linux

package api

import (
	"fmt"
	"syscall"
)

func tshockSQLiteFileIdentity(path string) (string, bool, error) {
	var status syscall.Stat_t
	if err := syscall.Stat(path, &status); err != nil {
		return "", true, err
	}
	return fmt.Sprintf("linux:%x:%x", uint64(status.Dev), status.Ino), true, nil
}

func tshockFileLinkCount(path string) (uint64, bool, error) {
	var status syscall.Stat_t
	if err := syscall.Stat(path, &status); err != nil {
		return 0, true, err
	}
	return uint64(status.Nlink), true, nil
}
