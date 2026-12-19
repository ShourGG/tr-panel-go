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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/storage"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

const (
	roomCommandPlayerHelperEnv   = "GO_ROOM_COMMAND_PLAYER_HELPER"
	roomCommandPlayerLogEnv      = "GO_ROOM_COMMAND_PLAYER_LOG"
	roomCommandPlayerReadyEnv    = "GO_ROOM_COMMAND_PLAYER_READY"
	roomCommandPlayerCloseStdin  = "GO_ROOM_COMMAND_PLAYER_CLOSE_STDIN"
	roomCommandPlayerWaitTimeout = 5 * time.Second
)

type commandContractRoomStorage struct {
	storage.RoomStorage

	mu       sync.Mutex
	room     *models.Room
	getCalls int
}

func (store *commandContractRoomStorage) GetByID(int) (*models.Room, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.getCalls++
	if store.room == nil {
		return nil, nil
	}
	copy := *store.room
	return &copy, nil
}

func (store *commandContractRoomStorage) setRoom(room *models.Room) {
	store.mu.Lock()
	store.room = room
	store.mu.Unlock()
}

func (store *commandContractRoomStorage) calls() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.getCalls
}

type commandPlayerContractFixture struct {
	store      *storage.SQLiteRoomStorage
	room       *models.Room
	playerID   int
	playerName string
	commandLog string
	readyPath  string
}

func newCommandPlayerContractFixture(t *testing.T, roomType, playerStatus, playerName string, banned bool) *commandPlayerContractFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)

	oldDB := db.DB
	oldRoomStorage := roomStorage
	oldDataDir := config.DataDir
	oldTShockRuntimeVerifier := verifyTShockBanTicketRuntime
	// The helper process only records commands; it does not implement TShock's
	// in-memory PlayerBans cache. Contract tests that exercise the command
	// state machine therefore inject an explicit immediate ACK, while the
	// dedicated runtime-uncertainty tests restore the real verifier.
	verifyTShockBanTicketRuntime = func(_ context.Context, roomID, ticketNumber int) error {
		path := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock", "tshock.sqlite")
		database, err := sql.Open("sqlite", path)
		if err != nil {
			return err
		}
		defer database.Close()
		result, err := database.Exec(`UPDATE PlayerBans SET Expiration = ? WHERE TicketNumber = ?`, currentTShockTicks()-1, ticketNumber)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return fmt.Errorf("fixture TShock ticket #%d not found", ticketNumber)
		}
		return nil
	}
	root := t.TempDir()
	// The player action fixture owns a disposable room-scoped TShock tree so
	// runtime unban tests can resolve real numeric tickets instead of falling
	// back to the historical name-based grammar.
	config.DataDir = root
	if err := db.Init(filepath.Join(root, "panel.db")); err != nil {
		t.Fatalf("init command/player contract database: %v", err)
	}
	isolateRoomProcessExitRecords(t)
	testDB := db.DB
	store := storage.NewSQLiteRoomStorage(testDB)
	roomStorage = store
	t.Cleanup(func() {
		_ = db.Close()
		db.DB = oldDB
		roomStorage = oldRoomStorage
		config.DataDir = oldDataDir
		verifyTShockBanTicketRuntime = oldTShockRuntimeVerifier
	})

	room := &models.Room{
		Name:       "command-player-contract",
		ServerType: roomType,
		WorldFile:  "contract.wld",
		Port:       27777,
		MaxPlayers: 8,
		Status:     "stopped",
	}
	if err := store.Create(room); err != nil {
		t.Fatalf("create command/player contract room: %v", err)
	}
	result, err := testDB.Exec(`
		INSERT INTO players (name, ip, is_banned, room_id, status)
		VALUES (?, '127.0.0.1', ?, ?, ?)
	`, playerName, banned, room.ID, playerStatus)
	if err != nil {
		t.Fatalf("create command/player contract player: %v", err)
	}
	if strings.EqualFold(roomType, "tshock") {
		seedCommandPlayerTShockDatabase(t, room.ID)
	}
	playerID, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("read command/player contract player id: %v", err)
	}

	return &commandPlayerContractFixture{
		store:      store,
		room:       room,
		playerID:   int(playerID),
		playerName: playerName,
		commandLog: filepath.Join(root, "commands.log"),
		readyPath:  filepath.Join(root, "process.ready"),
	}
}

