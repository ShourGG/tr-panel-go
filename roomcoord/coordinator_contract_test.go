package roomcoord

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAcquireMutationRecoversPendingRoomBeforeReturning(t *testing.T) {
	coordinator := New()
	const roomID = 91901
	pending := true
	recoveries := 0
	oldProbe, oldRecover := configuredPendingRoomRecovery()
	if err := ConfigurePendingRoomRecovery(func(probedRoomID int) (bool, error) {
		if probedRoomID != roomID {
			t.Fatalf("probe room=%d want=%d", probedRoomID, roomID)
		}
		held, _ := coordinator.StateForTesting(roomID)
		if !held {
			t.Fatal("pending probe ran without the room lock")
		}
		return pending, nil
	}, func(recoveredRoomID int) error {
		held, _ := coordinator.StateForTesting(recoveredRoomID)
		if held {
			t.Fatal("recovery callback ran while the original room lock was held")
		}
		recoveries++
		pending = false
		return nil
	}); err != nil {
		t.Fatalf("configure pending recovery: %v", err)
	}
	t.Cleanup(func() { _ = ConfigurePendingRoomRecovery(oldProbe, oldRecover) })

	unlock, err := coordinator.AcquireMutation(roomID)
	if err != nil {
		t.Fatalf("acquire mutation after recovery: %v", err)
	}
	if recoveries != 1 {
		t.Fatalf("recoveries=%d want=1", recoveries)
	}
	held, _ := coordinator.StateForTesting(roomID)
	if !held {
		t.Fatal("mutation lock was not reacquired after recovery")
	}
	unlock()
	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("mutation recovery leaked a coordinator entry")
	}
}

func TestAcquireLifecycleRecoveryFailureReleasesRoomLock(t *testing.T) {
	coordinator := New()
	const roomID = 91902
	injected := errors.New("injected recovery failure")
	oldProbe, oldRecover := configuredPendingRoomRecovery()
	if err := ConfigurePendingRoomRecovery(
		func(int) (bool, error) { return true, nil },
		func(int) error { return injected },
	); err != nil {
		t.Fatalf("configure pending recovery: %v", err)
	}
	t.Cleanup(func() { _ = ConfigurePendingRoomRecovery(oldProbe, oldRecover) })

	if _, err := coordinator.AcquireLifecycle(roomID); !errors.Is(err, injected) {
		t.Fatalf("lifecycle recovery error=%v want injected failure", err)
	}
	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("failed lifecycle recovery leaked a coordinator entry")
	}
	if err := ConfigurePendingRoomRecovery(nil, nil); err != nil {
		t.Fatalf("disable pending recovery: %v", err)
	}
	unlock, err := coordinator.AcquireLifecycle(roomID)
	if err != nil {
		t.Fatalf("lifecycle lock remained blocked after recovery failure: %v", err)
	}
	unlock()
}

func TestAcquireMutationFailsClosedWhenPendingRecoveryNeverStabilizes(t *testing.T) {
	coordinator := New()
	const roomID = 91903
	recoveries := 0
	oldProbe, oldRecover := configuredPendingRoomRecovery()
	if err := ConfigurePendingRoomRecovery(
		func(int) (bool, error) { return true, nil },
		func(int) error { recoveries++; return nil },
	); err != nil {
		t.Fatalf("configure pending recovery: %v", err)
	}
	t.Cleanup(func() { _ = ConfigurePendingRoomRecovery(oldProbe, oldRecover) })

	if _, err := coordinator.AcquireMutation(roomID); err == nil || !strings.Contains(err.Error(), "did not stabilize") {
		t.Fatalf("unstable recovery error=%v", err)
	}
	if recoveries != maxPendingRoomRecoveryAttempts {
		t.Fatalf("recoveries=%d want=%d", recoveries, maxPendingRoomRecoveryAttempts)
	}
	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("unstable recovery leaked a coordinator entry")
	}
}

func waitForCoordinatorWaiters(t *testing.T, coordinator *Coordinator, roomID, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, waiters := coordinator.StateForTesting(roomID)
		if waiters == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	_, waiters := coordinator.StateForTesting(roomID)
	t.Fatalf("room %d waiters=%d, want %d", roomID, waiters, want)
}

func TestCoordinatorAllowsConcurrentReaders(t *testing.T) {
	coordinator := New()
	const roomID = 91001

	firstAcquired := make(chan struct{})
	firstRelease := make(chan struct{})
	firstDone := make(chan struct{})
	go func() {
		unlock := coordinator.LockMutation(roomID)
		close(firstAcquired)
		<-firstRelease
		unlock()
		close(firstDone)
	}()
	select {
	case <-firstAcquired:
	case <-time.After(time.Second):
		t.Fatal("first mutation reader did not acquire")
	}

	secondAcquired := make(chan struct{})
	secondDone := make(chan struct{})
	go func() {
		unlock := coordinator.LockMutation(roomID)
		close(secondAcquired)
		unlock()
		close(secondDone)
	}()
	select {
	case <-secondAcquired:
	case <-time.After(time.Second):
		t.Fatal("second mutation reader waited behind a reader")
	}
	<-secondDone
	close(firstRelease)
	<-firstDone
	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("coordinator entry leaked after concurrent readers released")
	}
}

