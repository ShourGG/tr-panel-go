package api

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/utils"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	PluginsJSONURLOriginal = "https://raw.githubusercontent.com/UnrealMultiple/TShockPlugin/master/Plugins.json"
	PluginsZipURLOriginal  = "https://github.com/UnrealMultiple/TShockPlugin/releases/download/V1.0.0.0/Plugins.zip"
	PluginsCacheDir        = "plugin-store"
	PluginsCacheFile       = "plugins-cache.json"
	PluginsCacheDuration   = 72 * time.Hour
)

var (
	downloadProgress = make(map[string]*models.DownloadProgress)
	progressMutex    sync.RWMutex
	progressSequence atomic.Uint64
)
var (
	pluginStoreCache      []models.PluginStoreItem
	pluginStoreCacheTime  time.Time
	pluginStoreCacheMutex sync.RWMutex
)

const pluginDownloadAttemptsPerURL = 3

var pluginDownloadRetryDelay = func(attempt int) time.Duration {
	return time.Duration(attempt) * time.Second
}

func GetPlugins(c *gin.Context) {
	roomIDStr := c.Param("id")
	roomID, err := strconv.Atoi(roomIDStr)
	if err != nil || roomID <= 0 {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid room ID"))
		return
	}
	if roomStorage == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Room storage is not initialized"))
		return
	}
	unlock, lockErr := acquireRoomMutation(roomID)
	if lockErr != nil {
		c.JSON(http.StatusServiceUnavailable, models.ErrorResponse("Failed to acquire room mutation lock: "+lockErr.Error()))
		return
	}
	defer unlock()
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to read room"))
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("Room not found"))
		return
	}
	if room.ServerType != "tshock" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Only TShock servers support plugins"))
		return
	}
	pluginsDir := getPluginsDir(roomID)
	disabledDir := filepath.Join(pluginsDir, "Disabled")
	enabledPlugins, err := scanPluginsDir(pluginsDir, true)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to scan plugins directory"))
		return
	}
	disabledPlugins, err := scanPluginsDir(disabledDir, false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to scan disabled plugins directory"))
		return
	}
	allPlugins := append(enabledPlugins, disabledPlugins...)
	c.JSON(http.StatusOK, gin.H{
		"plugins": allPlugins,
		"total":   len(allPlugins),
	})
}
func UploadPlugin(c *gin.Context) {
	roomIDStr := c.Param("id")
	roomID, err := strconv.Atoi(roomIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid room ID"))
		return
	}
	if err := validateRawPluginMultipartFilename(c.Request); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid filename"))
		return
	}
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("No file uploaded"))
		return
	}
	filename, err := validatePluginFileName(file.Filename)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid filename"))
		return
	}
	if file.Size > maxPluginFileSize {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("File size exceeds 10 MB limit"))
		return
	}
	if err := validateUploadedPluginForCurrentTShock(file); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}
	if roomStorage == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Room storage is not initialized"))
		return
	}
	unlock, lockErr := acquireRoomMutation(roomID)
	if lockErr != nil {
		c.JSON(http.StatusServiceUnavailable, models.ErrorResponse("Failed to acquire room mutation lock: "+lockErr.Error()))
		return
	}
	defer unlock()
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to read room"))
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("Room not found"))
		return
	}
	if room.ServerType != "tshock" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Only TShock servers support plugins"))
		return
	}
	pluginsDir := getPluginsDir(roomID)
	if err := ensurePluginDirectory(pluginsDir); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to create plugin directory"))
		return
	}
	destPath := filepath.Join(pluginsDir, filename)
	if err := atomicWriteUploadedPlugin(file, destPath); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to save file"))
		return
	}
	fileInfo, err := os.Stat(destPath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to get file info"))
		return
	}
	plugin := models.Plugin{
		Name:       filename,
		FilePath:   destPath,
		Size:       fileInfo.Size(),
		Enabled:    true,
		UploadTime: fileInfo.ModTime(),
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "Plugin uploaded successfully",
		"plugin":  plugin,
	})
}
func DeletePlugin(c *gin.Context) {
	roomIDStr := c.Param("id")
	roomID, err := strconv.Atoi(roomIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid room ID"))
		return
	}
	pluginName, err := validatePluginFileName(c.Param("name"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid plugin name"))
		return
	}
	if roomStorage == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Room storage is not initialized"))
		return
	}
	unlock := lockRoomMutation(roomID)
	defer unlock()
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to read room"))
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("Room not found"))
		return
	}
	if room.ServerType != "tshock" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Only TShock servers support plugins"))
		return
	}
	pluginsDir := getPluginsDir(roomID)
	if err := validatePluginDirectory(pluginsDir, true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to inspect plugin directory"))
		return
	}
	enabledPath := filepath.Join(pluginsDir, pluginName)
	if err := validatePluginFilePath(pluginsDir, enabledPath, true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Invalid plugin path"))
		return
	}
	if _, err := os.Lstat(enabledPath); err == nil {
		if info, infoErr := validateRegularPluginSource(enabledPath); infoErr != nil || info == nil {
			c.JSON(http.StatusBadRequest, models.ErrorResponse("Plugin is not a regular file"))
			return
		}
		if err := os.Remove(enabledPath); err != nil {
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to delete plugin"))
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Plugin deleted successfully"})
		return
	}
	disabledPath := filepath.Join(pluginsDir, "Disabled", pluginName)
	if err := validatePluginDirectory(filepath.Dir(disabledPath), true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Invalid disabled plugin directory"))
		return
	}
	if err := validatePluginFilePath(filepath.Dir(disabledPath), disabledPath, true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Invalid plugin path"))
		return
	}
	if _, err := os.Lstat(disabledPath); err == nil {
		if info, infoErr := validateRegularPluginSource(disabledPath); infoErr != nil || info == nil {
			c.JSON(http.StatusBadRequest, models.ErrorResponse("Plugin is not a regular file"))
			return
		}
		if err := os.Remove(disabledPath); err != nil {
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to delete plugin"))
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Plugin deleted successfully"})
		return
	}
	c.JSON(http.StatusNotFound, models.ErrorResponse("Plugin not found"))
}
func TogglePlugin(c *gin.Context) {
	roomIDStr := c.Param("id")
	roomID, err := strconv.Atoi(roomIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid room ID"))
		return
	}
	pluginName, err := validatePluginFileName(c.Param("name"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid plugin name"))
		return
	}
	var req models.PluginToggleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid request body"))
		return
	}
	if roomStorage == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Room storage is not initialized"))
		return
	}
	unlock := lockRoomMutation(roomID)
	defer unlock()
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to read room"))
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("Room not found"))
		return
	}
	if room.ServerType != "tshock" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Only TShock servers support plugins"))
		return
	}
	pluginsDir := getPluginsDir(roomID)
	disabledDir := filepath.Join(pluginsDir, "Disabled")
	if err := validatePluginDirectory(pluginsDir, true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to inspect plugin directory"))
		return
	}
	if *req.Enabled {
		srcPath := filepath.Join(disabledDir, pluginName)
		destPath := filepath.Join(pluginsDir, pluginName)
		if err := ensurePluginDirectory(disabledDir); err != nil {
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to create disabled plugin directory"))
			return
		}
		if _, err := os.Lstat(srcPath); os.IsNotExist(err) {
			c.JSON(http.StatusNotFound, models.ErrorResponse("Plugin not found in disabled directory"))
			return
		}
		if err := movePluginFile(srcPath, destPath); err != nil {
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to enable plugin"))
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Plugin enabled successfully"})
	} else {
		srcPath := filepath.Join(pluginsDir, pluginName)
		destPath := filepath.Join(disabledDir, pluginName)
		if _, err := os.Lstat(srcPath); os.IsNotExist(err) {
			c.JSON(http.StatusNotFound, models.ErrorResponse("Plugin not found in enabled directory"))
			return
		}
		if err := ensurePluginDirectory(disabledDir); err != nil {
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to create disabled plugin directory"))
			return
		}
		if err := movePluginFile(srcPath, destPath); err != nil {
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to disable plugin"))
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Plugin disabled successfully"})
	}
}
func getPluginsDir(roomID int) string {
	return filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock", "ServerPlugins")
}

func scanPluginsDir(dir string, enabled bool) ([]models.Plugin, error) {
	var plugins []models.Plugin
	if err := validatePluginDirectory(dir, true); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return plugins, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		pluginName, nameErr := validatePluginFileName(entry.Name())
		if nameErr != nil {
			continue
		}
		filePath := filepath.Join(dir, pluginName)
		if pathErr := validatePluginFilePath(dir, filePath, false); pathErr != nil {
			continue
		}
		fileInfo, err := entry.Info()
		if err != nil {
			continue
		}
		if !fileInfo.Mode().IsRegular() {
			continue
		}
		plugin := models.Plugin{
			Name:       entry.Name(),
			FilePath:   filePath,
			Size:       fileInfo.Size(),
			Enabled:    enabled,
			UploadTime: fileInfo.ModTime(),
		}
		plugins = append(plugins, plugin)
	}
	return plugins, nil
}
func moveFile(src, dest string) error {
	return movePluginFile(src, dest)
}
func GetPluginStore(c *gin.Context) {
	forceRefresh := c.Query("refresh") == "true"
	if !forceRefresh {
		plugins, fromCache := getPluginStoreFromCache()
		if fromCache {
			fmt.Printf("[Plugin Store] Serving from cache (%d plugins)\n", len(plugins))
			c.JSON(http.StatusOK, gin.H{
				"plugins":   plugins,
				"total":     len(plugins),
				"fromCache": true,
				"cacheTime": pluginStoreCacheTime.Format(time.RFC3339),
			})
			return
		}
	}
	fmt.Println("[Plugin Store] Fetching plugin store from GitHub...")
	plugins, err := fetchPluginStoreFromGitHub()
	if err != nil {
		fmt.Printf("[Plugin Store] Failed to fetch from GitHub: %v\n", err)
		pluginStoreCacheMutex.RLock()
		if len(pluginStoreCache) > 0 {
			plugins := pluginStoreCache
			pluginStoreCacheMutex.RUnlock()
			fmt.Printf("[Plugin Store] Using stale cache as fallback (%d plugins)\n", len(plugins))
			c.JSON(http.StatusOK, gin.H{
				"plugins":   plugins,
				"total":     len(plugins),
				"fromCache": true,
				"stale":     true,
				"cacheTime": pluginStoreCacheTime.Format(time.RFC3339),
				"warning":   "Using cached data due to network issues",
			})
			return
		}
		pluginStoreCacheMutex.RUnlock()
		errorMsg := fmt.Sprintf("Failed to fetch plugin store: %v", err)
		fmt.Printf("[Plugin Store] Returning error to client: %s\n", errorMsg)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":      "Failed to fetch plugin store",
			"details":    errorMsg,
			"suggestion": "Please check your network connection or try again later. The plugin store data is fetched from GitHub.",
		})
		return
	}
	updatePluginStoreCache(plugins)
	fmt.Printf("[Plugin Store] Successfully loaded %d plugins from GitHub\n", len(plugins))
	c.JSON(http.StatusOK, gin.H{
		"plugins":   plugins,
		"total":     len(plugins),
		"fromCache": false,
		"cacheTime": pluginStoreCacheTime.Format(time.RFC3339),
	})
}
func InstallPluginFromStore(c *gin.Context) {
	roomIDStr := c.Param("id")
	roomID, err := strconv.Atoi(roomIDStr)
	if err != nil || roomID <= 0 {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Invalid room ID"))
		return
	}
	pluginID := c.Param("pluginId")
	if pluginID == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Plugin ID is required"))
		return
	}
	// Hold the room mutation lock for the initial validation and progress
	// publication. The async downloader re-checks the room under the same lock
	// before copying, so DELETE can safely proceed after this short section.
	unlock := lockRoomMutation(roomID)
	defer unlock()
	if roomStorage == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Room storage is not initialized"))
		return
	}
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("Failed to read room"))
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("Room not found"))
		return
	}
	if room.ServerType != "tshock" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("Only TShock servers support plugins"))
		return
	}
	now := time.Now()
	progressID := fmt.Sprintf("%d-%d-%d", roomID, now.UnixNano(), progressSequence.Add(1))
	progress := &models.DownloadProgress{
		ID:         progressID,
		PluginName: pluginID,
		Status:     "downloading",
		Progress:   0,
		Message:    "Starting download...",
		StartTime:  now,
		UpdatedAt:  now,
	}
	progressMutex.Lock()
	downloadProgress[progressID] = progress
	progressMutex.Unlock()
	unlock()
	go func() {
		defer func() {
			time.Sleep(5 * time.Minute)
			progressMutex.Lock()
			delete(downloadProgress, progressID)
			progressMutex.Unlock()
		}()
		if err := downloadAndInstallPlugin(roomID, pluginID, progress); err != nil {
			setPluginInstallProgress(progress, "failed", err.Error(), 0)
		} else {
			setPluginInstallProgress(progress, "completed", "Plugin installed successfully", 100)
		}
	}()
	c.JSON(http.StatusOK, gin.H{
		"message":    "Plugin installation started",
		"progressId": progressID,
	})
}
func GetPluginInstallProgress(c *gin.Context) {
	progressID := c.Param("progressId")
	progress, exists := snapshotPluginInstallProgress(progressID)
	if !exists {
		c.JSON(http.StatusNotFound, models.ErrorResponse("Progress not found"))
		return
	}
	c.JSON(http.StatusOK, progress)
}

