package api

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"terraria-panel/utils"
)

// adminTokenWatch is generation-bound. A room ID can be reused while an old
// log reader is still draining, so cancellation alone is not sufficient: the
// database write must re-check the exact process identity as well.
type adminTokenWatch struct {
	roomID   int
	identity utils.ProcessIdentity
	cancel   chan struct{}
	done     chan struct{}
	once     sync.Once
}

// A watcher normally exits immediately after cancellation.  The bound is
// deliberately finite because the persistence callback is backed by an
// arbitrary storage implementation and cannot always be interrupted.  Room
// lifecycle callers wait before acquiring their writer lock, so a cooperative
// watcher is fully quiesced without inverting the coordinator lock order.
const adminTokenWatcherQuiesceTimeout = time.Second

var adminTokenWatches = struct {
	sync.Mutex
	byRoom map[int]*adminTokenWatch
}{
	byRoom: make(map[int]*adminTokenWatch),
}

var adminTokenPattern = regexp.MustCompile(`(?i)/(?:setup|auth)\s+\d+`)

func (watch *adminTokenWatch) stop() {
	if watch == nil {
		return
	}
	watch.once.Do(func() { close(watch.cancel) })
}

func detachAdminTokenWatcher(roomID int) *adminTokenWatch {
	if roomID <= 0 {
		return nil
	}
	adminTokenWatches.Lock()
	watch := adminTokenWatches.byRoom[roomID]
	if watch != nil {
		delete(adminTokenWatches.byRoom, roomID)
	}
	adminTokenWatches.Unlock()
	return watch
}

// cancelAdminTokenWatcher is the compatibility/non-blocking cancellation
// primitive.  Callers that are about to mutate a room should use
// cancelAdminTokenWatcherAndWait so a normally cooperative watcher has left
// the map and released any mutation lock before the lifecycle writer starts.
func cancelAdminTokenWatcher(roomID int) {
	if watch := detachAdminTokenWatcher(roomID); watch != nil {
		watch.stop()
	}
}

