package scheduler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/services"
	"terraria-panel/storage"
	"terraria-panel/utils"
)

func computeBackupFileSHA256(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func parseBackupCreatedAt(value string) time.Time {
	parsedTime, err := time.ParseInLocation("2006-01-02 15:04:05", value, time.Local)
	if err != nil {
		return time.Now()
	}
	return parsedTime
}

func buildBackupRecord(summary utils.BackupSummary, localPath string, note string, remoteEnabled bool) *models.BackupRecord {
	uploadStatus := "local_only"
	if remoteEnabled {
		uploadStatus = "pending"
	}

	return &models.BackupRecord{
		ID:             summary.ID,
		FileName:       summary.Name,
		RoomID:         summary.RoomID,
		RoomName:       summary.RoomName,
		ServerType:     summary.ServerType,
		WorldFile:      summary.WorldFile,
		BackupType:     summary.Type,
		Note:           note,
		LocalPath:      localPath,
		FileSize:       summary.Size,
		ChecksumSHA256: summary.ChecksumSHA256,
		StorageType:    "local",
		UploadStatus:   uploadStatus,
		CreatedAt:      parseBackupCreatedAt(summary.CreatedAt),
		UpdatedAt:      time.Now(),
	}
}

func syncScheduledBackupRecord(record *models.BackupRecord, recordStorage storage.BackupRecordStorage) {
	if record == nil || recordStorage == nil {
		return
	}

	remoteService, err := services.NewBackupRemoteService(config.Load())
	if err != nil {
		log.Printf("[BackupHandler] Remote backup service init failed: %v", err)
		_ = recordStorage.UpdateRemoteState(record.ID, record.StorageType, "failed", err.Error(), record.RemoteBucket, record.RemoteKey, record.RemoteETag, record.RemoteURL, record.UploadedAt)
		return
	}
	if !remoteService.Enabled() {
		return
	}

	result, err := remoteService.SyncBackup(context.Background(), record)
	if err != nil {
		log.Printf("[BackupHandler] Remote backup sync failed for %s: %v", record.ID, err)
		_ = recordStorage.UpdateRemoteState(record.ID, record.StorageType, "failed", err.Error(), record.RemoteBucket, record.RemoteKey, record.RemoteETag, record.RemoteURL, record.UploadedAt)
		return
	}

	if err := recordStorage.UpdateRemoteState(record.ID, result.StorageType, "uploaded", "", result.Bucket, result.Key, result.ETag, result.RemoteURL, &result.UploadedAt); err != nil {
		log.Printf("[BackupHandler] Failed to persist remote backup sync result for %s: %v", record.ID, err)
	}
}

type BackupHandlerImpl struct {
	roomStorage          storage.RoomStorage
	now                  func() time.Time
	createArchive        func(string, string, utils.BackupManifest) error
	inspectArchive       func(string) (utils.BackupSummary, *utils.BackupManifest, error)
	checksumFile         func(string) (string, error)
	renameFile           func(string, string) error
	recordStorageFactory func() storage.BackupRecordStorage
	remoteEnabled        func() bool
	syncRemote           func(*models.BackupRecord, storage.BackupRecordStorage)
}

func NewBackupHandler(roomStorage storage.RoomStorage) BackupHandler {
	return &BackupHandlerImpl{
		roomStorage:    roomStorage,
		now:            time.Now,
		createArchive:  utils.CreateBackupArchive,
		inspectArchive: utils.InspectBackupArchive,
		checksumFile:   computeBackupFileSHA256,
		renameFile:     os.Rename,
		recordStorageFactory: func() storage.BackupRecordStorage {
			if db.DB == nil {
				return nil
			}
			return storage.NewSQLiteBackupRecordStorage(db.DB)
		},
		remoteEnabled: func() bool { return config.Load().BackupRemoteEnabled },
		syncRemote:    syncScheduledBackupRecord,
	}
}

var backupPublicationSequence uint64

func nextBackupPublicationPath(backupDir string, requestedName string, recordStorage storage.BackupRecordStorage) (string, string, error) {
	extension := filepath.Ext(requestedName)
	baseName := strings.TrimSuffix(requestedName, extension)
	for {
		// Mutations share the room coordinator so commands and log handling can
		// run concurrently. A process-wide sequence makes same-second backup
		// publication names unique without widening that coordinator into an
		// unnecessarily exclusive lock.
		sequence := atomic.AddUint64(&backupPublicationSequence, 1)
		name := fmt.Sprintf("%s-%d%s", baseName, sequence, extension)
		path := filepath.Join(backupDir, name)
		_, err := os.Lstat(path)
		switch {
		case os.IsNotExist(err):
			if recordStorage == nil {
				return "", "", fmt.Errorf("backup record storage is unavailable")
			}
			existing, lookupErr := recordStorage.GetByID(strings.TrimSuffix(name, extension))
			if lookupErr != nil {
				return "", "", fmt.Errorf("failed to inspect backup record collision: %w", lookupErr)
			}
			if existing == nil {
				return name, path, nil
			}
		case err != nil:
			return "", "", fmt.Errorf("failed to inspect backup publication path: %w", err)
		}
	}
}

func removeBackupArtifact(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func rollbackFailedBackup(recordStorage storage.BackupRecordStorage, recordID string, finalPath string, tempPath string, cause error) error {
	rollbackErrors := []error{cause}
	if recordStorage != nil && recordID != "" {
		if err := recordStorage.Delete(recordID); err != nil {
			rollbackErrors = append(rollbackErrors, fmt.Errorf("failed to remove backup record %s: %w", recordID, err))
		}
	}
	if err := removeBackupArtifact(finalPath); err != nil {
		rollbackErrors = append(rollbackErrors, fmt.Errorf("failed to remove unpublished backup %s: %w", finalPath, err))
	}
	if err := removeBackupArtifact(tempPath); err != nil {
		rollbackErrors = append(rollbackErrors, fmt.Errorf("failed to remove temporary backup %s: %w", tempPath, err))
	}
	return errors.Join(rollbackErrors...)
}

func (h *BackupHandlerImpl) CreateBackup(roomID int, backupType string, note string) error {
	log.Printf("[BackupHandler] Creating backup for room %d...", roomID)
	if h == nil || h.roomStorage == nil {
		return fmt.Errorf("room storage is unavailable")
	}

	unlock, lockErr := roomcoord.AcquireMutation(roomID)
	if lockErr != nil {
		return fmt.Errorf("failed to acquire room mutation lock: %w", lockErr)
	}
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()

	room, err := h.roomStorage.GetByID(roomID)
	if err != nil {
		return fmt.Errorf("failed to get room: %w", err)
	}
	if room == nil {
		return fmt.Errorf("room %d not found", roomID)
	}
	if err := os.MkdirAll(config.BackupDir, 0755); err != nil {
		return fmt.Errorf("failed to create backup directory: %w", err)
	}

	createdAt := h.now()
	tempFile, err := os.CreateTemp(config.BackupDir, fmt.Sprintf(".room-%d-backup-*.zip.tmp", room.ID))
	if err != nil {
		return fmt.Errorf("failed to create temporary backup file: %w", err)
	}
	tempPath := tempFile.Name()
	if err := tempFile.Close(); err != nil {
		return rollbackFailedBackup(nil, "", "", tempPath, fmt.Errorf("failed to close temporary backup file: %w", err))
	}

	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	manifest := utils.NewBackupManifest(room.ID, room.Name, room.ServerType, room.WorldFile, backupType, note, createdAt)
	if err := h.createArchive(tempPath, roomDir, manifest); err != nil {
		return rollbackFailedBackup(nil, "", "", tempPath, fmt.Errorf("failed to create ZIP file: %w", err))
	}

	summary, _, err := h.inspectArchive(tempPath)
	if err != nil {
		return rollbackFailedBackup(nil, "", "", tempPath, fmt.Errorf("temporary backup inspect failed: %w", err))
	}

	checksum, err := h.checksumFile(tempPath)
	if err != nil {
		return rollbackFailedBackup(nil, "", "", tempPath, fmt.Errorf("temporary backup checksum failed: %w", err))
	}
	summary.ChecksumSHA256 = checksum

	recordStorage := h.recordStorageFactory()
	if recordStorage == nil {
		return rollbackFailedBackup(nil, "", "", tempPath, fmt.Errorf("backup record storage is unavailable"))
	}
	requestedName := utils.BuildBackupArchiveName(room.ID, room.Name, createdAt)
	zipName, zipPath, err := nextBackupPublicationPath(config.BackupDir, requestedName, recordStorage)
	if err != nil {
		return rollbackFailedBackup(nil, "", "", tempPath, err)
	}
	if err := h.renameFile(tempPath, zipPath); err != nil {
		// A failed rename can mean another writer won the destination race. Do
		// not remove zipPath here: it may be someone else's already-published
		// backup. The source temp file is still ours and is safe to clean up.
		return rollbackFailedBackup(nil, "", "", tempPath, fmt.Errorf("failed to publish backup atomically: %w", err))
	}
	tempPath = ""
	log.Printf("[BackupHandler] Published backup file: %s", zipName)

	summary.Name = zipName
	summary.ID = strings.TrimSuffix(zipName, filepath.Ext(zipName))
	remoteEnabled := h.remoteEnabled()
	record := buildBackupRecord(summary, zipPath, note, remoteEnabled)
	if err := recordStorage.Upsert(record); err != nil {
		return rollbackFailedBackup(recordStorage, record.ID, zipPath, "", fmt.Errorf("backup record persistence failed: %w", err))
	}

	locked = false
	unlock()
	if remoteEnabled {
		go h.syncRemote(record, recordStorage)
	}

	log.Printf("[BackupHandler] Backup created successfully: %s", zipName)
	return nil
}

type RestartHandlerImpl struct {
	roomStorage storage.RoomStorage
	restartRoom func(roomID int) error
}

// NewRestartHandler accepts an optional full restart lifecycle callback.
// Production wires this to the API's RestartRoom lifecycle so scheduled
// restarts perform the same stop cleanup, player-activity finalization,
// world/config/plugin preparation, and status transitions as manual restarts.
// The local command builder remains available for isolated callers and
// compatibility tests.
func NewRestartHandler(roomStorage storage.RoomStorage, restarters ...func(roomID int) error) RestartHandler {
	var restartRoom func(int) error
	if len(restarters) > 0 {
		restartRoom = restarters[0]
	}
	return &RestartHandlerImpl{roomStorage: roomStorage, restartRoom: restartRoom}
}

func restartRoomDirectory(roomID int) string {
	return filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID))
}

