package scheduler

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/storage"
	"terraria-panel/utils"
)

type backupLifecycleRoomStorage struct {
	mu   sync.Mutex
	room *models.Room
}

func (s *backupLifecycleRoomStorage) GetAll() ([]models.Room, error) { return nil, nil }

func (s *backupLifecycleRoomStorage) GetByID(id int) (*models.Room, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.room == nil || s.room.ID != id {
		return nil, nil
	}
	copy := *s.room
	return &copy, nil
}

func (s *backupLifecycleRoomStorage) Create(*models.Room) error           { return nil }
func (s *backupLifecycleRoomStorage) Update(*models.Room) error           { return nil }
func (s *backupLifecycleRoomStorage) Delete(int) error                    { return nil }
func (s *backupLifecycleRoomStorage) UpdateStatus(int, string, int) error { return nil }
func (s *backupLifecycleRoomStorage) UpdateAdminToken(int, string) error  { return nil }

func (s *backupLifecycleRoomStorage) setRoom(room *models.Room) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.room = room
}

type backupLifecycleRecordStorage struct {
	mu                    sync.Mutex
	records               map[string]models.BackupRecord
	getErr                error
	upsertErr             error
	upsertBeforeReturning error
}

func newBackupLifecycleRecordStorage() *backupLifecycleRecordStorage {
	return &backupLifecycleRecordStorage{records: make(map[string]models.BackupRecord)}
}

func (s *backupLifecycleRecordStorage) Upsert(record *models.BackupRecord) error {
	if record == nil {
		return errors.New("record is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.upsertBeforeReturning != nil {
		s.records[record.ID] = *record
		return s.upsertBeforeReturning
	}
	if s.upsertErr != nil {
		return s.upsertErr
	}
	s.records[record.ID] = *record
	return nil
}

func (s *backupLifecycleRecordStorage) GetByID(id string) (*models.BackupRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return nil, s.getErr
	}
	record, exists := s.records[id]
	if !exists {
		return nil, nil
	}
	copy := record
	return &copy, nil
}

func (s *backupLifecycleRecordStorage) GetByIDs(ids []string) (map[string]models.BackupRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make(map[string]models.BackupRecord)
	for _, id := range ids {
		if record, exists := s.records[id]; exists {
			result[id] = record
		}
	}
	return result, nil
}

func (s *backupLifecycleRecordStorage) UpdateRemoteState(string, string, string, string, string, string, string, string, *time.Time) error {
	return nil
}

func (s *backupLifecycleRecordStorage) UpdateVerification(string, time.Time) error { return nil }

func (s *backupLifecycleRecordStorage) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.records, id)
	return nil
}

func (s *backupLifecycleRecordStorage) snapshot() map[string]models.BackupRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make(map[string]models.BackupRecord, len(s.records))
	for id, record := range s.records {
		result[id] = record
	}
	return result
}

func withBackupLifecyclePaths(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	oldDataDir, oldBackupDir := config.DataDir, config.BackupDir
	config.DataDir = filepath.Join(root, "data")
	config.BackupDir = filepath.Join(config.DataDir, "backups")
	if err := os.MkdirAll(config.BackupDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.BackupDir = oldBackupDir
	})
}

func prepareBackupLifecycleSource(t *testing.T, room *models.Room) {
	t.Helper()
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "world.wld"), []byte("world fixture"), 0644); err != nil {
		t.Fatal(err)
	}
}

func newBackupLifecycleHandler(roomStorage storage.RoomStorage, records storage.BackupRecordStorage, now time.Time) *BackupHandlerImpl {
	handler := NewBackupHandler(roomStorage).(*BackupHandlerImpl)
	handler.now = func() time.Time { return now }
	handler.createArchive = utils.CreateBackupArchive
	handler.inspectArchive = utils.InspectBackupArchive
	handler.checksumFile = computeBackupFileSHA256
	handler.renameFile = os.Rename
	handler.recordStorageFactory = func() storage.BackupRecordStorage { return records }
	handler.remoteEnabled = func() bool { return false }
	handler.syncRemote = func(*models.BackupRecord, storage.BackupRecordStorage) {}
	return handler
}

