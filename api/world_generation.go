package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"terraria-panel/config"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

// Shared world creation runs the dedicated server only long enough to write
// the world. The server keeps listening after autocreate finishes, so every
// generation is a managed task: it gets a private staging directory with a
// temporary 0600 config and a free port, it is ended as soon as the world
// file is complete (or when it times out), and the world is published into
// the shared directory only after the process has ended. Until then it is
// not listed anywhere and cannot be selected for a room.

const (
	worldGenerationStatusGenerating = "generating"
	worldGenerationStatusReady      = "ready"
	worldGenerationStatusFailed     = "failed"

	worldGenerationInProgressCode   = "WORLD_GENERATION_IN_PROGRESS"
	worldGenerationBusyCode         = "WORLD_GENERATION_BUSY"
	worldGenerationTaskNotFoundCode = "WORLD_GENERATION_TASK_NOT_FOUND"
	worldAlreadyExistsCode          = "WORLD_ALREADY_EXISTS"

	worldGenerationOutputLineLimit = 512
	worldGenerationRetainedTasks   = 50
)

// Tunables are package variables so contract tests can shorten them. A task
// copies them when it starts, so later changes never affect running tasks.
var (
	worldGenerationTimeout       = 20 * time.Minute
	worldGenerationPollInterval  = 500 * time.Millisecond
	worldGenerationQuietPeriod   = 10 * time.Second
	worldGenerationExitWait      = 15 * time.Second
	worldGenerationMaxConcurrent = 2
	worldGenerationRetention     = time.Hour
)

// startWorldGenerationProcess is replaceable in contract tests, like
// startRoomProcess, so the task lifecycle can be driven by a fake server.
var startWorldGenerationProcess = startWorldGenerationExecProcess

// probeWorldGenerationPort asks the OS for a currently free TCP port.
var probeWorldGenerationPort = func() (int, error) {
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

var worldGenerations = newWorldGenerationRegistry()

type worldGenerationLaunch struct {
	Command string
	Args    []string
	Dir     string
	Output  io.Writer
}

type worldGenerationProcess interface {
	// Wait blocks until the process has exited.
	Wait() error
	// Kill ends the process (on Linux its whole process group).
	Kill() error
}

type execWorldGenerationProcess struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
}

func startWorldGenerationExecProcess(launch worldGenerationLaunch) (worldGenerationProcess, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, launch.Command, launch.Args...)
	cmd.Dir = launch.Dir
	cmd.Stdout = launch.Output
	cmd.Stderr = launch.Output
	// The dedicated server reads console commands once it is up. Keep stdin
	// open (it is closed by Wait) so it never reads EOF while it is running.
	if _, err := cmd.StdinPipe(); err != nil {
		cancel()
		return nil, err
	}
	cmd.WaitDelay = 5 * time.Second
	configureWorldGenerationCommand(cmd)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	return &execWorldGenerationProcess{cmd: cmd, cancel: cancel}, nil
}

func (process *execWorldGenerationProcess) Wait() error {
	err := process.cmd.Wait()
	process.cancel()
	return err
}

func (process *execWorldGenerationProcess) Kill() error {
	process.cancel()
	return nil
}

