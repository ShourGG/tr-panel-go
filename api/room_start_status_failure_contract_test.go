package api

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/utils"
)

func TestStartRoomRollsBackProcessWhenRunningStatusPersistenceFails(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	prepareStartRoomContractFiles(t, fixture, true)

	oldServersDir := config.ServersDir
	config.ServersDir = filepath.Join(config.DataDir, "servers")
	t.Cleanup(func() { config.ServersDir = oldServersDir })
	if err := os.MkdirAll(filepath.Join(config.ServersDir, "vanilla"), 0755); err != nil {
		t.Fatalf("create vanilla server directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(config.ServersDir, "vanilla", vanillaContractBinaryName()), []byte("fixture"), 0755); err != nil {
		t.Fatalf("create vanilla server marker: %v", err)
	}

	installStartRoomProcessHelper(t)
	installStartRoomStatusFailureStorage(t, fixture, "running")

	response := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/start", fixture.room.ID))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("START running-status failure status=%d body=%s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "ROOM_START_STATUS_UPDATE_FAILED") {
		t.Fatalf("START running-status failure body=%s", response.Body.String())
	}
	assertStartRoomRolledBack(t, fixture)
}

func TestStartRoomRollsBackProcessAndPreparationWhenPreparingStatusPersistenceFails(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	prepareStartRoomContractFiles(t, fixture, false)

	oldServersDir := config.ServersDir
	config.ServersDir = filepath.Join(config.DataDir, "servers")
	t.Cleanup(func() { config.ServersDir = oldServersDir })
	if err := os.MkdirAll(filepath.Join(config.ServersDir, "vanilla"), 0755); err != nil {
		t.Fatalf("create vanilla server directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(config.ServersDir, "vanilla", vanillaContractBinaryName()), []byte("fixture"), 0755); err != nil {
		t.Fatalf("create vanilla server marker: %v", err)
	}

	installStartRoomProcessHelper(t)
	installStartRoomStatusFailureStorage(t, fixture, "preparing")

	response := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/start", fixture.room.ID))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("START preparing-status failure status=%d body=%s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "ROOM_START_STATUS_UPDATE_FAILED") {
		t.Fatalf("START preparing-status failure body=%s", response.Body.String())
	}
	assertStartRoomRolledBack(t, fixture)
}

func vanillaContractBinaryName() string {
	if runtime.GOOS == "windows" {
		return "TerrariaServer.exe"
	}
	return "TerrariaServer.bin.x86_64"
}

func prepareStartRoomContractFiles(t *testing.T, fixture *roomDeletionAPIFixture, worldExists bool) {
	t.Helper()
	roomPath := filepath.Join(fixture.roomDir, fixture.room.WorldFile)
	if worldExists {
		if err := os.MkdirAll(filepath.Dir(roomPath), 0755); err != nil {
			t.Fatalf("create room world parent: %v", err)
		}
		if err := os.WriteFile(roomPath, []byte("world"), 0644); err != nil {
			t.Fatalf("create room world: %v", err)
		}
		return
	}
	if err := os.Remove(roomPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove room world: %v", err)
	}
}

func installStartRoomProcessHelper(t *testing.T) {
	t.Helper()
	oldStart := startRoomProcess
	startRoomProcess = func(roomID int, _ string, _ []string, _ string, _ map[string]string, logWriter io.Writer, _ string) (*utils.Process, error) {
		return utils.StartProcess(
			roomID,
			os.Args[0],
			[]string{"-test.run=^TestRoomRuntimePIDMismatchHelper$", "--"},
			"",
			map[string]string{roomRuntimePIDMismatchHelperEnv: "1"},
			logWriter,
			"tmodloader",
		)
	}
	t.Cleanup(func() { startRoomProcess = oldStart })
}

func installStartRoomStatusFailureStorage(t *testing.T, fixture *roomDeletionAPIFixture, expectedStatus string) {
	t.Helper()
	underlying := roomStorage
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: underlying,
		updateStatusFunc: func(id int, status string, pid int) error {
			if id == fixture.room.ID && status == expectedStatus && pid > 0 {
				return fmt.Errorf("injected %s status persistence failure", expectedStatus)
			}
			return underlying.UpdateStatus(id, status, pid)
		},
	}
	t.Cleanup(func() { roomStorage = underlying })
}

func assertStartRoomRolledBack(t *testing.T, fixture *roomDeletionAPIFixture) {
	t.Helper()
	if process, exists := utils.GetProcess(fixture.room.ID); exists || process != nil {
		t.Fatalf("START rollback left a registered process: exists=%v process=%#v", exists, process)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load room after START rollback: room=%#v err=%v", room, err)
	}
	if room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("START rollback left room runtime state=%q/%d", room.Status, room.PID)
	}
	if isRoomPreparing(fixture.room.ID) {
		t.Fatalf("START rollback left room preparation tracker active")
	}
}
