package api

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

type roomDeletionTestStorage struct {
	storage.RoomStorage
	deleteFunc       func(int) error
	updateStatusFunc func(int, string, int) error
}

func (storage *roomDeletionTestStorage) Delete(id int) error {
	if storage.deleteFunc != nil {
		return storage.deleteFunc(id)
	}
	return storage.RoomStorage.Delete(id)
}

func (storage *roomDeletionTestStorage) UpdateStatus(id int, status string, pid int) error {
	if storage.updateStatusFunc != nil {
		return storage.updateStatusFunc(id, status, pid)
	}
	return storage.RoomStorage.UpdateStatus(id, status, pid)
}

type roomDeletionAPIFixture struct {
	room      *models.Room
	store     *storage.SQLiteRoomStorage
	router    *gin.Engine
	roomDir   string
	logPath   string
	artifacts map[string][]byte
}

func newRoomDeletionAPIFixture(t *testing.T, serverType string) *roomDeletionAPIFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cleanup := setupRoomWorldFileTest(t)
	t.Cleanup(cleanup)

	oldLogsDir := config.LogsDir
	config.LogsDir = filepath.Join(config.DataDir, "logs")
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		t.Fatalf("create logs directory: %v", err)
	}

	store := storage.NewSQLiteRoomStorage(dbForRoomDeletionTest(t))
	roomStorage = store
	room := &models.Room{
		Name:       "delete-transaction-" + serverType,
		ServerType: serverType,
		WorldFile:  "delete-contract.wld",
		Port:       19876,
		MaxPlayers: 8,
		Password:   "fixture-password",
		Status:     "stopped",
	}
	if serverType == "tmodloader" {
		room.WorldFile = "delete-contract.twld"
	}
	if err := store.Create(room); err != nil {
		t.Fatalf("create room: %v", err)
	}

	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	logPath := config.RoomLogFile(room.ID)
	paths := generatedRoomConfigPaths(room.ID)
	artifacts := map[string][]byte{
		filepath.Join(roomDir, "Worlds", "world-state.bin"): []byte("world-state-exact\x00\x01"),
		logPath:  []byte("room-log-exact\n"),
		paths[0]: []byte("vanilla-password=fixture-password\n"),
		paths[1]: []byte("tshock-password=fixture-password\n"),
		paths[2]: []byte("tmodloader-password=fixture-password\n"),
	}
	for path, content := range artifacts {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("create artifact parent %s: %v", path, err)
		}
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatalf("write artifact %s: %v", path, err)
		}
	}

	router := gin.New()
	router.DELETE("/rooms/:id", DeleteRoom)
	router.POST("/rooms/:id/start", StartRoom)
	return &roomDeletionAPIFixture{
		room:      room,
		store:     store,
		router:    router,
		roomDir:   roomDir,
		logPath:   logPath,
		artifacts: artifacts,
	}
}

func dbForRoomDeletionTest(t *testing.T) *sql.DB {
	t.Helper()
	if db.DB == nil {
		t.Fatal("room deletion fixture database is nil")
	}
	return db.DB
}

func (fixture *roomDeletionAPIFixture) request(method, path string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	fixture.router.ServeHTTP(response, httptest.NewRequest(method, path, nil))
	return response
}

func (fixture *roomDeletionAPIFixture) delete() *httptest.ResponseRecorder {
	return fixture.request(http.MethodDelete, fmt.Sprintf("/rooms/%d", fixture.room.ID))
}

func assertRoomDeletionArtifacts(t *testing.T, artifacts map[string][]byte) {
	t.Helper()
	for path, want := range artifacts {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read restored artifact %s: %v", path, err)
		}
		if string(got) != string(want) {
			t.Fatalf("artifact %s changed: got %q want %q", path, got, want)
		}
	}
}

func decodeRoomDeletionResponse(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response %q: %v", response.Body.String(), err)
	}
	return payload
}

