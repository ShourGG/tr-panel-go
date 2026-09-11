package api

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/scheduler"
	"terraria-panel/services"
	"terraria-panel/storage"
)

const (
	roomDeletionLivePanelHelperEnv = "GO_ROOM_DELETE_LIVE_PANEL_HELPER"
	roomDeletionLivePanelDataEnv   = "GO_ROOM_DELETE_LIVE_PANEL_DATA"
	roomDeletionLivePanelRoleEnv   = "GO_ROOM_DELETE_LIVE_PANEL_ROLE"
)

type roomDeletionLivePanelFaultStorage struct {
	*storage.SQLiteRoomStorage
	mode string
}

func (store *roomDeletionLivePanelFaultStorage) Delete(roomID int) error {
	switch store.mode {
	case "stage-complete-crash":
		os.Exit(87)
	case "db-delete-committed-crash":
		if err := store.SQLiteRoomStorage.Delete(roomID); err != nil {
			return err
		}
		os.Exit(88)
	case "stage-complete-wait-crash":
		if err := os.WriteFile(roomDeletionLivePanelSignalPath("delete-held"), []byte("held\n"), 0600); err != nil {
			return fmt.Errorf("publish held DELETE state: %w", err)
		}
		if err := waitForRoomDeletionLivePanelSignal(roomDeletionLivePanelSignalPath("delete-release"), 30*time.Second); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(12)
		}
		os.Exit(89)
	}
	return store.SQLiteRoomStorage.Delete(roomID)
}

