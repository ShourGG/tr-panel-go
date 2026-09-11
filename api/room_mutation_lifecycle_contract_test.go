package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"terraria-panel/config"

	"github.com/gin-gonic/gin"
)

func TestTShockGlobalWriteScopeDoesNotAcquireRoomLifecycleLock(t *testing.T) {
	gin.SetMode(gin.TestMode)
	restoreAcquireHook := setRoomLifecycleAcquireHook(func(roomID int) {
		t.Fatalf("global TShock write scope unexpectedly acquired room lifecycle lock %d", roomID)
	})
	defer restoreAcquireHook()

	for _, target := range []string{"/tshock-db/users", "/tshock-db/users?roomId=0"} {
		response := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(response)
		context.Request = httptest.NewRequest(http.MethodPost, target, nil)
		unlock, ok := lockTShockWriteRoomLifecycle(context)
		if !ok {
			t.Fatalf("global TShock scope %q was rejected: status=%d body=%s", target, response.Code, response.Body.String())
		}
		unlock()
	}
}

func TestRestoreBackupWaitsForDeleteAndCannotRecreateRoomDirectory(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	backupPath := filepath.Join(config.BackupDir, "room-1_restore-race_20260827_010000.zip")
	createBackupRestoreTestArchiveAtPath(t, backupPath, "restored.wld")
	backupID := strings.TrimSuffix(filepath.Base(backupPath), filepath.Ext(backupPath))
	fixture.router.POST("/backups/:id/restore", RestoreBackup)

	deleteEntered := make(chan struct{})
	releaseDelete := make(chan struct{})
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: fixture.store,
		deleteFunc: func(id int) error {
			close(deleteEntered)
			<-releaseDelete
			return fixture.store.Delete(id)
		},
	}

	deleteDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { deleteDone <- fixture.delete() }()
	select {
	case <-deleteEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE did not reach the database barrier")
	}
	if _, err := os.Stat(fixture.roomDir); !os.IsNotExist(err) {
		t.Fatalf("room directory was not staged before DELETE database barrier: %v", err)
	}

	restoreReachedLifecycle := make(chan struct{})
	var reachedOnce sync.Once
	restoreAcquireHook := setRoomLifecycleAcquireHook(func(roomID int) {
		if roomID == fixture.room.ID {
			reachedOnce.Do(func() { close(restoreReachedLifecycle) })
		}
	})
	t.Cleanup(restoreAcquireHook)

	restoreDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		body := strings.NewReader(fmt.Sprintf(`{"targetRoomId":%d,"force":true}`, fixture.room.ID))
		request := httptest.NewRequest(http.MethodPost, "/backups/"+backupID+"/restore", body)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		fixture.router.ServeHTTP(response, request)
		restoreDone <- response
	}()

	select {
	case <-restoreReachedLifecycle:
	case <-time.After(5 * time.Second):
		t.Fatal("RESTORE did not reach the lifecycle acquisition barrier")
	}
	held, waiters := roomLifecycleLockState(fixture.room.ID)
	if !held || waiters != 1 {
		t.Fatalf("lifecycle state while DELETE owns lock: held=%v waiters=%d, want held=true waiters=1", held, waiters)
	}
	select {
	case response := <-restoreDone:
		t.Fatalf("RESTORE completed while DELETE still held lifecycle lock: status=%d body=%s", response.Code, response.Body.String())
	default:
	}
	if _, err := os.Stat(fixture.roomDir); !os.IsNotExist(err) {
		t.Fatalf("RESTORE recreated room directory while DELETE held lifecycle lock: %v", err)
	}

	close(releaseDelete)
	var deleteResponse *httptest.ResponseRecorder
	select {
	case deleteResponse = <-deleteDone:
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE did not finish after releasing database barrier")
	}
	if deleteResponse.Code != http.StatusOK {
		t.Fatalf("DELETE status=%d body=%s", deleteResponse.Code, deleteResponse.Body.String())
	}

	var restoreResponse *httptest.ResponseRecorder
	select {
	case restoreResponse = <-restoreDone:
	case <-time.After(5 * time.Second):
		t.Fatal("RESTORE did not resume after DELETE released lifecycle lock")
	}
	if restoreResponse.Code != http.StatusNotFound {
		t.Fatalf("RESTORE after committed DELETE status=%d body=%s", restoreResponse.Code, restoreResponse.Body.String())
	}
	if _, err := os.Stat(fixture.roomDir); !os.IsNotExist(err) {
		t.Fatalf("RESTORE recreated deleted room directory: %v", err)
	}
}
