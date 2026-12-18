package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/storage"

	"github.com/gin-gonic/gin"
)

// fakeWorldGenerator stands in for the dedicated server. The test decides
// when it prints, writes the world or exits; Kill behaves like SIGKILL.
type fakeWorldGenerator struct {
	launch     worldGenerationLaunch
	config     map[string]string
	configMode os.FileMode
	exit       chan error
	killed     chan struct{}
	killOnce   sync.Once
}

func (generator *fakeWorldGenerator) Wait() error {
	select {
	case err := <-generator.exit:
		return err
	case <-generator.killed:
		return errors.New("signal: killed")
	}
}

func (generator *fakeWorldGenerator) Kill() error {
	generator.killOnce.Do(func() { close(generator.killed) })
	return nil
}

func (generator *fakeWorldGenerator) wasKilled() bool {
	select {
	case <-generator.killed:
		return true
	default:
		return false
	}
}

func (generator *fakeWorldGenerator) print(t *testing.T, line string) {
	t.Helper()
	if _, err := generator.launch.Output.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("write generator output: %v", err)
	}
}

func (generator *fakeWorldGenerator) writeWorld(t *testing.T, contents string) {
	t.Helper()
	if err := os.WriteFile(generator.config["world"], []byte(contents), 0644); err != nil {
		t.Fatalf("write generated world: %v", err)
	}
}

type worldGenerationFixture struct {
	t          *testing.T
	router     *gin.Engine
	launches   chan *fakeWorldGenerator
	launchErr  error
	mu         sync.Mutex
	generators []*fakeWorldGenerator
	ports      []int
}

func newWorldGenerationFixture(t *testing.T) *worldGenerationFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dataDir := t.TempDir()

	oldDataDir, oldSharedWorldsDir, oldLogsDir, oldServersDir := config.DataDir, config.SharedWorldsDir, config.LogsDir, config.ServersDir
	oldRoomStorage := roomStorage
	oldRegistry := worldGenerations
	oldStart, oldProbe := startWorldGenerationProcess, probeWorldGenerationPort
	oldTimeout, oldPoll, oldQuiet, oldExitWait, oldMax := worldGenerationTimeout, worldGenerationPollInterval,
		worldGenerationQuietPeriod, worldGenerationExitWait, worldGenerationMaxConcurrent
	t.Cleanup(func() {
		config.DataDir, config.SharedWorldsDir, config.LogsDir, config.ServersDir = oldDataDir, oldSharedWorldsDir, oldLogsDir, oldServersDir
		roomStorage = oldRoomStorage
		worldGenerations = oldRegistry
		startWorldGenerationProcess, probeWorldGenerationPort = oldStart, oldProbe
		worldGenerationTimeout, worldGenerationPollInterval, worldGenerationQuietPeriod, worldGenerationExitWait,
			worldGenerationMaxConcurrent = oldTimeout, oldPoll, oldQuiet, oldExitWait, oldMax
	})

	config.DataDir = dataDir
	config.SharedWorldsDir = filepath.Join(dataDir, "shared-worlds")
	config.LogsDir = filepath.Join(dataDir, "logs")
	config.ServersDir = filepath.Join(dataDir, "servers")
	if err := os.MkdirAll(config.SharedWorldsDir, 0755); err != nil {
		t.Fatalf("create shared worlds directory: %v", err)
	}
	roomStorage = nil
	worldGenerations = newWorldGenerationRegistry()
	worldGenerationTimeout = 10 * time.Second
	worldGenerationPollInterval = 5 * time.Millisecond
	// Long enough that only the "server started" line completes a task
	// unless a test shortens it.
	worldGenerationQuietPeriod = time.Minute
	worldGenerationExitWait = 2 * time.Second
	worldGenerationMaxConcurrent = 2

	fixture := &worldGenerationFixture{t: t, launches: make(chan *fakeWorldGenerator, 8)}
	nextPort := 40000
	probeWorldGenerationPort = func() (int, error) {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		if len(fixture.ports) > 0 {
			port := fixture.ports[0]
			fixture.ports = fixture.ports[1:]
			return port, nil
		}
		nextPort++
		return nextPort, nil
	}
	startWorldGenerationProcess = func(launch worldGenerationLaunch) (worldGenerationProcess, error) {
		if fixture.launchErr != nil {
			return nil, fixture.launchErr
		}
		configPath := ""
		for index, arg := range launch.Args {
			if arg == "-config" && index+1 < len(launch.Args) {
				configPath = launch.Args[index+1]
			}
		}
		content, err := os.ReadFile(configPath)
		if err != nil {
			t.Errorf("generator launched without a readable -config file %q: %v", configPath, err)
			return nil, err
		}
		info, err := os.Stat(configPath)
		if err != nil {
			return nil, err
		}
		generator := &fakeWorldGenerator{
			launch:     launch,
			config:     parseWorldGenerationConfig(t, string(content)),
			configMode: info.Mode().Perm(),
			exit:       make(chan error, 1),
			killed:     make(chan struct{}),
		}
		fixture.mu.Lock()
		fixture.generators = append(fixture.generators, generator)
		fixture.mu.Unlock()
		fixture.launches <- generator
		return generator, nil
	}

	// End every generator before the temporary directories are removed so no
	// supervisor touches them afterwards (cleanups run in reverse order).
	t.Cleanup(func() {
		fixture.mu.Lock()
		generators := append([]*fakeWorldGenerator(nil), fixture.generators...)
		fixture.mu.Unlock()
		for _, generator := range generators {
			_ = generator.Kill()
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			worldGenerations.mu.Lock()
			active := len(worldGenerations.active)
			worldGenerations.mu.Unlock()
			if active == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("%d world generation task(s) still active after the test", active)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	})

	fixture.router = gin.New()
	fixture.router.POST("/worlds", CreateWorld)
	fixture.router.GET("/worlds/tasks/:id", GetWorldGenerationTask)
	fixture.router.GET("/rooms/worlds", GetWorldsForRoom)
	return fixture
}

