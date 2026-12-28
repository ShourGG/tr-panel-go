package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/utils"
)

func TestNormalizeDeadRoomSeedsGenerationBeforeNextStart(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const persistedPID = 606066
	// The in-memory generation floor is process-global, keyed only by room ID
	// and never lowered, while every fixture database reuses room ID 1. Earlier
	// tests and earlier -count iterations of this one may already have raised
	// it, so persist a generation strictly above the floor observed at test
	// start: the exact persisted+1 expectation below can then only hold if
	// normalization seeded the floor from the persisted row.
	const persistedGenerationAboveFloor = 73
	floorAtStart := utils.ProcessGenerationFloorForTest(fixture.room.ID)
	if floorAtStart > models.MaxPersistedProcessGeneration-persistedGenerationAboveFloor-1 {
		t.Fatalf("room %d generation floor %d leaves no room for a fresh persisted generation", fixture.room.ID, floorAtStart)
	}
	persistedGeneration := floorAtStart + persistedGenerationAboveFloor
	if err := fixture.store.UpdateStatusWithGeneration(
		fixture.room.ID, "running", persistedPID, persistedGeneration,
	); err != nil {
		t.Fatalf("persist running room identity: %v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load persisted room identity: room=%#v err=%v", room, err)
	}
	t.Cleanup(func() { _ = forgetRuntimeFinalization(fixture.room.ID) })
	if room.Status != "running" || room.PID != persistedPID || room.ProcessGeneration != persistedGeneration {
		t.Fatalf("fixture identity=%#v, want running/%d/%d", room, persistedPID, persistedGeneration)
	}
	if registered, exists := utils.GetProcess(room.ID); exists && registered != nil {
		t.Fatalf("room %d unexpectedly has a registry process before normalization: pid=%d generation=%d", room.ID, registered.GetPID(), registered.Generation())
	}

	if err := normalizeUnregisteredDeadRoom(room, persistedRoomProcessDead); err != nil {
		t.Fatalf("normalize dead room: %v", err)
	}
	if room.Status != "stopped" || room.PID != 0 || room.ProcessGeneration != 0 {
		t.Fatalf("normalized room=%#v, want stopped/0/0", room)
	}
	persisted, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || persisted == nil {
		t.Fatalf("reload normalized room: room=%#v err=%v", persisted, err)
	}
	if persisted.Status != "stopped" || persisted.PID != 0 || persisted.ProcessGeneration != 0 {
		t.Fatalf("stored normalized room=%#v, want stopped/0/0", persisted)
	}
	if floor := utils.ProcessGenerationFloorForTest(room.ID); floor != persistedGeneration {
		t.Fatalf("generation floor after normalization=%d, want persisted generation %d (floor at test start %d)", floor, persistedGeneration, floorAtStart)
	}

	// StartProcess is the public path that takes lockProcessStart. It must
	// allocate a strictly newer identity after normalization, even though the
	// persisted row was cleared and the registry started empty.
	process, err := utils.StartProcess(
		room.ID,
		os.Args[0],
		[]string{"-test.run=^TestRoomRuntimePIDMismatchHelper$", "--"},
		"",
		map[string]string{roomRuntimePIDMismatchHelperEnv: "1"},
		io.Discard,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start next room generation: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(room.ID); exists && current == process {
			_ = utils.StopProcess(room.ID)
		}
	})
	if process.Generation() <= persistedGeneration {
		t.Fatalf("next process generation=%d reused or regressed persisted generation %d", process.Generation(), persistedGeneration)
	}
	if process.Generation() != persistedGeneration+1 {
		t.Fatalf("next process generation=%d, want %d", process.Generation(), persistedGeneration+1)
	}
}

