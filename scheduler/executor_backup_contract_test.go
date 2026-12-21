package scheduler

import (
	"sort"
	"strings"
	"testing"

	"terraria-panel/models"
)

type backupContractRoomStorage struct {
	rooms []models.Room
}

func (s *backupContractRoomStorage) GetAll() ([]models.Room, error) {
	return append([]models.Room(nil), s.rooms...), nil
}
func (s *backupContractRoomStorage) GetByID(id int) (*models.Room, error) {
	for _, room := range s.rooms {
		if room.ID == id {
			copy := room
			return &copy, nil
		}
	}
	return nil, nil
}
func (s *backupContractRoomStorage) Create(*models.Room) error           { return nil }
func (s *backupContractRoomStorage) Update(*models.Room) error           { return nil }
func (s *backupContractRoomStorage) Delete(int) error                    { return nil }
func (s *backupContractRoomStorage) UpdateStatus(int, string, int) error { return nil }
func (s *backupContractRoomStorage) UpdateAdminToken(int, string) error  { return nil }

type backupContractHandler struct {
	roomIDs []int
}

func (h *backupContractHandler) CreateBackup(roomID int, _, _ string) error {
	h.roomIDs = append(h.roomIDs, roomID)
	return nil
}

// Only the explicit [0] sentinel and the legacy "no room field" form mean all
// rooms. [0, 3] and [] used to be widened to all rooms as well; they are now
// rejected (see TestScheduledInvalidRoomSelectionFailsWithoutTouchingAnyRoom).
func TestExecuteBackupTreatsAllSentinelOrMissingSelectionAsAllRooms(t *testing.T) {
	store := &backupContractRoomStorage{rooms: []models.Room{{ID: 3}, {ID: 8}}}
	testCases := []struct {
		name string
		raw  interface{}
	}{
		{"explicit zero sentinel", []interface{}{float64(0)}},
		{"programmatic zero sentinel", []int{0}},
		{"missing selection", nil},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			handler := &backupContractHandler{}
			executor := &TaskExecutor{roomStorage: store, backupHandler: handler}
			if err := executor.executeBackup(map[string]interface{}{"roomIds": tc.raw}); err != nil {
				t.Fatalf("execute backup: %v", err)
			}
			sort.Ints(handler.roomIDs)
			if got, want := len(handler.roomIDs), 2; got != want || handler.roomIDs[0] != 3 || handler.roomIDs[1] != 8 {
				t.Fatalf("backup room IDs=%v, want [3 8]", handler.roomIDs)
			}
		})
	}
}

func TestExecuteBackupUsesOnlyRequestedPositiveUniqueRooms(t *testing.T) {
	store := &backupContractRoomStorage{rooms: []models.Room{{ID: 3}, {ID: 8}}}
	handler := &backupContractHandler{}
	executor := &TaskExecutor{roomStorage: store, backupHandler: handler}
	if err := executor.executeBackup(map[string]interface{}{
		"roomIds": []int{8, 8},
	}); err != nil {
		t.Fatalf("execute backup: %v", err)
	}
	if len(handler.roomIDs) != 1 || handler.roomIDs[0] != 8 {
		t.Fatalf("backup room IDs=%v, want [8]", handler.roomIDs)
	}

	// A negative ID used to be dropped silently; it now fails the run before
	// any backup is written.
	handler.roomIDs = nil
	if err := executor.executeBackup(map[string]interface{}{
		"roomIds": []int{8, -4},
	}); err == nil || !strings.Contains(err.Error(), "-4") {
		t.Fatalf("negative room ID error=%v, want a rejection naming -4", err)
	}
	if len(handler.roomIDs) != 0 {
		t.Fatalf("rejected selection still backed up rooms %v", handler.roomIDs)
	}
}
