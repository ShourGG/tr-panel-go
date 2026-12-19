package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// v1.5.6 follow-up to the TShock fix: a backup restore and a SteamCMD install
// also renamed an os.MkdirTemp (0700) directory onto the published one, so a
// restored room directory and data/steamcmd ended up 0700 instead of the 0755
// the panel creates them with.

func restoreBackupForModeTest(t *testing.T) (roomDir string, response *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	backupDir, cleanup := setupBackupRestorePathTest(t)
	t.Cleanup(cleanup)

	backupPath := filepath.Join(backupDir, "room-1_source-room_20261218_120000.zip")
	createBackupRestoreTestArchiveAtPath(t, backupPath, "restored.wld")
	backupID := strings.TrimSuffix(filepath.Base(backupPath), filepath.Ext(backupPath))

	room := createBackupRestoreTestRoom(t, "stopped", "restored.wld")
	roomDir = createRestoreTargetDir(t, room.ID, "restored.wld", "current-world")
	router, token := newBackupRestoreTestRouter(t)
	return roomDir, performBackupRestoreRequest(t, router, token, backupID, room.ID, true)
}

func installSteamCMDForModeTest(t *testing.T) (root, targetDir string, err error) {
	t.Helper()
	archive := buildSteamCMDLinuxArchive(t, map[string][]byte{
		"steamcmd.sh":      []byte("new launcher"),
		"linux32/steamcmd": []byte("new runtime"),
	})
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "application/gzip")
		response.Header().Set("Content-Length", fmt.Sprint(len(archive)))
		_, _ = response.Write(archive)
	}))
	t.Cleanup(server.Close)

	root = t.TempDir()
	targetDir = filepath.Join(root, "steamcmd")
	hooks := steamCMDInstallTestHooks(t, "linux", server.Client(), []string{server.URL}, "success")
	return root, targetDir, installSteamCMDForRuntime("linux", targetDir, hooks)
}

// The mode is chosen and applied the same way on every platform; Windows has
// no POSIX modes to check on disk, so the chmod itself is checked.
func TestRestoreAndSteamCMDStagingDirectoriesGetThePublishedMode(t *testing.T) {
	t.Run("backup restore", func(t *testing.T) {
		calls := recordTShockStageChmods(t, nil)
		roomDir, response := restoreBackupForModeTest(t)
		if response.Code != http.StatusOK {
			t.Fatalf("restore status = %d, body = %s", response.Code, response.Body.String())
		}
		assertFileContent(t, filepath.Join(roomDir, "restored.wld"), "world-data")
		if len(*calls) != 1 {
			t.Fatalf("staging chmods = %+v, want one", *calls)
		}
		call := (*calls)[0]
		prefix := ".restore-" + filepath.Base(roomDir) + "-"
		if filepath.Dir(call.path) != filepath.Dir(roomDir) || !strings.HasPrefix(filepath.Base(call.path), prefix) {
			t.Fatalf("chmod of %q, want the %s* staging directory beside %q", call.path, prefix, roomDir)
		}
		if call.mode != 0755 {
			t.Fatalf("restore staging directory mode = %o, want 755", call.mode)
		}
	})

	t.Run("SteamCMD install", func(t *testing.T) {
		calls := recordTShockStageChmods(t, nil)
		root, targetDir, err := installSteamCMDForModeTest(t)
		if err != nil {
			t.Fatalf("install SteamCMD: %v", err)
		}
		assertFileContents(t, filepath.Join(targetDir, "steamcmd.sh"), "new launcher")
		if len(*calls) != 1 {
			t.Fatalf("staging chmods = %+v, want one", *calls)
		}
		call := (*calls)[0]
		if filepath.Dir(call.path) != root || !strings.HasPrefix(filepath.Base(call.path), ".steamcmd-stage-") {
			t.Fatalf("chmod of %q, want the .steamcmd-stage-* directory in %q", call.path, root)
		}
		if call.mode != 0755 {
			t.Fatalf("SteamCMD staging directory mode = %o, want 755", call.mode)
		}
		assertNoSteamCMDTransactionResidue(t, root)
	})
}

