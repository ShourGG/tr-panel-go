package api

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const workshopTransportTestResponse = `{"response":{"total":1,"publishedfiledetails":[{"publishedfileid":"2619954303","title":"Recipe Browser"}]}}`

func TestSteamWorkshopHTTPClientUsesDedicatedBoundedTransport(t *testing.T) {
	transport, ok := steamWorkshopHTTPClient.Transport.(*http.Transport)
	if !ok || transport == nil || transport == http.DefaultTransport {
		t.Fatalf("Workshop client must use its own *http.Transport, got %T", steamWorkshopHTTPClient.Transport)
	}
	timeouts := steamWorkshopDefaultTransportTimeouts
	if timeouts.dial <= 0 || transport.DialContext == nil {
		t.Fatalf("dial timeout = %s (DialContext set: %t), want a bounded dial", timeouts.dial, transport.DialContext != nil)
	}
	if transport.TLSHandshakeTimeout <= 0 || transport.TLSHandshakeTimeout != timeouts.tlsHandshake {
		t.Fatalf("TLS handshake timeout = %s, want %s", transport.TLSHandshakeTimeout, timeouts.tlsHandshake)
	}
	// A stalled request must end inside the transport, which releases its
	// HTTP/2 stream before Do returns, before the per-attempt context expires.
	if transport.ResponseHeaderTimeout <= 0 || transport.ResponseHeaderTimeout >= steamWorkshopRequestTTL {
		t.Fatalf("response header timeout = %s, want > 0 and < per-attempt timeout %s", transport.ResponseHeaderTimeout, steamWorkshopRequestTTL)
	}
	if transport.HTTP2 == nil || transport.HTTP2.SendPingTimeout <= 0 || transport.HTTP2.PingTimeout <= 0 {
		t.Fatalf("HTTP/2 health check not configured: %+v", transport.HTTP2)
	}
	if detect := transport.HTTP2.SendPingTimeout + transport.HTTP2.PingTimeout; detect >= steamWorkshopSearchTTL {
		t.Fatalf("a dead HTTP/2 connection is detected after %s, want less than one search budget %s", detect, steamWorkshopSearchTTL)
	}
	// Keep what the default transport offered: HTTP/2 and HTTPS_PROXY support.
	if !transport.ForceAttemptHTTP2 || transport.Proxy == nil {
		t.Fatalf("ForceAttemptHTTP2=%t Proxy set=%t, want both kept from the default transport", transport.ForceAttemptHTTP2, transport.Proxy != nil)
	}
}

// README and .env.example tell users to reach Steam through HTTPS_PROXY /
// NO_PROXY, so the Workshop transport must resolve its proxy from the
// environment exactly like http.DefaultTransport does. (Go reads those
// variables once per process, which is why the docs ask for a restart.)
func TestSteamWorkshopTransportUsesProxyFromEnvironment(t *testing.T) {
	for name, transport := range map[string]*http.Transport{
		"shared client":   steamWorkshopHTTPClient.Transport.(*http.Transport),
		"fresh transport": newSteamWorkshopHTTPTransport(steamWorkshopDefaultTransportTimeouts),
	} {
		if transport.Proxy == nil {
			t.Fatalf("%s: no Proxy func, HTTPS_PROXY would be ignored", name)
		}
		if got, want := reflect.ValueOf(transport.Proxy).Pointer(), reflect.ValueOf(http.ProxyFromEnvironment).Pointer(); got != want {
			t.Fatalf("%s: Proxy is not http.ProxyFromEnvironment", name)
		}
	}
}

// The public-IP lookup bypasses HTTPS_PROXY (see
// TestPublicIPLookupClientIgnoresTheProxyEnvironment), so it fails on a server
// that can reach the internet only through the proxy. README and .env.example
// tell those users, and users behind NAT, to set SERVER_IP, which must win
// without any lookup.
func TestServerIPSkipsPublicIPLookupThroughProxy(t *testing.T) {
	// The fixture starts from an empty cache and replaces the external
	// lookup with one that blocks, so a lookup started in the background
	// stays visible as running until the cleanup releases it.
	fake := usePublicIPLookupFixture(t)
	var interfaceLookups atomic.Int32
	publicIPMutex.Lock()
	publicIPInterfaceLookup = func() string {
		interfaceLookups.Add(1)
		return "198.51.100.9"
	}
	publicIPMutex.Unlock()
	t.Setenv("SERVER_IP", " 203.0.113.10 ")

	if ip, detecting := getConfiguredPublicIPStatus(); ip != "203.0.113.10" || detecting {
		t.Fatalf("getConfiguredPublicIPStatus() = (%q, %t), want SERVER_IP and no detection", ip, detecting)
	}
	if got := getServerIP(); got != "203.0.113.10" {
		t.Fatalf("getServerIP() = %q, want SERVER_IP", got)
	}
	publicIPMutex.Lock()
	running, lookedUp := publicIPLookupRunning, !lastPublicIPLookupAt.IsZero()
	publicIPMutex.Unlock()
	if running || lookedUp || fake.calls.Load() != 0 {
		t.Fatalf("SERVER_IP is set, but the panel still looked its public IP up over HTTP (running=%t finished=%t calls=%d)",
			running, lookedUp, fake.calls.Load())
	}
	if n := interfaceLookups.Load(); n != 0 {
		t.Fatalf("SERVER_IP is set, but the panel still inspected %d interface address lists", n)
	}
}