func restartConfigFile(roomID int, suffix string) (string, error) {
	configPath := filepath.Join(config.DataDir, "configs", fmt.Sprintf("room-%d-%s", roomID, suffix))
	if _, err := os.Stat(configPath); err == nil {
		return configPath, nil
	}
	fallback := filepath.Join(restartRoomDirectory(roomID), "config.txt")
	if _, err := os.Stat(fallback); err == nil {
		return fallback, nil
	}
	return "", fmt.Errorf("room configuration does not exist: %s", configPath)
}

func findRestartFile(root string, matches func(string) bool) (string, error) {
	preferred := make([]string, 0, 3)
	if strings.Contains(strings.ToLower(root), "vanilla") {
		preferred = []string{"TerrariaServer.exe", "TerrariaServer", "TerrariaServer.bin.x86_64"}
	} else {
		preferred = []string{"TShock.Server", "TShock.Server.exe", "TShock.Server.dll"}
	}
	for _, name := range preferred {
		path := filepath.Join(root, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() && matches(path) {
			return path, nil
		}
	}
	var found string
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() || found != "" || !matches(path) {
			return nil
		}
		found = path
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("no supported server binary found under %s", root)
	}
	return found, nil
}

func buildRestartCommand(room *models.Room) (string, []string, string, error) {
	if room == nil {
		return "", nil, "", fmt.Errorf("room is nil")
	}
	roomDir := restartRoomDirectory(room.ID)
	switch strings.ToLower(room.ServerType) {
	case "vanilla":
		serverDir := filepath.Join(config.ServersDir, "vanilla")
		serverBin, err := findRestartFile(serverDir, func(path string) bool {
			name := strings.ToLower(filepath.Base(path))
			if !strings.HasPrefix(name, "terrariaserver") || strings.HasSuffix(name, ".dll") {
				return false
			}
			if runtime.GOOS == "windows" {
				return strings.HasSuffix(name, ".exe")
			}
			return !strings.HasSuffix(name, ".exe")
		})
		if err != nil {
			return "", nil, "", err
		}
		configPath, err := restartConfigFile(room.ID, "config.txt")
		if err != nil {
			return "", nil, "", err
		}
		return serverBin, []string{"-config", configPath}, filepath.Dir(serverBin), nil

	case "tmodloader":
		tmodDir := filepath.Join(config.ServersDir, "tModLoader")
		dllPath := filepath.Join(tmodDir, "tModLoader.dll")
		if _, err := os.Stat(dllPath); err == nil {
			args := []string{
				dllPath,
				"-server",
				"-modpath", filepath.Join(roomDir, "Mods"),
				"-tmlsavedirectory", roomDir,
				"-port", strconv.Itoa(room.Port),
				"-maxplayers", strconv.Itoa(room.MaxPlayers),
				"-nosteam",
			}
			worldPath := filepath.Join(roomDir, "Worlds", room.WorldFile)
			if _, err := os.Stat(worldPath); err != nil {
				worldPath = filepath.Join(roomDir, room.WorldFile)
			}
			if _, err := os.Stat(worldPath); err == nil {
				args = append(args, "-world", worldPath, "-autocreate", "0")
			}
			if room.Password != "" {
				args = append(args, "-password", room.Password)
			}
			return "dotnet", args, tmodDir, nil
		}
		if runtime.GOOS == "windows" {
			batchPath := filepath.Join(tmodDir, "start-tModLoaderServer.bat")
			if _, err := os.Stat(batchPath); err == nil {
				return "cmd.exe", []string{"/c", batchPath}, tmodDir, nil
			}
		}
		return "", nil, "", fmt.Errorf("tModLoader server executable does not exist under %s", tmodDir)

	case "tshock":
		roomTShockDir := filepath.Join(roomDir, "tshock")
		serverDir := roomTShockDir
		serverPath, err := findRestartFile(serverDir, func(path string) bool {
			name := strings.ToLower(filepath.Base(path))
			switch name {
			case "tshock.server.dll":
				return true
			case "tshock.server.exe":
				return runtime.GOOS == "windows"
			case "tshock.server":
				return runtime.GOOS != "windows"
			default:
				return false
			}
		})
		if err != nil {
			serverDir = filepath.Join(config.ServersDir, "tshock")
			serverPath, err = findRestartFile(serverDir, func(path string) bool {
				name := strings.ToLower(filepath.Base(path))
				switch name {
				case "tshock.server.dll":
					return true
				case "tshock.server.exe":
					return runtime.GOOS == "windows"
				case "tshock.server":
					return runtime.GOOS != "windows"
				default:
					return false
				}
			})
		}
		if err != nil {
			return "", nil, "", err
		}
		configPath, err := restartConfigFile(room.ID, "tshock.properties")
		if err != nil {
			return "", nil, "", err
		}
		args := []string{
			"-lang", "7",
			"-config", configPath,
			"-configpath", roomTShockDir,
			"-worldpath", roomDir,
			"-port", strconv.Itoa(room.Port),
		}
		if strings.EqualFold(filepath.Ext(serverPath), ".dll") {
			return "dotnet", append([]string{serverPath}, args...), roomTShockDir, nil
		}
		return serverPath, args, roomTShockDir, nil
	default:
		return "", nil, "", fmt.Errorf("unsupported server type: %s", room.ServerType)
	}
}

