package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"terraria-panel/models"
	"terraria-panel/storage"
)

type TaskExecutor struct {
	roomStorage          storage.RoomStorage
	taskStorage          storage.TaskStorage
	backupHandler        BackupHandler
	restartHandler       RestartHandler
	cleanupBackupHandler CleanupBackupHandler
	cleanupLogHandler    CleanupLogHandler
	broadcastHandler     BroadcastHandler
	customCommandHandler CustomCommandHandler
}
type BackupHandler interface {
	CreateBackup(roomID int, backupType string, note string) error
}
type RestartHandler interface {
	RestartRoom(roomID int) error
}
type CleanupBackupHandler interface {
	CleanupOldBackups(roomID int, daysToKeep int) error
}
type CleanupLogHandler interface {
	CleanupOldLogs(roomID int, daysToKeep int) error
}
type BroadcastHandler interface {
	SendBroadcast(roomID int, message string) error
}
type CustomCommandHandler interface {
	ExecuteCommand(roomID int, command string) error
}

func NewTaskExecutor(
	roomStorage storage.RoomStorage,
	taskStorage storage.TaskStorage,
	backupHandler BackupHandler,
	restartHandler RestartHandler,
	cleanupBackupHandler CleanupBackupHandler,
	cleanupLogHandler CleanupLogHandler,
	broadcastHandler BroadcastHandler,
	customCommandHandler CustomCommandHandler,
) *TaskExecutor {
	return &TaskExecutor{
		roomStorage:          roomStorage,
		taskStorage:          taskStorage,
		backupHandler:        backupHandler,
		restartHandler:       restartHandler,
		cleanupBackupHandler: cleanupBackupHandler,
		cleanupLogHandler:    cleanupLogHandler,
		broadcastHandler:     broadcastHandler,
		customCommandHandler: customCommandHandler,
	}
}
func (e *TaskExecutor) Execute(task *models.ScheduledTask) error {
	if e == nil {
		return fmt.Errorf("task executor is unavailable")
	}
	if task == nil {
		return fmt.Errorf("task is nil")
	}
	log.Printf("[Executor] Executing task %d (%s) of type %s", task.ID, task.Name, task.Type)
	var params map[string]interface{}
	if err := json.Unmarshal([]byte(task.Params), &params); err != nil {
		return fmt.Errorf("failed to parse task params: %w", err)
	}
	switch task.Type {
	case "backup":
		return e.executeBackup(params)
	case "restart":
		return e.executeRestart(params)
	case "cleanup_backup":
		return e.executeCleanupBackup(params)
	case "cleanup_log":
		return e.executeCleanupLog(params)
	case "broadcast":
		return e.executeBroadcast(params)
	case "custom_command":
		return e.executeCustomCommand(params)
	default:
		return fmt.Errorf("unknown task type: %s", task.Type)
	}
}
func (e *TaskExecutor) executeBackup(params map[string]interface{}) error {
	log.Println("[Executor] Executing backup task...")
	if e == nil {
		return fmt.Errorf("task executor is unavailable")
	}
	if e.backupHandler == nil {
		return fmt.Errorf("backup handler is unavailable")
	}
	backupType := "full"
	if bt, ok := params["backupType"].(string); ok {
		backupType = bt
	}
	note := ""
	if n, ok := params["note"].(string); ok {
		note = n
	}
	roomIDs, err := e.resolveTaskRoomIDs("backup", params)
	if err != nil {
		return err
	}
	for _, roomID := range roomIDs {
		log.Printf("[Executor] Backing up room %d...", roomID)
		if err := e.backupHandler.CreateBackup(roomID, backupType, note); err != nil {
			log.Printf("[Executor] Failed to backup room %d: %v", roomID, err)
			return fmt.Errorf("failed to backup room %d: %w", roomID, err)
		}
		log.Printf("[Executor] Room %d backed up successfully", roomID)
	}
	log.Printf("[Executor] Backup task completed, backed up %d rooms", len(roomIDs))
	return nil
}

// AllRoomsRoomID is the "all rooms" sentinel of a room selection: the schedule
// page sends roomIds:[0] when "全部房间" is chosen.
const AllRoomsRoomID = 0

