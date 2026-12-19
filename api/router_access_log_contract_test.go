package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"terraria-panel/middleware"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

// The frontend puts the admin JWT into WebSocket URLs as ?token= and file
// downloads carry signed tickets in the path. gin's default access logger
// wrote both verbatim to stdout, i.e. into the systemd journal.
func TestRouterAccessLogRedactsCredentialsInRequestTargets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var logs bytes.Buffer
	oldWriter := gin.DefaultWriter
	gin.DefaultWriter = &logs
	t.Cleanup(func() { gin.DefaultWriter = oldWriter })

	router := SetupRouter(fstest.MapFS{
		"web/dist/index.html": &fstest.MapFile{Data: []byte("<!doctype html><title>qa</title>")},
	})

	adminToken, err := middleware.GenerateToken(&models.User{ID: 1, Username: "admin", Role: "admin"})
	if err != nil {
		t.Fatalf("generate admin token: %v", err)
	}
	const ticket = "eyJhbGciOiJIUzI1NiJ9.download-ticket-claims.ticket-signature"
	const otherSecret = "0123456789ABCDEF0123456789ABCDEF"
	escapedToken := url.QueryEscape(adminToken)

	requests := []struct {
		target string
		want   string
	}{
		{"/api/ws?token=" + escapedToken, `"/api/ws?token=REDACTED"`},
		{"/ws/panel/logs?lines=50&token=" + escapedToken, `"/ws/panel/logs?lines=50&token=REDACTED"`},
		{"/api/ws/rooms/3/logs?token=" + escapedToken + "&tail=1", `"/api/ws/rooms/3/logs?token=REDACTED&tail=1"`},
		{"/api/files/download?path=a.txt&token=" + escapedToken, `"/api/files/download?path=a.txt&token=REDACTED"`},
		{"/api/downloads/backups/" + ticket, `"/api/downloads/backups/REDACTED"`},
		{"/api/downloads/files/" + ticket, `"/api/downloads/files/REDACTED"`},
		// Names are matched after query unescaping and case folding, like the
		// server reads them; semicolons are treated as separators too.
		{"/api/health?%74oken=" + otherSecret + "&KEY=" + otherSecret + "&steamApiKey=" + otherSecret + "&password=" + otherSecret + "&lines=10;secret=" + otherSecret,
			`"/api/health?%74oken=REDACTED&KEY=REDACTED&steamApiKey=REDACTED&password=REDACTED&lines=10;secret=REDACTED"`},
		{"/api/health?page=2&search=token", `"/api/health?page=2&search=token"`},
	}
	for _, request := range requests {
		response := httptest.NewRecorder()
		httpRequest := httptest.NewRequest(http.MethodGet, request.target, nil)
		httpRequest.RemoteAddr = "192.0.2.10:40000"
		router.ServeHTTP(response, httpRequest)
	}

	output := logs.String()
	for _, secret := range []string{adminToken, escapedToken, ticket, otherSecret} {
		if strings.Contains(output, secret) {
			t.Fatalf("access log leaked a credential %q:\n%s", secret, output)
		}
	}
	for _, request := range requests {
		if !strings.Contains(output, request.want) {
			t.Fatalf("access log is missing redacted target %s:\n%s", request.want, output)
		}
	}

	// Apart from the redacted target the line keeps gin's default layout, so
	// existing journal greps keep working.
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) != len(requests) {
		t.Fatalf("access log lines=%d, want %d:\n%s", len(lines), len(requests), output)
	}
	layout := regexp.MustCompile(`^\[GIN\] \d{4}/\d{2}/\d{2} - \d{2}:\d{2}:\d{2} \| \d{3} \| +\S+ \| +192\.0\.2\.10 \| GET +"[^"]+"$`)
	for _, line := range lines {
		if !layout.MatchString(line) {
			t.Fatalf("access log line does not keep gin's default layout: %q", line)
		}
	}
}

// gin answers a request with a stray trailing slash with a redirect before any
// middleware runs; in debug mode (installs run gin in debug mode unless
// ENV=production) it logs that redirect, query string included, to stdout.
func TestRouterTrailingSlashRedirectDoesNotLogCredentials(t *testing.T) {
	previousMode := gin.Mode()
	gin.SetMode(gin.DebugMode)
	var logs bytes.Buffer
	oldWriter := gin.DefaultWriter
	gin.DefaultWriter = &logs
	t.Cleanup(func() {
		gin.SetMode(previousMode)
		gin.DefaultWriter = oldWriter
	})

	router := SetupRouter(fstest.MapFS{
		"web/dist/index.html": &fstest.MapFile{Data: []byte("<!doctype html><title>qa</title>")},
	})
	adminToken, err := middleware.GenerateToken(&models.User{ID: 1, Username: "admin", Role: "admin"})
	if err != nil {
		t.Fatalf("generate admin token: %v", err)
	}
	const ticket = "eyJhbGciOiJIUzI1NiJ9.download-ticket-claims.ticket-signature"
	escapedToken := url.QueryEscape(adminToken)

	for _, target := range []string{
		"/api/ws/?token=" + escapedToken,
		"/ws/panel/logs/?lines=50&token=" + escapedToken,
		"/api/downloads/backups/" + ticket + "/",
		"/api/downloads/files/" + ticket + "/?token=" + escapedToken,
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		if response.Code != http.StatusMovedPermanently {
			t.Fatalf("%s status=%d, want a trailing-slash redirect", target, response.Code)
		}
	}

	output := logs.String()
	for _, secret := range []string{adminToken, escapedToken, ticket} {
		if strings.Contains(output, secret) {
			t.Fatalf("gin debug output leaked a credential %q:\n%s", secret, output)
		}
	}
	for _, want := range []string{
		"redirecting request 301: /api/ws --> /api/ws?token=REDACTED",
		"redirecting request 301: /ws/panel/logs --> /ws/panel/logs?lines=50&token=REDACTED",
		"redirecting request 301: /api/downloads/backups/REDACTED --> /api/downloads/backups/REDACTED\n",
		"redirecting request 301: /api/downloads/files/REDACTED --> /api/downloads/files/REDACTED?token=REDACTED",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("gin debug output is missing %q:\n%s", want, output)
		}
	}
}