func parseWorldGenerationConfig(t *testing.T, content string) map[string]string {
	t.Helper()
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(content, "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("malformed generation config line %q in:\n%s", line, content)
		}
		if _, duplicate := values[key]; duplicate {
			t.Fatalf("generation config repeats %q:\n%s", key, content)
		}
		values[key] = value
	}
	return values
}

type worldGenerationResponse struct {
	Success bool                `json:"success"`
	Code    string              `json:"code"`
	Error   string              `json:"error"`
	Message string              `json:"message"`
	Data    worldGenerationTask `json:"data"`
}

func (fixture *worldGenerationFixture) request(method string, path string, body any) (int, worldGenerationResponse) {
	fixture.t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			fixture.t.Fatalf("encode request: %v", err)
		}
	}
	request := httptest.NewRequest(method, path, &payload)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	fixture.router.ServeHTTP(recorder, request)
	var response worldGenerationResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		fixture.t.Fatalf("decode %s %s response %q: %v", method, path, recorder.Body.String(), err)
	}
	return recorder.Code, response
}

func (fixture *worldGenerationFixture) create(body map[string]any) (int, worldGenerationResponse) {
	fixture.t.Helper()
	return fixture.request(http.MethodPost, "/worlds", body)
}

func (fixture *worldGenerationFixture) mustStart(body map[string]any) (worldGenerationTask, *fakeWorldGenerator) {
	fixture.t.Helper()
	status, response := fixture.create(body)
	if status != http.StatusAccepted || !response.Success || response.Data.Status != worldGenerationStatusGenerating || response.Data.ID == "" {
		fixture.t.Fatalf("POST /worlds = %d %+v, want 202 with a generating task", status, response)
	}
	select {
	case generator := <-fixture.launches:
		return response.Data, generator
	case <-time.After(5 * time.Second):
		fixture.t.Fatalf("generator for %s was not launched", response.Data.Filename)
		return worldGenerationTask{}, nil
	}
}

func (fixture *worldGenerationFixture) task(id string) worldGenerationTask {
	fixture.t.Helper()
	status, response := fixture.request(http.MethodGet, "/worlds/tasks/"+id, nil)
	if status != http.StatusOK || !response.Success {
		fixture.t.Fatalf("GET /worlds/tasks/%s = %d %+v", id, status, response)
	}
	return response.Data
}

