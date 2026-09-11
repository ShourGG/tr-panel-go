package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDeleteRetryDoesNotRepeatSuccessfulPlayerFinalization(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")

	var finalizeCalls atomic.Int32
	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	var injected atomic.Bool
	oldRename := roomDeletionRename
	roomDeletionRename = func(oldPath, newPath string) error {
		if !injected.Swap(true) && !strings.Contains(newPath, ".journal.json") {
			return errors.New("injected first artifact staging failure")
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { roomDeletionRename = oldRename })

	first := fixture.delete()
	if first.Code != http.StatusConflict || !strings.Contains(first.Body.String(), "ROOM_DELETE_STAGE_FAILED") {
		t.Fatalf("first DELETE status=%d body=%s", first.Code, first.Body.String())
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("first DELETE finalization calls=%d, want 1", got)
	}

	second := fixture.delete()
	if second.Code != http.StatusOK {
		t.Fatalf("retry DELETE status=%d body=%s", second.Code, second.Body.String())
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("retry DELETE repeated successful finalization: calls=%d, want 1", got)
	}
	if runtimeFinalizationWasCompletedForStoppedRoom(fixture.room.ID) {
		t.Fatal("successful DELETE left a stopped-room finalization marker")
	}
}

func TestDeleteDoesNotReportSuccessWhenRuntimeMarkerCleanupFails(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const stalePID = 919193
	if err := rememberRuntimeFinalizationMarker(fixture.room.ID, runtimeFinalizationMarker{
		PID:        stalePID,
		Generation: 9,
	}); err != nil {
		t.Fatalf("seed stale runtime marker: %v", err)
	}

	injected := errors.New("injected runtime marker cleanup failure")
	oldDelete := deleteDurableRuntimeFinalizationForRuntimeState
	deleteDurableRuntimeFinalizationForRuntimeState = func(roomID int) error {
		if roomID != fixture.room.ID {
			t.Fatalf("marker cleanup roomID=%d, want %d", roomID, fixture.room.ID)
		}
		return injected
	}
	t.Cleanup(func() {
		deleteDurableRuntimeFinalizationForRuntimeState = oldDelete
		_ = forgetRuntimeFinalization(fixture.room.ID)
	})

	response := fixture.delete()
	if response.Code != http.StatusAccepted {
		t.Fatalf("DELETE status=%d body=%s, want 202 while marker cleanup is pending", response.Code, response.Body.String())
	}
	payload := decodeRoomDeletionResponse(t, response)
	if payload["code"] != "ROOM_DELETE_CLEANUP_PENDING" || payload["runtimeFinalizationCleanupPending"] != true {
		t.Fatalf("DELETE marker cleanup response=%#v", payload)
	}
	if payload["runtimeFinalizationCleanupErr"] != injected.Error() {
		t.Fatalf("DELETE marker cleanup error=%v, want %q", payload["runtimeFinalizationCleanupErr"], injected.Error())
	}
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room != nil {
		t.Fatalf("DELETE should commit room removal despite marker cleanup failure: room=%#v err=%v", room, err)
	}

	// Once the durable cleanup path is restored, retrying the idempotent DELETE
	// must clear the marker before returning the normal not-found response.
	deleteDurableRuntimeFinalizationForRuntimeState = oldDelete
	retry := fixture.delete()
	if retry.Code != http.StatusNotFound {
		t.Fatalf("retry DELETE status=%d body=%s, want 404", retry.Code, retry.Body.String())
	}
	if runtimeFinalizationWasCompleted(fixture.room.ID, stalePID) || runtimeFinalizationWasCompletedForStoppedRoom(fixture.room.ID) {
		t.Fatal("retry DELETE left the stale runtime marker addressable")
	}
}

func TestStopRetryDoesNotRepeatSuccessfulPlayerFinalization(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const persistedPID = 606066
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist running room state: %v", err)
	}
	fixture.router.POST("/rooms/:id/stop", StopRoom)

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		if pid != persistedPID {
			t.Fatalf("probe PID=%d, want %d", pid, persistedPID)
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	var finalizeCalls atomic.Int32
	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() {
		finalizeRoomPlayerActivityForRuntimeState = oldFinalize
		forgetRuntimeFinalization(fixture.room.ID)
	})

	first := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/stop", fixture.room.ID))
	if first.Code != http.StatusOK {
		t.Fatalf("first STOP status=%d body=%s", first.Code, first.Body.String())
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("first STOP finalization calls=%d, want 1", got)
	}

	second := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/stop", fixture.room.ID))
	if second.Code != http.StatusOK {
		t.Fatalf("retry STOP status=%d body=%s", second.Code, second.Body.String())
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("retry STOP repeated successful finalization: calls=%d, want 1", got)
	}
	if !runtimeFinalizationWasCompletedForStoppedRoom(fixture.room.ID) {
		t.Fatal("successful STOP lost its finalization marker before a new generation")
	}
}

