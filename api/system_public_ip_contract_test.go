package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// fakePublicIPLookup stands in for the external endpoints. Every lookup
// blocks until release is called, like detectPublicIP does for 8 x 2s when
// outbound traffic is blocked.
type fakePublicIPLookup struct {
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
	once    sync.Once
	result  atomic.Value
}

func (f *fakePublicIPLookup) lookup() string {
	f.calls.Add(1)
	select {
	case f.started <- struct{}{}:
	default:
	}
	<-f.release
	return f.result.Load().(string)
}

func (f *fakePublicIPLookup) finish(result string) {
	f.result.Store(result)
	f.once.Do(func() { close(f.release) })
}

// usePublicIPLookupFixture resets the public IP cache and replaces both
// lookups. The interface lookup finds no public address, so the external
// lookup decides.
func usePublicIPLookupFixture(t *testing.T) *fakePublicIPLookup {
	t.Helper()
	t.Setenv("SERVER_IP", "")
	fake := &fakePublicIPLookup{started: make(chan struct{}, 16), release: make(chan struct{})}
	fake.result.Store("")

	publicIPMutex.Lock()
	oldCached, oldLast, oldRunning := cachedPublicIP, lastPublicIPLookupAt, publicIPLookupRunning
	oldInterfaces, oldExternal := publicIPInterfaceLookup, publicIPExternalLookup
	cachedPublicIP, lastPublicIPLookupAt, publicIPLookupRunning = "", time.Time{}, false
	publicIPInterfaceLookup = func() string { return "" }
	publicIPExternalLookup = fake.lookup
	publicIPMutex.Unlock()

	t.Cleanup(func() {
		// Let a lookup still blocked in the background finish first.
		fake.finish("")
		waitForPublicIPLookupToFinish(t)
		publicIPMutex.Lock()
		defer publicIPMutex.Unlock()
		cachedPublicIP, lastPublicIPLookupAt, publicIPLookupRunning = oldCached, oldLast, oldRunning
		publicIPInterfaceLookup, publicIPExternalLookup = oldInterfaces, oldExternal
	})
	return fake
}

func waitForPublicIPLookupToFinish(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		publicIPMutex.Lock()
		running := publicIPLookupRunning
		publicIPMutex.Unlock()
		if !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the background public IP lookup did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// answerWithoutWaiting runs call and fails the test if it waits for the
// blocked external lookup.
func answerWithoutWaiting(t *testing.T, fake *fakePublicIPLookup, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		fake.finish("")
		t.Fatal("the call waited for the public IP lookup")
	}
}

func waitForPublicIPLookupToStart(t *testing.T, fake *fakePublicIPLookup) {
	t.Helper()
	select {
	case <-fake.started:
	case <-time.After(5 * time.Second):
		t.Fatal("no background public IP lookup was started")
	}
}

// getSystemInfoWithin calls GET /api/system/info without any rooms and fails
// the test if the handler has not answered within limit.
func getSystemInfoWithin(t *testing.T, limit time.Duration) map[string]any {
	t.Helper()
	oldRoomStorage := roomStorage
	roomStorage = nil
	t.Cleanup(func() { roomStorage = oldRoomStorage })
	return requestSystemInfoWithin(t, limit)
}

// requestSystemInfoWithin is getSystemInfoWithin with the rooms of the
// current roomStorage.
func requestSystemInfoWithin(t *testing.T, limit time.Duration) map[string]any {
	t.Helper()
	gin.SetMode(gin.TestMode)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/system/info", nil)
		GetSystemInfo(ctx)
		done <- recorder
	}()
	var recorder *httptest.ResponseRecorder
	select {
	case recorder = <-done:
	case <-time.After(limit):
		t.Fatalf("GET /api/system/info did not answer within %s: it waits for a blocked lookup (public IP, df or dotnet)", limit)
	}
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", recorder.Body.String(), err)
	}
	return body.Data
}