func TestSyncRoomRuntimeStateRechecksStorageAfterDeleteCommit(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	persistedPID := 606061
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist stale runtime state: %v", err)
	}
	staleRoom, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || staleRoom == nil {
		t.Fatalf("load stale room snapshot: room=%#v err=%v", staleRoom, err)
	}

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(int) (persistedRoomProcessState, error) {
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	var finalizeCalls atomic.Int32
	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	var statusUpdates atomic.Int32
	underlyingStorage := roomStorage
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: underlyingStorage,
		updateStatusFunc: func(id int, status string, pid int) error {
			statusUpdates.Add(1)
			return underlyingStorage.UpdateStatus(id, status, pid)
		},
	}
	t.Cleanup(func() { roomStorage = underlyingStorage })

	deleteUnlock := roomcoord.Default.LockLifecycle(fixture.room.ID)
	if err := fixture.store.Delete(fixture.room.ID); err != nil {
		deleteUnlock()
		t.Fatalf("commit room deletion: %v", err)
	}

	syncDone := make(chan bool, 1)
	go func() {
		syncDone <- syncRoomRuntimeState(staleRoom)
	}()
	waitForRoomRuntimeContract(t, 5*time.Second, func() bool {
		held, waiters := roomcoord.Default.StateForTesting(fixture.room.ID)
		return held && waiters == 1
	}, "runtime sync to queue behind DELETE lifecycle lock")
	select {
	case <-syncDone:
		deleteUnlock()
		t.Fatal("runtime sync escaped the DELETE lifecycle lock")
	default:
	}
	deleteUnlock()

	select {
	case active := <-syncDone:
		if active {
			t.Fatal("deleted room was reported active")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runtime sync did not resume after DELETE released its lock")
	}
	if got := finalizeCalls.Load(); got != 0 {
		t.Fatalf("runtime sync finalized deleted room %d times", got)
	}
	if got := statusUpdates.Load(); got != 0 {
		t.Fatalf("runtime sync wrote deleted room status %d times", got)
	}
}

func TestConcurrentRuntimeSyncFinalizesDeadGenerationExactlyOnce(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	persistedPID := 606062
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist dead runtime state: %v", err)
	}
	staleRoom, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || staleRoom == nil {
		t.Fatalf("load stale room snapshot: room=%#v err=%v", staleRoom, err)
	}

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(int) (persistedRoomProcessState, error) {
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	var finalizeCalls atomic.Int32
	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	var statusUpdates atomic.Int32
	underlyingStorage := roomStorage
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: underlyingStorage,
		updateStatusFunc: func(id int, status string, pid int) error {
			statusUpdates.Add(1)
			return underlyingStorage.UpdateStatus(id, status, pid)
		},
	}
	t.Cleanup(func() { roomStorage = underlyingStorage })

	const workers = 8
	start := make(chan struct{})
	results := make(chan bool, workers)
	var waitGroup sync.WaitGroup
	for range workers {
		waitGroup.Add(1)
		roomSnapshot := *staleRoom
		go func() {
			defer waitGroup.Done()
			<-start
			results <- syncRoomRuntimeState(&roomSnapshot)
		}()
	}
	close(start)
	waitGroup.Wait()
	close(results)
	for active := range results {
		if active {
			t.Fatal("dead runtime generation was reported active")
		}
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("concurrent runtime sync finalized player activity %d times, want exactly 1", got)
	}
	if got := statusUpdates.Load(); got != 1 {
		t.Fatalf("concurrent runtime sync persisted stopped state %d times, want exactly 1", got)
	}
}

func TestRuntimeSyncRetriesStatusWithoutRepeatingSuccessfulFinalization(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	persistedPID := 606063
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", persistedPID); err != nil {
		t.Fatalf("persist dead runtime state: %v", err)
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

	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	var finalizeCalls atomic.Int32
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() {
		finalizeRoomPlayerActivityForRuntimeState = oldFinalize
		forgetRuntimeFinalization(fixture.room.ID)
	})

	underlyingStorage := roomStorage
	var statusUpdates atomic.Int32
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: underlyingStorage,
		updateStatusFunc: func(id int, status string, pid int) error {
			if statusUpdates.Add(1) == 1 {
				return errors.New("injected transient status persistence failure")
			}
			return underlyingStorage.UpdateStatus(id, status, pid)
		},
	}
	t.Cleanup(func() { roomStorage = underlyingStorage })

	if active := syncRoomRuntimeState(room); !active {
		t.Fatal("runtime sync hid an active room while status persistence was retryable")
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("first runtime sync finalized player activity %d times, want 1", got)
	}
	if got := statusUpdates.Load(); got != 1 {
		t.Fatalf("first runtime sync attempted status persistence %d times, want 1", got)
	}

	if active := syncRoomRuntimeState(room); active {
		t.Fatal("runtime sync reported a normalized dead room as active after retry")
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("retry runtime sync repeated player finalization %d times, want 1", got)
	}
	if got := statusUpdates.Load(); got != 2 {
		t.Fatalf("retry runtime sync attempted status persistence %d times, want 2", got)
	}
	if room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("retry runtime sync did not normalize room: %#v", room)
	}
}

