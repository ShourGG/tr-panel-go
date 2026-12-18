package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/storage"
	"terraria-panel/utils"
)

type roomPreparingExpectation struct {
	PID        int
	Generation uint64
}

type roomPreparingTracker struct {
	mu             sync.RWMutex
	roomIDs        map[int]roomPreparingExpectation
	nextGeneration uint64
}

var preparingRooms = &roomPreparingTracker{
	roomIDs: make(map[int]roomPreparingExpectation),
}

var roomReadyKeywords = []string{
	"服务器已启动",
	"server started",
	"listening on port",
	"type 'help' for a list of commands",
}

var finalizeRoomPlayerActivityForRuntimeState = finalizeRoomPlayerActivity

var errRoomRuntimeIdentityChanged = errors.New("房间运行身份已变化，拒绝覆盖新 generation")

type runtimeFinalizationMarker struct {
	PID        int
	Generation uint64
}

// runtimeFinalizationPending remembers a successful player/session finalizer
// while the following room-status write is still retryable. The finalizer and
// room status update use separate storage operations, so a transient
// UpdateStatus failure otherwise causes every runtime poll to run the
// finalizer again for the same dead persisted process. PID alone is not an
// identity: an exited registry entry can be replaced by a new process that
// receives the same numeric PID. Capture the process generation whenever the
// local registry has one, and refuse to reuse a marker for a different
// generation.
var runtimeFinalizationPending = struct {
	sync.Mutex
	byRoom map[int]runtimeFinalizationMarker
}{
	byRoom: make(map[int]runtimeFinalizationMarker),
}

// runtimeFinalizationDurabilityPending records a successful in-memory
// finalizer whose durable receipt could not be written. It is deliberately
// separate from runtimeFinalizationRetryPending: the accounting work already
// ran, so a retry should first persist the receipt instead of running it again.
var runtimeFinalizationDurabilityPending = struct {
	sync.Mutex
	byRoom map[int]runtimeFinalizationMarker
}{
	byRoom: make(map[int]runtimeFinalizationMarker),
}

// runtimeFinalizationInvalidationPending is a fail-closed tombstone for a
// durable cleanup that could not be completed.  Without it, removing the
// in-memory marker and then losing the DELETE could let a stale durable row be
// loaded after a room ID is reused.  A successful new marker write clears the
// tombstone; until then durable rows are ignored for this room ID.
var runtimeFinalizationInvalidationPending = struct {
	sync.Mutex
	byRoom map[int]struct{}
}{
	byRoom: make(map[int]struct{}),
}

func rememberRuntimeFinalizationDurabilityPending(roomID int, marker runtimeFinalizationMarker) {
	if roomID <= 0 {
		return
	}
	runtimeFinalizationDurabilityPending.Lock()
	runtimeFinalizationDurabilityPending.byRoom[roomID] = marker
	runtimeFinalizationDurabilityPending.Unlock()
}

func runtimeFinalizationDurabilityPendingFor(roomID int) (runtimeFinalizationMarker, bool) {
	if roomID <= 0 {
		return runtimeFinalizationMarker{}, false
	}
	runtimeFinalizationDurabilityPending.Lock()
	marker, exists := runtimeFinalizationDurabilityPending.byRoom[roomID]
	runtimeFinalizationDurabilityPending.Unlock()
	return marker, exists
}

func forgetRuntimeFinalizationDurabilityPending(roomID int) {
	if roomID <= 0 {
		return
	}
	runtimeFinalizationDurabilityPending.Lock()
	delete(runtimeFinalizationDurabilityPending.byRoom, roomID)
	runtimeFinalizationDurabilityPending.Unlock()
}

func rememberRuntimeFinalizationInvalidation(roomID int) {
	if roomID <= 0 {
		return
	}
	runtimeFinalizationInvalidationPending.Lock()
	runtimeFinalizationInvalidationPending.byRoom[roomID] = struct{}{}
	runtimeFinalizationInvalidationPending.Unlock()
}

func runtimeFinalizationInvalidationIsPending(roomID int) bool {
	if roomID <= 0 {
		return false
	}
	runtimeFinalizationInvalidationPending.Lock()
	_, exists := runtimeFinalizationInvalidationPending.byRoom[roomID]
	runtimeFinalizationInvalidationPending.Unlock()
	return exists
}

func forgetRuntimeFinalizationInvalidation(roomID int) {
	if roomID <= 0 {
		return
	}
	runtimeFinalizationInvalidationPending.Lock()
	delete(runtimeFinalizationInvalidationPending.byRoom, roomID)
	runtimeFinalizationInvalidationPending.Unlock()
}

func isSoftRuntimeFinalizationPersistenceError(err error) bool {
	return errors.Is(err, errRuntimeFinalizationPersistenceUnavailable)
}

// retryRuntimeFinalizationDurability retries only the durable receipt. This
// closes the marker write failure window without repeating player/session
// accounting side effects.
func retryRuntimeFinalizationDurability(roomID int) error {
	marker, pending := runtimeFinalizationDurabilityPendingFor(roomID)
	if !pending {
		return nil
	}
	if err := persistDurableRuntimeFinalizationForRuntimeState(roomID, marker.PID, marker.Generation, true, false); err != nil {
		if isSoftRuntimeFinalizationPersistenceError(err) {
			return nil
		}
		return fmt.Errorf("持久化房间 %d 收尾 marker 失败: %w", roomID, err)
	}
	forgetRuntimeFinalizationDurabilityPending(roomID)
	forgetRuntimeFinalizationRetryMemory(roomID)
	forgetRuntimeFinalizationInvalidation(roomID)
	return nil
}