func (fixture *worldGenerationFixture) waitFinished(id string) worldGenerationTask {
	fixture.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		task := fixture.task(id)
		if task.Status != worldGenerationStatusGenerating {
			if task.FinishedAt == nil {
				fixture.t.Fatalf("finished task %s has no finishedAt: %+v", id, task)
			}
			return task
		}
		if time.Now().After(deadline) {
			fixture.t.Fatalf("task %s is still generating: %+v", id, task)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (fixture *worldGenerationFixture) assertNoLaunch() {
	fixture.t.Helper()
	select {
	case generator := <-fixture.launches:
		fixture.t.Fatalf("unexpected generator launch: %+v", generator.launch)
	default:
	}
}

func (fixture *worldGenerationFixture) roomWorldNames(serverType string) []string {
	fixture.t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/rooms/worlds?serverType="+serverType, nil)
	recorder := httptest.NewRecorder()
	fixture.router.ServeHTTP(recorder, request)
	var response struct {
		Data []WorldInfo `json:"data"`
	}
	if recorder.Code != http.StatusOK {
		fixture.t.Fatalf("GET /rooms/worlds = %d %s", recorder.Code, recorder.Body.String())
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		fixture.t.Fatalf("decode world list: %v", err)
	}
	names := make([]string, 0, len(response.Data))
	for _, world := range response.Data {
		names = append(names, world.Name)
	}
	return names
}

func assertWorldGenerationStagingRemoved(t *testing.T, generator *fakeWorldGenerator) {
	t.Helper()
	stagingDir := filepath.Dir(generator.config["world"])
	if _, err := os.Stat(stagingDir); !os.IsNotExist(err) {
		t.Fatalf("staging directory %s (temporary config and partial world) still exists: %v", stagingDir, err)
	}
}

func assertSharedWorldAbsent(t *testing.T, filename string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(config.SharedWorldsDir, filename)); !os.IsNotExist(err) {
		t.Fatalf("shared world %s was published: %v", filename, err)
	}
}

func TestCreateSharedWorldPublishesWorldOnlyAfterGeneratorEnds(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)

	task, generator := fixture.mustStart(map[string]any{"name": "Shared Test", "filename": "shared-test", "size": 2, "seed": " abc "})
	if task.Filename != "shared-test.wld" || task.Name != "Shared Test" || task.ServerType != "vanilla" || task.Size != 2 {
		t.Fatalf("task = %+v", task)
	}

	// Launch contract: the installed vanilla binary, only a -config argument,
	// and a private staging directory under the data directory.
	vanillaBinary, err := findVanillaServerBinary(filepath.Join(config.ServersDir, "vanilla"))
	if err != nil {
		t.Fatal(err)
	}
	launch := generator.launch
	stagingDir := filepath.Join(config.DataDir, "worldgen", task.ID)
	configPath := filepath.Join(stagingDir, "serverconfig.txt")
	if launch.Command != vanillaBinary || launch.Dir != filepath.Dir(vanillaBinary) ||
		len(launch.Args) != 2 || launch.Args[0] != "-config" || launch.Args[1] != configPath {
		t.Fatalf("launch = %+v, want %s -config %s", launch, vanillaBinary, configPath)
	}
	if runtime.GOOS != "windows" && generator.configMode != 0600 {
		t.Fatalf("temporary config mode = %v, want 0600", generator.configMode)
	}
	want := map[string]string{
		"world":      filepath.Join(stagingDir, "shared-test.wld"),
		"autocreate": "2",
		"worldname":  "Shared Test",
		"seed":       "abc",
		"port":       "40001",
	}
	for key, value := range want {
		if generator.config[key] != value {
			t.Fatalf("config %s = %q, want %q (config %v)", key, generator.config[key], value, generator.config)
		}
	}
	if len(generator.config["password"]) < 16 {
		t.Fatalf("temporary server must be protected by a random password, config %v", generator.config)
	}

	// While generating, nothing is selectable and the task reports progress.
	generator.print(t, "正在生成世界版图: 35%")
	if current := fixture.task(task.ID); current.Status != worldGenerationStatusGenerating || current.Progress != "正在生成世界版图: 35%" {
		t.Fatalf("task while generating = %+v", current)
	}
	generator.writeWorld(t, "complete-world")
	time.Sleep(50 * time.Millisecond)
	if current := fixture.task(task.ID); current.Status != worldGenerationStatusGenerating {
		t.Fatalf("task finished before the server reported it was up: %+v", current)
	}
	if names := fixture.roomWorldNames("vanilla"); containsString(names, "shared-test.wld") {
		t.Fatalf("world is selectable while it is still being generated: %v", names)
	}
	assertSharedWorldAbsent(t, "shared-test.wld")

	generator.print(t, "Server started")
	finished := fixture.waitFinished(task.ID)
	if finished.Status != worldGenerationStatusReady || finished.Error != "" {
		t.Fatalf("finished task = %+v, want ready", finished)
	}
	if !generator.wasKilled() {
		t.Fatal("generator was not ended after the world was written")
	}
	published, err := os.ReadFile(filepath.Join(config.SharedWorldsDir, "shared-test.wld"))
	if err != nil || string(published) != "complete-world" {
		t.Fatalf("published world = %q, %v", published, err)
	}
	assertWorldGenerationStagingRemoved(t, generator)
	if names := fixture.roomWorldNames("tshock"); !containsString(names, "shared-test.wld") {
		t.Fatalf("ready world is not listed for rooms: %v", names)
	}
	logContent, err := os.ReadFile(filepath.Join(config.LogsDir, "world-create-shared-test.wld.log"))
	if err != nil || !strings.Contains(string(logContent), "Server started") {
		t.Fatalf("generator output was not logged: %q, %v", logContent, err)
	}

	// The name is free again, but the file now exists.
	status, response := fixture.create(map[string]any{"name": "Again", "filename": "shared-test.wld", "size": 1})
	if status != http.StatusConflict || response.Code != worldAlreadyExistsCode {
		t.Fatalf("POST existing world = %d %+v, want 409 %s", status, response, worldAlreadyExistsCode)
	}
	fixture.assertNoLaunch()
}

