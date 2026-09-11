package api

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCopyModFileReplacesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "downloaded.tmod")
	dstPath := filepath.Join(dir, "installed.tmod")
	if err := os.WriteFile(srcPath, []byte("new mod payload"), 0644); err != nil {
		t.Fatalf("write source MOD: %v", err)
	}
	if err := os.WriteFile(dstPath, []byte("old mod payload"), 0644); err != nil {
		t.Fatalf("write existing MOD: %v", err)
	}

	if err := copyModFile(srcPath, dstPath); err != nil {
		t.Fatalf("replace existing MOD: %v", err)
	}
	contents, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatalf("read replaced MOD: %v", err)
	}
	if string(contents) != "new mod payload" {
		t.Fatalf("replaced MOD = %q, want new payload", string(contents))
	}
	assertNoModCopyArtifacts(t, dir)
}

func TestCopyModFileReplacementFailureRestoresExistingTarget(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "downloaded.tmod")
	dstPath := filepath.Join(dir, "installed.tmod")
	if err := os.WriteFile(srcPath, []byte("new mod payload"), 0644); err != nil {
		t.Fatalf("write source MOD: %v", err)
	}
	if err := os.WriteFile(dstPath, []byte("old mod payload"), 0644); err != nil {
		t.Fatalf("write existing MOD: %v", err)
	}

	oldRename := modFileRename
	var renameCalls int
	modFileRename = func(oldPath, newPath string) error {
		renameCalls++
		if renameCalls == 2 {
			return errors.New("injected MOD replacement failure")
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { modFileRename = oldRename })

	if err := copyModFile(srcPath, dstPath); err == nil {
		t.Fatal("expected MOD replacement failure")
	}
	if renameCalls != 3 {
		t.Fatalf("rename calls = %d, want backup, failed replace, and restore", renameCalls)
	}
	contents, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatalf("read restored MOD: %v", err)
	}
	if string(contents) != "old mod payload" {
		t.Fatalf("restored MOD = %q, want old payload", string(contents))
	}
	assertNoModCopyArtifacts(t, dir)
}

func assertNoModCopyArtifacts(t *testing.T, dir string) {
	t.Helper()
	for _, pattern := range []string{".mod-copy-*", ".mod-backup-*"} {
		matches, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			t.Fatalf("glob MOD artifacts: %v", err)
		}
		if len(matches) != 0 {
			t.Fatalf("unexpected MOD replacement artifacts for %s: %v", pattern, matches)
		}
	}
}
