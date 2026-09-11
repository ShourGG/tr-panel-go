package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/storage"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

func TestExtractAdminTokenSupportsSetupAndAuth(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{name: "setup", line: "TShock: use /setup 123456 to configure", want: "/setup 123456"},
		{name: "auth", line: "TShock: use /auth 654321 to authenticate", want: "/auth 654321"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := extractAdminTokenFromLine(test.line); got != test.want {
				t.Fatalf("extractAdminTokenFromLine(%q)=%q, want %q", test.line, got, test.want)
			}
		})
	}
}

func TestCaptureAdminTokenForGenerationReadsEarlyOutput(t *testing.T) {
	for _, test := range []struct {
		name string
		line string
		want string
	}{
		{name: "setup", line: "[STDOUT] generated /setup 123456\n", want: "/setup 123456"},
		{name: "auth", line: "[STDOUT] generated /auth 654321\n", want: "/auth 654321"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "room.log")
			if err := os.WriteFile(path, []byte(test.line), 0600); err != nil {
				t.Fatalf("write room log: %v", err)
			}

			oldCurrent := adminTokenWatcherCurrentFunc
			oldSave := saveAdminTokenForGenerationFunc
			t.Cleanup(func() {
				adminTokenWatcherCurrentFunc = oldCurrent
				saveAdminTokenForGenerationFunc = oldSave
			})
			adminTokenWatcherCurrentFunc = func(int, utils.ProcessIdentity) bool { return true }
			var got string
			var saveCalls atomic.Int32
			saveAdminTokenForGenerationFunc = func(_ int, _ utils.ProcessIdentity, token string, _ <-chan struct{}) error {
				got = token
				saveCalls.Add(1)
				return nil
			}

			captureAdminTokenForGeneration(
				41001,
				path,
				utils.ProcessIdentity{PID: 41001, Generation: 7},
				0,
				os.Open,
				0,
				nil,
			)
			if got != test.want {
				t.Fatalf("captured token=%q, want %q", got, test.want)
			}
			if calls := saveCalls.Load(); calls != 1 {
				t.Fatalf("save calls=%d, want 1", calls)
			}
		})
	}
}

func TestCaptureAdminTokenForGenerationRejectsStaleGeneration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "room.log")
	if err := os.WriteFile(path, []byte("generated /setup 777777\n"), 0600); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	oldCurrent := adminTokenWatcherCurrentFunc
	oldSave := saveAdminTokenForGenerationFunc
	t.Cleanup(func() {
		adminTokenWatcherCurrentFunc = oldCurrent
		saveAdminTokenForGenerationFunc = oldSave
	})
	adminTokenWatcherCurrentFunc = func(_ int, expected utils.ProcessIdentity) bool {
		return expected.Generation == 2
	}
	var saveCalls atomic.Int32
	saveAdminTokenForGenerationFunc = func(_ int, _ utils.ProcessIdentity, _ string, _ <-chan struct{}) error {
		saveCalls.Add(1)
		return nil
	}

	captureAdminTokenForGeneration(
		41002,
		path,
		utils.ProcessIdentity{PID: 41002, Generation: 1},
		0,
		os.Open,
		0,
		nil,
	)
	if calls := saveCalls.Load(); calls != 0 {
		t.Fatalf("stale generation performed %d database writes", calls)
	}
}

