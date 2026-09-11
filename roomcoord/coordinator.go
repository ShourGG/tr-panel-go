package roomcoord

import (
	"fmt"
	"sync"
)

// Coordinator serializes lifecycle writers against room-scoped mutation
// readers. Writers are reserved before waiting so later readers cannot starve
// a pending start, stop, restart, delete, or recovery operation.
type Coordinator struct {
	mu           sync.Mutex
	entries      map[int]*entry
	acquireHooks []*acquireHook
	nextWriterID uint64
}

type entry struct {
	cond           *sync.Cond
	refs           int
	waiters        int
	writersWaiting int
	readers        int
	writerHeld     bool
	writerQueue    []*writerWaiter
}

// writerWaiter carries a stable identity. It must not be an empty struct:
// Go is allowed to give distinct pointers to zero-size allocations the same
// address, which would let one queued writer pass another in a pointer-based
// FIFO check.
type writerWaiter struct {
	id uint64
}

type acquireHook struct {
	hook   func(roomID int)
	active bool
}

// Default is the process-wide coordinator. API handlers, scheduler jobs, and
// background services must all use this instance for cross-package ordering.
var Default = New()

const maxPendingRoomRecoveryAttempts = 8

var pendingRoomRecoveryConfig struct {
	mu      sync.RWMutex
	probe   func(roomID int) (bool, error)
	recover func(roomID int) error
}

func New() *Coordinator {
	return &Coordinator{entries: make(map[int]*entry)}
}

func LockLifecycle(roomID int) func() {
	return Default.LockLifecycle(roomID)
}

func LockMutation(roomID int) func() {
	return Default.LockMutation(roomID)
}

func AcquireLifecycle(roomID int) (func(), error) {
	return Default.AcquireLifecycle(roomID)
}

func AcquireMutation(roomID int) (func(), error) {
	return Default.AcquireMutation(roomID)
}

// AcquireLifecycleForRecovery is the only lifecycle entry point that skips the
// pending-room probe. A configured recovery callback already owns its global
// recovery namespace before calling this function; probing again would recurse
// on the same journal instead of repairing it.
func AcquireLifecycleForRecovery(roomID int) (func(), error) {
	return Default.acquireLifecycleOnce(roomID)
}

// ConfigurePendingRoomRecovery installs the process-wide bridge from room lock
// acquisition to a durable state-machine owner. The probe runs while the room
// lock is held. When it reports pending work, the coordinator releases that
// lock before invoking recover so the callback can obey its own global-to-room
// lock order, then retries the original acquisition.
func ConfigurePendingRoomRecovery(probe func(roomID int) (bool, error), recover func(roomID int) error) error {
	if (probe == nil) != (recover == nil) {
		return fmt.Errorf("pending room recovery probe and callback must both be configured or both be nil")
	}
	pendingRoomRecoveryConfig.mu.Lock()
	pendingRoomRecoveryConfig.probe = probe
	pendingRoomRecoveryConfig.recover = recover
	pendingRoomRecoveryConfig.mu.Unlock()
	return nil
}

func configuredPendingRoomRecovery() (func(int) (bool, error), func(int) error) {
	pendingRoomRecoveryConfig.mu.RLock()
	probe := pendingRoomRecoveryConfig.probe
	recover := pendingRoomRecoveryConfig.recover
	pendingRoomRecoveryConfig.mu.RUnlock()
	return probe, recover
}

func (coordinator *Coordinator) LockLifecycle(roomID int) func() {
	unlock, err := coordinator.AcquireLifecycle(roomID)
	if err != nil {
		panic(err)
	}
	return unlock
}

func (coordinator *Coordinator) AcquireLifecycle(roomID int) (func(), error) {
	return coordinator.acquireWithPendingRecovery(roomID, true)
}

