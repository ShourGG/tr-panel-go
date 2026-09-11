package api

import (
	"bufio"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"terraria-panel/models"
	"terraria-panel/storage"
	"terraria-panel/utils"
)

type adminTokenGenerationRoomStorage struct {
	room  models.Room
	calls atomic.Int32
}

func (s *adminTokenGenerationRoomStorage) GetAll() ([]models.Room, error) {
	return []models.Room{s.room}, nil
}

func (s *adminTokenGenerationRoomStorage) GetByID(id int) (*models.Room, error) {
	if s == nil || s.room.ID != id {
		return nil, nil
	}
	room := s.room
	return &room, nil
}

func (*adminTokenGenerationRoomStorage) Create(*models.Room) error { return nil }
func (*adminTokenGenerationRoomStorage) Update(*models.Room) error { return nil }
func (*adminTokenGenerationRoomStorage) Delete(int) error          { return nil }
func (*adminTokenGenerationRoomStorage) UpdateStatus(int, string, int) error {
	return nil
}
func (s *adminTokenGenerationRoomStorage) UpdateAdminToken(int, string) error {
	s.calls.Add(1)
	return nil
}

var _ storage.RoomStorage = (*adminTokenGenerationRoomStorage)(nil)

func TestSaveAdminTokenRejectsPersistedGenerationMismatch(t *testing.T) {
	const roomID = 41007
	oldStorage := roomStorage
	oldCurrent := adminTokenWatcherCurrentFunc
	t.Cleanup(func() {
		roomStorage = oldStorage
		adminTokenWatcherCurrentFunc = oldCurrent
	})

	store := &adminTokenGenerationRoomStorage{room: models.Room{
		ID:                roomID,
		ServerType:        "tshock",
		Status:            "running",
		PID:               4242,
		ProcessGeneration: 11,
	}}
	roomStorage = store
	adminTokenWatcherCurrentFunc = func(int, utils.ProcessIdentity) bool { return true }

	err := saveAdminTokenForGeneration(roomID, utils.ProcessIdentity{PID: 4242, Generation: 12}, "/setup 123456", nil)
	if !errors.Is(err, errAdminTokenWatcherStale) {
		t.Fatalf("generation mismatch error=%v, want stale watcher error", err)
	}
	if calls := store.calls.Load(); calls != 0 {
		t.Fatalf("generation mismatch performed %d database writes", calls)
	}

	if err := saveAdminTokenForGeneration(roomID, utils.ProcessIdentity{PID: 4242, Generation: 11}, "/setup 123456", nil); err != nil {
		t.Fatalf("matching generation save failed: %v", err)
	}
	if calls := store.calls.Load(); calls != 1 {
		t.Fatalf("matching generation writes=%d, want 1", calls)
	}
}

func TestAdminTokenWatcherProcessHelper(t *testing.T) {
	if os.Getenv("GO_WANT_ADMIN_TOKEN_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if scanner.Text() == "exit" {
			return
		}
	}
}

func TestAdminTokenWatcherCurrentRejectsNaturallyExitedProcess(t *testing.T) {
	const roomID = 41008
	if previous, exists := utils.GetProcess(roomID); exists && previous != nil {
		_ = utils.StopProcess(roomID)
	}
	process, err := utils.StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=^TestAdminTokenWatcherProcessHelper$", "--"},
		"",
		map[string]string{"GO_WANT_ADMIN_TOKEN_HELPER": "1"},
		io.Discard,
		"tshock",
	)
	if err != nil {
		t.Fatalf("start admin-token helper: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(roomID); exists && current == process {
			_ = utils.StopProcessForIdentity(roomID, process.Identity())
		}
	})
	deadline := time.Now().Add(2 * time.Second)
	for !process.IsRunning() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !process.IsRunning() {
		t.Fatal("admin-token helper exited before alive check")
	}
	if !adminTokenWatcherCurrent(roomID, process.Identity()) {
		t.Fatal("running process was rejected by admin-token identity check")
	}
	if err := process.SendCommandContextForGeneration(nil, process.Generation(), "exit"); err != nil {
		t.Fatalf("ask admin-token helper to exit: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for process.IsRunning() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if process.IsRunning() {
		t.Fatal("admin-token helper did not exit")
	}
	if adminTokenWatcherCurrent(roomID, process.Identity()) {
		t.Fatal("naturally exited process remained eligible for token persistence")
	}
}
