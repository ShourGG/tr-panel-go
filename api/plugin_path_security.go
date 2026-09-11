package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"terraria-panel/config"
	"unicode"
)

const (
	maxPluginFileSize = 10 * 1024 * 1024
	maxPluginNameSize = 255
	// The raw multipart preflight is bounded so malformed uploads cannot force
	// an unbounded body allocation merely to inspect Content-Disposition.
	maxPluginMultipartBodySize = maxPluginFileSize + (1 << 20)
)

type pluginPathKind uint8

const (
	pluginPathFile pluginPathKind = iota
	pluginPathDirectory
)

// validatePluginFileName is deliberately stricter than filepath.Base. A name
// that is harmless on Unix can be an ADS or a DOS device alias on Windows.
func validatePluginFileName(raw string) (string, error) {
	if raw == "" || raw != strings.TrimSpace(raw) || len(raw) > maxPluginNameSize {
		return "", fmt.Errorf("invalid plugin filename")
	}
	if raw == "." || raw == ".." || filepath.Base(raw) != raw ||
		strings.ContainsAny(raw, `/\\<>:"|?*`) || strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("invalid plugin filename")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("invalid plugin filename")
		}
	}
	if strings.HasSuffix(raw, ".") || strings.HasSuffix(raw, " ") {
		return "", fmt.Errorf("invalid plugin filename")
	}
	ext := filepath.Ext(raw)
	if !strings.EqualFold(ext, ".dll") {
		return "", fmt.Errorf("invalid plugin filename")
	}
	stem := strings.TrimSuffix(raw, ext)
	if stem == "" || stem == "." {
		return "", fmt.Errorf("invalid plugin filename")
	}
	device := strings.ToUpper(strings.TrimRight(stem, ". "))
	switch device {
	case "CON", "PRN", "AUX", "NUL", "CLOCK$":
		return "", fmt.Errorf("invalid plugin filename")
	}
	if len(device) == 4 && (strings.HasPrefix(device, "COM") || strings.HasPrefix(device, "LPT")) {
		last := device[3]
		if last >= '1' && last <= '9' {
			return "", fmt.Errorf("invalid plugin filename")
		}
	}
	return raw, nil
}

// validateRawPluginMultipartFilename checks the filename parameter before the
// standard multipart parser applies filepath.Base. That parser behavior is
// useful for ordinary form handling, but it would erase a path traversal or
// Windows ADS spelling before the plugin policy gets a chance to reject it.
// The request body is restored so callers can still use c.FormFile afterward.
func validateRawPluginMultipartFilename(request *http.Request) error {
	if request == nil || request.Body == nil || request.MultipartForm != nil {
		return nil
	}
	mediaType, params, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") {
		return nil
	}
	boundary := params["boundary"]
	if boundary == "" {
		return fmt.Errorf("multipart boundary is missing")
	}

	body, readErr := io.ReadAll(io.LimitReader(request.Body, maxPluginMultipartBodySize+1))
	_ = request.Body.Close()
	request.Body = io.NopCloser(bytes.NewReader(body))
	if readErr != nil {
		return fmt.Errorf("read multipart upload: %w", readErr)
	}
	if len(body) > maxPluginMultipartBodySize {
		return fmt.Errorf("plugin upload body exceeds size limit")
	}

	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return fmt.Errorf("parse multipart upload: %w", nextErr)
		}
		fieldName := part.FormName()
		if fieldName != "file" && fieldName != "plugin" {
			continue
		}
		_, disposition, parseErr := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if parseErr != nil {
			return fmt.Errorf("parse plugin upload filename: %w", parseErr)
		}
		rawName, hasFilename := disposition["filename"]
		if !hasFilename {
			rawName, hasFilename = disposition["filename*"]
		}
		if !hasFilename || rawName == "" {
			continue
		}
		if _, nameErr := validatePluginFileName(rawName); nameErr != nil {
			return fmt.Errorf("plugin filename is invalid: %w", nameErr)
		}
	}
	return nil
}