// Issue #2 recheck: with outbound traffic blocked, /api/system/info took 16s
// because it looked the public IP up synchronously.
func TestSystemInfoDoesNotWaitForThePublicIPLookup(t *testing.T) {
	fake := usePublicIPLookupFixture(t)

	data := getSystemInfoWithin(t, 5*time.Second)
	if data["publicIP"] != "" || data["publicIPDetecting"] != true {
		t.Fatalf("first answer publicIP=%v publicIPDetecting=%v, want an empty IP that is still being detected",
			data["publicIP"], data["publicIPDetecting"])
	}
	waitForPublicIPLookupToStart(t, fake)

	// The lookup is still blocked: a second request answers at once too and
	// does not start another lookup.
	data = getSystemInfoWithin(t, 5*time.Second)
	if data["publicIP"] != "" || data["publicIPDetecting"] != true {
		t.Fatalf("answer during the lookup publicIP=%v publicIPDetecting=%v", data["publicIP"], data["publicIPDetecting"])
	}

	fake.finish("203.0.113.7")
	waitForPublicIPLookupToFinish(t)
	data = getSystemInfoWithin(t, 5*time.Second)
	if data["publicIP"] != "203.0.113.7" || data["publicIPDetecting"] != false {
		t.Fatalf("answer after the lookup publicIP=%v publicIPDetecting=%v, want the detected address",
			data["publicIP"], data["publicIPDetecting"])
	}
	if calls := fake.calls.Load(); calls != 1 {
		t.Fatalf("external lookups = %d, want 1", calls)
	}
}

func TestPublicIPLookupRunsOnceForConcurrentRequests(t *testing.T) {
	fake := usePublicIPLookupFixture(t)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ip, detecting := getConfiguredPublicIPStatus(); ip != "" || !detecting {
				t.Errorf("concurrent answer ip=%q detecting=%v, want detecting", ip, detecting)
			}
		}()
	}
	answered := make(chan struct{})
	go func() {
		wg.Wait()
		close(answered)
	}()
	select {
	case <-answered:
	case <-time.After(5 * time.Second):
		// Release the blocked lookup so the requests end inside the test.
		fake.finish("")
		<-answered
		t.Fatal("concurrent requests waited for the public IP lookup")
	}
	waitForPublicIPLookupToStart(t, fake)
	fake.finish("198.51.100.20")
	waitForPublicIPLookupToFinish(t)
	if calls := fake.calls.Load(); calls != 1 {
		t.Fatalf("external lookups = %d, want a single lookup shared by every request", calls)
	}
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "198.51.100.20" || detecting {
		t.Fatalf("after the lookup ip=%q detecting=%v", ip, detecting)
	}
	if calls := fake.calls.Load(); calls != 1 {
		t.Fatalf("a fresh result started another lookup: %d lookups", calls)
	}
}