func TestRuntimeSyncClearsFinalizationMarkerWhenSamePIDRunsAgain(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	process := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	pid := process.GetPID()
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", pid); err != nil {
		t.Fatalf("persist running runtime state: %v", err)
	}
	rememberRuntimeFinalization(fixture.room.ID, pid)
	t.Cleanup(func() { forgetRuntimeFinalization(fixture.room.ID) })

	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	var finalizeCalls atomic.Int32
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	// Seeing a live registry process invalidates any dead-generation marker,
	// even when the operating system happens to recycle the same numeric PID.
	if active := syncRoomRuntimeState(fixture.room); !active {
		t.Fatal("running registry process was not reported active")
	}
	if runtimeFinalizationWasCompleted(fixture.room.ID, pid) {
		t.Fatal("dead-generation finalization marker survived a live runtime generation")
	}

	if err := process.SendCommand("exit"); err != nil {
		t.Fatalf("request helper exit: %v", err)
	}
	waitForRoomRuntimeContract(t, 5*time.Second, func() bool { return !process.IsRunning() }, "runtime helper to exit")
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", pid); err != nil {
		t.Fatalf("restore stale running state after helper exit: %v", err)
	}
	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(candidate int) (persistedRoomProcessState, error) {
		if candidate != pid {
			t.Fatalf("probe PID=%d, want %d", candidate, pid)
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	if active := syncRoomRuntimeState(fixture.room); active {
		t.Fatal("exited runtime helper was reported active")
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("new dead generation finalization calls=%d, want 1", got)
	}
}

func TestRuntimeSyncDoesNotReuseMarkerForRetainedSamePIDGeneration(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	process := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	pid := process.GetPID()
	if process.Generation() == 0 {
		t.Fatal("runtime helper did not receive a generation")
	}
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", pid); err != nil {
		t.Fatalf("persist running runtime state: %v", err)
	}
	if err := process.SendCommand("exit"); err != nil {
		t.Fatalf("request helper exit: %v", err)
	}
	waitForRoomRuntimeContract(t, 5*time.Second, func() bool { return !process.IsRunning() }, "runtime helper to exit")

	// Leave the exited Process in the registry, as the reaper does until the
	// owner explicitly removes it. The marker represents an older generation
	// that happened to use the same numeric PID; PID-only tracking would skip
	// the finalizer below.
	rememberRuntimeFinalizationMarker(fixture.room.ID, runtimeFinalizationMarker{
		PID:        pid,
		Generation: process.Generation() + 1,
	})
	t.Cleanup(func() { forgetRuntimeFinalization(fixture.room.ID) })

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(candidate int) (persistedRoomProcessState, error) {
		if candidate != pid {
			t.Fatalf("probe PID=%d, want %d", candidate, pid)
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	var finalizeCalls atomic.Int32
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load stale runtime state: room=%#v err=%v", room, err)
	}
	if active := syncRoomRuntimeState(room); active {
		t.Fatal("dead retained generation was reported active")
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("same-PID generation mismatch skipped or repeated finalization: calls=%d, want 1", got)
	}
	if room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("same-PID generation mismatch did not normalize room: %#v", room)
	}
}

func TestDeleteRoomClearsDeadGenerationFinalizationMarkerAfterCommit(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const persistedPID = 606064
	rememberRuntimeFinalization(fixture.room.ID, persistedPID)
	t.Cleanup(func() { forgetRuntimeFinalization(fixture.room.ID) })

	response := fixture.delete()
	if response.Code != 200 {
		t.Fatalf("DELETE status=%d body=%s", response.Code, response.Body.String())
	}
	if runtimeFinalizationWasCompleted(fixture.room.ID, persistedPID) {
		t.Fatal("DELETE left a dead-generation finalization marker after database commit")
	}
}

