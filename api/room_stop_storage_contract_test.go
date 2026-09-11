package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestStopRoomFailsClosedWhenStorageIsUnavailable(t *testing.T) {
	oldStorage := roomStorage
	roomStorage = nil
	t.Cleanup(func() { roomStorage = oldStorage })

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/rooms/:id/stop", StopRoom)

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/rooms/90101/stop", nil))

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("STOP unavailable-storage status=%d body=%s, want %d", response.Code, response.Body.String(), http.StatusInternalServerError)
	}
	if !strings.Contains(response.Body.String(), "房间存储未初始化") {
		t.Fatalf("STOP unavailable-storage body=%s, want initialization error", response.Body.String())
	}
}