func setPluginInstallProgress(progress *models.DownloadProgress, status, message string, value int) {
	if progress == nil {
		return
	}
	progressMutex.Lock()
	if status != "" {
		progress.Status = status
	}
	progress.Message = message
	progress.Progress = value
	progress.UpdatedAt = time.Now()
	progressMutex.Unlock()
}

func updatePluginInstallProgress(progress *models.DownloadProgress, message string, value int) {
	setPluginInstallProgress(progress, "", message, value)
}

func updatePluginInstallProgressMessage(progress *models.DownloadProgress, message string) {
	if progress == nil {
		return
	}
	progressMutex.Lock()
	progress.Message = message
	progress.UpdatedAt = time.Now()
	progressMutex.Unlock()
}

func updatePluginInstallProgressValue(progress *models.DownloadProgress, value int) {
	if progress == nil {
		return
	}
	progressMutex.Lock()
	progress.Progress = value
	progress.UpdatedAt = time.Now()
	progressMutex.Unlock()
}

func snapshotPluginInstallProgress(progressID string) (models.DownloadProgress, bool) {
	progressMutex.RLock()
	defer progressMutex.RUnlock()
	progress, exists := downloadProgress[progressID]
	if !exists || progress == nil {
		return models.DownloadProgress{}, false
	}
	return *progress, true
}

