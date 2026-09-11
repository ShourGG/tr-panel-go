package api

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"terraria-panel/utils"
)

const roomRuntimePIDMismatchHelperEnv = "GO_WANT_ROOM_RUNTIME_PID_MISMATCH_HELPER"

func TestSyncRoomRuntimeStatePersistsDeadProcessNormalizationExactlyOnce(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	persistedPID := 606060
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist stale room PID: %v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load room: room=%#v err=%v", room, err)
	}

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		if pid != persistedPID {
			t.Fatalf("probe PID=%d, want %d", pid, persistedPID)
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	statusUpdates := 0
	finalizeCalls := 0
	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(roomID int) error {
		finalizeCalls++
		return oldFinalize(roomID)
	}
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	underlyingStorage := roomStorage
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: underlyingStorage,
		updateStatusFunc: func(id int, status string, pid int) error {
			statusUpdates++
			return underlyingStorage.UpdateStatus(id, status, pid)
		},
	}
	t.Cleanup(func() { roomStorage = underlyingStorage })

	if active := syncRoomRuntimeState(room); active {
		t.Fatal("dead unregistered process was reported active")
	}
	if statusUpdates != 1 {
		t.Fatalf("dead-process normalization persisted status %d times, want exactly 1", statusUpdates)
	}
	if finalizeCalls != 1 {
		t.Fatalf("dead-process normalization finalized player activity %d times, want exactly 1", finalizeCalls)
	}
	if room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("in-memory room was not normalized: %#v", room)
	}
}

func TestSyncRoomRuntimeStateFailsClosedOnMismatchedLivePersistedPID(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	registered := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	persistedPID := registered.GetPID() + 1000000
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist mismatched PID: %v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load mismatched room: room=%#v err=%v", room, err)
	}

	oldProbe := probePersistedRoomProcess
	probeCalls := 0
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		probeCalls++
		if pid != persistedPID {
			t.Fatalf("probe PID=%d, want persisted PID %d", pid, persistedPID)
		}
		return persistedRoomProcessAlive, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	statusUpdates := 0
	underlyingStorage := roomStorage
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: underlyingStorage,
		updateStatusFunc: func(id int, status string, pid int) error {
			statusUpdates++
			return underlyingStorage.UpdateStatus(id, status, pid)
		},
	}
	t.Cleanup(func() { roomStorage = underlyingStorage })

	if active := syncRoomRuntimeState(room); !active {
		t.Fatal("registered process was not reported active while PID reconciliation failed closed")
	}
	if probeCalls != 1 {
		t.Fatalf("runtime sync probed persisted PID %d times, want exactly 1", probeCalls)
	}
	if statusUpdates != 0 {
		t.Fatalf("runtime sync overwrote mismatched persisted state %d times", statusUpdates)
	}
	if room.Status != "running" || room.PID != persistedPID {
		t.Fatalf("runtime sync changed the in-memory persisted identity: %#v", room)
	}
	persistedRoom, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || persistedRoom == nil || persistedRoom.Status != "running" || persistedRoom.PID != persistedPID {
		t.Fatalf("runtime sync changed the stored persisted identity: room=%#v err=%v", persistedRoom, err)
	}
	if !registered.IsRunning() {
		t.Fatalf("runtime sync stopped registered PID %d", registered.GetPID())
	}
}

