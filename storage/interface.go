package storage

import (
	"terraria-panel/models"
	"time"
)

type RoomStorage interface {
	GetAll() ([]models.Room, error)
	GetByID(id int) (*models.Room, error)
	Create(room *models.Room) error
	Update(room *models.Room) error
	Delete(id int) error
	UpdateStatus(id int, status string, pid int) error
	UpdateAdminToken(id int, token string) error
}

// ConditionalRoomStatusStorage is an optional extension implemented by
// stores that can atomically compare the persisted runtime identity before
// changing a room's status. Keeping it separate preserves compatibility with
// lightweight RoomStorage fakes while allowing lifecycle recovery to fail
// closed when an old PID races with a newly started generation.
type ConditionalRoomStatusStorage interface {
	UpdateStatusIfCurrent(id int, expectedStatus string, expectedPID int, status string, pid int) (bool, error)
}

// RuntimeGenerationRoomStorage is an optional extension for stores that can
// persist and compare the process generation alongside the numeric PID.
// Keeping it separate preserves compatibility with lightweight test stores and
// older integrations while letting the SQLite implementation fail closed on a
// same-PID replacement.
type RuntimeGenerationRoomStorage interface {
	UpdateStatusWithGeneration(id int, status string, pid int, generation uint64) error
	UpdateStatusIfCurrentWithGeneration(id int, expectedStatus string, expectedPID int, expectedGeneration uint64, status string, pid int, generation uint64) (bool, error)
}
type PlayerStorage interface {
	GetAll() ([]models.Player, error)
	GetByID(id int) (*models.Player, error)
	Create(player *models.Player) error
	Update(player *models.Player) error
	Ban(id int) error
	Unban(id int) error
}
type UserStorage interface {
	GetByUsername(username string) (*models.User, error)
	GetByCustomUID(customUID string) (*models.User, error)
	Create(user *models.User) error
	Update(user *models.User) error
	Count() (int, error)
}
type OperationLogStorage interface {
	Create(log *models.OperationLog) error
	GetByUserID(userID int, limit int) ([]models.OperationLog, error)
	GetRecent(limit int) ([]models.OperationLog, error)
}

type BackupRecordStorage interface {
	Upsert(record *models.BackupRecord) error
	GetByID(id string) (*models.BackupRecord, error)
	GetByIDs(ids []string) (map[string]models.BackupRecord, error)
	UpdateRemoteState(id string, storageType string, uploadStatus string, uploadError string, remoteBucket string, remoteKey string, remoteETag string, remoteURL string, uploadedAt *time.Time) error
	UpdateVerification(id string, verifiedAt time.Time) error
	Delete(id string) error
}