// runtimeFinalizationRetryPending is intentionally separate from the
// successful-generation marker above. A stopped/PID=0 row is a normal steady
// state and must not cause a runtime read (for example GET /rooms) to run the
// player finalizer. Only an explicit stop/delete/restart path that actually
// observed a finalizer failure marks the row for a same-process retry.
var runtimeFinalizationRetryPending = struct {
	sync.Mutex
	byRoom map[int]struct{}
}{
	byRoom: make(map[int]struct{}),
}

func rememberRuntimeFinalizationRetry(roomID int) error {
	if roomID <= 0 {
		return nil
	}
	runtimeFinalizationRetryPending.Lock()
	runtimeFinalizationRetryPending.byRoom[roomID] = struct{}{}
	runtimeFinalizationRetryPending.Unlock()
	if err := markDurableRuntimeFinalizationRetry(roomID); err != nil && !isSoftRuntimeFinalizationPersistenceError(err) {
		return err
	}
	return nil
}

func runtimeFinalizationRetryIsPending(roomID int) bool {
	pending, err := runtimeFinalizationRetryIsPendingWithError(roomID)
	if err != nil && !isSoftRuntimeFinalizationPersistenceError(err) {
		log.Printf("[WARN] 读取房间 %d 收尾重试 marker 失败: %v", roomID, err)
	}
	return pending
}

func runtimeFinalizationRetryIsPendingWithError(roomID int) (bool, error) {
	if roomID <= 0 {
		return false, nil
	}
	if runtimeFinalizationInvalidationIsPending(roomID) {
		return false, nil
	}
	runtimeFinalizationRetryPending.Lock()
	_, exists := runtimeFinalizationRetryPending.byRoom[roomID]
	runtimeFinalizationRetryPending.Unlock()
	if exists {
		return true, nil
	}
	marker, durableExists, err := loadDurableRuntimeFinalizationForRuntimeState(roomID)
	if err != nil {
		if isSoftRuntimeFinalizationPersistenceError(err) {
			return false, nil
		}
		return false, err
	}
	return durableExists && marker.RetryRequired, nil
}

func forgetRuntimeFinalizationRetryMemory(roomID int) {
	if roomID <= 0 {
		return
	}
	runtimeFinalizationRetryPending.Lock()
	delete(runtimeFinalizationRetryPending.byRoom, roomID)
	runtimeFinalizationRetryPending.Unlock()
}

func forgetRuntimeFinalizationRetry(roomID int) error {
	if roomID <= 0 {
		return nil
	}
	if err := clearDurableRuntimeFinalizationRetryForRuntimeState(roomID); err != nil {
		if !isSoftRuntimeFinalizationPersistenceError(err) {
			// Keep the in-memory intent until the durable clear succeeds. A
			// transient SQLite error must not turn a known retry into a silent
			// success on the next lifecycle poll.
			return err
		}
	}
	forgetRuntimeFinalizationRetryMemory(roomID)
	return nil
}

func rememberRuntimeFinalization(roomID, pid int) error {
	return rememberRuntimeFinalizationWithIdentity(roomID, pid, 0)
}

func rememberRuntimeFinalizationWithIdentity(roomID, pid int, generation uint64) error {
	if roomID <= 0 {
		return nil
	}
	marker := runtimeFinalizationMarker{PID: pid}
	if generation != 0 {
		marker.Generation = generation
	} else if process, exists := utils.GetProcess(roomID); exists && process != nil && process.GetPID() == pid {
		marker.Generation = process.Generation()
	}
	return rememberRuntimeFinalizationMarker(roomID, marker)
}

func rememberRuntimeFinalizationMarker(roomID int, marker runtimeFinalizationMarker) error {
	if roomID <= 0 {
		return nil
	}
	runtimeFinalizationPending.Lock()
	runtimeFinalizationPending.byRoom[roomID] = marker
	runtimeFinalizationPending.Unlock()
	if err := persistDurableRuntimeFinalizationForRuntimeState(roomID, marker.PID, marker.Generation, true, false); err != nil {
		rememberRuntimeFinalizationDurabilityPending(roomID, marker)
		if !isSoftRuntimeFinalizationPersistenceError(err) {
			return fmt.Errorf("持久化房间 %d 收尾 marker 失败: %w", roomID, err)
		}
		return nil
	}
	forgetRuntimeFinalizationDurabilityPending(roomID)
	forgetRuntimeFinalizationInvalidation(roomID)
	// A retry intent may only be cleared after the completed receipt is
	// durable. If the marker write failed above, it remains visible in memory
	// and is retried by finalizeRoomPlayerActivityOnce.
	forgetRuntimeFinalizationRetryMemory(roomID)
	return nil
}

func runtimeFinalizationMarkerForRoom(roomID int) (runtimeFinalizationMarker, bool, error) {
	if roomID <= 0 {
		return runtimeFinalizationMarker{}, false, nil
	}
	runtimeFinalizationPending.Lock()
	marker, exists := runtimeFinalizationPending.byRoom[roomID]
	runtimeFinalizationPending.Unlock()
	if exists {
		return marker, true, nil
	}
	if runtimeFinalizationInvalidationIsPending(roomID) {
		return runtimeFinalizationMarker{}, false, nil
	}
	durable, durableExists, err := loadDurableRuntimeFinalizationForRuntimeState(roomID)
	if err != nil {
		if isSoftRuntimeFinalizationPersistenceError(err) {
			return runtimeFinalizationMarker{}, false, nil
		}
		return runtimeFinalizationMarker{}, false, err
	}
	if !durableExists || !durable.Finalized {
		return runtimeFinalizationMarker{}, false, nil
	}
	return runtimeFinalizationMarker{PID: durable.PID, Generation: durable.Generation}, true, nil
}