func TestSyncRoomRuntimeStateFailsClosedOnMismatchedPersistedGeneration(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	registered := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	wrongGeneration := registered.Generation() + 1
	if err := fixture.store.UpdateStatusWithGeneration(
		fixture.room.ID, "running", registered.GetPID(), wrongGeneration,
	); err != nil {
		t.Fatalf("persist mismatched generation: %v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load mismatched-generation room: room=%#v err=%v", room, err)
	}

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		if pid != registered.GetPID() {
			t.Fatalf("probe PID=%d, want %d", pid, registered.GetPID())
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	if active := syncRoomRuntimeState(room); !active {
		t.Fatal("runtime sync hid live process while generation reconciliation failed closed")
	}
	if room.PID != registered.GetPID() || room.ProcessGeneration != wrongGeneration || room.Status != "running" {
		t.Fatalf("runtime sync changed mismatched persisted identity: %#v", room)
	}
	if !registered.IsRunning() {
		t.Fatalf("runtime sync stopped live process PID %d", registered.GetPID())
	}
}

func TestSyncRoomRuntimeStateProbesPersistedPIDWhenRegistryEntryHasExited(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	registered := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	persistedPID := registered.GetPID()
	if err := registered.SendCommand("exit"); err != nil {
		t.Fatalf("request registered helper exit: %v", err)
	}
	waitForRoomRuntimeContract(t, 5*time.Second, func() bool { return !registered.IsRunning() }, "registered helper to exit")
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist exited registry PID: %v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load room: room=%#v err=%v", room, err)
	}

	oldProbe := probePersistedRoomProcess
	probeCalls := 0
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		probeCalls++
		if pid != persistedPID {
			t.Fatalf("probe PID=%d, want %d", pid, persistedPID)
		}
		return persistedRoomProcessAlive, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	if active := syncRoomRuntimeState(room); !active {
		t.Fatal("runtime sync did not fail closed for a live persisted PID behind an exited registry entry")
	}
	if probeCalls != 1 {
		t.Fatalf("runtime sync probed persisted PID %d times, want exactly 1", probeCalls)
	}
	if room.Status != "running" || room.PID != persistedPID {
		t.Fatalf("runtime sync changed persisted identity after exited registry probe: %#v", room)
	}
}

func TestSyncRoomRuntimeStateRefusesLiveRegistryPIDWhenPersistedPIDIsDead(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	registered := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	persistedPID := registered.GetPID() + 1000000
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist mismatched PID: %v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load mismatched room: room=%#v err=%v", room, err)
	}

	oldProbe := probePersistedRoomProcess
	probeCalls := 0
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		probeCalls++
		if pid != persistedPID {
			t.Fatalf("probe PID=%d, want persisted PID %d", pid, persistedPID)
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	underlyingStorage := roomStorage
	statusUpdates := 0
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: underlyingStorage,
		updateStatusFunc: func(id int, status string, pid int) error {
			statusUpdates++
			return underlyingStorage.UpdateStatus(id, status, pid)
		},
	}
	t.Cleanup(func() { roomStorage = underlyingStorage })

	if active := syncRoomRuntimeState(room); !active {
		t.Fatal("runtime sync hid the room while a different registry process was still live")
	}
	if probeCalls != 1 {
		t.Fatalf("runtime sync probed persisted PID %d times, want exactly 1", probeCalls)
	}
	if statusUpdates != 0 {
		t.Fatalf("runtime sync adopted mismatched registry process with %d status writes", statusUpdates)
	}
	if room.Status != "running" || room.PID != persistedPID {
		t.Fatalf("runtime sync changed the persisted identity: %#v", room)
	}
	if !registered.IsRunning() {
		t.Fatalf("runtime sync stopped mismatched registry PID %d", registered.GetPID())
	}
}

func TestRoomLifecycleRefusesLiveRegistryPIDWhenPersistedPIDIsDead(t *testing.T) {
	testCases := []struct {
		name   string
		method string
		path   func(int) string
		setup  func(*roomDeletionAPIFixture)
	}{
		{
			name:   "delete",
			method: http.MethodDelete,
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d", roomID) },
		},
		{
			name:   "stop",
			method: http.MethodPost,
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d/stop", roomID) },
			setup: func(fixture *roomDeletionAPIFixture) {
				fixture.router.POST("/rooms/:id/stop", StopRoom)
			},
		},
		{
			name:   "restart",
			method: http.MethodPost,
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d/restart", roomID) },
			setup: func(fixture *roomDeletionAPIFixture) {
				fixture.router.POST("/rooms/:id/restart", RestartRoom)
			},
		},
		{
			name:   "start",
			method: http.MethodPost,
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d/start", roomID) },
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRoomDeletionAPIFixture(t, "vanilla")
			if testCase.setup != nil {
				testCase.setup(fixture)
			}
			registered := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
			persistedPID := registered.GetPID() + 1000000
			if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
				t.Fatalf("persist mismatched PID: %v", err)
			}

			oldProbe := probePersistedRoomProcess
			probeCalls := 0
			probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
				probeCalls++
				if pid != persistedPID {
					t.Fatalf("probe PID=%d, want persisted PID %d", pid, persistedPID)
				}
				return persistedRoomProcessDead, nil
			}
			t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

			response := fixture.request(testCase.method, testCase.path(fixture.room.ID))
			if response.Code != http.StatusConflict {
				t.Fatalf("%s with dead persisted PID and live registry mismatch status=%d body=%s", testCase.name, response.Code, response.Body.String())
			}
			payload := decodeRoomDeletionResponse(t, response)
			if payload["code"] != "ROOM_PROCESS_RECONCILIATION_REQUIRED" || payload["probeState"] != "identity-mismatch" {
				t.Fatalf("%s mismatch response=%#v", testCase.name, payload)
			}
			if probeCalls != 1 {
				t.Fatalf("%s probed persisted PID %d times, want exactly 1", testCase.name, probeCalls)
			}
			if !registered.IsRunning() {
				t.Fatalf("%s stopped mismatched registry PID %d", testCase.name, registered.GetPID())
			}
			room, err := fixture.store.GetByID(fixture.room.ID)
			if err != nil || room == nil || room.Status != "running" || room.PID != persistedPID {
				t.Fatalf("%s changed persisted state: room=%#v err=%v", testCase.name, room, err)
			}
			assertRoomDeletionArtifacts(t, fixture.artifacts)
		})
	}
}