func waitForRoomWaiters(t *testing.T, roomID int, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, waiters := roomcoord.StateForTesting(roomID)
		if waiters == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("room %d waiters=%d, want %d", roomID, waiters, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func backupArtifactNames(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(config.BackupDir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names
}

func assertNoBackupArtifactsOrRecords(t *testing.T, records *backupLifecycleRecordStorage) {
	t.Helper()
	if names := backupArtifactNames(t); len(names) != 0 {
		t.Fatalf("backup artifacts leaked: %v", names)
	}
	if snapshot := records.snapshot(); len(snapshot) != 0 {
		t.Fatalf("backup records leaked: %+v", snapshot)
	}
}

func TestScheduledBackupWaitsForDeleteThenRechecksMissingRoom(t *testing.T) {
	withBackupLifecyclePaths(t)
	const roomID = 84101
	room := &models.Room{ID: roomID, Name: "delete-first", ServerType: "vanilla", WorldFile: "world.wld"}
	rooms := &backupLifecycleRoomStorage{room: room}
	records := newBackupLifecycleRecordStorage()
	handler := newBackupLifecycleHandler(rooms, records, time.Date(2026, 8, 27, 10, 0, 0, 0, time.Local))
	archiveCalls := 0
	handler.createArchive = func(string, string, utils.BackupManifest) error {
		archiveCalls++
		return nil
	}

	releaseDelete := roomcoord.LockLifecycle(roomID)
	done := make(chan error, 1)
	go func() { done <- handler.CreateBackup(roomID, "full", "delete wins") }()
	waitForRoomWaiters(t, roomID, 1)
	rooms.setRoom(nil)
	releaseDelete()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("backup error=%v, want deleted room failure", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("backup did not resume after DELETE lifecycle lock released")
	}
	if archiveCalls != 0 {
		t.Fatalf("backup archive ran after DELETE won: calls=%d", archiveCalls)
	}
	assertNoBackupArtifactsOrRecords(t, records)
}

func TestScheduledBackupHoldsMutationLockBeforeDelete(t *testing.T) {
	withBackupLifecyclePaths(t)
	const roomID = 84102
	room := &models.Room{ID: roomID, Name: "backup-first", ServerType: "vanilla", WorldFile: "world.wld"}
	prepareBackupLifecycleSource(t, room)
	rooms := &backupLifecycleRoomStorage{room: room}
	records := newBackupLifecycleRecordStorage()
	handler := newBackupLifecycleHandler(rooms, records, time.Date(2026, 8, 27, 10, 0, 1, 0, time.Local))
	archiveEntered := make(chan struct{})
	releaseArchive := make(chan struct{})
	handler.createArchive = func(path, source string, manifest utils.BackupManifest) error {
		close(archiveEntered)
		<-releaseArchive
		return utils.CreateBackupArchive(path, source, manifest)
	}

	backupDone := make(chan error, 1)
	go func() { backupDone <- handler.CreateBackup(roomID, "full", "backup wins") }()
	select {
	case <-archiveEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("backup did not acquire mutation lock and reach archive phase")
	}

	deleteAcquired := make(chan struct{})
	go func() {
		unlock := roomcoord.LockLifecycle(roomID)
		close(deleteAcquired)
		unlock()
	}()
	waitForRoomWaiters(t, roomID, 1)
	select {
	case <-deleteAcquired:
		t.Fatal("DELETE lifecycle writer acquired while backup held mutation lock")
	default:
	}

	close(releaseArchive)
	select {
	case err := <-backupDone:
		if err != nil {
			t.Fatalf("backup failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("backup did not complete after archive release")
	}
	select {
	case <-deleteAcquired:
	case <-time.After(2 * time.Second):
		t.Fatal("DELETE lifecycle writer did not acquire after backup unlocked")
	}
}

func TestScheduledBackupSameSecondConcurrentCallsNeverOverwrite(t *testing.T) {
	withBackupLifecyclePaths(t)
	const roomID = 84103
	room := &models.Room{ID: roomID, Name: "same-second", ServerType: "vanilla", WorldFile: "world.wld"}
	prepareBackupLifecycleSource(t, room)
	rooms := &backupLifecycleRoomStorage{room: room}
	records := newBackupLifecycleRecordStorage()
	handler := newBackupLifecycleHandler(rooms, records, time.Date(2026, 8, 27, 10, 0, 2, 0, time.Local))

	start := make(chan struct{})
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			errs <- handler.CreateBackup(roomID, "full", "same second")
		}()
	}
	close(start)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent backup failed: %v", err)
		}
	}

	names := backupArtifactNames(t)
	if len(names) != 2 || names[0] == names[1] {
		t.Fatalf("same-second backups=%v, want two distinct ZIP files", names)
	}
	for _, name := range names {
		if !strings.HasSuffix(name, ".zip") || strings.Contains(name, ".tmp") {
			t.Fatalf("unexpected backup artifact name %q", name)
		}
	}
	if snapshot := records.snapshot(); len(snapshot) != 2 {
		t.Fatalf("same-second backup records=%d, want 2: %+v", len(snapshot), snapshot)
	}
}

func TestScheduledBackupFailureDoesNotLeakTemporaryFinalOrRecord(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		setup func(*BackupHandlerImpl, *backupLifecycleRecordStorage)
	}{
		{
			name: "archive failure",
			setup: func(handler *BackupHandlerImpl, _ *backupLifecycleRecordStorage) {
				handler.createArchive = func(path, _ string, _ utils.BackupManifest) error {
					if err := os.WriteFile(path, []byte("partial archive"), 0600); err != nil {
						return err
					}
					return errors.New("injected archive failure")
				}
			},
		},
		{
			name: "inspect failure",
			setup: func(handler *BackupHandlerImpl, _ *backupLifecycleRecordStorage) {
				handler.inspectArchive = func(string) (utils.BackupSummary, *utils.BackupManifest, error) {
					return utils.BackupSummary{}, nil, errors.New("injected inspect failure")
				}
			},
		},
		{
			name: "checksum failure",
			setup: func(handler *BackupHandlerImpl, _ *backupLifecycleRecordStorage) {
				handler.checksumFile = func(string) (string, error) { return "", errors.New("injected checksum failure") }
			},
		},
		{
			name: "rename failure",
			setup: func(handler *BackupHandlerImpl, _ *backupLifecycleRecordStorage) {
				handler.renameFile = func(string, string) error { return errors.New("injected rename failure") }
			},
		},
		{
			name: "record failure after partial write",
			setup: func(_ *BackupHandlerImpl, records *backupLifecycleRecordStorage) {
				records.upsertBeforeReturning = errors.New("injected record failure")
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			withBackupLifecyclePaths(t)
			room := &models.Room{ID: 84104, Name: "failure-cleanup", ServerType: "vanilla", WorldFile: "world.wld"}
			prepareBackupLifecycleSource(t, room)
			rooms := &backupLifecycleRoomStorage{room: room}
			records := newBackupLifecycleRecordStorage()
			handler := newBackupLifecycleHandler(rooms, records, time.Date(2026, 8, 27, 10, 0, 3, 0, time.Local))
			testCase.setup(handler, records)

			if err := handler.CreateBackup(room.ID, "full", testCase.name); err == nil {
				t.Fatal("backup succeeded despite injected failure")
			}
			assertNoBackupArtifactsOrRecords(t, records)
		})
	}
}

