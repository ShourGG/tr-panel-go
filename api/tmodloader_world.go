package api

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"terraria-panel/config"
)

type tModLoaderWorldPreparation struct {
	WorldPath   string
	SidecarPath string
	Source      string
	Exists      bool
	Copied      bool
}

type tModLoaderWorldCandidate struct {
	basePath string
	source   string
}

// World-set publication is serialized because the portable rename fallback
// cannot provide rename-no-replace semantics on every Windows/filesystem
// combination. The lock also makes concurrent starts of the same room observe
// either the complete published set or the already-configured world.
var tModLoaderWorldPreparationMu sync.Mutex

type tModLoaderWorldOptions struct {
	// OwnWorldOnly is set for rooms created with a new world: a missing
	// world is generated instead of being adopted from another location.
	OwnWorldOnly bool
	// CheckCopySource vets a candidate .wld before it is copied; its error
	// aborts preparation without copying anything.
	CheckCopySource func(worldPath string) error
}

// prepareTModLoaderWorld resolves the primary .wld and optional .twld sidecar.
// A .twld contains mod data only; its size is not comparable to the .wld and
// must never be used as a corruption signal.
func prepareTModLoaderWorld(roomDir string, configuredWorldFile string) (tModLoaderWorldPreparation, error) {
	return prepareTModLoaderRoomWorld(roomDir, configuredWorldFile, tModLoaderWorldOptions{})
}

func prepareTModLoaderRoomWorld(roomDir string, configuredWorldFile string, options tModLoaderWorldOptions) (tModLoaderWorldPreparation, error) {
	tModLoaderWorldPreparationMu.Lock()
	defer tModLoaderWorldPreparationMu.Unlock()

	worldsDir := filepath.Join(roomDir, "Worlds")
	if err := os.MkdirAll(worldsDir, 0755); err != nil {
		return tModLoaderWorldPreparation{}, fmt.Errorf("create tModLoader Worlds directory: %w", err)
	}

	worldBase := tModLoaderWorldBase(configuredWorldFile)
	targetBasePath := filepath.Join(worldsDir, worldBase)
	result := tModLoaderWorldPreparation{
		WorldPath:   targetBasePath + ".wld",
		SidecarPath: targetBasePath + ".twld",
		Source:      "new",
	}

	primaryExists, err := regularNonEmptyFile(result.WorldPath)
	if err != nil {
		return result, fmt.Errorf("inspect configured tModLoader world: %w", err)
	}
	if primaryExists {
		// A primary world is sufficient for loading, but an existing sidecar
		// still must be a regular file. Reject directories/broken links without
		// mutating either file; tModLoader cannot safely interpret those paths.
		if _, sidecarErr := regularFileExists(result.SidecarPath); sidecarErr != nil {
			return result, fmt.Errorf("inspect configured tModLoader sidecar: %w", sidecarErr)
		}
		result.Exists = true
		result.Source = "configured"
		return result, nil
	}

	if exists, err := regularFileExists(result.SidecarPath); err != nil {
		return result, fmt.Errorf("inspect configured tModLoader sidecar: %w", err)
	} else if exists {
		return result, orphanedTModLoaderSidecarError(result.SidecarPath, result.WorldPath)
	}
	if options.OwnWorldOnly {
		return result, nil
	}

	candidates := []tModLoaderWorldCandidate{
		{basePath: filepath.Join(roomDir, worldBase), source: "legacy-room-root"},
	}
	candidates = append(candidates, otherRoomTModLoaderWorldCandidates(roomDir, worldBase)...)
	candidates = append(candidates,
		tModLoaderWorldCandidate{basePath: filepath.Join(config.SharedWorldsDir, worldBase), source: "shared-world"},
		tModLoaderWorldCandidate{
			basePath: filepath.Join(config.DataDir, ".local", "share", "Terraria", "tModLoader", "Worlds", worldBase),
			source:   "legacy-tmodloader-save",
		},
	)
	if !strings.EqualFold(worldBase, "World") {
		candidates = append(candidates, tModLoaderWorldCandidate{
			basePath: filepath.Join(worldsDir, "World"),
			source:   "default-world",
		})
	}

	var invalidCandidateErr error
	for _, candidate := range candidates {
		if samePath(candidate.basePath, targetBasePath) {
			continue
		}

		// The existing-world list offers a world whose extension differs in
		// case (Foo.TWLD with Foo.WLD, imported before v1.5.5), so the
		// candidate files are looked up the same way.
		candidateWorld := resolveWorldFilePath(candidate.basePath + ".wld")
		candidateExists, inspectErr := regularNonEmptyFile(candidateWorld)
		if inspectErr != nil {
			if invalidCandidateErr == nil {
				invalidCandidateErr = fmt.Errorf("inspect %s tModLoader world: %w", candidate.source, inspectErr)
			}
			continue
		}
		if candidateExists {
			if options.CheckCopySource != nil {
				if checkErr := options.CheckCopySource(candidateWorld); checkErr != nil {
					return result, checkErr
				}
			}
			if copyErr := copyTModLoaderWorldSet(candidate.basePath, targetBasePath); copyErr != nil {
				return result, fmt.Errorf("copy %s tModLoader world: %w", candidate.source, copyErr)
			}
			result.Exists = true
			result.Copied = true
			result.Source = candidate.source
			return result, nil
		}

		candidateSidecar := resolveWorldFilePath(candidate.basePath + ".twld")
		if exists, inspectErr := regularFileExists(candidateSidecar); inspectErr != nil {
			if invalidCandidateErr == nil {
				invalidCandidateErr = fmt.Errorf("inspect %s tModLoader sidecar: %w", candidate.source, inspectErr)
			}
		} else if exists {
			if invalidCandidateErr == nil {
				invalidCandidateErr = orphanedTModLoaderSidecarError(candidateSidecar, candidateWorld)
			}
		}
	}

	if invalidCandidateErr != nil {
		return result, invalidCandidateErr
	}
	return result, nil
}

