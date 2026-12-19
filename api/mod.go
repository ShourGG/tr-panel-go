package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"terraria-panel/config"
	"terraria-panel/models"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	TMODLOADER_APPID = "1281930"
)

var (
	downloadingMods     = make(map[string]bool)
	modDownloadProgress = make(map[string]*models.DownloadProgress)
	downloadingMutex    sync.RWMutex
	modFileRename       = os.Rename
	modFileCopy         = io.Copy
	modFileBackupRemove = os.Remove
	// Keep the SteamCMD process injectable so failure and timeout paths can be
	// exercised without downloading a real Workshop item in a contract test.
	modSteamCMDCommandContext = exec.CommandContext
	modSteamCMDTimeout        = 30 * time.Minute
	modSteamCMDRetryAttempts  = 3
	modSteamCMDRetryDelay     = func(attempt int) time.Duration {
		return time.Duration(attempt) * 2 * time.Second
	}
	// Keep the production retention window at 15 seconds while allowing the
	// disposable failure harness to verify cleanup without sleeping that long.
	modProgressCleanupDelay = 15 * time.Second
)

var errModSteamCMDTimeout = errors.New("SteamCMD 下载超时")

var workshopIDRegexp = regexp.MustCompile(`^\d{6,20}$`)

func isValidWorkshopID(workshopID string) bool {
	return workshopIDRegexp.MatchString(strings.TrimSpace(workshopID))
}

// Steam Workshop API 缓存
type workshopCacheEntry struct {
	data     []byte
	cachedAt time.Time
}

type workshopDiskCacheEntry struct {
	CachedAt time.Time       `json:"cachedAt"`
	Data     json.RawMessage `json:"data"`
}

var (
	workshopCache    = make(map[string]*workshopCacheEntry)
	workshopCacheMu  sync.RWMutex
	workshopCacheTTL = 30 * time.Minute
	workshopStaleTTL = 7 * 24 * time.Hour
)

// steamWorkshopTransportTimeouts bounds each phase of a Steam Web API request.
type steamWorkshopTransportTimeouts struct {
	dial           time.Duration
	tlsHandshake   time.Duration
	responseHeader time.Duration
	// HTTP/2 health check: after http2ReadIdle without any frame from Steam the
	// connection is pinged, and closed if the ping is not answered within http2Ping.
	http2ReadIdle time.Duration
	http2Ping     time.Duration
}

// The response header timeout is shorter than steamWorkshopRequestTTL so a
// stalled attempt ends inside the transport, which releases its HTTP/2 stream
// before Do returns, and leaves room for a retry within steamWorkshopSearchTTL.
var steamWorkshopDefaultTransportTimeouts = steamWorkshopTransportTimeouts{
	dial:           10 * time.Second,
	tlsHandshake:   10 * time.Second,
	responseHeader: 10 * time.Second,
	http2ReadIdle:  10 * time.Second,
	http2Ping:      5 * time.Second,
}

// newSteamWorkshopHTTPTransport returns the transport shared by all Steam Web
// API requests. The default transport has no response header timeout and no
// HTTP/2 health check: on a route that silently drops packets a dead HTTP/2
// connection stayed in the pool, and every later search was multiplexed onto
// it until the panel restarted.
func newSteamWorkshopHTTPTransport(timeouts steamWorkshopTransportTimeouts) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: timeouts.dial, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = timeouts.tlsHandshake
	transport.ResponseHeaderTimeout = timeouts.responseHeader
	transport.HTTP2 = &http.HTTP2Config{
		SendPingTimeout: timeouts.http2ReadIdle,
		PingTimeout:     timeouts.http2Ping,
	}
	return transport
}

var (
	steamWorkshopHTTPClient = &http.Client{Transport: newSteamWorkshopHTTPTransport(steamWorkshopDefaultTransportTimeouts)}
	steamWorkshopRequestTTL = 15 * time.Second
	// Leave time to return stale data or a classified failure before the UI's 30-second timeout.
	steamWorkshopSearchTTL  = 25 * time.Second
	steamWorkshopRetryDelay = func(attempt int) time.Duration {
		return time.Duration(attempt) * 500 * time.Millisecond
	}
)

// Stable machine-readable codes for Steam Web API key problems. The frontend
// keys its persistent setup notice on these values, so do not rename them.
const (
	workshopErrorCodeAPIKeyMissing = "STEAM_API_KEY_MISSING"
	workshopErrorCodeAPIKeyInvalid = "STEAM_API_KEY_INVALID"
)

// Other stable codes of the Workshop search endpoint.
const (
	// Steam refused the request itself (an HTTP 4xx other than 401, 403 and 429).
	workshopErrorCodeRequestRejected = "STEAM_WORKSHOP_REQUEST_REJECTED"
	// page or pageSize is not a whole number within the limits below (HTTP 400).
	workshopErrorCodeInvalidPagination = "WORKSHOP_SEARCH_INVALID_PAGINATION"
)

// Search paging limits. Totals are capped at workshopSearchMaxResults, so no
// page past them has results; the limits also keep (page-1)*pageSize small.
const (
	workshopSearchDefaultPageSize = 20
	workshopSearchMaxPageSize     = 100
	workshopSearchMaxResults      = 10000
	workshopSearchMaxPage         = workshopSearchMaxResults
)

// A keyword search pages through one candidate window: Steam's first
// workshopKeywordWindowSize text matches, fetched with a single Steam request
// and re-ranked locally by scoreWorkshopSearchCandidate. Every page of a
// keyword is cut from the same cached window, so paging never reorders,
// repeats or skips results, and a keyword's first page costs one Steam request
// within the search deadline, like a browse page. Matches past the window
// cannot be reached; a more specific keyword finds them.
const workshopKeywordWindowSize = 100

// Key errors never include the request URL or the key itself; the setup link
// lives only in the frontend notice. The panel never ships a shared key:
// Workshop search is optional and uses the player's own key, while installing
// by Workshop ID (SteamCMD anonymous download) needs no key at all.
var (
	// config.Load re-reads .env on every search but only adds variables the
	// process does not have yet (config_dotenv_reload_test.go): a first key is
	// picked up without a restart, while a variable the panel already holds,
	// even an empty one, only changes after a restart.
	errSteamAPIKeyMissing = errors.New("创意工坊在线搜索需要你自己的 Steam Web API Key（STEAM_API_KEY，可选）；不配置密钥也可以按工坊 ID 安装模组（SteamCMD 匿名下载）。如需搜索，请通过 tr.sh 菜单 [14] 或面板安装目录下的 .env 设置：首次设置的密钥一般在下一次搜索时自动生效，无需重启；如果设置后仍提示未配置，请重启面板")
	errSteamAPIKeyInvalid = errors.New("Steam 拒绝了当前的 Steam Web API Key，请确认 STEAM_API_KEY 正确且未被吊销，更新后重启面板")
	// Steam refused the request itself. Like a key error this is not an
	// outage: retrying cannot help, and cached results would only hide it.
	errSteamWorkshopRequestRejected = errors.New("Steam 拒绝了这次创意工坊查询，重试不会成功，请确认面板已更新到最新版本")
)

func steamWorkshopAPIKeyErrorCode(err error) string {
	switch {
	case errors.Is(err, errSteamAPIKeyMissing):
		return workshopErrorCodeAPIKeyMissing
	case errors.Is(err, errSteamAPIKeyInvalid):
		return workshopErrorCodeAPIKeyInvalid
	default:
		return ""
	}
}

// workshopSearchFailureCode returns the stable code of a configuration error
// (missing or rejected key, request rejected by Steam), which is always
// reported and never answered with cached results, or "" for a transient
// failure that may fall back to them.
func workshopSearchFailureCode(err error) string {
	if code := steamWorkshopAPIKeyErrorCode(err); code != "" {
		return code
	}
	if errors.Is(err, errSteamWorkshopRequestRejected) {
		return workshopErrorCodeRequestRejected
	}
	return ""
}

func workshopCacheDir() string {
	return filepath.Join(config.DataDir, "cache", "workshop")
}

// workshopSearchCacheFormat versions the cached search results. Bump it
// whenever the shape or meaning of a cached result changes: the disk cache
// survives restarts and upgrades, and an old entry would otherwise be served
// as fresh for workshopCacheTTL and as a stale fallback for workshopStaleTTL.
// v2: v1.5.5 classifies mod_type from Steam's kv tags (modside), so results
// cached by v1.5.4 carry the old, wrong mod_type.
// v3: items carry mod_side_guessed; without it a guessed side would be shown
// as a declared one.
const workshopSearchCacheFormat = "v3"

// workshopSearchCacheKey is the memory and disk cache key of one browse page
// (no keyword). It takes the parsed paging, so "01" and "1" share an entry.
func workshopSearchCacheKey(queryType, query string, page, pageSize int) string {
	return fmt.Sprintf("%s|%s|%s|%d|%d", workshopSearchCacheFormat, queryType, query, page, pageSize)
}

// workshopKeywordWindowCacheKey is the cache key of a keyword's candidate
// window, shared by all its pages and page sizes.
func workshopKeywordWindowCacheKey(queryType, query string) string {
	return fmt.Sprintf("%s|%s|%s|window%d", workshopSearchCacheFormat, queryType, query, workshopKeywordWindowSize)
}

func workshopCacheFilePath(key string) string {
	hash := sha1.Sum([]byte(key))
	return filepath.Join(workshopCacheDir(), hex.EncodeToString(hash[:])+".json")
}

func getWorkshopCache(key string) ([]byte, bool) {
	workshopCacheMu.RLock()
	entry, ok := workshopCache[key]
	workshopCacheMu.RUnlock()
	if ok && time.Since(entry.cachedAt) <= workshopCacheTTL {
		return append([]byte(nil), entry.data...), true
	}

	diskEntry, ok := getWorkshopDiskCache(key)
	if !ok {
		return nil, false
	}

	// Keep the time Steam answered, not the time the entry was read back after
	// a restart: freshness and the stale fallback's age both depend on it.
	cached := []byte(diskEntry.Data)
	workshopCacheMu.Lock()
	workshopCache[key] = &workshopCacheEntry{data: append([]byte(nil), cached...), cachedAt: diskEntry.CachedAt}
	workshopCacheMu.Unlock()
	return cached, true
}

func setWorkshopCache(key string, data []byte) {
	cachedCopy := append([]byte(nil), data...)
	cachedAt := time.Now()

	workshopCacheMu.Lock()
	workshopCache[key] = &workshopCacheEntry{data: cachedCopy, cachedAt: cachedAt}
	if len(workshopCache) > 50 {
		for k, v := range workshopCache {
			if time.Since(v.cachedAt) > workshopCacheTTL {
				delete(workshopCache, k)
			}
		}
	}
	workshopCacheMu.Unlock()

	setWorkshopDiskCache(key, cachedCopy, cachedAt)
}