func seedCommandPlayerTShockDatabase(t *testing.T, roomID int) {
	t.Helper()
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatalf("create command/player TShock directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "config.json"), []byte(`{"Settings":{"StorageType":"sqlite","SqliteDBPath":"tshock.sqlite"}}`), 0644); err != nil {
		t.Fatalf("write command/player TShock config: %v", err)
	}
	database, err := sql.Open("sqlite", filepath.Join(roomDir, "tshock.sqlite"))
	if err != nil {
		t.Fatalf("open command/player TShock database: %v", err)
	}
	defer database.Close()
	_, err = database.Exec(`
		CREATE TABLE Users (ID INTEGER PRIMARY KEY, Username TEXT, Password TEXT, UUID TEXT,
			Usergroup TEXT, Registered TEXT, LastAccessed TEXT, KnownIPs TEXT);
		CREATE TABLE PlayerBans (TicketNumber INTEGER PRIMARY KEY, Identifier TEXT,
			Reason TEXT, BanningUser TEXT, Date INTEGER, Expiration INTEGER);
		CREATE TABLE Regions (ID INTEGER PRIMARY KEY, Name TEXT, X INTEGER, Y INTEGER,
			Width INTEGER, Height INTEGER, Z INTEGER, Owner TEXT, Groups TEXT, Users TEXT, Locked INTEGER);
		CREATE TABLE Warps (ID INTEGER PRIMARY KEY, Name TEXT, X INTEGER, Y INTEGER, WorldID INTEGER);
		CREATE TABLE Logs (ID INTEGER PRIMARY KEY, Username TEXT, IP TEXT, Command TEXT, Date INTEGER);
		INSERT INTO Users (ID, Username, Usergroup) VALUES (1, 'qa', 'superadmin');
		INSERT INTO PlayerBans (TicketNumber, Identifier, Reason, BanningUser, Date, Expiration)
		VALUES (42, 'ip:127.0.0.1', 'contract', 'QA', ?, ?);
	`, currentTShockTicks(), currentTShockTicks()+10*tshockTicksPerMinute)
	if err != nil {
		t.Fatalf("seed command/player TShock database: %v", err)
	}
}

func (fixture *commandPlayerContractFixture) startProcess(t *testing.T) *utils.Process {
	return fixture.startProcessWithEnv(t, nil, "tmodloader")
}

func (fixture *commandPlayerContractFixture) startProcessWithClosedStdin(t *testing.T) *utils.Process {
	t.Helper()
	return fixture.startProcessWithEnv(t, map[string]string{roomCommandPlayerCloseStdin: "1"}, "tshock")
}

func (fixture *commandPlayerContractFixture) startProcessWithEnv(t *testing.T, extraEnv map[string]string, processType string) *utils.Process {
	t.Helper()
	env := map[string]string{
		roomCommandPlayerHelperEnv: "1",
		roomCommandPlayerLogEnv:    fixture.commandLog,
		roomCommandPlayerReadyEnv:  fixture.readyPath,
	}
	for key, value := range extraEnv {
		env[key] = value
	}
	process, err := utils.StartProcess(
		fixture.room.ID,
		os.Args[0],
		[]string{"-test.run=^TestRoomCommandPlayerProcessHelper$", "--"},
		"",
		env,
		io.Discard,
		processType,
	)
	if err != nil {
		t.Fatalf("start command/player helper process: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(fixture.room.ID); exists && current == process {
			_ = utils.StopProcess(fixture.room.ID)
		}
	})
	waitForCommandPlayerCondition(t, func() bool {
		_, err := os.Stat(fixture.readyPath)
		return err == nil && process.IsRunning()
	}, "command/player helper readiness")
	return process
}

// Running player-action contracts must persist the complete runtime identity.
// The production SQLite path rejects a PID-only running row because a recycled
// PID can belong to a different process generation.
func (fixture *commandPlayerContractFixture) persistRunningProcess(process *utils.Process) error {
	if fixture == nil || fixture.store == nil || fixture.room == nil || process == nil {
		return fmt.Errorf("invalid running process fixture")
	}
	return fixture.store.UpdateStatusWithGeneration(
		fixture.room.ID, "running", process.GetPID(), process.Generation(),
	)
}