func pluginPathEquivalent(left, right string) bool {
	leftAbs, leftErr := filepath.Abs(filepath.Clean(left))
	rightAbs, rightErr := filepath.Abs(filepath.Clean(right))
	if leftErr != nil || rightErr != nil {
		return filepath.Clean(left) == filepath.Clean(right)
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(leftAbs, rightAbs)
	}
	return leftAbs == rightAbs
}

func pluginPathWithin(root, target string) bool {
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

// pluginValidationRoot anchors paths below the panel data directory at that
// directory so nested mount boundaries remain visible. A plugin root outside
// the panel data directory is allowed to be a dedicated mounted filesystem.
func pluginValidationRoot(root string) string {
	if config.DataDir != "" && pluginPathWithin(config.DataDir, root) {
		return config.DataDir
	}
	return root
}

// validatePluginPathComponents checks every existing component rather than
// only the final path. EvalSymlinks also catches Windows junctions/mount-point
// reparse aliases that Lstat may report as an ordinary directory.
func validatePluginPathComponents(path string) error {
	absPath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return fmt.Errorf("resolve plugin path: %w", err)
	}
	current := absPath
	missingBelow := false
	for {
		info, statErr := os.Lstat(current)
		switch {
		case statErr == nil:
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("plugin path contains symlink: %s", current)
			}
			if missingBelow && !info.IsDir() {
				return fmt.Errorf("plugin path parent is not a directory: %s", current)
			}
			resolved, evalErr := filepath.EvalSymlinks(current)
			if evalErr != nil {
				return fmt.Errorf("resolve plugin path component %s: %w", current, evalErr)
			}
			if !pluginPathEquivalent(current, resolved) {
				return fmt.Errorf("plugin path contains reparse/junction alias: %s", current)
			}
		case errors.Is(statErr, os.ErrNotExist):
			missingBelow = true
		default:
			return fmt.Errorf("inspect plugin path component %s: %w", current, statErr)
		}

		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return nil
}

func validatePluginPath(root, target string, kind pluginPathKind, allowMissing bool) error {
	root = pluginValidationRoot(root)
	if !pluginPathWithin(root, target) {
		return fmt.Errorf("plugin path escapes its root")
	}
	if err := validatePluginPathComponents(root); err != nil {
		return err
	}
	if err := validatePluginPathComponents(target); err != nil {
		return err
	}
	if err := validatePluginMountBoundaries(root, target); err != nil {
		return err
	}
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		if allowMissing {
			return nil
		}
		return fmt.Errorf("plugin path does not exist: %s: %w", target, os.ErrNotExist)
	}
	if err != nil {
		return fmt.Errorf("inspect plugin path %s: %w", target, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("plugin path is a symlink: %s", target)
	}
	if kind == pluginPathDirectory {
		if !info.IsDir() {
			return fmt.Errorf("plugin path is not a directory: %s", target)
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("plugin path is not a regular file: %s", target)
	}
	return nil
}

// validatePluginMountBoundaries allows the configured plugin root to be a
// separate filesystem, but rejects a nested mount introduced below that root.
// This keeps normal dedicated-volume deployments valid while preventing a
// bind-mounted child from redirecting plugin writes outside the managed tree.
func validatePluginMountBoundaries(root, target string) error {
	rootAbs, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return fmt.Errorf("resolve plugin root: %w", err)
	}
	targetAbs, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return fmt.Errorf("resolve plugin target: %w", err)
	}
	if !pluginPathWithin(rootAbs, targetAbs) {
		return fmt.Errorf("plugin path escapes its root")
	}
	for current := targetAbs; ; current = filepath.Dir(current) {
		if _, statErr := os.Lstat(current); statErr == nil {
			if !pluginPathEquivalent(current, rootAbs) {
				mounted, mountErr := managedPathIsMountPoint(current)
				if mountErr != nil {
					return fmt.Errorf("inspect plugin mount boundary %s: %w", current, mountErr)
				}
				if mounted {
					return fmt.Errorf("plugin path contains mounted object: %s", current)
				}
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("inspect plugin path component %s: %w", current, statErr)
		}
		if pluginPathEquivalent(current, rootAbs) {
			return nil
		}
		parent := filepath.Dir(current)
		if parent == current || !pluginPathWithin(rootAbs, parent) {
			return nil
		}
	}
}

