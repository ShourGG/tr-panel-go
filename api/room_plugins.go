package api

import (
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/services"

	"github.com/gin-gonic/gin"
)

func GetRoomPlugins(c *gin.Context) {
	id, ok := parsePluginRoomID(c)
	if !ok {
		return
	}
	unlock := lockRoomMutation(id)
	defer unlock()

	pluginsDir, ok := resolveRoomPluginsDir(c, id)
	if !ok {
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    collectPluginsFromDir(pluginsDir),
	})
}

func AddRoomPlugin(c *gin.Context) {
	id, ok := parsePluginRoomID(c)
	if !ok {
		return
	}
	unlock := lockRoomMutation(id)
	defer unlock()

	pluginsDir, ok := resolveRoomPluginsDir(c, id)
	if !ok {
		return
	}

	file, ok := getUploadedPluginFile(c)
	if !ok {
		return
	}
	pluginName, err := validatePluginFileName(file.Filename)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("插件文件名无效"))
		return
	}
	if err := validateUploadedPluginForCurrentTShock(file); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}

	if err := ensurePluginDirectory(pluginsDir); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建插件目录失败: "+err.Error()))
		return
	}

	dst := filepath.Join(pluginsDir, pluginName)
	if err := atomicWriteUploadedPlugin(file, dst); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("保存插件失败: "+err.Error()))
		return
	}

	c.JSON(http.StatusOK, models.MessageResponse(fmt.Sprintf("插件 %s 已添加到房间 %d", pluginName, id)))
}

func DeleteRoomPlugin(c *gin.Context) {
	id, ok := parsePluginRoomID(c)
	if !ok {
		return
	}
	unlock := lockRoomMutation(id)
	defer unlock()

	pluginName, err := validatePluginFileName(c.Param("plugin"))
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("插件名称无效"))
		return
	}

	roomPluginsDir, ok := resolveRoomPluginsDir(c, id)
	if !ok {
		return
	}

	if err := validatePluginFilePath(roomPluginsDir, filepath.Join(roomPluginsDir, pluginName), true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("插件路径无效"))
		return
	}
	pluginPath := filepath.Join(roomPluginsDir, pluginName)
	info, err := os.Lstat(pluginPath)
	if errors.Is(err, os.ErrNotExist) {
		c.JSON(http.StatusNotFound, models.ErrorResponse("插件不存在"))
		return
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("插件不是普通文件"))
		return
	}
	if err := os.Remove(pluginPath); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("删除插件失败: "+err.Error()))
		return
	}

	c.JSON(http.StatusOK, models.MessageResponse(fmt.Sprintf("插件 %s 已从房间 %d 删除", pluginName, id)))
}