func downloadAndInstallPlugin(roomID int, pluginID string, progress *models.DownloadProgress) error {
	cacheDir := filepath.Join(config.DataDir, PluginsCacheDir)
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		return fmt.Errorf("failed to create plugin cache directory: %v", err)
	}
	zipPath := filepath.Join(cacheDir, "Plugins.zip")
	extractDir, err := os.MkdirTemp(cacheDir, "plugin-extract-")
	if err != nil {
		return fmt.Errorf("failed to create temporary extraction directory: %v", err)
	}
	defer os.RemoveAll(extractDir)
	needDownload := true
	if fileInfo, err := os.Stat(zipPath); err == nil {
		if time.Since(fileInfo.ModTime()) < 24*time.Hour {
			needDownload = false
			updatePluginInstallProgress(progress, "Using cached plugin package...", 30)
		}
	}
	if needDownload {
		updatePluginInstallProgress(progress, "Downloading plugin package...", 10)
		cfg := config.Load()
		downloadURLs := buildPluginZipURLs(cfg)
		if err := downloadPluginPackage(downloadURLs, zipPath, progress); err != nil {
			return fmt.Errorf("failed to download plugin package: %v", err)
		}
		updatePluginInstallProgress(progress, "Plugin package downloaded", 50)
	}
	updatePluginInstallProgress(progress, "Extracting plugin package...", 60)
	if err := extractZip(zipPath, extractDir); err != nil {
		return fmt.Errorf("failed to extract plugin package: %v", err)
	}
	updatePluginInstallProgress(progress, "Installing plugin...", 80)
	srcPath, err := findPluginDLL(extractDir, pluginID)
	if err != nil {
		return err
	}
	if err := validatePluginFileForCurrentTShock(srcPath); err != nil {
		return err
	}
	if err := publishDownloadedRoomPlugin(roomID, srcPath); err != nil {
		return err
	}
	updatePluginInstallProgress(progress, "Plugin installed successfully", 100)
	return nil
}