func TestRoomDeletionLivePanelHelper(t *testing.T) {
	mode := os.Getenv(roomDeletionLivePanelHelperEnv)
	if mode == "" {
		return
	}
	dataDir := os.Getenv(roomDeletionLivePanelDataEnv)
	if dataDir == "" {
		fmt.Fprintln(os.Stderr, "live panel helper DATA_DIR is empty")
		os.Exit(2)
	}
	configureRoomDeletionLivePanelPaths(dataDir)
	if err := db.Init(filepath.Join(dataDir, "panel.db")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	defer func() { _ = db.Close() }()

	store := storage.NewSQLiteRoomStorage(db.DB)
	if mode == "seed" {
		room := &models.Room{
			Name:       "live-delete-room",
			ServerType: "tshock",
			WorldFile:  "world.wld",
			Port:       17777,
			MaxPlayers: 8,
			Status:     "stopped",
		}
		if err := store.Create(room); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(4)
		}
		if room.ID != 1 {
			fmt.Fprintf(os.Stderr, "seed room id=%d want=1\n", room.ID)
			os.Exit(5)
		}
		for path, content := range roomDeletionLivePanelArtifacts(dataDir, room.ID) {
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(6)
			}
			if err := os.WriteFile(path, content, 0600); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(7)
			}
		}
		return
	}

	var roomStore storage.RoomStorage = store
	if mode == "stage-complete-crash" || mode == "db-delete-committed-crash" || mode == "stage-complete-wait-crash" {
		roomStore = &roomDeletionLivePanelFaultStorage{SQLiteRoomStorage: store, mode: mode}
	}
	SetRoomStorage(roomStore)
	InitStatsStorage(db.DB)

	var (
		stopComponents    []func()
		liveTaskScheduler *scheduler.Scheduler
		liveTaskStore     storage.TaskStorage
	)
	if mode == "scheduler-entry" {
		liveTaskStore = storage.NewSQLiteTaskStorage(db.DB)
		cleanupLogHandler := scheduler.NewCleanupLogHandler(roomStore)
		executor := scheduler.NewTaskExecutor(roomStore, liveTaskStore, nil, nil, nil, cleanupLogHandler, nil, nil)
		liveTaskScheduler = scheduler.NewScheduler(liveTaskStore, executor)
		if err := liveTaskScheduler.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(13)
		}
		stopComponents = append(stopComponents, liveTaskScheduler.Stop)
	}
	if mode == "log-monitor-entry" {
		if _, err := db.DB.Exec(`UPDATE rooms SET status = 'running', pid = 0, process_generation = 0 WHERE id = 1`); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(14)
		}
		var hookOnce sync.Once
		releaseHook := roomcoord.SetAcquireHookForTesting(func(roomID int) {
			if roomID != 1 {
				return
			}
			hookOnce.Do(func() {
				if err := os.WriteFile(roomDeletionLivePanelSignalPath("log-monitor-hook-entered"), []byte("entered\n"), 0600); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(15)
				}
				if err := waitForRoomDeletionLivePanelSignal(roomDeletionLivePanelSignalPath("log-monitor-hook-release"), 30*time.Second); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(16)
				}
				if err := os.WriteFile(roomDeletionLivePanelSignalPath("log-monitor-hook-returned"), []byte("returned\n"), 0600); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(17)
				}
			})
		})
		logMonitor := services.NewLogMonitor(
			db.DB,
			roomStore,
			storage.NewSQLitePlayerSessionStorage(db.DB),
			storage.NewSQLitePlayerStatsStorage(db.DB),
			storage.NewSQLitePlayerDailyStatsStorage(db.DB),
		)
		logMonitor.Start()
		stopComponents = append(stopComponents, func() {
			_ = os.WriteFile(roomDeletionLivePanelSignalPath("log-monitor-hook-release"), []byte("stop\n"), 0600)
			logMonitor.Stop()
			releaseHook()
		})
	}
	defer func() {
		for index := len(stopComponents) - 1; index >= 0; index-- {
			stopComponents[index]()
		}
	}()

	if mode == "first-rename-crash" {
		roomDeletionRename = func(original, staged string) error {
			err := os.Rename(original, staged)
			payloadMarker := roomDeletionPayloadSuffix + string(os.PathSeparator)
			if err == nil && strings.Contains(filepath.Clean(staged), payloadMarker) {
				os.Exit(86)
			}
			return err
		}
	}
	if mode == "cleanup-pending-peer-retry" {
		roomDeletionRemoveAll = func(path string) error {
			if strings.HasSuffix(filepath.Clean(path), roomDeletionPayloadSuffix) {
				return errors.New("injected live-panel quarantine cleanup failure")
			}
			return os.RemoveAll(path)
		}
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/probe", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"role":    os.Getenv(roomDeletionLivePanelRoleEnv),
			"pid":     os.Getpid(),
		})
	})
	router.GET("/test/room-lock/:id", func(c *gin.Context) {
		roomID, err := strconv.Atoi(c.Param("id"))
		if err != nil || roomID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false})
			return
		}
		held, waiters := roomcoord.StateForTesting(roomID)
		c.JSON(http.StatusOK, gin.H{"success": true, "held": held, "waiters": waiters})
	})
	if mode == "scheduler-entry" {
		router.POST("/test/scheduler/cleanup-log/:id", func(c *gin.Context) {
			roomID, err := strconv.Atoi(c.Param("id"))
			if err != nil || roomID <= 0 {
				c.JSON(http.StatusBadRequest, gin.H{"success": false})
				return
			}
			task := &models.ScheduledTask{
				Name:           "live-peer-cleanup-log",
				Type:           "cleanup_log",
				Enabled:        false,
				CronExpression: "@every 24h",
				Params:         fmt.Sprintf(`{"roomId":%d,"daysToKeep":1}`, roomID),
			}
			if err := liveTaskStore.Create(task); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": err.Error()})
				return
			}
			if err := liveTaskScheduler.ExecuteTaskNow(task.ID); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": err.Error()})
				return
			}
			c.JSON(http.StatusAccepted, gin.H{"success": true, "taskId": task.ID})
		})
	}
	router.PUT("/rooms/:id", UpdateRoom)
	router.DELETE("/rooms/:id", DeleteRoom)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(8)
	}
	server := &http.Server{Handler: router}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	if _, err := fmt.Fprintf(os.Stdout, "READY http://%s %d\n", listener.Addr().String(), os.Getpid()); err != nil {
		os.Exit(9)
	}

	_, _ = bufio.NewReader(os.Stdin).ReadByte()
	shutdownContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownContext); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(10)
	}
	if err := <-serveDone; err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(11)
	}
}