func (coordinator *Coordinator) acquireLifecycleOnce(roomID int) (func(), error) {
	item, waiter, hook := coordinator.registerWaiter(roomID, true)
	acquired := false
	defer func() {
		if !acquired {
			coordinator.cancelWaiter(roomID, item, waiter, true)
		}
	}()
	if hook != nil {
		hook(roomID)
	}

	coordinator.mu.Lock()
	for item.writerHeld || item.readers > 0 || len(item.writerQueue) == 0 || item.writerQueue[0].id != waiter.id {
		item.cond.Wait()
	}
	item.waiters--
	item.writersWaiting--
	item.writerQueue = item.writerQueue[1:]
	item.writerHeld = true
	acquired = true
	coordinator.mu.Unlock()

	// Keep the local writer reservation while waiting for the process-wide
	// exclusive lock. Other goroutines in this panel must not enter the room
	// between the local reservation and the cross-process acquisition.
	processUnlock, err := acquireConfiguredProcessLock(roomID, true)
	if err != nil {
		// A configured lock is part of the safety boundary. Continuing without it
		// would turn a cross-process race into an apparently successful mutation.
		coordinator.mu.Lock()
		item.writerHeld = false
		item.refs--
		item.cond.Broadcast()
		coordinator.removeUnusedEntry(roomID, item)
		coordinator.mu.Unlock()
		return nil, err
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			processUnlock()
			coordinator.mu.Lock()
			item.writerHeld = false
			item.refs--
			item.cond.Broadcast()
			coordinator.removeUnusedEntry(roomID, item)
			coordinator.mu.Unlock()
		})
	}, nil
}

func (coordinator *Coordinator) LockMutation(roomID int) func() {
	unlock, err := coordinator.AcquireMutation(roomID)
	if err != nil {
		panic(err)
	}
	return unlock
}

func (coordinator *Coordinator) AcquireMutation(roomID int) (func(), error) {
	return coordinator.acquireWithPendingRecovery(roomID, false)
}

func (coordinator *Coordinator) acquireMutationOnce(roomID int) (func(), error) {
	item, _, hook := coordinator.registerWaiter(roomID, false)
	acquired := false
	defer func() {
		if !acquired {
			coordinator.cancelWaiter(roomID, item, nil, false)
		}
	}()
	if hook != nil {
		hook(roomID)
	}

	coordinator.mu.Lock()
	for item.writerHeld || item.writersWaiting > 0 {
		item.cond.Wait()
	}
	item.waiters--
	item.readers++
	acquired = true
	coordinator.mu.Unlock()

	// Mutation readers use a shared OS lock so the existing reader parallelism
	// remains valid inside one panel while lifecycle writers are exclusive across
	// all panel processes using the same DATA_DIR.
	processUnlock, err := acquireConfiguredProcessLock(roomID, false)
	if err != nil {
		coordinator.mu.Lock()
		item.readers--
		item.refs--
		if item.readers == 0 {
			item.cond.Broadcast()
		}
		coordinator.removeUnusedEntry(roomID, item)
		coordinator.mu.Unlock()
		return nil, err
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			processUnlock()
			coordinator.mu.Lock()
			item.readers--
			item.refs--
			if item.readers == 0 {
				item.cond.Broadcast()
			}
			coordinator.removeUnusedEntry(roomID, item)
			coordinator.mu.Unlock()
		})
	}, nil
}

func (coordinator *Coordinator) acquireWithPendingRecovery(roomID int, lifecycle bool) (func(), error) {
	for attempt := 0; attempt < maxPendingRoomRecoveryAttempts; attempt++ {
		var (
			unlock func()
			err    error
		)
		if lifecycle {
			unlock, err = coordinator.acquireLifecycleOnce(roomID)
		} else {
			unlock, err = coordinator.acquireMutationOnce(roomID)
		}
		if err != nil {
			return nil, err
		}

		probe, recover := configuredPendingRoomRecovery()
		if roomID <= 0 || probe == nil {
			return unlock, nil
		}
		pending, probeErr := probe(roomID)
		if probeErr != nil {
			unlock()
			return nil, fmt.Errorf("probe pending room %d recovery: %w", roomID, probeErr)
		}
		if !pending {
			return unlock, nil
		}

		unlock()
		if recoverErr := recover(roomID); recoverErr != nil {
			return nil, fmt.Errorf("recover pending room %d state: %w", roomID, recoverErr)
		}
	}
	return nil, fmt.Errorf("pending room %d recovery did not stabilize after %d attempts", roomID, maxPendingRoomRecoveryAttempts)
}