// A staging directory whose mode cannot be set is not used: nothing is
// published and the old directory stays as it was.
func TestRestoreAndSteamCMDInstallStopWhenTheStagingModeCannotBeSet(t *testing.T) {
	injected := errors.New("injected chmod failure")

	t.Run("backup restore", func(t *testing.T) {
		recordTShockStageChmods(t, injected)
		roomDir, response := restoreBackupForModeTest(t)
		if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "injected chmod failure") {
			t.Fatalf("restore status = %d, body = %s; want the chmod failure", response.Code, response.Body.String())
		}
		assertFileContent(t, filepath.Join(roomDir, "restored.wld"), "current-world")
		entries, err := os.ReadDir(filepath.Dir(roomDir))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() != filepath.Base(roomDir) {
				t.Fatalf("restore left %s behind", entry.Name())
			}
		}
	})

	t.Run("SteamCMD install", func(t *testing.T) {
		recordTShockStageChmods(t, injected)
		root, targetDir, err := installSteamCMDForModeTest(t)
		if err == nil || !strings.Contains(err.Error(), "injected chmod failure") {
			t.Fatalf("install error = %v, want the chmod failure", err)
		}
		if _, statErr := os.Stat(targetDir); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("data/steamcmd was published although its staging mode failed: %v", statErr)
		}
		assertNoSteamCMDTransactionResidue(t, root)
	})
}

// A service hardened with UMask=0077 creates its directories 0700, because
// os.MkdirAll applies the umask. The staging chmod did not, so a restored
// room directory, data/steamcmd and servers/tshock became 0755 there.
func TestStagingDirectoriesFollowTheProcessUmask(t *testing.T) {
	previous := processUmask
	processUmask = 0077
	t.Cleanup(func() { processUmask = previous })

	t.Run("backup restore", func(t *testing.T) {
		calls := recordTShockStageChmods(t, nil)
		roomDir, response := restoreBackupForModeTest(t)
		if response.Code != http.StatusOK {
			t.Fatalf("restore status = %d, body = %s", response.Code, response.Body.String())
		}
		if len(*calls) != 1 || (*calls)[0].mode != 0700 {
			t.Fatalf("staging chmods = %+v, want one with 700", *calls)
		}
		if runtime.GOOS != "windows" {
			if got := tshockModeOf(t, roomDir); got != 0700 {
				t.Fatalf("room directory after a backup restore under umask 077 = %o, want 700", got)
			}
		}
	})

	t.Run("SteamCMD install", func(t *testing.T) {
		calls := recordTShockStageChmods(t, nil)
		_, targetDir, err := installSteamCMDForModeTest(t)
		if err != nil {
			t.Fatalf("install SteamCMD: %v", err)
		}
		if len(*calls) != 1 || (*calls)[0].mode != 0700 {
			t.Fatalf("staging chmods = %+v, want one with 700", *calls)
		}
		if runtime.GOOS != "windows" {
			if got := tshockModeOf(t, targetDir); got != 0700 {
				t.Fatalf("data/steamcmd after an install under umask 077 = %o, want 700", got)
			}
		}
	})
}

func TestRestoredRoomAndInstalledSteamCMDDirectoriesAre0755OnDisk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows files have no POSIX permission bits")
	}

	roomDir, response := restoreBackupForModeTest(t)
	if response.Code != http.StatusOK {
		t.Fatalf("restore status = %d, body = %s", response.Code, response.Body.String())
	}
	if got := tshockModeOf(t, roomDir); got != 0755 {
		t.Fatalf("room directory after a backup restore = %o, want 755 like a created room", got)
	}

	_, targetDir, err := installSteamCMDForModeTest(t)
	if err != nil {
		t.Fatalf("install SteamCMD: %v", err)
	}
	if got := tshockModeOf(t, targetDir); got != 0755 {
		t.Fatalf("data/steamcmd after an install = %o, want 755", got)
	}
}