// Stable codes for rejected room selections, shared with the task API.
const (
	TaskRoomIDsInvalidCode = "TASK_ROOM_IDS_INVALID"
	TaskRoomRequiredCode   = "TASK_ROOM_REQUIRED"
	TaskRoomNotFoundCode   = "TASK_ROOM_NOT_FOUND"
)

// TaskRoomSelectionError explains why a task's room selection was rejected.
// Message is user facing; it is also what a failed run records.
type TaskRoomSelectionError struct {
	Code    string
	Message string
}

func (e *TaskRoomSelectionError) Error() string {
	return e.Message
}

// TaskRoomSelection is the parsed target of a scheduled task: either All or a
// non-empty list of distinct positive room IDs.
type TaskRoomSelection struct {
	RoomIDs []int
	All     bool
}

// legacyAllRoomsTaskTypes are the types whose "all rooms" choice was stored
// without any room field by v1.5.5 and earlier schedule pages (they had no
// explicit sentinel). Those tasks keep meaning all rooms. The other types
// always required a room there, so a missing room stays an error for them.
var legacyAllRoomsTaskTypes = map[string]bool{
	"backup":         true,
	"cleanup_backup": true,
	"cleanup_log":    true,
}

// ParseTaskRoomSelection reads roomIds (or the scalar roomId stored by older
// releases) from task params. Only the explicit sentinel roomIds:[0] — and the
// legacy forms above — mean all rooms. Anything that is not a positive integer
// room ID is rejected instead of being dropped, so a bad value can never widen
// a task to every room.
func ParseTaskRoomSelection(taskType string, params map[string]interface{}) (TaskRoomSelection, error) {
	if raw, ok := params["roomIds"]; ok && raw != nil {
		return parseTaskRoomIDList(raw)
	}
	if raw, ok := params["roomId"]; ok && raw != nil {
		roomID, valid := parseBackupRoomID(raw)
		if !valid || roomID < 0 {
			return TaskRoomSelection{}, invalidTaskRoomID("roomId", raw)
		}
		if roomID > 0 {
			return TaskRoomSelection{RoomIDs: []int{roomID}}, nil
		}
		// roomId 0 is how older releases spelled "no room selected".
	}
	if legacyAllRoomsTaskTypes[taskType] {
		return TaskRoomSelection{All: true}, nil
	}
	return TaskRoomSelection{}, &TaskRoomSelectionError{
		Code:    TaskRoomRequiredCode,
		Message: "此任务类型必须选择目标房间（全部房间请使用 roomIds: [0]）",
	}
}

func parseTaskRoomIDList(raw interface{}) (TaskRoomSelection, error) {
	var values []interface{}
	switch typed := raw.(type) {
	case []interface{}:
		values = typed
	case []int:
		for _, value := range typed {
			values = append(values, value)
		}
	case []float64:
		for _, value := range typed {
			values = append(values, value)
		}
	default:
		// A bare value is read as a one-element list.
		values = []interface{}{typed}
	}
	if len(values) == 0 {
		return TaskRoomSelection{}, &TaskRoomSelectionError{
			Code:    TaskRoomIDsInvalidCode,
			Message: "roomIds 不能为空：请选择目标房间，全部房间请使用 [0]",
		}
	}

	seen := make(map[int]struct{}, len(values))
	roomIDs := make([]int, 0, len(values))
	all := false
	for _, value := range values {
		roomID, ok := parseBackupRoomID(value)
		if !ok || roomID < 0 {
			return TaskRoomSelection{}, invalidTaskRoomID("roomIds", value)
		}
		if roomID == AllRoomsRoomID {
			all = true
			continue
		}
		if _, exists := seen[roomID]; exists {
			continue
		}
		seen[roomID] = struct{}{}
		roomIDs = append(roomIDs, roomID)
	}
	if all && len(roomIDs) > 0 {
		return TaskRoomSelection{}, &TaskRoomSelectionError{
			Code:    TaskRoomIDsInvalidCode,
			Message: "roomIds 中的 0 表示全部房间，不能与具体房间同时选择",
		}
	}
	return TaskRoomSelection{RoomIDs: roomIDs, All: all}, nil
}

func invalidTaskRoomID(field string, value interface{}) error {
	described, err := json.Marshal(value)
	if err != nil {
		described = []byte(fmt.Sprintf("%v", value))
	}
	return &TaskRoomSelectionError{
		Code:    TaskRoomIDsInvalidCode,
		Message: fmt.Sprintf("%s 含有无效的房间 ID %s：房间 ID 必须是正整数，全部房间请使用 roomIds: [0]", field, described),
	}
}

