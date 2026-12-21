package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"terraria-panel/config"
	"terraria-panel/models"
)

// tshockRuntimeListOutput is dotnet --list-runtimes on a host that has the
// .NET 9 runtime TShock 6 needs.
const tshockRuntimeListOutput = "Microsoft.NETCore.App 9.0.4 [/usr/share/dotnet/shared/Microsoft.NETCore.App]\n"

// useRealTShockRuntimeCheck undoes the runtime stub of the room start
// fixture, so the TShock checks run dotnet through dotnetRuntimeListProbe.
func useRealTShockRuntimeCheck(t *testing.T) {
	t.Helper()
	previous := tshockRuntimeInstalled
	tshockRuntimeInstalled = checkRequiredDotNetRuntime
	t.Cleanup(func() { tshockRuntimeInstalled = previous })
}

// A dashboard poll whose dotnet run timed out keeps the dashboard from
// running dotnet again for the retry delay. Starting a room must not inherit
// that: a scheduled restart that stopped a TShock room was refused with
// "缺少 .NET 6.0 Runtime" and left the room stopped.
func TestRoomStartRunsTheRuntimeCheckAgainAfterASlowDashboardPoll(t *testing.T) {
	fixture := newRoomStartFixture(t, "tshock", func(*models.Room) {})
	useRealTShockRuntimeCheck(t)
	captureSystemInfoLog(t)
	var calls atomic.Int32
	var answer atomic.Bool
	probe := useStatusCommandProbe(t, &dotnetRuntimeListProbe, 200*time.Millisecond, func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		calls.Add(1)
		if answer.Load() {
			return []byte(tshockRuntimeListOutput), nil
		}
		<-ctx.Done()
		return nil, errors.New("signal: killed")
	})

	// The dashboard poll times out and shows no version.
	if serverVersion, terrariaVersion := getServerVersionInfo("tshock"); serverVersion != "-" || terrariaVersion != "-" {
		t.Fatalf("dashboard version with a hung dotnet = %s / %s, want - / -", serverVersion, terrariaVersion)
	}
	waitForStatusCommandIdle(t, probe)

	// dotnet answers again, but within the retry delay the dashboard does not
	// run it. The retry delay does not depend on the timeout; a generous one
	// keeps a slow machine from turning the answers below into timeouts.
	setStatusCommandProbeTimeout(probe, time.Minute)
	answer.Store(true)
	if serverVersion, _ := getServerVersionInfo("tshock"); serverVersion != "-" {
		t.Fatalf("dashboard version during the retry delay = %s, want -", serverVersion)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("dotnet ran %d times for two dashboard polls, want 1", got)
	}

	// Starting the room runs dotnet again and is not refused.
	capture := installTModLoaderLaunchCapture(t)
	startRoomToLaunch(t, fixture, capture)
	if got := calls.Load(); got < 2 {
		t.Fatalf("dotnet ran %d times, want the room start to run it again", got)
	}

	// Its answer also ends the dashboard's retry delay.
	before := calls.Load()
	if serverVersion, terrariaVersion := getServerVersionInfo("tshock"); serverVersion != "6.2.1" || terrariaVersion != "1.4.5.6" {
		t.Fatalf("dashboard version after dotnet answered = %s / %s, want 6.2.1 / 1.4.5.6", serverVersion, terrariaVersion)
	}
	if got := calls.Load(); got != before+1 {
		t.Fatalf("dotnet ran %d times for the dashboard poll after the answer, want 1", got-before)
	}
}

// When dotnet does not answer for the room start's own check either, the
// start is refused as a temporary failure that says so, not as a missing
// runtime or an unfinished install.
func TestRoomStartReportsATimedOutRuntimeCheckAsATimeout(t *testing.T) {
	fixture := newRoomStartFixture(t, "tshock", func(*models.Room) {})
	useRealTShockRuntimeCheck(t)
	logs := captureSystemInfoLog(t)
	var calls atomic.Int32
	useStatusCommandProbe(t, &dotnetRuntimeListProbe, 200*time.Millisecond, func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, errors.New("signal: killed")
	})
	capture := installTModLoaderLaunchCapture(t)

	response := fixture.start()
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("start with a hung dotnet = %d %s, want 503", response.Code, response.Body.String())
	}
	var body models.Response
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", response.Body.String(), err)
	}
	for _, want := range []string{"TShock 6", ".NET 9.0 Runtime 检查超时", "dotnet --list-runtimes 没有及时返回", "这不表示缺少运行时"} {
		if !strings.Contains(body.Error, want) {
			t.Fatalf("start error = %q, want it to contain %q", body.Error, want)
		}
	}
	for _, unwanted := range []string{"缺少 .NET", "安装尚未完成"} {
		if strings.Contains(body.Error, unwanted) {
			t.Fatalf("start error = %q, must not say %q", body.Error, unwanted)
		}
	}
	waitForStatusCommandCalls(t, &calls, 1)
	if got := calls.Load(); got != 1 {
		t.Fatalf("dotnet ran %d times, want 1", got)
	}
	if capture.calls != 0 {
		t.Fatalf("the room was launched %d times without a confirmed runtime", capture.calls)
	}
	if got := logs.String(); !strings.Contains(got, "[WARN] dotnet --list-runtimes 在 200ms 内没有返回") {
		t.Fatalf("log = %q, want the dotnet timeout warning", got)
	}
}