func runtimeFinalizationWasCompleted(roomID, pid int) bool {
	completed, err := runtimeFinalizationWasCompletedWithError(roomID, pid)
	if err != nil && !isSoftRuntimeFinalizationPersistenceError(err) {
		log.Printf("[WARN] 读取房间 %d 收尾完成 marker 失败: %v", roomID, err)
	}
	return completed
}

func runtimeFinalizationWasCompletedWithError(roomID, pid int) (bool, error) {
	return runtimeFinalizationWasCompletedWithIdentityError(roomID, pid, 0, false)
}

func runtimeFinalizationWasCompletedWithIdentityError(roomID, pid int, generation uint64, enforceGeneration bool) (bool, error) {
	marker, exists, err := runtimeFinalizationMarkerForRoom(roomID)
	if err != nil {
		return false, err
	}
	if !exists || marker.PID != pid || (enforceGeneration && marker.Generation != generation) {
		return false, nil
	}

	// A marker with no local generation belongs to a persisted process that was
	// not present in this process registry. If a matching registry entry appears
	// later, it is a newly observed generation and must not inherit the old
	// finalization decision. When a generation is known, require the registry
	// entry (if still retained after exit) to carry the same generation.
	if process, exists := utils.GetProcess(roomID); exists && process != nil {
		if process.GetPID() != marker.PID || marker.Generation == 0 || process.Generation() != marker.Generation {
			return false, nil
		}
	}
	return true, nil
}

// runtimeFinalizationWasCompletedForStoppedRoom is used by explicit
// STOP/RESTART/DELETE paths after they have persisted PID=0. A runtime watcher
// may have recorded the same successful finalizer against the old positive PID
// just before the lifecycle writer took the room lock. Once no live registry
// process remains, that marker is still the valid result for the stopped room;
// normalize it to PID=0 so a retry does not run the finalizer again.
func runtimeFinalizationWasCompletedForStoppedRoom(roomID int) bool {
	completed, err := runtimeFinalizationWasCompletedForStoppedRoomWithError(roomID)
	if err != nil && !isSoftRuntimeFinalizationPersistenceError(err) {
		log.Printf("[WARN] 读取房间 %d 停止态收尾 marker 失败: %v", roomID, err)
	}
	return completed
}

func runtimeFinalizationWasCompletedForStoppedRoomWithError(roomID int) (bool, error) {
	if roomID <= 0 {
		return false, nil
	}

	// Resolve the marker before normalizing it to PID=0. A stopped room may
	// still have an exited registry entry, and that entry is useful evidence
	// only when it is the exact process generation that produced the marker.
	// Merely observing any dead entry for the room is not sufficient: after a
	// room-ID reuse it could otherwise suppress finalization for the new room.
	marker, exists, err := runtimeFinalizationMarkerForRoom(roomID)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}

	process, processExists := utils.GetProcess(roomID)
	if processExists && process != nil {
		if process.IsRunning() {
			return false, nil
		}
		if marker.PID > 0 && (process.GetPID() != marker.PID ||
			marker.Generation == 0 || process.Generation() != marker.Generation) {
			return false, nil
		}
		if marker.PID == 0 && marker.Generation != 0 {
			return false, nil
		}
	}
	// Once a prior call has already normalized the marker to the stopped
	// identity, leave the persistence retry to finalizeRoomPlayerActivityOnce.
	// Repeating the write here would turn one transient SQLite failure into an
	// unbounded pair of writes on every runtime poll.
	if marker.PID == 0 && marker.Generation == 0 {
		return true, nil
	}

	// A service restart loses the in-memory marker, but a durable marker from a
	// completed prior generation still proves that stopped-room finalization was
	// already applied. Normalize it to PID=0 before returning so later retries
	// use the same stopped-room identity.
	marker.PID = 0
	marker.Generation = 0
	runtimeFinalizationPending.Lock()
	runtimeFinalizationPending.byRoom[roomID] = marker
	runtimeFinalizationPending.Unlock()
	if err := persistDurableRuntimeFinalizationForRuntimeState(roomID, marker.PID, marker.Generation, true, false); err != nil {
		rememberRuntimeFinalizationDurabilityPending(roomID, marker)
	} else {
		forgetRuntimeFinalizationDurabilityPending(roomID)
	}
	return true, nil
}

func forgetRuntimeFinalization(roomID int) error {
	if roomID <= 0 {
		return nil
	}
	runtimeFinalizationPending.Lock()
	delete(runtimeFinalizationPending.byRoom, roomID)
	runtimeFinalizationPending.Unlock()
	forgetRuntimeFinalizationDurabilityPending(roomID)
	forgetRuntimeFinalizationRetryMemory(roomID)
	if err := deleteDurableRuntimeFinalizationForRuntimeState(roomID); err != nil {
		if isSoftRuntimeFinalizationPersistenceError(err) {
			forgetRuntimeFinalizationInvalidation(roomID)
			return nil
		}
		rememberRuntimeFinalizationInvalidation(roomID)
		return err
	}
	forgetRuntimeFinalizationInvalidation(roomID)
	return nil
}

