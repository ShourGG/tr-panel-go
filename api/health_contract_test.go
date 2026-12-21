package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"terraria-panel/buildinfo"

	"github.com/gin-gonic/gin"
)

func TestHealthRouteIsStorageIndependentAndOutsideAPIRateLimits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := SetupRouter(fstest.MapFS{
		"web/dist/index.html": &fstest.MapFile{Data: []byte("<!doctype html><title>qa</title>")},
	})

	// The general API limiter has a burst of 60 requests. Reusing one client IP
	// for more requests proves this service-manager endpoint is registered
	// outside both API limiters.
	for requestNumber := 1; requestNumber <= 80; requestNumber++ {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		request.RemoteAddr = "127.0.0.1:43123"
		router.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("health request %d returned HTTP %d: %s", requestNumber, response.Code, response.Body.String())
		}
		if got := response.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("health request %d Cache-Control = %q, want no-store", requestNumber, got)
		}

		var payload struct {
			Success bool   `json:"success"`
			Status  string `json:"status"`
			Service string `json:"service"`
			Version string `json:"version"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("health request %d returned invalid JSON: %v", requestNumber, err)
		}
		// tr.sh's menu [4] reads the version to refuse a downgrade.
		if !payload.Success || payload.Status != "ok" || payload.Service != "tr-panel" || payload.Version != buildinfo.Version {
			t.Fatalf("health request %d returned unexpected payload: %+v", requestNumber, payload)
		}
	}
}
