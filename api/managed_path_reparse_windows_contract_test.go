//go:build windows

package api

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"terraria-panel/config"
)

func createWindowsJunctionOrSkip(t *testing.T, target, link string) {
	t.Helper()
	// Test temp paths do not contain spaces on the hosted Windows runner. Avoid
	// nested cmd.exe quoting here: exec.Command already quotes the /c argument.
	command := fmt.Sprintf("mklink /J %s %s", link, target)
	if output, err := exec.Command("cmd.exe", "/c", command).CombinedOutput(); err != nil {
		t.Skipf("junction creation is unavailable: %v (%s)", err, output)
	}
}

func TestManagedPathRejectsWindowsJunctionComponentAndTarget(t *testing.T) {
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })

	roomRoot := filepath.Join(config.DataDir, "rooms", "room-1")
	external := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(roomRoot), 0755); err != nil {
		t.Fatal(err)
	}
	createWindowsJunctionOrSkip(t, external, roomRoot)
	roomTarget := filepath.Join(roomRoot, "Worlds", "world.wld")
	if _, err := validateManagedPathTarget(config.DataDir, roomTarget, true); err == nil || !errors.Is(err, errManagedPathAlias) {
		t.Fatalf("junction room component accepted: %v", err)
	}

	regularRoom := filepath.Join(config.DataDir, "rooms", "room-2")
	if err := os.MkdirAll(regularRoom, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(regularRoom, "alias")
	createWindowsJunctionOrSkip(t, external, link)
	if _, err := validateManagedPathTarget(config.DataDir, filepath.Join(link, "world.wld"), true); err == nil || !errors.Is(err, errManagedPathAlias) {
		t.Fatalf("junction target accepted: %v", err)
	}
}

func TestPluginPathRejectsWindowsJunctionBeforeDirectoryCreation(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	alias := filepath.Join(root, "alias")
	createWindowsJunctionOrSkip(t, external, alias)

	requested := filepath.Join(alias, "ServerPlugins")
	if err := ensurePluginDirectory(requested); err == nil {
		t.Fatal("junction parent accepted")
	}
	if _, err := os.Stat(filepath.Join(external, "ServerPlugins")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("junction parent caused external directory creation: %v", err)
	}
}
