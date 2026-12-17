package api

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

func TestTModLoaderDeleteLifecycleHelper(t *testing.T) {
	if os.Getenv("GO_WANT_TMOD_DELETE_HELPER") != "1" {
		return
	}
	port, err := strconv.Atoi(os.Getenv("GO_TMOD_DELETE_PORT"))
	if err != nil || port <= 0 {
		fmt.Fprintln(os.Stderr, "invalid helper port")
		os.Exit(2)
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		os.Exit(3)
	}
	defer listener.Close()
	if readyPath := os.Getenv("GO_TMOD_DELETE_READY"); readyPath != "" {
		if err := os.WriteFile(readyPath, []byte("ready\n"), 0644); err != nil {
			fmt.Fprintln(os.Stderr, "ready marker:", err)
			os.Exit(4)
		}
	}

	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		command := scanner.Text()
		if commandPath := os.Getenv("GO_TMOD_DELETE_COMMAND_LOG"); commandPath != "" {
			file, openErr := os.OpenFile(commandPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
			if openErr == nil {
				_, _ = fmt.Fprintln(file, command)
				_ = file.Close()
			}
		}
		if command != "exit" {
			continue
		}
		worldsDir := os.Getenv("GO_TMOD_DELETE_WORLDS_DIR")
		if err := os.MkdirAll(worldsDir, 0755); err != nil {
			fmt.Fprintln(os.Stderr, "world directory:", err)
			os.Exit(5)
		}
		for name, content := range map[string]string{
			"delete-e2e.wld":      "final-primary-world\n",
			"delete-e2e.twld":     "final-sidecar\n",
			"delete-e2e.twld.bak": "previous-sidecar-backup\n",
		} {
			if err := os.WriteFile(filepath.Join(worldsDir, name), []byte(content), 0644); err != nil {
				fmt.Fprintln(os.Stderr, "world save:", err)
				os.Exit(6)
			}
		}
		if markerPath := os.Getenv("GO_TMOD_DELETE_SAVE_MARKER"); markerPath != "" {
			marker := "wld=20\ntwld=14\ntwld_bak=24\n"
			if err := os.WriteFile(markerPath, []byte(marker), 0644); err != nil {
				fmt.Fprintln(os.Stderr, "save marker:", err)
				os.Exit(7)
			}
		}
		return
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "stdin:", err)
		os.Exit(8)
	}
}