func (coordinator *Coordinator) registerWaiter(roomID int, writer bool) (*entry, *writerWaiter, func(roomID int)) {
	coordinator.mu.Lock()
	item := coordinator.entries[roomID]
	if item == nil {
		item = &entry{}
		item.cond = sync.NewCond(&coordinator.mu)
		coordinator.entries[roomID] = item
	}
	item.refs++
	item.waiters++
	var waiter *writerWaiter
	if writer {
		coordinator.nextWriterID++
		waiter = &writerWaiter{id: coordinator.nextWriterID}
		item.writerQueue = append(item.writerQueue, waiter)
		item.writersWaiting++
	}
	var hook func(roomID int)
	if count := len(coordinator.acquireHooks); count > 0 {
		hook = coordinator.acquireHooks[count-1].hook
	}
	coordinator.mu.Unlock()
	return item, waiter, hook
}

func (coordinator *Coordinator) cancelWaiter(roomID int, item *entry, waiter *writerWaiter, writer bool) {
	coordinator.mu.Lock()
	item.waiters--
	if writer {
		item.writersWaiting--
		for index, queued := range item.writerQueue {
			if queued != nil && waiter != nil && queued.id == waiter.id {
				copy(item.writerQueue[index:], item.writerQueue[index+1:])
				item.writerQueue = item.writerQueue[:len(item.writerQueue)-1]
				break
			}
		}
		item.cond.Broadcast()
	}
	item.refs--
	coordinator.removeUnusedEntry(roomID, item)
	coordinator.mu.Unlock()
}

// The caller holds coordinator.mu and has released the logical lock.
func (coordinator *Coordinator) removeUnusedEntry(roomID int, item *entry) {
	if item.refs == 0 && coordinator.entries[roomID] == item {
		delete(coordinator.entries, roomID)
	}
}

// SetAcquireHookForTesting pauses acquisition after waiter reservation. It is
// exported so cross-package contract tests can deterministically exercise the
// shared coordinator.
func SetAcquireHookForTesting(hook func(roomID int)) func() {
	return Default.SetAcquireHookForTesting(hook)
}

func (coordinator *Coordinator) SetAcquireHookForTesting(hook func(roomID int)) func() {
	registration := &acquireHook{hook: hook, active: true}
	coordinator.mu.Lock()
	coordinator.acquireHooks = append(coordinator.acquireHooks, registration)
	coordinator.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			coordinator.mu.Lock()
			registration.active = false
			for len(coordinator.acquireHooks) > 0 {
				last := len(coordinator.acquireHooks) - 1
				if coordinator.acquireHooks[last].active {
					break
				}
				coordinator.acquireHooks = coordinator.acquireHooks[:last]
			}
			coordinator.mu.Unlock()
		})
	}
}

func StateForTesting(roomID int) (held bool, waiters int) {
	return Default.StateForTesting(roomID)
}

func (coordinator *Coordinator) StateForTesting(roomID int) (held bool, waiters int) {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	item := coordinator.entries[roomID]
	if item == nil {
		return false, 0
	}
	return item.writerHeld || item.readers > 0, item.waiters
}

func EntryExistsForTesting(roomID int) bool {
	return Default.EntryExistsForTesting(roomID)
}

func (coordinator *Coordinator) EntryExistsForTesting(roomID int) bool {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	_, exists := coordinator.entries[roomID]
	return exists
}