func (h *RestartHandlerImpl) RestartRoom(roomID int) error {
	log.Printf("[RestartHandler] Restarting room %d...", roomID)
	if h == nil || h.roomStorage == nil {
		return fmt.Errorf("room storage is unavailable")
	}
	room, err := h.roomStorage.GetByID(roomID)
	if err != nil {
		return fmt.Errorf("failed to get room: %w", err)
	}
	if room == nil {
		return fmt.Errorf("room %d not found", roomID)
	}
	// The API callback owns the entire lifecycle. Returning through it before
	// touching the process map is essential: the HTTP restart path finalizes
	// active player sessions and clears preparing-state markers before starting
	// again. Resolve the room first so a callback cannot restart an unknown ID.
	if h.restartRoom == nil {
		return fmt.Errorf("restart lifecycle callback is unavailable")
	}
	if err := h.restartRoom(roomID); err != nil {
		return fmt.Errorf("failed to restart room through shared lifecycle: %w", err)
	}
	log.Printf("[RestartHandler] Room %d restarted through shared lifecycle", roomID)
	return nil
}

type CleanupBackupHandlerImpl struct {
	roomStorage storage.RoomStorage
}

func NewCleanupBackupHandler(roomStorage storage.RoomStorage) CleanupBackupHandler {
	return &CleanupBackupHandlerImpl{
		roomStorage: roomStorage,
	}
}
func (h *CleanupBackupHandlerImpl) CleanupOldBackups(roomID int, daysToKeep int) error {
	log.Printf("[CleanupBackupHandler] Cleaning up backups older than %d days for room %d...", daysToKeep, roomID)
	// A room-scoped cleanup is a mutation against the room's backup namespace.
	// Serialize it with DELETE/publication and re-read the room while holding
	// the shared mutation lock; otherwise a task queued before DELETE could
	// remove files after the room has already been removed or recreated.
	if roomID > 0 {
		if h == nil || h.roomStorage == nil {
			return fmt.Errorf("room storage is unavailable")
		}
		unlock, lockErr := roomcoord.AcquireMutation(roomID)
		if lockErr != nil {
			return fmt.Errorf("failed to acquire room mutation lock: %w", lockErr)
		}
		defer unlock()
		room, err := h.roomStorage.GetByID(roomID)
		if err != nil {
			return fmt.Errorf("failed to get room: %w", err)
		}
		if room == nil {
			return fmt.Errorf("room %d not found", roomID)
		}
	}
	backupDir := config.BackupDir
	if _, err := os.Stat(backupDir); os.IsNotExist(err) {
		log.Printf("[CleanupBackupHandler] Backup directory does not exist: %s", backupDir)
		return nil
	}
	cutoffTime := time.Now().AddDate(0, 0, -daysToKeep)
	files, err := os.ReadDir(backupDir)
	if err != nil {
		return fmt.Errorf("failed to read backup directory: %w", err)
	}
	deletedCount := 0
	for _, file := range files {
		if file.IsDir() {
			continue
		}
		fileName := file.Name()
		if !strings.HasSuffix(strings.ToLower(fileName), ".zip") {
			continue
		}
		if roomID > 0 && !strings.HasPrefix(fileName, fmt.Sprintf("room-%d_", roomID)) {
			continue
		}

		fileInfo, err := file.Info()
		if err != nil {
			log.Printf("[CleanupBackupHandler] Failed to stat backup file %s: %v", fileName, err)
			continue
		}
		if !fileInfo.ModTime().Before(cutoffTime) {
			continue
		}

		filePath := filepath.Join(backupDir, fileName)
		if err := os.Remove(filePath); err != nil {
			log.Printf("[CleanupBackupHandler] Failed to delete backup file %s: %v", filePath, err)
			continue
		}
		log.Printf("[CleanupBackupHandler] Deleted old backup: %s", fileName)
		deletedCount++
	}
	log.Printf("[CleanupBackupHandler] Cleanup completed. Deleted %d old backup files.", deletedCount)
	return nil
}