// forgetRuntimeFinalizationForIdentity removes a receipt when either part of
// the persisted runtime identity changes. The generation is compared even
// when it is zero: a stopped room (PID=0/generation=0) must not inherit a
// receipt left by a previous generation.
func forgetRuntimeFinalizationForIdentity(roomID, pid int, generation uint64, compareGeneration bool) error {
	if roomID <= 0 {
		return nil
	}
	var cleanupErr error
	deleteMarker := false
	runtimeFinalizationPending.Lock()
	if marker, exists := runtimeFinalizationPending.byRoom[roomID]; exists &&
		(marker.PID != pid || (compareGeneration && marker.Generation != generation)) {
		delete(runtimeFinalizationPending.byRoom, roomID)
		deleteMarker = true
	}
	runtimeFinalizationPending.Unlock()
	if marker, exists := runtimeFinalizationDurabilityPendingFor(roomID); exists &&
		(marker.PID != pid || (compareGeneration && marker.Generation != generation)) {
		forgetRuntimeFinalizationDurabilityPending(roomID)
	}
	if !deleteMarker {
		marker, exists, err := loadDurableRuntimeFinalizationForRuntimeState(roomID)
		if err != nil && !isSoftRuntimeFinalizationPersistenceError(err) {
			return fmt.Errorf("读取房间 %d 旧 runtime marker 失败: %w", roomID, err)
		}
		if exists && marker.Finalized && marker.PID != pid {
			deleteMarker = true
		} else if exists && marker.Finalized && compareGeneration && marker.Generation != generation {
			deleteMarker = true
		}
	}
	if deleteMarker {
		if err := deleteDurableRuntimeFinalizationForRuntimeState(roomID); err != nil {
			if isSoftRuntimeFinalizationPersistenceError(err) {
				forgetRuntimeFinalizationInvalidation(roomID)
			} else {
				rememberRuntimeFinalizationInvalidation(roomID)
				log.Printf("[WARN] 房间 %d 旧 runtime marker 清理待重试: %v", roomID, err)
				cleanupErr = errors.Join(cleanupErr, fmt.Errorf("清理房间 %d 旧 runtime marker 失败: %w", roomID, err))
			}
		} else {
			forgetRuntimeFinalizationInvalidation(roomID)
		}
	}
	if pid != 0 {
		if err := forgetRuntimeFinalizationRetry(roomID); err != nil && !isSoftRuntimeFinalizationPersistenceError(err) {
			rememberRuntimeFinalizationInvalidation(roomID)
			log.Printf("[WARN] 房间 %d 旧 runtime 重试 marker 清理待重试: %v", roomID, err)
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("清理房间 %d 旧 runtime 重试 marker 失败: %w", roomID, err))
		}
	}
	return cleanupErr
}

func forgetRuntimeFinalizationIfIdentityChanged(roomID, pid int, generation uint64) error {
	return forgetRuntimeFinalizationForIdentity(roomID, pid, generation, true)
}

// forgetRuntimeFinalizationIfPIDChanged is retained for package-local callers
// that only have the legacy PID identity. New runtime reconciliation passes the
// persisted generation through forgetRuntimeFinalizationIfIdentityChanged.
func forgetRuntimeFinalizationIfPIDChanged(roomID, pid int) error {
	return forgetRuntimeFinalizationForIdentity(roomID, pid, 0, false)
}

func markRoomPreparing(roomID, pid int) roomPreparingExpectation {
	preparingRooms.mu.Lock()
	defer preparingRooms.mu.Unlock()
	preparingRooms.nextGeneration++
	expected := roomPreparingExpectation{
		PID:        pid,
		Generation: preparingRooms.nextGeneration,
	}
	preparingRooms.roomIDs[roomID] = expected
	return expected
}

func clearRoomPreparing(roomID int) {
	preparingRooms.mu.Lock()
	defer preparingRooms.mu.Unlock()
	delete(preparingRooms.roomIDs, roomID)
}

func clearRoomPreparingIfExpected(roomID int, expected roomPreparingExpectation) bool {
	preparingRooms.mu.Lock()
	defer preparingRooms.mu.Unlock()
	if current, exists := preparingRooms.roomIDs[roomID]; !exists || current != expected {
		return false
	}
	delete(preparingRooms.roomIDs, roomID)
	return true
}

func isRoomPreparing(roomID int) bool {
	preparingRooms.mu.RLock()
	defer preparingRooms.mu.RUnlock()
	_, exists := preparingRooms.roomIDs[roomID]
	return exists
}

func isExpectedRoomPreparation(roomID int, expected roomPreparingExpectation) bool {
	preparingRooms.mu.RLock()
	defer preparingRooms.mu.RUnlock()
	current, exists := preparingRooms.roomIDs[roomID]
	return exists && current == expected
}

func isRoomPreparingPID(roomID, pid int) bool {
	preparingRooms.mu.RLock()
	defer preparingRooms.mu.RUnlock()
	current, exists := preparingRooms.roomIDs[roomID]
	return exists && current.PID == pid
}

func isRoomActiveStatus(status string) bool {
	return status == "running" || status == "preparing"
}

func containsAnyKeyword(line string, keywords []string) bool {
	lowerLine := strings.ToLower(line)
	for _, keyword := range keywords {
		if strings.Contains(lowerLine, strings.ToLower(keyword)) {
			return true
		}
	}
	return false
}

func promotePreparingRoomToRunning(roomID int, expected roomPreparingExpectation) bool {
	return promotePreparingRoomToRunningWith(roomID, expected, nil)
}

func promotePreparingRoomToRunningWith(roomID int, expected roomPreparingExpectation, onPromoted func()) bool {
	unlock, lockErr := roomcoord.Default.AcquireLifecycle(roomID)
	if lockErr != nil {
		log.Printf("[WARN] 房间 %d 准备状态切换无法获取 lifecycle lock: %v", roomID, lockErr)
		return false
	}
	defer unlock()
	return promotePreparingRoomToRunningLocked(roomID, expected, onPromoted)
}

func currentPreparingRoomRuntimeLocked(roomID int, expected roomPreparingExpectation) bool {
	if expected.PID <= 0 || !isExpectedRoomPreparation(roomID, expected) || roomStorage == nil {
		return false
	}

	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		log.Printf("[WARN] 房间 %d 准备状态切换前重读失败: %v", roomID, err)
		return false
	}
	if room == nil || room.Status != "preparing" || room.PID != expected.PID {
		return false
	}

	process, exists := utils.GetProcess(roomID)
	if !exists || process == nil || !process.IsRunning() || process.GetPID() != expected.PID {
		return false
	}
	if room.ProcessGeneration != 0 && process.Generation() != room.ProcessGeneration {
		return false
	}
	return true
}