func responseQuarantinePath(t *testing.T, payload map[string]any) string {
	t.Helper()
	data, ok := payload["data"].(map[string]any)
	if !ok {
		t.Fatalf("response has no data object: %#v", payload)
	}
	path, ok := data["quarantine"].(string)
	if !ok || strings.TrimSpace(path) == "" {
		t.Fatalf("response has no quarantine path: %#v", payload)
	}
	return path
}

func TestRoomDeletionManifestExistsBeforeArtifactRename(t *testing.T) {
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })

	original := filepath.Join(config.DataDir, "artifact.txt")
	if err := os.WriteFile(original, []byte("manifest-first"), 0600); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	transaction, err := newRoomDeletionTransaction(71)
	if err != nil {
		t.Fatalf("create transaction: %v", err)
	}

	oldRename := roomDeletionRename
	roomDeletionRename = func(oldPath, newPath string) error {
		if oldPath == original {
			payload, readErr := os.ReadFile(transaction.manifestPath)
			if readErr != nil {
				t.Fatalf("manifest was not durable before rename: %v", readErr)
			}
			var manifest roomDeletionManifest
			if unmarshalErr := json.Unmarshal(payload, &manifest); unmarshalErr != nil {
				t.Fatalf("decode manifest before rename: %v", unmarshalErr)
			}
			if len(manifest.Artifacts) != 1 || manifest.Artifacts[0].Original != original || manifest.Artifacts[0].Staged != newPath {
				t.Fatalf("manifest mapping before rename = %#v", manifest.Artifacts)
			}
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { roomDeletionRename = oldRename })

	if err := transaction.stage(original, "fixture"); err != nil {
		t.Fatalf("stage artifact: %v", err)
	}
	rollback := transaction.rollback()
	if rollback.RestoreError != nil || rollback.CleanupError != nil || rollback.JournalError != nil {
		t.Fatalf("rollback transaction: restore=%v cleanup=%v journal=%v", rollback.RestoreError, rollback.CleanupError, rollback.JournalError)
	}
	if content, err := os.ReadFile(original); err != nil || string(content) != "manifest-first" {
		t.Fatalf("restored artifact = %q, err=%v", content, err)
	}
}

func TestRoomDeletionStageRejectsSourceReplacementBeforeRename(t *testing.T) {
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })

	original := filepath.Join(config.DataDir, "artifact.txt")
	if err := os.WriteFile(original, []byte("original-content"), 0600); err != nil {
		t.Fatalf("write original artifact: %v", err)
	}
	transaction, err := newRoomDeletionTransaction(73)
	if err != nil {
		t.Fatalf("create transaction: %v", err)
	}

	held := original + ".held"
	hookCalled := false
	var observedSource string
	oldHook := roomDeletionBeforeStageRename
	roomDeletionBeforeStageRename = func(source, _ string) error {
		hookCalled = true
		observedSource = source
		if !sameRoomDeletionPath(source, original) {
			return nil
		}
		if err := os.Rename(source, held); err != nil {
			return err
		}
		// Keep the replacement the same size as the original. The identity
		// check must reject an object swap even when a filesystem reuses the
		// path and the byte length is unchanged.
		return os.WriteFile(source, []byte("replaced-content"), 0600)
	}
	t.Cleanup(func() { roomDeletionBeforeStageRename = oldHook })

	if err := transaction.stage(original, "fixture"); err == nil || !strings.Contains(err.Error(), "源身份已变化") {
		t.Fatalf("source replacement was accepted: err=%v hookCalled=%v source=%q original=%q", err, hookCalled, observedSource, original)
	}
	if !hookCalled {
		t.Fatal("stage did not reach the pre-rename identity hook")
	}
	if _, err := os.Stat(filepath.Join(transaction.quarantine, "00-fixture")); !os.IsNotExist(err) {
		t.Fatalf("replacement race unexpectedly staged data: %v", err)
	}
	if content, err := os.ReadFile(held); err != nil || string(content) != "original-content" {
		t.Fatalf("original file was not preserved across replacement: content=%q err=%v", content, err)
	}
	if content, err := os.ReadFile(original); err != nil || string(content) != "replaced-content" {
		t.Fatalf("replacement file was not preserved: content=%q err=%v", content, err)
	}

	rollback := transaction.rollback()
	if rollback.RestoreError != nil || rollback.JournalError != nil || rollback.CleanupError != nil {
		t.Fatalf("cleanup planned-but-not-moved transaction: %#v", rollback)
	}
	if err := os.Remove(held); err != nil {
		t.Fatalf("remove held fixture: %v", err)
	}
}