type CleanupLogHandlerImpl struct {
	roomStorage       storage.RoomStorage
	now               func() time.Time
	statFile          func(string) (os.FileInfo, error)
	removeFile        func(string) error
	roomProcessActive func(roomID int) bool
}

func NewCleanupLogHandler(roomStorage storage.RoomStorage) CleanupLogHandler {
	return &CleanupLogHandlerImpl{
		roomStorage:       roomStorage,
		now:               time.Now,
		statFile:          os.Stat,
		removeFile:        os.Remove,
		roomProcessActive: scheduledRoomProcessActive,
	}
}

// scheduledRoomProcessActive reports whether the room has a live server
// process registered in this panel.
func scheduledRoomProcessActive(roomID int) bool {
	process, exists := utils.GetProcess(roomID)
	return exists && process != nil && process.IsRunning()
}

// isScheduledRoomStatusActive mirrors the API's active room statuses.
func isScheduledRoomStatusActive(status string) bool {
	return status == "running" || status == "preparing"
}

func (h *CleanupLogHandlerImpl) CleanupOldLogs(roomID int, daysToKeep int) error {
	log.Printf("[CleanupLogHandler] Cleaning up logs older than %d days for room %d...", daysToKeep, roomID)
	now := time.Now
	statFile := os.Stat
	removeFile := os.Remove
	roomProcessActive := scheduledRoomProcessActive
	if h != nil {
		if h.now != nil {
			now = h.now
		}
		if h.statFile != nil {
			statFile = h.statFile
		}
		if h.removeFile != nil {
			removeFile = h.removeFile
		}
		if h.roomProcessActive != nil {
			roomProcessActive = h.roomProcessActive
		}
	}
	cutoffTime := now().AddDate(0, 0, -daysToKeep)
	var unlock func()
	if roomID > 0 {
		if h == nil || h.roomStorage == nil {
			return fmt.Errorf("room storage is unavailable")
		}
		var lockErr error
		unlock, lockErr = roomcoord.AcquireMutation(roomID)
		if lockErr != nil {
			return fmt.Errorf("failed to acquire room mutation lock: %w", lockErr)
		}
		defer unlock()
		room, err := h.roomStorage.GetByID(roomID)
		if err != nil {
			return fmt.Errorf("failed to get room: %w", err)
		}
		if room == nil {
			return fmt.Errorf("room %d not found", roomID)
		}
		// A running server writes to its room log through an open handle
		// (StartRoom creates the file, the process writer keeps it), so an old
		// mtime only means a quiet server. Unlinking that file would blind the
		// log monitor, console history and exit evidence until the next start,
		// which recreates the file anyway. Start and stop take the lifecycle
		// lock, so the mutation lock held here keeps this answer current.
		if isScheduledRoomStatusActive(room.Status) || roomProcessActive(roomID) {
			log.Printf("[CleanupLogHandler] Skipping room %d log: the room is running (status: %s)", roomID, room.Status)
			return nil
		}
	}

	logFile := config.PanelLogFile()
	logTarget := "panel"
	if roomID > 0 {
		logFile = config.RoomLogFile(roomID)
		logTarget = fmt.Sprintf("room %d", roomID)
	}

	fileInfo, err := statFile(logFile)
	if os.IsNotExist(err) {
		log.Printf("[CleanupLogHandler] %s log file does not exist: %s", logTarget, logFile)
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to stat log file: %w", err)
	}

	if !fileInfo.ModTime().Before(cutoffTime) {
		log.Printf("[CleanupLogHandler] %s log file is newer than cutoff: %s", logTarget, logFile)
		return nil
	}

	if err := removeFile(logFile); err != nil {
		return fmt.Errorf("failed to delete log file %s: %w", logFile, err)
	}

	log.Printf("[CleanupLogHandler] Deleted old %s log file: %s", logTarget, logFile)
	return nil
}