func otherRoomTModLoaderWorldCandidates(roomDir string, worldBase string) []tModLoaderWorldCandidate {
	roomsDir := filepath.Dir(filepath.Clean(roomDir))
	entries, err := os.ReadDir(roomsDir)
	if err != nil {
		return nil
	}

	candidates := make([]tModLoaderWorldCandidate, 0, len(entries)*2)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		otherRoomDir := filepath.Join(roomsDir, entry.Name())
		if samePath(otherRoomDir, roomDir) {
			continue
		}
		candidates = append(candidates,
			tModLoaderWorldCandidate{
				basePath: filepath.Join(otherRoomDir, "Worlds", worldBase),
				source:   "room:" + entry.Name(),
			},
			tModLoaderWorldCandidate{
				basePath: filepath.Join(otherRoomDir, worldBase),
				source:   "legacy-room:" + entry.Name(),
			},
		)
	}
	return candidates
}

func tModLoaderWorldBase(worldFile string) string {
	name := filepath.Base(strings.TrimSpace(worldFile))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "World"
	}
	for _, ext := range []string{".twld", ".wld"} {
		if strings.HasSuffix(strings.ToLower(name), ext) {
			name = name[:len(name)-len(ext)]
			break
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "World"
	}
	return name
}

func orphanedTModLoaderSidecarError(sidecarPath string, worldPath string) error {
	return fmt.Errorf("found tModLoader sidecar %s without primary world %s; files were preserved", sidecarPath, worldPath)
}

func regularFileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a regular file", path)
	}
	return true, nil
}

func regularNonEmptyFile(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() == 0 {
		return false, fmt.Errorf("%s is empty; automatic replacement is disabled", path)
	}
	return true, nil
}