func TestDeleteRoomRemovesPrivateArtifactsForAllServerTypes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	oldServersDir, oldLogsDir := config.ServersDir, config.LogsDir
	config.ServersDir = filepath.Join(config.DataDir, "servers")
	config.LogsDir = filepath.Join(config.DataDir, "logs")
	t.Cleanup(func() {
		config.ServersDir = oldServersDir
		config.LogsDir = oldLogsDir
	})
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		t.Fatalf("create logs directory: %v", err)
	}

	roomStore := storage.NewSQLiteRoomStorage(db.DB)
	roomStorage = roomStore
	router := gin.New()
	router.DELETE("/rooms/:id", DeleteRoom)

	for _, serverType := range []string{"vanilla", "tshock", "tmodloader"} {
		t.Run(serverType, func(t *testing.T) {
			room := &models.Room{
				Name:       "display-" + serverType,
				ServerType: serverType,
				WorldFile:  "world.wld",
				Port:       19000 + len(serverType),
				MaxPlayers: 8,
				Status:     "stopped",
			}
			if serverType == "tmodloader" {
				room.WorldFile = "world.twld"
			}
			if err := roomStore.Create(room); err != nil {
				t.Fatalf("create %s room: %v", serverType, err)
			}
			roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
			if err := os.MkdirAll(roomDir, 0755); err != nil {
				t.Fatalf("create room directory: %v", err)
			}
			privateFiles := []string{filepath.Join(roomDir, room.WorldFile), filepath.Join(roomDir, "private-save.dat")}
			if serverType == "tmodloader" {
				privateFiles = append(privateFiles, filepath.Join(roomDir, "Mods", "private.tmod"), filepath.Join(roomDir, "Worlds", room.WorldFile))
			}
			if serverType == "tshock" {
				privateFiles = append(privateFiles, filepath.Join(roomDir, "tshock", "tshock.sqlite"), filepath.Join(roomDir, "tshock", "ServerPlugins", "private.dll"))
			}
			for _, path := range privateFiles {
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatalf("create private parent for %s: %v", path, err)
				}
				if err := os.WriteFile(path, []byte("private"), 0644); err != nil {
					t.Fatalf("write private file %s: %v", path, err)
				}
			}
			configPath := filepath.Join(config.DataDir, "configs", fmt.Sprintf("room-%d-config.txt", room.ID))
			if serverType == "tshock" {
				configPath = filepath.Join(config.DataDir, "configs", fmt.Sprintf("room-%d-tshock.properties", room.ID))
			}
			if serverType == "tmodloader" {
				configPath = filepath.Join(config.DataDir, "configs", fmt.Sprintf("room-%d-tmodloader.txt", room.ID))
			}
			if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
				t.Fatalf("create config directory: %v", err)
			}
			if err := os.WriteFile(configPath, []byte("private config"), 0644); err != nil {
				t.Fatalf("write generated config: %v", err)
			}
			logPath := config.RoomLogFile(room.ID)
			if err := os.WriteFile(logPath, []byte("private log"), 0644); err != nil {
				t.Fatalf("write room log: %v", err)
			}
			sharedPath := filepath.Join(config.ServersDir, serverType, "shared-core.marker")
			if err := os.MkdirAll(filepath.Dir(sharedPath), 0755); err != nil {
				t.Fatalf("create shared server directory: %v", err)
			}
			if err := os.WriteFile(sharedPath, []byte("shared"), 0644); err != nil {
				t.Fatalf("write shared marker: %v", err)
			}

			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/rooms/%d", room.ID), nil))
			if response.Code != http.StatusOK {
				t.Fatalf("delete %s status=%d body=%s", serverType, response.Code, response.Body.String())
			}
			if _, err := os.Stat(roomDir); !os.IsNotExist(err) {
				t.Fatalf("private room directory survived for %s, stat err=%v", serverType, err)
			}
			if _, err := os.Stat(logPath); !os.IsNotExist(err) {
				t.Fatalf("room log survived for %s, stat err=%v", serverType, err)
			}
			if _, err := os.Stat(configPath); !os.IsNotExist(err) {
				t.Fatalf("generated config survived for %s, stat err=%v", serverType, err)
			}
			if _, err := os.Stat(sharedPath); err != nil {
				t.Fatalf("shared installation marker was removed for %s: %v", serverType, err)
			}
			deletedRoom, err := roomStore.GetByID(room.ID)
			if err != nil {
				t.Fatalf("read deleted %s room: %v", serverType, err)
			}
			if deletedRoom != nil {
				t.Fatalf("room DB row survived for %s: %#v", serverType, deletedRoom)
			}
		})
	}
}

