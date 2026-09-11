package api

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"terraria-panel/config"
)

func TestPrepareTModLoaderWorldPreservesValidUnequalSizePair(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	worldsDir := filepath.Join(roomDir, "Worlds")
	if err := os.MkdirAll(worldsDir, 0755); err != nil {
		t.Fatal(err)
	}

	worldData := bytes.Repeat([]byte{0x57}, 3*1024*1024)
	sidecarData := bytes.Repeat([]byte{0x54}, 20028)
	backupData := bytes.Repeat([]byte{0x42}, 19000)
	writeTestFile(t, filepath.Join(worldsDir, "qa.wld"), worldData)
	writeTestFile(t, filepath.Join(worldsDir, "qa.twld"), sidecarData)
	writeTestFile(t, filepath.Join(worldsDir, "qa.twld.bak"), backupData)

	prepared, err := prepareTModLoaderWorld(roomDir, "qa.twld")
	if err != nil {
		t.Fatalf("valid tModLoader pair was rejected: %v", err)
	}
	if !prepared.Exists || prepared.Copied || prepared.Source != "configured" {
		t.Fatalf("unexpected preparation result: %+v", prepared)
	}
	assertTestFileContent(t, prepared.WorldPath, worldData)
	assertTestFileContent(t, prepared.SidecarPath, sidecarData)
	assertTestFileContent(t, prepared.SidecarPath+".bak", backupData)
	if _, err := os.Stat(prepared.SidecarPath + ".corrupted"); !os.IsNotExist(err) {
		t.Fatalf("valid sidecar was unexpectedly quarantined: %v", err)
	}
}

func TestPrepareTModLoaderWorldAcceptsPrimaryWithoutSidecar(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	worldPath := filepath.Join(roomDir, "Worlds", "imported.wld")
	writeTestFile(t, worldPath, []byte("small-but-present-world"))

	prepared, err := prepareTModLoaderWorld(roomDir, "imported.twld")
	if err != nil {
		t.Fatalf("primary-only vanilla world was rejected: %v", err)
	}
	if !prepared.Exists || prepared.WorldPath != worldPath {
		t.Fatalf("unexpected preparation result: %+v", prepared)
	}
	if _, err := os.Stat(prepared.SidecarPath); !os.IsNotExist(err) {
		t.Fatalf("missing sidecar should not be synthesized before tModLoader starts: %v", err)
	}
}

func TestPrepareTModLoaderWorldRejectsNonRegularSidecarWithPrimary(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	worldPath := filepath.Join(roomDir, "Worlds", "invalid-sidecar.wld")
	sidecarPath := filepath.Join(roomDir, "Worlds", "invalid-sidecar.twld")
	worldData := []byte("primary-world-must-remain-untouched")
	writeTestFile(t, worldPath, worldData)
	if err := os.MkdirAll(sidecarPath, 0755); err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareTModLoaderWorld(roomDir, "invalid-sidecar.twld")
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected non-regular sidecar error, got result=%+v err=%v", prepared, err)
	}
	assertTestFileContent(t, worldPath, worldData)
	if info, statErr := os.Stat(sidecarPath); statErr != nil || !info.IsDir() {
		t.Fatalf("sidecar directory was unexpectedly changed: info=%v err=%v", info, statErr)
	}
}

func TestPrepareTModLoaderWorldRejectsOrphanedSidecarWithoutMutation(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	sidecarPath := filepath.Join(roomDir, "Worlds", "orphan.twld")
	sidecarData := bytes.Repeat([]byte{0x54}, 20028)
	backupData := []byte("older-sidecar")
	writeTestFile(t, sidecarPath, sidecarData)
	writeTestFile(t, sidecarPath+".bak", backupData)

	prepared, err := prepareTModLoaderWorld(roomDir, "orphan.twld")
	if err == nil || !strings.Contains(err.Error(), "without primary world") {
		t.Fatalf("expected orphaned sidecar error, got result=%+v err=%v", prepared, err)
	}
	assertTestFileContent(t, sidecarPath, sidecarData)
	assertTestFileContent(t, sidecarPath+".bak", backupData)
	if _, statErr := os.Stat(filepath.Join(roomDir, "Worlds", "orphan.wld")); !os.IsNotExist(statErr) {
		t.Fatalf("orphan handling created or replaced the primary world: %v", statErr)
	}
}