func TestScheduledBackupRemoteSyncStartsOnlyAfterPublicationRecordAndUnlock(t *testing.T) {
	withBackupLifecyclePaths(t)
	const roomID = 84105
	room := &models.Room{ID: roomID, Name: "remote-after-commit", ServerType: "vanilla", WorldFile: "world.wld"}
	prepareBackupLifecycleSource(t, room)
	rooms := &backupLifecycleRoomStorage{room: room}
	records := newBackupLifecycleRecordStorage()
	handler := newBackupLifecycleHandler(rooms, records, time.Date(2026, 8, 27, 10, 0, 4, 0, time.Local))
	handler.remoteEnabled = func() bool { return true }
	syncDone := make(chan error, 1)
	handler.syncRemote = func(record *models.BackupRecord, recordStorage storage.BackupRecordStorage) {
		if _, err := os.Stat(record.LocalPath); err != nil {
			syncDone <- fmt.Errorf("remote sync observed unpublished file: %w", err)
			return
		}
		persisted, err := recordStorage.GetByID(record.ID)
		if err != nil || persisted == nil {
			syncDone <- fmt.Errorf("remote sync observed missing record: record=%v err=%v", persisted, err)
			return
		}
		unlock := roomcoord.LockLifecycle(roomID)
		unlock()
		syncDone <- nil
	}

	if err := handler.CreateBackup(roomID, "full", "remote ordering"); err != nil {
		t.Fatalf("backup failed: %v", err)
	}
	select {
	case err := <-syncDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("remote sync did not run after backup unlocked")
	}
}

func TestCleanupOldBackupsWaitsForDeleteAndRechecksMissingRoom(t *testing.T) {
	withBackupLifecyclePaths(t)
	const roomID = 84106
	room := &models.Room{ID: roomID, Name: "cleanup-delete", ServerType: "vanilla", WorldFile: "world.wld"}
	rooms := &backupLifecycleRoomStorage{room: room}
	backupPath := filepath.Join(config.BackupDir, fmt.Sprintf("room-%d_old.zip", roomID))
	if err := os.WriteFile(backupPath, []byte("old backup"), 0600); err != nil {
		t.Fatalf("write old backup: %v", err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(backupPath, old, old); err != nil {
		t.Fatalf("set old backup mtime: %v", err)
	}

	handler := NewCleanupBackupHandler(rooms).(*CleanupBackupHandlerImpl)
	releaseDelete := roomcoord.LockLifecycle(roomID)
	done := make(chan error, 1)
	go func() { done <- handler.CleanupOldBackups(roomID, 1) }()
	waitForRoomWaiters(t, roomID, 1)
	rooms.setRoom(nil)
	releaseDelete()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("cleanup error=%v, want deleted room failure", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup did not resume after DELETE lifecycle release")
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("cleanup removed backup after DELETE won: %v", err)
	}
}
