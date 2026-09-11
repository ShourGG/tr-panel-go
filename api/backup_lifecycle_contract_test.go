package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

type backupCreateLifecycleFixture struct {
	store  *storage.SQLiteRoomStorage
	room   *models.Room
	router *gin.Engine
}

func newBackupCreateLifecycleFixture(t *testing.T) *backupCreateLifecycleFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cleanup := setupRoomWorldFileTest(t)
	t.Cleanup(cleanup)

	store := storage.NewSQLiteRoomStorage(db.DB)
	roomStorage = store
	room := &models.Room{
		Name:       "backup-lifecycle-room",
		ServerType: "vanilla",
		WorldFile:  "backup-lifecycle.wld",
		Port:       17891,
		MaxPlayers: 8,
		Status:     "stopped",
	}
	if err := store.Create(room); err != nil {
		t.Fatalf("create backup lifecycle room: %v", err)
	}
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatalf("create backup lifecycle room directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, room.WorldFile), []byte("backup world"), 0600); err != nil {
		t.Fatalf("write backup lifecycle world: %v", err)
	}

	router := gin.New()
	router.POST("/backups", CreateBackup)
	return &backupCreateLifecycleFixture{store: store, room: room, router: router}
}

func (fixture *backupCreateLifecycleFixture) createRequest() *httptest.ResponseRecorder {
	body := strings.NewReader(fmt.Sprintf(`{"roomId":%d,"type":"full","note":"lifecycle contract"}`, fixture.room.ID))
	request := httptest.NewRequest(http.MethodPost, "/backups", body)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	fixture.router.ServeHTTP(response, request)
	return response
}

func TestCreateBackupWaitsForDeleteAndDoesNotPublish(t *testing.T) {
	fixture := newBackupCreateLifecycleFixture(t)
	releaseDelete := lockRoomLifecycle(fixture.room.ID)
	released := false
	t.Cleanup(func() {
		if !released {
			releaseDelete()
		}
	})

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- fixture.createRequest() }()
	waitForRoomLifecycleState(t, fixture.room.ID, true, 1)
	if err := fixture.store.Delete(fixture.room.ID); err != nil {
		t.Fatalf("commit room delete while backup waited: %v", err)
	}
	releaseDelete()
	released = true

	select {
	case response := <-done:
		if response.Code != http.StatusNotFound {
			t.Fatalf("post-DELETE CreateBackup status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CreateBackup did not resume after DELETE lifecycle release")
	}
	assertNoBackupArtifactsOrRecords(t)
}

func TestCreateBackupPublishesOnlyAfterArchiveIsVerified(t *testing.T) {
	fixture := newBackupCreateLifecycleFixture(t)
	originalArchive := createBackupArchiveFile
	archiveEntered := make(chan struct{})
	releaseArchive := make(chan struct{})
	createBackupArchiveFile = func(zipPath, sourceDir string, manifest utils.BackupManifest) error {
		close(archiveEntered)
		<-releaseArchive
		return originalArchive(zipPath, sourceDir, manifest)
	}
	t.Cleanup(func() { createBackupArchiveFile = originalArchive })

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- fixture.createRequest() }()
	select {
	case <-archiveEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("CreateBackup did not begin temporary archive creation")
	}
	entries, err := os.ReadDir(config.BackupDir)
	if err != nil {
		t.Fatalf("read backup directory during archive build: %v", err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), fmt.Sprintf(".room-%d-backup-", fixture.room.ID)) || !strings.HasSuffix(entries[0].Name(), ".tmp") {
		t.Fatalf("backup publication exposed non-temporary artifact before verification: %+v", entries)
	}
	assertBackupRecordCount(t, 0)

	close(releaseArchive)
	select {
	case response := <-done:
		if response.Code != http.StatusOK {
			t.Fatalf("CreateBackup publication status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CreateBackup did not finish after archive release")
	}
	entries, err = os.ReadDir(config.BackupDir)
	if err != nil {
		t.Fatalf("read published backup directory: %v", err)
	}
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".zip") || strings.HasPrefix(entries[0].Name(), ".") {
		t.Fatalf("unexpected published backup artifacts: %+v", entries)
	}
	if _, _, err := utils.InspectBackupArchive(filepath.Join(config.BackupDir, entries[0].Name())); err != nil {
		t.Fatalf("published backup is not a valid archive: %v", err)
	}
	assertBackupRecordCount(t, 1)
}

func TestCreateBackupRemovesPublishedArchiveWhenRecordPersistenceFails(t *testing.T) {
	fixture := newBackupCreateLifecycleFixture(t)
	originalUpsert := upsertCreatedBackupRecord
	upsertCreatedBackupRecord = func(*models.BackupRecord) error {
		return errors.New("injected backup record failure")
	}
	t.Cleanup(func() { upsertCreatedBackupRecord = originalUpsert })

	response := fixture.createRequest()
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("record failure CreateBackup status=%d body=%s", response.Code, response.Body.String())
	}
	assertNoBackupArtifactsOrRecords(t)
}

func assertNoBackupArtifactsOrRecords(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(config.BackupDir)
	if err != nil {
		t.Fatalf("read backup artifacts: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("backup artifacts remained after rejected publication: %+v", entries)
	}
	assertBackupRecordCount(t, 0)
}

func assertBackupRecordCount(t *testing.T, want int) {
	t.Helper()
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM backup_records`).Scan(&count); err != nil {
		t.Fatalf("count backup records: %v", err)
	}
	if count != want {
		t.Fatalf("backup record count=%d, want %d", count, want)
	}
}