func TestRoomCommandPlayerProcessHelper(t *testing.T) {
	if os.Getenv(roomCommandPlayerHelperEnv) != "1" {
		return
	}
	if os.Getenv(roomCommandPlayerCloseStdin) == "1" {
		if err := os.Stdin.Close(); err != nil {
			t.Fatalf("close helper stdin: %v", err)
		}
		if readyPath := os.Getenv(roomCommandPlayerReadyEnv); readyPath != "" {
			if err := os.WriteFile(readyPath, []byte("stdin-closed"), 0600); err != nil {
				t.Fatalf("write closed-stdin readiness: %v", err)
			}
		}
		for {
			time.Sleep(time.Second)
		}
	}
	if readyPath := os.Getenv(roomCommandPlayerReadyEnv); readyPath != "" {
		if err := os.WriteFile(readyPath, []byte("ready"), 0600); err != nil {
			t.Fatalf("write helper readiness: %v", err)
		}
	}
	commandLog := os.Getenv(roomCommandPlayerLogEnv)
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		command := scanner.Text()
		if commandLog != "" {
			file, err := os.OpenFile(commandLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				t.Fatalf("open helper command log: %v", err)
			}
			_, writeErr := fmt.Fprintln(file, command)
			closeErr := file.Close()
			if writeErr != nil || closeErr != nil {
				t.Fatalf("write helper command log: write=%v close=%v", writeErr, closeErr)
			}
		}
		if strings.EqualFold(strings.TrimSpace(command), "exit") {
			return
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan helper stdin: %v", err)
	}
}

