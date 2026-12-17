package api

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/storage"

	"github.com/gin-gonic/gin"
)

type fileMutationRoomStorage struct {
	storage.RoomStorage
	mu    sync.RWMutex
	rooms map[int]*models.Room
}

func (store *fileMutationRoomStorage) GetByID(id int) (*models.Room, error) {
	store.mu.RLock()
	defer store.mu.RUnlock()
	room := store.rooms[id]
	if room == nil {
		return nil, nil
	}
	copy := *room
	return &copy, nil
}

func (store *fileMutationRoomStorage) remove(id int) {
	store.mu.Lock()
	delete(store.rooms, id)
	store.mu.Unlock()
}

func configureFileMutationTest(t *testing.T, roomIDs ...int) (*fileMutationRoomStorage, string) {
	t.Helper()
	oldDataDir := config.DataDir
	oldRoomStorage := roomStorage
	dataDir := t.TempDir()
	config.DataDir = dataDir
	rooms := make(map[int]*models.Room, len(roomIDs))
	for _, roomID := range roomIDs {
		rooms[roomID] = &models.Room{ID: roomID, Name: fmt.Sprintf("room-%d", roomID), ServerType: "vanilla"}
	}
	store := &fileMutationRoomStorage{rooms: rooms}
	roomStorage = store
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		roomStorage = oldRoomStorage
	})
	return store, dataDir
}