func TestRoomLifecycleRefusesMismatchedLivePersistedPIDBeforeStoppingRegisteredProcess(t *testing.T) {
	testCases := []struct {
		name   string
		method string
		path   func(int) string
		setup  func(*roomDeletionAPIFixture)
	}{
		{
			name:   "delete",
			method: http.MethodDelete,
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d", roomID) },
		},
		{
			name:   "stop",
			method: http.MethodPost,
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d/stop", roomID) },
			setup: func(fixture *roomDeletionAPIFixture) {
				fixture.router.POST("/rooms/:id/stop", StopRoom)
			},
		},
		{
			name:   "restart",
			method: http.MethodPost,
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d/restart", roomID) },
			setup: func(fixture *roomDeletionAPIFixture) {
				fixture.router.POST("/rooms/:id/restart", RestartRoom)
			},
		},
		{
			name:   "start",
			method: http.MethodPost,
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d/start", roomID) },
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRoomDeletionAPIFixture(t, "vanilla")
			if testCase.setup != nil {
				testCase.setup(fixture)
			}
			registered := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
			persistedPID := registered.GetPID() + 1000000
			if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
				t.Fatalf("persist mismatched PID: %v", err)
			}

			oldProbe := probePersistedRoomProcess
			probeCalls := 0
			probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
				probeCalls++
				if pid != persistedPID {
					t.Fatalf("probe PID=%d, want persisted PID %d", pid, persistedPID)
				}
				return persistedRoomProcessAlive, nil
			}
			t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

			response := fixture.request(testCase.method, testCase.path(fixture.room.ID))
			if response.Code != http.StatusConflict {
				t.Fatalf("%s with mismatched live persisted PID status=%d body=%s", testCase.name, response.Code, response.Body.String())
			}
			payload := decodeRoomDeletionResponse(t, response)
			if payload["code"] != "ROOM_PROCESS_RECONCILIATION_REQUIRED" || payload["probeState"] != "alive" {
				t.Fatalf("%s mismatch response=%#v", testCase.name, payload)
			}
			if probeCalls != 1 {
				t.Fatalf("%s probed persisted PID %d times, want exactly 1", testCase.name, probeCalls)
			}
			if !registered.IsRunning() {
				t.Fatalf("%s stopped the registered PID %d before reconciling persisted PID %d", testCase.name, registered.GetPID(), persistedPID)
			}
			if current, exists := utils.GetProcess(fixture.room.ID); !exists || current != registered {
				t.Fatalf("%s changed the registered process: exists=%v current=%#v", testCase.name, exists, current)
			}
			room, err := fixture.store.GetByID(fixture.room.ID)
			if err != nil || room == nil || room.Status != "running" || room.PID != persistedPID {
				t.Fatalf("%s changed persisted state: room=%#v err=%v", testCase.name, room, err)
			}
			assertRoomDeletionArtifacts(t, fixture.artifacts)
		})
	}
}

