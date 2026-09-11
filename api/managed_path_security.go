package api

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"terraria-panel/config"
)

var (
	errManagedPathAlias      = errors.New("managed path contains a symlink or reparse point")
	errManagedPathOutside    = errors.New("managed path escapes its root")
	errManagedPathNotRegular = errors.New("managed path is not a regular file")
)

// managedPathSameName compares paths after EvalSymlinks. Windows path names
// are case-insensitive, while Unix names are not.
func managedPathSameName(left, right string) bool {
	leftAbs, leftErr := filepath.Abs(filepath.Clean(left))
	rightAbs, rightErr := filepath.Abs(filepath.Clean(right))
	if leftErr != nil || rightErr != nil {
		leftAbs = filepath.Clean(left)
		rightAbs = filepath.Clean(right)
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(leftAbs, rightAbs)
	}
	return leftAbs == rightAbs
}

func managedPathWithin(root, target string) bool {
	rootAbs, rootErr := filepath.Abs(filepath.Clean(root))
	targetAbs, targetErr := filepath.Abs(filepath.Clean(target))
	if rootErr != nil || targetErr != nil {
		return false
	}
	relative, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return false
	}
	return true
}

// validateManagedPathComponents rejects aliases in every existing path
// component. Lexical prefix checks alone do not stop a room directory or a
// parent directory from being replaced with a symlink/junction.
func validateManagedPathComponents(root, target string) error {
	rootAbs, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return fmt.Errorf("resolve managed root: %w", err)
	}
	targetAbs, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return fmt.Errorf("resolve managed target: %w", err)
	}
	if !managedPathWithin(rootAbs, targetAbs) {
		return errManagedPathOutside
	}

	// Walk all ancestors, not only the nearest existing one. A symlink in a
	// parent that is already present is just as dangerous as a symlink at the
	// final target. Missing descendants are safe only until they are created;
	// callers re-run this check after MkdirAll.
	var existing []string
	targetExists := false
	current := targetAbs
	for {
		_, statErr := os.Lstat(current)
		switch {
		case statErr == nil:
			existing = append(existing, current)
			if managedPathSameName(current, targetAbs) {
				targetExists = true
			}
		case errors.Is(statErr, os.ErrNotExist):
			// Continue through missing components to inspect every existing
			// ancestor, including the configured root's parent.
		default:
			return fmt.Errorf("inspect managed path component %s: %w", current, statErr)
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	if len(existing) == 0 {
		return fmt.Errorf("managed path has no existing ancestor: %s", targetAbs)
	}

	// The slice currently runs target -> filesystem root, so reverse it first.
	for left, right := 0, len(existing)-1; left < right; left, right = left+1, right-1 {
		existing[left], existing[right] = existing[right], existing[left]
	}
	for _, component := range existing {
		info, statErr := os.Lstat(component)
		if statErr != nil {
			return fmt.Errorf("inspect managed path component %s: %w", component, statErr)
		}
		if managedPathIsReparsePoint(info) || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s", errManagedPathAlias, component)
		}
		if (!targetExists || !managedPathSameName(component, targetAbs)) && !info.IsDir() {
			return fmt.Errorf("managed path parent is not a directory: %s", component)
		}
		resolved, evalErr := filepath.EvalSymlinks(component)
		if evalErr != nil {
			return fmt.Errorf("resolve managed path component %s: %w", component, evalErr)
		}
		if !managedPathSameName(component, resolved) {
			return fmt.Errorf("%w: %s", errManagedPathAlias, component)
		}
		if managedPathWithin(rootAbs, component) && !managedPathSameName(rootAbs, component) {
			mounted, mountErr := managedPathIsMountPoint(component)
			if mountErr != nil {
				return fmt.Errorf("inspect managed path mount boundary %s: %w", component, mountErr)
			}
			if mounted {
				return fmt.Errorf("%w: mounted path %s", errManagedPathAlias, component)
			}
		}
	}

	return nil
}

func validateManagedPathTarget(root, target string, allowMissing bool) (os.FileInfo, error) {
	if err := validateManagedPathComponents(root, target); err != nil {
		return nil, err
	}
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		if allowMissing {
			return nil, nil
		}
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	if managedPathIsReparsePoint(info) || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %s", errManagedPathAlias, target)
	}
	return info, nil
}