func CopyPluginFromShared(c *gin.Context) {
	id, ok := parsePluginRoomID(c)
	if !ok {
		return
	}
	// Shared plugin state is coordinator room 0. Acquire it before the concrete
	// room lock; CopyPluginServerPluginToRoom follows the same order.
	unlock := lockSharedPluginRoomMutation(id)
	defer unlock()

	var req struct {
		PluginName string `json:"pluginName" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("请求参数错误"))
		return
	}
	pluginName, err := validatePluginFileName(req.PluginName)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("插件名称无效"))
		return
	}

	roomPluginsDir, ok := resolveRoomPluginsDir(c, id)
	if !ok {
		return
	}

	sharedPluginsDir := services.GetPluginServerPluginsDir()
	if err := validatePluginDirectory(sharedPluginsDir, true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("共享插件目录无效"))
		return
	}
	srcPath := filepath.Join(sharedPluginsDir, pluginName)
	if err := validatePluginFilePath(sharedPluginsDir, srcPath, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, models.ErrorResponse("共享插件不存在: "+pluginName))
			return
		}
		c.JSON(http.StatusBadRequest, models.ErrorResponse("共享插件路径无效"))
		return
	}
	if _, err := validateRegularPluginSource(srcPath); err != nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("共享插件不存在: "+pluginName))
		return
	}
	if err := validatePluginFileForCurrentTShock(srcPath); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}

	if err := ensurePluginDirectory(roomPluginsDir); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("创建插件目录失败: "+err.Error()))
		return
	}

	dstPath := filepath.Join(roomPluginsDir, pluginName)
	if err := atomicCopyPluginFile(srcPath, dstPath); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("复制插件失败"))
		return
	}

	c.JSON(http.StatusOK, models.MessageResponse(fmt.Sprintf("插件 %s 已从共享目录复制到房间 %d", pluginName, id)))
}

func GetSharedPlugins(c *gin.Context) {
	unlock := lockPluginServerFiles()
	defer unlock()
	sharedPluginsDir := services.GetPluginServerPluginsDir()
	if err := validatePluginDirectory(sharedPluginsDir, true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("共享插件目录无效"))
		return
	}
	var plugins []map[string]interface{}
	if files, err := os.ReadDir(sharedPluginsDir); err == nil {
		for _, file := range files {
			pluginName, nameErr := validatePluginFileName(file.Name())
			if file.IsDir() || nameErr != nil || file.Type()&os.ModeSymlink != 0 {
				continue
			}
			if pathErr := validatePluginFilePath(sharedPluginsDir, filepath.Join(sharedPluginsDir, pluginName), false); pathErr == nil {
				info, infoErr := file.Info()
				if infoErr != nil || !info.Mode().IsRegular() {
					continue
				}
				plugins = append(plugins, map[string]interface{}{
					"name": pluginName,
					"size": info.Size(),
				})
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"plugins": plugins,
		"count":   len(plugins),
	})
}

func parsePluginRoomID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("无效的房间ID"))
		return 0, false
	}

	return id, true
}

func resolveRoomPluginsDir(c *gin.Context, id int) (string, bool) {
	room, err := roomStorage.GetByID(id)
	if err != nil || room == nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("房间不存在"))
		return "", false
	}
	if room.ServerType != "tshock" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("只有 TShock 服务器支持插件管理"))
		return "", false
	}

	roomDir := filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", id))
	roomTshockDir := filepath.Join(roomDir, "tshock")
	pluginsDir := filepath.Join(roomTshockDir, "ServerPlugins")
	if err := validatePluginDirectory(pluginsDir, true); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("插件目录路径无效"))
		return "", false
	}
	return pluginsDir, true
}

func collectPluginsFromDir(pluginsDir string) []map[string]interface{} {
	plugins := make([]map[string]interface{}, 0)
	disabledDir := filepath.Join(pluginsDir, "Disabled")

	if files, err := os.ReadDir(pluginsDir); err == nil {
		for _, file := range files {
			pluginName, nameErr := validatePluginFileName(file.Name())
			if file.IsDir() && file.Name() == "Disabled" {
				continue
			}
			if !file.IsDir() && nameErr == nil && file.Type()&os.ModeSymlink == 0 {
				info, infoErr := file.Info()
				if infoErr != nil || !info.Mode().IsRegular() {
					continue
				}
				plugins = append(plugins, map[string]interface{}{
					"name":       pluginName,
					"size":       info.Size(),
					"enabled":    true,
					"uploadTime": info.ModTime().Format("2006-01-02 15:04:05"),
				})
			}
		}
	}

	if files, err := os.ReadDir(disabledDir); err == nil {
		for _, file := range files {
			pluginName, nameErr := validatePluginFileName(file.Name())
			if !file.IsDir() && nameErr == nil && file.Type()&os.ModeSymlink == 0 {
				info, infoErr := file.Info()
				if infoErr != nil || !info.Mode().IsRegular() {
					continue
				}
				plugins = append(plugins, map[string]interface{}{
					"name":       pluginName,
					"size":       info.Size(),
					"enabled":    false,
					"uploadTime": info.ModTime().Format("2006-01-02 15:04:05"),
				})
			}
		}
	}

	return plugins
}

func getUploadedPluginFile(c *gin.Context) (*multipart.FileHeader, bool) {
	if err := validateRawPluginMultipartFilename(c.Request); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("插件文件名无效: "+err.Error()))
		return nil, false
	}
	file, err := c.FormFile("file")
	if err != nil {
		file, err = c.FormFile("plugin")
		if err != nil {
			c.JSON(http.StatusBadRequest, models.ErrorResponse("请上传插件文件"))
			return nil, false
		}
	}

	if _, err := validatePluginFileName(file.Filename); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("插件文件名无效"))
		return nil, false
	}
	if file.Size > maxPluginFileSize {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("插件文件超过 10 MB 限制"))
		return nil, false
	}

	return file, true
}