func TestPrepareTModLoaderWorldCopiesLegacyPairAndPreservesSource(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	worldData := []byte("legacy-primary-world")
	sidecarData := []byte("legacy-mod-sidecar")
	worldBackup := []byte("legacy-primary-backup")
	sidecarBackup := []byte("legacy-sidecar-backup")
	sourceBase := filepath.Join(roomDir, "legacy")
	writeTestFile(t, sourceBase+".wld", worldData)
	writeTestFile(t, sourceBase+".twld", sidecarData)
	writeTestFile(t, sourceBase+".wld.bak", worldBackup)
	writeTestFile(t, sourceBase+".twld.bak", sidecarBackup)

	prepared, err := prepareTModLoaderWorld(roomDir, "legacy.twld")
	if err != nil {
		t.Fatalf("legacy pair migration failed: %v", err)
	}
	if !prepared.Exists || !prepared.Copied || prepared.Source != "legacy-room-root" {
		t.Fatalf("unexpected preparation result: %+v", prepared)
	}

	for suffix, want := range map[string][]byte{
		".wld":      worldData,
		".twld":     sidecarData,
		".wld.bak":  worldBackup,
		".twld.bak": sidecarBackup,
	} {
		assertTestFileContent(t, strings.TrimSuffix(prepared.WorldPath, ".wld")+suffix, want)
		assertTestFileContent(t, sourceBase+suffix, want)
	}
}

func TestPrepareTModLoaderWorldCopiesSharedVanillaWorld(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	worldData := []byte("shared-vanilla-world")
	sourcePath := filepath.Join(config.SharedWorldsDir, "shared.wld")
	writeTestFile(t, sourcePath, worldData)

	prepared, err := prepareTModLoaderWorld(roomDir, "shared.twld")
	if err != nil {
		t.Fatalf("shared vanilla world conversion preparation failed: %v", err)
	}
	if !prepared.Exists || !prepared.Copied || prepared.Source != "shared-world" {
		t.Fatalf("unexpected preparation result: %+v", prepared)
	}
	assertTestFileContent(t, prepared.WorldPath, worldData)
	assertTestFileContent(t, sourcePath, worldData)
	if _, statErr := os.Stat(prepared.SidecarPath); !os.IsNotExist(statErr) {
		t.Fatalf("shared vanilla import should remain primary-only until tModLoader converts it: %v", statErr)
	}
}

func TestPrepareTModLoaderWorldPrefersValidSourceOverUnrelatedOrphan(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	orphanPath := filepath.Join(filepath.Dir(roomDir), "room-2", "Worlds", "portable.twld")
	writeTestFile(t, orphanPath, []byte("orphan-from-unrelated-room"))
	sharedWorld := filepath.Join(config.SharedWorldsDir, "portable.wld")
	sharedData := []byte("valid-shared-primary")
	writeTestFile(t, sharedWorld, sharedData)

	prepared, err := prepareTModLoaderWorld(roomDir, "portable.twld")
	if err != nil {
		t.Fatalf("valid shared source should win over an unrelated orphan: %v", err)
	}
	if !prepared.Exists || prepared.Source != "shared-world" {
		t.Fatalf("unexpected preparation result: %+v", prepared)
	}
	assertTestFileContent(t, prepared.WorldPath, sharedData)
	assertTestFileContent(t, orphanPath, []byte("orphan-from-unrelated-room"))
}

func TestPrepareTModLoaderWorldCopiesPairFromAnotherRoom(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	sourceBase := filepath.Join(filepath.Dir(roomDir), "room-2", "Worlds", "shared-room")
	worldData := []byte("other-room-primary")
	sidecarData := []byte("other-room-sidecar")
	writeTestFile(t, sourceBase+".wld", worldData)
	writeTestFile(t, sourceBase+".twld", sidecarData)

	prepared, err := prepareTModLoaderWorld(roomDir, "shared-room.twld")
	if err != nil {
		t.Fatalf("other-room world copy failed: %v", err)
	}
	if !prepared.Exists || !prepared.Copied || prepared.Source != "room:room-2" {
		t.Fatalf("unexpected preparation result: %+v", prepared)
	}
	assertTestFileContent(t, prepared.WorldPath, worldData)
	assertTestFileContent(t, prepared.SidecarPath, sidecarData)
	assertTestFileContent(t, sourceBase+".wld", worldData)
	assertTestFileContent(t, sourceBase+".twld", sidecarData)
}