func TestRoomDeletionRollbackDoesNotTrustRecreatedOriginalAfterMovedStageDisappears(t *testing.T) {
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })

	original := filepath.Join(config.DataDir, "artifact.txt")
	if err := os.WriteFile(original, []byte("original-content"), 0600); err != nil {
		t.Fatalf("write original artifact: %v", err)
	}
	transaction, err := newRoomDeletionTransaction(74)
	if err != nil {
		t.Fatalf("create transaction: %v", err)
	}
	if err := transaction.stage(original, "fixture"); err != nil {
		t.Fatalf("stage artifact: %v", err)
	}
	if len(transaction.artifacts) != 1 || transaction.artifacts[0].State != roomDeletionArtifactMoved {
		t.Fatalf("staged artifact state = %#v, want moved", transaction.artifacts)
	}

	// Model a crash after the original was replaced externally and the staged
	// object was removed. The replacement keeps the same size to exercise the
	// exact ambiguity that a path-existence check cannot resolve.
	staged := transaction.artifacts[0].Staged
	if err := os.Remove(staged); err != nil {
		t.Fatalf("remove staged artifact: %v", err)
	}
	if err := os.WriteFile(original, []byte("replaced-content"), 0600); err != nil {
		t.Fatalf("write recreated original: %v", err)
	}

	rollback := transaction.rollback()
	if rollback.RestoreError == nil || !strings.Contains(rollback.RestoreError.Error(), "无法确认 fixture 原路径身份") {
		t.Fatalf("rollback accepted ambiguous original path: %#v", rollback)
	}
	if rollback.CleanupError != nil || rollback.JournalError != nil {
		t.Fatalf("ambiguous rollback unexpectedly changed cleanup/journal result: %#v", rollback)
	}
	if content, err := os.ReadFile(original); err != nil || string(content) != "replaced-content" {
		t.Fatalf("recreated original was modified: content=%q err=%v", content, err)
	}
	if _, err := os.Stat(transaction.manifestPath); err != nil {
		t.Fatalf("ambiguous recovery journal was lost: %v", err)
	}
	var manifest roomDeletionManifest
	payload, err := os.ReadFile(transaction.manifestPath)
	if err != nil {
		t.Fatalf("read retained recovery journal: %v", err)
	}
	if err := json.Unmarshal(payload, &manifest); err != nil {
		t.Fatalf("decode retained recovery journal: %v", err)
	}
	if manifest.Phase != roomDeletionPhaseRestorePending || len(manifest.Artifacts) != 1 || manifest.Artifacts[0].State != roomDeletionArtifactMoved {
		t.Fatalf("ambiguous recovery state = %#v", manifest)
	}
}

func TestRoomDeletionTransactionCreationRejectsExistingTransactionForRoom(t *testing.T) {
	oldDataDir := config.DataDir
	config.DataDir = t.TempDir()
	t.Cleanup(func() { config.DataDir = oldDataDir })

	transaction, err := newRoomDeletionTransaction(72)
	if err != nil {
		t.Fatalf("create first transaction: %v", err)
	}
	if _, err := newRoomDeletionTransaction(72); err == nil || !strings.Contains(err.Error(), transaction.id) {
		t.Fatalf("second transaction error=%v, want existing transaction %s", err, transaction.id)
	}
	transactions, err := loadRoomDeletionTransactions()
	if err != nil {
		t.Fatalf("load retained transaction: %v", err)
	}
	if len(transactions) != 1 || transactions[0].id != transaction.id {
		t.Fatalf("transaction creation changed namespace: %v", roomDeletionTransactionIDs(transactions))
	}
	rollback := transaction.rollback()
	if rollback.RestoreError != nil || rollback.CleanupError != nil || rollback.JournalError != nil {
		t.Fatalf("clean first transaction: restore=%v cleanup=%v journal=%v", rollback.RestoreError, rollback.CleanupError, rollback.JournalError)
	}
}

