package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"terraria-panel/db"
	"terraria-panel/storage"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

func TestSyncRuntimeReportsMarkerCleanupFailureAndStaysFailClosed(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const stalePID = 929201
	if err := rememberRuntimeFinalizationMarker(fixture.room.ID, runtimeFinalizationMarker{
		PID:        stalePID,
		Generation: 11,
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

	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load room snapshot: room=%#v err=%v", room, err)
	}
	active, syncErr := syncRoomRuntimeStateWithError(room)
	if active {
		t.Fatal("runtime sync reported a stopped room active after marker cleanup failed")
	}
	if !errors.Is(syncErr, injected) {
		t.Fatalf("runtime sync error=%v, want injected marker cleanup failure", syncErr)
	}
	if runtimeFinalizationWasCompleted(fixture.room.ID, stalePID) {
		t.Fatal("failed marker cleanup left the stale marker addressable")
	}
	if room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("runtime sync changed stopped room identity: %#v", room)
	}
}

func TestCreateRoomReportsPendingWhenRuntimeMarkerCleanupFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	writeRoomVanillaCore(t)

	// A fresh SQLite database allocates the first room ID as 1. Seed the
	// previous generation receipt before creating that room to exercise ID
	// reuse without changing the production storage implementation.
	const reusedRoomID = 1
	const stalePID = 929202
	if err := persistDurableRuntimeFinalization(reusedRoomID, stalePID, 12, true, false); err != nil {
		t.Fatalf("seed reused-room marker: %v", err)
	}

	injected := errors.New("injected create marker cleanup failure")
	oldDelete := deleteDurableRuntimeFinalizationForRuntimeState
	deleteDurableRuntimeFinalizationForRuntimeState = func(roomID int) error {
		if roomID != reusedRoomID {
			t.Fatalf("marker cleanup roomID=%d, want %d", roomID, reusedRoomID)
		}
		return injected
	}
	t.Cleanup(func() {
		deleteDurableRuntimeFinalizationForRuntimeState = oldDelete
		_ = forgetRuntimeFinalization(reusedRoomID)
	})

	oldStorage := roomStorage
	roomStorage = storage.NewSQLiteRoomStorage(db.DB)
	t.Cleanup(func() { roomStorage = oldStorage })
	router := gin.New()
	router.POST("/rooms", CreateRoom)
	request := httptest.NewRequest(http.MethodPost, "/rooms", strings.NewReader(`{"name":"reuse-room","serverType":"vanilla","port":7777,"maxPlayers":8}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("CREATE marker cleanup status=%d body=%s, want 202", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "ROOM_RUNTIME_FINALIZATION_CLEANUP_PENDING") ||
		!strings.Contains(response.Body.String(), injected.Error()) {
		t.Fatalf("CREATE marker cleanup response=%s", response.Body.String())
	}
	room, err := roomStorage.GetByID(reusedRoomID)
	if err != nil || room == nil {
		t.Fatalf("CREATE should retain committed room row: room=%#v err=%v", room, err)
	}
	if room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("CREATE pending response left unexpected runtime state: %#v", room)
	}

	deleteDurableRuntimeFinalizationForRuntimeState = oldDelete
	if err := forgetRuntimeFinalization(reusedRoomID); err != nil {
		t.Fatalf("retry reused-room marker cleanup: %v", err)
	}
	if runtimeFinalizationWasCompleted(reusedRoomID, stalePID) {
		t.Fatal("reused-room marker remained addressable after cleanup retry")
	}
}

func TestStartRoomDoesNotLaunchWhenRuntimeMarkerCleanupFails(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const stalePID = 929203
	if err := rememberRuntimeFinalizationMarker(fixture.room.ID, runtimeFinalizationMarker{
		PID:        stalePID,
		Generation: 13,
	}); err != nil {
		t.Fatalf("seed stale start marker: %v", err)
	}

	injected := errors.New("injected start marker cleanup failure")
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

	var startCalls atomic.Int32
	oldStart := startRoomProcess
	startRoomProcess = func(int, string, []string, string, map[string]string, io.Writer, string) (*utils.Process, error) {
		startCalls.Add(1)
		return nil, fmt.Errorf("start should not be reached")
	}
	t.Cleanup(func() { startRoomProcess = oldStart })

	response := fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/start", fixture.room.ID))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("START marker cleanup status=%d body=%s, want 503", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "ROOM_RUNTIME_FINALIZATION_CLEANUP_PENDING") ||
		!strings.Contains(response.Body.String(), injected.Error()) {
		t.Fatalf("START marker cleanup response=%s", response.Body.String())
	}
	if got := startCalls.Load(); got != 0 {
		t.Fatalf("START launched a process before marker cleanup completed: calls=%d", got)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load room after rejected START: room=%#v err=%v", room, err)
	}
	if room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("rejected START changed persisted runtime state: %#v", room)
	}

	deleteDurableRuntimeFinalizationForRuntimeState = oldDelete
	if err := forgetRuntimeFinalization(fixture.room.ID); err != nil {
		t.Fatalf("retry start marker cleanup: %v", err)
	}
	if runtimeFinalizationWasCompleted(fixture.room.ID, stalePID) {
		t.Fatal("start marker remained addressable after cleanup retry")
	}
}

func TestRoomDeletionReconcileClearsRuntimeMarkerBeforePurgingAbsentRoom(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	transaction, err := newRoomDeletionTransaction(fixture.room.ID)
	if err != nil {
		t.Fatalf("create deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(transaction, fixture.room.ID); err != nil {
		t.Fatalf("stage deletion transaction: %v", err)
	}
	if err := fixture.store.Delete(fixture.room.ID); err != nil {
		t.Fatalf("remove room row for recovery fixture: %v", err)
	}
	const stalePID = 929204
	if err := rememberRuntimeFinalizationMarker(fixture.room.ID, runtimeFinalizationMarker{PID: stalePID, Generation: 14}); err != nil {
		t.Fatalf("seed stale runtime marker: %v", err)
	}

	injected := errors.New("injected startup marker cleanup failure")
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

	report, reconcileErr := ReconcileRoomDeletionTransactions(fixture.store)
	if reconcileErr == nil || !strings.Contains(reconcileErr.Error(), injected.Error()) {
		t.Fatalf("reconcile ignored runtime marker cleanup failure: report=%#v err=%v", report, reconcileErr)
	}
	if report.Purged != 0 {
		t.Fatalf("reconcile purged transaction despite marker cleanup failure: %#v", report)
	}
	if _, statErr := os.Stat(transaction.manifestPath); statErr != nil {
		t.Fatalf("recovery journal was removed before marker cleanup succeeded: %v", statErr)
	}

	deleteDurableRuntimeFinalizationForRuntimeState = oldDelete
	retryReport, retryErr := ReconcileRoomDeletionTransactions(fixture.store)
	if retryErr != nil || retryReport.Purged != 1 || len(retryReport.CleanupPending) != 0 {
		t.Fatalf("reconcile retry report=%#v err=%v", retryReport, retryErr)
	}
	if runtimeFinalizationWasCompleted(fixture.room.ID, stalePID) {
		t.Fatal("stale runtime marker remained addressable after recovery retry")
	}
}

func TestRuntimeFinalizationReadFailureDoesNotRepeatAccounting(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	roomID := fixture.room.ID
	t.Cleanup(func() { _ = forgetRuntimeFinalization(roomID) })

	var finalizeCalls atomic.Int32
	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	injected := errors.New("injected durable marker read failure")
	oldLoad := loadDurableRuntimeFinalizationForRuntimeState
	loadDurableRuntimeFinalizationForRuntimeState = func(candidate int) (durableRuntimeFinalization, bool, error) {
		if candidate != roomID {
			t.Fatalf("marker read roomID=%d, want %d", candidate, roomID)
		}
		return durableRuntimeFinalization{}, false, injected
	}
	t.Cleanup(func() { loadDurableRuntimeFinalizationForRuntimeState = oldLoad })

	if err := finalizeRoomPlayerActivityOnce(roomID, 0); !errors.Is(err, injected) {
		t.Fatalf("finalization read failure=%v, want injected error", err)
	}
	if got := finalizeCalls.Load(); got != 0 {
		t.Fatalf("durable marker read failure ran accounting %d times", got)
	}

	loadDurableRuntimeFinalizationForRuntimeState = oldLoad
	if err := finalizeRoomPlayerActivityOnce(roomID, 0); err != nil {
		t.Fatalf("finalization after restoring marker read: %v", err)
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("finalization after restored marker read calls=%d, want 1", got)
	}

}