func TestRoomCommandRejectsUnsafeInputBeforeStorageLookup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldRoomStorage := roomStorage
	store := &commandContractRoomStorage{}
	roomStorage = store
	t.Cleanup(func() { roomStorage = oldRoomStorage })

	for _, testCase := range []struct {
		name string
		body string
	}{
		{name: "missing", body: `{}`},
		{name: "empty", body: mustCommandPlayerJSON(t, map[string]any{"command": "   "})},
		{name: "line-feed", body: mustCommandPlayerJSON(t, map[string]any{"command": "save\nexit"})},
		{name: "carriage-return", body: mustCommandPlayerJSON(t, map[string]any{"command": "save\rexit"})},
		{name: "nul", body: mustCommandPlayerJSON(t, map[string]any{"command": "save\x00exit"})},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := performCommandPlayerRequest(SendRoomCommand, http.MethodPost, "/rooms/:id/command", "/rooms/901/command", testCase.body)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("unsafe command status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
	if got := store.calls(); got != 0 {
		t.Fatalf("unsafe room commands reached storage %d times", got)
	}
}

func TestRoomCommandWaitsForDeleteAndRechecksMissingRoom(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const roomID = 902
	oldRoomStorage := roomStorage
	store := &commandContractRoomStorage{room: &models.Room{ID: roomID, Status: "running", PID: 12345, ServerType: "vanilla"}}
	roomStorage = store
	t.Cleanup(func() { roomStorage = oldRoomStorage })

	releaseWriter := lockRoomLifecycle(roomID)
	released := false
	t.Cleanup(func() {
		if !released {
			releaseWriter()
		}
	})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- performCommandPlayerRequest(SendRoomCommand, http.MethodPost, "/rooms/:id/command", "/rooms/902/command", `{"command":"save"}`)
	}()
	waitForRoomLifecycleState(t, roomID, true, 1)
	if got := store.calls(); got != 0 {
		t.Fatalf("room command read storage while DELETE writer held lock: calls=%d", got)
	}
	store.setRoom(nil)
	releaseWriter()
	released = true

	select {
	case response := <-done:
		if response.Code != http.StatusNotFound {
			t.Fatalf("post-DELETE room command status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(roomCommandPlayerWaitTimeout):
		t.Fatal("room command did not resume after DELETE writer released")
	}
	if got := store.calls(); got != 1 {
		t.Fatalf("post-DELETE room command storage calls=%d want=1", got)
	}
}

func TestRoomCommandFailsClosedForMissingAndStoppedRooms(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const roomID = 903
	oldRoomStorage := roomStorage
	store := &commandContractRoomStorage{}
	roomStorage = store
	t.Cleanup(func() { roomStorage = oldRoomStorage })

	request := func() *httptest.ResponseRecorder {
		return performCommandPlayerRequest(
			SendRoomCommand,
			http.MethodPost,
			"/rooms/:id/command",
			"/rooms/903/command",
			`{"command":"save"}`,
		)
	}
	if response := request(); response.Code != http.StatusNotFound {
		t.Fatalf("missing-room command status=%d body=%s", response.Code, response.Body.String())
	}
	store.setRoom(&models.Room{ID: roomID, Status: "stopped", PID: 777, ServerType: "vanilla"})
	if response := request(); response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "未运行") {
		t.Fatalf("stopped-room command status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestRoomCommandRejectsStaleProcessPID(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "vanilla", "offline", "RoomCommandFixture", false)
	process := fixture.startProcess(t)
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", process.GetPID()+1000); err != nil {
		t.Fatalf("persist stale room PID: %v", err)
	}

	response := performCommandPlayerRequest(
		SendRoomCommand,
		http.MethodPost,
		"/rooms/:id/command",
		fmt.Sprintf("/rooms/%d/command", fixture.room.ID),
		`{"command":"save"}`,
	)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "进程") {
		t.Fatalf("stale PID room command status=%d body=%s", response.Code, response.Body.String())
	}
	assertCommandPlayerLogEmpty(t, fixture.commandLog)
}

func TestRoomCommandRequiresPersistedProcessGeneration(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "vanilla", "offline", "RoomCommandGenerationFixture", false)
	process := fixture.startProcess(t)
	// The legacy PID-only update intentionally leaves process_generation at
	// zero. A live process must not make that row commandable.
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", process.GetPID()); err != nil {
		t.Fatalf("persist PID-only running room: %v", err)
	}

	request := func() *httptest.ResponseRecorder {
		return performCommandPlayerRequest(
			SendRoomCommand,
			http.MethodPost,
			"/rooms/:id/command",
			fmt.Sprintf("/rooms/%d/command", fixture.room.ID),
			`{"command":"save"}`,
		)
	}
	response := request()
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "进程") {
		t.Fatalf("zero-generation room command status=%d body=%s", response.Code, response.Body.String())
	}
	assertCommandPlayerLogEmpty(t, fixture.commandLog)

	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist complete runtime identity: %v", err)
	}
	response = request()
	if response.Code != http.StatusOK {
		t.Fatalf("matching-generation room command status=%d body=%s", response.Code, response.Body.String())
	}
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
	if len(commands) != 1 || commands[0] != "save" {
		t.Fatalf("matching-generation runtime commands=%v, want [save]", commands)
	}
}