func TestDeleteRoomClearsFinalizationMarkerWhenRoomAlreadyMissing(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const persistedPID = 606065
	rememberRuntimeFinalization(fixture.room.ID, persistedPID)
	t.Cleanup(func() { forgetRuntimeFinalization(fixture.room.ID) })

	if err := fixture.store.Delete(fixture.room.ID); err != nil {
		t.Fatalf("remove room row before idempotent DELETE check: %v", err)
	}
	response := fixture.delete()
	if response.Code != http.StatusNotFound {
		t.Fatalf("DELETE for already-missing room status=%d body=%s", response.Code, response.Body.String())
	}
	if runtimeFinalizationWasCompleted(fixture.room.ID, persistedPID) {
		t.Fatal("DELETE for missing room retained the stale finalization marker")
	}
}

func TestStoppedRoomFinalizationDoesNotReuseMarkerForDifferentDeadRegistryProcess(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const stalePID = 707071
	const staleGeneration = 41
	rememberRuntimeFinalizationMarker(fixture.room.ID, runtimeFinalizationMarker{
		PID:        stalePID,
		Generation: staleGeneration,
	})
	t.Cleanup(func() { forgetRuntimeFinalization(fixture.room.ID) })

	// Keep a different, naturally exited process object in the room registry.
	// A stopped-room marker for stalePID must not be accepted merely because
	// this unrelated registry entry is no longer running.
	process := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	if err := process.SendCommand("exit"); err != nil {
		t.Fatalf("request helper exit: %v", err)
	}
	waitForRoomRuntimeContract(t, 5*time.Second, func() bool { return !process.IsRunning() }, "different registry process to exit")

	if runtimeFinalizationWasCompletedForStoppedRoom(fixture.room.ID) {
		t.Fatalf("stopped-room finalization reused marker pid=%d generation=%d for registry pid=%d generation=%d", stalePID, staleGeneration, process.GetPID(), process.Generation())
	}
}