func waitAdminTokenWatchDone(watch *adminTokenWatch, timeout time.Duration) bool {
	if watch == nil {
		return true
	}
	if timeout <= 0 {
		select {
		case <-watch.done:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-watch.done:
		return true
	case <-timer.C:
		return false
	}
}

// cancelAdminTokenWatcherAndWait provides bounded quiescence for lifecycle
// transitions.  It detaches the watch before waiting, so a concurrently
// installed replacement cannot be removed by the old goroutine's cleanup.
// A false result is intentionally non-fatal: an uncooperative storage call
// must not make STOP/RESTART/DELETE hang forever.  Generation checks in the
// persistence path still prevent a late old watcher from writing a new room
// generation.
func cancelAdminTokenWatcherAndWait(roomID int, timeout time.Duration) bool {
	watch := detachAdminTokenWatcher(roomID)
	if watch == nil {
		return true
	}
	watch.stop()
	quiesced := waitAdminTokenWatchDone(watch, timeout)
	if !quiesced {
		log.Printf("[WARN] 房间 %d 管理员令牌 watcher 未在 %s 内退出，继续生命周期操作并依赖 generation 校验", roomID, timeout)
	}
	return quiesced
}

func startAdminTokenWatcher(roomID int, logFilePath string, identity utils.ProcessIdentity) {
	startAdminTokenWatcherAtOffset(roomID, logFilePath, identity, 0)
}

func startAdminTokenWatcherAtOffset(roomID int, logFilePath string, identity utils.ProcessIdentity, startOffset int64) {
	if roomID <= 0 || identity.PID <= 0 || identity.Generation == 0 {
		log.Printf("[WARN] 房间 %d 无有效运行身份，跳过管理员令牌监听", roomID)
		return
	}
	watch := &adminTokenWatch{
		roomID:   roomID,
		identity: identity,
		cancel:   make(chan struct{}),
		done:     make(chan struct{}),
	}
	adminTokenWatches.Lock()
	previous := adminTokenWatches.byRoom[roomID]
	adminTokenWatches.byRoom[roomID] = watch
	adminTokenWatches.Unlock()
	if previous != nil {
		previous.stop()
		// Replacement is allowed to proceed after a bounded wait.  The old
		// generation remains unable to persist because saveAdminTokenForGeneration
		// re-checks the registry identity under the room mutation lock.
		_ = waitAdminTokenWatchDone(previous, adminTokenWatcherQuiesceTimeout)
	}

	go func() {
		defer close(watch.done)
		captureAdminTokenForGeneration(roomID, logFilePath, identity, startOffset, os.Open, 500*time.Millisecond, watch.cancel)
		adminTokenWatches.Lock()
		if adminTokenWatches.byRoom[roomID] == watch {
			delete(adminTokenWatches.byRoom, roomID)
		}
		adminTokenWatches.Unlock()
	}()
}

// These hooks keep the generation contracts deterministic without changing
// the production path. They are intentionally package-local so tests can
// model a process replacement or a transient database write failure while the
// watcher remains fully asynchronous.
var adminTokenWatcherCurrentFunc = adminTokenWatcherCurrent
var saveAdminTokenForGenerationFunc = saveAdminTokenForGeneration

func adminTokenWatcherCurrent(roomID int, expected utils.ProcessIdentity) bool {
	process, exists := utils.GetProcess(roomID)
	return exists && process != nil && process.IsCurrent() && process.IsRunning() && process.Identity() == expected
}

func adminTokenWatcherCanceled(cancel <-chan struct{}) bool {
	if cancel == nil {
		return false
	}
	select {
	case <-cancel:
		return true
	default:
		return false
	}
}

func waitAdminTokenWatcher(cancel <-chan struct{}, delay time.Duration) bool {
	if delay <= 0 {
		return adminTokenWatcherCanceled(cancel)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	if cancel == nil {
		<-timer.C
		return false
	}
	select {
	case <-cancel:
		return true
	case <-timer.C:
		return false
	}
}

// captureAdminTokenForGeneration reads from the supplied log offset rather
// than EOF. START creates/truncates the file before launching the child, so an
// early /setup or /auth line can be captured even when the watcher starts
// after the first 500ms status probe. The open function is injectable for
// deterministic lifecycle contracts.
func captureAdminTokenForGeneration(
	roomID int,
	logFilePath string,
	expected utils.ProcessIdentity,
	startOffset int64,
	openLog func(string) (*os.File, error),
	retryDelay time.Duration,
	cancel <-chan struct{},
) {
	if openLog == nil {
		openLog = os.Open
	}
	log.Printf("[INFO] 开始监听房间 %d 的管理员令牌 (PID=%d generation=%d)", roomID, expected.PID, expected.Generation)
	var file *os.File
	var err error
	for i := 0; i < 10; i++ {
		if adminTokenWatcherCanceled(cancel) {
			return
		}
		file, err = openLog(logFilePath)
		if err == nil {
			break
		}
		if waitAdminTokenWatcher(cancel, retryDelay) {
			return
		}
	}
	if err != nil {
		if !adminTokenWatcherCanceled(cancel) {
			log.Printf("[ERROR] 无法打开日志文件 %s: %v", logFilePath, err)
		}
		return
	}
	defer file.Close()
	if startOffset < 0 {
		startOffset = 0
	}
	if _, err := file.Seek(startOffset, io.SeekStart); err != nil {
		log.Printf("[ERROR] 定位房间 %d 管理员令牌日志起点失败: %v", roomID, err)
		return
	}

	reader := bufio.NewReader(file)
	deadline := time.Now().Add(10 * time.Minute)
	var pendingToken string
	for time.Now().Before(deadline) {
		if adminTokenWatcherCanceled(cancel) || !adminTokenWatcherCurrentFunc(roomID, expected) {
			return
		}

		if pendingToken != "" {
			if saveErr := saveAdminTokenForGenerationFunc(roomID, expected, pendingToken, cancel); saveErr == nil {
				return
			} else if errors.Is(saveErr, errAdminTokenWatcherStale) {
				return
			} else if !adminTokenWatcherCanceled(cancel) {
				log.Printf("[WARN] 房间 %d 管理员令牌保存待重试: %v", roomID, saveErr)
			}
			if waitAdminTokenWatcher(cancel, 200*time.Millisecond) {
				return
			}
			continue
		}

		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			if token := extractAdminTokenFromLine(line); token != "" {
				pendingToken = token
				continue
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if waitAdminTokenWatcher(cancel, 100*time.Millisecond) {
					return
				}
				continue
			}
			if !adminTokenWatcherCanceled(cancel) {
				log.Printf("[ERROR] 读取房间 %d 管理员令牌日志失败: %v", roomID, readErr)
			}
			return
		}
	}
	if !adminTokenWatcherCanceled(cancel) {
		log.Printf("[INFO] 房间 %d 管理员令牌监听超时，停止监听", roomID)
	}
}

func extractAdminTokenFromLine(line string) string {
	match := adminTokenPattern.FindString(line)
	return strings.TrimSpace(match)
}

var errAdminTokenWatcherStale = errors.New("管理员令牌 watcher generation 已失效")

func saveAdminTokenForGeneration(roomID int, expected utils.ProcessIdentity, token string, cancel <-chan struct{}) error {
	if adminTokenWatcherCanceled(cancel) || !adminTokenWatcherCurrentFunc(roomID, expected) {
		return errAdminTokenWatcherStale
	}
	unlock, lockErr := acquireRoomMutation(roomID)
	if lockErr != nil {
		return fmt.Errorf("获取房间 mutation lock 失败: %w", lockErr)
	}
	defer unlock()
	if adminTokenWatcherCanceled(cancel) || !adminTokenWatcherCurrentFunc(roomID, expected) {
		return errAdminTokenWatcherStale
	}
	if roomStorage == nil {
		return fmt.Errorf("房间存储不可用")
	}
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		return fmt.Errorf("读取房间失败: %w", err)
	}
	if room == nil || room.ServerType != "tshock" || room.PID != expected.PID ||
		expected.Generation == 0 || room.ProcessGeneration != expected.Generation ||
		(room.Status != "running" && room.Status != "preparing") {
		return errAdminTokenWatcherStale
	}
	if err := roomStorage.UpdateAdminToken(roomID, token); err != nil {
		return fmt.Errorf("保存管理员令牌失败: %w", err)
	}
	log.Printf("[SUCCESS] 房间 %d 管理员令牌已保存到数据库 (generation=%d)", roomID, expected.Generation)
	return nil
}