func TestDeleteRoomSecondConfigStagingFailureRestoresEveryArtifact(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	secondConfig := generatedRoomConfigPaths(fixture.room.ID)[1]
	oldRename := roomDeletionRename
	roomDeletionRename = func(oldPath, newPath string) error {
		if oldPath == secondConfig {
			return errors.New("injected second config staging failure")
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { roomDeletionRename = oldRename })

	response := fixture.delete()
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "ROOM_DELETE_STAGE_FAILED") {
		t.Fatalf("response status=%d body=%s", response.Code, response.Body.String())
	}
	assertRoomDeletionArtifacts(t, fixture.artifacts)
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room == nil {
		t.Fatalf("room row was not preserved: room=%#v err=%v", room, err)
	}
}

func TestDeleteRoomCrossDeviceRenameFailurePreservesArtifactsAndJournalSafety(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	oldRename := roomDeletionRename
	roomDeletionRename = func(oldPath, newPath string) error {
		if oldPath == fixture.logPath {
			return &os.PathError{Op: "rename", Path: oldPath, Err: syscall.EXDEV}
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { roomDeletionRename = oldRename })

	response := fixture.delete()
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "ROOM_DELETE_STAGE_FAILED") {
		t.Fatalf("cross-device DELETE status=%d body=%s", response.Code, response.Body.String())
	}
	assertRoomDeletionArtifacts(t, fixture.artifacts)
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("room row changed after cross-device staging failure: room=%#v err=%v", room, err)
	}
	if transactions, loadErr := loadRoomDeletionTransactions(); loadErr != nil {
		t.Fatalf("load transactions after cross-device staging failure: %v", loadErr)
	} else if len(transactions) != 0 {
		t.Fatalf("cross-device staging failure left transactions: %v", roomDeletionTransactionIDs(transactions))
	}
}

func TestDeleteRoomDatabaseFailureRestoresEveryArtifactExactly(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: fixture.store,
		deleteFunc: func(int) error {
			return errors.New("injected database delete failure")
		},
	}

	response := fixture.delete()
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "ROOM_DELETE_DATABASE_FAILED") {
		t.Fatalf("response status=%d body=%s", response.Code, response.Body.String())
	}
	assertRoomDeletionArtifacts(t, fixture.artifacts)
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("room row was not restored: room=%#v err=%v", room, err)
	}
	if room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("room state after failed delete = status %q pid %d", room.Status, room.PID)
	}
}