func getWorkshopDiskCache(key string) (workshopDiskCacheEntry, bool) {
	entry, ok := readWorkshopDiskCacheEntry(key)
	if !ok || time.Since(entry.CachedAt) > workshopCacheTTL {
		return workshopDiskCacheEntry{}, false
	}
	return entry, true
}

func getWorkshopStaleCache(key string) ([]byte, time.Time, bool) {
	workshopCacheMu.RLock()
	entry, ok := workshopCache[key]
	workshopCacheMu.RUnlock()
	if ok && !entry.cachedAt.IsZero() && time.Since(entry.cachedAt) <= workshopStaleTTL {
		return append([]byte(nil), entry.data...), entry.cachedAt, true
	}

	diskEntry, ok := readWorkshopDiskCacheEntry(key)
	if !ok || time.Since(diskEntry.CachedAt) > workshopStaleTTL {
		return nil, time.Time{}, false
	}
	return append([]byte(nil), diskEntry.Data...), diskEntry.CachedAt, true
}

func readWorkshopDiskCacheEntry(key string) (workshopDiskCacheEntry, bool) {
	cachePath := workshopCacheFilePath(key)
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return workshopDiskCacheEntry{}, false
	}

	var entry workshopDiskCacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		_ = os.Remove(cachePath)
		return workshopDiskCacheEntry{}, false
	}
	if entry.CachedAt.IsZero() || len(entry.Data) == 0 {
		return workshopDiskCacheEntry{}, false
	}
	return entry, true
}

func setWorkshopDiskCache(key string, data []byte, cachedAt time.Time) {
	cacheDir := workshopCacheDir()
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		log.Printf("创建创意工坊缓存目录失败: %v", err)
		return
	}

	payload, err := json.Marshal(workshopDiskCacheEntry{
		CachedAt: cachedAt,
		Data:     json.RawMessage(data),
	})
	if err != nil {
		log.Printf("序列化创意工坊缓存失败: %v", err)
		return
	}

	cachePath := workshopCacheFilePath(key)
	tempPath := cachePath + ".tmp"
	if err := os.WriteFile(tempPath, payload, 0644); err != nil {
		log.Printf("写入创意工坊缓存失败: %v", err)
		return
	}
	if err := os.Rename(tempPath, cachePath); err != nil {
		_ = os.Remove(tempPath)
		log.Printf("保存创意工坊缓存失败: %v", err)
		return
	}

	cleanupWorkshopDiskCache(cacheDir)
}

func cleanupWorkshopDiskCache(cacheDir string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) <= 80 {
		return
	}

	cutoff := time.Now().Add(-workshopStaleTTL)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(cacheDir, entry.Name()))
		}
	}
}

type commandLogBuffer struct {
	mu    sync.Mutex
	lines []string
}

func (b *commandLogBuffer) Add(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.lines = append(b.lines, line)
	if len(b.lines) > 30 {
		b.lines = b.lines[len(b.lines)-30:]
	}
}

func (b *commandLogBuffer) LastRelevant() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	for i := len(b.lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(b.lines[i])
		if line == "" {
			continue
		}

		lower := strings.ToLower(line)
		if strings.Contains(lower, "error") ||
			strings.Contains(lower, "failed") ||
			strings.Contains(lower, "failure") ||
			strings.Contains(lower, "denied") ||
			strings.Contains(lower, "timeout") ||
			strings.Contains(lower, "not subscribed") ||
			strings.Contains(lower, "no subscription") ||
			strings.Contains(lower, "no connection") ||
			strings.Contains(lower, "network") ||
			strings.Contains(lower, "disk") ||
			strings.Contains(lower, "login") ||
			strings.Contains(lower, "workshop") ||
			strings.Contains(lower, "0x") {
			return line
		}
	}

	if len(b.lines) == 0 {
		return ""
	}
	return strings.TrimSpace(b.lines[len(b.lines)-1])
}

func (b *commandLogBuffer) SteamCMDFailure() string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	for i := len(b.lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(b.lines[i])
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error!") ||
			strings.Contains(lower, "download item") && strings.Contains(lower, "failed") ||
			strings.Contains(lower, "workshop") && strings.Contains(lower, "failed") ||
			strings.Contains(lower, "no subscription") ||
			strings.Contains(lower, "not subscribed") {
			return line
		}
	}
	return ""
}

func buildModDownloadError(base string, err error, buffers ...*commandLogBuffer) string {
	parts := []string{strings.TrimSpace(base)}
	if err != nil {
		parts = append(parts, strings.TrimSpace(err.Error()))
	}

	for _, buffer := range buffers {
		if buffer == nil {
			continue
		}
		if reason := strings.TrimSpace(buffer.LastRelevant()); reason != "" {
			duplicate := false
			for _, existing := range parts {
				if existing == reason {
					duplicate = true
					break
				}
			}
			if !duplicate {
				parts = append(parts, reason)
			}
			break
		}
	}

	return strings.Join(parts, " | ")
}

func isRetryableWorkshopSteamCMDFailure(err error, buffers ...*commandLogBuffer) bool {
	parts := make([]string, 0, len(buffers)+1)
	if err != nil {
		parts = append(parts, err.Error())
	}
	for _, buffer := range buffers {
		if buffer != nil {
			parts = append(parts, buffer.LastRelevant())
		}
	}
	text := strings.ToLower(strings.Join(parts, "\n"))
	return strings.Contains(text, "i/o operation failed") ||
		strings.Contains(text, "no connection") ||
		strings.Contains(text, "connection reset") ||
		strings.Contains(text, "connection timed out") ||
		strings.Contains(text, "network is unreachable")
}

// runModSteamCMDCommand owns the process lifecycle for a Workshop download.
// CommandContext kills a stuck SteamCMD process when ctx expires; waiting for
// both scanners before returning keeps the diagnostic output deterministic.
func runModSteamCMDCommand(
	ctx context.Context,
	steamcmdPath string,
	args []string,
	stdoutLog, stderrLog *commandLogBuffer,
	onStarted func(),
	onStdout, onStderr func(string),
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if modSteamCMDCommandContext == nil {
		return errors.New("SteamCMD command factory is nil")
	}

	cmd := modSteamCMDCommandContext(ctx, steamcmdPath, args...)
	if cmd == nil {
		return errors.New("SteamCMD command factory returned nil command")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("创建 SteamCMD 输出管道失败: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("创建 SteamCMD 错误管道失败: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if onStarted != nil {
		onStarted()
	}

	var scanners sync.WaitGroup
	readOutput := func(reader io.Reader, buffer *commandLogBuffer, callback func(string)) {
		defer scanners.Done()
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			line := scanner.Text()
			if buffer != nil {
				buffer.Add(line)
			}
			if callback != nil {
				callback(line)
			}
		}
	}
	scanners.Add(2)
	go readOutput(stdout, stdoutLog, onStdout)
	go readOutput(stderr, stderrLog, onStderr)

	// StdoutPipe and StderrPipe require every read to finish before Wait closes
	// the pipes. Waiting in the opposite order can drop the child's final
	// diagnostic line, which is especially easy to reproduce on Linux when the
	// process writes to stderr immediately before exiting non-zero.
	scanners.Wait()
	waitErr := cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: %v", errModSteamCMDTimeout, ctx.Err())
	}
	if waitErr != nil {
		return waitErr
	}
	if failure := stdoutLog.SteamCMDFailure(); failure != "" {
		return fmt.Errorf("SteamCMD reported failure: %s", failure)
	}
	if failure := stderrLog.SteamCMDFailure(); failure != "" {
		return fmt.Errorf("SteamCMD reported failure: %s", failure)
	}
	return nil
}

func clampProgress(progress int) int {
	if progress < 0 {
		return 0
	}
	if progress > 100 {
		return 100
	}
	return progress
}

func updateModProgressState(workshopID, modName, status, message string, progress int) *models.DownloadProgress {
	downloadingMutex.Lock()
	defer downloadingMutex.Unlock()

	item, exists := modDownloadProgress[workshopID]
	if !exists {
		item = &models.DownloadProgress{
			ID:         workshopID,
			PluginName: modName,
			Status:     "downloading",
			Stage:      "preparing",
			Progress:   0,
			Message:    "准备下载...",
			StartTime:  time.Now(),
			UpdatedAt:  time.Now(),
		}
		modDownloadProgress[workshopID] = item
	}

	if modName != "" {
		item.PluginName = modName
	}
	if status != "" {
		item.Status = status
	}
	item.Stage = modProgressStage(item.Status, message, item.Stage)
	if message != "" {
		item.Message = message
	}
	if progress >= 0 {
		item.Progress = clampProgress(progress)
	}
	item.UpdatedAt = time.Now()

	return &models.DownloadProgress{
		ID:         item.ID,
		PluginName: item.PluginName,
		Status:     item.Status,
		Stage:      item.Stage,
		Progress:   item.Progress,
		Message:    item.Message,
		StartTime:  item.StartTime,
		UpdatedAt:  item.UpdatedAt,
	}
}

func modProgressStage(status, message, previous string) string {
	text := strings.ToLower(strings.TrimSpace(message))
	switch {
	case status == "failed":
		return "failed"
	case status == "completed":
		return "completed"
	case strings.Contains(text, "steamcmd") || strings.Contains(text, "workshop 组件"):
		return "preparing"
	case strings.Contains(text, "查找") || strings.Contains(text, "定位"):
		return "locating"
	case strings.Contains(text, "复制") || strings.Contains(text, "安装") || strings.Contains(text, "启用"):
		return "installing"
	case strings.Contains(text, "下载") || strings.Contains(text, "downloading") || strings.Contains(text, "%"):
		return "downloading"
	case previous != "":
		return previous
	default:
		return "downloading"
	}
}

func parseModProgressMessage(message string) (string, int, string) {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return "downloading", -1, "下载中..."
	}

	if strings.Contains(msg, "下载失败") || strings.Contains(strings.ToLower(msg), "failed") || strings.Contains(strings.ToLower(msg), "error") {
		return "failed", 0, msg
	}

	if msg == "Downloaded" {
		return "completed", 100, "下载完成"
	}

	if strings.Contains(msg, "正在安装") {
		return "installing", 92, msg
	}

	if strings.Contains(msg, "正在查找") || strings.Contains(msg, "查找下载的MOD文件") {
		return "installing", 88, msg
	}

	if msg == "Downloading" {
		return "downloading", 10, "正在连接 Steam 下载..."
	}

	re := regexp.MustCompile(`(\d{1,3})%`)
	match := re.FindStringSubmatch(msg)
	if len(match) > 1 {
		percent, _ := strconv.Atoi(match[1])
		mapped := 10 + int(float64(clampProgress(percent))*0.75)
		return "downloading", mapped, fmt.Sprintf("正在下载 %d%%", clampProgress(percent))
	}

	return "downloading", -1, msg
}