func TestTwoLivePanelsRecoverDeleteCrashBeforeNextHTTPMutation(t *testing.T) {
	testCases := []struct {
		name              string
		mode              string
		crashExit         int
		deleteStatus      int
		updateStatus      int
		roomShouldExist   bool
		artifactsRestored bool
	}{
		{
			name:              "crash after first private artifact rename rolls back",
			mode:              "first-rename-crash",
			crashExit:         86,
			updateStatus:      http.StatusOK,
			roomShouldExist:   true,
			artifactsRestored: true,
		},
		{
			name:              "crash after complete staging rolls back",
			mode:              "stage-complete-crash",
			crashExit:         87,
			updateStatus:      http.StatusOK,
			roomShouldExist:   true,
			artifactsRestored: true,
		},
		{
			name:         "crash after database commit purges",
			mode:         "db-delete-committed-crash",
			crashExit:    88,
			updateStatus: http.StatusNotFound,
		},
		{
			name:         "cleanup pending response is purged by already running peer",
			mode:         "cleanup-pending-peer-retry",
			deleteStatus: http.StatusAccepted,
			updateStatus: http.StatusNotFound,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			runRoomDeletionLivePanelSeed(t, dataDir)
			roomID := 1
			artifacts := roomDeletionLivePanelArtifacts(dataDir, roomID)

			peer := startRoomDeletionLivePanel(t, dataDir, "peer-b", "serve")
			deletingPanel := startRoomDeletionLivePanel(t, dataDir, "deleter-a", testCase.mode)
			assertRoomDeletionLivePanelProbe(t, peer)
			assertRoomDeletionLivePanelProbe(t, deletingPanel)

			deleteStatus, deleteBody, deleteErr := requestRoomDeletionLivePanel(
				http.MethodDelete,
				deletingPanel.url+"/rooms/"+strconv.Itoa(roomID),
				nil,
			)
			if testCase.crashExit != 0 {
				if deleteErr == nil {
					t.Fatalf("crashing DELETE unexpectedly returned status=%d body=%s", deleteStatus, deleteBody)
				}
				deletingPanel.waitForExitCode(t, testCase.crashExit)
			} else {
				if deleteErr != nil || deleteStatus != testCase.deleteStatus {
					t.Fatalf("DELETE status=%d err=%v body=%s want=%d", deleteStatus, deleteErr, deleteBody, testCase.deleteStatus)
				}
				var response struct {
					Code string `json:"code"`
				}
				if err := json.Unmarshal(deleteBody, &response); err != nil || response.Code != "ROOM_DELETE_CLEANUP_PENDING" {
					t.Fatalf("DELETE cleanup-pending payload=%s decodeErr=%v", deleteBody, err)
				}
				// The cleanup failure is retryable state, not a panel failure. Keep A
				// online while the already-running B discovers and purges its journal.
				assertRoomDeletionLivePanelProbe(t, deletingPanel)
			}

			assertRoomDeletionLivePanelProbe(t, peer)
			assertExternalRoomDeletionJournal(t, dataDir)
			updateStatus, updateBody, updateErr := requestRoomDeletionLivePanel(
				http.MethodPut,
				peer.url+"/rooms/"+strconv.Itoa(roomID),
				[]byte(`{"name":"peer-recovered"}`),
			)
			if updateErr != nil || updateStatus != testCase.updateStatus {
				t.Fatalf("peer PUT status=%d err=%v body=%s want=%d", updateStatus, updateErr, updateBody, testCase.updateStatus)
			}
			assertRoomDeletionLivePanelProbe(t, peer)
			assertNoRoomDeletionTransactionFiles(t, dataDir)
			assertRoomDeletionLivePanelDatabase(t, dataDir, roomID, testCase.roomShouldExist)
			assertRoomDeletionLivePanelArtifacts(t, artifacts, testCase.artifactsRestored)
		})
	}
}