func TestDeleteRoomDoesNotCreateSecondTransactionWhilePreviousCleanupIsPending(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	previous, err := newRoomDeletionTransaction(fixture.room.ID)
	if err != nil {
		t.Fatalf("create previous deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(previous, fixture.room.ID); err != nil {
		t.Fatalf("stage previous deletion transaction: %v", err)
	}

	oldRemoveAll := roomDeletionRemoveAll
	t.Cleanup(func() { roomDeletionRemoveAll = oldRemoveAll })
	roomDeletionRemoveAll = func(path string) error {
		if sameRoomDeletionPath(path, previous.quarantine) {
			return errors.New("injected previous cleanup failure")
		}
		return os.RemoveAll(path)
	}
	rollback := previous.rollback()
	if rollback.RestoreError != nil || rollback.JournalError != nil || rollback.CleanupError == nil {
		t.Fatalf("previous rollback classification: restore=%v cleanup=%v journal=%v", rollback.RestoreError, rollback.CleanupError, rollback.JournalError)
	}

	response := fixture.delete()
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "ROOM_DELETE_PREVIOUS_CLEANUP_PENDING") {
		t.Fatalf("pending cleanup response status=%d body=%s", response.Code, response.Body.String())
	}
	payload := decodeRoomDeletionResponse(t, response)
	data, _ := payload["data"].(map[string]any)
	if got, _ := data["transactionId"].(string); got != previous.id {
		t.Fatalf("pending cleanup trace transaction=%q want=%q payload=%#v", got, previous.id, payload)
	}
	transactions, err := loadRoomDeletionTransactions()
	if err != nil {
		t.Fatalf("load pending transactions: %v", err)
	}
	if len(transactions) != 1 || transactions[0].id != previous.id {
		t.Fatalf("DELETE created a second transaction: %v", roomDeletionTransactionIDs(transactions))
	}
	assertRoomDeletionArtifacts(t, fixture.artifacts)
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room == nil {
		t.Fatalf("room row changed while previous cleanup was pending: room=%#v err=%v", room, err)
	}

	roomDeletionRemoveAll = oldRemoveAll
	retry := fixture.delete()
	if retry.Code != http.StatusOK {
		t.Fatalf("retry after previous cleanup status=%d body=%s", retry.Code, retry.Body.String())
	}
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room != nil {
		t.Fatalf("room survived successful retry: room=%#v err=%v", room, err)
	}
	assertNoRoomDeletionTransactionFiles(t, config.DataDir)
}

func TestDeleteRoomRollbackFailureRetainsManifestAndQuarantine(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tshock")
	secondConfig := generatedRoomConfigPaths(fixture.room.ID)[1]
	oldRename := roomDeletionRename
	roomDeletionRename = func(oldPath, newPath string) error {
		switch {
		case oldPath == secondConfig:
			return errors.New("injected stage failure")
		case newPath == fixture.roomDir && strings.Contains(oldPath, ".delete-quarantine"):
			return errors.New("injected room directory rollback failure")
		default:
			return os.Rename(oldPath, newPath)
		}
	}
	t.Cleanup(func() { roomDeletionRename = oldRename })

	response := fixture.delete()
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "ROOM_DELETE_RECOVERY_REQUIRED") {
		t.Fatalf("response status=%d body=%s", response.Code, response.Body.String())
	}
	payload := decodeRoomDeletionResponse(t, response)
	quarantine := responseQuarantinePath(t, payload)
	manifestPayload, err := os.ReadFile(filepath.Join(quarantine, "manifest.json"))
	if err != nil {
		t.Fatalf("recovery manifest missing: %v", err)
	}
	var manifest roomDeletionManifest
	if err := json.Unmarshal(manifestPayload, &manifest); err != nil {
		t.Fatalf("decode recovery manifest: %v", err)
	}
	var stagedRoom string
	for _, artifact := range manifest.Artifacts {
		if artifact.Original == fixture.roomDir {
			stagedRoom = artifact.Staged
		}
	}
	if stagedRoom == "" {
		t.Fatalf("room mapping missing from manifest: %#v", manifest.Artifacts)
	}
	if _, err := os.Stat(stagedRoom); err != nil {
		t.Fatalf("staged room directory is not recoverable: %v", err)
	}
	if _, err := os.Stat(fixture.roomDir); !os.IsNotExist(err) {
		t.Fatalf("room directory unexpectedly restored despite injected failure: %v", err)
	}
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room == nil {
		t.Fatalf("database row changed during recovery failure: room=%#v err=%v", room, err)
	}
}

