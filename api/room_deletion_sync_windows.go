//go:build windows

package api

import (
	"os"
	"strings"
	"syscall"
)

// Go does not expose a portable, reliable directory metadata flush on
// Windows. Journal and artifact files still use FlushFileBuffers; directory
// ordering relies on the filesystem's rename semantics and is reported
// explicitly at startup rather than being represented as a guaranteed fsync.
const roomDeletionDirectorySyncMode = "file fsync enabled; parent-directory fsync unavailable on Windows"

func roomDeletionPathsEqual(left, right string) bool {
	return strings.EqualFold(left, right)
}

func roomDeletionSameFile(expected, current os.FileInfo) bool {
	if expected == nil || current == nil {
		return false
	}
	// Some virtualized Windows filesystems can reuse a directory file index
	// immediately after a rename. Keep the immutable creation timestamp in the
	// comparison so a newly-created directory at the same path is rejected.
	expectedAttrs, expectedOK := expected.Sys().(*syscall.Win32FileAttributeData)
	currentAttrs, currentOK := current.Sys().(*syscall.Win32FileAttributeData)
	if expectedOK && currentOK && expectedAttrs.CreationTime != currentAttrs.CreationTime {
		return false
	}
	return os.SameFile(expected, current)
}

func roomDeletionSyncDirectory(string) error {
	return nil
}

func syncRoomDeletionRegularFile(path string) error {
	pathPointer, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, err := syscall.CreateFile(
		pathPointer,
		syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)
	return syscall.FlushFileBuffers(handle)
}
