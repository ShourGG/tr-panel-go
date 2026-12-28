package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"terraria-panel/config"
	"terraria-panel/db"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
	"terraria-panel/storage"
	"terraria-panel/utils"
	"time"
)

var roomStorage storage.RoomStorage

// startRoomProcess is replaceable in contract tests so storage-failure
// rollback can be exercised with a controlled child process. Production uses
// the lease-aware registry implementation directly.
var startRoomProcess = utils.StartProcess

func SetRoomStorage(s storage.RoomStorage) {
	roomStorage = s
}

type WorldInfo struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Path   string `json:"path"`
}

type updateRoomRequest struct {
	Name       *string `json:"name"`
	ServerType *string `json:"serverType"`
	WorldFile  *string `json:"worldFile"`
	Port       *int    `json:"port"`
	MaxPlayers *int    `json:"maxPlayers"`
	Password   *string `json:"password"`
	ModProfile *string `json:"modProfile"`
	WorldSize  *string `json:"worldSize"`
	Difficulty *string `json:"difficulty"`
	EvilType   *string `json:"evilType"`
	Seed       *string `json:"seed"`
}

func GetWorldsForRoom(c *gin.Context) {
	serverType := c.Query("serverType")
	os.MkdirAll(config.SharedWorldsDir, 0755)
	worlds := listRoomWorldFiles(serverType)
	sort.Slice(worlds, func(i, j int) bool {
		return strings.ToLower(worlds[i].Name) < strings.ToLower(worlds[j].Name)
	})
	log.Printf("[INFO] 找到 %d 个可用世界文件（类型：%s）", len(worlds), serverType)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    worlds,
	})
}

func ImportWorld(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("请选择要导入的世界文件"))
		return
	}

	filename := filepath.Base(strings.TrimSpace(file.Filename))
	if filename == "" || filename == "." {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("文件名不合法"))
		return
	}
	// The name becomes the world name of the rooms using this world. A
	// multipart filename*= (RFC 2231) can carry any percent-encoded byte.
	if worldFileNameHasControlCharacters(filename) {
		respondInvalidWorldFileName(c, worldFileNameControlCharacterMessage, nil)
		return
	}

	ext := strings.ToLower(filepath.Ext(filename))
	if ext != ".wld" && ext != ".twld" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("仅支持导入 .wld 或 .twld 世界文件"))
		return
	}
	// Store the extension in lower case. A room's world name always ends in
	// ".wld"/".twld" (normalizeRoomWorldFile), and on a case-sensitive file
	// system an imported "Foo.WLD" would not be found under that name.
	filename = strings.TrimSuffix(filename, filepath.Ext(filename)) + ext
	// A world stored here must be deletable from the panel, so the name
	// follows DELETE /api/worlds/:filename's rule: ".wld" (no name in front of
	// the extension) and, on Linux, where filepath.Base keeps it, a backslash
	// were imported and listed but could not be deleted.
	if _, ok := sharedWorldDeleteName(filename); !ok {
		respondInvalidWorldFileName(c, worldFileNameInvalidMessage, nil)
		return
	}

	if err := os.MkdirAll(config.SharedWorldsDir, 0755); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建共享世界目录失败"))
		return
	}

	targetPath := filepath.Join(config.SharedWorldsDir, filename)
	if _, exists := findWorldFileInDir(config.SharedWorldsDir, filename); exists {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("同名世界文件已存在"))
		return
	}

	if err := c.SaveUploadedFile(file, targetPath); err != nil {
		log.Printf("[ERROR] 导入世界失败: %v", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("保存世界文件失败: "+err.Error()))
		return
	}

	log.Printf("[INFO] 世界导入成功: %s -> %s", filename, targetPath)
	c.JSON(http.StatusOK, models.Response{
		Success: true,
		Message: "世界导入成功",
		Data: gin.H{
			"name": filename,
			"path": targetPath,
		},
	})
}

func GetRooms(c *gin.Context) {
	roomStore := roomStorage
	if roomStore == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("房间存储未初始化"))
		return
	}
	rooms, err := roomStore.GetAll()
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取房间列表失败: "+err.Error()))
		return
	}
	for i := range rooms {
		syncRoomRuntimeState(&rooms[i])
	}

	playerCounts, err := getRoomOnlinePlayerCounts()
	if err != nil {
		log.Printf("[WARN] 读取房间在线人数失败: %v", err)
	} else {
		for i := range rooms {
			rooms[i].OnlinePlayers = playerCounts[rooms[i].ID]
		}
	}
	c.JSON(http.StatusOK, models.SuccessResponse(rooms))
}

// getRoomOnlinePlayerCounts counts the distinct players online in each room
// with the predicate shared by every online count (livePlayerPresenceSQL).
func getRoomOnlinePlayerCounts() (map[int]int, error) {
	return queryRoomOnlinePlayerCounts(db.DB)
}
func requireInstalledRoomServer(c *gin.Context, serverType string) bool {
	var name string
	switch serverType {
	case "vanilla":
		name = "Terraria 原版"
	case "tmodloader":
		name = "tModLoader"
	case "tshock":
		name = "TShock"
	default:
		c.JSON(http.StatusBadRequest, gin.H{
			"success":    false,
			"code":       "INVALID_SERVER_TYPE",
			"serverType": serverType,
			"message":    "请选择有效的服务端类型：原版、tModLoader 或 TShock",
		})
		return false
	}

	installed, _, unknown := inspectRoomServerInstallation(serverType)
	if unknown != "" {
		// The check could not decide (dotnet did not answer in time); the
		// server may well be installed, so this is a temporary failure.
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success":    false,
			"code":       "SERVER_CHECK_TIMEOUT",
			"serverType": serverType,
			"message":    unknown,
		})
		return false
	}
	if !installed {
		c.JSON(http.StatusConflict, gin.H{
			"success":    false,
			"code":       "SERVER_NOT_INSTALLED",
			"serverType": serverType,
			"message":    fmt.Sprintf("未检测到可用的 %s 服务端，请先在「游戏安装」中安装或修复", name),
		})
		return false
	}
	return true
}

func CreateRoom(c *gin.Context) {
	roomStore := roomStorage
	if roomStore == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("房间存储未初始化"))
		return
	}
	var room models.Room
	if err := c.ShouldBindJSON(&room); err != nil {
		fmt.Printf("[DEBUG] 创建房间参数绑定失败: %v\n", err)
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误: "+err.Error()))
		return
	}
	if !requireInstalledRoomServer(c, room.ServerType) {
		return
	}
	if paramErr := validateRoomParameters(&room, func(string) bool { return true }); paramErr != nil {
		respondInvalidRoomParameter(c, paramErr)
		return
	}
	fmt.Printf("[DEBUG] 创建房间请求: Name=%s, Type=%s, World=%s, Port=%d\n",
		room.Name, room.ServerType, room.WorldFile, room.Port)
	room.WorldFile = normalizeRoomWorldFile(room.ServerType, room.WorldFile)
	worldSource, validWorldSource := normalizeRoomWorldSource(room.WorldSource)
	if !validWorldSource {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("世界来源无效，只能是 new（新建世界）或 existing（使用已有世界）"))
		return
	}
	room.WorldSource = worldSource
	if room.WorldSource == roomWorldSourceNew {
		existingRooms, err := roomStore.GetAll()
		if err != nil {
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取房间列表失败: "+err.Error()))
			return
		}
		if source, conflict := findRoomWorldNameConflict(room.ServerType, room.WorldFile, existingRooms); conflict {
			worldName := strings.TrimSuffix(room.WorldFile, roomWorldExtension(room.ServerType))
			c.JSON(http.StatusConflict, gin.H{
				"success":   false,
				"code":      "WORLD_NAME_CONFLICT",
				"worldFile": room.WorldFile,
				"message": fmt.Sprintf("已存在同名世界「%s」（%s）。新建的世界不能与已有世界重名，请换一个世界名称；如需使用该世界，请选择「使用已有世界文件」",
					worldName, source),
			})
			return
		}
	}
	room.Status = "stopped"
	room.PID = 0
	if err := roomStore.Create(&room); err != nil {
		fmt.Printf("[DEBUG] 数据库创建失败: %v\n", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建失败: "+err.Error()))
		return
	}
	// A database implementation may reuse a numeric ID after deletion. Never
	// let a stopped generation's in-memory finalization decision leak into the
	// newly created room.
	if err := forgetRuntimeFinalization(room.ID); err != nil {
		// The room row is already committed, but a stale finalization marker could
		// still be loaded if this process restarts. Report the committed resource
		// together with an explicit retryable state instead of claiming a clean
		// creation.
		log.Printf("[WARN] 房间 %d 已创建，但旧 runtime marker 清理失败: %v", room.ID, err)
		c.JSON(http.StatusAccepted, gin.H{
			"success":        false,
			"status":         "pending",
			"code":           "ROOM_RUNTIME_FINALIZATION_CLEANUP_PENDING",
			"message":        "房间已创建，但旧运行收尾 marker 清理仍待重试",
			"roomId":         room.ID,
			"retryable":      true,
			"cleanupPending": true,
			"cleanupErr":     err.Error(),
			"data":           room,
		})
		return
	}
	fmt.Printf("[DEBUG] 房间创建成功: ID=%d\n", room.ID)
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		log.Printf("[ERROR] 创建房间目录失败: %v", err)
	} else {
		log.Printf("[INFO] 房间目录已创建: %s", roomDir)
	}
	c.JSON(http.StatusOK, models.Response{
		Success: true,
		Message: "房间创建成功",
		Data:    room,
	})
}
func UpdateRoom(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间ID"))
		return
	}
	roomStore := roomStorage
	if roomStore == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("房间存储未初始化"))
		return
	}
	unlock := lockRoomMutation(id)
	defer unlock()
	var req updateRoomRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误"))
		return
	}
	existingRoom, err := roomStore.GetByID(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取房间失败: "+err.Error()))
		return
	}
	if existingRoom == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("房间不存在"))
		return
	}
	if req.ServerType != nil && *req.ServerType != existingRoom.ServerType {
		if !requireInstalledRoomServer(c, *req.ServerType) {
			return
		}
	}
	updatedRoom := *existingRoom
	updatedRoom.ID = id
	if req.Name != nil {
		updatedRoom.Name = *req.Name
	}
	if req.ServerType != nil {
		updatedRoom.ServerType = *req.ServerType
	}
	if req.WorldFile != nil {
		updatedRoom.WorldFile = *req.WorldFile
	}
	if req.Port != nil {
		updatedRoom.Port = *req.Port
	}
	if req.MaxPlayers != nil {
		updatedRoom.MaxPlayers = *req.MaxPlayers
	}
	if req.Password != nil {
		updatedRoom.Password = *req.Password
	}
	if req.ModProfile != nil {
		updatedRoom.ModProfile = *req.ModProfile
	}
	if req.WorldSize != nil {
		updatedRoom.WorldSize = *req.WorldSize
	}
	if req.Difficulty != nil {
		updatedRoom.Difficulty = *req.Difficulty
	}
	if req.EvilType != nil {
		updatedRoom.EvilType = *req.EvilType
	}
	if req.Seed != nil {
		updatedRoom.Seed = *req.Seed
	}
	if paramErr := validateRoomParameters(&updatedRoom, func(field string) bool {
		return roomParameterChanged(existingRoom, &updatedRoom, field)
	}); paramErr != nil {
		respondInvalidRoomParameter(c, paramErr)
		return
	}
	updatedRoom.WorldFile = normalizeRoomWorldFile(updatedRoom.ServerType, updatedRoom.WorldFile)
	if err := roomStore.Update(&updatedRoom); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("更新失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, models.MessageResponse("房间更新成功"))
}