func ensurePluginDirectory(path string) error {
	if err := validatePluginPath(path, path, pluginPathDirectory, true); err != nil {
		return err
	}
	if err := os.MkdirAll(path, 0755); err != nil {
		return err
	}
	return validatePluginPath(path, path, pluginPathDirectory, false)
}

func validatePluginDirectory(path string, allowMissing bool) error {
	return validatePluginPath(path, path, pluginPathDirectory, allowMissing)
}

func validatePluginFilePath(root, path string, allowMissing bool) error {
	return validatePluginPath(root, path, pluginPathFile, allowMissing)
}

func validateRegularPluginSource(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("plugin source is not a regular file: %s", path)
	}
	return info, nil
}

func atomicWritePluginReader(target string, reader io.Reader, mode os.FileMode, maxBytes int64) (err error) {
	if reader == nil {
		return fmt.Errorf("plugin source is empty")
	}
	dir := filepath.Dir(target)
	if err := validatePluginPath(dir, dir, pluginPathDirectory, false); err != nil {
		return err
	}
	if err := validatePluginFilePath(dir, target, true); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(dir, ".panel-plugin-*")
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
		return fmt.Errorf("plugin file exceeds size limit")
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
	if err := publishPluginTempFile(temporaryPath, target); err != nil {
		return err
	}
	return nil
}

func publishPluginTempFile(temporaryPath, target string) error {
	if err := validatePluginFilePath(filepath.Dir(target), target, true); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, target); err == nil {
		return nil
	} else {
		// Windows refuses Rename over an existing file. Move a verified regular
		// destination aside, publish, and restore it if publication fails.
		info, statErr := os.Lstat(target)
		if statErr != nil {
			return fmt.Errorf("publish plugin file: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular plugin target: %s", target)
		}
		old, createErr := os.CreateTemp(filepath.Dir(target), ".panel-plugin-old-*")
		if createErr != nil {
			return fmt.Errorf("prepare plugin replacement: %w", createErr)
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
			return fmt.Errorf("stage existing plugin target: %w", renameErr)
		}
		if publishErr := os.Rename(temporaryPath, target); publishErr != nil {
			_ = os.Rename(oldPath, target)
			return fmt.Errorf("publish plugin replacement: %w", publishErr)
		}
		if removeErr := os.Remove(oldPath); removeErr != nil {
			return fmt.Errorf("remove replaced plugin target: %w", removeErr)
		}
		return nil
	}
}

func atomicCopyPluginFile(source, target string) error {
	sourceInfo, err := validateRegularPluginSource(source)
	if err != nil {
		return err
	}
	sourceFile, err := os.Open(source)
	if err != nil {
		return err
	}
	defer sourceFile.Close()
	openedInfo, err := sourceFile.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(sourceInfo, openedInfo) {
		return fmt.Errorf("plugin source changed while opening: %s", source)
	}
	return atomicWritePluginReader(target, sourceFile, sourceInfo.Mode(), 0)
}

func atomicWriteUploadedPlugin(file *multipart.FileHeader, target string) error {
	if file == nil {
		return fmt.Errorf("plugin upload is empty")
	}
	if file.Size > maxPluginFileSize {
		return fmt.Errorf("plugin file exceeds size limit")
	}
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	return atomicWritePluginReader(target, reader, 0644, maxPluginFileSize)
}

func atomicWritePluginBytes(target string, data []byte, mode os.FileMode) error {
	return atomicWritePluginReader(target, bytes.NewReader(data), mode, 0)
}

func movePluginFile(source, target string) error {
	if _, err := validateRegularPluginSource(source); err != nil {
		return err
	}
	if err := validatePluginPath(filepath.Dir(source), source, pluginPathFile, false); err != nil {
		return err
	}
	if err := validatePluginPath(filepath.Dir(target), filepath.Dir(target), pluginPathDirectory, false); err != nil {
		return err
	}
	if err := validatePluginFilePath(filepath.Dir(target), target, true); err != nil {
		return err
	}
	if err := os.Rename(source, target); err == nil {
		return nil
	}
	if err := atomicCopyPluginFile(source, target); err != nil {
		return err
	}
	return os.Remove(source)
}