func TestPublicIPCacheKeepsItsTTLsAndRefreshesInTheBackground(t *testing.T) {
	fake := usePublicIPLookupFixture(t)
	expire := func(age time.Duration) {
		publicIPMutex.Lock()
		lastPublicIPLookupAt = time.Now().Add(-age)
		publicIPMutex.Unlock()
	}

	// A failed lookup answers "-" for the failure TTL without new lookups.
	answerWithoutWaiting(t, fake, func() { getConfiguredPublicIPStatus() })
	waitForPublicIPLookupToStart(t, fake)
	fake.finish("")
	waitForPublicIPLookupToFinish(t)
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "-" || detecting {
		t.Fatalf("after a failed lookup ip=%q detecting=%v, want \"-\"", ip, detecting)
	}
	if calls := fake.calls.Load(); calls != 1 {
		t.Fatalf("lookups within the failure TTL = %d, want 1", calls)
	}

	// After the failure TTL the next request starts a background lookup and
	// still answers at once.
	expire(publicIPFailureTTL + time.Second)
	fake.result.Store("192.0.2.44")
	started := time.Now()
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "-" || !detecting {
		t.Fatalf("expired failure ip=%q detecting=%v, want \"-\" while detecting", ip, detecting)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("an expired cache made the request wait %s", elapsed)
	}
	waitForPublicIPLookupToFinish(t)
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "192.0.2.44" || detecting {
		t.Fatalf("after the refresh ip=%q detecting=%v", ip, detecting)
	}

	// A success is kept for the success TTL.
	expire(publicIPSuccessTTL - time.Minute)
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "192.0.2.44" || detecting {
		t.Fatalf("within the success TTL ip=%q detecting=%v", ip, detecting)
	}
	if calls := fake.calls.Load(); calls != 2 {
		t.Fatalf("lookups = %d, want 2", calls)
	}

	// After it, the old address is answered while the refresh runs, and a
	// failed refresh keeps it.
	expire(publicIPSuccessTTL + time.Second)
	fake.result.Store("")
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "192.0.2.44" || !detecting {
		t.Fatalf("expired success ip=%q detecting=%v, want the old address while detecting", ip, detecting)
	}
	waitForPublicIPLookupToFinish(t)
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "192.0.2.44" || detecting {
		t.Fatalf("after a failed refresh ip=%q detecting=%v, want the old address", ip, detecting)
	}
	if calls := fake.calls.Load(); calls != 3 {
		t.Fatalf("lookups = %d, want 3", calls)
	}
}

func TestPublicIPFromConfigurationOrInterfacesSkipsTheExternalLookup(t *testing.T) {
	fake := usePublicIPLookupFixture(t)

	t.Setenv("SERVER_IP", " 203.0.113.80 ")
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "203.0.113.80" || detecting {
		t.Fatalf("SERVER_IP ip=%q detecting=%v", ip, detecting)
	}
	t.Setenv("SERVER_IP", "")
	publicIPInterfaceLookup = func() string { return "198.51.100.9" }
	if ip, detecting := getConfiguredPublicIPStatus(); ip != "198.51.100.9" || detecting {
		t.Fatalf("interface ip=%q detecting=%v", ip, detecting)
	}
	if calls := fake.calls.Load(); calls != 0 {
		t.Fatalf("external lookups = %d, want none", calls)
	}
}

func TestPluginServerIPSaysWhileThePublicIPIsDetected(t *testing.T) {
	fake := usePublicIPLookupFixture(t)
	var got string
	answerWithoutWaiting(t, fake, func() { got = getServerIP() })
	if got != "正在检测公网IP" {
		t.Fatalf("server IP during the lookup = %q", got)
	}
	waitForPublicIPLookupToStart(t, fake)
	fake.finish("")
	waitForPublicIPLookupToFinish(t)
	if got = getServerIP(); got != "未配置公网IP" {
		t.Fatalf("server IP after a failed lookup = %q", got)
	}
}

// A failed lookup is retried in the background once publicIPFailureTTL has
// passed. On a host where it always fails (outbound traffic only through a
// proxy, which the lookup bypasses) the label switched to "正在检测公网IP"
// for every retry, up to 16 s of every minute, instead of staying
// "未配置公网IP".
func TestPluginServerIPStaysUnconfiguredWhileAFailedLookupIsRetried(t *testing.T) {
	fake := usePublicIPLookupFixture(t)
	publicIPMutex.Lock()
	cachedPublicIP, lastPublicIPLookupAt = "", time.Now().Add(-2*publicIPFailureTTL)
	publicIPMutex.Unlock()

	var got string
	answerWithoutWaiting(t, fake, func() { got = getServerIP() })
	if got != "未配置公网IP" {
		t.Fatalf("server IP when the retry starts = %q", got)
	}
	waitForPublicIPLookupToStart(t, fake)
	if got = getServerIP(); got != "未配置公网IP" {
		t.Fatalf("server IP while the retry runs = %q", got)
	}
	fake.finish("203.0.113.40")
	waitForPublicIPLookupToFinish(t)
	if got = getServerIP(); got != "203.0.113.40" {
		t.Fatalf("server IP after a successful retry = %q", got)
	}
}