func removeGeneratedRoomConfigs(roomID int) {
	for _, path := range generatedRoomConfigPaths(roomID) {
		if err := os.Remove(path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			log.Printf("[WARN] 删除房间生成配置失败: %s: %v", path, err)
			continue
		}
		log.Printf("[INFO] 房间生成配置已删除: %s", path)
	}
}

func DeleteRoom(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间ID"))
		return
	}
	// Stop any generation-bound log reader before reserving the lifecycle
	// writer. The watcher may be waiting for the room mutation lock; waiting
	// for it here would invert the coordinator order and can deadlock DELETE.
	cancelAdminTokenWatcherAndWait(id, adminTokenWatcherQuiesceTimeout)
	// Capture the configured store for the whole transaction.  Besides making
	// the identity stable across asynchronous lifecycle work, this prevents a
	// concurrent test/hot-reload replacement from turning a later method call
	// into a nil-interface panic.
	roomStore := roomStorage
	if roomStore == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("房间存储未初始化"))
		return
	}
	// Lock order is namespace -> room lifecycle everywhere. Holding the shared
	// namespace for the complete DELETE prevents another panel's startup scan
	// from treating the not-yet-journaled payload or a manifest temp file as an
	// orphan while this transaction is being made durable.
	deletionNamespaceUnlock, namespaceErr := lockRoomDeletionNamespace()
	if namespaceErr != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "ROOM_DELETE_LOCK_FAILED",
			"message": namespaceErr.Error(),
		})
		return
	}
	defer deletionNamespaceUnlock()
	// Namespace is already held, so use the recovery-only lifecycle entry point
	// that skips the normal pending-journal callback. DELETE reconciles its own
	// earlier journals below while preserving namespace -> room lock order.
	unlock, lifecycleErr := roomcoord.AcquireLifecycleForRecovery(id)
	if lifecycleErr != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "ROOM_DELETE_LOCK_FAILED",
			"message": lifecycleErr.Error(),
		})
		return
	}
	defer unlock()
	room, err := roomStore.GetByID(id)
	if err != nil {
		log.Printf("[ERROR] 获取房间信息失败: %v", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("获取房间信息失败: "+err.Error()))
		return
	}
	if room == nil {
		// A room row may have been removed by an earlier committed DELETE while
		// its in-memory runtime finalization marker still exists.  Do not let a
		// later reuse of the numeric room ID inherit that stale decision.
		if cleanupErr := forgetRuntimeFinalization(id); cleanupErr != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success":        false,
				"code":           "ROOM_RUNTIME_FINALIZATION_CLEANUP_PENDING",
				"message":        "房间不存在，但旧运行收尾 marker 清理失败，请重试",
				"roomId":         id,
				"retryable":      true,
				"cleanupPending": true,
				"cleanupErr":     cleanupErr.Error(),
			})
			return
		}
		c.JSON(http.StatusNotFound, models.ErrorResponse("房间不存在"))
		return
	}
	if _, guardErr := guardUnregisteredRoomProcess(room); guardErr != nil {
		if respondUnregisteredRoomProcess(c, guardErr) {
			return
		}
		c.JSON(http.StatusConflict, models.ErrorResponse(guardErr.Error()))
		return
	}
	// The persisted PID probe and the registry lookup are separate operations.
	// Keep the inspected object so shutdown can verify the same identity again;
	// looking it up by room ID after this point would be vulnerable to a
	// naturally-exited process being replaced before StopProcess runs.
	registeredProcess, _, registryErr := inspectRoomRegistryProcess(room)
	if registryErr != nil {
		if respondUnregisteredRoomProcess(c, registryErr) {
			return
		}
		c.JSON(http.StatusConflict, models.ErrorResponse(registryErr.Error()))
		return
	}
	log.Printf("[INFO] 开始删除房间: ID=%d, Name=%s, Type=%s, World=%s",
		room.ID, room.Name, room.ServerType, room.WorldFile)
	if registeredProcess != nil {
		if registeredProcess.IsRunning() {
			log.Printf("[INFO] 停止房间进程: PID=%d", registeredProcess.GetPID())
		} else {
			log.Printf("[INFO] 清理已退出的房间进程记录: PID=%d", registeredProcess.GetPID())
		}
		if err := stopInspectedRoomProcess(id, registeredProcess); err != nil {
			log.Printf("[ERROR] 停止房间进程失败: %v", err)
			if respondRoomProcessIdentityChanged(c, id, registeredProcess, err) {
				return
			}
			c.JSON(http.StatusConflict, models.ErrorResponse("停止房间进程失败: "+err.Error()))
			return
		}
	}
	clearRoomPreparing(id)
	if err := persistRoomStoppedStateForStore(roomStore, room); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "ROOM_DELETE_STATUS_UPDATE_FAILED",
			"message": "服务器已停止，但无法保存停止状态，请重试删除",
		})
		return
	}
	if err := finalizeRoomPlayerActivityOnce(id, 0); err != nil {
		log.Printf("[ERROR] 房间 %d 玩家会话收尾失败: %v", id, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "ROOM_DELETE_PLAYER_FINALIZE_FAILED",
			"message": "服务器已停止，但玩家会话收尾失败，请重试删除",
		})
		return
	}
	previousDeletion, previousRollback, reconcileErr := reconcileExistingRoomDeletionTransactions(id)
	if reconcileErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"code":    "ROOM_DELETE_RECOVERY_REQUIRED",
			"message": "无法核验已有房间删除事务，请保留隔离目录并人工检查",
		})
		return
	}
	if previousDeletion != nil {
		if previousRollback.RestoreError != nil || previousRollback.JournalError != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"code":    "ROOM_DELETE_RECOVERY_REQUIRED",
				"message": "已有房间删除事务自动恢复不完整，请保留事务清单并人工检查",
				"data":    roomDeletionTrace(previousDeletion),
			})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success":        false,
			"code":           "ROOM_DELETE_PREVIOUS_CLEANUP_PENDING",
			"message":        "已有房间删除事务的数据已恢复，但事务垃圾仍待清理",
			"cleanupPending": true,
			"retryable":      true,
			"data":           roomDeletionTrace(previousDeletion),
		})
		return
	}

	deletion, err := newRoomDeletionTransactionLocked(id)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "ROOM_DELETE_STAGE_FAILED", "message": err.Error()})
		return
	}
	if err := stageRoomDeletionArtifacts(deletion, id); err != nil {
		rollback := deletion.rollback()
		if rollback.RestoreError != nil || rollback.JournalError != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"code":    "ROOM_DELETE_RECOVERY_REQUIRED",
				"message": "删除准备失败且房间数据自动恢复不完整，请保留事务清单并人工检查",
				"data":    roomDeletionTrace(deletion),
			})
			return
		}
		if rollback.CleanupError != nil {
			c.JSON(http.StatusConflict, gin.H{
				"success":        false,
				"code":           "ROOM_DELETE_STAGE_FAILED_CLEANUP_PENDING",
				"message":        "删除准备失败，房间数据已恢复，但删除事务垃圾仍待清理",
				"cleanupPending": true,
				"retryable":      true,
				"data":           roomDeletionTrace(deletion),
			})
			return
		}
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "ROOM_DELETE_STAGE_FAILED", "message": err.Error()})
		return
	}
	deleteErr := roomStore.Delete(id)
	remainingRoom, stateErr := roomStore.GetByID(id)
	if stateErr != nil {
		log.Printf("[ERROR] 删除房间记录后无法确认数据库状态: deleteErr=%v stateErr=%v", deleteErr, stateErr)
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success":   false,
			"code":      "ROOM_DELETE_STATE_UNKNOWN",
			"message":   "无法确认房间数据库删除状态，已保留事务清单，重启后会先自动恢复",
			"retryable": true,
			"data":      roomDeletionTrace(deletion),
		})
		return
	}
	if remainingRoom != nil {
		if deleteErr == nil {
			deleteErr = errors.New("房间删除操作返回成功但数据库记录仍存在")
		}
		log.Printf("[ERROR] 删除房间记录失败: %v", deleteErr)
		rollback := deletion.rollback()
		if rollback.RestoreError != nil || rollback.JournalError != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"code":    "ROOM_DELETE_RECOVERY_REQUIRED",
				"message": "数据库删除失败且房间数据自动恢复不完整，请保留事务清单并人工检查",
				"data":    roomDeletionTrace(deletion),
			})
			return
		}
		if rollback.CleanupError != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success":        false,
				"code":           "ROOM_DELETE_DATABASE_FAILED_CLEANUP_PENDING",
				"message":        "数据库删除失败，房间数据已恢复，但删除事务垃圾仍待清理",
				"cleanupPending": true,
				"retryable":      true,
				"data":           roomDeletionTrace(deletion),
			})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success":   false,
			"code":      "ROOM_DELETE_DATABASE_FAILED",
			"message":   "数据库删除失败，房间文件已恢复，请重试",
			"retryable": true,
		})
		return
	}
	if deleteErr != nil {
		log.Printf("[WARN] 房间删除返回错误但数据库已确认记录不存在，按已提交删除继续清理: %v", deleteErr)
	}
	if err := deletion.markDBCommitted(); err != nil {
		log.Printf("[WARN] 房间记录已删除，但无法记录清理阶段，保留事务供启动恢复: %s: %v", deletion.manifestPath, err)
		// The database deletion is committed even when the journal update is
		// temporarily unavailable. The old room generation must not remain
		// addressable through the in-memory finalization marker.
		markerErr := forgetRuntimeFinalization(id)
		payload := gin.H{
			"success":        false,
			"status":         "pending",
			"code":           "ROOM_DELETE_CLEANUP_PENDING",
			"message":        "房间数据库记录已删除，私有文件清理将在启动恢复阶段继续",
			"cleanupPending": true,
			"retryable":      true,
			"data":           roomDeletionTrace(deletion),
		}
		if markerErr != nil {
			log.Printf("[WARN] 房间 %d runtime marker 清理也失败，将继续保持 pending: %v", id, markerErr)
			payload["runtimeFinalizationCleanupPending"] = true
			payload["runtimeFinalizationCleanupErr"] = markerErr.Error()
		}
		c.JSON(http.StatusAccepted, payload)
		return
	}
	// The room row is gone. Quarantine purge may still be retried, but no
	// runtime reconciliation for this room can legitimately use the marker.
	markerErr := forgetRuntimeFinalization(id)
	if markerErr != nil {
		log.Printf("[WARN] 房间 %d 已删除，但 runtime marker 清理失败，将保持 cleanup pending: %v", id, markerErr)
	}
	if purgeErr := deletion.purge(); purgeErr != nil {
		log.Printf("[WARN] 房间记录已删除，但隔离 payload 清理失败，启动恢复会重试: journal=%s quarantine=%s error=%v", deletion.manifestPath, deletion.quarantine, purgeErr)
		payload := gin.H{
			"success":        false,
			"status":         "pending",
			"code":           "ROOM_DELETE_CLEANUP_PENDING",
			"message":        "房间数据库记录已删除，私有文件清理仍在等待重试",
			"cleanupPending": true,
			"retryable":      true,
			"data":           roomDeletionTrace(deletion),
		}
		if markerErr != nil {
			payload["runtimeFinalizationCleanupPending"] = true
			payload["runtimeFinalizationCleanupErr"] = markerErr.Error()
		}
		c.JSON(http.StatusAccepted, payload)
		return
	}
	if markerErr != nil {
		c.JSON(http.StatusAccepted, gin.H{
			"success":                           false,
			"status":                            "pending",
			"code":                              "ROOM_DELETE_CLEANUP_PENDING",
			"message":                           "房间数据库和文件已删除，但运行收尾 marker 清理仍待重试",
			"cleanupPending":                    true,
			"runtimeFinalizationCleanupPending": true,
			"runtimeFinalizationCleanupErr":     markerErr.Error(),
			"retryable":                         true,
		})
		return
	}
	log.Printf("[INFO] 房间删除成功: ID=%d", id)
	c.JSON(http.StatusOK, models.MessageResponse("房间删除成功"))
}