// workshopBlackholeProxy forwards TCP connections to an upstream server until
// blackhole is called. From then on every connection accepted so far stays
// open but silently drops traffic in both directions, like a route whose
// packets are discarded without a reset.
type workshopBlackholeProxy struct {
	listener net.Listener
	upstream string
	accepted atomic.Int32
	mu       sync.Mutex
	conns    []*workshopProxiedConn
}

type workshopProxiedConn struct {
	client, server net.Conn
	dark           atomic.Bool
	clientClosed   chan struct{}
}

func newWorkshopBlackholeProxy(t *testing.T, upstream string) *workshopBlackholeProxy {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for proxy: %v", err)
	}
	proxy := &workshopBlackholeProxy{listener: listener, upstream: upstream}
	go proxy.serve()
	t.Cleanup(proxy.close)
	return proxy
}

func (p *workshopBlackholeProxy) serve() {
	for {
		client, err := p.listener.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", p.upstream)
		if err != nil {
			_ = client.Close()
			continue
		}
		conn := &workshopProxiedConn{client: client, server: server, clientClosed: make(chan struct{})}
		p.mu.Lock()
		p.conns = append(p.conns, conn)
		p.mu.Unlock()
		p.accepted.Add(1)
		go func() {
			conn.pipe(server, client)
			close(conn.clientClosed)
		}()
		go conn.pipe(client, server)
	}
}

func (c *workshopProxiedConn) pipe(dst, src net.Conn) {
	buffer := make([]byte, 32*1024)
	for {
		n, err := src.Read(buffer)
		if n > 0 && !c.dark.Load() {
			if _, writeErr := dst.Write(buffer[:n]); writeErr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *workshopBlackholeProxy) blackhole() []*workshopProxiedConn {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, conn := range p.conns {
		conn.dark.Store(true)
	}
	return append([]*workshopProxiedConn(nil), p.conns...)
}

func (p *workshopBlackholeProxy) close() {
	_ = p.listener.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, conn := range p.conns {
		_ = conn.client.Close()
		_ = conn.server.Close()
	}
}

// useWorkshopTransportThroughProxy installs the production Workshop transport,
// built with the given timeouts, but dialing the black-hole proxy in front of
// an HTTP/2 test server instead of api.steampowered.com.
func useWorkshopTransportThroughProxy(t *testing.T, timeouts steamWorkshopTransportTimeouts, handler http.Handler) (*workshopBlackholeProxy, *atomic.Int32) {
	t.Helper()
	t.Setenv("STEAM_API_KEY", workshopFakeSteamAPIKey)
	if handler == nil {
		handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, workshopTransportTestResponse)
		})
	}
	var nonHTTP2 atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			nonHTTP2.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)

	proxy := newWorkshopBlackholeProxy(t, server.Listener.Addr().String())
	transport := newSteamWorkshopHTTPTransport(timeouts)
	dialer := &net.Dialer{Timeout: time.Second}
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp", proxy.listener.Addr().String())
	}
	transport.TLSClientConfig = &tls.Config{
		RootCAs:    server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		ServerName: "example.com",
	}

	oldClient := steamWorkshopHTTPClient
	oldTTL := steamWorkshopRequestTTL
	oldRetryDelay := steamWorkshopRetryDelay
	steamWorkshopHTTPClient = &http.Client{Transport: transport}
	steamWorkshopRequestTTL = 5 * time.Second
	steamWorkshopRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		steamWorkshopHTTPClient = oldClient
		steamWorkshopRequestTTL = oldTTL
		steamWorkshopRetryDelay = oldRetryDelay
	})
	return proxy, &nonHTTP2
}