func TestDeleteRoomDirectoryStagingFailureRestoresLogAndPreservesDatabase(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()

	oldLogsDir := config.LogsDir
	config.LogsDir = filepath.Join(config.DataDir, "logs")
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		t.Fatalf("create log directory: %v", err)
	}

	room := &models.Room{
		Name:       "cleanup-failure",
		ServerType: "tshock",
		WorldFile:  "cleanup-failure.wld",
		Port:       19101,
		MaxPlayers: 4,
		Status:     "stopped",
	}
	if err := roomStorage.Create(room); err != nil {
		t.Fatalf("create room: %v", err)
	}
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	if err := os.MkdirAll(filepath.Join(roomDir, "tshock"), 0755); err != nil {
		t.Fatalf("create room directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "tshock", "tshock.sqlite"), []byte("locked"), 0644); err != nil {
		t.Fatalf("seed room database: %v", err)
	}
	logPath := config.RoomLogFile(room.ID)
	if err := os.WriteFile(logPath, []byte("log must be restored"), 0644); err != nil {
		t.Fatalf("seed room log: %v", err)
	}

	oldRename := roomDeletionRename
	roomDeletionRename = func(oldPath, newPath string) error {
		if oldPath == roomDir {
			return errors.New("simulated locked room directory")
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { roomDeletionRename = oldRename })

	router := gin.New()
	router.DELETE("/rooms/:id", DeleteRoom)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/rooms/%d", room.ID), nil))
	if response.Code != http.StatusConflict {
		t.Fatalf("cleanup failure status=%d body=%s, want %d", response.Code, response.Body.String(), http.StatusConflict)
	}
	if !strings.Contains(response.Body.String(), "ROOM_DELETE_STAGE_FAILED") {
		t.Fatalf("cleanup failure response missing code: %s", response.Body.String())
	}
	if content, err := os.ReadFile(logPath); err != nil || string(content) != "log must be restored" {
		t.Fatalf("room log was not restored exactly: content=%q err=%v", string(content), err)
	}
	if _, err := os.Stat(filepath.Join(roomDir, "tshock", "tshock.sqlite")); err != nil {
		t.Fatalf("room directory changed after staging failure: %v", err)
	}
	remaining, err := roomStorage.GetByID(room.ID)
	if err != nil {
		t.Fatalf("read room after cleanup failure: %v", err)
	}
	if remaining == nil {
		t.Fatal("room row was deleted despite directory cleanup failure")
	}
}

func TestDeleteRoomLogStagingFailurePreservesDirectoryLogAndDatabase(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()

	oldLogsDir := config.LogsDir
	config.LogsDir = filepath.Join(config.DataDir, "logs")
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		t.Fatalf("create room log directory: %v", err)
	}

	room := &models.Room{
		Name:       "log-cleanup-failure",
		ServerType: "tshock",
		WorldFile:  "log-cleanup-failure.wld",
		Port:       19102,
		MaxPlayers: 4,
		Status:     "stopped",
	}
	if err := roomStorage.Create(room); err != nil {
		t.Fatalf("create room: %v", err)
	}
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	worldPath := filepath.Join(roomDir, room.WorldFile)
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatalf("create room directory: %v", err)
	}
	if err := os.WriteFile(worldPath, []byte("world must survive"), 0644); err != nil {
		t.Fatalf("seed room world: %v", err)
	}
	logPath := config.RoomLogFile(room.ID)
	if err := os.WriteFile(logPath, []byte("locked log"), 0644); err != nil {
		t.Fatalf("seed room log: %v", err)
	}
	oldRename := roomDeletionRename
	roomDeletionRename = func(oldPath, newPath string) error {
		if oldPath == logPath {
			return errors.New("simulated locked room log")
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { roomDeletionRename = oldRename })

	router := gin.New()
	router.DELETE("/rooms/:id", DeleteRoom)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/rooms/%d", room.ID), nil))
	if response.Code != http.StatusConflict {
		t.Fatalf("log cleanup failure status=%d body=%s, want %d", response.Code, response.Body.String(), http.StatusConflict)
	}
	if !strings.Contains(response.Body.String(), "ROOM_DELETE_STAGE_FAILED") {
		t.Fatalf("log cleanup failure response missing code: %s", response.Body.String())
	}
	if _, err := os.Stat(worldPath); err != nil {
		t.Fatalf("room world was removed after log cleanup failure: %v", err)
	}
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("room log was removed despite injected cleanup failure: %v", err)
	}
	remaining, err := roomStorage.GetByID(room.ID)
	if err != nil {
		t.Fatalf("read room after log cleanup failure: %v", err)
	}
	if remaining == nil {
		t.Fatal("room row was deleted despite log cleanup failure")
	}
}