func TestCreateSharedWorldCompletesWhenWorldStaysUnchangedWithoutReadyLine(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)
	worldGenerationQuietPeriod = 40 * time.Millisecond

	task, generator := fixture.mustStart(map[string]any{"name": "Quiet", "filename": "quiet.wld", "size": 1})
	generator.print(t, "some localized output without a known keyword")
	generator.writeWorld(t, "quiet-world")
	finished := fixture.waitFinished(task.ID)
	if finished.Status != worldGenerationStatusReady || !generator.wasKilled() {
		t.Fatalf("finished = %+v killed=%v, want ready after the quiet period", finished, generator.wasKilled())
	}
	if published, err := os.ReadFile(filepath.Join(config.SharedWorldsDir, "quiet.wld")); err != nil || string(published) != "quiet-world" {
		t.Fatalf("published world = %q, %v", published, err)
	}
	assertWorldGenerationStagingRemoved(t, generator)
}

func TestCreateSharedWorldTimeoutKillsGeneratorAndDiscardsPartialWorld(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)
	worldGenerationTimeout = 150 * time.Millisecond

	task, generator := fixture.mustStart(map[string]any{"name": "Slow", "filename": "slow", "size": 3})
	generator.print(t, "正在放置宝箱: 80%")
	// A partially written world is never published, even though it exists.
	generator.writeWorld(t, "partial")
	finished := fixture.waitFinished(task.ID)
	if finished.Status != worldGenerationStatusFailed || !strings.Contains(finished.Error, "超时") {
		t.Fatalf("finished = %+v, want failed with a timeout reason", finished)
	}
	if finished.Progress != "正在放置宝箱: 80%" {
		t.Fatalf("progress = %q, want the last output line", finished.Progress)
	}
	if !generator.wasKilled() {
		t.Fatal("timed out generator was not killed")
	}
	assertSharedWorldAbsent(t, "slow.wld")
	assertWorldGenerationStagingRemoved(t, generator)

	// The reservation is released, so the same name can be generated again.
	worldGenerationTimeout = 10 * time.Second
	retry, retryGenerator := fixture.mustStart(map[string]any{"name": "Slow", "filename": "slow.wld", "size": 3})
	retryGenerator.writeWorld(t, "full")
	retryGenerator.print(t, "Listening on port 40002")
	if finished := fixture.waitFinished(retry.ID); finished.Status != worldGenerationStatusReady {
		t.Fatalf("retry = %+v, want ready", finished)
	}
}