func roomDeletionTrace(deletion *roomDeletionTransaction) gin.H {
	return gin.H{
		"transactionId": deletion.id,
		"journal":       deletion.manifestPath,
		"quarantine":    deletion.quarantine,
	}
}

// copyWorldFileFromSource copies the first world with this file name found in
// another room or the shared directory. checkSource runs before a source is
// copied; its error (for example a world too new for the server) aborts the
// copy and is returned so the start can be refused instead of launching a
// server that cannot load the world.
func copyWorldFileFromSource(worldFileName string, targetPath string, serverType string, checkSource func(string) error) (bool, error) {
	var worldExt string
	switch serverType {
	case "tmodloader":
		worldExt = ".twld"
	case "vanilla", "tshock":
		worldExt = ".wld"
	default:
		worldExt = ".wld"
	}
	roomsDir := filepath.Join(config.DataDir, "rooms")
	if roomDirs, err := os.ReadDir(roomsDir); err == nil {
		for _, roomDir := range roomDirs {
			if roomDir.IsDir() {
				roomPath := filepath.Join(roomsDir, roomDir.Name())
				for _, worldDir := range roomWorldDirectories(roomPath, serverType) {
					if sourcePath, found := findWorldFileInDir(worldDir, worldFileName); found {
						log.Printf("[INFO] 找到源世界文件: %s", sourcePath)
						if checkSource != nil {
							if err := checkSource(sourcePath); err != nil {
								return false, err
							}
						}
						if err := copyFile(sourcePath, targetPath); err == nil {
							log.Printf("[INFO] 世界文件复制成功: %s -> %s", sourcePath, targetPath)
							copyBackupFiles(worldDir, filepath.Dir(targetPath), filepath.Base(sourcePath), worldExt)
							return true, nil
						} else {
							log.Printf("[ERROR] 复制世界文件失败: %v", err)
						}
					}
				}
			}
		}
	}
	if sourcePath, found := findWorldFileInDir(config.SharedWorldsDir, worldFileName); found {
		log.Printf("[INFO] 找到共享世界文件: %s", sourcePath)
		if checkSource != nil {
			if err := checkSource(sourcePath); err != nil {
				return false, err
			}
		}
		if err := copyFile(sourcePath, targetPath); err == nil {
			log.Printf("[INFO] 世界文件复制成功: %s -> %s", sourcePath, targetPath)
			copyBackupFiles(config.SharedWorldsDir, filepath.Dir(targetPath), filepath.Base(sourcePath), worldExt)
			return true, nil
		} else {
			log.Printf("[ERROR] 复制世界文件失败: %v", err)
		}
	}
	return false, nil
}

// copyBackupFiles copies the files next to the world file worldFileName (its
// name in srcDir, whose extension may differ in case from worldExt).
func copyBackupFiles(srcDir string, dstDir string, worldFileName string, worldExt string) {
	worldBaseName := trimWorldExtension(worldFileName, worldExt)
	pattern := filepath.Join(srcDir, worldBaseName+"*")
	backupFiles, _ := filepath.Glob(pattern)
	for _, srcBackupPath := range backupFiles {
		if filepath.Base(srcBackupPath) == worldFileName {
			continue
		}
		fileName := filepath.Base(srcBackupPath)
		dstBackupPath := filepath.Join(dstDir, fileName)
		if err := copyFile(srcBackupPath, dstBackupPath); err == nil {
			log.Printf("[INFO] 备份文件已复制: %s", fileName)
		}
	}
}
func migrateOldWorldFile(room *models.Room, roomDir string, newWorldPath string, worldExt string) {
	var oldWorldsDir string
	switch room.ServerType {
	case "tmodloader":
		oldWorldsDir = filepath.Join(config.DataDir, ".local", "share", "Terraria", "tModLoader", "Worlds")
	case "vanilla", "tshock":
		oldWorldsDir = config.WorldsDir
	default:
		oldWorldsDir = config.WorldsDir
	}
	oldWorldPath, found := findWorldFileInDir(oldWorldsDir, room.WorldFile)
	if !found {
		return
	}
	log.Printf("[INFO] 发现旧世界文件，开始迁移: %s -> %s", oldWorldPath, newWorldPath)
	data, err := os.ReadFile(oldWorldPath)
	if err != nil {
		log.Printf("[ERROR] 读取旧世界文件失败: %v", err)
		return
	}
	if err := os.WriteFile(newWorldPath, data, 0644); err != nil {
		log.Printf("[ERROR] 写入新世界文件失败: %v", err)
		return
	}
	log.Printf("[INFO] 世界文件迁移成功")
	worldBaseName := strings.TrimSuffix(room.WorldFile, worldExt)
	pattern := filepath.Join(oldWorldsDir, worldBaseName+"*")
	backupFiles, _ := filepath.Glob(pattern)
	for _, oldBackupPath := range backupFiles {
		if oldBackupPath == oldWorldPath {
			continue
		}
		fileName := filepath.Base(oldBackupPath)
		newBackupPath := filepath.Join(roomDir, fileName)
		if backupData, err := os.ReadFile(oldBackupPath); err == nil {
			if err := os.WriteFile(newBackupPath, backupData, 0644); err == nil {
				log.Printf("[INFO] 备份文件已迁移: %s", fileName)
			}
		}
	}
}

func roomWorldSizeValue(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "small", "1":
		return "1"
	case "large", "3":
		return "3"
	default:
		return "2"
	}
}

func roomAutocreateValue(worldExists bool, rawWorldSize string) string {
	if worldExists {
		return "0"
	}
	return roomWorldSizeValue(rawWorldSize)
}

func roomDifficultyValue(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "expert", "1":
		return "1"
	case "master", "2":
		return "2"
	case "journey", "3":
		return "3"
	default:
		return "0"
	}
}

// roomEvilValue maps a stored evil type to TShock's -worldevil value. The
// TShockAPI.dll of TShock 5.2.4 and 6.2.1 accepts exactly random, corrupt and
// crimson ("Invalid value given for command line argument -worldevil"
// otherwise), so unknown input becomes "random". Only TShock can choose the
// evil: Terraria's dedicated-server config (LoadDedConfig) has no worldevil
// key and tModLoader has neither a key nor a launch option.
func roomEvilValue(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "corrupt", "corruption", "1":
		return "corrupt"
	case "crimson", "2":
		return "crimson"
	default:
		return "random"
	}
}

// appendRoomWorldCreationArgs adds TShock's world-creation launch options; it
// is only used when TShock is about to autocreate a new world.
func appendRoomWorldCreationArgs(args []string, room *models.Room) []string {
	args = append(args, "-difficulty", roomDifficultyValue(room.Difficulty))
	args = append(args, "-worldevil", roomEvilValue(room.EvilType))
	if seed := strings.TrimSpace(room.Seed); seed != "" {
		args = append(args, "-seed", seed)
	}
	return args
}

func StartRoom(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		log.Printf("[ERROR] 启动房间失败 - 无效的房间ID: %s", idStr)
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间ID"))
		return
	}
	cancelAdminTokenWatcherAndWait(id, adminTokenWatcherQuiesceTimeout)
	unlock := lockRoomLifecycle(id)
	defer unlock()
	startRoomUnlocked(c, id)
}

