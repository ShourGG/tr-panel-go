package api

import (
	"errors"
	"testing"

	"terraria-panel/storage"
)

type conditionalRuntimeStorage struct {
	storage.RoomStorage
	updateFunc func(id int, expectedStatus string, expectedPID int, status string, pid int) (bool, error)
}

func (s *conditionalRuntimeStorage) UpdateStatusIfCurrent(id int, expectedStatus string, expectedPID int, status string, pid int) (bool, error) {
	if s.updateFunc == nil {
		return false, errors.New("conditional update callback is not configured")
	}
	return s.updateFunc(id, expectedStatus, expectedPID, status, pid)
}

func TestRuntimeSyncDoesNotOverwriteNewGenerationAfterConditionalMismatch(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const oldPID = 606070
	const newPID = 606071
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", oldPID); err != nil {
		t.Fatalf("persist stale runtime state: %v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load stale room: room=%#v err=%v", room, err)
	}

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		if pid != oldPID {
			t.Fatalf("probe PID=%d, want %d", pid, oldPID)
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error { return nil }
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	underlying := roomStorage
	conditionalCalls := 0
	roomStorage = &conditionalRuntimeStorage{
		RoomStorage: underlying,
		updateFunc: func(id int, expectedStatus string, expectedPID int, status string, pid int) (bool, error) {
			conditionalCalls++
			if id != fixture.room.ID || expectedStatus != "running" || expectedPID != oldPID || status != "stopped" || pid != 0 {
				t.Fatalf("unexpected conditional update: id=%d expected=%q/%d target=%q/%d", id, expectedStatus, expectedPID, status, pid)
			}
			// Simulate a restart performed by another writer between the
			// finalizer and the compare-and-swap status update.
			if err := underlying.UpdateStatus(id, "running", newPID); err != nil {
				return false, err
			}
			return false, nil
		},
	}
	t.Cleanup(func() { roomStorage = underlying })

	if active := syncRoomRuntimeState(room); !active {
		t.Fatal("runtime sync hid the newer running generation")
	}
	if conditionalCalls != 1 {
		t.Fatalf("conditional status update calls=%d, want 1", conditionalCalls)
	}
	if room.Status != "running" || room.PID != newPID {
		t.Fatalf("runtime sync returned stale room snapshot: %#v", room)
	}
	persisted, err := underlying.GetByID(fixture.room.ID)
	if err != nil || persisted == nil {
		t.Fatalf("reload newer room: room=%#v err=%v", persisted, err)
	}
	if persisted.Status != "running" || persisted.PID != newPID {
		t.Fatalf("conditional mismatch overwrote newer generation: %#v", persisted)
	}
}

func TestRuntimeSyncDoesNotDeleteNewGenerationFinalizationMarkerAfterConditionalMismatch(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	const oldPID = 606080
	const oldGeneration = uint64(4)
	const newPID = 606081
	const newGeneration = uint64(5)
	if err := fixture.store.UpdateStatusWithGeneration(fixture.room.ID, "running", oldPID, oldGeneration); err != nil {
		t.Fatalf("persist stale runtime identity: %v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("load stale room: room=%#v err=%v", room, err)
	}

	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(pid int) (persistedRoomProcessState, error) {
		if pid != oldPID {
			t.Fatalf("probe PID=%d, want %d", pid, oldPID)
		}
		return persistedRoomProcessDead, nil
	}
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	oldFinalize := finalizeRoomPlayerActivityForRuntimeState
	finalizeRoomPlayerActivityForRuntimeState = func(int) error { return nil }
	t.Cleanup(func() { finalizeRoomPlayerActivityForRuntimeState = oldFinalize })

	underlying := roomStorage
	roomStorage = &conditionalRuntimeStorage{
		RoomStorage: underlying,
		updateFunc: func(id int, expectedStatus string, expectedPID int, status string, pid int) (bool, error) {
			if id != fixture.room.ID || expectedStatus != "running" || expectedPID != oldPID || status != "stopped" || pid != 0 {
				t.Fatalf("unexpected conditional update: id=%d expected=%q/%d target=%q/%d", id, expectedStatus, expectedPID, status, pid)
			}
			if err := fixture.store.UpdateStatusWithGeneration(id, "running", newPID, newGeneration); err != nil {
				return false, err
			}
			// Model a newer lifecycle writer completing its own finalizer before
			// the stale writer observes the failed compare-and-swap.
			if err := rememberRuntimeFinalizationWithIdentity(id, newPID, newGeneration); err != nil {
				return false, err
			}
			return false, nil
		},
	}
	t.Cleanup(func() { roomStorage = underlying })
	t.Cleanup(func() { _ = forgetRuntimeFinalization(fixture.room.ID) })

	if active := syncRoomRuntimeState(room); !active {
		t.Fatal("runtime sync hid the newer running generation")
	}
	marker, exists, err := runtimeFinalizationMarkerForRoom(fixture.room.ID)
	if err != nil {
		t.Fatalf("read newer finalization marker: %v", err)
	}
	if !exists || marker.PID != newPID || marker.Generation != newGeneration {
		t.Fatalf("stale mismatch cleanup deleted newer marker: exists=%v marker=%#v", exists, marker)
	}
}