// worldGenerationTask is the status exposed by POST /worlds and
// GET /worlds/tasks/:id.
type worldGenerationTask struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Filename   string     `json:"filename"`
	ServerType string     `json:"serverType"`
	Size       int        `json:"size"`
	Status     string     `json:"status"`
	Progress   string     `json:"progress,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

type worldGenerationRequest struct {
	Name       string
	Filename   string
	ServerType string
	Size       int
	Seed       string
}

type worldGenerationRequestError struct {
	status  int
	code    string
	message string
}

func (err *worldGenerationRequestError) Error() string {
	return err.message
}

func newWorldGenerationRequestError(status int, code string, message string) *worldGenerationRequestError {
	return &worldGenerationRequestError{status: status, code: code, message: message}
}

func respondWorldGenerationError(c *gin.Context, err error) {
	requestErr, ok := err.(*worldGenerationRequestError)
	if !ok {
		requestErr = newWorldGenerationRequestError(http.StatusInternalServerError, "", err.Error())
	}
	body := gin.H{"success": false, "error": requestErr.message}
	if requestErr.code != "" {
		body["code"] = requestErr.code
	}
	c.JSON(requestErr.status, body)
}

// normalizeWorldGenerationRequest validates the request and fills defaults.
func normalizeWorldGenerationRequest(req WorldCreateRequest) (worldGenerationRequest, error) {
	invalid := func(message string) error {
		return newWorldGenerationRequestError(http.StatusBadRequest, "", message)
	}
	if req.Size < 1 || req.Size > 3 {
		return worldGenerationRequest{}, invalid("世界大小必须是 1(小)、2(中) 或 3(大)")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return worldGenerationRequest{}, invalid("世界名称不能为空")
	}
	seed := strings.TrimSpace(req.Seed)
	// Both values go into the "key=value" server config.
	if err := rejectServerConfigLineBreak("世界名称", name); err != nil {
		return worldGenerationRequest{}, invalid(err.Error())
	}
	if err := rejectServerConfigLineBreak("世界种子", seed); err != nil {
		return worldGenerationRequest{}, invalid(err.Error())
	}
	// Rooms refer to worlds by base name plus a lowercase ".wld"
	// (normalizeRoomWorldFile), so "World.WLD" is stored as "World.wld".
	base := strings.TrimSpace(req.Filename)
	if ext := filepath.Ext(base); strings.EqualFold(ext, ".wld") {
		base = strings.TrimSuffix(base, ext)
	}
	if strings.TrimSpace(base) == "" || base == "." || base == ".." ||
		strings.ContainsAny(base, "/\\") || strings.ContainsFunc(base, unicode.IsControl) {
		return worldGenerationRequest{}, invalid("文件名不合法")
	}
	filename := base + ".wld"
	serverType := strings.ToLower(strings.TrimSpace(req.ServerType))
	switch serverType {
	case "":
		serverType = "vanilla"
	case "vanilla", "tshock":
	case "tmodloader":
		return worldGenerationRequest{}, invalid("tModLoader 世界需要模组数据，不支持创建共享世界；请在创建房间时选择“首次启动时创建新世界”")
	default:
		return worldGenerationRequest{}, invalid("不支持的服务器类型")
	}
	return worldGenerationRequest{
		Name:       name,
		Filename:   filename,
		ServerType: serverType,
		Size:       req.Size,
		Seed:       seed,
	}, nil
}

// worldGenerationOutput tees the server output into the task log and keeps
// the last line plus whether a "server is up" line has been printed. The
// dedicated server prints those lines only after the generated world has
// been saved, validated and loaded again.
type worldGenerationOutput struct {
	mu      sync.Mutex
	log     io.Writer
	partial []byte
	last    string
	ready   bool
}

func (output *worldGenerationOutput) Write(data []byte) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	if output.log != nil {
		// A failing log write must not stall or end the generation.
		_, _ = output.log.Write(data)
	}
	for _, value := range data {
		if value == '\n' || value == '\r' {
			output.flushLineLocked()
			continue
		}
		if len(output.partial) < worldGenerationOutputLineLimit {
			output.partial = append(output.partial, value)
		}
	}
	return len(data), nil
}

func (output *worldGenerationOutput) flushLineLocked() {
	line := strings.TrimSpace(strings.ToValidUTF8(string(output.partial), ""))
	output.partial = output.partial[:0]
	if line == "" {
		return
	}
	output.last = line
	if containsAnyKeyword(line, roomReadyKeywords) {
		output.ready = true
	}
}

func (output *worldGenerationOutput) state() (string, bool) {
	output.mu.Lock()
	defer output.mu.Unlock()
	return output.last, output.ready
}

// detach stops forwarding to the log file before it is closed.
func (output *worldGenerationOutput) detach() {
	output.mu.Lock()
	defer output.mu.Unlock()
	if len(output.partial) > 0 {
		output.flushLineLocked()
	}
	output.log = nil
}

// worldFileWatch tracks whether the generated world file has stopped
// changing between polls.
type worldFileWatch struct {
	size    int64
	modTime time.Time
	seen    int
	since   time.Time
}

func (watch *worldFileWatch) observe(path string, now time.Time) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		*watch = worldFileWatch{}
		return
	}
	if watch.seen > 0 && info.Size() == watch.size && info.ModTime().Equal(watch.modTime) {
		watch.seen++
		return
	}
	*watch = worldFileWatch{size: info.Size(), modTime: info.ModTime(), seen: 1, since: now}
}

// complete requires the file to be unchanged across two polls, and either
// the server to report that it is up (it saved and reloaded the world) or
// the file to stay unchanged for the quiet period when no known line was
// printed (for example with an unexpected output language).
func (watch *worldFileWatch) complete(serverReady bool, now time.Time, quietPeriod time.Duration) bool {
	if watch.seen < 2 {
		return false
	}
	return serverReady || now.Sub(watch.since) >= quietPeriod
}

type worldGenerationJob struct {
	registry *worldGenerationRegistry
	key      string
	// task is guarded by registry.mu.
	task       worldGenerationTask
	request    worldGenerationRequest
	port       int
	stagingDir string
	configPath string
	worldPath  string
	targetPath string
	logPath    string
	logFile    *os.File
	output     *worldGenerationOutput
	process    worldGenerationProcess

	timeout      time.Duration
	pollInterval time.Duration
	quietPeriod  time.Duration
	exitWait     time.Duration
}

type worldGenerationRegistry struct {
	mu         sync.Mutex
	jobs       map[string]*worldGenerationJob
	active     map[string]*worldGenerationJob
	sweepStale sync.Once
}

func newWorldGenerationRegistry() *worldGenerationRegistry {
	return &worldGenerationRegistry{
		jobs:   make(map[string]*worldGenerationJob),
		active: make(map[string]*worldGenerationJob),
	}
}

func worldGenerationStagingRoot() string {
	return filepath.Join(config.DataDir, "worldgen")
}

func worldGenerationKey(filename string) string {
	return strings.ToLower(filename)
}

// reserve claims the filename for one generation at a time and enforces the
// concurrency limit.
func (registry *worldGenerationRegistry) reserve(job *worldGenerationJob, limit int) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.pruneLocked(time.Now())
	if _, exists := registry.active[job.key]; exists {
		return newWorldGenerationRequestError(http.StatusConflict, worldGenerationInProgressCode,
			fmt.Sprintf("世界 %s 正在生成中，请等待生成完成", job.task.Filename))
	}
	if limit > 0 && len(registry.active) >= limit {
		return newWorldGenerationRequestError(http.StatusTooManyRequests, worldGenerationBusyCode,
			fmt.Sprintf("已有 %d 个世界正在生成，请等待完成后再试", len(registry.active)))
	}
	registry.active[job.key] = job
	registry.jobs[job.task.ID] = job
	return nil
}

// generating reports whether a shared world with this file name is being
// generated; it is published into the shared directory when it is ready.
func (registry *worldGenerationRegistry) generating(filename string) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	_, exists := registry.active[worldGenerationKey(filename)]
	return exists
}

// discard forgets a job whose process was never started.
func (registry *worldGenerationRegistry) discard(job *worldGenerationJob) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.active[job.key] == job {
		delete(registry.active, job.key)
	}
	delete(registry.jobs, job.task.ID)
}

// assignPort picks a free port that no room is configured to use and that no
// other running generation has been given.
func (registry *worldGenerationRegistry) assignPort(job *worldGenerationJob, roomPorts map[int]bool) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	reserved := make(map[int]bool, len(roomPorts)+len(registry.active))
	for port := range roomPorts {
		reserved[port] = true
	}
	for _, other := range registry.active {
		if other != job && other.port > 0 {
			reserved[other.port] = true
		}
	}
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		port, err := probeWorldGenerationPort()
		if err != nil {
			lastErr = err
			continue
		}
		if port > 0 && port <= 65535 && !reserved[port] {
			job.port = port
			return nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的空闲端口")
	}
	return fmt.Errorf("分配世界生成端口失败: %v", lastErr)
}

func (registry *worldGenerationRegistry) snapshot(id string) (worldGenerationTask, bool) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.pruneLocked(time.Now())
	job, exists := registry.jobs[id]
	if !exists {
		return worldGenerationTask{}, false
	}
	return job.snapshotLocked(), true
}

func (job *worldGenerationJob) snapshotLocked() worldGenerationTask {
	task := job.task
	if task.Status == worldGenerationStatusGenerating {
		task.Progress, _ = job.output.state()
	}
	if task.FinishedAt != nil {
		finishedAt := *task.FinishedAt
		task.FinishedAt = &finishedAt
	}
	return task
}

func (registry *worldGenerationRegistry) pruneLocked(now time.Time) {
	finished := 0
	for id, job := range registry.jobs {
		if job.task.FinishedAt == nil {
			continue
		}
		if now.Sub(*job.task.FinishedAt) > worldGenerationRetention {
			delete(registry.jobs, id)
			continue
		}
		finished++
	}
	for finished > worldGenerationRetainedTasks {
		var oldestID string
		var oldest time.Time
		for id, job := range registry.jobs {
			if job.task.FinishedAt != nil && (oldestID == "" || job.task.FinishedAt.Before(oldest)) {
				oldestID, oldest = id, *job.task.FinishedAt
			}
		}
		delete(registry.jobs, oldestID)
		finished--
	}
}

// sweepStaleStaging removes staging directories left behind by a previous
// panel process. It runs once, before this registry reserves its first task.
func (registry *worldGenerationRegistry) sweepStaleStaging() {
	registry.sweepStale.Do(func() {
		root := worldGenerationStagingRoot()
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if err := os.RemoveAll(filepath.Join(root, entry.Name())); err != nil {
				log.Printf("[WARN] 清理遗留的世界生成临时目录失败: %v", err)
			}
		}
	})
}

func (registry *worldGenerationRegistry) finish(job *worldGenerationJob, failure error) {
	job.output.detach()
	if job.logFile != nil {
		_ = job.logFile.Close()
	}
	// The staging directory holds the temporary config and any partial world.
	if err := os.RemoveAll(job.stagingDir); err != nil {
		log.Printf("[WARN] 删除世界生成临时目录失败: %v", err)
	}
	registry.mu.Lock()
	now := time.Now()
	job.task.FinishedAt = &now
	job.task.Progress, _ = job.output.state()
	if failure != nil {
		job.task.Status = worldGenerationStatusFailed
		job.task.Error = failure.Error()
	} else {
		job.task.Status = worldGenerationStatusReady
	}
	if registry.active[job.key] == job {
		delete(registry.active, job.key)
	}
	registry.mu.Unlock()
	if failure != nil {
		log.Printf("[ERROR] 共享世界生成失败: %s: %v", job.task.Filename, failure)
	} else {
		log.Printf("[INFO] 共享世界生成完成: %s", job.targetPath)
	}
}

func newWorldGenerationTaskID() (string, error) {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return "wg-" + hex.EncodeToString(buffer), nil
}

func newWorldGenerationPassword() (string, error) {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

// sharedWorldRoomConflict returns the room directory that already holds a
// world with this file name. The room-creation world list prefers room
// worlds over shared ones with the same name, so such a shared world could
// never be selected.
func sharedWorldRoomConflict(filename string) string {
	roomsDir := filepath.Join(config.DataDir, "rooms")
	entries, err := os.ReadDir(roomsDir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		for _, worldDir := range roomWorldDirectories(filepath.Join(roomsDir, entry.Name()), "vanilla") {
			if taken, _ := worldFileNameTaken(worldDir, filename); taken {
				return entry.Name()
			}
		}
	}
	return ""
}

// sharedWorldRoomNameClaim returns the room that will create its own world
// with this file name on first start. Its world file does not exist yet, so
// sharedWorldRoomConflict cannot see it, but once the room generates the
// world it hides the shared one (the same reason a new room may not take the
// name, see findRoomWorldNameConflict). A legacy room (no world source) that
// has never started would even adopt the shared world in place of a new one.
// Rooms created to use an existing world are waiting for such a world and do
// not count; tModLoader rooms keep their worlds outside the .wld list.
func sharedWorldRoomNameClaim(filename string, rooms []models.Room) string {
	for _, room := range rooms {
		if room.WorldSource == roomWorldSourceExisting || roomWorldExtension(room.ServerType) != ".wld" {
			continue
		}
		if strings.EqualFold(normalizeRoomWorldFile(room.ServerType, room.WorldFile), filename) {
			return room.Name
		}
	}
	return ""
}

// worldGenerationRoomRecords reads the room list once for the name and port
// checks of a new generation.
func worldGenerationRoomRecords() ([]models.Room, error) {
	if roomStorage == nil {
		return nil, nil
	}
	return roomStorage.GetAll()
}

func worldGenerationRoomPorts(rooms []models.Room) map[int]bool {
	ports := make(map[int]bool)
	for _, room := range rooms {
		if room.Port > 0 {
			ports[room.Port] = true
		}
	}
	return ports
}

// buildWorldGenerationConfig renders the temporary server config. Vanilla
// and TShock both read it through Terraria's LoadDedConfig, which applies
// the keys in order, so world= comes first (see buildTModLoaderServerConfig).
func buildWorldGenerationConfig(job *worldGenerationJob, password string) (string, error) {
	writer := &serverConfigWriter{}
	writer.comment(" Temporary world generation config generated by TR Panel; deleted when generation ends.")
	writer.set("world", "世界文件路径", job.worldPath)
	writer.set("worldpath", "世界目录", job.stagingDir+"/")
	writer.set("autocreate", "世界大小", strconv.Itoa(job.request.Size))
	writer.set("worldname", "世界名称", job.request.Name)
	if job.request.Seed != "" {
		writer.set("seed", "世界种子", job.request.Seed)
	}
	writer.set("port", "端口", strconv.Itoa(job.port))
	writer.set("maxplayers", "最大玩家数", "1")
	// The server listens briefly after the world is written; a random
	// password keeps anyone from joining during that window.
	writer.set("password", "服务器密码", password)
	writer.set("upnp", "UPnP", "0")
	writer.set("language", "语言", "zh-Hans")
	return writer.content()
}

func buildWorldGenerationLaunch(job *worldGenerationJob) (worldGenerationLaunch, error) {
	switch job.request.ServerType {
	case "vanilla":
		vanillaDir := filepath.Join(config.ServersDir, "vanilla")
		serverBin, err := findVanillaServerBinary(vanillaDir)
		if err != nil {
			log.Printf("[ERROR] Vanilla服务器文件不存在: %v", err)
			return worldGenerationLaunch{}, newWorldGenerationRequestError(http.StatusInternalServerError, "",
				"Vanilla服务器未安装。请先在【游戏安装】页面安装Vanilla服务器")
		}
		if err := os.Chmod(serverBin, 0755); err != nil {
			log.Printf("[WARN] 无法设置执行权限: %v", err)
		}
		return worldGenerationLaunch{
			Command: serverBin,
			Args:    []string{"-config", job.configPath},
			Dir:     filepath.Dir(serverBin),
		}, nil
	case "tshock":
		tshockDir := filepath.Join(config.ServersDir, "tshock")
		installation := inspectTShockInstallation(tshockDir)
		if !installation.Installed {
			status, message := tshockUnavailableResponse(installation)
			return worldGenerationLaunch{}, newWorldGenerationRequestError(status, "", message)
		}
		command, args := tshockWorldGenerationCommand(tshockDir)
		executable := command
		if len(args) > 0 {
			executable = args[0]
		}
		if _, err := os.Stat(executable); err != nil {
			return worldGenerationLaunch{}, newWorldGenerationRequestError(http.StatusInternalServerError, "",
				"TShock服务器未安装。请先在【游戏安装】页面安装TShock服务器")
		}
		// TShock writes its config, database and logs under -configpath and
		// -logpath; keep them in the staging directory so the shared
		// installation is not modified and everything is removed afterwards.
		tshockDataDir := filepath.Join(job.stagingDir, "tshock")
		tshockLogDir := filepath.Join(tshockDataDir, "logs")
		if err := os.MkdirAll(tshockLogDir, 0700); err != nil {
			return worldGenerationLaunch{}, fmt.Errorf("创建世界生成临时目录失败: %v", err)
		}
		args = append(args,
			"-config", job.configPath,
			"-configpath", tshockDataDir,
			"-logpath", tshockLogDir,
			"-worldpath", job.stagingDir,
			"-port", strconv.Itoa(job.port),
		)
		return worldGenerationLaunch{Command: command, Args: args, Dir: tshockDir}, nil
	default:
		return worldGenerationLaunch{}, newWorldGenerationRequestError(http.StatusBadRequest, "", "不支持的服务器类型")
	}
}

// tshockWorldGenerationCommand mirrors the executable selection used when a
// TShock room starts.
func tshockWorldGenerationCommand(tshockDir string) (string, []string) {
	nativeExecutable := filepath.Join(tshockDir, "TShock.Server")
	if _, err := os.Stat(nativeExecutable); err == nil {
		return nativeExecutable, nil
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(tshockDir, "TShock.Server.exe"), nil
	}
	return "dotnet", []string{filepath.Join(tshockDir, "TShock.Server.dll")}
}

func startWorldGeneration(request worldGenerationRequest) (*worldGenerationJob, error) {
	registry := worldGenerations
	registry.sweepStaleStaging()

	id, err := newWorldGenerationTaskID()
	if err != nil {
		return nil, fmt.Errorf("创建世界生成任务失败: %v", err)
	}
	stagingDir := filepath.Join(worldGenerationStagingRoot(), id)
	job := &worldGenerationJob{
		registry: registry,
		key:      worldGenerationKey(request.Filename),
		task: worldGenerationTask{
			ID:         id,
			Name:       request.Name,
			Filename:   request.Filename,
			ServerType: request.ServerType,
			Size:       request.Size,
			Status:     worldGenerationStatusGenerating,
			StartedAt:  time.Now(),
		},
		request:      request,
		stagingDir:   stagingDir,
		configPath:   filepath.Join(stagingDir, "serverconfig.txt"),
		worldPath:    filepath.Join(stagingDir, request.Filename),
		targetPath:   filepath.Join(getManagedWorldsDir(), request.Filename),
		logPath:      filepath.Join(config.LogsDir, fmt.Sprintf("world-create-%s.log", request.Filename)),
		output:       &worldGenerationOutput{},
		timeout:      worldGenerationTimeout,
		pollInterval: worldGenerationPollInterval,
		quietPeriod:  worldGenerationQuietPeriod,
		exitWait:     worldGenerationExitWait,
	}
	if err := registry.reserve(job, worldGenerationMaxConcurrent); err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if started {
			return
		}
		if job.logFile != nil {
			_ = job.logFile.Close()
		}
		_ = os.RemoveAll(stagingDir)
		registry.discard(job)
	}()

	// The checks run after the reservation so two concurrent requests for the
	// same name cannot both pass them.
	if taken, err := worldFileNameTaken(getManagedWorldsDir(), request.Filename); err != nil {
		return nil, fmt.Errorf("检查世界文件失败: %v", err)
	} else if taken {
		return nil, newWorldGenerationRequestError(http.StatusConflict, worldAlreadyExistsCode, "世界文件已存在")
	}
	if roomName := sharedWorldRoomConflict(request.Filename); roomName != "" {
		return nil, newWorldGenerationRequestError(http.StatusConflict, worldAlreadyExistsCode,
			fmt.Sprintf("房间 %s 中已有同名世界文件 %s，请换一个文件名", roomName, request.Filename))
	}
	rooms, err := worldGenerationRoomRecords()
	if err != nil {
		log.Printf("[WARN] 读取房间列表失败，世界生成仅检查已存在的世界文件，端口仅避开其他生成任务: %v", err)
	}
	if roomName := sharedWorldRoomNameClaim(request.Filename, rooms); roomName != "" {
		return nil, newWorldGenerationRequestError(http.StatusConflict, worldAlreadyExistsCode,
			fmt.Sprintf("房间「%s」已使用世界名 %s（首次启动时会生成自己的世界），请换一个文件名", roomName, request.Filename))
	}
	if err := registry.assignPort(job, worldGenerationRoomPorts(rooms)); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(stagingDir, 0700); err != nil {
		return nil, fmt.Errorf("创建世界生成临时目录失败: %v", err)
	}
	launch, err := buildWorldGenerationLaunch(job)
	if err != nil {
		return nil, err
	}
	password, err := newWorldGenerationPassword()
	if err != nil {
		return nil, fmt.Errorf("创建世界生成配置失败: %v", err)
	}
	configContent, err := buildWorldGenerationConfig(job, password)
	if err != nil {
		return nil, newWorldGenerationRequestError(http.StatusBadRequest, "", "参数错误: "+err.Error())
	}
	if err := os.WriteFile(job.configPath, []byte(configContent), 0600); err != nil {
		return nil, fmt.Errorf("创建世界生成配置失败: %v", err)
	}
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		return nil, fmt.Errorf("创建日志文件失败: %v", err)
	}
	logFile, err := os.Create(job.logPath)
	if err != nil {
		return nil, fmt.Errorf("创建日志文件失败: %v", err)
	}
	job.logFile = logFile
	job.output.log = logFile
	launch.Output = job.output

	log.Printf("[INFO] 启动共享世界生成任务 %s: %s %v (端口 %d)", id, launch.Command, launch.Args, job.port)
	process, err := startWorldGenerationProcess(launch)
	if err != nil {
		log.Printf("[ERROR] 启动世界生成进程失败: %v", err)
		return nil, fmt.Errorf("启动世界生成进程失败: %v", err)
	}
	job.process = process
	started = true
	go job.supervise()
	return job, nil
}

func (job *worldGenerationJob) supervise() {
	exited := make(chan error, 1)
	go func() { exited <- job.process.Wait() }()
	deadline := time.NewTimer(job.timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(job.pollInterval)
	defer ticker.Stop()
	var watch worldFileWatch
	for {
		select {
		case waitErr := <-exited:
			if job.worldCompleteAfterExit(waitErr) {
				job.registry.finish(job, job.publish())
			} else {
				job.registry.finish(job, job.exitFailure(waitErr))
			}
			return
		case <-deadline.C:
			if err := job.stop(exited); err != nil {
				log.Printf("[ERROR] 世界生成超时后结束进程失败: %v", err)
			}
			job.registry.finish(job, fmt.Errorf("世界生成超时（超过 %s 仍未完成），已结束生成进程。详细日志：%s",
				formatWorldGenerationDuration(job.timeout), filepath.Base(job.logPath)))
			return
		case now := <-ticker.C:
			watch.observe(job.worldPath, now)
			_, serverReady := job.output.state()
			if !watch.complete(serverReady, now, job.quietPeriod) {
				continue
			}
			if err := job.stop(exited); err != nil {
				job.registry.finish(job, err)
				return
			}
			job.registry.finish(job, job.publish())
			return
		}
	}
}

// stop ends the process and waits for it to exit before the world is moved.
func (job *worldGenerationJob) stop(exited <-chan error) error {
	if err := job.process.Kill(); err != nil {
		log.Printf("[WARN] 结束世界生成进程失败: %v", err)
	}
	select {
	case <-exited:
		return nil
	case <-time.After(job.exitWait):
		return fmt.Errorf("无法确认世界生成进程已结束（等待 %s），已放弃本次生成", formatWorldGenerationDuration(job.exitWait))
	}
}

// worldCompleteAfterExit accepts a world left by an exited process only when
// the exit was clean or the server had already reported that it was up.
func (job *worldGenerationJob) worldCompleteAfterExit(waitErr error) bool {
	info, err := os.Stat(job.worldPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	_, serverReady := job.output.state()
	return waitErr == nil || serverReady
}

func (job *worldGenerationJob) exitFailure(waitErr error) error {
	detail := "进程已退出"
	if waitErr != nil {
		detail = waitErr.Error()
	}
	message := fmt.Sprintf("世界生成进程在世界写入完成前退出（%s）", detail)
	if last, _ := job.output.state(); last != "" {
		message += "，最后输出：" + last
	}
	return fmt.Errorf("%s。详细日志：%s", message, filepath.Base(job.logPath))
}

// publish moves the finished world into the shared directory without
// replacing a file that appeared there in the meantime (for example an
// import with the same name). A room that gained a world with this name while
// the generation ran (a room started in that window creates its own world)
// would hide the shared world in the world list and be copied in its place,
// so the generated world is not published then either.
func (job *worldGenerationJob) publish() error {
	if taken, err := worldFileNameTaken(filepath.Dir(job.targetPath), filepath.Base(job.targetPath)); err != nil {
		return fmt.Errorf("检查世界文件失败: %v", err)
	} else if taken {
		return fmt.Errorf("共享世界目录中已出现同名文件 %s，本次生成结果已丢弃", job.task.Filename)
	}
	if roomName := sharedWorldRoomConflict(job.task.Filename); roomName != "" {
		return fmt.Errorf("生成期间房间 %s 中出现了同名世界文件 %s，共享世界会被它遮住而无法选择，本次生成结果已丢弃；请换一个文件名重新生成",
			roomName, job.task.Filename)
	}
	if err := os.MkdirAll(filepath.Dir(job.targetPath), 0755); err != nil {
		return fmt.Errorf("创建共享世界目录失败: %v", err)
	}
	if err := os.Rename(job.worldPath, job.targetPath); err != nil {
		return fmt.Errorf("保存世界文件失败: %v", err)
	}
	return nil
}

func formatWorldGenerationDuration(duration time.Duration) string {
	if duration >= time.Minute && duration%time.Minute == 0 {
		return fmt.Sprintf("%d 分钟", int(duration/time.Minute))
	}
	return duration.String()
}

func GetWorldGenerationTask(c *gin.Context) {
	task, exists := worldGenerations.snapshot(c.Param("id"))
	if !exists {
		respondWorldGenerationError(c, newWorldGenerationRequestError(http.StatusNotFound, worldGenerationTaskNotFoundCode,
			"世界生成任务不存在或已过期（面板重启后任务记录会清空），请刷新世界列表查看结果"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": task})
}