var copyDownloadedRoomPlugin = atomicCopyPluginFile

func publishDownloadedRoomPlugin(roomID int, srcPath string) error {
	pluginDLL, err := validatePluginFileName(filepath.Base(srcPath))
	if err != nil {
		return fmt.Errorf("downloaded plugin path is not a valid DLL: %s", srcPath)
	}
	sourceInfo, err := validateRegularPluginSource(srcPath)
	if err != nil {
		return fmt.Errorf("failed to inspect downloaded plugin: %v", err)
	}
	if sourceInfo.Mode()&os.ModeSymlink != 0 || !sourceInfo.Mode().IsRegular() {
		return fmt.Errorf("downloaded plugin is not a regular file: %s", srcPath)
	}
	unlock, lockErr := acquireRoomMutation(roomID)
	if lockErr != nil {
		return fmt.Errorf("failed to acquire room mutation lock: %w", lockErr)
	}
	defer unlock()
	if roomStorage == nil {
		return fmt.Errorf("room storage is unavailable")
	}
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		return fmt.Errorf("failed to read room before publishing plugin: %v", err)
	}
	if room == nil {
		return fmt.Errorf("room %d was deleted before plugin publication", roomID)
	}
	if room.ServerType != "tshock" {
		return fmt.Errorf("room %d no longer supports TShock plugins", roomID)
	}
	pluginsDir := getPluginsDir(roomID)
	if err := ensurePluginDirectory(pluginsDir); err != nil {
		return fmt.Errorf("failed to create room plugin directory: %v", err)
	}
	destPath := filepath.Join(pluginsDir, pluginDLL)
	if err := copyDownloadedRoomPlugin(srcPath, destPath); err != nil {
		return fmt.Errorf("failed to install plugin: %v", err)
	}
	return nil
}