func TestCreateSharedWorldReportsGeneratorExit(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		writeWorld bool
		ready      bool
		exitErr    error
		wantStatus string
		wantError  []string
	}{
		{name: "exit before writing", exitErr: errors.New("exit status 1"), wantStatus: worldGenerationStatusFailed,
			wantError: []string{"exit status 1", "Unable to load native library", "world-create-crash.wld.log"}},
		{name: "crash with an unconfirmed world", writeWorld: true, exitErr: errors.New("signal: segmentation fault"),
			wantStatus: worldGenerationStatusFailed, wantError: []string{"segmentation fault"}},
		{name: "clean exit after writing", writeWorld: true, wantStatus: worldGenerationStatusReady},
		{name: "crash after the server was up", writeWorld: true, ready: true, exitErr: errors.New("exit status 134"),
			wantStatus: worldGenerationStatusReady},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newWorldGenerationFixture(t)
			writeRoomVanillaCore(t)

			task, generator := fixture.mustStart(map[string]any{"name": "Crash", "filename": "crash", "size": 2})
			generator.print(t, "Error: Unable to load native library")
			if testCase.writeWorld {
				generator.writeWorld(t, "world")
			}
			if testCase.ready {
				generator.print(t, "Type 'help' for a list of commands.")
			}
			generator.exit <- testCase.exitErr
			finished := fixture.waitFinished(task.ID)
			if finished.Status != testCase.wantStatus {
				t.Fatalf("finished = %+v, want %s", finished, testCase.wantStatus)
			}
			for _, fragment := range testCase.wantError {
				if !strings.Contains(finished.Error, fragment) {
					t.Fatalf("error %q does not mention %q", finished.Error, fragment)
				}
			}
			if testCase.wantStatus == worldGenerationStatusFailed {
				assertSharedWorldAbsent(t, "crash.wld")
			} else if _, err := os.Stat(filepath.Join(config.SharedWorldsDir, "crash.wld")); err != nil {
				t.Fatalf("world was not published: %v", err)
			}
			assertWorldGenerationStagingRemoved(t, generator)
		})
	}
}

func TestCreateSharedWorldRejectsDuplicateNamesAndLimitsConcurrency(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)

	first, firstGenerator := fixture.mustStart(map[string]any{"name": "Dup", "filename": "dup", "size": 2})
	for _, filename := range []string{"dup", "dup.wld", "DUP.wld"} {
		status, response := fixture.create(map[string]any{"name": "Dup", "filename": filename, "size": 2})
		if status != http.StatusConflict || response.Success || response.Code != worldGenerationInProgressCode {
			t.Fatalf("duplicate %q = %d %+v, want 409 %s", filename, status, response, worldGenerationInProgressCode)
		}
	}

	if err := os.WriteFile(filepath.Join(config.SharedWorldsDir, "existing.wld"), []byte("world"), 0644); err != nil {
		t.Fatal(err)
	}
	status, response := fixture.create(map[string]any{"name": "Existing", "filename": "existing", "size": 2})
	if status != http.StatusConflict || response.Code != worldAlreadyExistsCode {
		t.Fatalf("existing shared world = %d %+v", status, response)
	}
	roomDir := filepath.Join(config.DataDir, "rooms", "room-7")
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roomDir, "roomworld.wld"), []byte("world"), 0644); err != nil {
		t.Fatal(err)
	}
	status, response = fixture.create(map[string]any{"name": "Room", "filename": "roomworld", "size": 2})
	if status != http.StatusConflict || response.Code != worldAlreadyExistsCode || !strings.Contains(response.Error, "room-7") {
		t.Fatalf("room world name = %d %+v, want 409 naming room-7", status, response)
	}
	fixture.assertNoLaunch()

	second, secondGenerator := fixture.mustStart(map[string]any{"name": "Second", "filename": "second", "size": 1})
	if firstGenerator.config["port"] == secondGenerator.config["port"] {
		t.Fatalf("concurrent generations share port %s", firstGenerator.config["port"])
	}
	status, response = fixture.create(map[string]any{"name": "Third", "filename": "third", "size": 1})
	if status != http.StatusTooManyRequests || response.Code != worldGenerationBusyCode {
		t.Fatalf("third concurrent generation = %d %+v, want 429 %s", status, response, worldGenerationBusyCode)
	}
	fixture.assertNoLaunch()

	firstGenerator.writeWorld(t, "dup-world")
	firstGenerator.print(t, "Server started")
	if finished := fixture.waitFinished(first.ID); finished.Status != worldGenerationStatusReady {
		t.Fatalf("first = %+v", finished)
	}
	secondGenerator.exit <- errors.New("exit status 1")
	if finished := fixture.waitFinished(second.ID); finished.Status != worldGenerationStatusFailed {
		t.Fatalf("second = %+v", finished)
	}
}

type worldGenerationRoomStore struct {
	storage.RoomStorage
	rooms []models.Room
}

func (store worldGenerationRoomStore) GetAll() ([]models.Room, error) {
	return store.rooms, nil
}