func TestRoomCommandRejectsExitedRegisteredProcess(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "vanilla", "offline", "ExitedProcessFixture", false)
	process, err := utils.StartProcess(
		fixture.room.ID,
		os.Args[0],
		[]string{"-test.run=^TestRoomCommandPlayerExitedHelper$", "--"},
		"",
		nil,
		io.Discard,
		"vanilla",
	)
	if err != nil {
		t.Fatalf("start exiting registered process: %v", err)
	}
	t.Cleanup(func() {
		if current, exists := utils.GetProcess(fixture.room.ID); exists && current == process {
			_ = utils.StopProcess(fixture.room.ID)
		}
	})
	waitForCommandPlayerCondition(t, func() bool { return !process.IsRunning() }, "registered process exit")
	if current, exists := utils.GetProcess(fixture.room.ID); !exists || current != process {
		t.Fatalf("exited process was not retained in registry: exists=%v current=%#v", exists, current)
	}
	if err := fixture.store.UpdateStatus(fixture.room.ID, "running", process.GetPID()); err != nil {
		t.Fatalf("persist exited process PID: %v", err)
	}

	response := performCommandPlayerRequest(
		SendRoomCommand,
		http.MethodPost,
		"/rooms/:id/command",
		fmt.Sprintf("/rooms/%d/command", fixture.room.ID),
		`{"command":"save"}`,
	)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "未运行") {
		t.Fatalf("exited registered process status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestRoomCommandPlayerExitedHelper(t *testing.T) {}

func TestPlayerActionsWaitForDeleteAndLeaveNoSideEffects(t *testing.T) {
	for _, action := range playerActionContractCases() {
		t.Run(action.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "DeleteRacePlayer", action.initialBanned)
			releaseWriter := lockRoomLifecycle(fixture.room.ID)
			released := false
			t.Cleanup(func() {
				if !released {
					releaseWriter()
				}
			})

			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				done <- performCommandPlayerRequest(
					action.handler,
					http.MethodPost,
					action.route,
					fmt.Sprintf(action.target, fixture.playerID),
					action.body,
				)
			}()
			waitForRoomLifecycleState(t, fixture.room.ID, true, 1)
			if err := fixture.store.Delete(fixture.room.ID); err != nil {
				t.Fatalf("commit room deletion during player action: %v", err)
			}
			releaseWriter()
			released = true

			select {
			case response := <-done:
				if response.Code != http.StatusConflict {
					t.Fatalf("post-DELETE player action status=%d body=%s", response.Code, response.Body.String())
				}
			case <-time.After(roomCommandPlayerWaitTimeout):
				t.Fatal("player action did not resume after DELETE writer released")
			}
			assertPlayerActionState(t, fixture.playerID, action.initialBanned, 0)
		})
	}
}

func TestPlayerActionsRejectMissingRoomWithoutSideEffects(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "MissingRoomPlayer", false)
	roomStorage = &commandContractRoomStorage{}

	for _, action := range playerActionContractCases() {
		response := performCommandPlayerRequest(
			action.handler,
			http.MethodPost,
			action.route,
			fmt.Sprintf(action.target, fixture.playerID),
			action.body,
		)
		if response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), "房间不存在") {
			t.Fatalf("%s missing-room status=%d body=%s", action.name, response.Code, response.Body.String())
		}
	}
	assertPlayerActionState(t, fixture.playerID, false, 0)
}

func TestPlayerActionsRejectStaleProcessPIDWithoutSideEffects(t *testing.T) {
	for _, action := range playerActionContractCases() {
		t.Run(action.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "StalePIDPlayer", action.initialBanned)
			process := fixture.startProcess(t)
			if err := fixture.store.UpdateStatus(fixture.room.ID, "running", process.GetPID()+1000); err != nil {
				t.Fatalf("persist stale player-action PID: %v", err)
			}

			response := performCommandPlayerRequest(
				action.handler,
				http.MethodPost,
				action.route,
				fmt.Sprintf(action.target, fixture.playerID),
				action.body,
			)
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "进程") {
				t.Fatalf("stale PID %s status=%d body=%s", action.name, response.Code, response.Body.String())
			}
			assertPlayerActionState(t, fixture.playerID, action.initialBanned, 0)
			assertCommandPlayerLogEmpty(t, fixture.commandLog)
		})
	}
}

func TestPlayerActionsRejectSamePIDWithDifferentPersistedGeneration(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "StaleGenerationPlayer", false)
	process := fixture.startProcess(t)
	if err := fixture.store.UpdateStatusWithGeneration(
		fixture.room.ID, "running", process.GetPID(), process.Generation(),
	); err != nil {
		t.Fatalf("persist current runtime identity: %v", err)
	}
	wrongGeneration := process.Generation() + 1
	if _, err := db.DB.Exec(`
		UPDATE rooms SET process_generation = ? WHERE id = ?
	`, wrongGeneration, fixture.room.ID); err != nil {
		t.Fatalf("persist stale generation: %v", err)
	}

	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("reload stale-generation room: room=%#v err=%v", room, err)
	}
	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil || player == nil {
		t.Fatalf("load player action target: player=%#v err=%v", player, err)
	}
	if _, err := activePlayerRoomProcess(player, room); !errors.Is(err, errPlayerProcessMismatch) {
		t.Fatalf("active process error=%v, want persisted-generation mismatch", err)
	}

	response := performCommandPlayerRequest(
		KickPlayer,
		http.MethodPost,
		"/players/:id/kick",
		fmt.Sprintf("/players/%d/kick", fixture.playerID),
		"",
	)
	if response.Code != http.StatusConflict {
		t.Fatalf("same-PID stale-generation action status=%d body=%s", response.Code, response.Body.String())
	}
	assertPlayerActionState(t, fixture.playerID, false, 0)
	assertCommandPlayerLogEmpty(t, fixture.commandLog)
}

