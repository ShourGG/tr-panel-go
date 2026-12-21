package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// README and .env.example offer HTTPS_PROXY for reaching Steam. The public-IP
// lookup asks external sites for the caller's address, so through that proxy
// it would report the proxy's exit IP as this server's address. Its client
// must therefore connect directly whatever the proxy variables say. (Go reads
// those variables once per process, so the test checks the transport's proxy
// rule instead of relying on the variables it sets.)
func TestPublicIPLookupClientIgnoresTheProxyEnvironment(t *testing.T) {
	// Let Go read the real proxy variables first, so the ones set below can
	// never become the cached proxy setting of later tests.
	_, _ = http.ProxyFromEnvironment(httptest.NewRequest(http.MethodGet, "https://example.invalid/", nil))
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		http.Error(w, "this is the proxy", http.StatusBadGateway)
	}))
	defer proxy.Close()
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(name, proxy.URL)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	for name, client := range map[string]*http.Client{
		"shared client": publicIPLookupHTTPClient,
		"fresh client":  newPublicIPLookupHTTPClient(),
	} {
		transport, ok := client.Transport.(*http.Transport)
		if !ok || transport == nil || transport == http.DefaultTransport {
			t.Fatalf("%s: the lookup must use its own *http.Transport, got %T", name, client.Transport)
		}
		if transport.Proxy != nil {
			t.Fatalf("%s: the lookup transport has a Proxy func, so HTTPS_PROXY would carry the lookup", name)
		}
		if client.Timeout <= 0 || client.Timeout > publicIPLookupTimeout {
			t.Fatalf("%s: timeout = %s, want a bound of at most %s per endpoint", name, client.Timeout, publicIPLookupTimeout)
		}
	}
	if transport := http.DefaultTransport.(*http.Transport); transport.Proxy == nil {
		t.Fatal("the default transport lost its proxy support; Steam requests still need HTTPS_PROXY")
	}

	// End to end: with every proxy variable pointing at the proxy, the lookup
	// still reaches the endpoint itself.
	var direct atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		direct.Add(1)
		if strings.HasPrefix(r.RequestURI, "http") {
			t.Errorf("endpoint got a proxy-style request %q", r.RequestURI)
		}
		_, _ = io.WriteString(w, "203.0.113.7\n")
	}))
	defer endpoint.Close()
	usePublicIPLookupEndpoints(t, endpoint.URL)

	if ip := detectPublicIP(); ip != "203.0.113.7" {
		t.Fatalf("detectPublicIP() = %q, want the endpoint's answer", ip)
	}
	if direct.Load() != 1 || proxied.Load() != 0 {
		t.Fatalf("endpoint requests = %d, proxy requests = %d; want 1 and 0", direct.Load(), proxied.Load())
	}
}

// detectPublicIP must send every request through the proxy-free client.
func TestDetectPublicIPUsesTheDirectLookupClient(t *testing.T) {
	usePublicIPLookupEndpoints(t, "https://lookup-one.invalid/ip", "https://lookup-two.invalid/ip")
	var requested []string
	previous := publicIPLookupHTTPClient
	publicIPLookupHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requested = append(requested, r.URL.String())
		if r.Header.Get("User-Agent") == "" {
			t.Errorf("lookup request to %s has no User-Agent", r.URL)
		}
		if r.URL.Host == "lookup-one.invalid" {
			return nil, errors.New("unreachable")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(" 198.51.100.4 \n")), Header: http.Header{}}, nil
	})}
	t.Cleanup(func() { publicIPLookupHTTPClient = previous })

	if ip := detectPublicIP(); ip != "198.51.100.4" {
		t.Fatalf("detectPublicIP() = %q, want the second endpoint's answer", ip)
	}
	if len(requested) != 2 || requested[0] != "https://lookup-one.invalid/ip" || requested[1] != "https://lookup-two.invalid/ip" {
		t.Fatalf("requests = %q, want both endpoints in order through the lookup client", requested)
	}
}

func usePublicIPLookupEndpoints(t *testing.T, endpoints ...string) {
	t.Helper()
	previous := publicIPLookupEndpoints
	publicIPLookupEndpoints = endpoints
	t.Cleanup(func() { publicIPLookupEndpoints = previous })
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
