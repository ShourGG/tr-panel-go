package api

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

func TestGetPluginsDoesNotCreateRoomDirectoryAndHandlesMissingRoom(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	if err := os.RemoveAll(fixture.roomDir); err != nil {
		t.Fatalf("remove fixture room directory: %v", err)
	}

	router := gin.New()
	router.GET("/rooms/:id/plugins", GetPlugins)
	request := func() *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/rooms/%d/plugins", fixture.room.ID), nil))
		return response
	}

	if response := request(); response.Code != http.StatusOK {
		t.Fatalf("existing room GET status=%d body=%s", response.Code, response.Body.String())
	}
	if _, err := os.Stat(fixture.roomDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only plugin listing created room directory: %v", err)
	}
	if err := fixture.store.Delete(fixture.room.ID); err != nil {
		t.Fatalf("delete fixture room row: %v", err)
	}
	if response := request(); response.Code != http.StatusNotFound {
		t.Fatalf("missing room GET status=%d body=%s", response.Code, response.Body.String())
	}
	if _, err := os.Stat(fixture.roomDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing-room plugin listing created room directory: %v", err)
	}
}

func TestInvalidDownloadedPluginCannotCreateRoomDirectory(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	if err := os.RemoveAll(fixture.roomDir); err != nil {
		t.Fatalf("remove fixture room directory: %v", err)
	}
	tempDir := t.TempDir()
	textPath := filepath.Join(tempDir, "Fixture.txt")
	if err := os.WriteFile(textPath, []byte("not a plugin"), 0600); err != nil {
		t.Fatalf("write invalid plugin source: %v", err)
	}
	directoryPath := filepath.Join(tempDir, "Directory.dll")
	if err := os.Mkdir(directoryPath, 0700); err != nil {
		t.Fatalf("create invalid plugin directory: %v", err)
	}

	for _, source := range []string{textPath, filepath.Join(tempDir, "Missing.dll"), directoryPath} {
		if err := publishDownloadedRoomPlugin(fixture.room.ID, source); err == nil {
			t.Fatalf("invalid source %q unexpectedly published", source)
		}
		if _, err := os.Stat(fixture.roomDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalid source %q created room directory: %v", source, err)
		}
	}
}

func TestPluginFileNameValidationRejectsPathAliases(t *testing.T) {
	valid := []string{"Fixture.dll", "My Plugin.DLL", "name..part.dll"}
	for _, name := range valid {
		if got, err := validatePluginFileName(name); err != nil || got != name {
			t.Fatalf("valid plugin name %q rejected: got=%q err=%v", name, got, err)
		}
	}
	invalid := []string{"", ".", "..", "../Fixture.dll", `..\\Fixture.dll`, "sub/Fixture.dll", `sub\\Fixture.dll`, "Fixture.txt", " Fixture.dll", "Fixture.dll ", "Fixture.dll:stream"}
	for _, name := range invalid {
		if got, err := validatePluginFileName(name); err == nil {
			t.Fatalf("unsafe plugin name %q accepted as %q", name, got)
		}
	}
}

func TestPluginToggleRequestRequiresFieldButAcceptsFalse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, testCase := range []struct {
		name       string
		body       string
		wantStatus int
		wantValue  bool
	}{
		{name: "enabled", body: `{"enabled":true}`, wantStatus: http.StatusOK, wantValue: true},
		{name: "disabled", body: `{"enabled":false}`, wantStatus: http.StatusOK, wantValue: false},
		{name: "missing", body: `{}`, wantStatus: http.StatusBadRequest},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var decoded models.PluginToggleRequest
			router := gin.New()
			router.PUT("/toggle", func(c *gin.Context) {
				if err := c.ShouldBindJSON(&decoded); err != nil {
					c.Status(http.StatusBadRequest)
					return
				}
				c.Status(http.StatusOK)
			})
			request := httptest.NewRequest(http.MethodPut, "/toggle", bytes.NewBufferString(testCase.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != testCase.wantStatus {
				t.Fatalf("toggle body %s status=%d want=%d", testCase.body, response.Code, testCase.wantStatus)
			}
			if response.Code == http.StatusOK && (decoded.Enabled == nil || *decoded.Enabled != testCase.wantValue) {
				t.Fatalf("toggle body %s decoded=%#v", testCase.body, decoded.Enabled)
			}
		})
	}
}