func TestPlayerActionsRejectSamePIDWithoutPersistedGeneration(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "MissingGenerationPlayer", false)
	process := fixture.startProcess(t)
	if err := fixture.store.UpdateStatusWithGeneration(
		fixture.room.ID, "running", process.GetPID(), process.Generation(),
	); err != nil {
		t.Fatalf("persist current runtime identity: %v", err)
	}
	if _, err := db.DB.Exec(`
		UPDATE rooms SET process_generation = 0 WHERE id = ?
	`, fixture.room.ID); err != nil {
		t.Fatalf("clear persisted generation: %v", err)
	}

	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil {
		t.Fatalf("reload no-generation room: room=%#v err=%v", room, err)
	}
	player, err := getPlayerActionTargetByID(fixture.playerID)
	if err != nil || player == nil {
		t.Fatalf("load player action target: player=%#v err=%v", player, err)
	}
	if _, err := activePlayerRoomProcess(player, room); !errors.Is(err, errPlayerProcessMismatch) {
		t.Fatalf("active process error=%v, want missing-generation mismatch", err)
	}

	response := performCommandPlayerRequest(
		KickPlayer,
		http.MethodPost,
		"/players/:id/kick",
		fmt.Sprintf("/players/%d/kick", fixture.playerID),
		"",
	)
	if response.Code != http.StatusConflict {
		t.Fatalf("missing-generation action status=%d body=%s", response.Code, response.Body.String())
	}
	assertPlayerActionState(t, fixture.playerID, false, 0)
	assertCommandPlayerLogEmpty(t, fixture.commandLog)
}

func TestPlayerActionsClassifyStoppedAndMissingRuntimeWithoutSideEffects(t *testing.T) {
	for _, runtimeCase := range []struct {
		name   string
		status string
		pid    int
	}{
		{name: "stopped", status: "stopped", pid: 0},
		{name: "missing registry process", status: "running", pid: 778899},
	} {
		for _, action := range playerActionContractCases() {
			t.Run(runtimeCase.name+"/"+action.name, func(t *testing.T) {
				fixture := newCommandPlayerContractFixture(t, "tshock", "online", "NoRuntimePlayer", action.initialBanned)
				if err := fixture.store.UpdateStatus(fixture.room.ID, runtimeCase.status, runtimeCase.pid); err != nil {
					t.Fatalf("persist %s runtime state: %v", runtimeCase.name, err)
				}
				response := performCommandPlayerRequest(
					action.handler,
					http.MethodPost,
					action.route,
					fmt.Sprintf(action.target, fixture.playerID),
					action.body,
				)
				if runtimeCase.name == "stopped" && action.name == "unban" {
					// A stopped room has no live TShock ban cache to synchronize;
					// local unban is therefore the intentional offline path.
					if response.Code != http.StatusOK {
						t.Fatalf("stopped unban status=%d body=%s", response.Code, response.Body.String())
					}
					assertPlayerActionState(t, fixture.playerID, false, 1)
					return
				}
				if runtimeCase.name == "stopped" && action.name == "ban" {
					// v1.5.6: a players row still marked online in a stopped room
					// is not online (shared presence predicate, which the player
					// list shows), so the ban takes the offline path: it is
					// recorded locally and no command is sent.
					if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "目标玩家当前不在线") {
						t.Fatalf("stopped ban status=%d body=%s", response.Code, response.Body.String())
					}
					assertPlayerActionState(t, fixture.playerID, true, 1)
					assertCommandPlayerLogEmpty(t, fixture.commandLog)
					return
				}
				if response.Code != http.StatusBadRequest {
					t.Fatalf("%s %s status=%d body=%s", runtimeCase.name, action.name, response.Code, response.Body.String())
				}
				assertPlayerActionState(t, fixture.playerID, action.initialBanned, 0)
			})
		}
	}
}

