package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPluginRoomHandlersFailClosedWhenStorageIsUnavailable(t *testing.T) {
	oldStorage := roomStorage
	roomStorage = nil
	t.Cleanup(func() { roomStorage = oldStorage })

	gin.SetMode(gin.TestMode)
	tests := []struct {
		name    string
		method  string
		target  string
		body    string
		wantMsg string
	}{
		{
			name:    "list",
			method:  http.MethodGet,
			target:  "/rooms/90201/plugins",
			wantMsg: "Room storage is not initialized",
		},
		{
			name:    "delete",
			method:  http.MethodDelete,
			target:  "/rooms/90202/plugins/Fixture.dll",
			wantMsg: "Room storage is not initialized",
		},
		{
			name:    "toggle",
			method:  http.MethodPut,
			target:  "/rooms/90203/plugins/Fixture.dll",
			body:    `{"enabled":true}`,
			wantMsg: "Room storage is not initialized",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			router := gin.New()
			router.GET("/rooms/:id/plugins", GetPlugins)
			router.DELETE("/rooms/:id/plugins/:name", DeletePlugin)
			router.PUT("/rooms/:id/plugins/:name", TogglePlugin)
			request := httptest.NewRequest(testCase.method, testCase.target, bytes.NewBufferString(testCase.body))
			if testCase.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusInternalServerError {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body.String(), http.StatusInternalServerError)
			}
			if !strings.Contains(response.Body.String(), testCase.wantMsg) {
				t.Fatalf("body=%s, want %q", response.Body.String(), testCase.wantMsg)
			}
		})
	}
}