func TestPluginInstallProgressSnapshotsAreSynchronizedCopies(t *testing.T) {
	progress := &models.DownloadProgress{ID: "contract-progress", Status: "downloading"}
	progressMutex.Lock()
	oldProgress := downloadProgress
	downloadProgress = map[string]*models.DownloadProgress{progress.ID: progress}
	progressMutex.Unlock()
	t.Cleanup(func() {
		progressMutex.Lock()
		downloadProgress = oldProgress
		progressMutex.Unlock()
	})

	const iterations = 1000
	var workers sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := 0; index < iterations; index++ {
				updatePluginInstallProgress(progress, "working", index%101)
			}
		}()
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := 0; index < iterations; index++ {
				if snapshot, exists := snapshotPluginInstallProgress(progress.ID); !exists || snapshot.ID != progress.ID {
					t.Errorf("invalid progress snapshot: exists=%v snapshot=%+v", exists, snapshot)
					return
				}
			}
		}()
	}
	workers.Wait()

	snapshot, exists := snapshotPluginInstallProgress(progress.ID)
	if !exists {
		t.Fatal("progress snapshot disappeared")
	}
	setPluginInstallProgress(progress, "completed", "done", 100)
	if snapshot.Status == "completed" || snapshot.Message == "done" {
		t.Fatalf("previous snapshot aliased mutable progress: %+v", snapshot)
	}
}

func TestDownloadedPluginPublicationCannotRecreateDeletedRoom(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	source := filepath.Join(t.TempDir(), "Fixture.dll")
	if err := os.WriteFile(source, []byte("plugin"), 0600); err != nil {
		t.Fatalf("write plugin source: %v", err)
	}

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
	deleteDone := make(chan int, 1)
	go func() { deleteDone <- fixture.delete().Code }()
	select {
	case <-deleteEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE did not reach database barrier")
	}

	publishDone := make(chan error, 1)
	go func() { publishDone <- publishDownloadedRoomPlugin(fixture.room.ID, source) }()
	waitForRoomLifecycleState(t, fixture.room.ID, true, 1)
	select {
	case err := <-publishDone:
		t.Fatalf("plugin publication completed while DELETE held lifecycle lock: %v", err)
	default:
	}

	close(releaseDelete)
	select {
	case status := <-deleteDone:
		if status != 200 {
			t.Fatalf("DELETE status=%d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE did not complete")
	}
	select {
	case err := <-publishDone:
		if err == nil {
			t.Fatal("plugin publication succeeded after room deletion")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("plugin publication did not resume after DELETE")
	}
	if _, err := os.Stat(fixture.roomDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("async plugin publication recreated deleted room directory: %v", err)
	}
}

func TestDeleteWaitsForDownloadedPluginPublicationAndPurgesPublishedFile(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	source := filepath.Join(t.TempDir(), "Fixture.dll")
	if err := os.WriteFile(source, []byte("plugin"), 0600); err != nil {
		t.Fatalf("write plugin source: %v", err)
	}

	copyEntered := make(chan struct{})
	releaseCopy := make(chan struct{})
	oldCopy := copyDownloadedRoomPlugin
	copyDownloadedRoomPlugin = func(src, dst string) error {
		close(copyEntered)
		<-releaseCopy
		return oldCopy(src, dst)
	}
	t.Cleanup(func() { copyDownloadedRoomPlugin = oldCopy })

	publishDone := make(chan error, 1)
	go func() { publishDone <- publishDownloadedRoomPlugin(fixture.room.ID, source) }()
	select {
	case <-copyEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("plugin publication did not reach copy barrier")
	}

	deleteDone := make(chan int, 1)
	go func() { deleteDone <- fixture.delete().Code }()
	waitForRoomLifecycleState(t, fixture.room.ID, true, 1)
	select {
	case status := <-deleteDone:
		t.Fatalf("DELETE completed while plugin publication held mutation lock: %d", status)
	default:
	}

	close(releaseCopy)
	select {
	case err := <-publishDone:
		if err != nil {
			t.Fatalf("plugin publication failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("plugin publication did not finish")
	}
	select {
	case status := <-deleteDone:
		if status != 200 {
			t.Fatalf("DELETE status=%d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE did not finish after plugin publication")
	}
	if _, err := os.Stat(fixture.roomDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("DELETE did not purge published plugin room directory: %v", err)
	}
}