func TestCancelAdminTokenWatcherDoesNotWaitForBlockedSave(t *testing.T) {
	roomID := 41003
	path := filepath.Join(t.TempDir(), "room.log")
	if err := os.WriteFile(path, []byte("generated /setup 888888\n"), 0600); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	oldCurrent := adminTokenWatcherCurrentFunc
	oldSave := saveAdminTokenForGenerationFunc
	t.Cleanup(func() {
		adminTokenWatcherCurrentFunc = oldCurrent
		saveAdminTokenForGenerationFunc = oldSave
		cancelAdminTokenWatcher(roomID)
	})
	adminTokenWatcherCurrentFunc = func(int, utils.ProcessIdentity) bool { return true }
	saveEntered := make(chan struct{})
	saveAdminTokenForGenerationFunc = func(_ int, _ utils.ProcessIdentity, _ string, cancel <-chan struct{}) error {
		close(saveEntered)
		<-cancel
		return errAdminTokenWatcherStale
	}

	identity := utils.ProcessIdentity{PID: roomID, Generation: 1}
	startAdminTokenWatcherAtOffset(roomID, path, identity, 0)
	var watch *adminTokenWatch
	adminTokenWatches.Lock()
	watch = adminTokenWatches.byRoom[roomID]
	adminTokenWatches.Unlock()
	if watch == nil {
		t.Fatal("watcher was not registered")
	}
	select {
	case <-saveEntered:
	case <-time.After(time.Second):
		t.Fatal("watcher did not reach save boundary")
	}
	started := time.Now()
	cancelAdminTokenWatcher(roomID)
	if elapsed := time.Since(started); elapsed > 200*time.Millisecond {
		t.Fatalf("cancelAdminTokenWatcher blocked for %s", elapsed)
	}
	select {
	case <-watch.done:
	case <-time.After(time.Second):
		t.Fatal("cancelled watcher did not exit")
	}
}

func TestCancelAdminTokenWatcherAndWaitReportsCooperativeQuiescence(t *testing.T) {
	roomID := 41005
	path := filepath.Join(t.TempDir(), "room.log")
	if err := os.WriteFile(path, []byte("generated /setup 121212\n"), 0600); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	oldCurrent := adminTokenWatcherCurrentFunc
	oldSave := saveAdminTokenForGenerationFunc
	t.Cleanup(func() {
		adminTokenWatcherCurrentFunc = oldCurrent
		saveAdminTokenForGenerationFunc = oldSave
		cancelAdminTokenWatcher(roomID)
	})
	adminTokenWatcherCurrentFunc = func(int, utils.ProcessIdentity) bool { return true }
	saveStarted := make(chan struct{})
	saveAdminTokenForGenerationFunc = func(_ int, _ utils.ProcessIdentity, _ string, _ <-chan struct{}) error {
		close(saveStarted)
		return errAdminTokenWatcherStale
	}

	startAdminTokenWatcherAtOffset(roomID, path, utils.ProcessIdentity{PID: roomID, Generation: 1}, 0)
	select {
	case <-saveStarted:
	case <-time.After(time.Second):
		t.Fatal("watcher did not reach save boundary")
	}
	if !cancelAdminTokenWatcherAndWait(roomID, time.Second) {
		t.Fatal("cooperative watcher did not quiesce within the bound")
	}
	adminTokenWatches.Lock()
	_, registered := adminTokenWatches.byRoom[roomID]
	adminTokenWatches.Unlock()
	if registered {
		t.Fatal("quiesced watcher remained registered")
	}
}

func TestCancelAdminTokenWatcherAndWaitIsBoundedForUncooperativeSave(t *testing.T) {
	roomID := 41006
	path := filepath.Join(t.TempDir(), "room.log")
	if err := os.WriteFile(path, []byte("generated /setup 343434\n"), 0600); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	oldCurrent := adminTokenWatcherCurrentFunc
	oldSave := saveAdminTokenForGenerationFunc
	t.Cleanup(func() {
		adminTokenWatcherCurrentFunc = oldCurrent
		saveAdminTokenForGenerationFunc = oldSave
		cancelAdminTokenWatcher(roomID)
	})
	adminTokenWatcherCurrentFunc = func(int, utils.ProcessIdentity) bool { return true }
	saveEntered := make(chan struct{})
	releaseSave := make(chan struct{})
	saveAdminTokenForGenerationFunc = func(_ int, _ utils.ProcessIdentity, _ string, _ <-chan struct{}) error {
		close(saveEntered)
		<-releaseSave // Deliberately ignore cancellation to model a stuck store.
		return errAdminTokenWatcherStale
	}

	startAdminTokenWatcherAtOffset(roomID, path, utils.ProcessIdentity{PID: roomID, Generation: 1}, 0)
	select {
	case <-saveEntered:
	case <-time.After(time.Second):
		t.Fatal("watcher did not reach uncooperative save")
	}
	adminTokenWatches.Lock()
	watch := adminTokenWatches.byRoom[roomID]
	adminTokenWatches.Unlock()
	if watch == nil {
		t.Fatal("uncooperative watcher was not registered")
	}
	started := time.Now()
	if cancelAdminTokenWatcherAndWait(roomID, 25*time.Millisecond) {
		t.Fatal("uncooperative watcher was reported quiesced")
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("bounded cancellation took %s", elapsed)
	}
	close(releaseSave)
	select {
	case <-watch.done:
	case <-time.After(time.Second):
		t.Fatal("released watcher did not exit")
	}
}