func TestTwoLivePanelsSchedulerAndLogMonitorRecoverDeleteBeforeMutation(t *testing.T) {
	t.Run("real scheduler waits then recovers before cleanup", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		runRoomDeletionLivePanelSeed(t, dataDir)
		roomID := 1
		artifacts := roomDeletionLivePanelArtifacts(dataDir, roomID)
		logPath := filepath.Join(dataDir, "logs", fmt.Sprintf("room-%d.log", roomID))
		old := time.Now().Add(-48 * time.Hour)
		if err := os.Chtimes(logPath, old, old); err != nil {
			t.Fatalf("age room log: %v", err)
		}

		peer := startRoomDeletionLivePanel(t, dataDir, "scheduler-peer-b", "scheduler-entry")
		deletingPanel := startRoomDeletionLivePanel(t, dataDir, "deleter-a", "stage-complete-wait-crash")
		deleteDone := requestRoomDeletionLivePanelAsync(http.MethodDelete, deletingPanel.url+"/rooms/1", nil)
		waitForRoomDeletionLivePanelSignalForTest(t, dataDir, "delete-held")
		assertExternalRoomDeletionJournal(t, dataDir)

		status, payload, err := requestRoomDeletionLivePanel(http.MethodPost, peer.url+"/test/scheduler/cleanup-log/1", nil)
		if err != nil || status != http.StatusAccepted {
			t.Fatalf("start live scheduler task status=%d err=%v body=%s", status, err, payload)
		}
		var accepted struct {
			TaskID int `json:"taskId"`
		}
		if err := json.Unmarshal(payload, &accepted); err != nil || accepted.TaskID <= 0 {
			t.Fatalf("decode live scheduler task body=%s err=%v", payload, err)
		}
		waitForRoomDeletionLivePanelTaskStatus(t, dataDir, accepted.TaskID, "running")
		waitForRoomDeletionLivePanelLockState(t, peer, roomID, true)
		if _, err := os.Stat(logPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("staged room log reappeared before DELETE owner exited: %v", err)
		}

		writeRoomDeletionLivePanelSignalForTest(t, dataDir, "delete-release")
		deletingPanel.waitForExitCode(t, 89)
		if result := <-deleteDone; result.err == nil {
			t.Fatalf("crashing DELETE returned status=%d body=%s", result.status, result.body)
		}
		waitForRoomDeletionLivePanelTaskStatus(t, dataDir, accepted.TaskID, "success")
		assertRoomDeletionLivePanelProbe(t, peer)
		assertNoRoomDeletionTransactionFiles(t, dataDir)
		assertRoomDeletionLivePanelRoomState(t, dataDir, roomID, "live-delete-room", "stopped")
		for path, want := range artifacts {
			if path == logPath {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("scheduler did not remove recovered old log %s: %v", path, err)
				}
				continue
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("scheduler recovery lost private artifact %s: got=%q err=%v", path, got, err)
			}
		}
	})

	t.Run("real log monitor waits then recovers without replaying staged join", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		runRoomDeletionLivePanelSeed(t, dataDir)
		roomID := 1
		artifacts := roomDeletionLivePanelArtifacts(dataDir, roomID)
		logPath := filepath.Join(dataDir, "logs", fmt.Sprintf("room-%d.log", roomID))
		file, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatalf("open live room log: %v", err)
		}
		if _, err := file.WriteString("[Terraria]: Player StagedPeerAlice has joined.\n"); err != nil {
			_ = file.Close()
			t.Fatalf("append staged join line: %v", err)
		}
		if err := file.Close(); err != nil {
			t.Fatalf("close live room log: %v", err)
		}
		artifacts[logPath], err = os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("snapshot live room log: %v", err)
		}

		peer := startRoomDeletionLivePanel(t, dataDir, "log-monitor-peer-b", "log-monitor-entry")
		waitForRoomDeletionLivePanelSignalForTest(t, dataDir, "log-monitor-hook-entered")
		deletingPanel := startRoomDeletionLivePanel(t, dataDir, "deleter-a", "stage-complete-wait-crash")
		deleteDone := requestRoomDeletionLivePanelAsync(http.MethodDelete, deletingPanel.url+"/rooms/1", nil)
		waitForRoomDeletionLivePanelSignalForTest(t, dataDir, "delete-held")
		assertExternalRoomDeletionJournal(t, dataDir)
		writeRoomDeletionLivePanelSignalForTest(t, dataDir, "log-monitor-hook-release")
		waitForRoomDeletionLivePanelSignalForTest(t, dataDir, "log-monitor-hook-returned")
		waitForRoomDeletionLivePanelLockState(t, peer, roomID, true)
		assertRoomDeletionLivePanelPlayerCount(t, dataDir, "StagedPeerAlice", 0)

		writeRoomDeletionLivePanelSignalForTest(t, dataDir, "delete-release")
		deletingPanel.waitForExitCode(t, 89)
		if result := <-deleteDone; result.err == nil {
			t.Fatalf("crashing DELETE returned status=%d body=%s", result.status, result.body)
		}
		waitForNoRoomDeletionTransactions(t, dataDir)
		assertRoomDeletionLivePanelProbe(t, peer)
		assertRoomDeletionLivePanelRoomState(t, dataDir, roomID, "live-delete-room", "stopped")
		assertRoomDeletionLivePanelArtifacts(t, artifacts, true)
		assertRoomDeletionLivePanelPlayerCount(t, dataDir, "StagedPeerAlice", 0)
	})
}