func downloadPluginPackage(urls []string, destPath string, progress *models.DownloadProgress) error {
	var lastErr error
	for index, downloadURL := range urls {
		for attempt := 1; attempt <= pluginDownloadAttemptsPerURL; attempt++ {
			fmt.Printf("[Plugin Install] Downloading from %d/%d (attempt %d/%d): %s\n",
				index+1, len(urls), attempt, pluginDownloadAttemptsPerURL, downloadURL)
			updatePluginInstallProgressMessage(progress, fmt.Sprintf("Downloading plugin package (attempt %d/%d)...", attempt, pluginDownloadAttemptsPerURL))
			if err := downloadPluginFileWithProgress(downloadURL, destPath, progress); err == nil {
				return nil
			} else {
				lastErr = err
				_ = os.Remove(destPath)
				if attempt < pluginDownloadAttemptsPerURL {
					delay := pluginDownloadRetryDelay(attempt)
					updatePluginInstallProgressMessage(progress, fmt.Sprintf("下载插件包失败，%s后重试...", delay.Round(time.Second)))
					fmt.Printf("[Plugin Install] Download failed: %v; retrying in %s\n", err, delay)
					time.Sleep(delay)
				}
			}
		}
	}
	if lastErr == nil {
		return fmt.Errorf("plugin package has no configured download URL")
	}
	return lastErr
}