func broadcastPreparingRoomProgressWith(roomID int, expected roomPreparingExpectation, message []byte, broadcast func([]byte)) bool {
	unlock, lockErr := roomcoord.Default.AcquireLifecycle(roomID)
	if lockErr != nil {
		log.Printf("[WARN] 房间 %d 准备进度广播无法获取 lifecycle lock: %v", roomID, lockErr)
		return false
	}
	defer unlock()
	if broadcast == nil || !currentPreparingRoomRuntimeLocked(roomID, expected) {
		return false
	}
	broadcast(message)
	return true
}

func promotePreparingRoomToRunningLocked(roomID int, expected roomPreparingExpectation, onPromoted func()) bool {
	if !currentPreparingRoomRuntimeLocked(roomID, expected) {
		return false
	}
	room, err := roomStorage.GetByID(roomID)
	if err != nil || room == nil {
		if err != nil {
			log.Printf("[WARN] 房间 %d 准备状态切换时重读失败: %v", roomID, err)
		}
		return false
	}
	process, exists := utils.GetProcess(roomID)
	if !exists || process == nil || !process.IsRunning() || process.GetPID() != expected.PID {
		return false
	}
	if room.ProcessGeneration != 0 && room.ProcessGeneration != process.Generation() {
		return false
	}
	updated, err := updateRoomStatusIfCurrentWithRuntimeIdentity(
		roomID, room.Status, room.PID, room.ProcessGeneration,
		"running", expected.PID, process.Generation(),
	)
	if err != nil {
		log.Printf("[WARN] 房间 %d 准备状态切换保存失败: %v", roomID, err)
		return false
	}
	if !updated {
		return false
	}
	if onPromoted != nil {
		onPromoted()
	}
	return clearRoomPreparingIfExpected(roomID, expected)
}

func clearPreparingRoomWatch(roomID int, expected roomPreparingExpectation) bool {
	unlock, lockErr := roomcoord.Default.AcquireLifecycle(roomID)
	if lockErr != nil {
		log.Printf("[WARN] 房间 %d 准备 watcher 清理无法获取 lifecycle lock: %v", roomID, lockErr)
		return false
	}
	defer unlock()
	return clearRoomPreparingIfExpected(roomID, expected)
}

// settlePreparingRoomWatch applies the watcher's timeout/error fallback only
// when the same process generation is still current. Lifecycle serialization
// keeps this background writer ordered against stop, restart, and DELETE.
func settlePreparingRoomWatch(roomID int, expected roomPreparingExpectation) bool {
	unlock, lockErr := roomcoord.Default.AcquireLifecycle(roomID)
	if lockErr != nil {
		log.Printf("[WARN] 房间 %d 准备 watcher 收尾无法获取 lifecycle lock: %v", roomID, lockErr)
		return false
	}
	defer unlock()
	if !isExpectedRoomPreparation(roomID, expected) {
		return false
	}
	if process, exists := utils.GetProcess(roomID); exists && process != nil && process.IsRunning() && process.GetPID() == expected.PID {
		return promotePreparingRoomToRunningLocked(roomID, expected, nil)
	}
	clearRoomPreparingIfExpected(roomID, expected)
	return false
}

type unregisteredRoomProcessError struct {
	RoomID int
	PID    int
	State  persistedRoomProcessState
	Cause  error
}

func (err *unregisteredRoomProcessError) Error() string {
	if err.Cause != nil {
		return fmt.Sprintf("房间 %d 的未注册持久化进程 PID %d 状态无法确认: %v", err.RoomID, err.PID, err.Cause)
	}
	return fmt.Sprintf("房间 %d 的未注册持久化进程 PID %d 仍然存活，无法确认进程身份", err.RoomID, err.PID)
}

func (err *unregisteredRoomProcessError) Unwrap() error {
	return err.Cause
}

// roomRuntimeRegistryMismatchError means the local process registry has a
// live process for this room, but its PID does not match the persisted room
// identity.  A dead persisted PID is not permission to adopt or stop an
// unrelated live registry entry.
type roomRuntimeRegistryMismatchError struct {
	RoomID              int
	PersistedPID        int
	PersistedGeneration uint64
	RegistryPID         int
	RegistryGeneration  uint64
}

func (err *roomRuntimeRegistryMismatchError) Error() string {
	if err == nil {
		return "房间运行 registry 身份不一致"
	}
	return fmt.Sprintf("房间 %d 的持久化运行身份 PID %d/generation %d 与 registry 运行进程 PID %d/generation %d 不一致，拒绝操作",
		err.RoomID, err.PersistedPID, err.PersistedGeneration, err.RegistryPID, err.RegistryGeneration)
}

func (err *roomRuntimeRegistryMismatchError) Unwrap() error {
	return errRoomRuntimeIdentityChanged
}

// inspectRoomRegistryProcess returns the currently registered process and its
// live state. A live entry is only compatible when its PID is exactly the
// persisted room PID; otherwise callers must fail closed before adopting,
// stopping, or publishing that process as the room runtime.
func inspectRoomRegistryProcess(room *models.Room) (*utils.Process, bool, error) {
	if room == nil {
		return nil, false, nil
	}
	process, exists := utils.GetProcess(room.ID)
	if !exists || process == nil {
		return nil, false, nil
	}
	running := process.IsRunning()
	generationMismatch := room.ProcessGeneration != 0 && process.Generation() != room.ProcessGeneration
	if running && (room.PID <= 0 || process.GetPID() != room.PID || generationMismatch) {
		return process, true, &roomRuntimeRegistryMismatchError{
			RoomID:              room.ID,
			PersistedPID:        room.PID,
			PersistedGeneration: room.ProcessGeneration,
			RegistryPID:         process.GetPID(),
			RegistryGeneration:  process.Generation(),
		}
	}
	return process, running, nil
}