func TestAdminTokenWatcherReplacementCannotWriteOldGeneration(t *testing.T) {
	roomID := 41004
	path := filepath.Join(t.TempDir(), "room.log")
	if err := os.WriteFile(path, []byte("generated /setup 999999\n"), 0600); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	oldCurrent := adminTokenWatcherCurrentFunc
	oldSave := saveAdminTokenForGenerationFunc
	t.Cleanup(func() {
		adminTokenWatcherCurrentFunc = oldCurrent
		saveAdminTokenForGenerationFunc = oldSave
		cancelAdminTokenWatcher(roomID)
	})
	adminTokenWatcherCurrentFunc = func(_ int, expected utils.ProcessIdentity) bool {
		return expected.Generation == 2
	}
	saved := make(chan utils.ProcessIdentity, 1)
	saveAdminTokenForGenerationFunc = func(_ int, expected utils.ProcessIdentity, _ string, _ <-chan struct{}) error {
		saved <- expected
		return nil
	}

	startAdminTokenWatcherAtOffset(roomID, path, utils.ProcessIdentity{PID: roomID, Generation: 1}, 0)
	startAdminTokenWatcherAtOffset(roomID, path, utils.ProcessIdentity{PID: roomID, Generation: 2}, 0)
	select {
	case identity := <-saved:
		if identity.Generation != 2 {
			t.Fatalf("old generation wrote token: %#v", identity)
		}
	case <-time.After(time.Second):
		t.Fatal("replacement watcher did not save the current generation token")
	}
	cancelAdminTokenWatcher(roomID)
}

type adminTokenUpdateFailureStorage struct {
	storage.RoomStorage
	err   error
	calls atomic.Int32
}

func (s *adminTokenUpdateFailureStorage) UpdateAdminToken(id int, token string) error {
	s.calls.Add(1)
	if s.err != nil {
		return s.err
	}
	return s.RoomStorage.UpdateAdminToken(id, token)
}

func TestDeleteAdminTokenReturnsPendingWhenDatabaseUpdateFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	room, cleanup := createTokenPathFixture(t)
	defer cleanup()
	base := roomStorage
	if err := base.UpdateAdminToken(room.ID, "/setup 111111"); err != nil {
		t.Fatalf("seed admin token: %v", err)
	}
	// Resolve the same room-ID path used by the handler without relying on the
	// display name. The fixture's current DataDir is stable for this test.
	roomTokenDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID), "tshock")
	if err := os.WriteFile(filepath.Join(roomTokenDir, "setup-code.txt"), []byte("secret"), 0600); err != nil {
		t.Fatalf("write setup token: %v", err)
	}
	failure := &adminTokenUpdateFailureStorage{RoomStorage: base, err: errors.New("injected admin token db failure")}
	roomStorage = failure
	t.Cleanup(func() { roomStorage = base })

	router := gin.New()
	router.DELETE("/rooms/:id/admin-token", DeleteAdminToken)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/rooms/%d/admin-token", room.ID), nil))
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "ROOM_ADMIN_TOKEN_DB_UPDATE_PENDING") {
		t.Fatalf("DELETE status=%d body=%s, want retryable DB pending", response.Code, response.Body.String())
	}
	if _, err := os.Stat(filepath.Join(roomTokenDir, "setup-code.txt")); !os.IsNotExist(err) {
		t.Fatalf("token file was not removed before DB failure: %v", err)
	}
	remaining, err := base.GetByID(room.ID)
	if err != nil || remaining == nil || remaining.AdminToken == "" {
		t.Fatalf("DB token should remain for retry after failed clear: room=%#v err=%v", remaining, err)
	}

	failure.err = nil
	retry := httptest.NewRecorder()
	router.ServeHTTP(retry, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/rooms/%d/admin-token", room.ID), nil))
	if retry.Code != http.StatusOK {
		t.Fatalf("DELETE retry status=%d body=%s, want 200", retry.Code, retry.Body.String())
	}
	remaining, err = base.GetByID(room.ID)
	if err != nil || remaining == nil || remaining.AdminToken != "" {
		t.Fatalf("DB token was not cleared on retry: room=%#v err=%v", remaining, err)
	}
}

