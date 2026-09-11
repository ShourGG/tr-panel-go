package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"terraria-panel/models"
	"terraria-panel/utils"
)

const maxRoomCommandLength = 4096

// SendRoomCommand forwards one console line to a running vanilla, tModLoader,
// or room-scoped TShock process. The process transport is deliberately kept in
// utils so the API does not need to know whether the process uses stdin or a PTY.
func SendRoomCommand(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间 ID"))
		return
	}

	var req struct {
		Command string `json:"command" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("命令不能为空"))
		return
	}
	if containsCommandSeparator(req.Command) {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("命令不能包含换行符或空字符"))
		return
	}
	command := strings.TrimSpace(req.Command)
	if command == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("命令不能为空"))
		return
	}
	if len([]rune(command)) > maxRoomCommandLength {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(fmt.Sprintf("命令长度不能超过 %d 个字符", maxRoomCommandLength)))
		return
	}

	unlock := lockRoomMutation(id)
	defer unlock()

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
	if room.Status != "running" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("房间当前未运行"))
		return
	}

	process, exists := utils.GetProcess(id)
	if !exists || process == nil || !process.IsRunning() {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("房间当前未运行"))
		return
	}
	// A running room without a persisted generation is not commandable. PID
	// alone is not ownership proof: it can be recycled after a restart, and a
	// stale registry object can remain after its child exits. Keep the API
	// contract identical to scheduler/player dispatch and bind the write to the
	// exact current registry object and persisted generation.
	processPID := process.GetPID()
	processGeneration := process.Generation()
	if !process.IsCurrent() || room.PID <= 0 || room.ProcessGeneration == 0 ||
		processPID != room.PID || processGeneration == 0 ||
		processGeneration != room.ProcessGeneration {
		c.JSON(http.StatusConflict, models.ErrorResponse("房间运行进程已变化，请刷新状态后重试"))
		return
	}
	if err := process.SendCommandContextForGeneration(c.Request.Context(), room.ProcessGeneration, command); err != nil {
		c.JSON(roomCommandErrorStatus(err), models.ErrorResponse("命令发送失败: "+err.Error()))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":    true,
		"message":    "命令已发送",
		"roomId":     id,
		"serverType": normalizeRoomRuntimeType(room.ServerType),
	})
}

func roomCommandErrorStatus(err error) int {
	switch {
	// A bounded write may retain the underlying timeout/cancellation sentinel
	// while also reporting that bytes may already have reached the runtime. The
	// uncertainty status must win so callers do not blindly replay a command.
	case errors.Is(err, utils.ErrProcessCommandOutcomeUnknown):
		return http.StatusServiceUnavailable
	case errors.Is(err, utils.ErrProcessCommandTimeout):
		return http.StatusGatewayTimeout
	case errors.Is(err, utils.ErrProcessCommandCanceled):
		return http.StatusRequestTimeout
	case errors.Is(err, utils.ErrProcessGenerationMismatch), errors.Is(err, utils.ErrProcessNotRunning):
		return http.StatusConflict
	case errors.Is(err, utils.ErrProcessCommandTransportClosed):
		return http.StatusConflict
	case errors.Is(err, utils.ErrProcessCommandShortWrite), errors.Is(err, utils.ErrProcessCommandTransportStuck):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func containsCommandSeparator(value string) bool {
	return strings.ContainsAny(value, "\r\n\x00")
}
