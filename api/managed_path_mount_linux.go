//go:build linux

package api

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

func managedPathIsMountPoint(path string) (bool, error) {
	clean := filepath.Clean(path)
	parent := filepath.Dir(clean)
	if parent == clean {
		return false, nil
	}
	const flags = unix.AT_SYMLINK_NOFOLLOW | unix.AT_NO_AUTOMOUNT
	var current, parentStatus unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, clean, flags, unix.STATX_MNT_ID, &current); err != nil {
		return false, err
	}
	if err := unix.Statx(unix.AT_FDCWD, parent, flags, unix.STATX_MNT_ID, &parentStatus); err != nil {
		return false, err
	}
	return current.Mnt_id != parentStatus.Mnt_id, nil
}