func TestPrepareTModLoaderWorldEmptyPrimaryIsNotAutoRestored(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	worldPath := filepath.Join(roomDir, "Worlds", "empty.wld")
	writeTestFile(t, worldPath, nil)
	writeTestFile(t, worldPath+".bak", []byte("valid-backup-not-auto-applied"))

	_, err := prepareTModLoaderWorld(roomDir, "empty.twld")
	if err == nil || !strings.Contains(err.Error(), "automatic replacement is disabled") {
		t.Fatalf("expected non-destructive empty-world error, got %v", err)
	}
	assertTestFileContent(t, worldPath, nil)
	assertTestFileContent(t, worldPath+".bak", []byte("valid-backup-not-auto-applied"))
}

func TestPrepareTModLoaderWorldUsesStableDefaultName(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	prepared, err := prepareTModLoaderWorld(roomDir, ".twld")
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Exists {
		t.Fatalf("empty room should require creation: %+v", prepared)
	}
	if filepath.Base(prepared.WorldPath) != "World.wld" || filepath.Base(prepared.SidecarPath) != "World.twld" {
		t.Fatalf("unexpected default world paths: %+v", prepared)
	}
}

func TestPrepareTModLoaderWorldSerializesConcurrentPublication(t *testing.T) {
	roomDir := setupTModLoaderWorldTest(t)
	sourceBase := filepath.Join(config.SharedWorldsDir, "concurrent")
	worldData := bytes.Repeat([]byte("world"), 64*1024)
	sidecarData := bytes.Repeat([]byte("sidecar"), 8*1024)
	backupData := []byte("sidecar-backup")
	writeTestFile(t, sourceBase+".wld", worldData)
	writeTestFile(t, sourceBase+".twld", sidecarData)
	writeTestFile(t, sourceBase+".twld.bak", backupData)

	const workers = 8
	start := make(chan struct{})
	results := make(chan tModLoaderWorldPreparation, workers)
	errorsSeen := make(chan error, workers)
	var waitGroup sync.WaitGroup
	for i := 0; i < workers; i++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			<-start
			prepared, err := prepareTModLoaderWorld(roomDir, "concurrent.twld")
			results <- prepared
			errorsSeen <- err
		}()
	}
	close(start)
	waitGroup.Wait()
	close(results)
	close(errorsSeen)

	for err := range errorsSeen {
		if err != nil {
			t.Fatalf("concurrent preparation failed: %v", err)
		}
	}
	copied := 0
	for prepared := range results {
		if !prepared.Exists {
			t.Fatalf("concurrent preparation did not expose a complete world: %+v", prepared)
		}
		if prepared.Copied {
			copied++
		}
	}
	if copied != 1 {
		t.Fatalf("world set was published %d times, want exactly one publisher", copied)
	}
	targetBase := filepath.Join(roomDir, "Worlds", "concurrent")
	assertTestFileContent(t, targetBase+".wld", worldData)
	assertTestFileContent(t, targetBase+".twld", sidecarData)
	assertTestFileContent(t, targetBase+".twld.bak", backupData)
	if leftovers, err := filepath.Glob(filepath.Join(roomDir, "Worlds", ".panel-world-copy-*")); err != nil || len(leftovers) != 0 {
		t.Fatalf("temporary publish files survived: paths=%v err=%v", leftovers, err)
	}
}

func TestCopyFileAtomicallyUsesHardLinkOrRenameWithoutLinkingSource(t *testing.T) {
	root := t.TempDir()
	sourcePath := filepath.Join(root, "source.wld")
	targetPath := filepath.Join(root, "target.wld")
	original := []byte("complete-world-before-publish")
	writeTestFile(t, sourcePath, original)

	linkCalls := 0
	renameCalls := 0
	var observedLinkError error
	err := copyFileAtomicallyWithPublish(
		sourcePath,
		targetPath,
		func(oldPath string, newPath string) error {
			linkCalls++
			observedLinkError = os.Link(oldPath, newPath)
			return observedLinkError
		},
		func(oldPath string, newPath string) error {
			renameCalls++
			return os.Rename(oldPath, newPath)
		},
	)
	if err != nil {
		t.Fatalf("atomic publish failed: %v", err)
	}
	if linkCalls != 1 {
		t.Fatalf("hard-link publisher calls=%d, want 1", linkCalls)
	}
	if observedLinkError == nil && renameCalls != 0 {
		t.Fatalf("rename fallback ran despite successful hard-link publish")
	}
	if observedLinkError != nil && renameCalls != 1 {
		t.Fatalf("rename fallback calls=%d after hard-link error %v, want 1", renameCalls, observedLinkError)
	}
	assertTestFileContent(t, targetPath, original)
	writeTestFile(t, sourcePath, []byte("source-mutated-after-publish"))
	assertTestFileContent(t, targetPath, original)
}

