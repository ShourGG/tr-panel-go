package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

const fakeSecret = "0123456789ABCDEF0123456789ABCDEF"

func TestRedactQueryForLog(t *testing.T) {
	cases := map[string]string{
		"":                                    "",
		"lines=50":                            "lines=50",
		"token=" + fakeSecret:                 "token=REDACTED",
		"lines=50&token=" + fakeSecret:        "lines=50&token=REDACTED",
		"token=" + fakeSecret + "&lines=50":   "token=REDACTED&lines=50",
		"TOKEN=" + fakeSecret:                 "TOKEN=REDACTED",
		"%74oken=" + fakeSecret:               "%74oken=REDACTED",
		"access_token=a&setupToken=b&key=c":   "access_token=REDACTED&setupToken=REDACTED&key=REDACTED",
		"apikey=a&steamApiKey=b&api_key=c":    "apikey=REDACTED&steamApiKey=REDACTED&api_key=REDACTED",
		"password=a&newPassword=b&pwd=c":      "password=REDACTED&newPassword=REDACTED&pwd=REDACTED",
		"secret=a;ticket=b&sig=c":             "secret=REDACTED;ticket=REDACTED&sig=REDACTED",
		"token=":                              "token=REDACTED",
		"token&lines=1":                       "token&lines=1",
		"search=token&page=2&monkey=1":        "search=token&page=2&monkey=1",
		"path=%2Fdata%2Fkey.txt&archive=true": "path=%2Fdata%2Fkey.txt&archive=true",
		"a=1&&token=x":                        "a=1&&token=REDACTED",
	}
	for raw, want := range cases {
		if got := RedactQueryForLog(raw); got != want {
			t.Errorf("RedactQueryForLog(%q)=%q, want %q", raw, got, want)
		}
	}
}

// For requests without credentials the line must be byte-identical to gin's
// stock logger, except for the timestamp and latency fields.
func TestAccessLoggerKeepsGinDefaultLayout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	run := func(logger gin.HandlerFunc, target string) {
		router := gin.New()
		router.Use(logger)
		router.GET("/api/rooms/:id", func(c *gin.Context) { c.String(http.StatusTeapot, "ok") })
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.RemoteAddr = "198.51.100.7:5555"
		router.ServeHTTP(httptest.NewRecorder(), request)
	}
	volatile := regexp.MustCompile(`^\[GIN\] \d{4}/\d{2}/\d{2} - \d{2}:\d{2}:\d{2} \| (\d{3}) \| +\S+ \|`)
	normalize := func(line string) string {
		return volatile.ReplaceAllString(line, "[GIN] <time> | $1 | <latency> |")
	}

	for _, target := range []string{"/api/rooms/3", "/api/rooms/3?lines=50&page=2", "/missing?x=%22y%22"} {
		var stock, redacted bytes.Buffer
		run(gin.LoggerWithWriter(&stock), target)
		run(AccessLogger(&redacted), target)
		if stock.Len() == 0 {
			t.Fatalf("stock logger wrote nothing for %s", target)
		}
		if got, want := normalize(redacted.String()), normalize(stock.String()); got != want {
			t.Fatalf("layout differs for %s:\n got %q\nwant %q", target, got, want)
		}
	}

	var redacted bytes.Buffer
	run(AccessLogger(&redacted, "/api/rooms/"), "/api/rooms/"+fakeSecret+"?token="+fakeSecret+"&lines=5")
	if strings.Contains(redacted.String(), fakeSecret) || !strings.Contains(redacted.String(), `"/api/rooms/REDACTED?token=REDACTED&lines=5"`) {
		t.Fatalf("access log did not redact path prefix and query token: %q", redacted.String())
	}
}

// gin dumps the request line of a panicking request in debug mode (and on
// every broken pipe); the query token must not survive that either.
func TestRecoveryRedactsDumpedRequestLine(t *testing.T) {
	previousMode := gin.Mode()
	gin.SetMode(gin.DebugMode)
	t.Cleanup(func() { gin.SetMode(previousMode) })

	var output bytes.Buffer
	router := gin.New()
	router.Use(Recovery(&output, "/api/downloads/files/"))
	router.GET("/api/ws", func(*gin.Context) { panic("injected handler panic") })
	router.GET("/api/downloads/files/:ticket", func(*gin.Context) { panic("injected ticket panic") })

	for _, target := range []string{
		"/api/ws?lines=5&token=" + fakeSecret,
		"/api/downloads/files/" + fakeSecret + "?apikey=" + fakeSecret,
	} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.Header.Set("Authorization", "Bearer "+fakeSecret)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("panic status=%d, want 500", response.Code)
		}
	}

	logged := output.String()
	if !strings.Contains(logged, "panic recovered") {
		t.Fatalf("recovery did not log the panic: %q", logged)
	}
	if strings.Contains(logged, fakeSecret) {
		t.Fatalf("recovery log leaked a credential: %q", logged)
	}
	for _, want := range []string{
		"GET /api/ws?lines=5&token=REDACTED HTTP/1.1",
		"GET /api/downloads/files/REDACTED?apikey=REDACTED HTTP/1.1",
	} {
		if !strings.Contains(logged, want) {
			t.Fatalf("recovery log is missing %q: %q", want, logged)
		}
	}
}

// gin's trailing-slash redirect runs no middleware and, in debug mode (the
// default on installs), prints "redirecting request 301: <path> --> <url>"
// with the full query string to gin.DefaultWriter.
func TestRedactGinDebugOutputRedactsTrailingSlashRedirects(t *testing.T) {
	previousMode := gin.Mode()
	previousWriter := gin.DefaultWriter
	t.Cleanup(func() {
		gin.SetMode(previousMode)
		gin.DefaultWriter = previousWriter
	})
	gin.SetMode(gin.DebugMode)
	var output bytes.Buffer
	gin.DefaultWriter = &output
	RedactGinDebugOutput("/api/downloads/backups/")
	wrapped := gin.DefaultWriter
	RedactGinDebugOutput("/api/downloads/backups/")
	if gin.DefaultWriter != wrapped {
		t.Fatal("a second RedactGinDebugOutput call wrapped the writer again")
	}

	router := gin.New()
	router.GET("/api/ws", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.GET("/api/downloads/backups/:ticket", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	for _, target := range []string{
		"/api/ws/?lines=5&token=" + fakeSecret,
		"/api/downloads/backups/" + fakeSecret + "/?apikey=" + fakeSecret,
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		if response.Code != http.StatusMovedPermanently {
			t.Fatalf("%s status=%d, want gin's trailing-slash redirect", target, response.Code)
		}
	}

	logged := output.String()
	if strings.Contains(logged, fakeSecret) {
		t.Fatalf("gin debug output leaked a credential: %q", logged)
	}
	for _, want := range []string{
		"[GIN-debug] redirecting request 301: /api/ws --> /api/ws?lines=5&token=REDACTED\n",
		"[GIN-debug] redirecting request 301: /api/downloads/backups/REDACTED --> /api/downloads/backups/REDACTED?apikey=REDACTED\n",
	} {
		if !strings.Contains(logged, want) {
			t.Fatalf("gin debug output is missing %q: %q", want, logged)
		}
	}

	// Everything else gin prints goes through untouched.
	output.Reset()
	const routeLine = "[GIN-debug] GET    /x?token=kept --> handler (1 handlers)\n"
	if n, err := gin.DefaultWriter.Write([]byte(routeLine)); err != nil || n != len(routeLine) || output.String() != routeLine {
		t.Fatalf("non-redirect output changed: n=%d err=%v %q", n, err, output.String())
	}
}