func TestRestartStartFailureDoesNotRepeatSuccessfulPlayerFinalization(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const persistedPID = 606067
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist running room state: %v", err)
	}

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		if pid != persistedPID {
			t.Fatalf("probe PID=%d, want %d", pid, persistedPID)
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	var finalizeCalls atomic.Int32
	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() {
		finalizeRoomPlayerActivityForRuntimeState = oldFinalize
		forgetRuntimeFinalization(fixture.room.ID)
	})

	startFailure := errors.New("injected start failure")
	oldStart := startRoomByIDForRestart
	startCalls := atomic.Int32{}
	startRoomByIDForRestart = func(roomID int) error {
		if roomID != fixture.room.ID {
			t.Fatalf("restart start hook roomID=%d, want %d", roomID, fixture.room.ID)
		}
		startCalls.Add(1)
		return startFailure
	}
	t.Cleanup(func() { startRoomByIDForRestart = oldStart })

	if _, err := restartRoomByID(fixture.room.ID); !errors.Is(err, startFailure) {
		t.Fatalf("first restart error=%v, want injected start failure", err)
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("first RESTART finalization calls=%d, want 1", got)
	}
	if got := startCalls.Load(); got != 1 {
		t.Fatalf("first RESTART start calls=%d, want 1", got)
	}

	if _, err := restartRoomByID(fixture.room.ID); !errors.Is(err, startFailure) {
		t.Fatalf("retry restart error=%v, want injected start failure", err)
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("retry RESTART repeated successful finalization: calls=%d, want 1", got)
	}
	if got := startCalls.Load(); got != 2 {
		t.Fatalf("retry RESTART start calls=%d, want 2", got)
	}
	if !runtimeFinalizationWasCompletedForStoppedRoom(fixture.room.ID) {
		t.Fatal("restart start failure cleared the successful finalization marker")
	}
}

func TestStopRetryRetriesFailedFinalizationAfterStoppedStatus(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	process := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", process.GetPID()); err != nil {
		t.Fatalf("persist running room state: %v", err)
	}

	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	var finalizeCalls atomic.Int32
	finalizeFailure := errors.New("injected player finalization failure")
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		if finalizeCalls.Add(1) == 1 {
			return finalizeFailure
		}
		return nil
	}
	t.Cleanup(func() {
		finalizeRoomPlayerActivityForRuntimeState = oldFinalize
		forgetRuntimeFinalization(fixture.room.ID)
	})

	fixture.router.POST("/rooms/:id/stop", StopRoom)
	first := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/stop", fixture.room.ID))
	if first.Code != http.StatusServiceUnavailable || !strings.Contains(first.Body.String(), "ROOM_STOP_PLAYER_FINALIZE_FAILED") {
		t.Fatalf("first STOP status=%d body=%s", first.Code, first.Body.String())
	}
	stopped, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || stopped == nil || stopped.Status != "stopped" || stopped.PID != 0 {
		t.Fatalf("first STOP did not persist stopped state before finalization failure: room=%#v err=%v", stopped, err)
	}

	second := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/stop", fixture.room.ID))
	if second.Code != http.StatusOK {
		t.Fatalf("retry STOP status=%d body=%s", second.Code, second.Body.String())
	}
	if got := finalizeCalls.Load(); got != 2 {
		t.Fatalf("retry STOP did not retry failed finalization: calls=%d, want 2", got)
	}
	if !runtimeFinalizationWasCompletedForStoppedRoom(fixture.room.ID) {
		t.Fatal("successful retry STOP did not retain finalization marker")
	}
}

func TestRestartRetryRetriesFailedFinalizationAfterStoppedStatus(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	process := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", process.GetPID()); err != nil {
		t.Fatalf("persist running room state: %v", err)
	}

	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	var finalizeCalls atomic.Int32
	finalizeFailure := errors.New("injected player finalization failure")
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		if finalizeCalls.Add(1) == 1 {
			return finalizeFailure
		}
		return nil
	}
	t.Cleanup(func() {
		finalizeRoomPlayerActivityForRuntimeState = oldFinalize
		forgetRuntimeFinalization(fixture.room.ID)
	})

	startFailure := errors.New("injected restart start failure")
	oldStart := startRoomByIDForRestart
	var startCalls atomic.Int32
	startRoomByIDForRestart = func(roomID int) error {
		if roomID != fixture.room.ID {
			t.Fatalf("restart start hook roomID=%d, want %d", roomID, fixture.room.ID)
		}
		startCalls.Add(1)
		return startFailure
	}
	t.Cleanup(func() { startRoomByIDForRestart = oldStart })

	if _, err := restartRoomByID(fixture.room.ID); !errors.Is(err, finalizeFailure) {
		t.Fatalf("first RESTART error=%v, want finalization failure", err)
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("first RESTART finalization calls=%d, want 1", got)
	}

	if _, err := restartRoomByID(fixture.room.ID); !errors.Is(err, startFailure) {
		t.Fatalf("retry RESTART error=%v, want start failure after finalization retry", err)
	}
	if got := finalizeCalls.Load(); got != 2 {
		t.Fatalf("retry RESTART did not retry failed finalization: calls=%d, want 2", got)
	}
	if got := startCalls.Load(); got != 1 {
		t.Fatalf("first failed RESTART unexpectedly attempted start %d times", got)
	}
	if !runtimeFinalizationWasCompletedForStoppedRoom(fixture.room.ID) {
		t.Fatal("successful retry RESTART did not retain finalization marker")
	}
}