func scheduleModProgressCleanup(workshopID string, delay time.Duration) {
	go func() {
		time.Sleep(delay)
		downloadingMutex.Lock()
		delete(modDownloadProgress, workshopID)
		downloadingMutex.Unlock()
	}()
}

func BroadcastModProgress(workshopID, message string) {
	log.Printf("[MOD进度] WorkshopID=%s, 消息=%s", workshopID, message)
	status, progress, normalizedMessage := parseModProgressMessage(message)
	item := updateModProgressState(workshopID, "", status, normalizedMessage, progress)
	progressData := map[string]interface{}{
		"type":       "mod_progress",
		"workshopId": workshopID,
		"status":     item.Status,
		"stage":      item.Stage,
		"progress":   item.Progress,
		"message":    item.Message,
		"name":       item.PluginName,
		"updatedAt":  item.UpdatedAt,
	}
	jsonData, err := json.Marshal(progressData)
	if err == nil {
		BroadcastMessage(jsonData)
	}
}

type ModMappingData struct {
	ModName    string `json:"modName"`
	PreviewURL string `json:"previewUrl,omitempty"`
}
type ModFileInfo struct {
	Path    string
	Size    int64
	Version string
}

func saveWorkshopMapping(workshopID, modName, previewURL string) {
	mappingFile := filepath.Join(config.DataDir, "tModLoader", "workshop_mapping.json")
	mapping := make(map[string]ModMappingData)
	if data, err := os.ReadFile(mappingFile); err == nil {
		if err := json.Unmarshal(data, &mapping); err != nil {
			oldMapping := make(map[string]string)
			if err := json.Unmarshal(data, &oldMapping); err == nil {
				for k, v := range oldMapping {
					mapping[k] = ModMappingData{ModName: v}
				}
			}
		}
	}
	mapping[workshopID] = ModMappingData{
		ModName:    modName,
		PreviewURL: previewURL,
	}
	data, _ := json.MarshalIndent(mapping, "", "  ")
	os.WriteFile(mappingFile, data, 0644)
	log.Printf("保存映射: WorkshopID=%s -> ModName=%s", workshopID, modName)
}
func loadWorkshopMapping() map[string]ModMappingData {
	mappingFile := filepath.Join(config.DataDir, "tModLoader", "workshop_mapping.json")
	mapping := make(map[string]ModMappingData)
	if data, err := os.ReadFile(mappingFile); err == nil {
		if err := json.Unmarshal(data, &mapping); err != nil {
			oldMapping := make(map[string]string)
			if err := json.Unmarshal(data, &oldMapping); err == nil {
				for k, v := range oldMapping {
					mapping[k] = ModMappingData{ModName: v}
				}
			}
		}
	}
	return mapping
}

type SteamWorkshopItem struct {
	PublishedFileID string   `json:"publishedfileid"`
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	FileSize        int64    `json:"file_size"`
	PreviewURL      string   `json:"preview_url"`
	TimeCreated     int64    `json:"time_created"`
	TimeUpdated     int64    `json:"time_updated"`
	Subscriptions   int      `json:"subscriptions"`
	Tags            []string `json:"tags"`
}

type workshopSearchCandidate struct {
	item          gin.H
	score         int
	subscriptions int
	views         int
	votesUp       int
	timeUpdated   int64
}

type steamWorkshopVoteData struct {
	Score     float64 `json:"score"`
	VotesUp   int     `json:"votes_up"`
	VotesDown int     `json:"votes_down"`
}

type steamWorkshopTag struct {
	Tag string `json:"tag"`
}

type steamWorkshopKVTag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type steamWorkshopQueryFile struct {
	PublishedFileID string                `json:"publishedfileid"`
	Title           string                `json:"title"`
	Description     string                `json:"short_description"`
	FileSize        string                `json:"file_size"`
	PreviewURL      string                `json:"preview_url"`
	Subscriptions   int                   `json:"subscriptions"`
	Favorited       int                   `json:"favorited"`
	Views           int                   `json:"views"`
	VoteData        steamWorkshopVoteData `json:"vote_data"`
	Tags            []steamWorkshopTag    `json:"tags"`
	KVTags          []steamWorkshopKVTag  `json:"kvtags"`
	TimeCreated     int64                 `json:"time_created"`
	TimeUpdated     int64                 `json:"time_updated"`
}

type steamWorkshopQueryResponse struct {
	Response struct {
		Total          int                      `json:"total"`
		PublishedFiles []steamWorkshopQueryFile `json:"publishedfiledetails"`
	} `json:"response"`
}

// parseWorkshopSearchPaging reads the page and pageSize query parameters. An
// absent or empty value takes the default; anything else must be a whole
// number within the limits, so a huge page can neither overflow the result
// offsets nor be passed on to Steam.
func parseWorkshopSearchPaging(rawPage, rawPageSize string) (page, pageSize int, err error) {
	page, ok := parseWorkshopSearchPagingValue(rawPage, 1, workshopSearchMaxPage)
	if !ok {
		return 0, 0, fmt.Errorf("无效的分页参数：page 必须是 1 到 %d 之间的整数", workshopSearchMaxPage)
	}
	pageSize, ok = parseWorkshopSearchPagingValue(rawPageSize, workshopSearchDefaultPageSize, workshopSearchMaxPageSize)
	if !ok {
		return 0, 0, fmt.Errorf("无效的分页参数：pageSize 必须是 1 到 %d 之间的整数", workshopSearchMaxPageSize)
	}
	return page, pageSize, nil
}

func parseWorkshopSearchPagingValue(raw string, fallback, max int) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > max {
		return 0, false
	}
	return value, true
}

func normalizeWorkshopSearchText(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	replacer := strings.NewReplacer(
		"_", " ",
		"-", " ",
		".", " ",
		":", " ",
		"/", " ",
		"\\", " ",
		"(", " ",
		")", " ",
		"[", " ",
		"]", " ",
		"{", " ",
		"}", " ",
		",", " ",
		"!", " ",
		"?", " ",
		"'", " ",
		"\"", " ",
	)
	return strings.Join(strings.Fields(replacer.Replace(text)), " ")
}

func scoreWorkshopSearchCandidate(title, description string, tags []string, query string) int {
	normalizedQuery := normalizeWorkshopSearchText(query)
	if normalizedQuery == "" {
		return 0
	}

	titleText := normalizeWorkshopSearchText(title)
	descriptionText := normalizeWorkshopSearchText(description)
	tagTexts := make([]string, 0, len(tags))
	for _, tag := range tags {
		tagTexts = append(tagTexts, normalizeWorkshopSearchText(tag))
	}

	score := 0
	switch {
	case titleText == normalizedQuery:
		score += 1200
	case strings.HasPrefix(titleText, normalizedQuery):
		score += 800
	case strings.Contains(titleText, normalizedQuery):
		score += 600
	}

	if strings.HasPrefix(descriptionText, normalizedQuery) {
		score += 80
	} else if strings.Contains(descriptionText, normalizedQuery) {
		score += 40
	}

	for _, tagText := range tagTexts {
		if tagText == normalizedQuery {
			score += 120
			break
		}
		if strings.Contains(tagText, normalizedQuery) {
			score += 60
			break
		}
	}

	tokens := strings.Fields(normalizedQuery)
	if len(tokens) == 0 {
		return score
	}

	allTokensInTitle := true
	allTokensInText := true
	for _, token := range tokens {
		inTitle := strings.Contains(titleText, token)
		inDescription := strings.Contains(descriptionText, token)
		inTags := false
		for _, tagText := range tagTexts {
			if strings.Contains(tagText, token) {
				inTags = true
				break
			}
		}

		if inTitle {
			score += 160
		} else {
			allTokensInTitle = false
		}
		if inDescription {
			score += 35
		}
		if inTags {
			score += 45
		}
		if !inTitle && !inDescription && !inTags {
			allTokensInText = false
		}
	}

	if len(tokens) > 1 {
		if allTokensInTitle {
			score += 280
		} else if allTokensInText {
			score += 120
		}
	}

	return score
}

type workshopModSide struct {
	modType string
	display string
}

// tModLoader publishes each mod's side (build.txt "side", ModSide.ToFriendlyString)
// both as the "modside" key-value tag and as a plain tag.
var workshopModSidesByName = map[string]workshopModSide{
	"both":   {modType: "both", display: "双端"},
	"client": {modType: "client", display: "客户端"},
	"server": {modType: "server", display: "服务端"},
	"nosync": {modType: "nosync", display: "不同步（双端可选）"},
}

// Whole-word guesses for items without tModLoader's side metadata. Content
// and gameplay changes need the mod on both sides, so they win over
// presentation hints. "Quality of Life" says nothing about the side.
var (
	workshopBothSideGuessWords = map[string]bool{
		"gameplay": true, "content": true, "boss": true, "bosses": true, "weapon": true,
		"weapons": true, "item": true, "items": true, "npc": true, "npcs": true,
	}
	workshopClientSideGuessWords = map[string]bool{
		"ui": true, "visual": true, "cosmetic": true, "cosmetics": true, "minimap": true,
	}
)

func lookupWorkshopModSide(value string) (workshopModSide, bool) {
	side, ok := workshopModSidesByName[strings.ReplaceAll(normalizeWorkshopSearchText(value), " ", "")]
	return side, ok
}