func startRoomUnlocked(c *gin.Context, id int) {
	if roomStorage == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("房间存储未初始化"))
		return
	}
	room, err := roomStorage.GetByID(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取房间失败: "+err.Error()))
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("房间不存在"))
		return
	}
	persistedState, guardErr := guardUnregisteredRoomProcess(room)
	if guardErr != nil {
		if respondUnregisteredRoomProcess(c, guardErr) {
			return
		}
		c.JSON(http.StatusConflict, models.ErrorResponse(guardErr.Error()))
		return
	}
	// Do not short-circuit on an arbitrary live registry entry before checking
	// the persisted room identity.  A stale database PID must produce the same
	// reconciliation response as DELETE/STOP/RESTART, while an exact matching
	// live generation remains the ordinary "already running" case.
	registeredProcess, processRunning, registryErr := inspectRoomRegistryProcess(room)
	if registryErr != nil {
		if respondUnregisteredRoomProcess(c, registryErr) {
			return
		}
		c.JSON(http.StatusConflict, models.ErrorResponse(registryErr.Error()))
		return
	}
	if processRunning && registeredProcess != nil {
		log.Printf("[WARN] 启动房间 %d 失败 - 房间已在运行中 (PID: %d)", id, registeredProcess.GetPID())
		c.JSON(http.StatusBadRequest, models.ErrorResponse("房间已在运行中"))
		return
	}
	if err := normalizeUnregisteredDeadRoom(room, persistedState); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "ROOM_PROCESS_RECONCILIATION_FAILED",
			"message": err.Error(),
		})
		return
	}
	// Clear the previous generation's finalization receipt before launching a
	// new process. Starting first would leave an immediate-exit generation able
	// to inherit a stale receipt when the numeric PID is reused.
	if err := forgetRuntimeFinalization(id); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success":        false,
			"code":           "ROOM_RUNTIME_FINALIZATION_CLEANUP_PENDING",
			"message":        "旧运行收尾 marker 清理失败，暂不启动新进程，请重试",
			"roomId":         id,
			"retryable":      true,
			"cleanupPending": true,
			"cleanupErr":     err.Error(),
		})
		return
	}
	// Keep the pre-start persisted identity for the conditional publication
	// below. A concurrent writer must not be overwritten by a newly launched
	// process merely because the numeric room ID is the same.
	expectedPersistedStatus := room.Status
	expectedPersistedPID := room.PID
	expectedPersistedGeneration := room.ProcessGeneration
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	if err := os.MkdirAll(roomDir, 0755); err != nil {
		log.Printf("[ERROR] 创建房间目录失败: %v", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建房间目录失败"))
		return
	}
	roomTshockDir := filepath.Join(roomDir, "tshock")
	worldExt := roomWorldExtension(room.ServerType)
	originalWorldFile := room.WorldFile
	room.WorldFile = normalizeRoomWorldFileForDir(room.ServerType, room.WorldFile, roomDir)
	if room.WorldFile != originalWorldFile {
		if err := roomStorage.Update(room); err != nil {
			log.Printf("[ERROR] 保存房间世界文件失败: %v", err)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("保存房间世界文件失败"))
			return
		}
	}
	worldPath := filepath.Join(roomDir, room.WorldFile)
	worldExists := false
	checkWorldCopy := newWorldCopyVersionCheck(room.ServerType, roomDir)
	if room.ServerType != "tmodloader" {
		// The room's own world may differ in the extension's case (Foo.WLD for
		// Foo.wld, e.g. restored from a backup). Like every other world lookup
		// (findWorldFileInDir) it is the room's world: the server loads it
		// where it is, instead of creating or copying a second Foo.wld.
		if ownWorldPath, found := findWorldFileInDir(roomDir, room.WorldFile); found {
			worldPath = ownWorldPath
			worldExists = true
			log.Printf("[INFO] 使用已有世界文件: %s", worldPath)
		} else if room.WorldSource == roomWorldSourceNew {
			// The room was created to generate its own world. A same-named world
			// in another room or the shared directory belongs to someone else.
			log.Printf("[INFO] 房间配置为新建世界，不复用其他位置的同名世界，首次启动将自动创建: %s", worldPath)
		} else if worldGenerations.generating(room.WorldFile) {
			// The world is a shared world that is published when its generation
			// ends. Neither copying a same-named world from elsewhere nor letting
			// the server create one would give the room that world.
			respondRoomWorldGenerating(c, room)
			return
		} else {
			log.Printf("[INFO] 世界文件不存在，尝试查找源文件...")
			copied, copyErr := copyWorldFileFromSource(room.WorldFile, worldPath, room.ServerType, checkWorldCopy)
			if copyErr != nil {
				var versionErr *worldVersionTooNewError
				if errors.As(copyErr, &versionErr) {
					respondWorldVersionTooNew(c, versionErr)
					return
				}
				log.Printf("[ERROR] 复制世界文件失败: %v", copyErr)
				c.JSON(http.StatusInternalServerError, models.ErrorResponse("复制世界文件失败: "+copyErr.Error()))
				return
			}
			if copied {
				worldExists = true
				log.Printf("[INFO] 已从源位置复制世界文件")
			} else {
				migrateOldWorldFile(room, roomDir, worldPath, worldExt)
				if _, err := os.Stat(worldPath); err == nil {
					worldExists = true
					log.Printf("[INFO] 已从旧位置迁移世界文件")
				} else if room.WorldSource == roomWorldSourceExisting {
					respondRoomWorldNotFound(c, room)
					return
				} else {
					log.Printf("[INFO] 未找到源文件，首次启动将自动创建: %s", worldPath)
				}
			}
		}
	}
	var command string
	var args []string
	var vanillaServerWorkDir string
	switch room.ServerType {
	case "tmodloader":
		tmodDir := filepath.Join(config.ServersDir, "tModLoader")
		dllPath := filepath.Join(tmodDir, "tModLoader.dll")
		if _, err := os.Stat(dllPath); os.IsNotExist(err) {
			log.Printf("[ERROR] tModLoader服务器文件不存在: %s", dllPath)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse(
				"tModLoader服务器未安装。请先在【游戏安装】页面安装tModLoader服务器"))
			return
		}
		if err := os.Chmod(dllPath, 0755); err != nil {
			log.Printf("[WARN] 无法设置文件权限: %v", err)
		}
		tmlSaveDir := roomDir
		log.Printf("[INFO] tModLoader 保存目录: %s", tmlSaveDir)
		preparedWorld, err := prepareTModLoaderRoomWorld(roomDir, room.WorldFile, tModLoaderWorldOptions{
			OwnWorldOnly:    room.WorldSource == roomWorldSourceNew,
			CheckCopySource: checkWorldCopy,
		})
		if err != nil {
			var versionErr *worldVersionTooNewError
			if errors.As(err, &versionErr) {
				respondWorldVersionTooNew(c, versionErr)
				return
			}
			log.Printf("[ERROR] tModLoader 世界文件准备失败: %v", err)
			c.JSON(http.StatusConflict, models.ErrorResponse("世界文件配对异常，已保留现有文件: "+err.Error()))
			return
		}
		worldExists = preparedWorld.Exists
		if !worldExists && room.WorldSource == roomWorldSourceExisting {
			respondRoomWorldNotFound(c, room)
			return
		}
		if preparedWorld.Copied {
			log.Printf("[INFO] tModLoader 世界文件已从 %s 安全复制到房间目录，源文件保留", preparedWorld.Source)
		}
		if worldExists {
			worldStat, _ := os.Stat(preparedWorld.WorldPath)
			if sidecarStat, sidecarErr := os.Stat(preparedWorld.SidecarPath); sidecarErr == nil {
				log.Printf("[INFO] 使用 tModLoader 世界文件对: .wld=%d bytes, .twld=%d bytes（sidecar 大小不用于损坏判定）",
					worldStat.Size(), sidecarStat.Size())
			} else {
				log.Printf("[INFO] 使用已有 .wld 世界: %s；.twld sidecar 尚未生成", preparedWorld.WorldPath)
			}
		} else {
			log.Printf("[INFO] tModLoader 世界不存在，将创建: %s", preparedWorld.WorldPath)
		}
		// tModLoader ignores -difficulty/-worldevil; world creation settings,
		// port, player limit and password are only taken from the -config file,
		// which LaunchInitializer applies after the equivalent CLI flags.
		configContent, configErr := buildTModLoaderServerConfig(room, preparedWorld.WorldPath, worldExists)
		if configErr != nil {
			log.Printf("[ERROR] 房间 #%d tModLoader 配置无效: %v", room.ID, configErr)
			c.JSON(http.StatusBadRequest, models.ErrorResponse("房间配置无效: "+configErr.Error()))
			return
		}
		configPath := tModLoaderRoomConfigPath(room.ID)
		if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
			log.Printf("[ERROR] 创建配置目录失败: %v", err)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建配置目录失败"))
			return
		}
		if err := writeRoomServerConfigFile(configPath, configContent); err != nil {
			log.Printf("[ERROR] 创建配置文件失败: %v", err)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建配置文件失败"))
			return
		}
		if worldExists {
			log.Printf("[INFO] 世界已存在，直接加载 (autocreate=0): %s", preparedWorld.WorldPath)
		} else {
			log.Printf("[INFO] 世界不存在，将自动创建 (autocreate=%s, difficulty=%s)",
				roomWorldSizeValue(room.WorldSize), roomDifficultyValue(room.Difficulty))
		}
		log.Printf("[INFO] tModLoader 配置文件已创建: %s", configPath)
		command = "dotnet"
		args = []string{
			dllPath,
			"-server",
		}
		roomModsDir := filepath.Join(roomDir, "Mods")
		args = append(args, "-modpath", roomModsDir)
		log.Printf("[INFO] tModLoader 模组目录: %s", roomModsDir)
		if room.ModProfile != "" {
			log.Printf("[INFO] 房间 #%d 应用模组配置: %s", room.ID, room.ModProfile)
			if err := applyModConfigToRoom(room.ID, room.ModProfile, roomDir); err != nil {
				log.Printf("[ERROR] 应用模组配置失败: %v", err)
				c.JSON(http.StatusInternalServerError, models.ErrorResponse("应用模组配置失败: "+err.Error()))
				return
			}
		} else {
			log.Printf("[INFO] 房间 #%d 使用纯净版（无模组）", room.ID)
			os.MkdirAll(roomModsDir, 0755)
			enabledJsonPath := filepath.Join(roomModsDir, "enabled.json")
			os.WriteFile(enabledJsonPath, []byte("[]"), 0644)
		}
		args = append(args, "-tmlsavedirectory", tmlSaveDir)
		args = append(args, "-nosteam")
		args = append(args, "-config", configPath)
	case "vanilla":
		vanillaDir := filepath.Join(config.ServersDir, "vanilla")
		serverBin, err := findVanillaServerBinary(vanillaDir)
		if err != nil {
			log.Printf("[ERROR] Vanilla服务器文件不存在: %v", err)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse(
				"Vanilla服务器未安装。请先在【游戏安装】页面安装Vanilla服务器"))
			return
		}
		if err := os.Chmod(serverBin, 0755); err != nil {
			log.Printf("[WARN] 无法设置执行权限: %v", err)
		}
		vanillaServerWorkDir = filepath.Dir(serverBin)
		configDir := filepath.Join(config.DataDir, "configs")
		os.MkdirAll(configDir, 0755)
		configPath := filepath.Join(configDir, fmt.Sprintf("room-%d-config.txt", room.ID))
		log.Printf("[INFO] 世界存在: %v, autocreate: %s", worldExists, roomAutocreateValue(worldExists, room.WorldSize))
		configContent, configErr := buildVanillaServerConfig(room, worldPath, roomDir, worldExists)
		if configErr != nil {
			log.Printf("[ERROR] 房间 #%d Vanilla 配置无效: %v", room.ID, configErr)
			c.JSON(http.StatusBadRequest, models.ErrorResponse("房间配置无效: "+configErr.Error()))
			return
		}
		warnChangedPercentPassword(room, configPath)
		if err := writeRoomServerConfigFile(configPath, configContent); err != nil {
			log.Printf("[ERROR] 创建配置文件失败: %v", err)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建配置文件失败"))
			return
		}
		log.Printf("[INFO] 配置文件已创建: %s", configPath)
		command = serverBin
		args = []string{
			"-config", configPath,
		}
	case "tshock":
		tshockDir := filepath.Join(config.ServersDir, "tshock")
		installation := inspectTShockInstallation(tshockDir)
		if !installation.Installed {
			status, message := tshockUnavailableResponse(installation)
			c.JSON(status, models.ErrorResponse(message))
			return
		}
		// Render the config before the room's TShock copy is touched, so an
		// invalid stored value is rejected without any side effects.
		configContent, configErr := buildTShockServerConfig(room, worldPath, roomDir, roomTshockDir, worldExists)
		if configErr != nil {
			log.Printf("[ERROR] 房间 #%d TShock 配置无效: %v", room.ID, configErr)
			c.JSON(http.StatusBadRequest, models.ErrorResponse("房间配置无效: "+configErr.Error()))
			return
		}
		var exePath string
		var useDotNet bool = false
		linuxExe := filepath.Join(tshockDir, "TShock.Server")
		if _, err := os.Stat(linuxExe); err == nil {
			exePath = linuxExe
			useDotNet = false
			log.Printf("[INFO] 找到 TShock Linux 原生可执行文件: %s", exePath)
		} else if runtime.GOOS == "windows" {
			exePath = filepath.Join(tshockDir, "TShock.Server.exe")
			useDotNet = false
		} else {
			exePath = filepath.Join(tshockDir, "TShock.Server.dll")
			useDotNet = true
		}
		if _, err := os.Stat(exePath); os.IsNotExist(err) {
			log.Printf("[ERROR] TShock服务器文件不存在: %s", exePath)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse(
				"TShock服务器未安装。请先在【游戏安装】页面安装TShock服务器"))
			return
		}
		if useDotNet {
			detection := detectInstalledTShockVersion(tshockDir)
			requiredRuntime := getRequiredDotNetRuntime(detection.Version)
			hasRequiredRuntime, allRuntimes, err := utils.CheckDotNetRuntimeVersion(requiredRuntime)
			if err != nil {
				errMsg := fmt.Sprintf("无法检测 .NET Runtime: %v", err)
				log.Printf("[ERROR] %s", errMsg)
				c.JSON(http.StatusInternalServerError, models.ErrorResponse(errMsg))
				return
			}
			if !hasRequiredRuntime {
				installedRuntimes, _ := utils.GetInstalledDotNetRuntimes()
				installCommands, _ := utils.GetDotNetInstallCommand(requiredRuntime)
				versionLabel := detection.Version
				if versionLabel == "unknown" {
					versionLabel = "未知版本"
				}
				errMsg := fmt.Sprintf(`TShock 启动失败：缺少 .NET %s Runtime
当前系统已安装的 .NET Runtime：
%s
检测到 TShock %s，当前版本需要 .NET %s Runtime，但系统未安装此版本
解决方案：
%s
安装完成后，请重新启动房间。
参考文档：https://dotnet.microsoft.com/download/dotnet/%s`,
					requiredRuntime,
					formatRuntimeList(installedRuntimes),
					versionLabel, requiredRuntime,
					strings.Join(installCommands, "\n"), requiredRuntime)
				log.Printf("[ERROR] %s", errMsg)
				c.JSON(http.StatusInternalServerError, models.ErrorResponse(errMsg))
				return
			}
			log.Printf("[INFO] .NET %s Runtime 检查通过", requiredRuntime)
			log.Printf("[DEBUG] 已安装的 Runtime:\n%s", allRuntimes)
		}
		if err := os.Chmod(exePath, 0755); err != nil {
			log.Printf("[WARN] 无法设置执行权限: %v", err)
		}
		os.MkdirAll(roomTshockDir, 0755)
		os.MkdirAll(filepath.Join(roomTshockDir, "logs"), 0755)
		os.MkdirAll(filepath.Join(roomTshockDir, "backups"), 0755)
		roomExePath := filepath.Join(roomTshockDir, filepath.Base(exePath))
		needsInitialization := false
		if !isUsableTShockFile(roomExePath) {
			needsInitialization = true
			log.Printf("[INFO] 房间 TShock 目录未初始化，开始复制所有文件...")
		}
		if needsInitialization {
			err := filepath.Walk(tshockDir, func(srcPath string, info os.FileInfo, err error) error {
				if err != nil {
					return err
				}
				relPath, err := filepath.Rel(tshockDir, srcPath)
				if err != nil {
					return err
				}
				dstPath := filepath.Join(roomTshockDir, relPath)
				if info.IsDir() {
					return os.MkdirAll(dstPath, info.Mode())
				}
				srcFile, err := os.Open(srcPath)
				if err != nil {
					return err
				}
				defer srcFile.Close()
				dstFile, err := os.Create(dstPath)
				if err != nil {
					return err
				}
				defer dstFile.Close()
				if _, err := io.Copy(dstFile, srcFile); err != nil {
					return err
				}
				return os.Chmod(dstPath, info.Mode())
			})
			if err != nil {
				log.Printf("[ERROR] 复制 TShock 目录失败: %v", err)
				c.JSON(http.StatusInternalServerError, models.ErrorResponse("初始化房间 TShock 目录失败: "+err.Error()))
				return
			}
			log.Printf("[INFO] TShock 目录已完整复制到房间目录: %s", roomTshockDir)
			log.Printf("[INFO] 房间现在拥有独立的 TShock 实例（完全隔离）")
		} else {
			log.Printf("[INFO] 房间 TShock 目录已存在，跳过初始化")
		}
		if err := copyMissingTShockCoreFiles(tshockDir, roomTshockDir); err != nil {
			log.Printf("[ERROR] 补齐房间 TShock 核心文件失败: %v", err)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("房间 TShock 核心文件不完整: "+err.Error()))
			return
		}
		if missing := missingTShockCoreFiles(roomTshockDir); len(missing) > 0 {
			message := "房间 TShock 核心文件仍然缺失: " + strings.Join(missing, ", ")
			log.Printf("[ERROR] %s", message)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse(message))
			return
		}
		exePath = roomExePath
		log.Printf("[INFO] 使用房间专属 TShock 可执行文件: %s", exePath)
		defaultConfigPath := filepath.Join(tshockDir, "config.json")
		roomConfigPath := filepath.Join(roomTshockDir, "config.json")
		if _, err := os.Stat(roomConfigPath); os.IsNotExist(err) {
			if data, err := os.ReadFile(defaultConfigPath); err == nil {
				os.WriteFile(roomConfigPath, data, 0644)
				log.Printf("[INFO] 已复制默认 TShock 配置")
			} else {
				log.Printf("[WARN] 无法复制默认配置: %v", err)
			}
		}
		configDir := filepath.Join(config.DataDir, "configs")
		os.MkdirAll(configDir, 0755)
		configPath := filepath.Join(configDir, fmt.Sprintf("room-%d-tshock.properties", room.ID))
		warnChangedPercentPassword(room, configPath)
		if err := writeRoomServerConfigFile(configPath, configContent); err != nil {
			log.Printf("[ERROR] 创建配置文件失败: %v", err)
			c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建配置文件失败"))
			return
		}
		log.Printf("[INFO] TShock 配置文件已创建: %s", configPath)
		roomPluginsDir := filepath.Join(roomTshockDir, "ServerPlugins")
		sharedPluginsDir := filepath.Join(tshockDir, "ServerPlugins")
		os.MkdirAll(roomPluginsDir, 0755)
		if err := validateEnabledTShockPlugins(roomPluginsDir); err != nil {
			c.JSON(http.StatusConflict, models.ErrorResponse("房间插件兼容性检查失败："+err.Error()))
			return
		}
		roomPluginFiles, _ := os.ReadDir(roomPluginsDir)
		if len(roomPluginFiles) == 0 {
			log.Printf("[INFO] 房间插件目录为空，从共享目录复制默认插件...")
			if err := validateEnabledTShockPlugins(sharedPluginsDir); err != nil {
				c.JSON(http.StatusConflict, models.ErrorResponse("共享插件兼容性检查失败："+err.Error()))
				return
			}
			if files, err := os.ReadDir(sharedPluginsDir); err == nil {
				copiedCount := 0
				for _, file := range files {
					if !file.IsDir() && strings.HasSuffix(file.Name(), ".dll") {
						src := filepath.Join(sharedPluginsDir, file.Name())
						dst := filepath.Join(roomPluginsDir, file.Name())
						if data, err := os.ReadFile(src); err == nil {
							if err := os.WriteFile(dst, data, 0644); err == nil {
								copiedCount++
								log.Printf("[INFO] 已复制插件: %s", file.Name())
							}
						}
					}
				}
				log.Printf("[INFO] 共复制 %d 个插件到房间目录", copiedCount)
			} else {
				log.Printf("[WARN] 无法读取共享插件目录: %v", err)
			}
		} else {
			log.Printf("[INFO] 房间已有 %d 个插件文件", len(roomPluginFiles))
		}
		log.Printf("[INFO] 房间插件目录准备完毕: %s", roomPluginsDir)
		if useDotNet {
			command = "dotnet"
			args = []string{
				exePath,
				"-lang", "7",
				"-config", configPath,
				"-configpath", roomTshockDir,
				"-worldpath", roomDir,
				"-port", fmt.Sprintf("%d", room.Port),
			}
			if !worldExists {
				args = appendRoomWorldCreationArgs(args, room)
			}
			log.Printf("[INFO] TShock 启动方式: .NET Runtime")
		} else {
			command = exePath
			args = []string{
				"-lang", "7",
				"-config", configPath,
				"-configpath", roomTshockDir,
				"-worldpath", roomDir,
				"-port", fmt.Sprintf("%d", room.Port),
			}
			if !worldExists {
				args = appendRoomWorldCreationArgs(args, room)
			}
			log.Printf("[INFO] TShock 启动方式: 原生可执行文件")
		}
		log.Printf("[INFO] TShock 配置目录: %s (-configpath)", roomTshockDir)
		log.Printf("[INFO] TShock 插件目录: %s (房间独立，通过 -configpath 加载)", roomPluginsDir)
		log.Printf("[INFO] TShock 可执行文件: %s", exePath)
		log.Printf("[INFO] TShock 启动命令: %s %v", command, args)
	default:
		c.JSON(http.StatusBadRequest, models.ErrorResponse("不支持的服务器类型"))
		return
	}
	logFile := config.RoomLogFile(id)
	log.Printf("[DEBUG] 创建日志文件: %s", logFile)
	logWriter, err := os.Create(logFile)
	if err != nil {
		log.Printf("[ERROR] 创建日志文件失败: %v", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建日志文件失败: "+err.Error()))
		return
	}
	var workDir string
	envVars := make(map[string]string)
	switch room.ServerType {
	case "tmodloader":
		workDir = filepath.Join(config.ServersDir, "tModLoader")
		log.Printf("[INFO] tModLoader 工作目录: %s", workDir)
	case "vanilla":
		workDir = vanillaServerWorkDir
	case "tshock":
		workDir = roomTshockDir
		log.Printf("[INFO] TShock 工作目录: %s (房间独立 tshock 目录)", workDir)
	}
	log.Printf("[DEBUG] 启动命令: %s %v", command, args)
	log.Printf("[DEBUG] 工作目录: %s", workDir)
	log.Printf("[DEBUG] 服务器类型: %s", room.ServerType)
	// Keep the process generation monotonic across a panel service restart.
	// StartProcess will allocate the next value while holding its registry lock.
	utils.SeedProcessGeneration(id, room.ProcessGeneration)
	process, err := startRoomProcess(id, command, args, workDir, envVars, logWriter, room.ServerType)
	if err != nil {
		_ = logWriter.Close()
		log.Printf("[ERROR] 启动进程失败: %v", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("启动失败: "+err.Error()))
		return
	}
	time.Sleep(500 * time.Millisecond)
	if process == nil {
		log.Printf("[ERROR] 房间 %d 启动返回空进程对象", id)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("服务器启动失败，未返回有效进程"))
		return
	}
	if !process.IsRunning() {
		log.Printf("[ERROR] 房间 %d 进程启动后立即退出，请检查日志文件: %s", id, logFile)
		clearRoomPreparing(id)
		if cleanupErr := stopInspectedRoomProcess(id, process); cleanupErr != nil {
			log.Printf("[ERROR] 房间 %d 清理立即退出的进程失败: %v", id, cleanupErr)
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success":    false,
				"code":       "ROOM_START_PROCESS_CLEANUP_FAILED",
				"message":    "服务器进程立即退出且无法确认清理结果，请重试",
				"retryable":  true,
				"cleanupErr": cleanupErr.Error(),
			})
			return
		}
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("服务器启动失败，进程立即退出。请检查游戏文件是否完整，世界文件是否存在"))
		return
	}
	log.Printf("[DEBUG] 房间 %d 启动成功，PID: %d", id, process.GetPID())
	status := "running"
	var expectedPreparation roomPreparingExpectation
	var hasExpectedPreparation bool
	if !worldExists {
		expectedPreparation = markRoomPreparing(id, process.GetPID())
		hasExpectedPreparation = true
		status = "preparing"
		updated, statusErr := updateRoomStatusIfCurrentWithRuntimeIdentity(
			id, expectedPersistedStatus, expectedPersistedPID, expectedPersistedGeneration,
			status, process.GetPID(), process.Generation(),
		)
		if statusErr == nil && !updated {
			statusErr = errRoomRuntimeIdentityChanged
		}
		if statusErr != nil {
			cleanupErr := rollbackStartedRoomAfterStatusFailure(id, process, expectedPreparation, hasExpectedPreparation, status)
			respondStartedRoomStatusFailure(c, id, process, status, statusErr, cleanupErr)
			return
		}
		go captureWorldGenerationProgress(id, logFile, room.ServerType, expectedPreparation)
	} else {
		clearRoomPreparing(id)
		updated, statusErr := updateRoomStatusIfCurrentWithRuntimeIdentity(
			id, expectedPersistedStatus, expectedPersistedPID, expectedPersistedGeneration,
			status, process.GetPID(), process.Generation(),
		)
		if statusErr == nil && !updated {
			statusErr = errRoomRuntimeIdentityChanged
		}
		if statusErr != nil {
			cleanupErr := rollbackStartedRoomAfterStatusFailure(id, process, expectedPreparation, hasExpectedPreparation, status)
			respondStartedRoomStatusFailure(c, id, process, status, statusErr, cleanupErr)
			return
		}
	}
	if room.ServerType == "tshock" {
		startOffset := int64(0)
		if offset, known := process.LogStartOffset(); known {
			startOffset = offset
		}
		startAdminTokenWatcherAtOffset(id, logFile, process.Identity(), startOffset)
	}
	LogRoomStart(id, room.Name, room.ServerType, room.Port)
	c.JSON(http.StatusOK, models.MessageResponse("房间启动成功"))
}