func TestCopyFileAtomicallyFallsBackWhenHardLinksAreUnavailable(t *testing.T) {
	root := t.TempDir()
	sourcePath := filepath.Join(root, "source.wld")
	targetPath := filepath.Join(root, "target.wld")
	worldData := []byte("world-on-filesystem-without-hardlinks")
	writeTestFile(t, sourcePath, worldData)

	renameCalls := 0
	err := copyFileAtomicallyWithPublish(
		sourcePath,
		targetPath,
		func(string, string) error { return errors.New("simulated hard-link unsupported") },
		func(oldPath string, newPath string) error {
			renameCalls++
			return os.Rename(oldPath, newPath)
		},
	)
	if err != nil {
		t.Fatalf("rename fallback failed: %v", err)
	}
	if renameCalls != 1 {
		t.Fatalf("rename fallback calls=%d, want 1", renameCalls)
	}
	assertTestFileContent(t, sourcePath, worldData)
	assertTestFileContent(t, targetPath, worldData)
}

func TestCopyFileAtomicallyNeverReplacesExistingTarget(t *testing.T) {
	root := t.TempDir()
	sourcePath := filepath.Join(root, "source.wld")
	targetPath := filepath.Join(root, "target.wld")
	writeTestFile(t, sourcePath, []byte("new-world"))
	writeTestFile(t, targetPath, []byte("existing-world"))

	publisherCalled := false
	err := copyFileAtomicallyWithPublish(
		sourcePath,
		targetPath,
		func(string, string) error {
			publisherCalled = true
			return nil
		},
		func(string, string) error {
			publisherCalled = true
			return nil
		},
	)
	if err == nil || !strings.Contains(err.Error(), "target already exists") {
		t.Fatalf("existing target was not rejected: %v", err)
	}
	if publisherCalled {
		t.Fatal("publisher was called for an existing target")
	}
	assertTestFileContent(t, targetPath, []byte("existing-world"))
}

func TestCopyFileAtomicallyAcrossConfiguredFilesystems(t *testing.T) {
	externalRoot := os.Getenv("TMODLOADER_CROSS_FS_ROOT")
	if strings.TrimSpace(externalRoot) == "" {
		t.Skip("TMODLOADER_CROSS_FS_ROOT is not configured")
	}
	externalDir, err := os.MkdirTemp(externalRoot, "tmod-cross-fs-")
	if err != nil {
		t.Fatalf("create external filesystem fixture: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(externalDir) })
	localDir := t.TempDir()

	for _, testCase := range []struct {
		name       string
		sourcePath string
		targetPath string
	}{
		{name: "external-to-test-temp", sourcePath: filepath.Join(externalDir, "source-a.wld"), targetPath: filepath.Join(localDir, "target-a.wld")},
		{name: "test-temp-to-external", sourcePath: filepath.Join(localDir, "source-b.wld"), targetPath: filepath.Join(externalDir, "target-b.wld")},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			worldData := []byte("cross-filesystem-world-" + testCase.name)
			writeTestFile(t, testCase.sourcePath, worldData)
			if err := copyFileAtomically(testCase.sourcePath, testCase.targetPath); err != nil {
				t.Fatalf("cross-filesystem copy failed: %v", err)
			}
			assertTestFileContent(t, testCase.sourcePath, worldData)
			assertTestFileContent(t, testCase.targetPath, worldData)
		})
	}
}

func setupTModLoaderWorldTest(t *testing.T) string {
	t.Helper()
	oldDataDir := config.DataDir
	oldSharedWorldsDir := config.SharedWorldsDir
	root := t.TempDir()
	config.DataDir = filepath.Join(root, "data")
	config.SharedWorldsDir = filepath.Join(config.DataDir, "shared-worlds")
	if err := os.MkdirAll(config.SharedWorldsDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.SharedWorldsDir = oldSharedWorldsDir
	})
	return filepath.Join(config.DataDir, "rooms", "room-1")
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func assertTestFileContent(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("content changed for %s: got %d bytes, want %d", path, len(got), len(want))
	}
}