// classifyWorkshopModSide reports whether a mod is needed on the server, the
// client or both. The "modside" key-value tag is authoritative; plain tags are
// only a fallback. guessed is true when no tag states the side and it was
// inferred from topic words ("UI", "Content", ...), which can be wrong.
func classifyWorkshopModSide(kvTags []steamWorkshopKVTag, tags []string) (modType, display string, guessed bool) {
	for _, kv := range kvTags {
		if strings.EqualFold(strings.TrimSpace(kv.Key), "modside") {
			if side, ok := lookupWorkshopModSide(kv.Value); ok {
				return side.modType, side.display, false
			}
		}
	}
	for _, tag := range tags {
		if side, ok := lookupWorkshopModSide(tag); ok {
			return side.modType, side.display, false
		}
	}

	tagWords := make([]map[string]bool, 0, len(tags))
	for _, tag := range tags {
		words := map[string]bool{}
		for _, word := range strings.Fields(normalizeWorkshopSearchText(tag)) {
			words[word] = true
		}
		tagWords = append(tagWords, words)
	}
	for _, words := range tagWords {
		switch {
		case words["server"] && (words["side"] || words["only"]):
			return "server", "服务端", false
		case words["client"] && (words["side"] || words["only"]):
			return "client", "客户端", false
		case words["both"]:
			return "both", "双端", false
		}
	}
	if hasAnyWorkshopTagWord(tagWords, workshopBothSideGuessWords) {
		return "both", "双端（推测）", true
	}
	if hasAnyWorkshopTagWord(tagWords, workshopClientSideGuessWords) {
		return "client", "客户端（推测）", true
	}
	return "unknown", "未知", false
}

func hasAnyWorkshopTagWord(tagWords []map[string]bool, wanted map[string]bool) bool {
	for _, words := range tagWords {
		for word := range words {
			if wanted[word] {
				return true
			}
		}
	}
	return false
}

func fetchSteamWorkshopQueryPage(ctx context.Context, queryType string, apiPage, apiPageSize int, query string) (steamWorkshopQueryResponse, error) {
	cfg := config.Load()
	apiURL, err := buildSteamWorkshopQueryURL(cfg.SteamAPIKey, queryType, apiPage, apiPageSize, query)
	if err != nil {
		return steamWorkshopQueryResponse{}, err
	}

	const attempts = 3
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return steamWorkshopQueryResponse{}, classifySteamWorkshopRequestError(err)
		}
		attemptContext, cancel := context.WithTimeout(ctx, steamWorkshopRequestTTL)
		req, requestErr := http.NewRequestWithContext(attemptContext, http.MethodGet, apiURL, nil)
		if requestErr != nil {
			cancel()
			return steamWorkshopQueryResponse{}, fmt.Errorf("无法创建 Steam Workshop 请求")
		}
		req.Header.Set("User-Agent", "Terraria-Panel/1.0")

		resp, requestErr := steamWorkshopHTTPClient.Do(req)
		if requestErr != nil {
			cancel()
			lastErr = classifySteamWorkshopRequestError(requestErr)
			dropSteamWorkshopIdleConnections(ctx)
		} else {
			if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
				status := resp.StatusCode
				_ = resp.Body.Close()
				cancel()
				if status == http.StatusUnauthorized || status == http.StatusForbidden {
					// Steam answers 403 for a missing, malformed or revoked key;
					// retrying cannot help, and the request URL holds the key.
					return steamWorkshopQueryResponse{}, fmt.Errorf("%w（Steam 返回 HTTP %d）", errSteamAPIKeyInvalid, status)
				}
				if status >= http.StatusBadRequest && status < http.StatusInternalServerError && status != http.StatusTooManyRequests {
					return steamWorkshopQueryResponse{}, fmt.Errorf("%w（Steam 返回 HTTP %d）", errSteamWorkshopRequestRejected, status)
				}
				lastErr = fmt.Errorf("Steam Workshop API 返回 HTTP %d", status)
				if status != http.StatusTooManyRequests && status < http.StatusInternalServerError {
					return steamWorkshopQueryResponse{}, lastErr
				}
			} else {
				var result steamWorkshopQueryResponse
				decodeErr := json.NewDecoder(resp.Body).Decode(&result)
				_ = resp.Body.Close()
				attemptErr := attemptContext.Err()
				cancel()
				if attemptErr != nil {
					lastErr = classifySteamWorkshopRequestError(attemptErr)
					dropSteamWorkshopIdleConnections(ctx)
				} else if decodeErr != nil {
					return steamWorkshopQueryResponse{}, fmt.Errorf("Steam Workshop API 返回数据格式无效")
				} else {
					return result, nil
				}
			}
		}

		if err := ctx.Err(); err != nil {
			return steamWorkshopQueryResponse{}, classifySteamWorkshopRequestError(err)
		}
		if attempt < attempts {
			if delay := steamWorkshopRetryDelay(attempt); delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return steamWorkshopQueryResponse{}, classifySteamWorkshopRequestError(ctx.Err())
				}
			}
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("Steam Workshop 网络请求失败")
	}
	return steamWorkshopQueryResponse{}, lastErr
}

// dropSteamWorkshopIdleConnections runs after a timeout or transport error. An
// HTTP/2 connection survives a cancelled request and would carry the retry
// too, so close the pooled connections to make the next attempt dial afresh.
// Connections still busy with other searches are left alone; the HTTP/2 health
// check closes them if they are dead. A search its caller cancelled (the
// browser aborted it for a newer search, or the page closed) says nothing
// about the connections, so the pool is kept and the next search does not pay
// for a new TCP and TLS handshake.
func dropSteamWorkshopIdleConnections(ctx context.Context) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	steamWorkshopHTTPClient.CloseIdleConnections()
}

func classifySteamWorkshopRequestError(err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("Steam Workshop 请求已取消")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("Steam Workshop 请求超时，请稍后重试")
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("Steam Workshop 请求超时，请稍后重试")
	}
	return fmt.Errorf("Steam Workshop 网络请求失败")
}

func buildSteamWorkshopQueryURL(apiKey, queryType string, apiPage, apiPageSize int, query string) (string, error) {
	if strings.TrimSpace(apiKey) == "" {
		return "", errSteamAPIKeyMissing
	}
	params := url.Values{}
	params.Set("key", strings.TrimSpace(apiKey))
	params.Set("query_type", queryType)
	params.Set("page", strconv.Itoa(apiPage))
	params.Set("numperpage", strconv.Itoa(apiPageSize))
	params.Set("appid", TMODLOADER_APPID)
	params.Set("return_tags", "true")
	// tModLoader stores each mod's side in the "modside" key-value tag.
	params.Set("return_kv_tags", "true")
	params.Set("return_vote_data", "true")
	params.Set("return_previews", "true")
	params.Set("return_short_description", "true")
	if query != "" {
		params.Set("search_text", query)
	}
	return "https://api.steampowered.com/IPublishedFileService/QueryFiles/v1/?" + params.Encode(), nil
}

// GetMods lists the global mod library. It has no "enabled" flag: rooms load the
// mods ticked in their mod profile from their own -modpath and enabled.json, so the
// library's enabled.json (written by uploads and Workshop installs up to v1.5.4) is
// not read by any room and must not be reported as the mod's state.
func GetMods(c *gin.Context) {
	modDir := filepath.Join(config.DataDir, "tModLoader", "Mods")
	workshopMapping := loadWorkshopMapping()
	reverseMapping := make(map[string]ModMappingData)
	for wid, data := range workshopMapping {
		reverseMapping[data.ModName] = ModMappingData{
			ModName:    data.ModName,
			PreviewURL: data.PreviewURL,
		}
		if _, ok := reverseMapping[data.ModName]; !ok {
			reverseMapping[data.ModName] = data
		}
		reverseMapping[data.ModName] = ModMappingData{
			ModName:    data.ModName,
			PreviewURL: data.PreviewURL,
		}
		tempData := reverseMapping[data.ModName]
		tempData.ModName = wid
		reverseMapping[data.ModName] = tempData
	}
	installedMods := []gin.H{}
	if files, err := os.ReadDir(modDir); err == nil {
		for _, file := range files {
			if strings.HasSuffix(file.Name(), ".tmod") {
				modName := strings.TrimSuffix(file.Name(), ".tmod")
				info, _ := file.Info()
				var workshopId string
				var previewUrl string
				for wid, data := range workshopMapping {
					if data.ModName == modName {
						workshopId = wid
						previewUrl = data.PreviewURL
						break
					}
				}
				modItem := gin.H{
					"name":       modName,
					"fileName":   file.Name(),
					"size":       info.Size(),
					"workshopId": workshopId,
				}
				if previewUrl != "" {
					modItem["preview_url"] = previewUrl
				}
				installedMods = append(installedMods, modItem)
			}
		}
	}
	c.JSON(http.StatusOK, models.SuccessResponse(installedMods))
}

// workshopSearchItem is the search result shown for one Workshop file. The
// tags are returned as well for keyword ranking.
func workshopSearchItem(file steamWorkshopQueryFile) (gin.H, []string) {
	tags := []string{}
	for _, tag := range file.Tags {
		tags = append(tags, tag.Tag)
	}
	modType, modTypeDisplay, modSideGuessed := classifyWorkshopModSide(file.KVTags, tags)
	item := gin.H{
		"publishedfileid":  file.PublishedFileID,
		"title":            file.Title,
		"description":      file.Description,
		"file_size":        file.FileSize,
		"preview_url":      file.PreviewURL,
		"subscriptions":    file.Subscriptions,
		"favorited":        file.Favorited,
		"views":            file.Views,
		"time_created":     file.TimeCreated,
		"time_updated":     file.TimeUpdated,
		"tags":             tags,
		"mod_type":         modType,
		"mod_type_display": modTypeDisplay,
		// mod_type was inferred from topic tags, not declared by the mod.
		"mod_side_guessed": modSideGuessed,
	}
	if file.VoteData.Score > 0 {
		item["score"] = file.VoteData.Score
		item["votes_up"] = file.VoteData.VotesUp
		item["votes_down"] = file.VoteData.VotesDown
	} else {
		item["score"] = 0.95
		item["votes_up"] = 0
		item["votes_down"] = 0
	}
	return item, tags
}

// workshopBrowsePage is the response for one page of a search without a
// keyword; Steam pages these results itself.
func workshopBrowsePage(result steamWorkshopQueryResponse, page, pageSize int) models.Response {
	items := make([]gin.H, 0, len(result.Response.PublishedFiles))
	for _, file := range result.Response.PublishedFiles {
		item, _ := workshopSearchItem(file)
		items = append(items, item)
	}
	total := result.Response.Total
	if len(items) == 0 && total > 0 {
		total = (page - 1) * pageSize
		log.Printf("第%d页无数据，限制总数为: %d", page, total)
	}
	if total > workshopSearchMaxResults {
		total = workshopSearchMaxResults
		log.Printf("总数超过%d，限制为: %d", workshopSearchMaxResults, workshopSearchMaxResults)
	}
	return models.SuccessResponse(gin.H{
		"total": total,
		"items": items,
	})
}