// StartRoomByID is the scheduler-facing adapter for the same start lifecycle
// used by the HTTP route. It intentionally funnels through StartRoom so world
// discovery, generated configs, per-room TShock files, logs and status
// transitions cannot drift between manual and scheduled starts.
func StartRoomByID(roomID int) error {
	cancelAdminTokenWatcherAndWait(roomID, adminTokenWatcherQuiesceTimeout)
	unlock := lockRoomLifecycle(roomID)
	defer unlock()
	return startRoomByIDUnlocked(roomID)
}

func startRoomByIDUnlocked(roomID int) error {
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Params = gin.Params{{Key: "id", Value: strconv.Itoa(roomID)}}
	startRoomUnlocked(ginContext, roomID)
	if recorder.Code < http.StatusOK || recorder.Code >= http.StatusMultipleChoices {
		return newRoomStartReplyError(recorder)
	}
	return nil
}

// roomStartReplyError is a refused or failed start that ran without a client
// (startRoomByIDUnlocked): the HTTP reply startRoomUnlocked wrote. RestartRoom
// sends this reply on unchanged, so a restart answers like a start would (for
// example 409 WORLD_NOT_FOUND with its explanation) and the frontend can treat
// both alike. Error() is the reply's own message for callers that only log
// the error, such as scheduled restarts.
type roomStartReplyError struct {
	Status      int
	ContentType string
	Body        []byte
	Code        string
	Message     string
}

