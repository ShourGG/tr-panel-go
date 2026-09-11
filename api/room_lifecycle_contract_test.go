package api

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestRoomMutationLocksRemainConcurrentWithoutWaitingWriter(t *testing.T) {
	const roomID = 81001
	firstUnlock := lockRoomMutation(roomID)
	defer firstUnlock()

	secondAcquired := make(chan func(), 1)
	go func() {
		secondAcquired <- lockRoomMutation(roomID)
	}()

	var secondUnlock func()
	select {
	case secondUnlock = <-secondAcquired:
	case <-time.After(2 * time.Second):
		t.Fatal("a room mutation blocked behind another mutation without a waiting writer")
	}
	secondUnlock()
}

func TestWaitingRoomLifecycleWriterBlocksNewMutationsUntilWriterReleases(t *testing.T) {
	const roomID = 81002
	initialMutationUnlock := lockRoomMutation(roomID)

	writerRegistered := make(chan struct{})
	releaseWriterHook := make(chan struct{})
	restoreHook := setRoomLifecycleAcquireHook(func(acquiredRoomID int) {
		if acquiredRoomID != roomID {
			return
		}
		close(writerRegistered)
		<-releaseWriterHook
	})

	writerAcquired := make(chan func(), 1)
	go func() {
		writerAcquired <- lockRoomLifecycle(roomID)
	}()
	select {
	case <-writerRegistered:
	case <-time.After(2 * time.Second):
		t.Fatal("lifecycle writer did not register")
	}
	// Remove the hook before starting the later reader. The already registered
	// writer remains reserved while it is paused inside this invocation.
	restoreHook()

	laterMutationAcquired := make(chan func(), 1)
	go func() {
		laterMutationAcquired <- lockRoomMutation(roomID)
	}()
	waitForRoomLifecycleState(t, roomID, true, 2)
	assertNoRoomLifecycleAcquisition(t, laterMutationAcquired, "later mutation overtook a registered lifecycle writer")

	close(releaseWriterHook)
	assertNoRoomLifecycleAcquisition(t, writerAcquired, "writer acquired while an earlier mutation still held the room")
	initialMutationUnlock()

	var writerUnlock func()
	select {
	case writerUnlock = <-writerAcquired:
	case <-time.After(2 * time.Second):
		t.Fatal("lifecycle writer did not acquire after earlier mutation released")
	}
	assertNoRoomLifecycleAcquisition(t, laterMutationAcquired, "later mutation acquired while lifecycle writer held the room")

	writerUnlock()
	var laterMutationUnlock func()
	select {
	case laterMutationUnlock = <-laterMutationAcquired:
	case <-time.After(2 * time.Second):
		t.Fatal("later mutation did not acquire after lifecycle writer released")
	}
	laterMutationUnlock()
	waitForRoomLifecycleState(t, roomID, false, 0)
}

func TestRoomLifecycleUnlockIsIdempotentAndRemovesUnusedEntry(t *testing.T) {
	const roomID = 81003
	unlock := lockRoomLifecycle(roomID)
	unlock()
	unlock()
	waitForRoomLifecycleState(t, roomID, false, 0)

	if roomLifecycleLockEntryExists(roomID) {
		t.Fatal("zero-reference lifecycle entry remained in the lock table")
	}
}

func TestRoomLifecycleHookPanicCancelsWriterReservation(t *testing.T) {
	const roomID = 81004
	restoreHook := setRoomLifecycleAcquireHook(func(int) {
		panic("injected acquire hook panic")
	})

	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Fatal("acquire hook panic was not propagated")
			}
		}()
		_ = lockRoomLifecycle(roomID)
	}()
	restoreHook()
	waitForRoomLifecycleState(t, roomID, false, 0)

	// A leaked writersWaiting count would deadlock this reader forever.
	mutationAcquired := make(chan func(), 1)
	go func() { mutationAcquired <- lockRoomMutation(roomID) }()
	select {
	case unlock := <-mutationAcquired:
		unlock()
	case <-time.After(2 * time.Second):
		t.Fatal("hook panic leaked a writer reservation")
	}
}

func TestRoomLifecycleAcquireHooksRestoreSafelyOutOfOrder(t *testing.T) {
	const roomID = 81005
	var firstCalls atomic.Int32
	var secondCalls atomic.Int32
	restoreFirst := setRoomLifecycleAcquireHook(func(int) { firstCalls.Add(1) })
	restoreSecond := setRoomLifecycleAcquireHook(func(int) { secondCalls.Add(1) })

	restoreFirst()
	unlock := lockRoomMutation(roomID)
	unlock()
	if firstCalls.Load() != 0 || secondCalls.Load() != 1 {
		t.Fatalf("out-of-order hook restore calls: first=%d second=%d", firstCalls.Load(), secondCalls.Load())
	}

	restoreSecond()
	unlock = lockRoomMutation(roomID)
	unlock()
	if firstCalls.Load() != 0 || secondCalls.Load() != 1 {
		t.Fatalf("restored hook was invoked again: first=%d second=%d", firstCalls.Load(), secondCalls.Load())
	}
}

func waitForRoomLifecycleState(t *testing.T, roomID int, wantHeld bool, wantWaiters int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		held, waiters := roomLifecycleLockState(roomID)
		if held == wantHeld && waiters == wantWaiters {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("room lifecycle state held=%v waiters=%d, want held=%v waiters=%d", held, waiters, wantHeld, wantWaiters)
		}
		time.Sleep(time.Millisecond)
	}
}

func assertNoRoomLifecycleAcquisition(t *testing.T, acquired <-chan func(), message string) {
	t.Helper()
	select {
	case unlock := <-acquired:
		unlock()
		t.Fatal(message)
	case <-time.After(50 * time.Millisecond):
	}
}
