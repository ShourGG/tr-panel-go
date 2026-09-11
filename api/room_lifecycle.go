package api

import "terraria-panel/roomcoord"

func init() {
	if err := roomcoord.ConfigurePendingRoomRecovery(roomDeletionPendingForRoom, recoverPendingRoomDeletionForPeer); err != nil {
		panic(err)
	}
}

func lockRoomLifecycle(roomID int) func() {
	return roomcoord.LockLifecycle(roomID)
}

func acquireRoomLifecycle(roomID int) (func(), error) {
	return roomcoord.AcquireLifecycle(roomID)
}

func lockRoomMutation(roomID int) func() {
	return roomcoord.LockMutation(roomID)
}

func acquireRoomMutation(roomID int) (func(), error) {
	return roomcoord.AcquireMutation(roomID)
}

// lockSharedPluginRoomMutation protects an operation that reads or publishes
// shared plugin-server state and then touches one concrete room. The shared
// lock includes coordinator room 0 and the process-wide shared-file mutex, so
// every cross-scope caller must acquire 0 before the positive room ID. Keeping
// this order prevents a room writer and a shared-resource writer from waiting
// on each other indefinitely.
func lockSharedPluginRoomMutation(roomID int) func() {
	unlockShared := lockPluginServerFiles()
	if roomID <= 0 {
		return unlockShared
	}
	unlockRoom := lockRoomMutation(roomID)
	return func() {
		unlockRoom()
		unlockShared()
	}
}

func setRoomLifecycleAcquireHook(hook func(roomID int)) func() {
	return roomcoord.SetAcquireHookForTesting(hook)
}

func roomLifecycleLockState(roomID int) (held bool, waiters int) {
	return roomcoord.StateForTesting(roomID)
}

func roomLifecycleLockEntryExists(roomID int) bool {
	return roomcoord.EntryExistsForTesting(roomID)
}