func newRoomStartReplyError(recorder *httptest.ResponseRecorder) *roomStartReplyError {
	reply := &roomStartReplyError{
		Status:      recorder.Code,
		ContentType: recorder.Header().Get("Content-Type"),
		Body:        append([]byte(nil), recorder.Body.Bytes()...),
	}
	// Start replies are either models.Response ("error") or a coded gin.H
	// ("code", "message").
	var body struct {
		Code    interface{} `json:"code"`
		Message string      `json:"message"`
		Error   string      `json:"error"`
	}
	if json.Unmarshal(reply.Body, &body) == nil {
		if code, ok := body.Code.(string); ok {
			reply.Code = code
		}
		reply.Message = strings.TrimSpace(body.Error)
		if reply.Message == "" {
			reply.Message = strings.TrimSpace(body.Message)
		}
	}
	return reply
}

func (reply *roomStartReplyError) Error() string {
	message := reply.Message
	if message == "" {
		message = fmt.Sprintf("HTTP %d", reply.Status)
	}
	if reply.Code != "" {
		return fmt.Sprintf("启动房间失败（%s）：%s", reply.Code, message)
	}
	return "启动房间失败：" + message
}

// respondRoomStartReply writes the reply of a failed start (see
// roomStartReplyError) and reports whether err was one.
func respondRoomStartReply(c *gin.Context, err error) bool {
	var reply *roomStartReplyError
	if !errors.As(err, &reply) {
		return false
	}
	contentType := reply.ContentType
	if contentType == "" {
		contentType = "application/json; charset=utf-8"
	}
	c.Data(reply.Status, contentType, reply.Body)
	return true
}

// startRoomByIDForRestart is replaceable in contract tests so the stop,
// finalization, and subsequent-start failure window can be exercised without
// launching a real server binary. Production always uses startRoomByIDUnlocked.
var startRoomByIDForRestart = startRoomByIDUnlocked

// restartRoomByID performs the non-HTTP restart lifecycle. The scheduler uses
// this callback directly so stop cleanup and player-session finalization are
// not accidentally skipped or performed twice by an HTTP adapter.
func restartRoomByID(roomID int) (*models.Room, error) {
	cancelAdminTokenWatcherAndWait(roomID, adminTokenWatcherQuiesceTimeout)
	unlock := lockRoomLifecycle(roomID)
	defer unlock()
	return restartRoomByIDUnlocked(roomID)
}