func TestWorldGenerationPortAvoidsRoomAndActiveGenerationPorts(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)
	roomStorage = worldGenerationRoomStore{rooms: []models.Room{{ID: 1, Port: 7777}, {ID: 2, Port: 40010}}}
	fixture.ports = []int{7777, 40010, 40011, 40011, 7777, 40012}

	_, first := fixture.mustStart(map[string]any{"name": "One", "filename": "one", "size": 1})
	_, second := fixture.mustStart(map[string]any{"name": "Two", "filename": "two", "size": 1})
	if first.config["port"] != "40011" || second.config["port"] != "40012" {
		t.Fatalf("ports = %s, %s; want 40011 then 40012 (room ports and the running generation's port skipped)",
			first.config["port"], second.config["port"])
	}
}

// A room created to make its own world (or a legacy room) claims its world
// name before the world file exists. A shared world with that name would be
// hidden by the room's world once it is generated, or adopted by a legacy
// room in place of a new world, so it must not be generated.
func TestCreateSharedWorldRejectsNameClaimedByRoomWithoutWorldFile(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)
	roomStorage = worldGenerationRoomStore{rooms: []models.Room{
		{ID: 1, Name: "Pending", ServerType: "tshock", WorldFile: "Pending.wld", WorldSource: roomWorldSourceNew, Port: 7777},
		{ID: 2, Name: "Legacy", ServerType: "vanilla", WorldFile: "legacy.wld", Port: 7778},
		{ID: 3, Name: "Copy", ServerType: "vanilla", WorldFile: "wanted.wld", WorldSource: roomWorldSourceExisting, Port: 7779},
		{ID: 4, Name: "Modded", ServerType: "tmodloader", WorldFile: "modded.twld", WorldSource: roomWorldSourceNew, Port: 7780},
	}}

	for _, testCase := range []struct{ filename, room string }{
		{filename: "pending", room: "Pending"},
		{filename: "PENDING.wld", room: "Pending"},
		{filename: "Legacy", room: "Legacy"},
	} {
		status, response := fixture.create(map[string]any{"name": "Claimed", "filename": testCase.filename, "size": 1})
		if status != http.StatusConflict || response.Success || response.Code != worldAlreadyExistsCode ||
			!strings.Contains(response.Error, testCase.room) {
			t.Fatalf("shared world %q = %d %+v, want 409 %s naming room %s", testCase.filename, status, response, worldAlreadyExistsCode, testCase.room)
		}
	}
	fixture.assertNoLaunch()

	// A room waiting to copy this world, and a tModLoader room's world, do not block it.
	fixture.mustStart(map[string]any{"name": "Wanted", "filename": "wanted", "size": 1})
	fixture.mustStart(map[string]any{"name": "Modded", "filename": "modded", "size": 1})
}

// While a shared world is generated it is not listed anywhere yet, but it is
// published under its name when ready; a new room must not take that name.
func TestCreateNewWorldRoomRejectsNameOfGeneratingSharedWorld(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)
	writeRoomTShockCore(t, "6.2.1", true)
	// Room rows live in a real SQLite database; the shared world directory
	// stays the fixture's.
	t.Cleanup(setupRoomWorldFileTest(t))
	fixture.router.POST("/rooms", CreateRoom)

	task, generator := fixture.mustStart(map[string]any{"name": "Gen", "filename": "Gen", "size": 1})
	createRoom := func(serverType, worldFile, source string) *httptest.ResponseRecorder {
		payload := fmt.Sprintf(`{"name":"room","serverType":%q,"worldFile":%q,"worldSource":%q,"port":7777,"maxPlayers":8}`, serverType, worldFile, source)
		request := httptest.NewRequest(http.MethodPost, "/rooms", strings.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		fixture.router.ServeHTTP(recorder, request)
		return recorder
	}
	for _, testCase := range []struct{ serverType, worldFile string }{{"vanilla", "gen"}, {"tshock", "GEN.wld"}} {
		response := createRoom(testCase.serverType, testCase.worldFile, roomWorldSourceNew)
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "WORLD_NAME_CONFLICT") ||
			!strings.Contains(response.Body.String(), "正在生成的共享世界") {
			t.Fatalf("new %s room %q while %s generates = %d %s, want 409 WORLD_NAME_CONFLICT", testCase.serverType, testCase.worldFile, task.Filename, response.Code, response.Body.String())
		}
	}
	// Choosing the generated world on purpose is allowed.
	if response := createRoom("tshock", "Gen.wld", roomWorldSourceExisting); response.Code != http.StatusOK {
		t.Fatalf("existing-world room = %d %s", response.Code, response.Body.String())
	}

	generator.writeWorld(t, "gen-world")
	generator.print(t, "Server started")
	if finished := fixture.waitFinished(task.ID); finished.Status != worldGenerationStatusReady {
		t.Fatalf("generation = %+v", finished)
	}
	// Once published, the shared world itself is the conflict.
	if response := createRoom("vanilla", "gen", roomWorldSourceNew); response.Code != http.StatusConflict ||
		!strings.Contains(response.Body.String(), "共享世界") {
		t.Fatalf("new room after publish = %d %s, want 409 naming the shared world", response.Code, response.Body.String())
	}
	if response := createRoom("vanilla", "fresh", roomWorldSourceNew); response.Code != http.StatusOK {
		t.Fatalf("unrelated new room = %d %s", response.Code, response.Body.String())
	}
}