func TestRuntimeFinalizationMarkersSurviveMemoryReset(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const persistedPID = 707070

	rememberRuntimeFinalizationMarker(fixture.room.ID, runtimeFinalizationMarker{
		PID:        persistedPID,
		Generation: 17,
	})
	rememberRuntimeFinalizationRetry(fixture.room.ID + 1)

	// Simulate a service restart without invoking forgetRuntimeFinalization,
	// which would intentionally remove the durable records as well.
	runtimeFinalizationPending.Lock()
	delete(runtimeFinalizationPending.byRoom, fixture.room.ID)
	runtimeFinalizationPending.Unlock()
	runtimeFinalizationRetryPending.Lock()
	delete(runtimeFinalizationRetryPending.byRoom, fixture.room.ID+1)
	runtimeFinalizationRetryPending.Unlock()

	if !runtimeFinalizationWasCompleted(fixture.room.ID, persistedPID) {
		t.Fatal("durable completed marker was not recovered after memory reset")
	}
	if !runtimeFinalizationRetryIsPending(fixture.room.ID + 1) {
		t.Fatal("durable retry marker was not recovered after memory reset")
	}

	forgetRuntimeFinalization(fixture.room.ID)
	forgetRuntimeFinalizationRetry(fixture.room.ID + 1)
	var markerCount int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM room_runtime_finalization WHERE room_id IN (?, ?)`, fixture.room.ID, fixture.room.ID+1).Scan(&markerCount); err != nil {
		t.Fatalf("count durable finalization markers: %v", err)
	}
	if markerCount != 0 {
		t.Fatalf("durable finalization markers remained after cleanup: %d", markerCount)
	}
}

func TestRuntimeFinalizationMarkerPersistenceFailureRetainsRetryIntent(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	roomID := fixture.room.ID
	const persistedPID = 808080
	rememberRuntimeFinalizationRetry(roomID)
	t.Cleanup(func() { forgetRuntimeFinalization(roomID) })

	injected := errors.New("injected marker persistence failure")
	oldPersist := persistDurableRuntimeFinalizationForRuntimeState
	persistDurableRuntimeFinalizationForRuntimeState = func(int, int, uint64, bool, bool) error {
		return injected
	}
	t.Cleanup(func() { persistDurableRuntimeFinalizationForRuntimeState = oldPersist })

	if err := rememberRuntimeFinalizationMarker(roomID, runtimeFinalizationMarker{
		PID:        persistedPID,
		Generation: 12,
	}); !errors.Is(err, injected) {
		t.Fatalf("marker persistence error=%v, want injected failure", err)
	}
	if !runtimeFinalizationRetryIsPending(roomID) {
		t.Fatal("marker persistence failure cleared the in-memory retry intent")
	}
	var finalized, retryRequired int
	if err := db.DB.QueryRow(`
		SELECT finalized, retry_required
		FROM room_runtime_finalization
		WHERE room_id = ?
	`, roomID).Scan(&finalized, &retryRequired); err != nil {
		t.Fatalf("read durable retry marker: %v", err)
	}
	if finalized != 0 || retryRequired != 1 {
		t.Fatalf("durable retry marker changed after failed completed write: finalized=%d retry_required=%d", finalized, retryRequired)
	}
}

func TestRuntimeFinalizationPersistenceFailureDoesNotRepeatFinalizer(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	roomID := fixture.room.ID
	t.Cleanup(func() { forgetRuntimeFinalization(roomID) })

	var finalizeCalls atomic.Int32
	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error {
		finalizeCalls.Add(1)
		return nil
	}
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	injected := errors.New("injected marker persistence failure")
	oldPersist := persistDurableRuntimeFinalizationForRuntimeState
	persistDurableRuntimeFinalizationForRuntimeState = func(int, int, uint64, bool, bool) error {
		return injected
	}
	t.Cleanup(func() { persistDurableRuntimeFinalizationForRuntimeState = oldPersist })

	if err := finalizeRoomPlayerActivityOnce(roomID, 0); !errors.Is(err, injected) {
		t.Fatalf("first finalization error=%v, want injected persistence failure", err)
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("first finalization calls=%d, want 1", got)
	}
	if _, pending := runtimeFinalizationDurabilityPendingFor(roomID); !pending {
		t.Fatal("failed durable marker write was not retained for retry")
	}

	persistDurableRuntimeFinalizationForRuntimeState = oldPersist
	if err := finalizeRoomPlayerActivityOnce(roomID, 0); err != nil {
		t.Fatalf("retry after restoring marker persistence: %v", err)
	}
	if got := finalizeCalls.Load(); got != 1 {
		t.Fatalf("durable marker retry repeated player finalization: calls=%d, want 1", got)
	}
	var finalized, retryRequired, pid int
	if err := db.DB.QueryRow(`
		SELECT finalized, retry_required, pid
		FROM room_runtime_finalization
		WHERE room_id = ?
	`, roomID).Scan(&finalized, &retryRequired, &pid); err != nil {
		t.Fatalf("read recovered durable marker: %v", err)
	}
	if finalized != 1 || retryRequired != 0 || pid != 0 {
		t.Fatalf("recovered durable marker=%d/%d pid=%d, want finalized=1 retry_required=0 pid=0", finalized, retryRequired, pid)
	}
}

func TestRuntimeFinalizationRetryIntentSurvivesDurableClearFailure(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	roomID := fixture.room.ID
	if err := rememberRuntimeFinalizationRetry(roomID); err != nil {
		t.Fatalf("seed durable retry intent: %v", err)
	}

	injected := errors.New("injected durable retry clear failure")
	oldClear := clearDurableRuntimeFinalizationRetryForRuntimeState
	clearDurableRuntimeFinalizationRetryForRuntimeState = func(int) error { return injected }
	if err := forgetRuntimeFinalizationRetry(roomID); !errors.Is(err, injected) {
		t.Fatalf("retry clear error=%v, want injected failure", err)
	}
	if !runtimeFinalizationRetryIsPending(roomID) {
		t.Fatal("durable retry clear failure dropped the in-memory retry intent")
	}

	clearDurableRuntimeFinalizationRetryForRuntimeState = oldClear
	if err := forgetRuntimeFinalizationRetry(roomID); err != nil {
		t.Fatalf("retry clear after restoring persistence: %v", err)
	}
	if runtimeFinalizationRetryIsPending(roomID) {
		t.Fatal("retry intent remained after durable clear succeeded")
	}
	var markerCount int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM room_runtime_finalization WHERE room_id = ?`, roomID).Scan(&markerCount); err != nil {
		t.Fatalf("count cleared retry marker: %v", err)
	}
	if markerCount != 0 {
		t.Fatalf("durable retry marker remained after clear: %d", markerCount)
	}
	t.Cleanup(func() {
		clearDurableRuntimeFinalizationRetryForRuntimeState = oldClear
		_ = forgetRuntimeFinalization(roomID)
	})
}

