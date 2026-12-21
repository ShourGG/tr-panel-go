package scheduler

import (
	"fmt"
	"reflect"
	"testing"

	"terraria-panel/models"
)

func TestRestartHandlerUsesSharedRestartLifecycleBeforeLegacyStop(t *testing.T) {
	store := &restartContractRoomStorage{room: &models.Room{ID: 22, ServerType: "vanilla", Status: "running"}}
	events := make([]string, 0, 2)
	handler := NewRestartHandler(store, func(roomID int) error {
		events = append(events, fmt.Sprintf("callback:%d", roomID))
		return nil
	})
	if err := handler.RestartRoom(22); err != nil {
		t.Fatalf("shared lifecycle restart: %v", err)
	}
	if !reflect.DeepEqual(events, []string{"callback:22"}) {
		t.Fatalf("shared restart callback events=%v, want callback only", events)
	}
	if len(store.statusUpdates) != 0 {
		t.Fatalf("shared restart path performed legacy status updates: %v", store.statusUpdates)
	}
}

type restartContractRoomStorage struct {
	room          *models.Room
	statusUpdates []string
}

func (s *restartContractRoomStorage) GetAll() ([]models.Room, error) { return nil, nil }
func (s *restartContractRoomStorage) GetByID(id int) (*models.Room, error) {
	if s.room == nil || s.room.ID != id {
		return nil, nil
	}
	copy := *s.room
	return &copy, nil
}
func (s *restartContractRoomStorage) Create(*models.Room) error { return nil }
func (s *restartContractRoomStorage) Update(*models.Room) error { return nil }
func (s *restartContractRoomStorage) Delete(int) error          { return nil }

func (s *restartContractRoomStorage) UpdateStatus(id int, status string, pid int) error {
	s.statusUpdates = append(s.statusUpdates, fmt.Sprintf("%d:%s:%d", id, status, pid))
	return nil
}
func (s *restartContractRoomStorage) UpdateAdminToken(int, string) error {
	return nil
}

func TestRestartHandlerRejectsMissingRoomWithoutPanicking(t *testing.T) {
	handler := NewRestartHandler(&backupContractRoomStorage{})
	if err := handler.RestartRoom(999); err == nil {
		t.Fatal("missing room should be rejected")
	}
}