func TestCreateSharedWorldRejectsInvalidRequestsWithoutLaunching(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)

	for _, testCase := range []struct {
		body     map[string]any
		fragment string
	}{
		{body: map[string]any{"name": "M", "filename": "m", "size": 2, "serverType": "tmodloader"}, fragment: "tModLoader"},
		{body: map[string]any{"name": "M", "filename": "m", "size": 2, "serverType": "other"}, fragment: "不支持"},
		{body: map[string]any{"name": "M", "filename": "m", "size": 4}, fragment: "世界大小"},
		{body: map[string]any{"name": "M", "filename": "a/b", "size": 2}, fragment: "文件名不合法"},
		{body: map[string]any{"name": "M", "filename": "..", "size": 2}, fragment: "文件名不合法"},
		{body: map[string]any{"name": "M", "filename": "line\nbreak", "size": 2}, fragment: "文件名不合法"},
		{body: map[string]any{"name": "Line\nBreak", "filename": "linebreak", "size": 2}, fragment: "换行"},
		{body: map[string]any{"name": "M", "filename": "seed", "size": 2, "seed": "a\rworld=/etc/x"}, fragment: "换行"},
	} {
		status, response := fixture.create(testCase.body)
		if status != http.StatusBadRequest || response.Success || !strings.Contains(response.Error, testCase.fragment) {
			t.Fatalf("POST %v = %d %+v, want 400 mentioning %q", testCase.body, status, response, testCase.fragment)
		}
	}
	fixture.assertNoLaunch()

	// A rejected request leaves no staging directory and no reservation.
	entries, err := os.ReadDir(filepath.Join(config.DataDir, "worldgen"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("rejected requests left staging directories: %v", entries)
	}
	// The extension is stored in the lowercase form rooms look up.
	task, generator := fixture.mustStart(map[string]any{"name": "Seed", "filename": "seed.WLD", "size": 2})
	if task.Filename != "seed.wld" || normalizeRoomWorldFile("vanilla", task.Filename) != task.Filename {
		t.Fatalf("filename = %q", task.Filename)
	}
	generator.writeWorld(t, "w")
	generator.print(t, "Server started")
	if finished := fixture.waitFinished(task.ID); finished.Status != worldGenerationStatusReady {
		t.Fatalf("finished = %+v", finished)
	}
}

func TestCreateSharedWorldReportsMissingServerAndLaunchFailure(t *testing.T) {
	fixture := newWorldGenerationFixture(t)

	status, response := fixture.create(map[string]any{"name": "No", "filename": "noserver", "size": 2})
	if status != http.StatusInternalServerError || !strings.Contains(response.Error, "Vanilla服务器未安装") {
		t.Fatalf("missing vanilla = %d %+v", status, response)
	}
	status, response = fixture.create(map[string]any{"name": "No", "filename": "noserver", "size": 2, "serverType": "tshock"})
	if status != http.StatusConflict || !strings.Contains(response.Error, "TShock") {
		t.Fatalf("missing TShock = %d %+v", status, response)
	}

	writeRoomVanillaCore(t)
	fixture.launchErr = errors.New("exec format error")
	status, response = fixture.create(map[string]any{"name": "No", "filename": "noserver", "size": 2})
	if status != http.StatusInternalServerError || !strings.Contains(response.Error, "exec format error") {
		t.Fatalf("launch failure = %d %+v", status, response)
	}
	fixture.assertNoLaunch()
	entries, _ := os.ReadDir(filepath.Join(config.DataDir, "worldgen"))
	if len(entries) != 0 {
		t.Fatalf("failed launch left staging directories: %v", entries)
	}

	fixture.launchErr = nil
	task, generator := fixture.mustStart(map[string]any{"name": "No", "filename": "noserver", "size": 2})
	generator.exit <- nil
	if finished := fixture.waitFinished(task.ID); finished.Status != worldGenerationStatusFailed {
		t.Fatalf("clean exit without a world = %+v, want failed", finished)
	}
}

