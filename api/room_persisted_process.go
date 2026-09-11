package api

// persistedRoomProcessState describes what can be established about the PID
// stored with a room. The zero value is deliberately unknown so an omitted or
// unexpected result cannot be mistaken for proof that it is safe to clear the
// persisted runtime state.
type persistedRoomProcessState uint8

const (
	persistedRoomProcessUnknown persistedRoomProcessState = iota
	persistedRoomProcessNone
	persistedRoomProcessDead
	persistedRoomProcessAlive
)

func (state persistedRoomProcessState) String() string {
	switch state {
	case persistedRoomProcessNone:
		return "none"
	case persistedRoomProcessDead:
		return "dead"
	case persistedRoomProcessAlive:
		return "alive"
	default:
		return "unknown"
	}
}

type persistedRoomProcessProbe func(pid int) (persistedRoomProcessState, error)

// probePersistedRoomProcess is a package-local seam so room lifecycle tests
// can inject each state without depending on host process-table races.
var probePersistedRoomProcess persistedRoomProcessProbe = probePersistedRoomProcessSystem

// probePersistedRoomProcessSystem checks whether a room's persisted PID still
// identifies an OS process. It does not verify that the process is the room
// server (PIDs can be reused), does not acquire ownership of it, and never
// sends a terminating signal.
func probePersistedRoomProcessSystem(pid int) (persistedRoomProcessState, error) {
	if pid <= 0 {
		return persistedRoomProcessNone, nil
	}
	return probePersistedRoomProcessOS(pid)
}