func TestDeleteRoomPurgeFailureReturnsTraceableQuarantine(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	oldRemoveAll := roomDeletionRemoveAll
	roomDeletionRemoveAll = func(path string) error {
		if strings.Contains(path, ".delete-quarantine") {
			return errors.New("injected quarantine purge failure")
		}
		return os.RemoveAll(path)
	}
	t.Cleanup(func() { roomDeletionRemoveAll = oldRemoveAll })

	response := fixture.delete()
	if response.Code != http.StatusAccepted || !strings.Contains(response.Body.String(), "ROOM_DELETE_CLEANUP_PENDING") {
		t.Fatalf("response status=%d body=%s", response.Code, response.Body.String())
	}
	payload := decodeRoomDeletionResponse(t, response)
	quarantine := responseQuarantinePath(t, payload)
	data := payload["data"].(map[string]any)
	journal, _ := data["journal"].(string)
	if _, err := os.Stat(journal); err != nil {
		t.Fatalf("external cleanup journal is not traceable: %v", err)
	}
	for path := range fixture.artifacts {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("official artifact path survived committed delete: %s err=%v", path, err)
		}
	}
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room != nil {
		t.Fatalf("room DB deletion was not committed: room=%#v err=%v", room, err)
	}
	roomDeletionRemoveAll = oldRemoveAll
	if err := os.RemoveAll(quarantine); err != nil {
		t.Fatalf("clean retained quarantine: %v", err)
	}
}

func TestDeleteRoomStatusFailureDoesNotStageArtifacts(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	deleteCalled := false
	roomStorage = &roomDeletionTestStorage{
		RoomStorage: fixture.store,
		updateStatusFunc: func(int, string, int) error {
			return errors.New("injected status update failure")
		},
		deleteFunc: func(int) error {
			deleteCalled = true
			return nil
		},
	}

	response := fixture.delete()
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "ROOM_DELETE_STATUS_UPDATE_FAILED") {
		t.Fatalf("response status=%d body=%s", response.Code, response.Body.String())
	}
	if deleteCalled {
		t.Fatal("database delete ran after status update failure")
	}
	assertRoomDeletionArtifacts(t, fixture.artifacts)
}

func TestDeleteRoomPlayerFinalizeFailureDoesNotStageArtifacts(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	if _, err := db.DB.Exec(`DROP TABLE player_sessions`); err != nil {
		t.Fatalf("drop player_sessions for failure injection: %v", err)
	}

	response := fixture.delete()
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "ROOM_DELETE_PLAYER_FINALIZE_FAILED") {
		t.Fatalf("response status=%d body=%s", response.Code, response.Body.String())
	}
	assertRoomDeletionArtifacts(t, fixture.artifacts)
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room == nil || room.Status != "stopped" {
		t.Fatalf("room state after finalize failure: room=%#v err=%v", room, err)
	}
}

func TestDeleteRoomSerializesConcurrentStartUntilDeleteCommits(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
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

	startReachedLifecycle := make(chan struct{})
	releaseStartAcquireHook := make(chan struct{})
	restoreAcquireHook := setRoomLifecycleAcquireHook(func(roomID int) {
		if roomID != fixture.room.ID {
			return
		}
		close(startReachedLifecycle)
		<-releaseStartAcquireHook
	})
	t.Cleanup(restoreAcquireHook)

	startDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		startDone <- fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/start", fixture.room.ID))
	}()
	select {
	case <-startReachedLifecycle:
	case <-time.After(5 * time.Second):
		t.Fatal("START did not reach the lifecycle acquisition barrier")
	}
	held, waiters := roomLifecycleLockState(fixture.room.ID)
	if !held || waiters != 1 {
		t.Fatalf("lifecycle state while DELETE owns lock: held=%v waiters=%d, want held=true waiters=1", held, waiters)
	}
	restoreAcquireHook()
	close(releaseStartAcquireHook)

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
	var startResponse *httptest.ResponseRecorder
	select {
	case startResponse = <-startDone:
	case <-time.After(5 * time.Second):
		t.Fatal("START did not resume after DELETE released lifecycle lock")
	}
	if startResponse.Code != http.StatusNotFound {
		t.Fatalf("START after committed DELETE status=%d body=%s", startResponse.Code, startResponse.Body.String())
	}
	if process, exists := utils.GetProcess(fixture.room.ID); exists {
		t.Fatalf("orphan process survived DELETE/START race: pid=%d", process.GetPID())
	}
}