func TestCreateSharedWorldWithTShockKeepsServerDataInStaging(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomTShockCore(t, "5", true)

	task, generator := fixture.mustStart(map[string]any{"name": "TShock World", "filename": "tshock-world", "size": 1, "serverType": "tshock"})
	if task.ServerType != "tshock" {
		t.Fatalf("task = %+v", task)
	}
	tshockDir := filepath.Join(config.ServersDir, "tshock")
	stagingDir := filepath.Join(config.DataDir, "worldgen", task.ID)
	launch := generator.launch
	if launch.Command != filepath.Join(tshockDir, "TShock.Server") || launch.Dir != tshockDir {
		t.Fatalf("launch = %+v", launch)
	}
	wantArgs := map[string]string{
		"-config":     filepath.Join(stagingDir, "serverconfig.txt"),
		"-configpath": filepath.Join(stagingDir, "tshock"),
		"-logpath":    filepath.Join(stagingDir, "tshock", "logs"),
		"-worldpath":  stagingDir,
		"-port":       generator.config["port"],
	}
	seen := map[string]int{}
	for index, arg := range launch.Args {
		if want, ok := wantArgs[arg]; ok {
			seen[arg]++
			if index+1 >= len(launch.Args) || launch.Args[index+1] != want {
				t.Fatalf("launch arg %s in %v, want %q", arg, launch.Args, want)
			}
		}
	}
	for flag := range wantArgs {
		if seen[flag] != 1 {
			t.Fatalf("launch arg %s appears %d times in %v", flag, seen[flag], launch.Args)
		}
	}
	if port, err := strconv.Atoi(generator.config["port"]); err != nil || port == 7777 {
		t.Fatalf("TShock generation port = %q", generator.config["port"])
	}

	generator.writeWorld(t, "tshock-world")
	generator.print(t, "服务器已启动")
	if finished := fixture.waitFinished(task.ID); finished.Status != worldGenerationStatusReady {
		t.Fatalf("finished = %+v", finished)
	}
	if _, err := os.Stat(filepath.Join(config.SharedWorldsDir, "tshock-world.wld")); err != nil {
		t.Fatalf("TShock world was not published: %v", err)
	}
	assertWorldGenerationStagingRemoved(t, generator)
}

func TestWorldGenerationRemovesStagingLeftByPreviousPanelProcess(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	writeRoomVanillaCore(t)
	stale := filepath.Join(config.DataDir, "worldgen", "wg-stale")
	if err := os.MkdirAll(stale, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "serverconfig.txt"), []byte("password=old\n"), 0600); err != nil {
		t.Fatal(err)
	}

	task, generator := fixture.mustStart(map[string]any{"name": "Fresh", "filename": "fresh", "size": 1})
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale staging directory survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(config.DataDir, "worldgen", task.ID)); err != nil {
		t.Fatalf("current staging directory missing: %v", err)
	}
	generator.exit <- errors.New("exit status 1")
	fixture.waitFinished(task.ID)
}

func TestWorldGenerationTaskEndpointReportsUnknownTasks(t *testing.T) {
	fixture := newWorldGenerationFixture(t)
	status, response := fixture.request(http.MethodGet, "/worlds/tasks/wg-missing", nil)
	if status != http.StatusNotFound || response.Code != worldGenerationTaskNotFoundCode || response.Error == "" {
		t.Fatalf("unknown task = %d %+v", status, response)
	}
}

func TestWorldGenerationOutputTracksLinesAcrossWrites(t *testing.T) {
	var logged bytes.Buffer
	output := &worldGenerationOutput{log: &logged}
	for _, chunk := range []string{"Resetting game ", "objects\r\n正在生成", "世界版图: 1%\r", "Listening on port 41234\n", "tail"} {
		if _, err := output.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	last, ready := output.state()
	if last != "Listening on port 41234" || !ready {
		t.Fatalf("state = %q ready=%v", last, ready)
	}
	output.detach()
	if last, _ := output.state(); last != "tail" {
		t.Fatalf("detach did not flush the partial line: %q", last)
	}
	if _, err := output.Write([]byte("after detach\n")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logged.String(), "after detach") || !strings.HasPrefix(logged.String(), "Resetting game objects") {
		t.Fatalf("log = %q", logged.String())
	}
}
