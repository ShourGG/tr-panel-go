package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRoomHandlersFailClosedWhenStorageIsUnavailable(t *testing.T) {
	oldStorage := roomStorage
	roomStorage = nil
	t.Cleanup(func() { roomStorage = oldStorage })

	gin.SetMode(gin.TestMode)
	tests := []struct {
		name   string
		method string
		target string
		body   string
	}{
		{name: "list", method: http.MethodGet, target: "/rooms"},
		{name: "create", method: http.MethodPost, target: "/rooms", body: `{}`},
		{name: "update", method: http.MethodPut, target: "/rooms/90301", body: `{}`},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			router := gin.New()
			router.GET("/rooms", GetRooms)
			router.POST("/rooms", CreateRoom)
			router.PUT("/rooms/:id", UpdateRoom)
			request := httptest.NewRequest(testCase.method, testCase.target, bytes.NewBufferString(testCase.body))
			if testCase.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusInternalServerError {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body.String(), http.StatusInternalServerError)
			}
			if !strings.Contains(response.Body.String(), "房间存储未初始化") {
				t.Fatalf("body=%s, want initialization error", response.Body.String())
			}
		})
	}
}
