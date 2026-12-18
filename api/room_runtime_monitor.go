package api

import (
	"log"
	"sync"
	"time"
)

// roomRuntimeMonitorInterval bounds both how long a crashed room keeps its
// players "online" and how far the heartbeat evidence used after a panel
// restart can lag behind the real exit.
const roomRuntimeMonitorInterval = 20 * time.Second

// StartRoomRuntimeMonitor reconciles the runtime state of active rooms in the
// background. Before it existed, a room that crashed was only noticed when
// someone next listed rooms, so its sessions stayed open until then.
//
// The first pass runs immediately: rooms that died together with a previous
// panel process are finalized at startup, using their last heartbeat as the
// leave time. Every pass also records a heartbeat for each live room process.
// Before that pass, sessions left open in rooms that were already stopped or
// deleted are closed once (see closeStalePlayerSessions); doing it first keeps
// the rooms the first pass finalizes out of it.
func StartRoomRuntimeMonitor() (stop func()) {
	stopCh := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := closeStalePlayerSessions(time.Now()); err != nil {
			log.Printf("[WARN] 收尾遗留玩家会话未完成: %v", err)
		}
		ticker := time.NewTicker(roomRuntimeMonitorInterval)
		defer ticker.Stop()
		for {
			syncActiveRoomRuntimeStates()
			select {
			case <-stopCh:
				return
			case <-ticker.C:
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stopCh)
			<-done
		})
	}
}

// syncActiveRoomRuntimeStates runs the same reconciliation as GET /rooms for
// every room whose persisted status is active, then records a heartbeat for
// each room whose registered process is alive and owns the room row.
func syncActiveRoomRuntimeStates() {
	store := roomStorage
	if store == nil {
		return
	}
	rooms, err := store.GetAll()
	if err != nil {
		roomRuntimeMonitorWarnings.warn(0, "房间运行状态后台同步读取房间失败: %v", err)
		return
	}
	for i := range rooms {
		room := &rooms[i]
		if !isRoomActiveStatus(room.Status) {
			continue
		}
		if !syncRoomRuntimeState(room) {
			continue
		}
		process, running, registryErr := inspectRoomRegistryProcess(room)
		if registryErr != nil || !running || process == nil || process.GetPID() != room.PID ||
			process.Generation() != room.ProcessGeneration {
			continue
		}
		if err := recordRoomRuntimeHeartbeat(room.ID, process.Identity(), time.Now()); err != nil {
			roomRuntimeMonitorWarnings.warn(room.ID, "记录房间 %d 运行心跳失败: %v", room.ID, err)
		}
	}
}
