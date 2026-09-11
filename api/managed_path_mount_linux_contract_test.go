//go:build linux

package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"

	"golang.org/x/sys/unix"
)

func bindMountForTest(t *testing.T, source, target string) {
	t.Helper()
	if err := unix.Mount(source, target, "", unix.MS_BIND, ""); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			t.Skipf("bind mount requires a privileged Linux test process: %v", err)
		}
		t.Fatalf("bind mount %s -> %s: %v", source, target, err)
	}
	t.Cleanup(func() {
		if err := unix.Unmount(target, unix.MNT_DETACH); err != nil && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOENT) {
			t.Errorf("unmount test bind target %s: %v", target, err)
		}
	})
}

func TestManagedAndPluginPathsRejectLinuxBindMount(t *testing.T) {
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })

	external := t.TempDir()
	alias := filepath.Join(config.DataDir, "rooms", "room-1", "mounted")
	if err := os.MkdirAll(alias, 0755); err != nil {
		t.Fatal(err)
	}
	bindMountForTest(t, external, alias)

	if _, err := validateManagedPathTarget(config.DataDir, filepath.Join(alias, "world.wld"), true); err == nil || !errors.Is(err, errManagedPathAlias) {
		t.Fatalf("managed path accepted Linux bind mount: %v", err)
	}
	if err := ensurePluginDirectory(filepath.Join(alias, "ServerPlugins")); err == nil || !strings.Contains(err.Error(), "mounted object") {
		t.Fatalf("plugin path accepted Linux bind mount: %v", err)
	}
	if _, err := os.Stat(filepath.Join(external, "ServerPlugins")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("plugin path crossed bind mount before rejection: %v", err)
	}
}

func TestPluginPathAllowsConfiguredMountRoot(t *testing.T) {
	// A configured root may legitimately be a dedicated filesystem. The
	// unprivileged test cannot create a mount, so exercise the contract with the
	// system's existing /dev/shm mount when available.
	if mounted, err := managedPathIsMountPoint("/dev/shm"); err != nil || !mounted {
		t.Skipf("/dev/shm is not an available mount root: mounted=%v err=%v", mounted, err)
	}
	pluginDir := filepath.Join("/dev/shm", "terraria-plugin-root-contract")
	if err := os.RemoveAll(pluginDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(pluginDir) })
	if err := ensurePluginDirectory(pluginDir); err != nil {
		t.Fatalf("configured mounted plugin root rejected: %v", err)
	}
}

func TestDeleteRoomRejectsNestedLinuxBindMountBeforeStaging(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	external := t.TempDir()
	sentinel := filepath.Join(external, "must-survive.txt")
	if err := os.WriteFile(sentinel, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	mountTarget := filepath.Join(fixture.roomDir, "nested-mount")
	if err := os.MkdirAll(mountTarget, 0755); err != nil {
		t.Fatal(err)
	}
	bindMountForTest(t, external, mountTarget)

	response := fixture.delete()
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "ROOM_DELETE_STAGE_FAILED") {
		t.Fatalf("nested-mount DELETE status=%d body=%s", response.Code, response.Body.String())
	}
	if content, err := os.ReadFile(sentinel); err != nil || string(content) != "external" {
		t.Fatalf("nested mount sentinel changed: content=%q err=%v", content, err)
	}
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room == nil {
		t.Fatalf("room row changed after nested-mount rejection: room=%#v err=%v", room, err)
	}
	if transactions, err := loadRoomDeletionTransactions(); err != nil {
		t.Fatalf("load transactions after nested-mount rejection: %v", err)
	} else if len(transactions) != 0 {
		t.Fatalf("nested-mount rejection left transactions: %v", roomDeletionTransactionIDs(transactions))
	}
}

func TestRoomDeletionPurgeRejectsBindMountAddedAfterStaging(t *testing.T) {
	_, roomID, artifacts := seedRoomDeletionCrashFixture(t)
	mountTarget := filepath.Join(config.DataDir, "rooms", "room-7301", "nested-mount")
	if err := os.MkdirAll(mountTarget, 0755); err != nil {
		t.Fatal(err)
	}
	transaction, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatal(err)
	}
	if err := stageRoomDeletionArtifacts(transaction, roomID); err != nil {
		t.Fatal(err)
	}

	var stagedRoom string
	for _, artifact := range transaction.artifacts {
		if artifact.Kind == "room-directory" {
			stagedRoom = artifact.Staged
			break
		}
	}
	if stagedRoom == "" {
		t.Fatal("staged room artifact missing")
	}
	external := t.TempDir()
	sentinel := filepath.Join(external, "must-survive.txt")
	if err := os.WriteFile(sentinel, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	stagedMountTarget := filepath.Join(stagedRoom, "nested-mount")
	bindMountForTest(t, external, stagedMountTarget)

	if err := transaction.purge(); err == nil || !strings.Contains(err.Error(), "挂载") {
		t.Fatalf("purge accepted a bind mount added after staging: %v", err)
	}
	if content, err := os.ReadFile(sentinel); err != nil || string(content) != "external" {
		t.Fatalf("post-stage bind mount sentinel changed: content=%q err=%v", content, err)
	}
	if _, err := os.Stat(transaction.manifestPath); err != nil {
		t.Fatalf("bind-mount rejection lost canonical journal: %v", err)
	}
	for path := range artifacts {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("staged official artifact unexpectedly exists %s: %v", path, err)
		}
	}
}