// copyTModLoaderWorldSet copies optional sidecars/backups first and the .wld
// last. The primary file therefore acts as the completion marker. Originals
// stay in place as a rollback source.
func copyTModLoaderWorldSet(sourceBasePath string, targetBasePath string) (err error) {
	if samePath(sourceBasePath, targetBasePath) {
		return nil
	}

	// Source files may differ in the extension's case (see
	// prepareTModLoaderRoomWorld); the copies always get lower-case names.
	sourceWorld := resolveWorldFilePath(sourceBasePath + ".wld")
	if exists, inspectErr := regularNonEmptyFile(sourceWorld); inspectErr != nil {
		return inspectErr
	} else if !exists {
		return fmt.Errorf("primary world does not exist: %s", sourceWorld)
	}

	if err := os.MkdirAll(filepath.Dir(targetBasePath), 0755); err != nil {
		return err
	}

	created := make([]string, 0, 5)
	defer func() {
		if err == nil {
			return
		}
		for i := len(created) - 1; i >= 0; i-- {
			_ = os.Remove(created[i])
		}
	}()

	for _, suffix := range []string{
		".twld.bak",
		".twld.backup",
		".wld.bak",
		".wld.backup",
		".twld",
		".wld",
	} {
		sourcePath := resolveWorldFilePath(sourceBasePath + suffix)
		exists, inspectErr := regularFileExists(sourcePath)
		if inspectErr != nil {
			return inspectErr
		}
		if !exists {
			continue
		}

		targetPath := targetBasePath + suffix
		if targetExists, targetErr := regularFileExists(targetPath); targetErr != nil {
			return targetErr
		} else if targetExists {
			return fmt.Errorf("target already exists: %s", targetPath)
		}
		if copyErr := copyFileAtomically(sourcePath, targetPath); copyErr != nil {
			return copyErr
		}
		created = append(created, targetPath)
	}

	return nil
}

func copyFileAtomically(sourcePath string, targetPath string) (err error) {
	return copyFileAtomicallyWithPublish(sourcePath, targetPath, os.Link, os.Rename)
}

// copyFileAtomicallyWithPublish copies into a temp file located beside the
// target, then publishes the completed file. Hard-link publication gives
// atomic no-replace behavior where supported (including NTFS). Filesystems
// without hard links fall back to a same-directory rename; the enclosing
// preparation lock supplies the in-process no-clobber guarantee in that case.
func copyFileAtomicallyWithPublish(
	sourcePath string,
	targetPath string,
	linkFile func(string, string) error,
	renameFile func(string, string) error,
) (err error) {
	if linkFile == nil || renameFile == nil {
		return fmt.Errorf("world publisher is not configured")
	}
	if _, statErr := os.Lstat(targetPath); statErr == nil {
		return fmt.Errorf("target already exists: %s", targetPath)
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("inspect target before copy: %w", statErr)
	}

	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()

	sourceInfo, err := source.Stat()
	if err != nil {
		return err
	}

	temporary, err := os.CreateTemp(filepath.Dir(targetPath), ".panel-world-copy-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
	}()

	if _, err = io.Copy(temporary, source); err != nil {
		return err
	}
	if err = temporary.Chmod(sourceInfo.Mode().Perm()); err != nil {
		return err
	}
	if err = temporary.Sync(); err != nil {
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	// A hard link publishes the completed temp file atomically and fails when
	// the target already exists. This works on NTFS and common Unix filesystems.
	linkErr := linkFile(temporaryPath, targetPath)
	if linkErr == nil {
		return nil
	}

	// FAT/exFAT, some network shares, and mounted filesystems may reject hard
	// links. Re-check with Lstat so a broken symlink or concurrently published
	// target is never replaced before using the portable rename fallback.
	if _, statErr := os.Lstat(targetPath); statErr == nil {
		return fmt.Errorf("target appeared while publishing %s: %w", targetPath, linkErr)
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("inspect target after hard-link failure: %w", statErr)
	}
	if renameErr := renameFile(temporaryPath, targetPath); renameErr != nil {
		return fmt.Errorf("publish world file %s (hard link: %v; rename fallback: %w)", targetPath, linkErr, renameErr)
	}
	return nil
}

func samePath(left string, right string) bool {
	leftAbs, leftErr := filepath.Abs(filepath.Clean(left))
	rightAbs, rightErr := filepath.Abs(filepath.Clean(right))
	if leftErr != nil || rightErr != nil {
		return filepath.Clean(left) == filepath.Clean(right)
	}
	return strings.EqualFold(leftAbs, rightAbs)
}