func TestRoomLifecycleRejectsRegistryReplacementAfterInspection(t *testing.T) {
	testCases := []struct {
		name   string
		setup  func(*roomDeletionAPIFixture)
		path   func(int) string
		method string
	}{
		{
			name:   "delete",
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d", roomID) },
			method: http.MethodDelete,
		},
		{
			name: "stop",
			setup: func(fixture *roomDeletionAPIFixture) {
				fixture.router.POST("/rooms/:id/stop", StopRoom)
			},
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d/stop", roomID) },
			method: http.MethodPost,
		},
		{
			name: "restart",
			setup: func(fixture *roomDeletionAPIFixture) {
				fixture.router.POST("/rooms/:id/restart", RestartRoom)
			},
			path:   func(roomID int) string { return fmt.Sprintf("/rooms/%d/restart", roomID) },
			method: http.MethodPost,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRoomDeletionAPIFixture(t, "vanilla")
			if testCase.setup != nil {
				testCase.setup(fixture)
			}
			oldProcess := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
			oldPID := oldProcess.GetPID()
			if err := fixture.store.UpdateStatus(fixture.room.ID, "running", oldPID); err != nil {
				t.Fatalf("persist old process identity: %v", err)
			}

			var replacement *utils.Process
			originalStop := stopInspectedRoomProcess
			stopInspectedRoomProcess = func(roomID int, inspected *utils.Process) error {
				if inspected != oldProcess {
					t.Fatalf("inspected process changed before replacement: got=%p want=%p", inspected, oldProcess)
				}
				if err := utils.StopProcess(roomID); err != nil {
					t.Fatalf("stop inspected old process while injecting replacement: %v", err)
				}
				var err error
				replacement, err = utils.StartProcess(
					roomID,
					os.Args[0],
					[]string{"-test.run=^TestRoomRuntimePIDMismatchHelper$", "--"},
					"",
					map[string]string{roomRuntimePIDMismatchHelperEnv: "1"},
					io.Discard,
					"tmodloader",
				)
				if err != nil {
					t.Fatalf("start replacement process: %v", err)
				}
				return originalStop(roomID, inspected)
			}
			t.Cleanup(func() {
				stopInspectedRoomProcess = originalStop
				if replacement != nil {
					if current, exists := utils.GetProcess(fixture.room.ID); exists && current == replacement {
						_ = utils.StopProcess(fixture.room.ID)
					}
				}
			})

			response := fixture.request(testCase.method, testCase.path(fixture.room.ID))
			if response.Code != http.StatusConflict {
				t.Fatalf("%s replacement race status=%d body=%s", testCase.name, response.Code, response.Body.String())
			}
			payload := decodeRoomDeletionResponse(t, response)
			if payload["code"] != "ROOM_PROCESS_RECONCILIATION_REQUIRED" || payload["retryable"] != true {
				t.Fatalf("%s replacement race response=%#v", testCase.name, payload)
			}
			if replacement == nil || !replacement.IsRunning() {
				t.Fatalf("%s stopped the replacement generation", testCase.name)
			}
			if current, exists := utils.GetProcess(fixture.room.ID); !exists || current != replacement {
				t.Fatalf("%s registry no longer points at replacement: exists=%v current=%p replacement=%p", testCase.name, exists, current, replacement)
			}
			room, err := fixture.store.GetByID(fixture.room.ID)
			if err != nil || room == nil || room.Status != "running" || room.PID != oldPID {
				t.Fatalf("%s changed persisted room after replacement refusal: room=%#v err=%v", testCase.name, room, err)
			}
		})
	}
}

func startRoomRuntimePIDMismatchHelper(t *testing.T, roomID int) *utils.Process {
	t.Helper()
	process, err := utils.StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=^TestRoomRuntimePIDMismatchHelper$", "--"},
		"",
		map[string]string{roomRuntimePIDMismatchHelperEnv: "1"},
		io.Discard,
		"tmodloader",
	)
	if err != nil {
		t.Fatalf("start registered helper: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(roomID); exists && current == process {
			_ = utils.StopProcess(roomID)
		}
	})
	if !process.IsRunning() {
		t.Fatal("registered helper exited before lifecycle request")
	}
	return process
}

func TestRoomRuntimePIDMismatchHelper(t *testing.T) {
	if os.Getenv(roomRuntimePIDMismatchHelperEnv) != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if strings.EqualFold(strings.TrimSpace(scanner.Text()), "exit") {
			return
		}
	}
}