func validateManagedRegularFile(root, target string, allowMissing bool) (os.FileInfo, error) {
	info, err := validateManagedPathTarget(root, target, allowMissing)
	if err != nil || info == nil {
		return info, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", errManagedPathNotRegular, target)
	}
	return info, nil
}

// lockManagedRoomRead holds the room mutation reader lock for the complete
// operation. In particular, the lock remains held while a file is streamed,
// so DELETE cannot rename/purge the room underneath an open handle.
func lockManagedRoomRead(target string) (func(), error) {
	roomID, owned, err := managedRoomMutationID(target)
	if err != nil {
		return nil, err
	}
	if !owned {
		return func() {}, nil
	}
	if roomStorage == nil {
		return nil, errors.New("房间存储未初始化")
	}
	unlock, lockErr := acquireRoomMutation(roomID)
	if lockErr != nil {
		return nil, fmt.Errorf("获取房间 %d mutation lock 失败: %w", roomID, lockErr)
	}
	room, roomErr := roomStorage.GetByID(roomID)
	if roomErr != nil {
		unlock()
		return nil, roomErr
	}
	if room == nil {
		unlock()
		return nil, fmt.Errorf("%w: %d", errRoomMutationNotFound, roomID)
	}
	return unlock, nil
}

// writeManagedFileAtomic writes a completed file beside its destination and
// publishes it with rename. On Windows, where rename refuses an existing
// destination, the old regular file is staged aside and restored on failure.
// The destination is never opened for writing through a symlink.
func writeManagedFileAtomic(target string, reader io.Reader, mode os.FileMode, maxBytes int64) (err error) {
	if reader == nil {
		return errors.New("file content is empty")
	}
	dir := filepath.Dir(target)
	if err := validateManagedPathComponents(config.DataDir, dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if err := validateManagedPathComponents(config.DataDir, dir); err != nil {
		return err
	}
	if _, err := validateManagedPathTarget(config.DataDir, target, true); err != nil {
		return err
	}

	temporary, err := os.CreateTemp(dir, ".panel-file-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	closed := false
	defer func() {
		if !closed {
			if closeErr := temporary.Close(); closeErr != nil && err == nil {
				err = closeErr
			}
		}
		_ = os.Remove(temporaryPath)
	}()

	limited := reader
	if maxBytes > 0 {
		limited = io.LimitReader(reader, maxBytes+1)
	}
	written, err := io.Copy(temporary, limited)
	if err != nil {
		return err
	}
	if maxBytes > 0 && written > maxBytes {
		return fmt.Errorf("file exceeds size limit")
	}
	if err := temporary.Chmod(mode.Perm()); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	closed = true

	if err := os.Rename(temporaryPath, target); err == nil {
		return nil
	} else {
		// Only attempt replacement when the existing target is a regular file.
		// A symlink, junction, directory, or device is never displaced.
		info, statErr := validateManagedRegularFile(config.DataDir, target, false)
		if statErr != nil || info == nil {
			if statErr != nil {
				return fmt.Errorf("publish managed file: %w", statErr)
			}
			return fmt.Errorf("publish managed file: destination is unavailable")
		}
		old, createErr := os.CreateTemp(dir, ".panel-file-old-*")
		if createErr != nil {
			return createErr
		}
		oldPath := old.Name()
		if closeErr := old.Close(); closeErr != nil {
			_ = os.Remove(oldPath)
			return closeErr
		}
		if removeErr := os.Remove(oldPath); removeErr != nil {
			return removeErr
		}
		if renameErr := os.Rename(target, oldPath); renameErr != nil {
			return renameErr
		}
		if publishErr := os.Rename(temporaryPath, target); publishErr != nil {
			_ = os.Rename(oldPath, target)
			return publishErr
		}
		if removeErr := os.Remove(oldPath); removeErr != nil {
			return removeErr
		}
		return nil
	}
}

func saveManagedUploadedFile(file *multipart.FileHeader, target string) error {
	if file == nil {
		return errors.New("uploaded file is empty")
	}
	if file.Size > maxArchiveTotalExtractSize {
		return errors.New("uploaded file exceeds size limit")
	}
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	return writeManagedFileAtomic(target, reader, 0644, file.Size)
}