func performFileMutationJSONRequest(t *testing.T, handler gin.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Handle(method, "/mutation", handler)
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func createFileMutationZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for name, contents := range entries {
		entry, createErr := writer.Create(name)
		if createErr != nil {
			writer.Close()
			file.Close()
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write([]byte(contents)); writeErr != nil {
			writer.Close()
			file.Close()
			t.Fatal(writeErr)
		}
	}
	if err := writer.Close(); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func performFileUploadRequest(t *testing.T, archivePath, targetPath string, extract bool) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filepath.Base(archivePath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("path", targetPath); err != nil {
		t.Fatal(err)
	}
	if extract {
		if err := writer.WriteField("extract", "true"); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/upload", UploadFile)
	request := httptest.NewRequest(http.MethodPost, "/upload", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestManagedRoomMutationIDRecognizesEveryDeleteOwnedArtifact(t *testing.T) {
	_, dataDir := configureFileMutationTest(t)
	tests := []struct {
		name    string
		path    string
		roomID  int
		owned   bool
		wantErr error
	}{
		{name: "room directory", path: filepath.Join(dataDir, "rooms", "room-12"), roomID: 12, owned: true},
		{name: "room descendant", path: filepath.Join(dataDir, "rooms", "room-12", "Worlds", "world.wld"), roomID: 12, owned: true},
		{name: "room log", path: filepath.Join(dataDir, "logs", "room-12.log"), roomID: 12, owned: true},
		{name: "vanilla config", path: filepath.Join(dataDir, "configs", "room-12-config.txt"), roomID: 12, owned: true},
		{name: "tshock config", path: filepath.Join(dataDir, "configs", "room-12-tshock.properties"), roomID: 12, owned: true},
		{name: "tmodloader config", path: filepath.Join(dataDir, "configs", "room-12-tmodloader.txt"), roomID: 12, owned: true},
		{name: "shared path", path: filepath.Join(dataDir, "shared-worlds", "world.wld")},
		{name: "invalid room zero", path: filepath.Join(dataDir, "rooms", "room-0", "world.wld")},
		{name: "quarantine root", path: filepath.Join(dataDir, ".delete-quarantine"), wantErr: errDeleteQuarantineMutation},
		{name: "quarantine descendant", path: filepath.Join(dataDir, ".delete-quarantine", "room-12-tx", "payload"), wantErr: errDeleteQuarantineMutation},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			roomID, owned, err := managedRoomMutationID(testCase.path)
			if testCase.wantErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("error=%v, want %v", err, testCase.wantErr)
				}
				return
			}
			if err != nil || roomID != testCase.roomID || owned != testCase.owned {
				t.Fatalf("managedRoomMutationID(%q)=(%d,%v,%v), want (%d,%v,nil)", testCase.path, roomID, owned, err, testCase.roomID, testCase.owned)
			}
		})
	}
}

func TestFileMutationHandlersHardRejectDeleteQuarantine(t *testing.T) {
	_, dataDir := configureFileMutationTest(t)
	quarantineDir := filepath.Join(dataDir, ".delete-quarantine")
	if err := os.MkdirAll(quarantineDir, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(quarantineDir, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	write := performFileMutationJSONRequest(t, WriteFile, http.MethodPost, "/mutation", `{"path":".delete-quarantine/new.txt","content":"blocked"}`)
	if write.Code != http.StatusBadRequest {
		t.Fatalf("quarantine write status=%d body=%s", write.Code, write.Body.String())
	}
	if _, err := os.Stat(filepath.Join(quarantineDir, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("quarantine write created a file: %v", err)
	}

	deleteResponse := performFileMutationJSONRequest(t, DeleteFile, http.MethodDelete, "/mutation?path=.delete-quarantine%2Fkeep.txt", "")
	if deleteResponse.Code != http.StatusBadRequest {
		t.Fatalf("quarantine delete status=%d body=%s", deleteResponse.Code, deleteResponse.Body.String())
	}
	if contents, err := os.ReadFile(marker); err != nil || string(contents) != "keep" {
		t.Fatalf("quarantine marker changed: contents=%q err=%v", contents, err)
	}

	sharedSource := filepath.Join(dataDir, "shared.txt")
	if err := os.WriteFile(sharedSource, []byte("shared"), 0600); err != nil {
		t.Fatal(err)
	}
	rename := performFileMutationJSONRequest(t, RenameFile, http.MethodPost, "/mutation", `{"oldPath":"shared.txt","newPath":".delete-quarantine/moved.txt"}`)
	if rename.Code != http.StatusBadRequest {
		t.Fatalf("quarantine rename status=%d body=%s", rename.Code, rename.Body.String())
	}
	if _, err := os.Stat(sharedSource); err != nil {
		t.Fatalf("rename changed source before rejecting quarantine: %v", err)
	}

	quarantineArchive := filepath.Join(quarantineDir, "blocked.zip")
	createFileMutationZip(t, quarantineArchive, map[string]string{"payload.txt": "blocked"})
	extract := performFileMutationJSONRequest(t, ExtractFile, http.MethodPost, "/mutation", `{"path":".delete-quarantine/blocked.zip"}`)
	if extract.Code != http.StatusBadRequest {
		t.Fatalf("quarantine extract status=%d body=%s", extract.Code, extract.Body.String())
	}
	if _, err := os.Stat(filepath.Join(quarantineDir, "payload.txt")); !os.IsNotExist(err) {
		t.Fatalf("quarantine archive was extracted: %v", err)
	}

	uploadSource := filepath.Join(t.TempDir(), "upload.zip")
	createFileMutationZip(t, uploadSource, map[string]string{"payload.txt": "blocked"})
	upload := performFileUploadRequest(t, uploadSource, ".delete-quarantine", false)
	if upload.Code != http.StatusBadRequest {
		t.Fatalf("quarantine upload status=%d body=%s", upload.Code, upload.Body.String())
	}
	if _, err := os.Stat(filepath.Join(quarantineDir, "upload.zip")); !os.IsNotExist(err) {
		t.Fatalf("quarantine upload wrote a file: %v", err)
	}
}

func TestZipPreflightRejectsDeleteQuarantineEntryBeforeWritingAnything(t *testing.T) {
	_, dataDir := configureFileMutationTest(t)
	archivePath := filepath.Join(dataDir, "bundle.zip")
	createFileMutationZip(t, archivePath, map[string]string{
		"ordinary.txt":                    "must-not-be-written",
		".delete-quarantine/payload.json": "must-not-be-written",
	})

	response := performFileMutationJSONRequest(t, ExtractFile, http.MethodPost, "/mutation", `{"path":"bundle.zip"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("extract status=%d body=%s", response.Code, response.Body.String())
	}
	for _, path := range []string{
		filepath.Join(dataDir, "ordinary.txt"),
		filepath.Join(dataDir, ".delete-quarantine", "payload.json"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("preflight failure still wrote %s: %v", path, err)
		}
	}
}

func TestZipExtractionRejectsArchiveReplacementAfterPrepare(t *testing.T) {
	_, dataDir := configureFileMutationTest(t)
	archivePath := filepath.Join(dataDir, "bundle.zip")
	createFileMutationZip(t, archivePath, map[string]string{"payload.txt": "original"})

	plan, err := prepareZipExtraction(archivePath, dataDir)
	if err != nil {
		t.Fatalf("prepareZipExtraction: %v", err)
	}
	defer plan.close()
	if plan.archiveInfo == nil {
		t.Fatal("prepareZipExtraction returned no archive identity")
	}

	// Build the replacement before removing the original so the replacement has
	// a distinct filesystem identity even on filesystems that reuse deleted
	// inode numbers.
	replacementPath := filepath.Join(dataDir, "replacement.zip")
	createFileMutationZip(t, replacementPath, map[string]string{"payload.txt": "replacement"})
	replacementInfo, err := os.Stat(replacementPath)
	if err != nil {
		t.Fatalf("stat replacement archive: %v", err)
	}
	if os.SameFile(plan.archiveInfo, replacementInfo) {
		t.Fatal("replacement archive unexpectedly has the original filesystem identity")
	}
	if err := os.Remove(archivePath); err != nil {
		// Unix permits unlinking an open archive, while Windows keeps the
		// zip reader handle exclusive. Close only as a platform fallback; the
		// identity check below remains the assertion under test.
		if closeErr := plan.reader.Close(); closeErr != nil {
			t.Fatalf("close prepared archive after replacement refusal: %v (remove error: %v)", closeErr, err)
		}
		if retryErr := os.Remove(archivePath); retryErr != nil {
			t.Fatalf("remove prepared archive: %v (initial error: %v)", retryErr, err)
		}
	}
	if err := os.Rename(replacementPath, archivePath); err != nil {
		t.Fatalf("install replacement archive: %v", err)
	}

	extractedFiles, err := plan.extract(false)
	if err == nil || !strings.Contains(err.Error(), "压缩包在解压期间发生变化") {
		t.Fatalf("plan.extract result=(%d,%v), want archive replacement rejection", extractedFiles, err)
	}
	if extractedFiles != 0 {
		t.Fatalf("replacement rejection extracted %d files", extractedFiles)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "payload.txt")); !os.IsNotExist(err) {
		t.Fatalf("archive replacement rejection wrote payload: %v", err)
	}
}

func TestRoomOwnedWriteWaitsForLifecycleAndRechecksRoomExistence(t *testing.T) {
	store, dataDir := configureFileMutationTest(t, 7)
	target := filepath.Join(dataDir, "rooms", "room-7", "late.txt")

	releaseOwner := lockRoomLifecycle(7)
	released := false
	t.Cleanup(func() {
		if !released {
			releaseOwner()
		}
	})
	reached := make(chan struct{})
	var reachedOnce sync.Once
	restoreHook := setRoomLifecycleAcquireHook(func(roomID int) {
		if roomID == 7 {
			reachedOnce.Do(func() { close(reached) })
		}
	})
	t.Cleanup(restoreHook)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- performFileMutationJSONRequest(t, WriteFile, http.MethodPost, "/mutation", `{"path":"rooms/room-7/late.txt","content":"late"}`)
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("write did not reach the room lifecycle lock")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("write occurred while lifecycle lock was held: %v", err)
	}

	store.remove(7)
	releaseOwner()
	released = true
	select {
	case response := <-done:
		if response.Code != http.StatusNotFound {
			t.Fatalf("write after room deletion status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("write did not finish after lifecycle lock release")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("write recreated a deleted room directory: %v", err)
	}
}

func TestRenameLocksBothOwnersInAscendingOrderAndRejectsOwnershipChange(t *testing.T) {
	_, dataDir := configureFileMutationTest(t, 2, 9)
	source := filepath.Join(dataDir, "rooms", "room-9", "world.wld")
	if err := os.MkdirAll(filepath.Dir(source), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("room-nine"), 0600); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		acquired []int
	)
	restoreHook := setRoomLifecycleAcquireHook(func(roomID int) {
		mu.Lock()
		acquired = append(acquired, roomID)
		mu.Unlock()
	})
	response := performFileMutationJSONRequest(t, RenameFile, http.MethodPost, "/mutation", `{"oldPath":"rooms/room-9/world.wld","newPath":"rooms/room-2/world.wld"}`)
	restoreHook()
	if response.Code != http.StatusBadRequest {
		t.Fatalf("cross-room rename status=%d body=%s", response.Code, response.Body.String())
	}
	mu.Lock()
	got := append([]int(nil), acquired...)
	mu.Unlock()
	if !reflect.DeepEqual(got, []int{2, 9}) {
		t.Fatalf("lock order=%v, want [2 9]", got)
	}
	if contents, err := os.ReadFile(source); err != nil || string(contents) != "room-nine" {
		t.Fatalf("cross-room rename changed source: contents=%q err=%v", contents, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "rooms", "room-2", "world.wld")); !os.IsNotExist(err) {
		t.Fatalf("cross-room rename created target: %v", err)
	}

	moveOut := performFileMutationJSONRequest(t, RenameFile, http.MethodPost, "/mutation", `{"oldPath":"rooms/room-9/world.wld","newPath":"shared-world.wld"}`)
	if moveOut.Code != http.StatusBadRequest {
		t.Fatalf("move-out rename status=%d body=%s", moveOut.Code, moveOut.Body.String())
	}
	moveInSource := filepath.Join(dataDir, "incoming.wld")
	if err := os.WriteFile(moveInSource, []byte("incoming"), 0600); err != nil {
		t.Fatal(err)
	}
	moveIn := performFileMutationJSONRequest(t, RenameFile, http.MethodPost, "/mutation", `{"oldPath":"incoming.wld","newPath":"rooms/room-9/incoming.wld"}`)
	if moveIn.Code != http.StatusBadRequest {
		t.Fatalf("move-in ownership change status=%d body=%s", moveIn.Code, moveIn.Body.String())
	}
}

func TestZipConflictCheckRunsAfterAllRoomLocksAreHeld(t *testing.T) {
	_, dataDir := configureFileMutationTest(t, 2, 9)
	archivePath := filepath.Join(dataDir, "bundle.zip")
	createFileMutationZip(t, archivePath, map[string]string{
		"rooms/room-9/new.txt": "new-nine",
		"rooms/room-2/new.txt": "new-two",
	})

	releaseRoomTwo := lockRoomLifecycle(2)
	released := false
	t.Cleanup(func() {
		if !released {
			releaseRoomTwo()
		}
	})
	reachedTwo := make(chan struct{})
	var (
		reachedOnce sync.Once
		mu          sync.Mutex
		acquired    []int
	)
	restoreHook := setRoomLifecycleAcquireHook(func(roomID int) {
		mu.Lock()
		acquired = append(acquired, roomID)
		mu.Unlock()
		if roomID == 2 {
			reachedOnce.Do(func() { close(reachedTwo) })
		}
	})
	t.Cleanup(restoreHook)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- performFileMutationJSONRequest(t, ExtractFile, http.MethodPost, "/mutation", `{"path":"bundle.zip","overwrite":false}`)
	}()
	select {
	case <-reachedTwo:
	case <-time.After(5 * time.Second):
		t.Fatal("extract did not reach the first sorted room lock")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "rooms", "room-2", "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("ZIP wrote room 2 before acquiring its lifecycle lock: %v", err)
	}

	lateConflict := filepath.Join(dataDir, "rooms", "room-9", "new.txt")
	if err := os.MkdirAll(filepath.Dir(lateConflict), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lateConflict, []byte("late-conflict"), 0600); err != nil {
		t.Fatal(err)
	}
	releaseRoomTwo()
	released = true

	select {
	case response := <-done:
		if response.Code != http.StatusConflict {
			t.Fatalf("extract status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("extract did not finish after lifecycle lock release")
	}
	mu.Lock()
	got := append([]int(nil), acquired...)
	mu.Unlock()
	if !reflect.DeepEqual(got, []int{2, 9}) {
		t.Fatalf("ZIP lock order=%v, want [2 9]", got)
	}
	if contents, err := os.ReadFile(lateConflict); err != nil || string(contents) != "late-conflict" {
		t.Fatalf("late conflict was overwritten: contents=%q err=%v", contents, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "rooms", "room-2", "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("conflicted ZIP partially extracted room 2: %v", err)
	}
}

func TestUploadAutoExtractPreflightsThenLocksEveryAffectedRoom(t *testing.T) {
	_, dataDir := configureFileMutationTest(t, 2, 9)
	uploadSource := filepath.Join(t.TempDir(), "multi-room.zip")
	createFileMutationZip(t, uploadSource, map[string]string{
		"rooms/room-9/uploaded.txt": "nine",
		"rooms/room-2/uploaded.txt": "two",
	})

	releaseRoomTwo := lockRoomLifecycle(2)
	released := false
	t.Cleanup(func() {
		if !released {
			releaseRoomTwo()
		}
	})
	reachedTwo := make(chan struct{})
	var (
		reachedOnce sync.Once
		mu          sync.Mutex
		acquired    []int
	)
	restoreHook := setRoomLifecycleAcquireHook(func(roomID int) {
		mu.Lock()
		acquired = append(acquired, roomID)
		mu.Unlock()
		if roomID == 2 {
			reachedOnce.Do(func() { close(reachedTwo) })
		}
	})
	t.Cleanup(restoreHook)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- performFileUploadRequest(t, uploadSource, ".", true) }()
	select {
	case <-reachedTwo:
	case <-time.After(5 * time.Second):
		t.Fatal("auto-extract did not reach the first sorted room lock")
	}
	for _, roomID := range []int{2, 9} {
		path := filepath.Join(dataDir, "rooms", fmt.Sprintf("room-%d", roomID), "uploaded.txt")
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("auto-extract wrote room %d before acquiring all locks: %v", roomID, err)
		}
	}
	releaseRoomTwo()
	released = true

	select {
	case response := <-done:
		if response.Code != http.StatusOK {
			t.Fatalf("auto-extract status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("auto-extract did not finish after lifecycle lock release")
	}
	mu.Lock()
	got := append([]int(nil), acquired...)
	mu.Unlock()
	if !reflect.DeepEqual(got, []int{2, 9}) {
		t.Fatalf("auto-extract lock order=%v, want [2 9]", got)
	}
	for roomID, expected := range map[int]string{2: "two", 9: "nine"} {
		path := filepath.Join(dataDir, "rooms", fmt.Sprintf("room-%d", roomID), "uploaded.txt")
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != expected {
			t.Fatalf("room %d extracted contents=%q err=%v, want %q", roomID, contents, err, expected)
		}
	}
}