// ErrRoomNotRunning marks a broadcast or command a room refused because it is
// not running (it is stopped, starting or in an error state). A task for all
// rooms skips such a room instead of failing.
var ErrRoomNotRunning = errors.New("room is not running")

type roomNotRunningError struct {
	roomID int
	status string
}

func (e *roomNotRunningError) Error() string {
	return fmt.Sprintf("room %d is not running (status: %s)", e.roomID, e.status)
}

func (e *roomNotRunningError) Unwrap() error {
	return ErrRoomNotRunning
}

// ErrRoomNotFound marks a broadcast or command for a room that no longer
// exists, e.g. one deleted after a task for all rooms listed it. Such a task
// skips the room; an explicitly selected room still fails the run.
var ErrRoomNotFound = errors.New("room not found")

type roomNotFoundError struct {
	roomID int
}

func (e *roomNotFoundError) Error() string {
	return fmt.Sprintf("room %d not found", e.roomID)
}

func (e *roomNotFoundError) Unwrap() error {
	return ErrRoomNotFound
}

type BroadcastHandlerImpl struct {
	roomStorage storage.RoomStorage
}

func NewBroadcastHandler(roomStorage storage.RoomStorage) BroadcastHandler {
	return &BroadcastHandlerImpl{
		roomStorage: roomStorage,
	}
}
func (h *BroadcastHandlerImpl) SendBroadcast(roomID int, message string) error {
	log.Printf("[BroadcastHandler] Sending broadcast to room %d: %s", roomID, message)
	if strings.TrimSpace(message) == "" {
		return fmt.Errorf("broadcast message is empty")
	}
	if strings.ContainsAny(message, "\r\n\x00") {
		return fmt.Errorf("broadcast message contains a command separator")
	}
	if h == nil || h.roomStorage == nil {
		return fmt.Errorf("room storage is unavailable")
	}
	unlock, lockErr := roomcoord.AcquireMutation(roomID)
	if lockErr != nil {
		return fmt.Errorf("failed to acquire room mutation lock: %w", lockErr)
	}
	defer unlock()
	room, err := h.roomStorage.GetByID(roomID)
	if err != nil {
		return fmt.Errorf("failed to get room info: %w", err)
	}
	if room == nil {
		return &roomNotFoundError{roomID: roomID}
	}
	if room.Status != "running" {
		return &roomNotRunningError{roomID: roomID, status: room.Status}
	}
	process, exists := utils.GetProcess(roomID)
	if err := validateScheduledRoomProcessIdentity(room, process, exists); err != nil {
		return err
	}
	var command string
	switch room.ServerType {
	case "tshock":
		command = fmt.Sprintf("broadcast %s\n", message)
	case "vanilla", "tmodloader":
		command = fmt.Sprintf("say %s\n", message)
	default:
		return fmt.Errorf("unsupported server type: %s", room.ServerType)
	}
	if err := process.SendCommandContextForGeneration(context.Background(), room.ProcessGeneration, command); err != nil {
		return fmt.Errorf("failed to send broadcast command: %w", err)
	}
	log.Printf("[BroadcastHandler] Broadcast sent successfully to room %d", roomID)
	return nil
}