func restartRoomByIDUnlocked(roomID int) (*models.Room, error) {
	if roomStorage == nil {
		return nil, fmt.Errorf("房间存储不可用")
	}
	room, err := roomStorage.GetByID(roomID)
	if err != nil {
		return nil, fmt.Errorf("读取房间失败: %w", err)
	}
	if room == nil {
		return nil, fmt.Errorf("房间不存在")
	}
	persistedState, guardErr := guardUnregisteredRoomProcess(room)
	if guardErr != nil {
		return nil, guardErr
	}
	registeredProcess, _, registryErr := inspectRoomRegistryProcess(room)
	if registryErr != nil {
		return nil, registryErr
	}
	if registeredProcess != nil && registeredProcess.IsRunning() {
		if err := stopInspectedRoomProcess(roomID, registeredProcess); err != nil {
			if errors.Is(err, utils.ErrProcessRegistryIdentityChanged) {
				return nil, fmt.Errorf("房间进程身份在重启前发生变化: %w", err)
			}
			return nil, fmt.Errorf("停止失败: %w", err)
		}
		clearRoomPreparing(roomID)
		if err := persistRoomStoppedState(room); err != nil {
			return nil, fmt.Errorf("服务器已停止，但保存停止状态失败: %w", err)
		}
		if err := finalizeRoomPlayerActivityOnce(roomID, 0); err != nil {
			return nil, fmt.Errorf("服务器已停止，但玩家会话收尾失败: %w", err)
		}
	} else {
		if err := normalizeUnregisteredDeadRoom(room, persistedState); err != nil {
			return nil, err
		}
	}
	if err := startRoomByIDForRestart(roomID); err != nil {
		return nil, err
	}
	LogRoomRestart(roomID, room.Name)
	return room, nil
}

// RestartRoomByID is the scheduler-facing callback for the complete restart
// lifecycle used by the HTTP route. It intentionally has no Gin context.
func RestartRoomByID(roomID int) error {
	_, err := restartRoomByID(roomID)
	return err
}

func StopRoom(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间ID"))
		return
	}
	if roomStorage == nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("房间存储未初始化"))
		return
	}
	cancelAdminTokenWatcherAndWait(id, adminTokenWatcherQuiesceTimeout)
	unlock := lockRoomLifecycle(id)
	defer unlock()
	room, err := roomStorage.GetByID(id)
	if err != nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("房间不存在"))
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("房间不存在"))
		return
	}
	persistedState, guardErr := guardUnregisteredRoomProcess(room)
	if guardErr != nil {
		if respondUnregisteredRoomProcess(c, guardErr) {
			return
		}
		c.JSON(http.StatusConflict, models.ErrorResponse(guardErr.Error()))
		return
	}
	registeredProcess, _, registryErr := inspectRoomRegistryProcess(room)
	if registryErr != nil {
		if respondUnregisteredRoomProcess(c, registryErr) {
			return
		}
		c.JSON(http.StatusConflict, models.ErrorResponse(registryErr.Error()))
		return
	}
	if registeredProcess == nil {
		if err := normalizeUnregisteredDeadRoom(room, persistedState); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success": false,
				"code":    "ROOM_PROCESS_RECONCILIATION_FAILED",
				"message": err.Error(),
			})
			return
		}
		LogRoomStop(id, room.Name)
		c.JSON(http.StatusOK, models.MessageResponse("房间停止成功"))
		return
	}
	if err := stopInspectedRoomProcess(id, registeredProcess); err != nil {
		if respondRoomProcessIdentityChanged(c, id, registeredProcess, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("停止失败: "+err.Error()))
		return
	}
	clearRoomPreparing(id)
	if err := persistRoomStoppedState(room); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "ROOM_STOP_STATUS_UPDATE_FAILED",
			"message": "服务器已停止，但无法保存停止状态",
		})
		return
	}
	if err := finalizeRoomPlayerActivityOnce(id, 0); err != nil {
		log.Printf("[ERROR] 房间 %d 停止后的玩家会话收尾失败: %v", id, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "ROOM_STOP_PLAYER_FINALIZE_FAILED",
			"message": "服务器已停止，但玩家会话收尾失败",
		})
		return
	}
	LogRoomStop(id, room.Name)
	c.JSON(http.StatusOK, models.MessageResponse("房间停止成功"))
}
func RestartRoom(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间ID"))
		return
	}
	cancelAdminTokenWatcherAndWait(id, adminTokenWatcherQuiesceTimeout)
	unlock := lockRoomLifecycle(id)
	defer unlock()
	room, err := restartRoomByIDUnlocked(id)
	if err != nil {
		if respondRoomStartReply(c, err) {
			return
		}
		if errors.Is(err, utils.ErrProcessRegistryIdentityChanged) {
			respondRoomProcessIdentityChanged(c, id, nil, err)
			return
		}
		if respondUnregisteredRoomProcess(c, err) {
			return
		}
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "房间不存在") || strings.Contains(err.Error(), "读取房间失败") {
			status = http.StatusNotFound
		}
		c.JSON(status, models.ErrorResponse(err.Error()))
		return
	}
	_ = room
	c.JSON(http.StatusOK, models.MessageResponse("房间重启成功"))
}
func applyModConfigToRoom(roomID int, modProfileID string, roomDir string) error {
	log.Printf("[INFO] 开始应用模组配置: roomID=%d, modProfileID=%s", roomID, modProfileID)
	profileID, err := strconv.Atoi(modProfileID)
	if err != nil {
		return fmt.Errorf("无效的模组配置ID: %s", modProfileID)
	}
	var profile struct {
		ID          int    `db:"id"`
		Name        string `db:"name"`
		Description string `db:"description"`
		Mods        string `db:"mods"`
	}
	err = db.DB.QueryRow(`
		SELECT id, name, description, mods
		FROM mod_profiles
		WHERE id = ?
	`, profileID).Scan(&profile.ID, &profile.Name, &profile.Description, &profile.Mods)
	if err != nil {
		return fmt.Errorf("查询模组配置失败: %v", err)
	}
	log.Printf("[INFO] 找到模组配置: %s", profile.Name)
	var mods []struct {
		Name       string `json:"name"`
		FileName   string `json:"fileName"`
		WorkshopID string `json:"workshopId"`
		Enabled    bool   `json:"enabled"`
	}
	if err := json.Unmarshal([]byte(profile.Mods), &mods); err != nil {
		return fmt.Errorf("解析模组列表失败: %v", err)
	}
	log.Printf("[INFO] 模组配置包含 %d 个模组", len(mods))
	for i, mod := range mods {
		log.Printf("[DEBUG] 模组 #%d: name=%s, fileName=%s, workshopId=%s, enabled=%v",
			i+1, mod.Name, mod.FileName, mod.WorkshopID, mod.Enabled)
	}
	roomModsDir := filepath.Join(roomDir, "Mods")
	if _, err := os.Stat(roomModsDir); err == nil {
		log.Printf("[INFO] 删除旧的 Mods 目录: %s", roomModsDir)
		if err := os.RemoveAll(roomModsDir); err != nil {
			log.Printf("[WARN] 删除旧的 Mods 目录失败: %v", err)
		}
	}
	if err := os.MkdirAll(roomModsDir, 0755); err != nil {
		return fmt.Errorf("创建 Mods 目录失败: %v", err)
	}
	log.Printf("[INFO] 已创建新的 Mods 目录: %s", roomModsDir)
	globalModsDir := filepath.Join(config.DataDir, "tModLoader", "Mods")
	log.Printf("[INFO] 全局模组目录: %s", globalModsDir)
	enabledMods := []string{}
	for _, mod := range mods {
		if !mod.Enabled {
			log.Printf("[INFO] 跳过未启用的模组: %s", mod.Name)
			continue
		}
		modFileName := mod.FileName
		if modFileName == "" {
			modFileName = mod.Name
		}
		if modFileName == "" {
			log.Printf("[WARN] 模组名称和文件名都为空，跳过")
			continue
		}
		if !strings.HasSuffix(modFileName, ".tmod") {
			modFileName += ".tmod"
		}
		srcPath := filepath.Join(globalModsDir, modFileName)
		dstPath := filepath.Join(roomModsDir, modFileName)
		if _, err := os.Stat(srcPath); os.IsNotExist(err) {
			log.Printf("[WARN] 模组文件不存在: %s", srcPath)
			continue
		}
		log.Printf("[INFO] 复制模组文件: %s -> %s", srcPath, dstPath)
		if err := copyFile(srcPath, dstPath); err != nil {
			log.Printf("[ERROR] 复制模组文件失败: %v", err)
			continue
		}
		modInternalName := strings.TrimSuffix(modFileName, ".tmod")
		enabledMods = append(enabledMods, modInternalName)
		log.Printf("[INFO] 启用模组: %s", modInternalName)
	}
	enabledJsonPath := filepath.Join(roomModsDir, "enabled.json")
	enabledJsonContent, err := json.MarshalIndent(enabledMods, "", "  ")
	if err != nil {
		return fmt.Errorf("生成 enabled.json 失败: %v", err)
	}
	if err := os.WriteFile(enabledJsonPath, enabledJsonContent, 0644); err != nil {
		return fmt.Errorf("写入 enabled.json 失败: %v", err)
	}
	log.Printf("[INFO] enabled.json 已生成，包含 %d 个模组", len(enabledMods))
	log.Printf("[INFO] 文件路径: %s", enabledJsonPath)
	return nil
}
func captureWorldGenerationProgress(roomID int, logFilePath string, serverType string, expected roomPreparingExpectation) {
	captureWorldGenerationProgressWithOpen(roomID, logFilePath, serverType, expected, os.Open, 500*time.Millisecond)
}