// guardUnregisteredRoomProcess never assumes ownership of a PID that is not
// in this process's registry. A live PID may have been reused and an unknown
// result may be a permissions boundary, so both states fail closed.
func guardUnregisteredRoomProcess(room *models.Room) (persistedRoomProcessState, error) {
	if room == nil || room.PID <= 0 {
		_, _, registryErr := inspectRoomRegistryProcess(room)
		if registryErr != nil {
			return persistedRoomProcessNone, registryErr
		}
		return persistedRoomProcessNone, nil
	}
	// A registry entry that has already exited is not proof that the persisted
	// PID is still ours: the operating system may have recycled that number for
	// an unrelated process before the reaper removed the entry. Only a running
	// process object can take the fast path; stale entries must go through the
	// conservative host PID probe below.
	if process, running, registryErr := inspectRoomRegistryProcess(room); running && registryErr == nil && process != nil && process.GetPID() == room.PID {
		return persistedRoomProcessNone, nil
	}

	state, probeErr := probePersistedRoomProcess(room.PID)
	switch state {
	case persistedRoomProcessDead, persistedRoomProcessNone:
		// The persisted identity is gone, but a different live registry entry is
		// still not ours. Re-check after the probe so a process that became live
		// during the probe cannot be adopted by the caller.
		if _, _, registryErr := inspectRoomRegistryProcess(room); registryErr != nil {
			return state, registryErr
		}
		return state, nil
	case persistedRoomProcessAlive:
		return state, &unregisteredRoomProcessError{RoomID: room.ID, PID: room.PID, State: state}
	default:
		return persistedRoomProcessUnknown, &unregisteredRoomProcessError{
			RoomID: room.ID,
			PID:    room.PID,
			State:  persistedRoomProcessUnknown,
			Cause:  probeErr,
		}
	}
}

func normalizeUnregisteredDeadRoom(room *models.Room, state persistedRoomProcessState) error {
	if room == nil || (state != persistedRoomProcessDead && state != persistedRoomProcessNone) {
		return nil
	}
	// Preserve the old generation floor before the stopped-state CAS clears the
	// persisted identity.  On a panel restart the in-memory registry starts
	// empty; without this seed a recycled PID could receive generation 1 again
	// immediately after a dead persisted process is normalized.
	utils.SeedProcessGeneration(room.ID, room.ProcessGeneration)
	if room.Status == "stopped" && room.PID == 0 && room.ProcessGeneration == 0 {
		// A clean stopped row is a steady state. Only retry when an explicit
		// lifecycle operation recorded a failed finalizer after persisting this
		// stopped/PID=0 state; otherwise a read-only runtime sync must not mutate
		// player presence data.
		retryPending, retryErr := runtimeFinalizationRetryIsPendingWithError(room.ID)
		if retryErr != nil && !isSoftRuntimeFinalizationPersistenceError(retryErr) {
			return fmt.Errorf("读取房间 %d 收尾重试 marker 失败: %w", room.ID, retryErr)
		}
		if !retryPending {
			return nil
		}
		if err := finalizeRoomPlayerActivityOnce(room.ID, 0); err != nil {
			return fmt.Errorf("房间 %d 已停止状态的玩家会话收尾失败: %w", room.ID, err)
		}
		return nil
	}
	clearRoomPreparing(room.ID)
	// Finalization and the room status update are separate durability
	// operations. If the latter fails after the former commits, retain the
	// successful finalization decision for this persisted PID and retry only
	// the status write. Re-running the finalizer on every status poll would
	// make a transient storage failure look like repeated session/stat updates.
	if err := finalizeRoomPlayerActivityOnce(room.ID, room.PID, room.ProcessGeneration); err != nil {
		return fmt.Errorf("收尾已退出房间 %d 的玩家会话失败: %w", room.ID, err)
	}
	if roomStorage == nil {
		return fmt.Errorf("房间存储不可用")
	}
	updated, err := updateRoomStatusIfCurrentWithRuntimeIdentity(
		room.ID, room.Status, room.PID, room.ProcessGeneration, "stopped", 0, 0,
	)
	if err != nil {
		return fmt.Errorf("保存已退出房间 %d 的停止状态失败: %w", room.ID, err)
	}
	if !updated {
		// The row changed while the finalizer was running. Reload it so callers
		// cannot continue using the stale snapshot, and fail closed rather than
		// writing the old PID/status over a newer runtime generation.
		current, reloadErr := roomStorage.GetByID(room.ID)
		if reloadErr != nil {
			return fmt.Errorf("房间 %d 运行身份变化后重读失败: %w", room.ID, reloadErr)
		}
		if current == nil {
			cleanupErr := forgetRuntimeFinalization(room.ID)
			room.Status = "stopped"
			room.PID = 0
			room.ProcessGeneration = 0
			room.StartTime = nil
			if cleanupErr != nil {
				return fmt.Errorf("房间 %d 已删除，但 runtime marker 清理失败: %w", room.ID, cleanupErr)
			}
			return nil
		}
		*room = *current
		// Any identity change, including a recycled numeric PID with a
		// different persisted status, invalidates the old generation's marker.
		// The reloaded row may already carry a completion marker written by the
		// newer lifecycle writer, so cleanup must be conditional on the reloaded
		// identity instead of unconditionally deleting the room's marker.
		if cleanupErr := forgetRuntimeFinalizationForIdentity(room.ID, room.PID, room.ProcessGeneration, true); cleanupErr != nil {
			return errors.Join(errRoomRuntimeIdentityChanged,
				fmt.Errorf("房间 %d 运行身份变化后旧 runtime marker 清理失败: %w", room.ID, cleanupErr))
		}
		return errRoomRuntimeIdentityChanged
	}
	room.Status = "stopped"
	room.PID = 0
	room.ProcessGeneration = 0
	return nil
}