// fetchWorkshopKeywordWindow fetches a keyword's candidate window: Steam's
// first workshopKeywordWindowSize text matches, in Steam's order. It is one
// Steam request, so the window is complete or an error, never partial. An item
// Steam lists twice is kept once, at its first position: the window must not
// show it on two pages or count it twice.
func fetchWorkshopKeywordWindow(ctx context.Context, queryType, query string) ([]steamWorkshopQueryFile, error) {
	result, err := fetchSteamWorkshopQueryPage(ctx, queryType, 1, workshopKeywordWindowSize, query)
	if err != nil {
		return nil, err
	}
	files := make([]steamWorkshopQueryFile, 0, len(result.Response.PublishedFiles))
	seen := make(map[string]bool, len(result.Response.PublishedFiles))
	for _, file := range result.Response.PublishedFiles {
		if file.PublishedFileID != "" {
			if seen[file.PublishedFileID] {
				continue
			}
			seen[file.PublishedFileID] = true
		}
		files = append(files, file)
		if len(files) == workshopKeywordWindowSize {
			break
		}
	}
	return files, nil
}

// rankWorkshopKeywordWindow orders a keyword's candidate window by local
// relevance (title matches first), then by popularity. The order depends only
// on the window, never on the page being viewed.
func rankWorkshopKeywordWindow(files []steamWorkshopQueryFile, query string) []gin.H {
	candidates := make([]workshopSearchCandidate, 0, len(files))
	for _, file := range files {
		item, tags := workshopSearchItem(file)
		candidates = append(candidates, workshopSearchCandidate{
			item:          item,
			score:         scoreWorkshopSearchCandidate(file.Title, file.Description, tags, query),
			subscriptions: file.Subscriptions,
			views:         file.Views,
			votesUp:       file.VoteData.VotesUp,
			timeUpdated:   file.TimeUpdated,
		})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		if candidates[i].subscriptions != candidates[j].subscriptions {
			return candidates[i].subscriptions > candidates[j].subscriptions
		}
		if candidates[i].votesUp != candidates[j].votesUp {
			return candidates[i].votesUp > candidates[j].votesUp
		}
		if candidates[i].views != candidates[j].views {
			return candidates[i].views > candidates[j].views
		}
		return candidates[i].timeUpdated > candidates[j].timeUpdated
	})
	items := make([]gin.H, 0, len(candidates))
	for _, candidate := range candidates {
		items = append(items, candidate.item)
	}
	return items
}