func TestCoordinatorWritersAreFIFOAndBlockNewReaders(t *testing.T) {
	coordinator := New()
	const roomID = 91002
	initialReader := coordinator.LockMutation(roomID)

	writerOneAcquired := make(chan struct{})
	writerOneRelease := make(chan struct{})
	writerOneDone := make(chan struct{})
	var releaseWriterOne sync.Once
	releaseOne := func() { releaseWriterOne.Do(func() { close(writerOneRelease) }) }
	var writerTwoRelease chan struct{}
	var writerTwoDone chan struct{}
	var readerDone chan struct{}
	var releaseTwo func()
	t.Cleanup(func() {
		// A failed assertion must not strand goroutines holding a coordinator
		// entry; the next -count run shares the test process and scheduler.
		initialReader()
		releaseOne()
		if releaseTwo != nil {
			releaseTwo()
		}
		for _, done := range []chan struct{}{writerOneDone, writerTwoDone, readerDone} {
			if done == nil {
				continue
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		}
	})
	go func() {
		defer close(writerOneDone)
		unlock := coordinator.LockLifecycle(roomID)
		close(writerOneAcquired)
		<-writerOneRelease
		unlock()
	}()
	waitForCoordinatorWaiters(t, coordinator, roomID, 1)

	writerTwoAcquired := make(chan struct{})
	writerTwoRelease = make(chan struct{})
	writerTwoDone = make(chan struct{})
	var releaseWriterTwo sync.Once
	releaseTwo = func() { releaseWriterTwo.Do(func() { close(writerTwoRelease) }) }
	go func() {
		defer close(writerTwoDone)
		unlock := coordinator.LockLifecycle(roomID)
		close(writerTwoAcquired)
		<-writerTwoRelease
		unlock()
	}()
	waitForCoordinatorWaiters(t, coordinator, roomID, 2)

	readerAcquired := make(chan struct{})
	readerDone = make(chan struct{})
	go func() {
		defer close(readerDone)
		unlock := coordinator.LockMutation(roomID)
		close(readerAcquired)
		unlock()
	}()
	waitForCoordinatorWaiters(t, coordinator, roomID, 3)

	initialReader()
	select {
	case <-writerOneAcquired:
	case <-time.After(5 * time.Second):
		// The writer may have closed the channel at the same instant the timer
		// became ready; check once more before reporting a false timeout.
		select {
		case <-writerOneAcquired:
		default:
			t.Fatal("first lifecycle writer did not acquire after reader release")
		}
	}
	select {
	case <-writerTwoAcquired:
		t.Fatal("second lifecycle writer bypassed the first writer")
	case <-readerAcquired:
		t.Fatal("new reader bypassed a queued lifecycle writer")
	case <-time.After(50 * time.Millisecond):
	}

	releaseOne()
	select {
	case <-writerTwoAcquired:
	case <-time.After(5 * time.Second):
		t.Fatal("second lifecycle writer did not acquire after first writer release")
	}
	select {
	case <-readerAcquired:
		t.Fatal("reader bypassed the second lifecycle writer")
	case <-time.After(50 * time.Millisecond):
	}

	releaseTwo()
	select {
	case <-readerAcquired:
	case <-time.After(5 * time.Second):
		t.Fatal("reader did not acquire after all lifecycle writers released")
	}
	waitForCoordinatorWaiters(t, coordinator, roomID, 0)
	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("coordinator entry leaked after FIFO writer test")
	}
}

func TestCoordinatorHookPanicCleansReservedWriter(t *testing.T) {
	coordinator := New()
	const roomID = 91003
	restore := coordinator.SetAcquireHookForTesting(func(int) {
		panic("injected acquire hook panic")
	})
	func() {
		defer func() { _ = recover() }()
		coordinator.LockLifecycle(roomID)
	}()
	restore()

	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("panic in acquisition hook leaked a reserved writer")
	}
	unlock := coordinator.LockLifecycle(roomID)
	unlock()
	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("coordinator entry leaked after post-panic writer")
	}
}

func TestCoordinatorUnlockIsIdempotent(t *testing.T) {
	coordinator := New()
	const roomID = 91004
	unlock := coordinator.LockLifecycle(roomID)
	unlock()
	unlock()
	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("idempotent unlock left a coordinator entry")
	}
}

func TestCoordinatorQueuedWritersHaveDistinctStableIdentity(t *testing.T) {
	coordinator := New()
	const roomID = 91005
	_, first, _ := coordinator.registerWaiter(roomID, true)
	_, second, _ := coordinator.registerWaiter(roomID, true)
	if first == nil || second == nil {
		t.Fatal("writer registration returned a nil waiter")
	}
	if first.id == second.id {
		t.Fatalf("queued writer IDs collided: first=%d second=%d", first.id, second.id)
	}
	coordinator.cancelWaiter(roomID, coordinator.entries[roomID], first, true)
	coordinator.cancelWaiter(roomID, coordinator.entries[roomID], second, true)
	if coordinator.EntryExistsForTesting(roomID) {
		t.Fatal("writer identity contract leaked a coordinator entry")
	}
}