func TestRegenerateAdminTokenReturnsPendingWhenFileCleanupFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	room, cleanup := createTokenPathFixture(t)
	defer cleanup()
	base := roomStorage
	roomTokenDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID), "tshock")
	if err := os.Mkdir(filepath.Join(roomTokenDir, "setup-code.txt"), 0700); err != nil {
		t.Fatalf("create invalid setup token directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomTokenDir, "authcode.txt"), []byte("secret"), 0600); err != nil {
		t.Fatalf("write auth token: %v", err)
	}
	roomStorage = base

	router := gin.New()
	router.POST("/rooms/:id/admin-token/regenerate", RegenerateAdminToken)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/rooms/%d/admin-token/regenerate", room.ID), nil))
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "ROOM_ADMIN_TOKEN_FILE_CLEANUP_PENDING") {
		t.Fatalf("REGENERATE status=%d body=%s, want retryable file pending", response.Code, response.Body.String())
	}
	if _, err := os.Stat(filepath.Join(roomTokenDir, "authcode.txt")); !os.IsNotExist(err) {
		t.Fatalf("auth token file was not removed: %v", err)
	}
	if info, err := os.Stat(filepath.Join(roomTokenDir, "setup-code.txt")); err != nil || !info.IsDir() {
		t.Fatalf("invalid setup path should remain for manual repair: info=%v err=%v", info, err)
	}
}

func TestRegenerateAdminTokenReturnsPendingWhenDatabaseUpdateFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	room, cleanup := createTokenPathFixture(t)
	defer cleanup()
	base := roomStorage
	if err := base.UpdateAdminToken(room.ID, "/auth 222222"); err != nil {
		t.Fatalf("seed admin token: %v", err)
	}
	roomTokenDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID), "tshock")
	if err := os.WriteFile(filepath.Join(roomTokenDir, "authcode.txt"), []byte("secret"), 0600); err != nil {
		t.Fatalf("write auth token: %v", err)
	}
	failure := &adminTokenUpdateFailureStorage{RoomStorage: base, err: errors.New("injected regenerate db failure")}
	roomStorage = failure
	t.Cleanup(func() { roomStorage = base })

	router := gin.New()
	router.POST("/rooms/:id/admin-token/regenerate", RegenerateAdminToken)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/rooms/%d/admin-token/regenerate", room.ID), nil))
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "ROOM_ADMIN_TOKEN_DB_UPDATE_PENDING") {
		t.Fatalf("REGENERATE status=%d body=%s, want retryable DB pending", response.Code, response.Body.String())
	}
	if _, err := os.Stat(filepath.Join(roomTokenDir, "authcode.txt")); !os.IsNotExist(err) {
		t.Fatalf("auth token file was not removed before DB failure: %v", err)
	}
	remaining, err := base.GetByID(room.ID)
	if err != nil || remaining == nil || remaining.AdminToken == "" {
		t.Fatalf("DB token should remain for retry after failed regenerate clear: room=%#v err=%v", remaining, err)
	}

	failure.err = nil
	retry := httptest.NewRecorder()
	router.ServeHTTP(retry, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/rooms/%d/admin-token/regenerate", room.ID), nil))
	if retry.Code != http.StatusOK {
		t.Fatalf("REGENERATE retry status=%d body=%s, want 200", retry.Code, retry.Body.String())
	}
	remaining, err = base.GetByID(room.ID)
	if err != nil || remaining == nil || remaining.AdminToken != "" {
		t.Fatalf("DB token was not cleared on regenerate retry: room=%#v err=%v", remaining, err)
	}
}