// workshopKeywordPage cuts one page out of a cached keyword window. The total
// is the size of the window: the number of results the keyword can page through.
func workshopKeywordPage(window []byte, page, pageSize int) ([]byte, error) {
	var cached struct {
		Data struct {
			Items []json.RawMessage `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(window, &cached); err != nil {
		return nil, err
	}
	items := cached.Data.Items
	pageItems := []json.RawMessage{}
	// parseWorkshopSearchPaging bounds page and pageSize, so start cannot overflow.
	if start := (page - 1) * pageSize; start < len(items) {
		pageItems = items[start:min(start+pageSize, len(items))]
	}
	return json.Marshal(models.SuccessResponse(gin.H{
		"total": len(items),
		"items": pageItems,
	}))
}

// workshopCachedBrowsePage returns a cached browse page as it was stored.
func workshopCachedBrowsePage(cached []byte) ([]byte, error) {
	return cached, nil
}

// markWorkshopSearchStale flags a cached response served because Steam could
// not be reached. stale and cachedAt let the UI say that the results may be
// out of date and since when.
func markWorkshopSearchStale(response []byte, cachedAt time.Time) ([]byte, error) {
	var payload map[string]interface{}
	if err := json.Unmarshal(response, &payload); err != nil {
		return nil, err
	}
	data, ok := payload["data"].(map[string]interface{})
	if !ok {
		return nil, errors.New("缓存的搜索结果格式无效")
	}
	data["stale"] = true
	data["warning"] = "Steam Workshop 当前不可用，已显示缓存结果。"
	data["cachedAt"] = cachedAt.Format(time.RFC3339)
	return json.Marshal(payload)
}

func SearchWorkshopMods(c *gin.Context) {
	query := strings.TrimSpace(c.Query("query"))
	if searchText := strings.TrimSpace(c.Query("searchText")); searchText != "" {
		query = searchText
	}
	page, pageSize, err := parseWorkshopSearchPaging(c.Query("page"), c.Query("pageSize"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    workshopErrorCodeInvalidPagination,
			"error":   err.Error(),
		})
		return
	}
	sortBy := c.DefaultQuery("sortBy", "trend_days")
	var queryType string
	if query != "" {
		// 有搜索关键词时使用文本搜索排序
		queryType = "12"
	} else {
		switch sortBy {
		case "total_subscriptions":
			queryType = "13"
		case "playtime_stats":
			queryType = "14"
		case "trend_days":
			fallthrough
		default:
			queryType = "3"
		}
	}
	// A browse caches each page; a keyword caches its candidate window, and
	// every page of the keyword is cut from it.
	cacheKey := workshopSearchCacheKey(queryType, query, page, pageSize)
	toPage := workshopCachedBrowsePage
	if query != "" {
		cacheKey = workshopKeywordWindowCacheKey(queryType, query)
		toPage = func(window []byte) ([]byte, error) {
			return workshopKeywordPage(window, page, pageSize)
		}
	}
	// Check the key before the cache, or a cached query would hide the
	// missing-key notice that every uncached query shows.
	if strings.TrimSpace(config.Load().SteamAPIKey) == "" {
		respondWorkshopSearchFailure(c, cacheKey, toPage, errSteamAPIKeyMissing)
		return
	}
	if cached, ok := getWorkshopCache(cacheKey); ok {
		if response, err := toPage(cached); err == nil {
			log.Printf("Steam API 缓存命中: sortBy=%s, query=%s, page=%d", sortBy, query, page)
			c.Header("X-Workshop-Cache", "hit")
			c.Data(http.StatusOK, "application/json", response)
			return
		}
	}

	log.Printf("Steam API 请求: sortBy=%s, query=%s, page=%d, pageSize=%d", sortBy, query, page, pageSize)
	searchContext, cancelSearch := context.WithTimeout(c.Request.Context(), steamWorkshopSearchTTL)
	defer cancelSearch()
	var responseData models.Response
	if query != "" {
		files, err := fetchWorkshopKeywordWindow(searchContext, queryType, query)
		if err != nil {
			respondWorkshopSearchFailure(c, cacheKey, toPage, err)
			return
		}
		items := rankWorkshopKeywordWindow(files, query)
		responseData = models.SuccessResponse(gin.H{
			"total": len(items),
			"items": items,
		})
	} else {
		pageResult, err := fetchSteamWorkshopQueryPage(searchContext, queryType, page, pageSize, query)
		if err != nil {
			respondWorkshopSearchFailure(c, cacheKey, toPage, err)
			return
		}
		responseData = workshopBrowsePage(pageResult, page, pageSize)
	}
	if err := searchContext.Err(); err != nil {
		respondWorkshopSearchFailure(c, cacheKey, toPage, classifySteamWorkshopRequestError(err))
		return
	}
	cached, err := json.Marshal(responseData)
	var response []byte
	if err == nil {
		response, err = toPage(cached)
	}
	if err != nil {
		respondWorkshopSearchFailure(c, cacheKey, toPage, fmt.Errorf("Steam Workshop 返回数据格式无效"))
		return
	}
	setWorkshopCache(cacheKey, cached)
	c.Header("X-Workshop-Cache", "miss")
	c.Data(http.StatusOK, "application/json", response)
}

// respondWorkshopSearchFailure answers a search that Steam did not serve. A
// transient failure (timeout, network error, rate limit, 5xx) falls back to
// the entry under cacheKey for up to workshopStaleTTL: toPage turns it into
// the requested page, which is flagged stale with its cachedAt.
func respondWorkshopSearchFailure(c *gin.Context, cacheKey string, toPage func([]byte) ([]byte, error), requestErr error) {
	if errors.Is(c.Request.Context().Err(), context.Canceled) {
		return
	}
	// A missing or rejected key, or a request Steam refuses, is a
	// configuration error, not an outage: stale cache (possibly left over from
	// older releases with a built-in key) would hide it, so always report it
	// with its stable code.
	if code := workshopSearchFailureCode(requestErr); code != "" {
		message := requestErr.Error()
		if code == workshopErrorCodeRequestRejected {
			message = "Steam Workshop 查询失败: " + message
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    code,
			"error":   message,
		})
		return
	}
	if cached, cachedAt, ok := getWorkshopStaleCache(cacheKey); ok {
		if response, err := toPage(cached); err == nil {
			if response, err = markWorkshopSearchStale(response, cachedAt); err == nil {
				c.Header("X-Workshop-Cache", "stale")
				c.Data(http.StatusOK, "application/json", response)
				return
			}
		}
	}

	c.JSON(http.StatusServiceUnavailable, models.ErrorResponse("Steam Workshop 查询失败: "+requestErr.Error()))
}
func GetDownloadingMods(c *gin.Context) {
	downloadingMutex.RLock()
	defer downloadingMutex.RUnlock()

	list := []string{}
	for workshopID := range downloadingMods {
		list = append(list, workshopID)
	}

	items := make([]models.DownloadProgress, 0, len(modDownloadProgress))
	for _, item := range modDownloadProgress {
		items = append(items, models.DownloadProgress{
			ID:         item.ID,
			PluginName: item.PluginName,
			Status:     item.Status,
			Stage:      item.Stage,
			Progress:   item.Progress,
			Message:    item.Message,
			StartTime:  item.StartTime,
			UpdatedAt:  item.UpdatedAt,
		})
	}

	log.Printf("查询下载状态: 当前 %d 个 MOD 正在下载 %v", len(list), list)
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"downloading": list,
		"items":       items,
	}))
}
func InstallMod(c *gin.Context) {
	var req struct {
		WorkshopID string `json:"workshopId" binding:"required"`
		Name       string `json:"name"`
		PreviewURL string `json:"previewUrl"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误"))
		return
	}
	req.WorkshopID = strings.TrimSpace(req.WorkshopID)
	if req.WorkshopID == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Workshop ID 不能为空"))
		return
	}
	if !isValidWorkshopID(req.WorkshopID) {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Workshop ID 必须是 6-20 位数字"))
		return
	}
	downloadingMutex.Lock()
	if downloadingMods[req.WorkshopID] {
		downloadingMutex.Unlock()
		c.JSON(http.StatusConflict, models.ErrorResponse("该 MOD 正在下载中，请勿重复提交"))
		return
	}
	downloadingMods[req.WorkshopID] = true
	downloadingMutex.Unlock()
	log.Printf("接收下载请求: WorkshopID=%s, Name=%s, PreviewURL=%s", req.WorkshopID, req.Name, req.PreviewURL)
	c.JSON(http.StatusOK, models.MessageResponse(fmt.Sprintf("开始下载 MOD: %s", req.Name)))
	go func() {
		updateModProgressState(req.WorkshopID, req.Name, "downloading", "准备下载...", 0)
		downloadingMutex.RLock()
		activeDownloads := len(downloadingMods)
		downloadingMutex.RUnlock()
		log.Printf("已添加到下载列表: %s (当前下载数: %d)", req.WorkshopID, activeDownloads)
		defer func() {
			downloadingMutex.Lock()
			delete(downloadingMods, req.WorkshopID)
			downloadingMutex.Unlock()
			log.Printf("从下载列表中移除: %s", req.WorkshopID)
		}()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("下载任务异常退出: %v", r)
				debug.PrintStack()
				BroadcastModProgress(req.WorkshopID, "下载失败: "+buildModDownloadError("下载任务异常崩溃", fmt.Errorf("%v", r)))
				scheduleModProgressCleanup(req.WorkshopID, modProgressCleanupDelay)
			}
		}()
		modDir := filepath.Join(config.DataDir, "tModLoader", "Mods")
		os.MkdirAll(modDir, 0755)
		log.Printf("开始下载 MOD: %s (Workshop ID: %s)", req.Name, req.WorkshopID)
		_, steamcmdReady, _, _, steamcmdStateMessage := getSteamCMDState()
		if !steamcmdReady {
			log.Printf("SteamCMD 不可用，开始一键准备: %s", steamcmdStateMessage)
			updateModProgressState(req.WorkshopID, req.Name, "downloading", "正在准备 SteamCMD 和 Workshop 组件...", 2)
			if err := prepareSteamCMD(func(step, total int, stepName string) {
				progress := 2 + step*12/total
				message := fmt.Sprintf("正在准备 SteamCMD：%s", stepName)
				updateModProgressState(req.WorkshopID, req.Name, "downloading", message, progress)
				BroadcastModProgress(req.WorkshopID, message)
			}); err != nil {
				errMsg := fmt.Sprintf("SteamCMD 一键准备失败: %v", err)
				log.Printf("%s", errMsg)
				BroadcastModProgress(req.WorkshopID, "下载失败: "+errMsg)
				scheduleModProgressCleanup(req.WorkshopID, modProgressCleanupDelay)
				return
			}
		}
		steamcmdPath := filepath.Join(config.DataDir, "steamcmd", "steamcmd.sh")
		if runtime.GOOS == "windows" {
			steamcmdPath = filepath.Join(config.DataDir, "steamcmd", "steamcmd.exe")
		}
		workshopDirs := make([]string, 0, 4)
		for _, workshopContentDir := range getSteamCMDWorkshopContentDirs() {
			workshopDirs = append(workshopDirs, filepath.Join(workshopContentDir, req.WorkshopID))
		}
		steamcmdArgs := []string{
			"+@ShutdownOnFailedCommand", "1",
			"+@NoPromptForPassword", "1",
			"+login", "anonymous",
			"+workshop_download_item", TMODLOADER_APPID, req.WorkshopID,
			"+quit",
		}
		var stdoutLog, stderrLog *commandLogBuffer
		var commandErr error
		for attempt := 1; attempt <= modSteamCMDRetryAttempts; attempt++ {
			stdoutLog = &commandLogBuffer{}
			stderrLog = &commandLogBuffer{}
			commandCtx, cancelCommand := context.WithTimeout(context.Background(), modSteamCMDTimeout)
			log.Printf("等待 SteamCMD 完成（尝试 %d/%d）...", attempt, modSteamCMDRetryAttempts)
			commandErr = runModSteamCMDCommand(
				commandCtx,
				steamcmdPath,
				steamcmdArgs,
				stdoutLog,
				stderrLog,
				func() {
					log.Printf("开始下载 MOD (WorkshopID: %s)", req.WorkshopID)
					BroadcastModProgress(req.WorkshopID, "Downloading")
				},
				func(line string) {
					log.Printf("SteamCMD: %s", line)
					if strings.Contains(line, "Downloading item") {
						log.Printf("SteamCMD 开始下载 Workshop ID: %s", req.WorkshopID)
						BroadcastModProgress(req.WorkshopID, "Downloading")
					}
					if strings.Contains(line, "%") {
						BroadcastModProgress(req.WorkshopID, line)
					}
					if strings.Contains(line, "Success") {
						BroadcastModProgress(req.WorkshopID, "下载完成，正在安装...")
					}
				},
				func(line string) {
					log.Printf("SteamCMD (stderr): %s", line)
				},
			)
			cancelCommand()
			if commandErr == nil || attempt == modSteamCMDRetryAttempts || !isRetryableWorkshopSteamCMDFailure(commandErr, stderrLog, stdoutLog) {
				break
			}
			delay := modSteamCMDRetryDelay(attempt)
			message := fmt.Sprintf("SteamCMD 临时下载失败，%s 后重试（%d/%d）", delay, attempt, modSteamCMDRetryAttempts)
			log.Printf("%s: %s", message, buildModDownloadError("", commandErr, stderrLog, stdoutLog))
			updateModProgressState(req.WorkshopID, req.Name, "downloading", message, 10)
			BroadcastModProgress(req.WorkshopID, message)
			if delay > 0 {
				time.Sleep(delay)
			}
		}
		if commandErr != nil {
			log.Printf("SteamCMD 执行失败: %v", commandErr)
			BroadcastModProgress(req.WorkshopID, "下载失败: "+buildModDownloadError("SteamCMD 执行失败", commandErr, stderrLog, stdoutLog))
			scheduleModProgressCleanup(req.WorkshopID, modProgressCleanupDelay)
			return
		}
		log.Printf("SteamCMD 命令执行完成")
		log.Printf("开始查找下载的 MOD 文件...")
		updateModProgressState(req.WorkshopID, req.Name, "installing", "正在查找模组文件...", 88)
		BroadcastModProgress(req.WorkshopID, "正在查找模组文件...")
		foundMod := false
		var lastInstallErr error
		for _, workshopDir := range workshopDirs {
			if _, err := os.Stat(workshopDir); err == nil {
				log.Printf("在目录中查找MOD: %s", workshopDir)
				var tmodFiles []ModFileInfo
				filepath.Walk(workshopDir, func(path string, info os.FileInfo, err error) error {
					if err != nil {
						return nil
					}
					if !info.IsDir() && strings.HasSuffix(info.Name(), ".tmod") {
						version := extractVersionFromPath(path)
						tmodFiles = append(tmodFiles, ModFileInfo{
							Path:    path,
							Size:    info.Size(),
							Version: version,
						})
						log.Printf("  找到文件: %s (版本: %s, 大小: %d bytes)", path, version, info.Size())
					}
					return nil
				})
				log.Printf("共找到 %d 个 .tmod 文件", len(tmodFiles))
				if len(tmodFiles) == 0 {
					continue
				}
				selectedFile := selectLatestModFile(tmodFiles)
				log.Printf("选择最新版本: %s (版本: %s, 大小: %d bytes)",
					selectedFile.Path, selectedFile.Version, selectedFile.Size)
				srcPath := selectedFile.Path
				fileName := filepath.Base(srcPath)
				dstPath := filepath.Join(modDir, fileName)
				log.Printf("准备复制: %s -> %s", srcPath, dstPath)
				fileInfo, err := os.Stat(srcPath)
				if err != nil {
					log.Printf("获取文件信息失败: %v", err)
					continue
				}
				log.Printf("文件大小: %d bytes (%.2f MB)", fileInfo.Size(), float64(fileInfo.Size())/1024/1024)
				if err := copyModFile(srcPath, dstPath); err != nil {
					log.Printf("复制 MOD 文件失败: %v", err)
					// Keep the most useful install error for the final progress
					// record instead of replacing it with a vague missing-file error.
					lastInstallErr = err
					continue
				}
				log.Printf("复制成功")
				foundMod = true
				updateModProgressState(req.WorkshopID, req.Name, "installing", "正在安装模组文件...", 95)
				BroadcastModProgress(req.WorkshopID, "下载完成，正在安装...")
				modName := extractModName(fileName)
				log.Printf("提取的模组名称: %s (原文件名: %s)", modName, fileName)
				// Only added to the library: rooms load the mods ticked in their mod profile.
				fileNameWithoutExt := strings.TrimSuffix(fileName, ".tmod")
				log.Printf("保存映射: WorkshopID=%s -> FileName=%s, ModName=%s, PreviewURL=%s",
					req.WorkshopID, fileNameWithoutExt, modName, req.PreviewURL)
				saveWorkshopMapping(req.WorkshopID, fileNameWithoutExt, req.PreviewURL)
				log.Printf("MOD %s 下载并安装成功 (文件: %s, 模组名: %s, WorkshopID: %s)",
					req.Name, fileName, modName, req.WorkshopID)
				BroadcastModProgress(req.WorkshopID, "Downloaded")
				scheduleModProgressCleanup(req.WorkshopID, modProgressCleanupDelay)
				return
			}
			if foundMod {
				break
			}
		}
		if !foundMod {
			log.Printf("Workshop 下载目录未找到 MOD: %s; candidates=%s", req.Name, strings.Join(workshopDirs, ", "))
			failureMessage := "下载失败: 未找到 MOD 文件"
			if lastInstallErr != nil {
				failureMessage = "下载失败: MOD 文件安装失败: " + lastInstallErr.Error()
			}
			BroadcastModProgress(req.WorkshopID, failureMessage)
			scheduleModProgressCleanup(req.WorkshopID, modProgressCleanupDelay)
			return
		}
	}()
}
func extractModName(fileName string) string {
	name := strings.TrimSuffix(fileName, ".tmod")
	versionPatterns := []string{
		`_v\d+(\.\d+)*$`,
		`_\d+(\.\d+)*$`,
		`-v\d+(\.\d+)*$`,
		`-\d+(\.\d+)*$`,
	}
	for _, pattern := range versionPatterns {
		re := regexp.MustCompile(pattern)
		if re.MatchString(name) {
			name = re.ReplaceAllString(name, "")
			break
		}
	}
	return name
}
func normalizeModName(name string) string {
	return strings.TrimSuffix(strings.TrimSpace(name), ".tmod")
}
func buildModNameAliases(names ...string) map[string]struct{} {
	aliases := make(map[string]struct{})
	for _, raw := range names {
		name := normalizeModName(raw)
		if name == "" {
			continue
		}
		aliases[name] = struct{}{}
		aliases[extractModName(name+".tmod")] = struct{}{}
	}
	return aliases
}
func matchesModName(aliases map[string]struct{}, candidate string) bool {
	if len(aliases) == 0 {
		return false
	}
	name := normalizeModName(candidate)
	if name == "" {
		return false
	}
	if _, ok := aliases[name]; ok {
		return true
	}
	_, ok := aliases[extractModName(name+".tmod")]
	return ok
}
func extractVersionFromPath(filePath string) string {
	dir := filepath.Dir(filePath)
	dirName := filepath.Base(dir)
	versionPattern := regexp.MustCompile(`^\d+(\.\d+)+$`)
	if versionPattern.MatchString(dirName) {
		return dirName
	}
	return "unknown"
}
func selectLatestModFile(files []ModFileInfo) ModFileInfo {
	if len(files) == 0 {
		return ModFileInfo{}
	}
	if len(files) == 1 {
		return files[0]
	}
	bestFile := files[0]
	for i := 1; i < len(files); i++ {
		current := files[i]
		if current.Version != "unknown" && bestFile.Version == "unknown" {
			bestFile = current
			continue
		}
		if bestFile.Version != "unknown" && current.Version == "unknown" {
			continue
		}
		if current.Version != "unknown" && bestFile.Version != "unknown" {
			if compareVersions(current.Version, bestFile.Version) > 0 {
				bestFile = current
				continue
			} else if compareVersions(current.Version, bestFile.Version) == 0 {
				if current.Size > bestFile.Size {
					bestFile = current
				}
				continue
			}
		}
		if current.Version == "unknown" && bestFile.Version == "unknown" {
			if current.Size > bestFile.Size {
				bestFile = current
			}
		}
	}
	return bestFile
}
func compareVersions(v1, v2 string) int {
	parts1 := strings.Split(v1, ".")
	parts2 := strings.Split(v2, ".")
	maxLen := len(parts1)
	if len(parts2) > maxLen {
		maxLen = len(parts2)
	}
	for i := 0; i < maxLen; i++ {
		var num1, num2 int
		if i < len(parts1) {
			num1, _ = strconv.Atoi(parts1[i])
		}
		if i < len(parts2) {
			num2, _ = strconv.Atoi(parts2[i])
		}
		if num1 > num2 {
			return 1
		} else if num1 < num2 {
			return -1
		}
	}
	return 0
}
func copyModFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()
	sourceInfo, err := sourceFile.Stat()
	if err != nil {
		return err
	}
	if !sourceInfo.Mode().IsRegular() {
		return fmt.Errorf("MOD 源路径不是普通文件: %s", src)
	}
	expectedSize := sourceInfo.Size()
	if expectedSize == 0 {
		return fmt.Errorf("MOD 源文件为空: %s", src)
	}

	destDir := filepath.Dir(dst)
	tempFile, err := os.CreateTemp(destDir, ".mod-copy-*")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	removeTemp := true
	defer func() {
		_ = tempFile.Close()
		if removeTemp {
			_ = os.Remove(tempPath)
		}
	}()

	bytesCopied, err := modFileCopy(tempFile, sourceFile)
	if err != nil {
		return err
	}
	// SteamCMD can leave a partially written artifact behind after a failed
	// download. Refuse to install it instead of replacing a working MOD.
	latestSourceInfo, statErr := sourceFile.Stat()
	if statErr != nil {
		return statErr
	}
	if bytesCopied != expectedSize || latestSourceInfo.Size() != expectedSize {
		return fmt.Errorf("MOD 源文件在复制期间发生变化: expected=%d copied=%d current=%d", expectedSize, bytesCopied, latestSourceInfo.Size())
	}
	tempInfo, statErr := tempFile.Stat()
	if statErr != nil {
		return statErr
	}
	if tempInfo.Size() != expectedSize {
		return fmt.Errorf("MOD 临时文件大小不一致: expected=%d actual=%d", expectedSize, tempInfo.Size())
	}
	if err := tempFile.Sync(); err != nil {
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	if err := replaceModFile(tempPath, dst); err != nil {
		return err
	}
	removeTemp = false
	return nil
}

