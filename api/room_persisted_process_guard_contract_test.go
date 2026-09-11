package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"terraria-panel/utils"
)

func TestDeleteRoomRefusesUnregisteredLiveProcessUntilItExits(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	readyPath := filepath.Join(t.TempDir(), "ready")
	ackPath := filepath.Join(filepath.Dir(readyPath), "ack")
	command := exec.Command(os.Args[0], "-test.run=^TestPersistedRoomProcessProbeHelper$")
	command.Env = append(os.Environ(),
		persistedRoomProcessHelperEnv+"=1",
		"GO_PERSISTED_ROOM_PROCESS_READY="+readyPath,
		"GO_PERSISTED_ROOM_PROCESS_ACK="+ackPath,
	)
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatalf("create external child stdin: %v", err)
	}
	if err := command.Start(); err != nil {
		t.Fatalf("start external child: %v", err)
	}
	waited := false
	t.Cleanup(func() {
		_ = stdin.Close()
		if !waited {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	waitForPersistedRoomProcessHelper(t, readyPath, command, 5*time.Second)

	pid := command.Process.Pid
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", pid); err != nil {
		t.Fatalf("persist external child PID: %v", err)
	}
	response := fixture.delete()
	if response.Code != http.StatusConflict {
		t.Fatalf("DELETE with unregistered live PID status=%d body=%s", response.Code, response.Body.String())
	}
	payload := decodeRoomDeletionResponse(t, response)
	if payload["code"] != "ROOM_PROCESS_RECONCILIATION_REQUIRED" || payload["probeState"] != "alive" {
		t.Fatalf("DELETE live PID response=%#v", payload)
	}
	assertRoomDeletionArtifacts(t, fixture.artifacts)
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil || room.Status != "running" || room.PID != pid {
		t.Fatalf("room changed while unregistered child lived: room=%#v err=%v", room, err)
	}

	if _, err := fmt.Fprintln(stdin, "ping"); err != nil {
		t.Fatalf("ping child after refused DELETE: %v", err)
	}
	waitForPersistedRoomProcessHelper(t, ackPath, command, 5*time.Second)
	if ack, err := os.ReadFile(ackPath); err != nil || string(ack) != "alive after probe\n" {
		t.Fatalf("child did not survive DELETE guard: ack=%q err=%v", string(ack), err)
	}

	if _, err := fmt.Fprintln(stdin, "exit"); err != nil {
		t.Fatalf("request child exit: %v", err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatalf("close child stdin: %v", err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("wait for child: %v", err)
	}
	waited = true

	retry := fixture.delete()
	if retry.Code != http.StatusOK {
		t.Fatalf("DELETE after external child exited status=%d body=%s", retry.Code, retry.Body.String())
	}
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room != nil {
		t.Fatalf("room survived DELETE after child exit: room=%#v err=%v", room, err)
	}
	for path := range fixture.artifacts {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("private artifact survived DELETE after child exit %s: %v", path, err)
		}
	}
}

func TestDeleteRoomFailsClosedWhenPersistedPIDProbeIsUnknown(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", 424242); err != nil {
		t.Fatalf("persist unknown PID: %v", err)
	}
	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		if pid != 424242 {
			t.Fatalf("probe PID=%d, want 424242", pid)
		}
		return persistedRoomProcessUnknown, errors.New("injected process-table permission error")
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	response := fixture.delete()
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("DELETE with unknown PID status=%d body=%s", response.Code, response.Body.String())
	}
	payload := decodeRoomDeletionResponse(t, response)
	if payload["code"] != "ROOM_PROCESS_RECONCILIATION_REQUIRED" || payload["probeState"] != "unknown" || payload["retryable"] != true {
		t.Fatalf("DELETE unknown PID response=%#v", payload)
	}
	assertRoomDeletionArtifacts(t, fixture.artifacts)
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil || room.Status != "running" || room.PID != 424242 {
		t.Fatalf("room changed after unknown PID probe: room=%#v err=%v", room, err)
	}
}

func TestStartRoomRefusesUnregisteredLivePersistedPID(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", 515151); err != nil {
		t.Fatalf("persist live PID: %v", err)
	}
	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		return persistedRoomProcessAlive, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	response := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/start", fixture.room.ID))
	if response.Code != http.StatusConflict {
		t.Fatalf("START with unregistered live PID status=%d body=%s", response.Code, response.Body.String())
	}
	if process, exists := utils.GetProcess(fixture.room.ID); exists || process != nil {
		t.Fatalf("START created a second registered process: %#v", process)
	}
}
