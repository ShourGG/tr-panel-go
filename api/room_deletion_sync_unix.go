//go:build !windows

package api

import (
	"errors"
	"os"
	"syscall"
)

const roomDeletionDirectorySyncMode = "file fsync and parent-directory fsync enabled"

func roomDeletionPathsEqual(left, right string) bool {
	return left == right
}

func roomDeletionSameFile(expected, current os.FileInfo) bool {
	return expected != nil && current != nil && os.SameFile(expected, current)
}

func roomDeletionSyncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	if err := directory.Sync(); err != nil {
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EBADF) {
			return nil
		}
		return err
	}
	return nil
}

func syncRoomDeletionRegularFile(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