// updateRoomStatusWithRuntimeIdentity uses the strongest storage contract
// available. Lightweight test doubles and older integrations retain the
// original PID-only path, while SQLite's implementation rejects a non-zero
// generation when its migration has not completed.
func updateRoomStatusWithRuntimeIdentity(id int, status string, pid int, generation uint64) error {
	return updateRoomStatusWithRuntimeIdentityForStore(roomStorage, id, status, pid, generation)
}

func updateRoomStatusWithRuntimeIdentityForStore(store storage.RoomStorage, id int, status string, pid int, generation uint64) error {
	if store == nil {
		return fmt.Errorf("房间存储不可用")
	}
	if runtimeStorage, ok := store.(storage.RuntimeGenerationRoomStorage); ok {
		return runtimeStorage.UpdateStatusWithGeneration(id, status, pid, generation)
	}
	return store.UpdateStatus(id, status, pid)
}

func updateRoomStatusIfCurrentWithRuntimeIdentity(
	id int,
	expectedStatus string,
	expectedPID int,
	expectedGeneration uint64,
	status string,
	pid int,
	generation uint64,
) (bool, error) {
	return updateRoomStatusIfCurrentWithRuntimeIdentityForStore(
		roomStorage, id, expectedStatus, expectedPID, expectedGeneration, status, pid, generation,
	)
}

func updateRoomStatusIfCurrentWithRuntimeIdentityForStore(
	store storage.RoomStorage,
	id int,
	expectedStatus string,
	expectedPID int,
	expectedGeneration uint64,
	status string,
	pid int,
	generation uint64,
) (bool, error) {
	if store == nil {
		return false, fmt.Errorf("房间存储不可用")
	}
	if runtimeStorage, ok := store.(storage.RuntimeGenerationRoomStorage); ok {
		return runtimeStorage.UpdateStatusIfCurrentWithGeneration(
			id, expectedStatus, expectedPID, expectedGeneration, status, pid, generation,
		)
	}
	// Compatibility path for old fakes/third-party stores. They cannot prove a
	// generation, so retain the existing PID CAS behavior rather than breaking
	// their contract; production SQLite always implements the stronger method.
	return updateRoomStatusIfCurrentForStore(store, id, expectedStatus, expectedPID, status, pid)
}

// persistRoomStoppedState is the lifecycle-owned stopped transition. It
// compares the complete identity captured before shutdown, then normalizes the
// in-memory snapshot only after the conditional write succeeds.
func persistRoomStoppedState(room *models.Room) error {
	return persistRoomStoppedStateForStore(roomStorage, room)
}

func persistRoomStoppedStateForStore(store storage.RoomStorage, room *models.Room) error {
	if room == nil {
		return fmt.Errorf("房间对象为空")
	}
	updated, err := updateRoomStatusIfCurrentWithRuntimeIdentityForStore(
		store,
		room.ID, room.Status, room.PID, room.ProcessGeneration,
		"stopped", 0, 0,
	)
	if err != nil {
		return err
	}
	if !updated {
		return errRoomRuntimeIdentityChanged
	}
	room.Status = "stopped"
	room.PID = 0
	room.ProcessGeneration = 0
	room.StartTime = nil
	return nil
}

func updateRoomStatusIfCurrent(id int, expectedStatus string, expectedPID int, status string, pid int) (bool, error) {
	return updateRoomStatusIfCurrentForStore(roomStorage, id, expectedStatus, expectedPID, status, pid)
}

func updateRoomStatusIfCurrentForStore(store storage.RoomStorage, id int, expectedStatus string, expectedPID int, status string, pid int) (bool, error) {
	if store == nil {
		return false, fmt.Errorf("房间存储不可用")
	}
	if conditional, ok := store.(storage.ConditionalRoomStatusStorage); ok {
		return conditional.UpdateStatusIfCurrent(id, expectedStatus, expectedPID, status, pid)
	}

	// Compatibility path for test doubles and third-party stores that only
	// implement RoomStorage. Re-read before writing; the coordinator serializes
	// local lifecycle writers, and this check still prevents a known identity
	// mismatch from being overwritten.
	current, err := store.GetByID(id)
	if err != nil {
		return false, err
	}
	if current == nil || current.Status != expectedStatus || current.PID != expectedPID {
		return false, nil
	}
	if err := store.UpdateStatus(id, status, pid); err != nil {
		return false, err
	}
	return true, nil
}

func respondUnregisteredRoomProcess(c interface {
	JSON(code int, obj any)
}, err error) bool {
	var registryErr *roomRuntimeRegistryMismatchError
	if errors.As(err, &registryErr) {
		c.JSON(http.StatusConflict, gin.H{
			"success":             false,
			"code":                "ROOM_PROCESS_RECONCILIATION_REQUIRED",
			"message":             registryErr.Error(),
			"roomId":              registryErr.RoomID,
			"pid":                 registryErr.PersistedPID,
			"persistedGeneration": registryErr.PersistedGeneration,
			"probeState":          "identity-mismatch",
			"registryPid":         registryErr.RegistryPID,
			"registryGeneration":  registryErr.RegistryGeneration,
			"retryable":           true,
		})
		return true
	}
	var processErr *unregisteredRoomProcessError
	if !errors.As(err, &processErr) {
		return false
	}
	status := http.StatusConflict
	retryable := false
	if processErr.State == persistedRoomProcessUnknown {
		status = http.StatusServiceUnavailable
		retryable = true
	}
	c.JSON(status, gin.H{
		"success":    false,
		"code":       "ROOM_PROCESS_RECONCILIATION_REQUIRED",
		"message":    processErr.Error(),
		"roomId":     processErr.RoomID,
		"pid":        processErr.PID,
		"probeState": processErr.State.String(),
		"retryable":  retryable,
	})
	return true
}