type roomDeletionLivePanelProcess struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	url       string
	pid       int
	stderr    roomDeletionLivePanelBuffer
	stopOnce  sync.Once
	waitOnce  sync.Once
	waitDone  chan struct{}
	waitError error
}

type roomDeletionLivePanelBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (buffer *roomDeletionLivePanelBuffer) Write(payload []byte) (int, error) {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.buffer.Write(payload)
}

func (buffer *roomDeletionLivePanelBuffer) String() string {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.buffer.String()
}

func startRoomDeletionLivePanel(t *testing.T, dataDir, role, mode string) *roomDeletionLivePanelProcess {
	t.Helper()
	process := &roomDeletionLivePanelProcess{waitDone: make(chan struct{})}
	process.cmd = exec.Command(os.Args[0], "-test.run=^TestRoomDeletionLivePanelHelper$", "--")
	process.cmd.Env = append(os.Environ(),
		roomDeletionLivePanelHelperEnv+"="+mode,
		roomDeletionLivePanelDataEnv+"="+dataDir,
		roomDeletionLivePanelRoleEnv+"="+role,
	)
	stdout, err := process.cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("create %s stdout: %v", role, err)
	}
	process.stdin, err = process.cmd.StdinPipe()
	if err != nil {
		t.Fatalf("create %s stdin: %v", role, err)
	}
	process.cmd.Stderr = &process.stderr
	if err := process.cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", role, err)
	}

	ready := make(chan string, 1)
	readyErr := make(chan error, 1)
	go func() {
		line, readErr := bufio.NewReader(stdout).ReadString('\n')
		if readErr != nil {
			readyErr <- readErr
			return
		}
		ready <- strings.TrimSpace(line)
	}()
	select {
	case line := <-ready:
		parts := strings.Fields(line)
		if len(parts) != 3 || parts[0] != "READY" {
			_ = process.cmd.Process.Kill()
			_ = process.cmd.Wait()
			t.Fatalf("invalid %s readiness %q stderr=%s", role, line, process.stderr.String())
		}
		process.url = parts[1]
		process.pid, err = strconv.Atoi(parts[2])
		if err != nil || process.pid != process.cmd.Process.Pid {
			_ = process.cmd.Process.Kill()
			_ = process.cmd.Wait()
			t.Fatalf("invalid %s readiness pid=%q osPid=%d err=%v", role, parts[2], process.cmd.Process.Pid, err)
		}
	case err := <-readyErr:
		_ = process.cmd.Process.Kill()
		_ = process.cmd.Wait()
		t.Fatalf("read %s readiness: %v stderr=%s", role, err, process.stderr.String())
	case <-time.After(15 * time.Second):
		_ = process.cmd.Process.Kill()
		_ = process.cmd.Wait()
		t.Fatalf("timeout waiting for %s readiness stderr=%s", role, process.stderr.String())
	}

	t.Cleanup(func() { process.stop() })
	return process
}

func (process *roomDeletionLivePanelProcess) startWait() {
	process.waitOnce.Do(func() {
		go func() {
			process.waitError = process.cmd.Wait()
			close(process.waitDone)
		}()
	})
}

func (process *roomDeletionLivePanelProcess) waitForExitCode(t *testing.T, want int) {
	t.Helper()
	process.startWait()
	select {
	case <-process.waitDone:
	case <-time.After(15 * time.Second):
		_ = process.cmd.Process.Kill()
		<-process.waitDone
		t.Fatalf("panel pid=%d did not exit; stderr=%s", process.pid, process.stderr.String())
	}
	exitError, ok := process.waitError.(*exec.ExitError)
	if !ok || exitError.ExitCode() != want {
		t.Fatalf("panel pid=%d exit=%v want=%d stderr=%s", process.pid, process.waitError, want, process.stderr.String())
	}
}

