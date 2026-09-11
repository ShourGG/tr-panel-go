package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// A cross-scope operation must reserve the shared scope before waiting for a
// concrete room. This test catches the otherwise easy-to-miss reverse lock
// order that can deadlock a shared-plugin copy against a room DELETE.
func TestSharedPluginRoomMutationAcquiresSharedScopeBeforeRoom(t *testing.T) {
	const roomID = 93001

	releaseRoom := lockRoomLifecycle(roomID)
	defer releaseRoom()

	completed := make(chan func(), 1)
	go func() {
		completed <- lockSharedPluginRoomMutation(roomID)
	}()

	waitForPluginCoordinatorState(t, 0, func(held bool, waiters int) bool {
		return held && waiters == 0
	}, "shared scope to be held before concrete room acquisition")
	waitForPluginCoordinatorState(t, roomID, func(held bool, waiters int) bool {
		return held && waiters == 1
	}, "concrete room waiter to be registered")

	select {
	case unlock := <-completed:
		unlock()
		t.Fatal("cross-scope mutation acquired while the concrete room writer was held")
	default:
	}

	releaseRoom()
	select {
	case unlock := <-completed:
		unlock()
	case <-time.After(2 * time.Second):
		t.Fatal("cross-scope mutation did not acquire after the concrete room released")
	}
	waitForPluginCoordinatorState(t, 0, func(held bool, waiters int) bool {
		return !held && waiters == 0
	}, "shared scope to be released")
}

func TestCopyPluginFromSharedQueuesSharedScopeBeforeRoomScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const roomID = 93002

	releaseRoom := lockRoomLifecycle(roomID)
	defer releaseRoom()

	router := gin.New()
	router.POST("/rooms/:id/plugins/copy", CopyPluginFromShared)
	responseDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		request := httptest.NewRequest(http.MethodPost, "/rooms/93002/plugins/copy", bytes.NewBufferString(`{}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		responseDone <- response
	}()

	waitForPluginCoordinatorState(t, 0, func(held bool, waiters int) bool {
		return held && waiters == 0
	}, "copy handler to hold shared scope")
	waitForPluginCoordinatorState(t, roomID, func(held bool, waiters int) bool {
		return held && waiters == 1
	}, "copy handler to wait on concrete room")
	select {
	case response := <-responseDone:
		t.Fatalf("copy handler completed before room release: status=%d body=%s", response.Code, response.Body.String())
	default:
	}

	releaseRoom()
	select {
	case response := <-responseDone:
		if response.Code != http.StatusBadRequest {
			t.Fatalf("copy handler status=%d body=%s, want malformed-body 400", response.Code, response.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("copy handler did not resume after room release")
	}
}

func TestUpdatePluginServerConfigQueuesBehindSharedLifecycleWriter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldService := pluginServerService
	pluginServerService = nil
	t.Cleanup(func() { pluginServerService = oldService })

	releaseShared := lockRoomLifecycle(0)
	defer releaseShared()

	router := gin.New()
	router.PUT("/plugin-server/config", UpdatePluginServerConfig)
	responseDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		body := bytes.NewBufferString(`{"port":7778,"maxPlayers":8,"password":"","worldName":"world","worldSize":1,"difficulty":0,"seed":"","worldEvil":"random","serverName":"Plugin"}`)
		request := httptest.NewRequest(http.MethodPut, "/plugin-server/config", body)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		responseDone <- response
	}()

	waitForPluginCoordinatorState(t, 0, func(held bool, waiters int) bool {
		return held && waiters == 1
	}, "config mutation to wait behind shared lifecycle writer")
	select {
	case response := <-responseDone:
		t.Fatalf("config handler completed while lifecycle writer held scope: status=%d body=%s", response.Code, response.Body.String())
	default:
	}

	releaseShared()
	select {
	case response := <-responseDone:
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("config handler status=%d body=%s, want uninitialized-service 500", response.Code, response.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("config handler did not resume after lifecycle writer release")
	}
}

func TestSharedPluginFileMutexSerializesConcurrentSharedAccess(t *testing.T) {
	firstUnlock := lockPluginServerFiles()
	secondAcquired := make(chan func(), 1)
	go func() { secondAcquired <- lockPluginServerFiles() }()

	select {
	case unlock := <-secondAcquired:
		unlock()
		firstUnlock()
		t.Fatal("second shared-file access bypassed the process-wide mutex")
	case <-time.After(50 * time.Millisecond):
	}

	firstUnlock()
	select {
	case unlock := <-secondAcquired:
		unlock()
	case <-time.After(2 * time.Second):
		t.Fatal("second shared-file access did not resume after release")
	}
}

func waitForPluginCoordinatorState(t *testing.T, roomID int, condition func(held bool, waiters int) bool, description string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		held, waiters := roomLifecycleLockState(roomID)
		if condition(held, waiters) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	held, waiters := roomLifecycleLockState(roomID)
	t.Fatalf("timed out waiting for %s: room=%d held=%v waiters=%d", description, roomID, held, waiters)
}
