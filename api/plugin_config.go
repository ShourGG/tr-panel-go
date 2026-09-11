package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/utils"
	"unicode"

	"github.com/gin-gonic/gin"
)

var pluginConfigAllowedExtensions = map[string]bool{
	".json":       true,
	".xml":        true,
	".txt":        true,
	".yml":        true,
	".yaml":       true,
	".toml":       true,
	".ini":        true,
	".conf":       true,
	".properties": true,
}

var pluginConfigMutation sync.Mutex

var pluginConfigExcludedDirs = map[string]bool{
	"serverplugins": true,
	"logs":          true,
	"backups":       true,
}

type pluginConfigFile struct {
	Name         string  `json:"name"`
	RelativePath string  `json:"relativePath"`
	Size         int64   `json:"size"`
	ModTime      int64   `json:"modTime"`
	Scope        string  `json:"scope"`
	Format       string  `json:"format"`
	PluginName   *string `json:"pluginName"`
	ReloadHint   string  `json:"reloadHint"`
	IsMain       bool    `json:"isMain"`
}

type pluginConfigContentResponse struct {
	Filename     string  `json:"filename"`
	RelativePath string  `json:"relativePath"`
	Scope        string  `json:"scope"`
	Format       string  `json:"format"`
	PluginName   *string `json:"pluginName"`
	ReloadHint   string  `json:"reloadHint"`
	IsMain       bool    `json:"isMain"`
	Content      string  `json:"content"`
	Size         int     `json:"size"`
}

type pluginConfigClassification struct {
	Scope      string
	PluginName *string
	ReloadHint string
	IsMain     bool
}

func GetPluginConfigs(c *gin.Context) {
	unlock := lockPluginServerFiles()
	defer unlock()
	files, err := discoverPluginConfigFiles(pluginConfigRoot())
	if err != nil {
		log.Printf("[ERROR] Failed to scan plugin config files: %v", err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取配置目录失败"))
		return
	}

	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"files": files,
	}))
}

func GetPluginConfigContent(c *gin.Context) {
	getPluginConfigContentByPath(c, c.Param("filename"))
}

func GetPluginConfigContentByQuery(c *gin.Context) {
	getPluginConfigContentByPath(c, c.Query("path"))
}

func SavePluginConfig(c *gin.Context) {
	savePluginConfigByPath(c, c.Param("filename"))
}

func SavePluginConfigByQuery(c *gin.Context) {
	savePluginConfigByPath(c, c.Query("path"))
}

func getPluginConfigContentByPath(c *gin.Context, requestedPath string) {
	unlock := lockPluginServerFiles()
	defer unlock()
	configPath, relativePath, err := resolvePluginConfigPath(requestedPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}

	fileInfo, err := os.Lstat(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, models.ErrorResponse("配置文件不存在"))
			return
		}
		log.Printf("[ERROR] Failed to stat config file %s: %v", relativePath, err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取配置文件失败"))
		return
	}
	if fileInfo.IsDir() || !fileInfo.Mode().IsRegular() || fileInfo.Mode()&os.ModeSymlink != 0 {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("不能读取目录"))
		return
	}

	content, err := os.ReadFile(configPath)
	if err != nil {
		log.Printf("[ERROR] Failed to read config file %s: %v", relativePath, err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取配置文件失败"))
		return
	}

	metadata := buildPluginConfigFile(relativePath, fileInfo)
	if metadata.Format == "json" {
		var jsonCheck interface{}
		if err := json.Unmarshal(content, &jsonCheck); err != nil {
			log.Printf("[WARN] Config file %s is not valid JSON: %v", relativePath, err)
		}
	}

	c.JSON(http.StatusOK, models.SuccessResponse(pluginConfigContentResponse{
		Filename:     metadata.Name,
		RelativePath: metadata.RelativePath,
		Scope:        metadata.Scope,
		Format:       metadata.Format,
		PluginName:   metadata.PluginName,
		ReloadHint:   metadata.ReloadHint,
		IsMain:       metadata.IsMain,
		Content:      string(content),
		Size:         len(content),
	}))
}