func (process *roomDeletionLivePanelProcess) stop() {
	process.stopOnce.Do(func() {
		if process.cmd == nil || process.cmd.Process == nil {
			return
		}
		process.startWait()
		select {
		case <-process.waitDone:
			return
		default:
		}
		if process.stdin != nil {
			_, _ = process.stdin.Write([]byte{'q'})
			_ = process.stdin.Close()
		}
		select {
		case <-process.waitDone:
		case <-time.After(10 * time.Second):
			_ = process.cmd.Process.Kill()
			<-process.waitDone
		}
	})
}

func runRoomDeletionLivePanelSeed(t *testing.T, dataDir string) {
	t.Helper()
	command := exec.Command(os.Args[0], "-test.run=^TestRoomDeletionLivePanelHelper$", "--")
	command.Env = append(os.Environ(),
		roomDeletionLivePanelHelperEnv+"=seed",
		roomDeletionLivePanelDataEnv+"="+dataDir,
		roomDeletionLivePanelRoleEnv+"=seed",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("seed live-panel fixture: %v\n%s", err, output)
	}
}

func configureRoomDeletionLivePanelPaths(dataDir string) {
	config.DataDir = dataDir
	config.LogsDir = filepath.Join(dataDir, "logs")
	config.BackupDir = filepath.Join(dataDir, "backups")
	config.WorldsDir = filepath.Join(dataDir, "worlds")
	config.SharedWorldsDir = filepath.Join(dataDir, "shared-worlds")
	config.ServersDir = filepath.Join(dataDir, "servers")
}

func roomDeletionLivePanelSignalPath(name string) string {
	return filepath.Join(config.DataDir, ".live-panel-"+name)
}

func waitForRoomDeletionLivePanelSignal(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for live-panel signal %s", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForRoomDeletionLivePanelSignalForTest(t *testing.T, dataDir, name string) {
	t.Helper()
	path := filepath.Join(dataDir, ".live-panel-"+name)
	if err := waitForRoomDeletionLivePanelSignal(path, 20*time.Second); err != nil {
		t.Fatal(err)
	}
}

func writeRoomDeletionLivePanelSignalForTest(t *testing.T, dataDir, name string) {
	t.Helper()
	path := filepath.Join(dataDir, ".live-panel-"+name)
	if err := os.WriteFile(path, []byte("signal\n"), 0600); err != nil {
		t.Fatalf("write live-panel signal %s: %v", name, err)
	}
}

func roomDeletionLivePanelArtifacts(dataDir string, roomID int) map[string][]byte {
	return map[string][]byte{
		filepath.Join(dataDir, "logs", fmt.Sprintf("room-%d.log", roomID)):                     []byte("live-panel-room-log\n"),
		filepath.Join(dataDir, "rooms", fmt.Sprintf("room-%d", roomID), "Worlds", "world.wld"): []byte("live-panel-world\x00\x01"),
		filepath.Join(dataDir, "configs", fmt.Sprintf("room-%d-config.txt", roomID)):           []byte("password=live-one\n"),
		filepath.Join(dataDir, "configs", fmt.Sprintf("room-%d-tshock.properties", roomID)):    []byte("password=live-two\n"),
	}
}

func requestRoomDeletionLivePanel(method, url string, body []byte) (int, []byte, error) {
	request, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	return response.StatusCode, payload, err
}

type roomDeletionLivePanelHTTPResult struct {
	status int
	body   []byte
	err    error
}

func requestRoomDeletionLivePanelAsync(method, url string, body []byte) <-chan roomDeletionLivePanelHTTPResult {
	done := make(chan roomDeletionLivePanelHTTPResult, 1)
	go func() {
		status, payload, err := requestRoomDeletionLivePanel(method, url, body)
		done <- roomDeletionLivePanelHTTPResult{status: status, body: payload, err: err}
	}()
	return done
}

