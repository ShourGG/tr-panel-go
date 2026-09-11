package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"terraria-panel/utils"
)

// stopInspectedRoomProcess keeps the process identity captured by the
// lifecycle preflight. Tests may wrap this function to model a replacement
// between inspection and shutdown; production delegates to the lease-aware
// utils implementation.
var stopInspectedRoomProcess = func(roomID int, process *utils.Process) error {
	if process == nil {
		return nil
	}
	return utils.StopProcessForIdentity(roomID, process.Identity())
}

func respondRoomProcessIdentityChanged(c interface {
	JSON(code int, obj any)
}, roomID int, process *utils.Process, err error) bool {
	if !errors.Is(err, utils.ErrProcessRegistryIdentityChanged) {
		return false
	}
	identity := utils.ProcessIdentity{}
	if process != nil {
		identity = process.Identity()
	}
	c.JSON(http.StatusConflict, gin.H{
		"success":            false,
		"code":               "ROOM_PROCESS_RECONCILIATION_REQUIRED",
		"message":            "房间进程在操作前发生替换，拒绝停止未知 generation，请重试",
		"roomId":             roomID,
		"expectedPid":        identity.PID,
		"expectedGeneration": identity.Generation,
		"retryable":          true,
	})
	return true
}

// rollbackStartedRoomAfterStatusFailure stops the exact process generation
// created by a failed START and conditionally restores the persisted room to a
// stopped state. The caller already holds the room lifecycle lock, so no local
// START/STOP/DELETE writer can interleave between the identity check and the
// cleanup. A conditional status restore avoids overwriting a newer external
// generation if the storage failure raced another writer.
func rollbackStartedRoomAfterStatusFailure(
	roomID int,
	process *utils.Process,
	expected roomPreparingExpectation,
	hasExpectedPreparation bool,
	attemptedStatus string,
) error {
	if hasExpectedPreparation {
		clearRoomPreparingIfExpected(roomID, expected)
	} else {
		clearRoomPreparing(roomID)
	}

	if process == nil {
		return fmt.Errorf("启动进程对象为空")
	}
	if err := stopInspectedRoomProcess(roomID, process); err != nil {
		return fmt.Errorf("停止启动回滚进程失败: %w", err)
	}

	if attemptedStatus == "" || roomStorage == nil {
		return nil
	}
	updated, err := updateRoomStatusIfCurrentWithRuntimeIdentity(
		roomID, attemptedStatus, process.GetPID(), process.Generation(), "stopped", 0, 0,
	)
	if err != nil {
		return fmt.Errorf("恢复房间停止状态失败: %w", err)
	}
	if updated {
		return nil
	}

	// A false CAS is expected when the failed write never changed the row. It
	// is also the safe result when another writer owns a newer identity; do not
	// issue a blind stopped update in either case. Distinguish the latter for
	// the caller so it can surface reconciliation instead of claiming a clean
	// rollback.
	current, err := roomStorage.GetByID(roomID)
	if err != nil {
		return fmt.Errorf("确认房间停止状态失败: %w", err)
	}
	if current == nil || (current.Status == "stopped" && current.PID == 0 && current.ProcessGeneration == 0) {
		return nil
	}
	if current.Status != attemptedStatus || current.PID != process.GetPID() ||
		(current.ProcessGeneration != 0 && current.ProcessGeneration != process.Generation()) {
		return fmt.Errorf("%w: 启动回滚时房间已切换到新运行身份", errRoomRuntimeIdentityChanged)
	}
	return fmt.Errorf("恢复房间停止状态未生效")
}

func respondStartedRoomStatusFailure(c interface {
	JSON(code int, obj any)
}, roomID int, process *utils.Process, attemptedStatus string, statusErr, cleanupErr error) {
	statusCode := http.StatusServiceUnavailable
	code := "ROOM_START_STATUS_UPDATE_FAILED"
	message := fmt.Sprintf("服务器进程已启动，但无法保存 %s 状态；已停止进程，请重试", attemptedStatus)
	if cleanupErr != nil {
		statusCode = http.StatusConflict
		code = "ROOM_START_ROLLBACK_FAILED"
		message = "服务器状态保存失败且启动回滚未完成，请人工核验后重试"
	}
	payload := gin.H{
		"success":        false,
		"code":           code,
		"message":        message,
		"roomId":         roomID,
		"status":         attemptedStatus,
		"retryable":      true,
		"statusError":    statusErr.Error(),
		"rollbackFailed": cleanupErr != nil,
	}
	if process != nil {
		payload["pid"] = process.GetPID()
	}
	if cleanupErr != nil {
		payload["rollbackError"] = cleanupErr.Error()
	}
	log.Printf("[ERROR] 房间 %d 启动状态 %s 持久化失败: %v; rollback=%v", roomID, attemptedStatus, statusErr, cleanupErr)
	c.JSON(statusCode, payload)
}