func syncRoomRuntimeState(room *models.Room) bool {
	active, err := syncRoomRuntimeStateWithError(room)
	if err != nil {
		// GET /rooms and the system summary are read paths with a historical
		// boolean contract. Keep that contract while making every reconciliation
		// uncertainty visible and preserving the fail-closed active result.
		// Repeats of the same warning are rate-limited per room (see
		// roomRuntimeSyncWarnings); a different error is logged at once.
		roomRuntimeSyncWarnings.warn(roomIDForRuntimeSync(room), "房间 %d 运行状态同步未完成: %v", roomIDForRuntimeSync(room), err)
	} else {
		roomRuntimeSyncWarnings.forgetRoom(roomIDForRuntimeSync(room))
	}
	return active
}

func roomIDForRuntimeSync(room *models.Room) int {
	if room == nil {
		return 0
	}
	return room.ID
}

func syncRoomRuntimeStateWithError(room *models.Room) (bool, error) {
	if room == nil {
		return false, nil
	}

	// GetAll callers hand us a snapshot that may predate a concurrent DELETE.
	// Serialize with every lifecycle writer and re-read the row while holding
	// the same process-wide coordinator lock before making any side effect.
	unlock, lockErr := roomcoord.Default.AcquireLifecycle(room.ID)
	if lockErr != nil {
		return false, fmt.Errorf("房间 %d 运行状态同步无法获取 lifecycle lock: %w", room.ID, lockErr)
	}
	defer unlock()
	if roomStorage == nil {
		return false, fmt.Errorf("房间存储不可用")
	}
	current, err := roomStorage.GetByID(room.ID)
	if err != nil {
		return false, fmt.Errorf("房间 %d 运行状态同步前重读失败: %w", room.ID, err)
	}
	if current == nil {
		cleanupErr := forgetRuntimeFinalization(room.ID)
		room.Status = "stopped"
		room.PID = 0
		room.ProcessGeneration = 0
		room.StartTime = nil
		if cleanupErr != nil {
			return false, fmt.Errorf("房间 %d 已删除，但 runtime marker 清理失败: %w", room.ID, cleanupErr)
		}
		return false, nil
	}
	*room = *current
	if cleanupErr := forgetRuntimeFinalizationIfIdentityChanged(room.ID, room.PID, room.ProcessGeneration); cleanupErr != nil {
		return isRoomActiveStatus(room.Status), cleanupErr
	}

	previousStatus := room.Status
	previousPID := room.PID
	previousGeneration := room.ProcessGeneration
	state, guardErr := guardUnregisteredRoomProcess(room)
	if guardErr != nil {
		_, processRunning, _ := inspectRoomRegistryProcess(room)
		roomRuntimeSyncWarnings.warn(room.ID, "保留房间 %d 的持久化运行状态，拒绝把未注册 PID %d 当作已退出: state=%s error=%v",
			room.ID, room.PID, state, guardErr)
		return processRunning || isRoomActiveStatus(room.Status), guardErr
	}
	process, processRunning, registryErr := inspectRoomRegistryProcess(room)
	if registryErr != nil {
		roomRuntimeSyncWarnings.warn(room.ID, "房间 %d 运行 registry 与持久化身份不一致，拒绝同步: %v", room.ID, registryErr)
		return processRunning || isRoomActiveStatus(room.Status), registryErr
	}

	if processRunning {
		// The room has a live generation again. Do not carry a prior dead
		// generation's successful finalization across a stop/start or PID reuse.
		if cleanupErr := forgetRuntimeFinalization(room.ID); cleanupErr != nil {
			return true, fmt.Errorf("房间 %d live runtime marker 清理失败: %w", room.ID, cleanupErr)
		}
		desiredStatus := "running"
		if isRoomPreparingPID(room.ID, process.GetPID()) {
			desiredStatus = "preparing"
		}

		targetPID := process.GetPID()
		targetGeneration := process.Generation()
		if previousStatus != desiredStatus || previousPID != targetPID || previousGeneration != targetGeneration {
			updated, updateErr := updateRoomStatusIfCurrentWithRuntimeIdentity(
				room.ID, previousStatus, previousPID, previousGeneration,
				desiredStatus, targetPID, targetGeneration,
			)
			if updateErr != nil {
				return true, fmt.Errorf("房间 %d 运行状态保存失败: %w", room.ID, updateErr)
			}
			if !updated {
				latest, reloadErr := roomStorage.GetByID(room.ID)
				if reloadErr != nil {
					return true, fmt.Errorf("房间 %d 运行身份变化后重读失败: %w", room.ID, reloadErr)
				}
				if latest == nil {
					room.Status = "stopped"
					room.PID = 0
					room.ProcessGeneration = 0
					room.StartTime = nil
					return false, errRoomRuntimeIdentityChanged
				}
				*room = *latest
				return isRoomActiveStatus(room.Status), errRoomRuntimeIdentityChanged
			}
		}
		room.Status = desiredStatus
		room.PID = targetPID
		room.ProcessGeneration = targetGeneration

		return true, nil
	}
	if err := normalizeUnregisteredDeadRoom(room, state); err != nil {
		roomRuntimeSyncWarnings.warn(room.ID, "房间 %d 的已退出持久化进程状态收尾失败: %v", room.ID, err)
		if errors.Is(err, errRoomRuntimeIdentityChanged) {
			return isRoomActiveStatus(room.Status), err
		}
		return isRoomActiveStatus(room.Status), err
	}

	return false, nil
}