func TestPlayerActionsRejectCommandSeparatorInjection(t *testing.T) {
	t.Run("ban reason before database lookup", func(t *testing.T) {
		oldDB := db.DB
		oldRoomStorage := roomStorage
		db.DB = nil
		roomStorage = nil
		t.Cleanup(func() {
			db.DB = oldDB
			roomStorage = oldRoomStorage
		})

		for _, separator := range []string{"\n", "\r", "\x00"} {
			body := mustCommandPlayerJSON(t, map[string]any{"reason": "grief" + separator + "exit"})
			response := performCommandPlayerRequest(BanPlayer, http.MethodPost, "/players/:id/ban", "/players/1/ban", body)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "封禁原因") {
				t.Fatalf("unsafe ban reason %q status=%d body=%s", separator, response.Code, response.Body.String())
			}
		}
	})

	for _, separator := range []string{"\n", "\r", "\x00"} {
		t.Run(fmt.Sprintf("player name %q", separator), func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "Injected"+separator+"exit", false)
			for _, action := range playerActionContractCases() {
				response := performCommandPlayerRequest(
					action.handler,
					http.MethodPost,
					action.route,
					fmt.Sprintf(action.target, fixture.playerID),
					action.body,
				)
				if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "玩家名") {
					t.Fatalf("unsafe name %s status=%d body=%s", action.name, response.Code, response.Body.String())
				}
			}
			assertPlayerActionState(t, fixture.playerID, false, 0)
		})
	}
}

func TestPlayerActionsSendExpectedRuntimeCommandAndPersistState(t *testing.T) {
	for _, action := range []struct {
		playerActionContractCase
		expectedCommand string
		expectedBanned  bool
		expectedLogType string
	}{
		{playerActionContractCase: playerActionContractCase{name: "kick", route: "/players/:id/kick", target: "/players/%d/kick", handler: KickPlayer}, expectedCommand: "kick Alice", expectedBanned: false, expectedLogType: models.ActivityTypePlayerKick},
		{playerActionContractCase: playerActionContractCase{name: "ban", route: "/players/:id/ban", target: "/players/%d/ban", handler: BanPlayer, body: `{"reason":"griefing"}`}, expectedCommand: "/ban add Alice griefing", expectedBanned: true, expectedLogType: models.ActivityTypePlayerBan},
		{playerActionContractCase: playerActionContractCase{name: "unban", route: "/players/:id/unban", target: "/players/%d/unban", handler: UnbanPlayer, initialBanned: true}, expectedCommand: "/ban del 42", expectedBanned: false, expectedLogType: models.ActivityTypePlayerUnban},
	} {
		t.Run(action.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "Alice", action.initialBanned)
			process := fixture.startProcess(t)
			if err := fixture.persistRunningProcess(process); err != nil {
				t.Fatalf("persist active player-action PID: %v", err)
			}

			response := performCommandPlayerRequest(
				action.handler,
				http.MethodPost,
				action.route,
				fmt.Sprintf(action.target, fixture.playerID),
				action.body,
			)
			if response.Code != http.StatusOK {
				t.Fatalf("successful %s status=%d body=%s", action.name, response.Code, response.Body.String())
			}
			commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
			if commands[0] != action.expectedCommand {
				t.Fatalf("%s command=%q want=%q", action.name, commands[0], action.expectedCommand)
			}
			assertPlayerActionState(t, fixture.playerID, action.expectedBanned, 1)
			if got := playerActionActivityCount(t, fixture.playerName, action.expectedLogType); got != 1 {
				t.Fatalf("%s activity count=%d want=1", action.name, got)
			}
		})
	}
}

func TestPlayerUnbanDoesNotChangeStateWhenRuntimeCommandIsUnsupported(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "vanilla", "online", "UnsupportedUnban", true)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist active vanilla PID: %v", err)
	}

	response := performCommandPlayerRequest(
		UnbanPlayer,
		http.MethodPost,
		"/players/:id/unban",
		fmt.Sprintf("/players/%d/unban", fixture.playerID),
		"",
	)
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "不支持") {
		t.Fatalf("unsupported unban status=%d body=%s", response.Code, response.Body.String())
	}
	assertPlayerActionState(t, fixture.playerID, true, 0)
	assertCommandPlayerLogEmpty(t, fixture.commandLog)
}