type CustomCommandHandlerImpl struct {
	roomStorage storage.RoomStorage
}

func NewCustomCommandHandler(roomStorage storage.RoomStorage) CustomCommandHandler {
	return &CustomCommandHandlerImpl{
		roomStorage: roomStorage,
	}
}
func (h *CustomCommandHandlerImpl) ExecuteCommand(roomID int, command string) error {
	log.Printf("[CustomCommandHandler] Executing command on room %d: %s", roomID, command)
	if strings.TrimSpace(command) == "" {
		return fmt.Errorf("command is empty")
	}
	if strings.ContainsAny(command, "\r\n\x00") {
		return fmt.Errorf("command contains a command separator")
	}
	if h == nil || h.roomStorage == nil {
		return fmt.Errorf("room storage is unavailable")
	}
	unlock, lockErr := roomcoord.AcquireMutation(roomID)
	if lockErr != nil {
		return fmt.Errorf("failed to acquire room mutation lock: %w", lockErr)
	}
	defer unlock()
	room, err := h.roomStorage.GetByID(roomID)
	if err != nil {
		return fmt.Errorf("failed to get room info: %w", err)
	}
	if room == nil {
		return &roomNotFoundError{roomID: roomID}
	}
	if room.Status != "running" {
		return &roomNotRunningError{roomID: roomID, status: room.Status}
	}
	process, exists := utils.GetProcess(roomID)
	if err := validateScheduledRoomProcessIdentity(room, process, exists); err != nil {
		return err
	}
	if !strings.HasSuffix(command, "\n") {
		command += "\n"
	}
	if err := process.SendCommandContextForGeneration(context.Background(), room.ProcessGeneration, command); err != nil {
		return fmt.Errorf("failed to send command: %w", err)
	}
	log.Printf("[CustomCommandHandler] Command executed successfully on room %d", roomID)
	return nil
}

// validateScheduledRoomProcessIdentity is the scheduler counterpart to the
// API runtime guard. A numeric PID is not an ownership proof: the OS can
// recycle it, and a stale room row can outlive the registry entry that created
// it. Require the persisted generation and the exact current registry object
// before sending any background command.
func validateScheduledRoomProcessIdentity(room *models.Room, process *utils.Process, exists bool) error {
	if room == nil || room.ID <= 0 {
		return fmt.Errorf("process identity mismatch for room %d", roomIDForScheduledCommand(room))
	}
	if !exists || process == nil || !process.IsRunning() {
		return fmt.Errorf("process not found for room %d", room.ID)
	}
	if !process.IsCurrent() || room.PID <= 0 || process.GetPID() != room.PID ||
		room.ProcessGeneration == 0 || process.Generation() == 0 ||
		process.Generation() != room.ProcessGeneration {
		return fmt.Errorf("process identity mismatch for room %d", room.ID)
	}
	return nil
}

func roomIDForScheduledCommand(room *models.Room) int {
	if room == nil {
		return 0
	}
	return room.ID
}