func savePluginConfigByPath(c *gin.Context, requestedPath string) {
	unlockShared := lockPluginServerFiles()
	defer unlockShared()
	configPath, relativePath, err := resolvePluginConfigPath(requestedPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse(err.Error()))
		return
	}

	var req struct {
		Content   string `json:"content" binding:"required"`
		HotReload bool   `json:"hotReload"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("请求参数错误: "+err.Error()))
		return
	}
	pluginConfigMutation.Lock()
	defer pluginConfigMutation.Unlock()

	fileInfo, err := os.Lstat(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, models.ErrorResponse("配置文件不存在"))
			return
		}
		log.Printf("[ERROR] Failed to stat config file %s: %v", relativePath, err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("保存配置文件失败"))
		return
	}
	if fileInfo.IsDir() || !fileInfo.Mode().IsRegular() || fileInfo.Mode()&os.ModeSymlink != 0 {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("不能保存目录"))
		return
	}

	metadata := buildPluginConfigFile(relativePath, fileInfo)
	if metadata.Format == "json" {
		var jsonCheck interface{}
		if err := json.Unmarshal([]byte(req.Content), &jsonCheck); err != nil {
			c.JSON(http.StatusBadRequest, models.ErrorResponse("JSON 格式错误: "+err.Error()))
			return
		}
	}

	backupPath := configPath + ".backup"
	if err := validatePluginFilePath(pluginConfigRoot(), backupPath, true); err != nil {
		log.Printf("[ERROR] Refusing unsafe config backup path %s: %v", relativePath, err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("配置备份路径无效"))
		return
	}
	if err := atomicCopyPluginFile(configPath, backupPath); err != nil {
		log.Printf("[ERROR] Failed to backup config file %s: %v", relativePath, err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("保存前备份配置失败"))
		return
	}
	log.Printf("[INFO] Backup created for config file %s", relativePath)

	if err := atomicWritePluginBytes(configPath, []byte(req.Content), fileInfo.Mode()); err != nil {
		log.Printf("[ERROR] Failed to save config file %s: %v", relativePath, err)
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("保存配置文件失败"))
		return
	}

	log.Printf("[INFO] Config file saved: %s", relativePath)

	if req.HotReload && metadata.ReloadHint == "reload-attempt" {
		p, exists := utils.GetProcess(0)
		if exists && p.IsRunning() {
			if err := p.SendCommandContextForGeneration(c.Request.Context(), p.Generation(), "reload"); err != nil {
				log.Printf("[ERROR] Failed to send reload command after saving %s: %v", relativePath, err)
				c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
					"message":  "配置已保存，但发送 reload 命令失败: " + err.Error(),
					"saved":    true,
					"reloaded": false,
				}))
				return
			}

			c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
				"message":  "配置已保存，并已发送 reload 命令。是否真正生效取决于该插件是否支持重载。",
				"saved":    true,
				"reloaded": true,
			}))
			return
		}

		c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
			"message":  "配置已保存（服务器未运行，未执行 reload 命令）",
			"saved":    true,
			"reloaded": false,
		}))
		return
	}

	messageText := "配置已保存"
	if metadata.ReloadHint == "restart-recommended" {
		messageText = "配置已保存，建议回到插件服首页重启服务端后生效"
	} else if metadata.ReloadHint == "unknown" {
		messageText = "配置已保存，是否需要 reload 或重启取决于该文件的实际用途"
	}

	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"message":  messageText,
		"saved":    true,
		"reloaded": false,
	}))
}

func discoverPluginConfigFiles(root string) ([]pluginConfigFile, error) {
	if err := validatePluginDirectory(root, true); err != nil {
		return nil, err
	}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []pluginConfigFile{}, nil
		}
		return nil, err
	}
	if !rootInfo.IsDir() {
		return nil, errors.New("配置目录不存在")
	}

	var files []pluginConfigFile
	err = filepath.WalkDir(root, func(currentPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("配置目录包含符号链接: %s", currentPath)
		}
		if entry.IsDir() {
			if currentPath != root && pluginConfigExcludedDirs[strings.ToLower(entry.Name())] {
				return filepath.SkipDir
			}
			if err := validatePluginDirectory(currentPath, false); err != nil {
				return err
			}
			return nil
		}

		fileInfo, err := entry.Info()
		if err != nil {
			return err
		}
		if !fileInfo.Mode().IsRegular() {
			return nil
		}

		relativePath, err := filepath.Rel(root, currentPath)
		if err != nil {
			return err
		}

		normalizedPath := normalizePluginConfigRelativePath(relativePath)
		if normalizedPath == "" || normalizedPath == "." {
			return nil
		}

		if !pluginConfigAllowedExtensions[strings.ToLower(filepath.Ext(normalizedPath))] {
			return nil
		}
		if err := validatePluginFilePath(root, currentPath, false); err != nil {
			return err
		}

		files = append(files, buildPluginConfigFile(normalizedPath, fileInfo))
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(files, func(i, j int) bool {
		leftRank := pluginConfigScopeRank(files[i].Scope)
		rightRank := pluginConfigScopeRank(files[j].Scope)
		if leftRank != rightRank {
			return leftRank < rightRank
		}
		return strings.ToLower(files[i].RelativePath) < strings.ToLower(files[j].RelativePath)
	})

	return files, nil
}

func buildPluginConfigFile(relativePath string, fileInfo os.FileInfo) pluginConfigFile {
	normalizedPath := normalizePluginConfigRelativePath(relativePath)
	classification := classifyPluginConfig(normalizedPath)
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(normalizedPath)), ".")

	return pluginConfigFile{
		Name:         path.Base(normalizedPath),
		RelativePath: normalizedPath,
		Size:         fileInfo.Size(),
		ModTime:      fileInfo.ModTime().Unix(),
		Scope:        classification.Scope,
		Format:       ext,
		PluginName:   classification.PluginName,
		ReloadHint:   classification.ReloadHint,
		IsMain:       classification.IsMain,
	}
}

func classifyPluginConfig(relativePath string) pluginConfigClassification {
	normalizedPath := strings.ToLower(normalizePluginConfigRelativePath(relativePath))

	switch normalizedPath {
	case "config.json":
		return pluginConfigClassification{
			Scope:      "tshock-core",
			ReloadHint: "restart-recommended",
			IsMain:     true,
		}
	case "sscconfig.json":
		return pluginConfigClassification{
			Scope:      "ssc",
			ReloadHint: "restart-recommended",
			IsMain:     true,
		}
	}

	pluginName := inferPluginName(relativePath)
	if pluginName != nil {
		return pluginConfigClassification{
			Scope:      "plugin",
			PluginName: pluginName,
			ReloadHint: "reload-attempt",
		}
	}

	return pluginConfigClassification{
		Scope:      "unknown",
		ReloadHint: "unknown",
	}
}

func inferPluginName(relativePath string) *string {
	normalizedPath := normalizePluginConfigRelativePath(relativePath)
	segments := strings.Split(normalizedPath, "/")
	if len(segments) > 1 && segments[0] != "" {
		name := segments[0]
		return &name
	}

	baseName := strings.TrimSuffix(path.Base(normalizedPath), path.Ext(normalizedPath))
	baseName = strings.TrimSpace(baseName)
	if baseName == "" {
		return nil
	}

	return &baseName
}

func pluginConfigRoot() string {
	return filepath.Join(config.ServersDir, "tshock")
}

func resolvePluginConfigPath(requestedPath string) (string, string, error) {
	relativePath := normalizePluginConfigRelativePath(requestedPath)
	if relativePath == "" || relativePath == "." {
		return "", "", errors.New("缺少配置文件路径")
	}

	if !pluginConfigAllowedExtensions[strings.ToLower(filepath.Ext(relativePath))] {
		return "", "", errors.New("只允许读取和保存文本配置文件")
	}

	root := filepath.Clean(pluginConfigRoot())
	resolvedPath := filepath.Clean(filepath.Join(root, filepath.FromSlash(relativePath)))
	if !pluginPathWithin(root, resolvedPath) {
		return "", "", errors.New("非法的文件路径")
	}
	if err := validatePluginDirectory(root, true); err != nil {
		return "", "", fmt.Errorf("配置根目录路径无效: %w", err)
	}
	if err := validatePluginFilePath(root, resolvedPath, true); err != nil {
		return "", "", fmt.Errorf("配置文件路径无效: %w", err)
	}

	return resolvedPath, relativePath, nil
}

func normalizePluginConfigRelativePath(value string) string {
	normalized := strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if normalized == "" || strings.ContainsRune(normalized, '\x00') || filepath.IsAbs(filepath.FromSlash(normalized)) || filepath.VolumeName(filepath.FromSlash(normalized)) != "" {
		return ""
	}
	segments := strings.Split(normalized, "/")
	if len(segments) == 0 {
		return ""
	}
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." || segment != strings.TrimSpace(segment) || strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
			return ""
		}
		if strings.ContainsAny(segment, `<>:"|?*`) {
			return ""
		}
		for _, r := range segment {
			if unicode.IsControl(r) {
				return ""
			}
		}
		stem := strings.ToUpper(strings.TrimRight(segment, ". "))
		switch stem {
		case "CON", "PRN", "AUX", "NUL", "CLOCK$":
			return ""
		}
		if len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9' {
			return ""
		}
	}
	return strings.Join(segments, "/")
}

func pluginConfigScopeRank(scope string) int {
	switch scope {
	case "tshock-core":
		return 0
	case "ssc":
		return 1
	case "plugin":
		return 2
	default:
		return 3
	}
}