func findPluginDLL(extractDir, pluginID string) (string, error) {
	wanted := strings.TrimSpace(filepath.Base(pluginID))
	if strings.EqualFold(filepath.Ext(wanted), ".dll") {
		wanted = strings.TrimSuffix(wanted, filepath.Ext(wanted))
	}
	if wanted == "" {
		return "", fmt.Errorf("plugin ID is empty")
	}
	wanted += ".dll"

	var found string
	err := filepath.Walk(extractDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.EqualFold(info.Name(), wanted) {
			found = path
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("failed to scan plugin package: %v", err)
	}
	if found == "" {
		return "", fmt.Errorf("plugin %s not found in package", pluginID)
	}
	return found, nil
}
func downloadPluginFileWithProgress(url, destPath string, progress *models.DownloadProgress) error {
	client := &http.Client{
		Timeout: 5 * time.Minute,
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("User-Agent", "Terraria-Panel/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: failed to download file", resp.StatusCode)
	}
	out, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("failed to create file: %v", err)
	}
	defer out.Close()
	fileSize := resp.ContentLength
	reader := &progressReader{
		reader:       resp.Body,
		total:        fileSize,
		progress:     progress,
		baseProgress: 10,
		maxProgress:  50,
	}
	bytesWritten, err := io.Copy(out, reader)
	if err != nil {
		return fmt.Errorf("failed to write file: %v", err)
	}
	if fileSize > 0 && bytesWritten != fileSize {
		return fmt.Errorf("incomplete plugin package: received %d of %d bytes", bytesWritten, fileSize)
	}
	return nil
}

