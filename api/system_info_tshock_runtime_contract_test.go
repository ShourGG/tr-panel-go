package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/storage"
)

const systemInfoTShockRoomID = 917301

// systemInfoRoomStorage holds the rooms that GET /api/system/info lists.
type systemInfoRoomStorage struct {
	storage.RoomStorage
	rooms []models.Room
}

func (store *systemInfoRoomStorage) GetAll() ([]models.Room, error) {
	return slices.Clone(store.rooms), nil
}

func (store *systemInfoRoomStorage) GetByID(id int) (*models.Room, error) {
	for _, room := range store.rooms {
		if room.ID == id {
			copy := room
			return &copy, nil
		}
	}
	return nil, nil
}

// useRunningTShockRoomForSystemInfo sets up a TShock 5 install and one running
// TShock room, so GET /api/system/info looks the room's version up and with it
// checks the .NET runtime through dotnetRuntimeListProbe.
func useRunningTShockRoomForSystemInfo(t *testing.T) {
	t.Helper()
	usePublicIPLookupFixture(t)
	useDiskInfoProbe(t, statusCommandTimeout, func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("df is not part of this test")
	})

	isolateRoomGameServers(t)
	tshockDir := filepath.Join(config.ServersDir, "tshock")
	writeTShockCoreFiles(t, tshockDir)
	if err := os.WriteFile(filepath.Join(tshockDir, ".tshock_version"), []byte("5.2.4\n"), 0644); err != nil {
		t.Fatalf("write TShock version marker: %v", err)
	}
	if err := writeTShockInstallCompleteMarker(tshockDir, "5.2.4"); err != nil {
		t.Fatalf("write TShock completion marker: %v", err)
	}

	// The real runtime check, not a stub another test may have left behind.
	oldRuntimeCheck := tshockRuntimeInstalled
	tshockRuntimeInstalled = checkRequiredDotNetRuntime
	t.Cleanup(func() { tshockRuntimeInstalled = oldRuntimeCheck })

	// The room's PID is not in this process's registry; a live persisted PID
	// keeps the room reported as running.
	oldProbe := probePersistedRoomProcess
	probePersistedRoomProcess = func(int) (persistedRoomProcessState, error) { return persistedRoomProcessAlive, nil }
	t.Cleanup(func() { probePersistedRoomProcess = oldProbe })

	oldRoomStorage := roomStorage
	roomStorage = &systemInfoRoomStorage{rooms: []models.Room{{
		ID:         systemInfoTShockRoomID,
		Name:       "tshock-system-info",
		ServerType: "tshock",
		Status:     "running",
		PID:        424242,
		Port:       7777,
		MaxPlayers: 8,
	}}}
	t.Cleanup(func() { roomStorage = oldRoomStorage })
}

func assertSystemInfoTShockRoom(t *testing.T, data map[string]any, serverVersion, terrariaVersion string) {
	t.Helper()
	if data["runningRoomCount"] != float64(1) || data["roomId"] != float64(systemInfoTShockRoomID) {
		t.Fatalf("runningRoomCount=%v roomId=%v, want the running TShock room", data["runningRoomCount"], data["roomId"])
	}
	if data["serverVersion"] != serverVersion || data["terrariaVersion"] != terrariaVersion {
		t.Fatalf("serverVersion=%v terrariaVersion=%v, want %s / %s", data["serverVersion"], data["terrariaVersion"], serverVersion, terrariaVersion)
	}
}

func TestSystemInfoChecksTheTShockRuntimeThroughTheBoundedProbe(t *testing.T) {
	useRunningTShockRoomForSystemInfo(t)
	calls := make(chan statusCommandCall, 16)
	useStatusCommandProbe(t, &dotnetRuntimeListProbe, statusCommandTimeout, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls <- recordStatusCommandCall(ctx, name, args)
		return []byte("Microsoft.NETCore.App 6.0.36 [/usr/share/dotnet/shared/Microsoft.NETCore.App]\n"), nil
	})

	assertSystemInfoTShockRoom(t, requestSystemInfoWithin(t, 30*time.Second), "5.2.4", "1.4.4.9")
	if len(calls) == 0 {
		t.Fatal("the TShock version lookup did not check the .NET runtime")
	}
	for len(calls) > 0 {
		call := <-calls
		if call.name != "dotnet" || !slices.Equal(call.args, []string{"--list-runtimes"}) {
			t.Fatalf("runtime check ran %q %q, want dotnet --list-runtimes", call.name, call.args)
		}
		if !call.hasDeadline || call.deadline.Sub(call.calledAt) > statusCommandTimeout {
			t.Fatalf("runtime check deadline=%v (set=%v) at %v, want one within %s", call.deadline, call.hasDeadline, call.calledAt, statusCommandTimeout)
		}
	}
}

// With a TShock room running, every GET /api/system/info checks the .NET
// runtime. A dotnet that hangs, even one the kill cannot reach, must neither
// hold the request nor be started again next to the stuck one.
func TestSystemInfoAnswersWhenTheDotnetRuntimeCheckHangs(t *testing.T) {
	useRunningTShockRoomForSystemInfo(t)
	logs := captureSystemInfoLog(t)
	var calls atomic.Int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	probe := useStatusCommandProbe(t, &dotnetRuntimeListProbe, 200*time.Millisecond, func(context.Context, string, ...string) ([]byte, error) {
		calls.Add(1)
		<-release
		return nil, errors.New("signal: killed")
	})

	// The runtime could not be confirmed, so the version is unknown.
	assertSystemInfoTShockRoom(t, requestSystemInfoWithin(t, 5*time.Second), "-", "-")
	waitForStatusCommandCalls(t, &calls, 1)
	if got := calls.Load(); got != 1 {
		t.Fatalf("dotnet ran %d times for one request, want 1", got)
	}
	if got := logs.String(); !strings.Contains(got, "[WARN] dotnet --list-runtimes 在 200ms 内没有返回") {
		t.Fatalf("log = %q, want the dotnet timeout warning", got)
	}

	// The next poll must not wait again: with a one-minute timeout any new
	// dotnet run or wait would hold it past the limit.
	setStatusCommandProbeTimeout(probe, time.Minute)
	assertSystemInfoTShockRoom(t, requestSystemInfoWithin(t, 30*time.Second), "-", "-")
	if got := calls.Load(); got != 1 {
		t.Fatalf("dotnet ran %d times while the first one was stuck, want 1", got)
	}
}