// CheckTaskRoomsExist rejects room IDs that have no room, e.g. a room deleted
// after the task was saved. A storage failure is returned as a plain error.
func CheckTaskRoomsExist(roomStorage storage.RoomStorage, roomIDs []int) error {
	if len(roomIDs) == 0 {
		return nil
	}
	if roomStorage == nil {
		return fmt.Errorf("room storage is unavailable")
	}
	rooms, err := roomStorage.GetAll()
	if err != nil {
		return fmt.Errorf("failed to get rooms: %w", err)
	}
	existing := make(map[int]struct{}, len(rooms))
	for _, room := range rooms {
		existing[room.ID] = struct{}{}
	}
	missing := make([]string, 0)
	for _, roomID := range roomIDs {
		if _, ok := existing[roomID]; !ok {
			missing = append(missing, fmt.Sprintf("#%d", roomID))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return &TaskRoomSelectionError{
		Code:    TaskRoomNotFoundCode,
		Message: fmt.Sprintf("房间 %s 不存在（可能已被删除），请重新选择目标房间", strings.Join(missing, "、")),
	}
}

func parseBackupRoomID(raw interface{}) (int, bool) {
	switch value := raw.(type) {
	case int:
		return value, true
	case int64:
		return int(value), int64(int(value)) == value
	case float64:
		roomID := int(value)
		return roomID, float64(roomID) == value
	case json.Number:
		valueInt, err := value.Int64()
		return int(valueInt), err == nil && int64(int(valueInt)) == valueInt
	case string:
		valueInt, err := strconv.Atoi(strings.TrimSpace(value))
		return valueInt, err == nil
	default:
		return 0, false
	}
}
func (e *TaskExecutor) executeRestart(params map[string]interface{}) error {
	log.Println("[Executor] Executing restart task...")
	if e == nil {
		return fmt.Errorf("task executor is unavailable")
	}
	if e.restartHandler == nil {
		return fmt.Errorf("restart handler is unavailable")
	}
	roomIDs, err := e.resolveTaskRoomIDs("restart", params)
	if err != nil {
		return err
	}
	for _, roomID := range roomIDs {
		log.Printf("[Executor] Restarting room %d...", roomID)
		if err := e.restartHandler.RestartRoom(roomID); err != nil {
			return fmt.Errorf("failed to restart room %d: %w", roomID, err)
		}
		log.Printf("[Executor] Room %d restarted successfully", roomID)
	}
	return nil
}
func (e *TaskExecutor) executeCleanupBackup(params map[string]interface{}) error {
	log.Println("[Executor] Executing cleanup backup task...")
	if e == nil {
		return fmt.Errorf("task executor is unavailable")
	}
	if e.cleanupBackupHandler == nil {
		return fmt.Errorf("cleanup backup handler is unavailable")
	}
	daysToKeep := 7
	if days, ok := params["daysToKeep"].(float64); ok {
		daysToKeep = int(days)
	}
	selection, err := e.selectTaskRooms("cleanup_backup", params)
	if err != nil {
		return err
	}
	if selection.All {
		// Room 0 cleans the whole backup directory, including backups of
		// rooms that have since been deleted.
		log.Printf("[Executor] Cleaning up backups older than %d days for all rooms...", daysToKeep)
		if err := e.cleanupBackupHandler.CleanupOldBackups(0, daysToKeep); err != nil {
			return fmt.Errorf("failed to cleanup old backups: %w", err)
		}
		return nil
	}
	for _, roomID := range selection.RoomIDs {
		log.Printf("[Executor] Cleaning up backups older than %d days for room %d...", daysToKeep, roomID)
		if err := e.cleanupBackupHandler.CleanupOldBackups(roomID, daysToKeep); err != nil {
			return fmt.Errorf("failed to cleanup old backups for room %d: %w", roomID, err)
		}
	}
	log.Println("[Executor] Cleanup backup task completed successfully")
	return nil
}
func (e *TaskExecutor) executeCleanupLog(params map[string]interface{}) error {
	log.Println("[Executor] Executing cleanup log task...")
	if e == nil {
		return fmt.Errorf("task executor is unavailable")
	}
	if e.cleanupLogHandler == nil {
		return fmt.Errorf("cleanup log handler is unavailable")
	}
	daysToKeep := 7
	if days, ok := params["daysToKeep"].(float64); ok {
		daysToKeep = int(days)
	}
	selection, err := e.selectTaskRooms("cleanup_log", params)
	if err != nil {
		return err
	}
	roomIDs := selection.RoomIDs
	if selection.All {
		// "All rooms" covers the panel log too: the handler's roomID=0 is the
		// panel log, and each room log is cleaned on its own below. Resolve the
		// rooms first so a storage failure does not leave a half-done run.
		roomIDs, err = e.getAllRoomIDs()
		if err != nil {
			return fmt.Errorf("failed to get rooms: %w", err)
		}
		log.Printf("[Executor] Cleaning up panel logs older than %d days...", daysToKeep)
		if err := e.cleanupLogHandler.CleanupOldLogs(0, daysToKeep); err != nil {
			return fmt.Errorf("failed to cleanup panel logs: %w", err)
		}
	}
	for _, roomID := range roomIDs {
		log.Printf("[Executor] Cleaning up logs older than %d days for room %d...", daysToKeep, roomID)
		if err := e.cleanupLogHandler.CleanupOldLogs(roomID, daysToKeep); err != nil {
			return fmt.Errorf("failed to cleanup old logs for room %d: %w", roomID, err)
		}
	}
	log.Println("[Executor] Cleanup log task completed successfully")
	return nil
}
func (e *TaskExecutor) executeBroadcast(params map[string]interface{}) error {
	log.Println("[Executor] Executing broadcast task...")
	if e == nil {
		return fmt.Errorf("task executor is unavailable")
	}
	if e.broadcastHandler == nil {
		return fmt.Errorf("broadcast handler is unavailable")
	}
	message := ""
	if msg, ok := params["message"].(string); ok {
		message = msg
	}
	if message == "" {
		return fmt.Errorf("message is required for broadcast task")
	}
	selection, err := e.selectTaskRooms("broadcast", params)
	if err != nil {
		return err
	}
	roomIDs, err := e.selectedTaskRoomIDs("broadcast", selection)
	if err != nil {
		return err
	}
	if err := runRoomCommandTask("broadcast", selection.All, roomIDs, func(roomID int) error {
		log.Printf("[Executor] Sending broadcast to room %d: %s", roomID, message)
		if err := e.broadcastHandler.SendBroadcast(roomID, message); err != nil {
			return fmt.Errorf("failed to send broadcast to room %d: %w", roomID, err)
		}
		return nil
	}); err != nil {
		return err
	}
	log.Println("[Executor] Broadcast task completed successfully")
	return nil
}
func (e *TaskExecutor) executeCustomCommand(params map[string]interface{}) error {
	log.Println("[Executor] Executing custom command task...")
	if e == nil {
		return fmt.Errorf("task executor is unavailable")
	}
	if e.customCommandHandler == nil {
		return fmt.Errorf("custom command handler is unavailable")
	}
	command := ""
	if cmd, ok := params["command"].(string); ok {
		command = cmd
	}
	if command == "" {
		return fmt.Errorf("command is required for custom command task")
	}
	selection, err := e.selectTaskRooms("custom_command", params)
	if err != nil {
		return err
	}
	roomIDs, err := e.selectedTaskRoomIDs("custom_command", selection)
	if err != nil {
		return err
	}
	if err := runRoomCommandTask("custom_command", selection.All, roomIDs, func(roomID int) error {
		log.Printf("[Executor] Executing command on room %d: %s", roomID, command)
		if err := e.customCommandHandler.ExecuteCommand(roomID, command); err != nil {
			return fmt.Errorf("failed to execute command on room %d: %w", roomID, err)
		}
		return nil
	}); err != nil {
		return err
	}
	log.Println("[Executor] Custom command task completed successfully")
	return nil
}

// runRoomCommandTask sends a broadcast or console command to each room. An
// explicit selection stops at the first room that fails, so a selected room
// that is not running, or was deleted after the selection was checked, fails
// the run. "All rooms" means every room that can take it: a room that is not
// running has no console and is skipped (like a running room's log in a log
// cleanup), and so is a room deleted after the rooms were listed. A failure
// of one running room does not keep the command from the rooms after it. The
// run then fails with the failures of every room.
func runRoomCommandTask(taskType string, allRooms bool, roomIDs []int, run func(roomID int) error) error {
	var failures roomCommandErrors
	notRunning, deleted := 0, 0
	for _, roomID := range roomIDs {
		err := run(roomID)
		if err == nil {
			continue
		}
		if !allRooms {
			return err
		}
		switch {
		case errors.Is(err, ErrRoomNotRunning):
			log.Printf("[Executor] Skipping room %d for %s task: %v", roomID, taskType, err)
			notRunning++
			continue
		case errors.Is(err, ErrRoomNotFound):
			log.Printf("[Executor] Skipping room %d for %s task, deleted after the rooms were listed: %v", roomID, taskType, err)
			deleted++
			continue
		}
		log.Printf("[Executor] %s task: %v", taskType, err)
		failures = append(failures, err)
	}
	if allRooms {
		log.Printf("[Executor] %s task reached %d of %d rooms (%d not running, %d deleted, %d failed)",
			taskType, len(roomIDs)-notRunning-deleted-len(failures), len(roomIDs), notRunning, deleted, len(failures))
	}
	if len(failures) == 1 {
		return failures[0]
	}
	if len(failures) > 1 {
		return failures
	}
	return nil
}

// roomCommandErrors are the failures of several rooms in one run.
type roomCommandErrors []error

func (errs roomCommandErrors) Error() string {
	messages := make([]string, 0, len(errs))
	for _, err := range errs {
		messages = append(messages, err.Error())
	}
	return strings.Join(messages, "; ")
}

func (errs roomCommandErrors) Unwrap() []error {
	return errs
}

// selectTaskRooms parses a run's room selection and, for explicit rooms,
// checks they still exist, so a bad selection fails the run before any room
// is touched. The handlers check the room again under its mutation lock (and
// fail closed on their own when an isolated executor has no room storage).
func (e *TaskExecutor) selectTaskRooms(taskType string, params map[string]interface{}) (TaskRoomSelection, error) {
	if e == nil {
		return TaskRoomSelection{}, fmt.Errorf("task executor is unavailable")
	}
	selection, err := ParseTaskRoomSelection(taskType, params)
	if err != nil {
		return TaskRoomSelection{}, fmt.Errorf("invalid room selection for %s task: %w", taskType, err)
	}
	if selection.All || e.roomStorage == nil {
		return selection, nil
	}
	if err := CheckTaskRoomsExist(e.roomStorage, selection.RoomIDs); err != nil {
		var selectionErr *TaskRoomSelectionError
		if errors.As(err, &selectionErr) {
			return TaskRoomSelection{}, fmt.Errorf("invalid room selection for %s task: %w", taskType, err)
		}
		return TaskRoomSelection{}, err
	}
	return selection, nil
}

// resolveTaskRoomIDs returns the rooms a run targets; "all rooms" is resolved
// against storage at run time.
func (e *TaskExecutor) resolveTaskRoomIDs(taskType string, params map[string]interface{}) ([]int, error) {
	selection, err := e.selectTaskRooms(taskType, params)
	if err != nil {
		return nil, err
	}
	return e.selectedTaskRoomIDs(taskType, selection)
}

// selectedTaskRoomIDs returns the rooms of a parsed selection.
func (e *TaskExecutor) selectedTaskRoomIDs(taskType string, selection TaskRoomSelection) ([]int, error) {
	if !selection.All {
		return selection.RoomIDs, nil
	}
	log.Printf("[Executor] Resolving all rooms for %s task...", taskType)
	roomIDs, err := e.getAllRoomIDs()
	if err != nil {
		return nil, fmt.Errorf("failed to get rooms: %w", err)
	}
	return roomIDs, nil
}

func (e *TaskExecutor) getAllRoomIDs() ([]int, error) {
	if e == nil || e.roomStorage == nil {
		return nil, fmt.Errorf("room storage is unavailable")
	}
	rooms, err := e.roomStorage.GetAll()
	if err != nil {
		return nil, err
	}
	roomIDs := make([]int, 0, len(rooms))
	for _, room := range rooms {
		if room.ID > 0 {
			roomIDs = append(roomIDs, room.ID)
		}
	}
	return roomIDs, nil
}