// The install and update checks run dotnet now as well, and refuse with the
// timeout instead of treating TShock as missing: installing over a TShock
// that may be fine would also wait on the same stalled dotnet.
func TestTShockInstallAndUpdateReportATimedOutRuntimeCheck(t *testing.T) {
	isolateRoomGameServers(t)
	writeRoomTShockCore(t, "6.2.1", true)
	var modes []dotnetRuntimeCheckMode
	tshockRuntimeInstalled = func(_ string, mode dotnetRuntimeCheckMode) (bool, error) {
		modes = append(modes, mode)
		return false, errStatusCommandTimedOut
	}

	detection := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
	if detection.State != tshockStateRuntimeCheckTimedOut || detection.Installed || detection.Version != "6" {
		t.Fatalf("detection = %#v, want a TShock 6 whose runtime check timed out", detection)
	}
	if !strings.Contains(detection.Message, "Runtime 检查超时") || strings.Contains(detection.Message, "缺少 .NET") {
		t.Fatalf("detection message = %q, want the timeout and no missing runtime", detection.Message)
	}
	// The core is verified, so it still blocks the other TShock card. That
	// card must not send the user to an uninstall the TShock 6 card does not
	// offer while the check times out.
	other := tshockInstallationForTarget(detection, "5")
	if other.State != "conflict" {
		t.Fatalf("TShock 5 card state = %q, want conflict", other.State)
	}
	if !strings.Contains(other.Message, "只能安装一个") || !strings.Contains(other.Message, "运行时检查暂时超时") || strings.Contains(other.Message, "请先在 TShock 6 卡片上卸载") {
		t.Fatalf("TShock 5 card message = %q, want the timeout instead of an uninstall the TShock 6 card cannot offer yet", other.Message)
	}
	if got := tshockInstallConflict("tshock5"); got != other.Message {
		t.Fatalf("TShock 5 install conflict = %q, want %q", got, other.Message)
	}

	gin.SetMode(gin.TestMode)
	post := func(handler gin.HandlerFunc, body string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		response := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(response)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		handler(ctx)
		var result map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatalf("decode %s: %v", response.Body.String(), err)
		}
		return response, result
	}

	defer clearActiveGameTask("tshock6")
	if _, result := post(InstallGame, `{"gameType":"tshock6"}`); result["success"] != false || result["message"] != detection.Message {
		t.Fatalf("install with a timed-out runtime check = %v, want it refused with the timeout", result)
	}
	if got := getBlockingGameTaskMessage("tshock6"); got != "" {
		t.Fatalf("the refused install started a task: %s", got)
	}

	updated := false
	response, result := post(func(c *gin.Context) {
		startGameUpdate(c, func(string, bool, GamePackageSpec) { updated = true })
	}, `{"gameType":"tshock6"}`)
	if response.Code != http.StatusServiceUnavailable || result["message"] != detection.Message || updated {
		t.Fatalf("update with a timed-out runtime check = %d %v (started=%v), want 503 with the timeout", response.Code, result, updated)
	}

	for _, mode := range modes {
		if mode != dotnetRuntimeCheckNow {
			t.Fatalf("runtime check modes = %v, want every check to run dotnet now", modes)
		}
	}
}

// Creating a TShock room, and the room form's install check, must not report
// a TShock whose runtime check timed out as not installed: it may be fine, and
// the install page refuses to install it again.
func TestRoomCreationReportsATimedOutTShockRuntimeCheck(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	writeRoomVanillaCore(t)
	writeRoomTShockCore(t, "6.2.1", true)
	tshockRuntimeInstalled = func(string, dotnetRuntimeCheckMode) (bool, error) {
		return false, errStatusCommandTimedOut
	}
	detection := inspectTShockInstallation(filepath.Join(config.ServersDir, "tshock"))
	if detection.State != tshockStateRuntimeCheckTimedOut {
		t.Fatalf("detection state = %q, want %q", detection.State, tshockStateRuntimeCheckTimedOut)
	}
	router := roomInstallContractRouter()

	response := requestRoomInstallContract(router, http.MethodPost, "/rooms",
		`{"name":"blocked","serverType":"tshock","worldFile":"test.wld","port":7777,"maxPlayers":8}`)
	assertRoomInstallError(t, response, http.StatusServiceUnavailable, "SERVER_CHECK_TIMEOUT", "tshock")
	var body struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Message != detection.Message {
		t.Fatalf("create message = %q (decode err %v), want the timeout %q", body.Message, err, detection.Message)
	}
	assertNoCreatedRoom(t)

	check := requestRoomInstallContract(router, http.MethodGet, "/game/check", "")
	var payload struct {
		Data struct {
			Vanilla         bool              `json:"vanilla"`
			TShock          bool              `json:"tshock"`
			CheckErrors     map[string]string `json:"checkErrors"`
			CheckErrorCodes map[string]string `json:"checkErrorCodes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(check.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %s: %v", check.Body.String(), err)
	}
	if !payload.Data.Vanilla || payload.Data.TShock || len(payload.Data.CheckErrors) != 1 || payload.Data.CheckErrors["tshock"] != detection.Message {
		t.Fatalf("game check = %s, want TShock unusable with the timeout as its check error", check.Body.String())
	}
	// The room form explains the timeout in the UI language from this code;
	// the message above is Chinese only.
	if len(payload.Data.CheckErrorCodes) != 1 || payload.Data.CheckErrorCodes["tshock"] != "runtime-check-timeout" {
		t.Fatalf("game check codes = %v, want tshock: runtime-check-timeout", payload.Data.CheckErrorCodes)
	}
}