// replaceModFile handles the Windows inability to rename over an existing
// file while keeping the previous target available if the replacement fails.
func replaceModFile(tempPath, dst string) error {
	backupPath, err := backupExistingModFile(dst)
	if err != nil {
		return err
	}

	if err := modFileRename(tempPath, dst); err != nil {
		if backupPath == "" {
			return err
		}
		if restoreErr := modFileRename(backupPath, dst); restoreErr != nil {
			return fmt.Errorf("replace mod file: %w; restore previous file: %v", err, restoreErr)
		}
		return err
	}

	if backupPath != "" {
		if err := modFileBackupRemove(backupPath); err != nil {
			// The new file is already installed. Keep the backup for manual
			// recovery instead of reporting a false installation failure.
			log.Printf("[WARN] 清理 MOD 旧文件备份失败 %s: %v", backupPath, err)
		}
	}
	return nil
}

func backupExistingModFile(dst string) (string, error) {
	info, err := os.Lstat(dst)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("MOD 目标路径是目录: %s", dst)
	}

	backupFile, err := os.CreateTemp(filepath.Dir(dst), ".mod-backup-*")
	if err != nil {
		return "", fmt.Errorf("create MOD backup path: %w", err)
	}
	backupPath := backupFile.Name()
	if err := backupFile.Close(); err != nil {
		_ = os.Remove(backupPath)
		return "", fmt.Errorf("close MOD backup path: %w", err)
	}
	if err := os.Remove(backupPath); err != nil {
		return "", fmt.Errorf("prepare MOD backup path: %w", err)
	}
	if err := modFileRename(dst, backupPath); err != nil {
		return "", fmt.Errorf("backup existing MOD file: %w", err)
	}
	return backupPath, nil
}

// EnableMod and DisableMod only edit the library's legacy enabled.json. The panel
// UI no longer calls them and no room reads that file (see GetMods); they are
// kept so existing API clients do not break.
func EnableMod(c *gin.Context) {
	modName := c.Param("name")
	modDir := filepath.Join(config.DataDir, "tModLoader", "Mods")
	enabledFile := filepath.Join(modDir, "enabled.json")
	var enabledMods []string
	if data, err := os.ReadFile(enabledFile); err == nil {
		json.Unmarshal(data, &enabledMods)
	}
	for _, mod := range enabledMods {
		if mod == modName {
			c.JSON(http.StatusOK, models.MessageResponse("MOD 已启用"))
			return
		}
	}
	enabledMods = append(enabledMods, modName)
	data, _ := json.MarshalIndent(enabledMods, "", "  ")
	os.WriteFile(enabledFile, data, 0644)
	c.JSON(http.StatusOK, models.MessageResponse("MOD 启用成功"))
}
func DisableMod(c *gin.Context) {
	modName := c.Param("name")
	modDir := filepath.Join(config.DataDir, "tModLoader", "Mods")
	enabledFile := filepath.Join(modDir, "enabled.json")
	var enabledMods []string
	if data, err := os.ReadFile(enabledFile); err == nil {
		json.Unmarshal(data, &enabledMods)
	}
	newList := []string{}
	for _, mod := range enabledMods {
		if mod != modName {
			newList = append(newList, mod)
		}
	}
	data, _ := json.MarshalIndent(newList, "", "  ")
	os.WriteFile(enabledFile, data, 0644)
	c.JSON(http.StatusOK, models.MessageResponse("MOD 禁用成功"))
}
func DeleteMod(c *gin.Context) {
	modName := normalizeModName(c.Param("name"))
	log.Printf("开始删除 MOD: %s", modName)
	modDir := filepath.Join(config.DataDir, "tModLoader", "Mods")
	enabledFile := filepath.Join(modDir, "enabled.json")
	mappingFile := filepath.Join(modDir, "workshop_mapping.json")
	var deletedFile string
	var storedModName string
	requestAliases := buildModNameAliases(modName)
	files, err := os.ReadDir(modDir)
	if err != nil {
		log.Printf("读取 MOD 目录失败: %v", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取MOD目录失败"))
		return
	}
	for _, file := range files {
		if !file.IsDir() && strings.HasSuffix(file.Name(), ".tmod") {
			candidateName := strings.TrimSuffix(file.Name(), ".tmod")
			if matchesModName(requestAliases, candidateName) {
				deletedFile = file.Name()
				storedModName = candidateName
				break
			}
		}
	}
	if deletedFile == "" {
		log.Printf("未找到 MOD 文件: %s", modName)
		c.JSON(http.StatusNotFound, models.ErrorResponse("MOD 文件不存在"))
		return
	}
	modFile := filepath.Join(modDir, deletedFile)
	log.Printf("找到 MOD 文件: %s", deletedFile)
	if err := os.Remove(modFile); err != nil {
		log.Printf("删除 MOD 文件失败: %v", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("删除 MOD 文件失败"))
		return
	}
	log.Printf("MOD 文件已删除: %s", deletedFile)
	deleteAliases := buildModNameAliases(modName, storedModName, deletedFile)
	var enabledMods []string
	if data, err := os.ReadFile(enabledFile); err == nil {
		json.Unmarshal(data, &enabledMods)
	}
	newList := []string{}
	for _, mod := range enabledMods {
		if !matchesModName(deleteAliases, mod) {
			newList = append(newList, mod)
		}
	}
	if len(newList) != len(enabledMods) {
		data, _ := json.MarshalIndent(newList, "", "  ")
		os.WriteFile(enabledFile, data, 0644)
		log.Printf("已从 enabled.json 移除: %s", storedModName)
	}
	if data, err := os.ReadFile(mappingFile); err == nil {
		var mapping map[string]ModMappingData
		if err := json.Unmarshal(data, &mapping); err == nil {
			var workshopIdToDelete string
			for workshopId, modData := range mapping {
				if matchesModName(deleteAliases, modData.ModName) {
					workshopIdToDelete = workshopId
					break
				}
			}
			if workshopIdToDelete != "" {
				delete(mapping, workshopIdToDelete)
				data, _ := json.MarshalIndent(mapping, "", "  ")
				os.WriteFile(mappingFile, data, 0644)
				log.Printf("已从 workshop_mapping.json 移除: WorkshopID=%s", workshopIdToDelete)
			}
		}
	}
	log.Printf("MOD 删除成功: %s", modName)
	c.JSON(http.StatusOK, models.MessageResponse("MOD 删除成功"))
}

// Stable machine-readable codes for mod upload failures. The upload modal
// (modUploadErrorMessage in the frontend) keys on them, so do not rename them.
const (
	modUploadErrorCodeNoFile        = "MOD_UPLOAD_NO_FILE"
	modUploadErrorCodeBadFileName   = "MOD_UPLOAD_BAD_FILENAME"
	modUploadErrorCodeInvalidFormat = "MOD_UPLOAD_INVALID_FORMAT"
	modUploadErrorCodeTooLarge      = "MOD_UPLOAD_TOO_LARGE"
	modUploadErrorCodeIncomplete    = "MOD_UPLOAD_INCOMPLETE"
	modUploadErrorCodeSaveFailed    = "MOD_UPLOAD_SAVE_FAILED"
)

const (
	// Big content mods with bundled music stay far below 1 GiB; MOD_UPLOAD_MAX_MB
	// (whole MiB) raises or lowers the limit.
	defaultModUploadMaxMiB = 1024
	// 1 TiB; keeps the byte count far from overflowing int64.
	maxModUploadMaxMiB = 1 << 20
	// Room for the multipart boundaries, part headers and small form fields
	// sent along with the file.
	modUploadMultipartOverhead = 1 << 20
	// Mode of an uploaded library .tmod file: the mode v1.5.4 saved uploads
	// with (gin SaveUploadedFile under the usual 022 umask).
	modUploadFileMode os.FileMode = 0644
)

// Every .tmod file written by tModLoader starts with these four ASCII bytes.
var tmodFileMagic = []byte("TMOD")

// modUploadMaxBytes is the largest .tmod file UploadMod accepts.
func modUploadMaxBytes() int64 {
	raw := strings.TrimSpace(os.Getenv("MOD_UPLOAD_MAX_MB"))
	if raw != "" {
		mib, err := strconv.ParseInt(raw, 10, 64)
		if err == nil && mib > 0 && mib <= maxModUploadMaxMiB {
			return mib << 20
		}
		log.Printf("[WARN] MOD_UPLOAD_MAX_MB=%q 无效（应为 1-%d 之间的整数，单位 MiB），使用默认值 %d MiB", raw, maxModUploadMaxMiB, defaultModUploadMaxMiB)
	}
	return defaultModUploadMaxMiB << 20
}

// modUploadTooLargeMessage says how to allow bigger uploads. Without a
// MOD_UPLOAD_MAX_MB in the process, a line added to .env applies to the next
// upload (UploadMod re-reads .env); changing a value already read needs a
// restart, which stops running rooms.
func modUploadTooLargeMessage(maxBytes int64) string {
	message := fmt.Sprintf("文件过大：模组文件不能超过 %d MiB。", maxBytes>>20)
	if _, set := os.LookupEnv("MOD_UPLOAD_MAX_MB"); set {
		return message + "如需上传更大的模组，请在面板的 .env 中调大 MOD_UPLOAD_MAX_MB 后重启面板（重启会停止运行中的房间）"
	}
	return message + fmt.Sprintf("如需上传更大的模组，请在面板的 .env 中添加一行 MOD_UPLOAD_MAX_MB=大于文件大小的 MiB 数（例如 %d），保存后重新上传即可，不需要重启面板",
		2*(maxBytes>>20))
}

func respondModUploadError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{
		"success": false,
		"code":    code,
		"error":   message,
	})
}