type progressReader struct {
	reader       io.Reader
	total        int64
	current      int64
	progress     *models.DownloadProgress
	baseProgress int
	maxProgress  int
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.reader.Read(p)
	pr.current += int64(n)
	if pr.total > 0 {
		percentage := float64(pr.current) / float64(pr.total)
		updatePluginInstallProgressValue(pr.progress, pr.baseProgress+int(percentage*float64(pr.maxProgress-pr.baseProgress)))
	}
	return n, err
}
func extractZip(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	os.MkdirAll(destDir, 0755)
	for _, f := range r.File {
		fpath := filepath.Join(destDir, f.Name)
		if !strings.HasPrefix(fpath, filepath.Clean(destDir)+string(os.PathSeparator)) {
			return fmt.Errorf("illegal file path: %s", fpath)
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(fpath, os.ModePerm)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(fpath), os.ModePerm); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		outFile, err := os.Create(fpath)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
func getPluginStoreFromCache() ([]models.PluginStoreItem, bool) {
	pluginStoreCacheMutex.RLock()
	defer pluginStoreCacheMutex.RUnlock()
	if len(pluginStoreCache) > 0 && time.Since(pluginStoreCacheTime) < PluginsCacheDuration {
		return pluginStoreCache, true
	}
	cacheDir := filepath.Join(config.DataDir, PluginsCacheDir)
	cacheFile := filepath.Join(cacheDir, PluginsCacheFile)
	data, err := os.ReadFile(cacheFile)
	if err != nil {
		return nil, false
	}
	var cacheData struct {
		Plugins   []models.PluginStoreItem `json:"plugins"`
		CacheTime time.Time                `json:"cacheTime"`
	}
	if err := json.Unmarshal(data, &cacheData); err != nil {
		return nil, false
	}
	if time.Since(cacheData.CacheTime) < PluginsCacheDuration {
		pluginStoreCacheMutex.RUnlock()
		pluginStoreCacheMutex.Lock()
		pluginStoreCache = cacheData.Plugins
		pluginStoreCacheTime = cacheData.CacheTime
		pluginStoreCacheMutex.Unlock()
		pluginStoreCacheMutex.RLock()
		return cacheData.Plugins, true
	}
	return nil, false
}
func fetchPluginStoreFromGitHub() ([]models.PluginStoreItem, error) {
	cfg := config.Load()
	urls := buildPluginStoreURLs(cfg)
	var lastErr error
	for i, url := range urls {
		fmt.Printf("[Plugin Store] Attempt %d/%d: Trying URL: %s\n", i+1, len(urls), url)
		plugins, err := fetchPluginStoreFromURL(url)
		if err == nil {
			fmt.Printf("[Plugin Store] Successfully fetched from: %s\n", url)
			return plugins, nil
		}
		fmt.Printf("[Plugin Store] Failed to fetch from %s: %v\n", url, err)
		lastErr = err
		if i < len(urls)-1 {
			time.Sleep(500 * time.Millisecond)
		}
	}
	return nil, fmt.Errorf("failed to fetch plugin store from all sources (tried %d URLs): %v", len(urls), lastErr)
}
func buildPluginStoreURLs(cfg *config.Config) []string {
	return utils.BuildDownloadURLs(
		PluginsJSONURLOriginal,
		cfg.UseGitHubMirror,
		cfg.GitHubMirrorURL,
		pluginMirrorAllowedRepos(cfg),
	)
}

func buildPluginZipURLs(cfg *config.Config) []string {
	return utils.BuildDownloadURLs(
		PluginsZipURLOriginal,
		cfg.UseGitHubMirror,
		cfg.GitHubMirrorURL,
		pluginMirrorAllowedRepos(cfg),
	)
}

func pluginMirrorAllowedRepos(cfg *config.Config) []string {
	repos := append([]string{}, cfg.GitHubMirrorAllowedRepos...)
	for _, repo := range repos {
		if strings.EqualFold(strings.TrimSpace(repo), "UnrealMultiple/TShockPlugin") {
			return repos
		}
	}
	return append(repos, "UnrealMultiple/TShockPlugin")
}
func fetchPluginStoreFromURL(url string) ([]models.PluginStoreItem, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("User-Agent", "Terraria-Panel/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		bodyPreview := string(bodyBytes)
		if len(bodyPreview) > 200 {
			bodyPreview = bodyPreview[:200] + "..."
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, bodyPreview)
	}
	var plugins []models.PluginStoreItem
	if err := json.NewDecoder(resp.Body).Decode(&plugins); err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %v", err)
	}
	if len(plugins) == 0 {
		return nil, fmt.Errorf("empty plugin list received")
	}
	return plugins, nil
}
func updatePluginStoreCache(plugins []models.PluginStoreItem) {
	now := time.Now()
	pluginStoreCacheMutex.Lock()
	pluginStoreCache = plugins
	pluginStoreCacheTime = now
	pluginStoreCacheMutex.Unlock()
	cacheDir := filepath.Join(config.DataDir, PluginsCacheDir)
	os.MkdirAll(cacheDir, 0755)
	cacheFile := filepath.Join(cacheDir, PluginsCacheFile)
	cacheData := struct {
		Plugins   []models.PluginStoreItem `json:"plugins"`
		CacheTime time.Time                `json:"cacheTime"`
	}{
		Plugins:   plugins,
		CacheTime: now,
	}
	data, err := json.MarshalIndent(cacheData, "", "  ")
	if err != nil {
		fmt.Printf("[Plugin Store] Failed to marshal cache data: %v\n", err)
		return
	}
	if err := os.WriteFile(cacheFile, data, 0644); err != nil {
		fmt.Printf("[Plugin Store] Failed to write cache file: %v\n", err)
		return
	}
	fmt.Printf("[Plugin Store] Cache updated successfully (%d plugins)\n", len(plugins))
}
