package api

import (
	"os"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/utils"
)

// writeArrivalRoomLog writes complete room log lines and returns the log
// offset just past each one, the key of the arrival journal.
func writeArrivalRoomLog(t *testing.T, roomID int, lastWrite time.Time, lines ...string) []int64 {
	t.Helper()
	var content []byte
	ends := make([]int64, len(lines))
	for index, line := range lines {
		content = append(content, line...)
		content = append(content, '\n')
		ends[index] = int64(len(content))
	}
	logPath := config.RoomLogFile(roomID)
	if err := os.WriteFile(logPath, content, 0644); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	if err := os.Chtimes(logPath, lastWrite, lastWrite); err != nil {
		t.Fatalf("set room log time: %v", err)
	}
	return ends
}

type tailArrivalCase struct {
	room      *models.Room
	identity  utils.ProcessIdentity
	leftAt    time.Time
	exitedAt  time.Time
	joinedAt  time.Time
	lastWrite time.Time
}

// newTailArrivalCase persists a running room with a small generation: the
// runtime sync seeds the process-wide generation floor of the room ID from
// it, and a large one would shift the generations other tests expect.
func newTailArrivalCase(t *testing.T, name string, pid int, generation uint64) tailArrivalCase {
	t.Helper()
	setupLivePlayerStatsContractDB(t)
	useStaleSessionLogsDir(t)
	room := createLivePlayerStatsRoom(t, name)
	identity := utils.ProcessIdentity{PID: pid, Generation: generation}
	if err := updateRoomStatusWithRuntimeIdentity(room.ID, "running", identity.PID, identity.Generation); err != nil {
		t.Fatalf("persist running room: %v", err)
	}
	t.Cleanup(func() { _ = forgetRuntimeFinalization(room.ID) })
	leftAt := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	return tailArrivalCase{
		room:      room,
		identity:  identity,
		leftAt:    leftAt,
		exitedAt:  leftAt.Add(1500 * time.Millisecond),
		joinedAt:  leftAt.Add(-10*time.Minute - 300*time.Millisecond),
		lastWrite: leftAt.Add(1500 * time.Millisecond),
	}
}

func (testCase tailArrivalCase) syncCrashedRoom(t *testing.T) {
	t.Helper()
	persisted, err := roomStorage.GetByID(testCase.room.ID)
	if err != nil || persisted == nil {
		t.Fatalf("load room: room=%#v err=%v", persisted, err)
	}
	if active := syncRoomRuntimeState(persisted); active {
		t.Fatal("crashed room was still reported active")
	}
}

// L3: the room crashed 1.5 s after a leave line the monitor never read. The
// log's last write is the crash, so dating the leave by it would add those
// 1.5 s; the exited process's arrival journal knows when the line arrived.
func TestCrashedRoomTailLeaveIsDatedByItsArrival(t *testing.T) {
	testCase := newTailArrivalCase(t, "tail-arrival-room", 535353, 2)
	ends := writeArrivalRoomLog(t, testCase.room.ID, testCase.lastWrite,
		"[STDOUT] 玩家甲已加入。",
		"[STDOUT] 玩家甲已离开。",
		"[STDOUT] 正在保存世界数据",
	)
	stubRoomActivityEvidence(t, testCase.exitedAt.Add(time.Hour), map[int]utils.ProcessExit{
		testCase.room.ID: utils.NewProcessExitForTest(testCase.identity, testCase.exitedAt, map[int64]time.Time{
			ends[0]: testCase.joinedAt,
			ends[1]: testCase.leftAt,
			ends[2]: testCase.lastWrite,
		}),
	})
	session := insertExitEvidenceSession(t, testCase.room.ID, "玩家甲", testCase.joinedAt)

	testCase.syncCrashedRoom(t)

	leaveTime, duration, total, lastLogout := session.read(t)
	wantDuration := models.SessionSeconds(testCase.joinedAt, testCase.leftAt)
	if !leaveTime.Equal(testCase.leftAt) || duration != wantDuration || total != wantDuration || !lastLogout.Equal(testCase.leftAt) {
		t.Fatalf("leave=%s duration=%d total=%d logout=%s, want the leave line's arrival %s and %d s",
			leaveTime, duration, total, lastLogout, testCase.leftAt, wantDuration)
	}
}

// L3: an exit record of another generation says nothing about this log, so
// the leave is dated by the log's last write as before.
func TestCrashedRoomTailIgnoresTheJournalOfAnotherGeneration(t *testing.T) {
	testCase := newTailArrivalCase(t, "tail-other-generation-room", 545454, 2)
	ends := writeArrivalRoomLog(t, testCase.room.ID, testCase.lastWrite,
		"[STDOUT] 玩家甲已加入。",
		"[STDOUT] 玩家甲已离开。",
	)
	other := testCase.identity
	other.Generation++
	stubRoomActivityEvidence(t, testCase.exitedAt.Add(time.Hour), map[int]utils.ProcessExit{
		testCase.room.ID: utils.NewProcessExitForTest(other, testCase.exitedAt, map[int64]time.Time{ends[1]: testCase.leftAt}),
	})
	session := insertExitEvidenceSession(t, testCase.room.ID, "玩家甲", testCase.joinedAt)

	testCase.syncCrashedRoom(t)

	leaveTime, duration, _, _ := session.read(t)
	if !leaveTime.Equal(testCase.lastWrite) || duration != models.SessionSeconds(testCase.joinedAt, testCase.lastWrite) {
		t.Fatalf("leave=%s duration=%d, want the log's last write %s", leaveTime, duration, testCase.lastWrite)
	}
}

// M4: a leave the capture layer marked Uncertain or Part is not evidence
// for the room-stop finalizer; the session closes with the exit evidence,
// later than the line but never earlier than the real leave.
func TestCrashedRoomTailIgnoresUncertainAndPartLeaves(t *testing.T) {
	testCase := newTailArrivalCase(t, "tail-uncertain-room", 555555, 2)
	ends := writeArrivalRoomLog(t, testCase.room.ID, testCase.exitedAt,
		"[STDOUT] alice已加入。",
		"[STDOUT] bob已加入。",
		"[STDOUT?] alice已离开。",
		"[STDOUT+] bob已离开。",
	)
	stubRoomActivityEvidence(t, testCase.exitedAt.Add(time.Hour), map[int]utils.ProcessExit{
		testCase.room.ID: utils.NewProcessExitForTest(testCase.identity, testCase.exitedAt, map[int64]time.Time{
			ends[2]: testCase.leftAt,
			ends[3]: testCase.leftAt,
		}),
	})
	alice := insertExitEvidenceSession(t, testCase.room.ID, "alice", testCase.joinedAt)
	bob := insertExitEvidenceSession(t, testCase.room.ID, "bob", testCase.joinedAt)

	testCase.syncCrashedRoom(t)

	for name, session := range map[string]finalizedSessionFixture{"alice": alice, "bob": bob} {
		leaveTime, _, _, _ := session.read(t)
		if !leaveTime.Equal(testCase.exitedAt) {
			t.Fatalf("%s leave=%s, want the exit %s, not the unconfirmed leave at %s", name, leaveTime, testCase.exitedAt, testCase.leftAt)
		}
	}
}