func TestRoomDeletionStopHelper(t *testing.T) {
	if os.Getenv("GO_WANT_ROOM_DELETE_STOP_HELPER") != "1" {
		return
	}
	readyPath := os.Getenv("GO_ROOM_DELETE_STOP_READY")
	if err := os.WriteFile(readyPath, []byte("ready\n"), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) != "exit" {
			continue
		}
		savePath := os.Getenv("GO_ROOM_DELETE_STOP_SAVE")
		if err := os.MkdirAll(filepath.Dir(savePath), 0755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		if err := os.WriteFile(savePath, []byte("saved-before-delete\n"), 0600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(4)
		}
		return
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(5)
	}
}

func TestDeleteRunningRoomDatabaseFailureStopsRestoresAndAllowsRetry(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "tmodloader")
	root := filepath.Dir(config.DataDir)
	readyPath := filepath.Join(root, "delete-stop-helper.ready")
	savePath := filepath.Join(fixture.roomDir, "Worlds", "saved-before-delete.twld")
	roomLog, err := os.OpenFile(fixture.logPath, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatalf("open room log: %v", err)
	}
	process, err := utils.StartProcess(
		fixture.room.ID,
		os.Args[0],
		[]string{"-test.run=^TestRoomDeletionStopHelper$", "--"},
		"",
		map[string]string{
			"GO_WANT_ROOM_DELETE_STOP_HELPER": "1",
			"GO_ROOM_DELETE_STOP_READY":       readyPath,
			"GO_ROOM_DELETE_STOP_SAVE":        savePath,
		},
		roomLog,
		"tmodloader",
	)
	if err != nil {
		_ = roomLog.Close()
		t.Fatalf("start room deletion helper: %v", err)
	}
	t.Cleanup(func() {
		if _, exists := utils.GetProcess(fixture.room.ID); exists {
			_ = utils.StopProcess(fixture.room.ID)
		}
	})
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", process.GetPID()); err != nil {
		t.Fatalf("mark helper room running: %v", err)
	}
	waitForTModDeleteFixture(t, 5*time.Second, func() bool {
		_, err := os.Stat(readyPath)
		return err == nil && process.IsRunning()
	}, "room deletion stop helper readiness")

	roomStorage = &roomDeletionTestStorage{
		RoomStorage: fixture.store,
		deleteFunc: func(int) error {
			return errors.New("injected database delete failure after stop")
		},
	}
	response := fixture.delete()
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "ROOM_DELETE_DATABASE_FAILED") {
		t.Fatalf("failed running DELETE status=%d body=%s", response.Code, response.Body.String())
	}
	if process.IsRunning() {
		t.Fatal("room process is still running after failed DELETE")
	}
	if _, exists := utils.GetProcess(fixture.room.ID); exists {
		t.Fatal("room process registry entry survived failed DELETE")
	}
	if content, err := os.ReadFile(savePath); err != nil || string(content) != "saved-before-delete\n" {
		t.Fatalf("graceful save was not restored: content=%q err=%v", content, err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil || room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("failed running DELETE room state: room=%#v err=%v", room, err)
	}

	roomStorage = fixture.store
	retry := fixture.delete()
	if retry.Code != http.StatusOK {
		t.Fatalf("retry DELETE status=%d body=%s", retry.Code, retry.Body.String())
	}
	if room, err := fixture.store.GetByID(fixture.room.ID); err != nil || room != nil {
		t.Fatalf("room survived successful retry: room=%#v err=%v", room, err)
	}
	if _, err := os.Stat(fixture.roomDir); !os.IsNotExist(err) {
		t.Fatalf("room directory survived successful retry: %v", err)
	}
}