// readModUploadHeader fills header like io.ReadFull, but returns the reader's own
// error: io.EOF means the file part ended cleanly (the file is shorter than the
// header), anything else means the request body broke off.
func readModUploadHeader(r io.Reader, header []byte) (int, error) {
	read := 0
	for read < len(header) {
		n, err := r.Read(header[read:])
		read += n
		if err != nil {
			return read, err
		}
	}
	return read, nil
}

// modUploadSource remembers read errors so a failed io.Copy can be blamed on the
// request (dropped connection, body over the limit) rather than on the disk.
type modUploadSource struct {
	reader io.Reader
	err    error
}

func (s *modUploadSource) Read(p []byte) (int, error) {
	n, err := s.reader.Read(p)
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

// UploadMod streams the "file" part of a multipart request into the global mod
// library. The file is written to a hidden temp file in the library and renamed
// over the target only when it is complete, so a rejected, interrupted or failed
// upload never leaves a partial file and never damages an existing mod.
// The mod is only added to the library: rooms load the mods ticked in their mod
// profile, so the legacy global enabled.json is not touched.
func UploadMod(c *gin.Context) {
	// A MOD_UPLOAD_MAX_MB added to .env after the panel started applies to this
	// upload; a value the panel has already read only changes with a restart.
	config.ReloadDotEnv()
	maxBytes := modUploadMaxBytes()
	respondTooLarge := func() {
		respondModUploadError(c, http.StatusRequestEntityTooLarge, modUploadErrorCodeTooLarge, modUploadTooLargeMessage(maxBytes))
	}
	respondReadFailure := func(err error) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			respondTooLarge()
			return
		}
		log.Printf("[WARN] MOD 上传未完成: %v", err)
		respondModUploadError(c, http.StatusBadRequest, modUploadErrorCodeIncomplete, "上传未完成：连接中断或上传的数据不完整，文件未保存，请重试")
	}
	respondNoFile := func() {
		respondModUploadError(c, http.StatusBadRequest, modUploadErrorCodeNoFile, "未找到上传的文件，请选择 .tmod 文件后重试")
	}

	bodyLimit := maxBytes + modUploadMultipartOverhead
	if c.Request.ContentLength > bodyLimit {
		respondTooLarge()
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, bodyLimit)

	// Stream the part instead of c.FormFile, which spools uploads over 32 MiB to
	// the system temp directory and would then copy them a second time.
	reader, err := c.Request.MultipartReader()
	if err != nil {
		respondNoFile()
		return
	}
	var part *multipart.Part
	for {
		part, err = reader.NextPart()
		if err != nil {
			// io.EOF: the form ended (or was empty) without a file part.
			if errors.Is(err, io.EOF) {
				respondNoFile()
			} else {
				respondReadFailure(err)
			}
			return
		}
		if part.FormName() == "file" && part.FileName() != "" {
			break
		}
	}
	// Close drains the rest of the file part (bounded by the body limit) before the
	// response is flushed, so after a rejection the browser reads the error instead
	// of hitting a reset connection.
	defer part.Close()

	// The upload modal accepts the extension in any case; compare the same way.
	fileName := part.FileName()
	extension := filepath.Ext(fileName)
	if !strings.EqualFold(extension, ".tmod") {
		respondModUploadError(c, http.StatusBadRequest, modUploadErrorCodeBadFileName, "只能上传 .tmod 文件")
		return
	}
	// The mod library listing and room profiles only match the lowercase
	// extension, so store "Foo.TMOD" as "Foo.tmod".
	modName := strings.TrimSuffix(fileName, extension)
	if strings.TrimSpace(modName) == "" {
		respondModUploadError(c, http.StatusBadRequest, modUploadErrorCodeBadFileName, "文件名无效：.tmod 文件名中缺少模组名称")
		return
	}

	header := make([]byte, len(tmodFileMagic))
	headerLength, err := readModUploadHeader(part, header)
	if err != nil && err != io.EOF {
		respondReadFailure(err)
		return
	}
	if headerLength != len(tmodFileMagic) || !bytes.Equal(header, tmodFileMagic) {
		respondModUploadError(c, http.StatusBadRequest, modUploadErrorCodeInvalidFormat,
			"文件不是有效的 tModLoader 模组：.tmod 文件应以 TMOD 文件头开始。请上传 tModLoader 生成的原始 .tmod 文件，不要上传改了扩展名的压缩包或网页")
		return
	}

	modDir := filepath.Join(config.DataDir, "tModLoader", "Mods")
	destPath := filepath.Join(modDir, modName+".tmod")
	respondSaveFailure := func(stage string, err error) {
		log.Printf("[ERROR] 保存上传的 MOD 失败（%s）: %s: %v", stage, destPath, err)
		respondModUploadError(c, http.StatusInternalServerError, modUploadErrorCodeSaveFailed, "保存模组文件失败，原有的同名模组未受影响。请检查面板数据目录的磁盘空间和权限后重试")
	}
	if err := os.MkdirAll(modDir, 0755); err != nil {
		respondSaveFailure("创建模组目录", err)
		return
	}
	// Not named *.tmod, so neither the library listing nor a room start picks up
	// an upload that is still being written.
	tempFile, err := os.CreateTemp(modDir, ".mod-copy-*")
	if err != nil {
		respondSaveFailure("创建临时文件", err)
		return
	}
	tempPath := tempFile.Name()
	installed := false
	defer func() {
		_ = tempFile.Close()
		if !installed {
			_ = os.Remove(tempPath)
		}
	}()

	if _, err := tempFile.Write(header); err != nil {
		respondSaveFailure("写入临时文件", err)
		return
	}
	// Read at most one byte past the limit to tell "exactly at" from "over" it.
	source := &modUploadSource{reader: io.LimitReader(part, maxBytes-int64(len(header))+1)}
	copied, err := io.Copy(tempFile, source)
	if err != nil {
		if source.err != nil {
			respondReadFailure(source.err)
		} else {
			respondSaveFailure("写入临时文件", err)
		}
		return
	}
	size := int64(len(header)) + copied
	if size > maxBytes {
		respondTooLarge()
		return
	}
	if err := tempFile.Sync(); err != nil {
		respondSaveFailure("写入临时文件", err)
		return
	}
	// os.CreateTemp creates the file 0600 and the rename keeps that mode, while
	// uploads used to be saved 0644 (and room copies inherit the library
	// file's mode), so the published file gets the previous mode back.
	if err := tempFile.Chmod(modUploadFileMode); err != nil {
		respondSaveFailure("设置文件权限", err)
		return
	}
	if err := tempFile.Close(); err != nil {
		respondSaveFailure("写入临时文件", err)
		return
	}
	// The browser aborted (the upload dialog was closed) after sending the last
	// byte: honour the cancel and keep the existing file.
	if err := c.Request.Context().Err(); err != nil {
		log.Printf("[WARN] MOD 上传在保存前被客户端取消，已丢弃: %s", destPath)
		respondModUploadError(c, http.StatusBadRequest, modUploadErrorCodeIncomplete, "上传已取消，文件未保存")
		return
	}
	if err := replaceModFile(tempPath, destPath); err != nil {
		respondSaveFailure("替换模组文件", err)
		return
	}
	installed = true
	log.Printf("MOD 上传成功: %s (%d bytes)", destPath, size)
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"message": "MOD 上传成功",
		"name":    modName,
		"size":    size,
	}))
}
func installSteamCMD() error {
	steamcmdDir := filepath.Join(config.DataDir, "steamcmd")
	return installSteamCMDForRuntime(runtime.GOOS, steamcmdDir, defaultSteamCMDInstallHooks())
}
