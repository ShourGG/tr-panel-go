package api

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeModFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatalf("write fixture %s: %v", path, err)
	}
}

func hiddenModArtifacts(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read fixture directory: %v", err)
	}
	var artifacts []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".mod-copy-") || strings.HasPrefix(entry.Name(), ".mod-backup-") {
			artifacts = append(artifacts, entry.Name())
		}
	}
	return artifacts
}

func TestCopyModFileInstallsNewTargetAndCleansTemporaryArtifacts(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "source.tmod")
	destination := filepath.Join(directory, "Mods", "target.tmod")
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		t.Fatalf("create destination directory: %v", err)
	}
	writeModFixture(t, source, "new mod payload")

	oldRename := modFileRename
	modFileRename = os.Rename
	t.Cleanup(func() { modFileRename = oldRename })
	if err := copyModFile(source, destination); err != nil {
		t.Fatalf("copyModFile: %v", err)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatalf("read installed MOD: %v", err)
	}
	if string(data) != "new mod payload" {
		t.Fatalf("installed MOD=%q, want new mod payload", data)
	}
	if artifacts := hiddenModArtifacts(t, filepath.Dir(destination)); len(artifacts) != 0 {
		t.Fatalf("temporary artifacts remain after successful install: %v", artifacts)
	}
}

func TestCopyModFileReplacesExistingTargetAndRemovesBackup(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "source.tmod")
	destination := filepath.Join(directory, "target.tmod")
	writeModFixture(t, source, "new payload")
	writeModFixture(t, destination, "previous payload")

	oldRename := modFileRename
	modFileRename = os.Rename
	t.Cleanup(func() { modFileRename = oldRename })
	if err := copyModFile(source, destination); err != nil {
		t.Fatalf("copyModFile: %v", err)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatalf("read replaced MOD: %v", err)
	}
	if string(data) != "new payload" {
		t.Fatalf("replaced MOD=%q, want new payload", data)
	}
	if artifacts := hiddenModArtifacts(t, directory); len(artifacts) != 0 {
		t.Fatalf("backup/temp artifacts remain after replacement: %v", artifacts)
	}
}

func TestCopyModFileRestoresExistingTargetWhenReplacementRenameFails(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "source.tmod")
	destination := filepath.Join(directory, "target.tmod")
	writeModFixture(t, source, "new payload")
	writeModFixture(t, destination, "previous payload")

	oldRename := modFileRename
	callCount := 0
	modFileRename = func(oldPath, newPath string) error {
		callCount++
		if callCount == 2 {
			return errors.New("injected replacement failure")
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { modFileRename = oldRename })

	err := copyModFile(source, destination)
	if err == nil || !strings.Contains(err.Error(), "injected replacement failure") {
		t.Fatalf("copyModFile error=%v, want injected replacement failure", err)
	}
	data, readErr := os.ReadFile(destination)
	if readErr != nil {
		t.Fatalf("read restored MOD: %v", readErr)
	}
	if string(data) != "previous payload" {
		t.Fatalf("restored MOD=%q, want previous payload", data)
	}
	if artifacts := hiddenModArtifacts(t, directory); len(artifacts) != 0 {
		t.Fatalf("backup/temp artifacts remain after failed replacement: %v", artifacts)
	}
}

func TestCopyModFileLeavesExistingTargetWhenBackupRenameFails(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "source.tmod")
	destination := filepath.Join(directory, "target.tmod")
	writeModFixture(t, source, "new payload")
	writeModFixture(t, destination, "previous payload")

	oldRename := modFileRename
	modFileRename = func(string, string) error { return errors.New("injected backup failure") }
	t.Cleanup(func() { modFileRename = oldRename })

	err := copyModFile(source, destination)
	if err == nil || !strings.Contains(err.Error(), "injected backup failure") {
		t.Fatalf("copyModFile error=%v, want injected backup failure", err)
	}
	data, readErr := os.ReadFile(destination)
	if readErr != nil {
		t.Fatalf("read unchanged MOD: %v", readErr)
	}
	if string(data) != "previous payload" {
		t.Fatalf("unchanged MOD=%q, want previous payload", data)
	}
	if artifacts := hiddenModArtifacts(t, directory); len(artifacts) != 0 {
		t.Fatalf("backup/temp artifacts remain after failed backup: %v", artifacts)
	}
}

func TestCopyModFileRejectsEmptyTruncatedArtifact(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "source.tmod")
	destination := filepath.Join(directory, "target.tmod")
	writeModFixture(t, source, "")
	writeModFixture(t, destination, "previous payload")

	oldRename := modFileRename
	modFileRename = os.Rename
	t.Cleanup(func() { modFileRename = oldRename })

	if err := copyModFile(source, destination); err == nil || !strings.Contains(err.Error(), "源文件为空") {
		t.Fatalf("copyModFile error=%v, want empty-source rejection", err)
	}
	data, readErr := os.ReadFile(destination)
	if readErr != nil {
		t.Fatalf("read unchanged MOD: %v", readErr)
	}
	if string(data) != "previous payload" {
		t.Fatalf("target after empty-source rejection=%q, want previous payload", data)
	}
}