func TestRuntimeFinalizationInvalidationBlocksStaleDurableMarkerWhenDeleteFails(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	roomID := fixture.room.ID
	const stalePID = 919191
	if err := rememberRuntimeFinalizationMarker(roomID, runtimeFinalizationMarker{PID: stalePID, Generation: 7}); err != nil {
		t.Fatalf("seed durable completed marker: %v", err)
	}

	injected := errors.New("injected durable marker delete failure")
	oldDelete := deleteDurableRuntimeFinalizationForRuntimeState
	deleteDurableRuntimeFinalizationForRuntimeState = func(int) error { return injected }
	if err := forgetRuntimeFinalization(roomID); !errors.Is(err, injected) {
		t.Fatalf("marker invalidation error=%v, want injected failure", err)
	}
	if runtimeFinalizationWasCompleted(roomID, stalePID) {
		t.Fatal("failed marker invalidation still exposed the stale in-memory/durable marker")
	}
	if runtimeFinalizationWasCompletedForStoppedRoom(roomID) {
		t.Fatal("failed marker invalidation allowed stale stopped-room marker reuse")
	}

	deleteDurableRuntimeFinalizationForRuntimeState = oldDelete
	if err := forgetRuntimeFinalization(roomID); err != nil {
		t.Fatalf("marker invalidation after restoring persistence: %v", err)
	}
	var markerCount int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM room_runtime_finalization WHERE room_id = ?`, roomID).Scan(&markerCount); err != nil {
		t.Fatalf("count deleted runtime marker: %v", err)
	}
	if markerCount != 0 {
		t.Fatalf("durable marker remained after invalidation retry: %d", markerCount)
	}
	t.Cleanup(func() {
		deleteDurableRuntimeFinalizationForRuntimeState = oldDelete
		_ = forgetRuntimeFinalization(roomID)
	})
}

func TestStoppedRuntimeMarkerPersistenceFailureIsNotRetriedTwiceInOneCall(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	roomID := fixture.room.ID
	const stalePID = 919192
	if err := persistDurableRuntimeFinalization(roomID, stalePID, 8, true, false); err != nil {
		t.Fatalf("seed durable stopped marker: %v", err)
	}
	runtimeFinalizationPending.Lock()
	delete(runtimeFinalizationPending.byRoom, roomID)
	runtimeFinalizationPending.Unlock()
	t.Cleanup(func() { _ = forgetRuntimeFinalization(roomID) })

	injected := errors.New("injected normalization persistence failure")
	var persistCalls atomic.Int32
	oldPersist := persistDurableRuntimeFinalizationForRuntimeState
	persistDurableRuntimeFinalizationForRuntimeState = func(int, int, uint64, bool, bool) error {
		persistCalls.Add(1)
		return injected
	}
	defer func() { persistDurableRuntimeFinalizationForRuntimeState = oldPersist }()

	if err := finalizeRoomPlayerActivityOnce(roomID, 0); err != nil {
		t.Fatalf("first stopped marker normalization: %v", err)
	}
	if got := persistCalls.Load(); got != 1 {
		t.Fatalf("first stopped normalization persistence attempts=%d, want 1", got)
	}
	if err := finalizeRoomPlayerActivityOnce(roomID, 0); err != nil {
		t.Fatalf("second stopped marker normalization: %v", err)
	}
	if got := persistCalls.Load(); got != 2 {
		t.Fatalf("second lifecycle call persistence attempts=%d, want 2 total", got)
	}
}

func TestStalePreparingWatcherCannotPromoteOrClearNewGeneration(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	process := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	pid := process.GetPID()
	if err := fixture.store.UpdateStatus(fixture.room.ID, "preparing", pid); err != nil {
		t.Fatalf("persist preparing runtime state: %v", err)
	}

	oldGeneration := markRoomPreparing(fixture.room.ID, pid)
	newGeneration := markRoomPreparing(fixture.room.ID, pid)
	t.Cleanup(func() { clearRoomPreparing(fixture.room.ID) })
	if oldGeneration.Generation == newGeneration.Generation {
		t.Fatalf("preparing generations were reused: old=%#v new=%#v", oldGeneration, newGeneration)
	}

	var completionBroadcasts atomic.Int32
	if promotePreparingRoomToRunningWith(fixture.room.ID, oldGeneration, func() {
		completionBroadcasts.Add(1)
	}) {
		t.Fatal("stale watcher promoted the new preparing generation")
	}
	if got := completionBroadcasts.Load(); got != 0 {
		t.Fatalf("stale watcher emitted %d completion messages", got)
	}
	if settlePreparingRoomWatch(fixture.room.ID, oldGeneration) {
		t.Fatal("stale watcher settled the new preparing generation")
	}
	if !isExpectedRoomPreparation(fixture.room.ID, newGeneration) {
		t.Fatal("stale watcher cleared the new preparing generation")
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil || room.Status != "preparing" || room.PID != pid {
		t.Fatalf("stale watcher changed persisted state: room=%#v err=%v", room, err)
	}

	if !promotePreparingRoomToRunningWith(fixture.room.ID, newGeneration, func() {
		completionBroadcasts.Add(1)
	}) {
		t.Fatal("current watcher did not promote its preparing generation")
	}
	if got := completionBroadcasts.Load(); got != 1 {
		t.Fatalf("current watcher emitted %d completion messages, want 1", got)
	}
	if isRoomPreparing(fixture.room.ID) {
		t.Fatal("current watcher left preparing state tracked after promotion")
	}
	room, err = fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil || room.Status != "running" || room.PID != pid {
		t.Fatalf("current watcher did not persist running state: room=%#v err=%v", room, err)
	}
}

func TestPreparingProgressBroadcastRequiresCurrentGenerationAndRuntime(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	process := startRoomRuntimePIDMismatchHelper(t, fixture.room.ID)
	pid := process.GetPID()
	if err := fixture.store.UpdateStatus(fixture.room.ID, "preparing", pid); err != nil {
		t.Fatalf("persist preparing runtime state: %v", err)
	}

	oldGeneration := markRoomPreparing(fixture.room.ID, pid)
	newGeneration := markRoomPreparing(fixture.room.ID, pid)
	t.Cleanup(func() { clearRoomPreparing(fixture.room.ID) })
	var broadcasts atomic.Int32
	broadcast := func([]byte) { broadcasts.Add(1) }

	if broadcastPreparingRoomProgressWith(fixture.room.ID, oldGeneration, []byte("old"), broadcast) {
		t.Fatal("stale watcher broadcast progress for the new generation")
	}
	if got := broadcasts.Load(); got != 0 {
		t.Fatalf("stale watcher emitted %d progress messages", got)
	}
	if !broadcastPreparingRoomProgressWith(fixture.room.ID, newGeneration, []byte("current"), broadcast) {
		t.Fatal("current watcher could not broadcast progress")
	}
	if got := broadcasts.Load(); got != 1 {
		t.Fatalf("current watcher emitted %d progress messages, want 1", got)
	}

	if err := fixture.store.Delete(fixture.room.ID); err != nil {
		t.Fatalf("delete preparing room: %v", err)
	}
	if broadcastPreparingRoomProgressWith(fixture.room.ID, newGeneration, []byte("deleted"), broadcast) {
		t.Fatal("watcher broadcast progress after its room row was deleted")
	}
	if got := broadcasts.Load(); got != 1 {
		t.Fatalf("deleted-room watcher changed broadcast count to %d", got)
	}
}

func TestPreparingWatcherOpenFailureClearsOnlyItsGeneration(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	openFailure := func(string) (*os.File, error) {
		return nil, errors.New("injected progress log open failure")
	}

	current := markRoomPreparing(fixture.room.ID, 610001)
	captureWorldGenerationProgressWithOpen(fixture.room.ID, "missing.log", "vanilla", current, openFailure, 0)
	if isExpectedRoomPreparation(fixture.room.ID, current) {
		t.Fatal("open failure left the current preparing token tracked")
	}

	oldGeneration := markRoomPreparing(fixture.room.ID, 610002)
	newGeneration := markRoomPreparing(fixture.room.ID, 610003)
	t.Cleanup(func() { clearRoomPreparing(fixture.room.ID) })
	captureWorldGenerationProgressWithOpen(fixture.room.ID, "missing.log", "vanilla", oldGeneration, openFailure, 0)
	if !isExpectedRoomPreparation(fixture.room.ID, newGeneration) {
		t.Fatal("old watcher's open failure cleared the new preparing token")
	}
}

func waitForRoomRuntimeContract(t *testing.T, timeout time.Duration, condition func() bool, description string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}