func warmUpWorkshopConnection(t *testing.T, proxy *workshopBlackholeProxy, nonHTTP2 *atomic.Int32) {
	t.Helper()
	for i := 0; i < 2; i++ {
		if _, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, ""); err != nil {
			t.Fatalf("warm-up request %d: %v", i+1, err)
		}
	}
	if got := proxy.accepted.Load(); got != 1 {
		t.Fatalf("warm-up used %d connections, want one reused connection", got)
	}
	if got := nonHTTP2.Load(); got != 0 {
		t.Fatalf("%d warm-up requests did not use HTTP/2", got)
	}
}

func TestFetchSteamWorkshopQueryDialsFreshConnectionAfterStall(t *testing.T) {
	proxy, nonHTTP2 := useWorkshopTransportThroughProxy(t, steamWorkshopTransportTimeouts{
		dial:           time.Second,
		tlsHandshake:   time.Second,
		responseHeader: 200 * time.Millisecond,
		// No health check here: this test covers the explicit drop after a failed attempt.
	}, nil)
	warmUpWorkshopConnection(t, proxy, nonHTTP2)

	proxy.blackhole()
	startedAt := time.Now()
	result, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
	if err != nil {
		t.Fatalf("search after the pooled connection stalled: %v (connections dialed: %d)", err, proxy.accepted.Load())
	}
	if len(result.Response.PublishedFiles) != 1 {
		t.Fatalf("unexpected Workshop payload after reconnect: %+v", result.Response)
	}
	if got := proxy.accepted.Load(); got != 2 {
		t.Fatalf("connections dialed = %d, want 2 (the retry must not reuse the stalled connection)", got)
	}
	if elapsed := time.Since(startedAt); elapsed > 2*time.Second {
		t.Fatalf("recovering from a stalled connection took %s", elapsed)
	}

	// Later searches keep using the fresh connection.
	if _, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, ""); err != nil {
		t.Fatalf("search after recovery: %v", err)
	}
	if got := proxy.accepted.Load(); got != 2 {
		t.Fatalf("connections dialed after recovery = %d, want 2", got)
	}
}

func TestSteamWorkshopTransportHealthCheckClosesDeadHTTP2Connection(t *testing.T) {
	proxy, nonHTTP2 := useWorkshopTransportThroughProxy(t, steamWorkshopTransportTimeouts{
		dial:           time.Second,
		tlsHandshake:   time.Second,
		responseHeader: 5 * time.Second,
		http2ReadIdle:  100 * time.Millisecond,
		http2Ping:      100 * time.Millisecond,
	}, nil)
	warmUpWorkshopConnection(t, proxy, nonHTTP2)

	// The idle pooled connection goes dark with no request in flight: the
	// health check must notice the unanswered ping and close it by itself.
	dark := proxy.blackhole()
	select {
	case <-dark[0].clientClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("the transport kept a black-holed HTTP/2 connection open")
	}

	startedAt := time.Now()
	if _, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, ""); err != nil {
		t.Fatalf("search after the dead connection was closed: %v", err)
	}
	if got := proxy.accepted.Load(); got != 2 {
		t.Fatalf("connections dialed = %d, want 2", got)
	}
	if elapsed := time.Since(startedAt); elapsed > time.Second {
		t.Fatalf("search after health-check close took %s; it waited on the dead connection", elapsed)
	}
}

func TestFetchSteamWorkshopQueryClassifiesResponseHeaderTimeout(t *testing.T) {
	var attempts atomic.Int32
	useWorkshopTransportThroughProxy(t, steamWorkshopTransportTimeouts{
		dial:           time.Second,
		tlsHandshake:   time.Second,
		responseHeader: 100 * time.Millisecond,
	}, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		<-r.Context().Done()
	}))

	startedAt := time.Now()
	_, err := fetchSteamWorkshopQueryPage(t.Context(), "3", 1, 10, "")
	if err == nil || err.Error() != "Steam Workshop 请求超时，请稍后重试" {
		t.Fatalf("error = %v, want the classified timeout", err)
	}
	if errors.Is(err, errSteamAPIKeyInvalid) || errors.Is(err, errSteamAPIKeyMissing) {
		t.Fatalf("transport timeout classified as a key error: %v", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3 (a header timeout is retried)", got)
	}
	// The response header timeout, not the 5s per-attempt context, ends each attempt.
	if elapsed := time.Since(startedAt); elapsed > 2*time.Second {
		t.Fatalf("three header timeouts took %s", elapsed)
	}
}