func TestDeleteRunningTModLoaderGracefullySavesAndPreservesSharedInstall(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()

	oldServersDir, oldLogsDir := config.ServersDir, config.LogsDir
	config.ServersDir = filepath.Join(config.DataDir, "servers")
	config.LogsDir = filepath.Join(config.DataDir, "logs")
	t.Cleanup(func() {
		config.ServersDir = oldServersDir
		config.LogsDir = oldLogsDir
	})
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		t.Fatalf("create log directory: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve helper port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("release helper port reservation: %v", err)
	}

	roomStore := storage.NewSQLiteRoomStorage(db.DB)
	roomStorage = roomStore
	room := &models.Room{
		Name:       "running-tmod-delete",
		ServerType: "tmodloader",
		WorldFile:  "delete-e2e.twld",
		Port:       port,
		MaxPlayers: 4,
		Status:     "running",
	}
	if err := roomStore.Create(room); err != nil {
		t.Fatalf("create tModLoader room: %v", err)
	}

	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	worldsDir := filepath.Join(roomDir, "Worlds")
	if err := os.MkdirAll(filepath.Join(roomDir, "Mods"), 0755); err != nil {
		t.Fatalf("create private room tree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "Mods", "private.tmod"), []byte("private"), 0644); err != nil {
		t.Fatalf("seed private mod: %v", err)
	}
	sharedMarker := filepath.Join(config.ServersDir, "tModLoader", "shared-install.marker")
	if err := os.MkdirAll(filepath.Dir(sharedMarker), 0755); err != nil {
		t.Fatalf("create shared install: %v", err)
	}
	if err := os.WriteFile(sharedMarker, []byte("shared-install-must-survive"), 0644); err != nil {
		t.Fatalf("seed shared install marker: %v", err)
	}

	testRoot := filepath.Dir(config.DataDir)
	readyMarker := filepath.Join(testRoot, "tmod-delete-ready.marker")
	saveMarker := filepath.Join(testRoot, "tmod-delete-save.marker")
	commandLog := filepath.Join(testRoot, "tmod-delete-commands.log")
	roomLogPath := config.RoomLogFile(room.ID)
	roomLog, err := os.Create(roomLogPath)
	if err != nil {
		t.Fatalf("create room log: %v", err)
	}
	process, err := utils.StartProcess(
		room.ID,
		os.Args[0],
		[]string{"-test.run=TestTModLoaderDeleteLifecycleHelper", "--"},
		"",
		map[string]string{
			"GO_WANT_TMOD_DELETE_HELPER": "1",
			"GO_TMOD_DELETE_PORT":        strconv.Itoa(port),
			"GO_TMOD_DELETE_READY":       readyMarker,
			"GO_TMOD_DELETE_SAVE_MARKER": saveMarker,
			"GO_TMOD_DELETE_COMMAND_LOG": commandLog,
			"GO_TMOD_DELETE_WORLDS_DIR":  worldsDir,
		},
		roomLog,
		"tmodloader",
	)
	if err != nil {
		_ = roomLog.Close()
		t.Fatalf("start tModLoader delete helper: %v", err)
	}
	t.Cleanup(func() {
		if _, exists := utils.GetProcess(room.ID); exists {
			_ = utils.StopProcess(room.ID)
		}
	})
	if err := roomStore.UpdateStatus(room.ID, "running", process.GetPID()); err != nil {
		t.Fatalf("record helper PID: %v", err)
	}
	waitForTModDeleteFixture(t, 5*time.Second, func() bool {
		return deleteLifecycleFileExists(readyMarker) && tcpPortOpen(port)
	}, "helper readiness and TCP listener")

	router := gin.New()
	router.DELETE("/rooms/:id", DeleteRoom)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/rooms/%d", room.ID), nil))
	if response.Code != http.StatusOK {
		t.Fatalf("running tModLoader delete status=%d body=%s", response.Code, response.Body.String())
	}
	if process.IsRunning() {
		t.Fatal("tModLoader helper is still running after DELETE")
	}
	if _, exists := utils.GetProcess(room.ID); exists {
		t.Fatal("tModLoader process registry entry survived DELETE")
	}
	if tcpPortOpen(port) {
		t.Fatalf("tModLoader helper port %d survived DELETE", port)
	}
	commands, err := os.ReadFile(commandLog)
	if err != nil {
		t.Fatalf("read shutdown command log: %v", err)
	}
	if got := strings.TrimSpace(string(commands)); got != "exit" {
		t.Fatalf("shutdown commands=%q, want only exit", got)
	}
	saveEvidence, err := os.ReadFile(saveMarker)
	if err != nil {
		t.Fatalf("graceful save marker is missing: %v", err)
	}
	for _, marker := range []string{"wld=20", "twld=14", "twld_bak=24"} {
		if !strings.Contains(string(saveEvidence), marker) {
			t.Fatalf("graceful save marker %q missing from %q", marker, string(saveEvidence))
		}
	}
	if _, err := os.Stat(roomDir); !os.IsNotExist(err) {
		t.Fatalf("private tModLoader room directory survived DELETE: %v", err)
	}
	if _, err := os.Stat(roomLogPath); !os.IsNotExist(err) {
		t.Fatalf("closed tModLoader room log survived DELETE: %v", err)
	}
	if remaining, err := roomStore.GetByID(room.ID); err != nil || remaining != nil {
		t.Fatalf("room DB row survived DELETE: room=%#v err=%v", remaining, err)
	}
	sharedContent, err := os.ReadFile(sharedMarker)
	if err != nil || string(sharedContent) != "shared-install-must-survive" {
		t.Fatalf("shared tModLoader install changed: content=%q err=%v", string(sharedContent), err)
	}
}

func waitForTModDeleteFixture(t *testing.T, timeout time.Duration, ready func() bool, description string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func tcpPortOpen(port int) bool {
	connection, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond)
	if err != nil {
		return false
	}
	_ = connection.Close()
	return true
}

func deleteLifecycleFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
