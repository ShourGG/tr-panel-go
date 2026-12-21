package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

const routerNotFoundIndexHTML = "<!doctype html><title>qa</title>"

func newNotFoundContractRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	return SetupRouter(fstest.MapFS{
		"web/dist/index.html":    &fstest.MapFile{Data: []byte(routerNotFoundIndexHTML)},
		"web/dist/favicon.ico":   &fstest.MapFile{Data: []byte("icon")},
		"web/dist/assets/app.js": &fstest.MapFile{Data: []byte("console.log('qa')")},
	})
}

func serveNotFoundContractRequest(router *gin.Engine, method, target string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, nil)
	request.RemoteAddr = "127.0.0.1:43124"
	router.ServeHTTP(response, request)
	return response
}

// v1.5.6 QA: every unknown /api path, for any method, was answered 200 with
// the single-page app's index.html, so DELETE /api/worlds/..%2Fx.wld (refused
// by routing, nothing deleted) or a mistyped endpoint looked like a success.
func TestUnknownAPIPathsAnswerJSONNotFound(t *testing.T) {
	router := newNotFoundContractRouter(t)
	for _, request := range []struct{ method, target string }{
		{http.MethodGet, "/api/nonexistent"},
		{http.MethodDelete, "/api/nonexistent"},
		{http.MethodPost, "/api/rooms/1/unknown-action"},
		{http.MethodDelete, "/api/worlds/..%2Fcanary-outside.wld"},
		{http.MethodDelete, "/api/worlds/../canary-outside.wld"},
		{http.MethodDelete, "/api/worlds/%2E%2E%2Fcanary-outside.wld"},
		{http.MethodDelete, "/api/worlds/a/b/deep.wld"},
		{http.MethodDelete, "/api/worlds/%2Fetc%2Fpasswd"},
		{http.MethodGet, "/api"},
		{http.MethodGet, "/api/"},
		// A path that exists only for other methods has no handler either.
		{http.MethodPut, "/api/health"},
		{http.MethodPatch, "/api/rooms"},
	} {
		response := serveNotFoundContractRequest(router, request.method, request.target)
		if response.Code != http.StatusNotFound {
			t.Errorf("%s %s = HTTP %d %q, want 404", request.method, request.target, response.Code, response.Body.String())
			continue
		}
		if contentType := response.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
			t.Errorf("%s %s Content-Type = %q, want JSON", request.method, request.target, contentType)
		}
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Errorf("%s %s body %q is not JSON: %v", request.method, request.target, response.Body.String(), err)
			continue
		}
		want := map[string]any{"success": false, "code": "API_NOT_FOUND", "message": "接口不存在"}
		if len(body) != len(want) || body["success"] != false || body["code"] != want["code"] || body["message"] != want["message"] {
			t.Errorf("%s %s body = %v, want %v", request.method, request.target, body, want)
		}
	}
}

// The single-page app, its files and the real API routes are unaffected.
func TestNotFoundFallbackKeepsServingTheAppAndRealRoutes(t *testing.T) {
	router := newNotFoundContractRouter(t)
	for _, target := range []string{"/", "/rooms", "/install?focus=steamcmd", "/workshop/", "/apiary"} {
		response := serveNotFoundContractRequest(router, http.MethodGet, target)
		if response.Code != http.StatusOK || response.Body.String() != routerNotFoundIndexHTML ||
			!strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") {
			t.Errorf("GET %s = HTTP %d %q (%s), want the app's index.html", target, response.Code,
				response.Body.String(), response.Header().Get("Content-Type"))
		}
	}
	for target, want := range map[string]string{"/assets/app.js": "console.log('qa')", "/favicon.ico": "icon"} {
		response := serveNotFoundContractRequest(router, http.MethodGet, target)
		if response.Code != http.StatusOK || response.Body.String() != want {
			t.Errorf("GET %s = HTTP %d %q, want the file", target, response.Code, response.Body.String())
		}
	}

	if response := serveNotFoundContractRequest(router, http.MethodGet, "/api/health"); response.Code != http.StatusOK ||
		strings.Contains(response.Body.String(), "API_NOT_FOUND") {
		t.Errorf("GET /api/health = HTTP %d %q, want the health handler", response.Code, response.Body.String())
	}
	// Registered routes answer through their own handlers and middleware,
	// here without credentials.
	for _, request := range []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "/api/rooms", http.StatusUnauthorized},
		{http.MethodDelete, "/api/worlds/x.wld", http.StatusUnauthorized},
		{http.MethodGet, "/api/downloads/files/not-a-ticket", http.StatusUnauthorized},
		{http.MethodGet, "/api/ws", http.StatusUnauthorized},
		{http.MethodGet, "/ws/panel/logs", http.StatusUnauthorized},
	} {
		response := serveNotFoundContractRequest(router, request.method, request.target)
		if response.Code != request.want || strings.Contains(response.Body.String(), "API_NOT_FOUND") {
			t.Errorf("%s %s = HTTP %d %q, want %d from its handler", request.method, request.target,
				response.Code, response.Body.String(), request.want)
		}
	}
}

func TestIsAPIRequestPath(t *testing.T) {
	for requestPath, want := range map[string]bool{
		"/api":                  true,
		"/api/":                 true,
		"/api/rooms":            true,
		"/api/../index.html":    true,
		"//api/rooms":           true,
		"/x/../api/rooms":       true,
		"/apiary":               false,
		"/rooms":                false,
		"/":                     false,
		"/assets/api/thing.js":  false,
		"/workshop/api-key-faq": false,
	} {
		if got := isAPIRequestPath(requestPath); got != want {
			t.Errorf("isAPIRequestPath(%q) = %v, want %v", requestPath, got, want)
		}
	}
}
