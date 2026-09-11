package utils

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCreateBackupArchiveRejectsFileSymlink(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "room")
	if err := os.Mkdir(sourceDir, 0755); err != nil {
		t.Fatal(err)
	}
	externalPath := filepath.Join(root, "outside-secret.txt")
	if err := os.WriteFile(externalPath, []byte("must-not-be-archived"), 0600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(sourceDir, "linked-secret.txt")
	if err := os.Symlink(externalPath, linkPath); err != nil {
		t.Skipf("file symlinks are unavailable in this test environment: %v", err)
	}

	archivePath := filepath.Join(root, "backup.zip")
	err := CreateBackupArchive(archivePath, sourceDir, NewBackupManifest(1, "room", "vanilla", "world.wld", "full", "", time.Now()))
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("CreateBackupArchive error=%v, want symlink rejection", err)
	}
	assertArchiveDoesNotContainEntry(t, archivePath, "linked-secret.txt")
}

func TestCreateBackupArchiveRejectsSymlinkRoot(t *testing.T) {
	root := t.TempDir()
	realSource := filepath.Join(root, "real-room")
	if err := os.Mkdir(realSource, 0755); err != nil {
		t.Fatal(err)
	}
	linkedSource := filepath.Join(root, "linked-room")
	if err := os.Symlink(realSource, linkedSource); err != nil {
		t.Skipf("directory symlinks are unavailable in this test environment: %v", err)
	}

	err := CreateBackupArchive(
		filepath.Join(root, "backup.zip"),
		linkedSource,
		NewBackupManifest(2, "room", "vanilla", "world.wld", "full", "", time.Now()),
	)
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("CreateBackupArchive error=%v, want symlink root rejection", err)
	}
}

func TestCreateBackupArchiveClosesValidArchive(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "room")
	if err := os.Mkdir(sourceDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "world.wld"), []byte("world"), 0600); err != nil {
		t.Fatal(err)
	}

	archivePath := filepath.Join(root, "backup.zip")
	manifest := NewBackupManifest(3, "room", "vanilla", "world.wld", "full", "contract", time.Now())
	if err := CreateBackupArchive(archivePath, sourceDir, manifest); err != nil {
		t.Fatalf("CreateBackupArchive: %v", err)
	}
	summary, decoded, err := InspectBackupArchive(archivePath)
	if err != nil {
		t.Fatalf("InspectBackupArchive: %v", err)
	}
	if decoded == nil || decoded.RoomID != 3 || summary.WorldFile != "world.wld" {
		t.Fatalf("unexpected archive metadata: summary=%+v manifest=%+v", summary, decoded)
	}
	if err := os.Remove(archivePath); err != nil {
		t.Fatalf("archive handle remained open after publication: %v", err)
	}
}

func assertArchiveDoesNotContainEntry(t *testing.T, archivePath, forbidden string) {
	t.Helper()
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if filepath.ToSlash(entry.Name) == forbidden {
			t.Fatalf("partial archive contains forbidden symlink entry %q", forbidden)
		}
	}
}