func TestPlayerActionsDoNotPersistStateWhenConsoleWriteFails(t *testing.T) {
	for _, action := range playerActionContractCases() {
		t.Run(action.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "online", "BrokenPipePlayer", action.initialBanned)
			process := fixture.startProcessWithClosedStdin(t)
			if err := fixture.store.UpdateStatus(fixture.room.ID, "running", process.GetPID()); err != nil {
				t.Fatalf("persist broken-pipe PID: %v", err)
			}

			response := performCommandPlayerRequest(
				action.handler,
				http.MethodPost,
				action.route,
				fmt.Sprintf(action.target, fixture.playerID),
				action.body,
			)
			// A zero-byte write to an already-closed process stdin is a known
			// transport conflict. The action must not mutate local state and the
			// client should be told to refresh the process identity before retrying.
			if response.Code != http.StatusConflict {
				t.Fatalf("broken-pipe %s status=%d body=%s", action.name, response.Code, response.Body.String())
			}
			assertPlayerActionState(t, fixture.playerID, action.initialBanned, 0)
			assertCommandPlayerLogEmpty(t, fixture.commandLog)
		})
	}
}

type playerActionContractCase struct {
	name          string
	route         string
	target        string
	handler       gin.HandlerFunc
	body          string
	initialBanned bool
}

func playerActionContractCases() []playerActionContractCase {
	return []playerActionContractCase{
		{name: "kick", route: "/players/:id/kick", target: "/players/%d/kick", handler: KickPlayer},
		{name: "ban", route: "/players/:id/ban", target: "/players/%d/ban", handler: BanPlayer, body: `{"reason":"contract"}`},
		{name: "unban", route: "/players/:id/unban", target: "/players/%d/unban", handler: UnbanPlayer, initialBanned: true},
	}
}

func performCommandPlayerRequest(handler gin.HandlerFunc, method, route, target, body string) *httptest.ResponseRecorder {
	router := gin.New()
	router.Handle(method, route, handler)
	request := httptest.NewRequest(method, target, bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func mustCommandPlayerJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal command/player request: %v", err)
	}
	return string(encoded)
}

func assertPlayerActionState(t *testing.T, playerID int, wantBanned bool, wantActivityCount int) {
	t.Helper()
	var banned bool
	if err := db.DB.QueryRow(`SELECT COALESCE(is_banned, 0) FROM players WHERE id = ?`, playerID).Scan(&banned); err != nil {
		t.Fatalf("read player action state: %v", err)
	}
	if banned != wantBanned {
		t.Fatalf("player banned=%v want=%v", banned, wantBanned)
	}
	var activityCount int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM activity_logs`).Scan(&activityCount); err != nil {
		t.Fatalf("count player action activities: %v", err)
	}
	if activityCount != wantActivityCount {
		t.Fatalf("player action activity count=%d want=%d", activityCount, wantActivityCount)
	}
}

func playerActionActivityCount(t *testing.T, playerName, activityType string) int {
	t.Helper()
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM activity_logs WHERE player_name = ? AND type = ?`, playerName, activityType).Scan(&count); err != nil {
		t.Fatalf("count %s activities: %v", activityType, err)
	}
	return count
}

func waitForCommandPlayerCommands(t *testing.T, path string, minimum int) []string {
	t.Helper()
	var commands []string
	waitForCommandPlayerCondition(t, func() bool {
		content, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		trimmed := strings.TrimSpace(string(content))
		if trimmed == "" {
			return false
		}
		commands = strings.Split(trimmed, "\n")
		return len(commands) >= minimum
	}, fmt.Sprintf("at least %d helper commands", minimum))
	return commands
}

func assertCommandPlayerLogEmpty(t *testing.T, path string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read rejected command log: %v", err)
	}
	if strings.TrimSpace(string(content)) != "" {
		t.Fatalf("rejected action wrote commands: %q", string(content))
	}
}

func waitForCommandPlayerCondition(t *testing.T, condition func() bool, description string) {
	t.Helper()
	deadline := time.Now().Add(roomCommandPlayerWaitTimeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}