func captureWorldGenerationProgressWithOpen(
	roomID int,
	logFilePath string,
	serverType string,
	expected roomPreparingExpectation,
	openLog func(string) (*os.File, error),
	retryDelay time.Duration,
) {
	log.Printf("[INFO] 开始监听房间 %d 的世界生成进度...", roomID)
	maxRetries := 10
	var file *os.File
	var err error
	for i := 0; i < maxRetries; i++ {
		file, err = openLog(logFilePath)
		if err == nil {
			break
		}
		if retryDelay > 0 && i+1 < maxRetries {
			time.Sleep(retryDelay)
		}
	}
	if err != nil {
		log.Printf("[ERROR] 无法打开日志文件 %s: %v", logFilePath, err)
		clearPreparingRoomWatch(roomID, expected)
		return
	}
	defer file.Close()
	file.Seek(0, io.SeekEnd)
	reader := bufio.NewReader(file)
	maxWaitTime := 10 * time.Minute
	startTime := time.Now()
	progressKeywords := map[string]string{
		"正在生成世界版图": "生成地形",
		"正在添加沙子":   "添加沙子",
		"正在添加泥土":   "添加泥土",
		"正在添加岩石":   "添加岩石",
		"正在添加水":    "添加水",
		"正在放置宝箱":   "放置宝箱",
		"正在生成地牢":   "生成地牢",
		"正在生成丛林":   "生成丛林",
		"正在生成腐化之地": "生成腐化之地",
		"正在生成猩红之地": "生成猩红之地",
		"正在生成神圣之地": "生成神圣之地",
		"正在生成雪原":   "生成雪原",
		"正在生成沙漠":   "生成沙漠",
		"正在生成海洋":   "生成海洋",
		"正在生成地下世界": "生成地下世界",
		"正在生成洞穴":   "生成洞穴",
		"正在放置生命水晶": "放置生命水晶",
		"正在放置祭坛":   "放置祭坛",
		"世界生成完成":   "世界生成完成",
	}
	log.Printf("[INFO] 开始持续监听世界生成进度: %s", logFilePath)
	for {
		if !isExpectedRoomPreparation(roomID, expected) {
			log.Printf("[INFO] 房间 %d 的准备监听器已过期，停止读取旧日志 (PID=%d generation=%d)", roomID, expected.PID, expected.Generation)
			return
		}
		if time.Since(startTime) > maxWaitTime {
			log.Printf("[INFO] 房间 %d 世界生成进度监听超时（10分钟），停止监听", roomID)
			break
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			log.Printf("[ERROR] 读取日志文件失败: %v", err)
			break
		}
		for keyword, progressText := range progressKeywords {
			if strings.Contains(line, keyword) {
				progressMsg := map[string]interface{}{
					"type":     "world_generation_progress",
					"roomId":   roomID,
					"progress": progressText,
					"message":  fmt.Sprintf("%s...", progressText),
				}
				if jsonData, err := json.Marshal(progressMsg); err == nil {
					if broadcastPreparingRoomProgressWith(roomID, expected, jsonData, BroadcastMessage) {
						log.Printf("[INFO] 房间 %d 世界生成进度: %s", roomID, progressText)
					}
				}
				break
			}
		}

		if containsAnyKeyword(line, roomReadyKeywords) {
			log.Printf("[INFO] 房间 %d 检测到启动完成关键字，准备状态结束（类型：%s）", roomID, serverType)
			progressMsg := map[string]interface{}{
				"type":     "world_generation_progress",
				"roomId":   roomID,
				"progress": "服务器启动完成",
				"message":  "世界准备完成，服务器可连接",
			}
			jsonData, marshalErr := json.Marshal(progressMsg)
			if marshalErr != nil || !promotePreparingRoomToRunningWith(roomID, expected, func() {
				BroadcastMessage(jsonData)
			}) {
				log.Printf("[INFO] 房间 %d 的准备监听器已过期，忽略启动完成信号 (PID=%d generation=%d)", roomID, expected.PID, expected.Generation)
			}

			return
		}
	}

	if isExpectedRoomPreparation(roomID, expected) {
		if settlePreparingRoomWatch(roomID, expected) {
			log.Printf("[WARN] 房间 %d 世界生成进度监听超时，按兜底策略切换为运行中", roomID)
		}
	}

	log.Printf("[INFO] 房间 %d 世界生成进度监听结束", roomID)
}

// captureAdminToken is retained as a compatibility shim for package-local
// callers. New lifecycle code starts the watcher with the exact Process
// identity and log boundary; a caller that only has a room ID must first
// resolve the currently registered generation or it is rejected closed.
func captureAdminToken(roomID int, logFilePath string) {
	process, exists := utils.GetProcess(roomID)
	if !exists || process == nil {
		log.Printf("[WARN] 房间 %d 没有可绑定的运行进程，跳过管理员令牌监听", roomID)
		return
	}
	startOffset := int64(0)
	if offset, known := process.LogStartOffset(); known {
		startOffset = offset
	}
	startAdminTokenWatcherAtOffset(roomID, logFilePath, process.Identity(), startOffset)
}

type adminTokenFileCleanupFailure struct {
	name string
	err  error
}

// removeAdminTokenFiles is deliberately non-recursive and no-follow. Token
// paths live below a room-owned directory; a symlink/reparse point must never
// turn an admin-token operation into deletion outside that directory.
func removeAdminTokenFiles(roomDir string) (deleted []string, failures []adminTokenFileCleanupFailure, found bool) {
	files := []struct {
		name string
		path string
	}{
		{name: "setup-code.txt", path: filepath.Join(roomDir, "setup-code.txt")},
		{name: "authcode.txt", path: filepath.Join(roomDir, "authcode.txt")},
	}
	for _, file := range files {
		info, err := os.Lstat(file.path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			found = true
			failures = append(failures, adminTokenFileCleanupFailure{name: file.name, err: err})
			continue
		}
		found = true
		if info.Mode()&os.ModeSymlink != 0 {
			failures = append(failures, adminTokenFileCleanupFailure{
				name: file.name,
				err:  fmt.Errorf("拒绝处理符号链接或 reparse 路径"),
			})
			continue
		}
		if info.IsDir() {
			failures = append(failures, adminTokenFileCleanupFailure{
				name: file.name,
				err:  fmt.Errorf("令牌路径是目录而非文件"),
			})
			continue
		}
		if err := os.Remove(file.path); err != nil {
			failures = append(failures, adminTokenFileCleanupFailure{name: file.name, err: err})
			continue
		}
		deleted = append(deleted, file.name)
		log.Printf("[SUCCESS] 已删除 %s", file.name)
	}
	return deleted, failures, found
}

func adminTokenCleanupFailureDetails(failures []adminTokenFileCleanupFailure) []string {
	if len(failures) == 0 {
		return nil
	}
	details := make([]string, 0, len(failures))
	for _, failure := range failures {
		details = append(details, fmt.Sprintf("%s: %v", failure.name, failure.err))
	}
	return details
}

func respondAdminTokenCleanupPending(c *gin.Context, code, message string, deleted []string, failures []adminTokenFileCleanupFailure, dbErr error) {
	payload := gin.H{
		"success":        false,
		"status":         "pending",
		"code":           code,
		"message":        message,
		"cleanupPending": true,
		"retryable":      true,
	}
	if len(deleted) > 0 {
		payload["deletedFiles"] = deleted
	}
	if details := adminTokenCleanupFailureDetails(failures); len(details) > 0 {
		payload["failedFiles"] = details
	}
	if dbErr != nil {
		payload["databasePending"] = true
		payload["databaseError"] = dbErr.Error()
	}
	c.JSON(http.StatusServiceUnavailable, payload)
}

func DeleteAdminToken(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的房间ID"})
		return
	}
	roomStore := roomStorage
	if roomStore == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "房间存储未初始化"})
		return
	}
	cancelAdminTokenWatcherAndWait(id, adminTokenWatcherQuiesceTimeout)
	unlock := lockRoomMutation(id)
	defer unlock()
	room, err := roomStore.GetByID(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "读取房间失败: " + err.Error()})
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "房间不存在"})
		return
	}
	if room.ServerType != "tshock" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "只有 TShock 服务器才有管理员令牌"})
		return
	}
	if room.Status == "running" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请先停止服务器再删除令牌文件"})
		return
	}
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	tshockDir := filepath.Join(roomDir, "tshock")
	deletedFiles, failures, found := removeAdminTokenFiles(tshockDir)
	if len(failures) > 0 {
		log.Printf("[WARN] 房间 %d 管理员令牌文件清理未完成: %v", id, adminTokenCleanupFailureDetails(failures))
		respondAdminTokenCleanupPending(c, "ROOM_ADMIN_TOKEN_FILE_CLEANUP_PENDING", "部分管理员令牌文件无法删除，请修复后重试", deletedFiles, failures, nil)
		return
	}
	// A retry after files were removed still needs to clear a previously saved
	// database token. Treat that state as idempotent success rather than 404.
	if !found && strings.TrimSpace(room.AdminToken) == "" {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "未找到令牌文件"})
		return
	}
	if err := roomStore.UpdateAdminToken(id, ""); err != nil {
		log.Printf("[ERROR] 清空数据库令牌失败: %v", err)
		respondAdminTokenCleanupPending(c, "ROOM_ADMIN_TOKEN_DB_UPDATE_PENDING", "管理员令牌文件已处理，但数据库记录清理失败，请重试", deletedFiles, nil, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": func() string {
			if len(deletedFiles) == 0 {
				return "管理员令牌数据库记录已清理"
			}
			return fmt.Sprintf("已删除令牌文件: %s", strings.Join(deletedFiles, ", "))
		}(),
		"data": gin.H{
			"deletedFiles": deletedFiles,
		},
	})
}
func RegenerateAdminToken(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的房间ID"})
		return
	}
	roomStore := roomStorage
	if roomStore == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "房间存储未初始化"})
		return
	}
	cancelAdminTokenWatcherAndWait(id, adminTokenWatcherQuiesceTimeout)
	unlock := lockRoomMutation(id)
	defer unlock()
	room, err := roomStore.GetByID(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "读取房间失败: " + err.Error()})
		return
	}
	if room == nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "房间不存在"})
		return
	}
	if room.ServerType != "tshock" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "只有 TShock 服务器才有管理员令牌"})
		return
	}
	if room.Status == "running" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "服务器正在运行，请先停止服务器",
			"action":  "stop_required",
		})
		return
	}
	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", room.ID))
	tshockDir := filepath.Join(roomDir, "tshock")
	deletedFiles, failures, _ := removeAdminTokenFiles(tshockDir)
	if len(failures) > 0 {
		log.Printf("[WARN] 房间 %d 管理员令牌重置时文件清理未完成: %v", id, adminTokenCleanupFailureDetails(failures))
		respondAdminTokenCleanupPending(c, "ROOM_ADMIN_TOKEN_FILE_CLEANUP_PENDING", "旧管理员令牌文件无法完整删除，请修复后重试", deletedFiles, failures, nil)
		return
	}
	if err := roomStore.UpdateAdminToken(id, ""); err != nil {
		log.Printf("[ERROR] 清空数据库令牌失败: %v", err)
		respondAdminTokenCleanupPending(c, "ROOM_ADMIN_TOKEN_DB_UPDATE_PENDING", "旧管理员令牌文件已处理，但数据库记录清理失败，请重试", deletedFiles, nil, err)
		return
	}
	log.Printf("[INFO] 已删除旧令牌文件，准备重启服务器生成新令牌")
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "已删除旧令牌文件，请重新启动服务器以生成新令牌",
		"data": gin.H{
			"action": "restart_required",
		},
	})
}
func formatRuntimeList(runtimes []string) string {
	if len(runtimes) == 0 {
		return "（未检测到已安装的 Runtime）"
	}
	return strings.Join(runtimes, "\n")
}