func assertRoomDeletionLivePanelProbe(t *testing.T, process *roomDeletionLivePanelProcess) {
	t.Helper()
	status, body, err := requestRoomDeletionLivePanel(http.MethodGet, process.url+"/probe", nil)
	if err != nil || status != http.StatusOK {
		t.Fatalf("panel pid=%d probe status=%d err=%v body=%s stderr=%s", process.pid, status, err, body, process.stderr.String())
	}
	var response struct {
		PID int `json:"pid"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.PID != process.pid {
		t.Fatalf("panel probe pid=%d want=%d body=%s decodeErr=%v", response.PID, process.pid, body, err)
	}
}

func waitForRoomDeletionLivePanelLockState(t *testing.T, process *roomDeletionLivePanelProcess, roomID int, wantHeld bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		status, body, err := requestRoomDeletionLivePanel(
			http.MethodGet,
			process.url+"/test/room-lock/"+strconv.Itoa(roomID),
			nil,
		)
		if err == nil && status == http.StatusOK {
			var response struct {
				Held bool `json:"held"`
			}
			if decodeErr := json.Unmarshal(body, &response); decodeErr == nil && response.Held == wantHeld {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("panel pid=%d room=%d did not reach held=%v: status=%d err=%v body=%s", process.pid, roomID, wantHeld, status, err, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func assertRoomDeletionLivePanelDatabase(t *testing.T, dataDir string, roomID int, wantExists bool) {
	t.Helper()
	database, err := sql.Open("sqlite", filepath.Join(dataDir, "panel.db"))
	if err != nil {
		t.Fatalf("open live-panel database: %v", err)
	}
	defer database.Close()
	var name string
	err = database.QueryRow(`SELECT name FROM rooms WHERE id = ?`, roomID).Scan(&name)
	if wantExists {
		if err != nil || name != "peer-recovered" {
			t.Fatalf("room row name=%q err=%v want peer-recovered", name, err)
		}
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted room row still queryable: name=%q err=%v", name, err)
	}
}

func openRoomDeletionLivePanelDatabase(t *testing.T, dataDir string) *sql.DB {
	t.Helper()
	database, err := sql.Open("sqlite", filepath.Join(dataDir, "panel.db"))
	if err != nil {
		t.Fatalf("open live-panel database: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func waitForRoomDeletionLivePanelTaskStatus(t *testing.T, dataDir string, taskID int, want string) {
	t.Helper()
	database := openRoomDeletionLivePanelDatabase(t, dataDir)
	deadline := time.Now().Add(20 * time.Second)
	var (
		status string
		err    error
	)
	for {
		err = database.QueryRow(`SELECT COALESCE(last_run_status, '') FROM scheduled_tasks WHERE id = ?`, taskID).Scan(&status)
		if err == nil && status == want {
			return
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) && !strings.Contains(strings.ToLower(err.Error()), "locked") {
			t.Fatalf("read live scheduler task %d: %v", taskID, err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("live scheduler task %d status=%q err=%v want=%q", taskID, status, err, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func assertRoomDeletionLivePanelRoomState(t *testing.T, dataDir string, roomID int, wantName, wantStatus string) {
	t.Helper()
	database := openRoomDeletionLivePanelDatabase(t, dataDir)
	var name, status string
	if err := database.QueryRow(`SELECT name, status FROM rooms WHERE id = ?`, roomID).Scan(&name, &status); err != nil {
		t.Fatalf("read live-panel room %d: %v", roomID, err)
	}
	if name != wantName || status != wantStatus {
		t.Fatalf("live-panel room %d name/status=%q/%q want=%q/%q", roomID, name, status, wantName, wantStatus)
	}
}

func assertRoomDeletionLivePanelPlayerCount(t *testing.T, dataDir, name string, want int) {
	t.Helper()
	database := openRoomDeletionLivePanelDatabase(t, dataDir)
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM players WHERE name = ?`, name).Scan(&count); err != nil {
		t.Fatalf("count live-panel player %q: %v", name, err)
	}
	if count != want {
		t.Fatalf("live-panel player %q count=%d want=%d", name, count, want)
	}
}

func waitForNoRoomDeletionTransactions(t *testing.T, dataDir string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		pending := false
		entries, err := os.ReadDir(filepath.Join(dataDir, ".delete-quarantine"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read live deletion namespace: %v", err)
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), roomDeletionJournalSuffix) || strings.HasSuffix(entry.Name(), roomDeletionPayloadSuffix) {
				pending = true
				break
			}
		}
		if !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("live LogMonitor did not reconcile pending room deletion transaction")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func assertRoomDeletionLivePanelArtifacts(t *testing.T, artifacts map[string][]byte, wantRestored bool) {
	t.Helper()
	for path, want := range artifacts {
		got, err := os.ReadFile(path)
		if wantRestored {
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("private artifact not restored %s: got=%q err=%v", path, got, err)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("deleted private artifact survived %s: err=%v", path, err)
		}
	}
}
