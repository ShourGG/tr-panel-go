package api

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/utils"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	maxArchiveEntries          = 5000
	maxArchiveSingleFileSize   = 256 << 20
	maxArchiveTotalExtractSize = 512 << 20
)

var (
	errDeleteQuarantineMutation = errors.New("删除隔离目录不允许通过文件管理器修改")
	errRoomMutationOwnership    = errors.New("房间私有文件不能移出原房间或跨房间移动")
	errRoomMutationNotFound     = errors.New("房间不存在")
)

type zipExtractionEntry struct {
	file       *zip.File
	cleanName  string
	outputPath string
}

type zipExtractionPlan struct {
	reader      *zip.ReadCloser
	archivePath string
	archiveInfo os.FileInfo
	entries     []zipExtractionEntry
	roomIDs     []int
}

func resolveDataPath(paths ...string) (string, error) {
	base := filepath.Clean(config.DataDir)
	target := base

	for _, p := range paths {
		target = filepath.Join(target, p)
	}

	target = filepath.Clean(target)
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return "", err
	}

	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("illegal path")
	}

	return target, nil
}

// managedRoomMutationID maps every file-manager path that belongs to a room
// onto the same lifecycle key used by start/stop/delete. The mapping is kept
// deliberately narrow: shared files remain independent, while the room
// directory, generated config, and room log cannot race room deletion.
func managedRoomMutationID(target string) (int, bool, error) {
	base, err := filepath.Abs(filepath.Clean(config.DataDir))
	if err != nil {
		return 0, false, err
	}
	absoluteTarget, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return 0, false, err
	}
	relative, err := filepath.Rel(base, absoluteTarget)
	if err != nil {
		return 0, false, err
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return 0, false, errors.New("illegal path")
	}
	if relative == "." {
		return 0, false, nil
	}

	parts := strings.Split(filepath.Clean(relative), string(filepath.Separator))
	if len(parts) > 0 && strings.EqualFold(parts[0], ".delete-quarantine") {
		return 0, false, errDeleteQuarantineMutation
	}
	if len(parts) < 2 {
		return 0, false, nil
	}

	switch {
	case strings.EqualFold(parts[0], "rooms"):
		roomID, ok := parseManagedRoomArtifact(parts[1], "")
		return roomID, ok, nil
	case strings.EqualFold(parts[0], "logs") && len(parts) == 2:
		roomID, ok := parseManagedRoomArtifact(parts[1], ".log")
		return roomID, ok, nil
	case strings.EqualFold(parts[0], "configs") && len(parts) == 2:
		for _, suffix := range []string{"-config.txt", "-tshock.properties", tModLoaderRoomConfigSuffix} {
			if roomID, ok := parseManagedRoomArtifact(parts[1], suffix); ok {
				return roomID, true, nil
			}
		}
	}
	return 0, false, nil
}

// isManagedRoomLogPath reports whether target is a room's console log,
// logs/room-N.log under the data directory.
func isManagedRoomLogPath(target string) bool {
	base, err := filepath.Abs(filepath.Clean(config.DataDir))
	if err != nil {
		return false
	}
	absoluteTarget, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(base, absoluteTarget)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.Clean(relative), string(filepath.Separator))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "logs") {
		return false
	}
	_, ok := parseManagedRoomArtifact(parts[1], ".log")
	return ok
}

func parseManagedRoomArtifact(name string, suffix string) (int, bool) {
	lowerName := strings.ToLower(name)
	lowerSuffix := strings.ToLower(suffix)
	if !strings.HasPrefix(lowerName, "room-") || !strings.HasSuffix(lowerName, lowerSuffix) {
		return 0, false
	}
	digits := strings.TrimSuffix(strings.TrimPrefix(lowerName, "room-"), lowerSuffix)
	if digits == "" {
		return 0, false
	}
	for _, character := range digits {
		if character < '0' || character > '9' {
			return 0, false
		}
	}
	roomID, err := strconv.Atoi(digits)
	return roomID, err == nil && roomID > 0
}

func managedRoomMutationIDs(paths ...string) ([]int, error) {
	seen := make(map[int]struct{})
	for _, path := range paths {
		roomID, owned, err := managedRoomMutationID(path)
		if err != nil {
			return nil, err
		}
		if owned {
			seen[roomID] = struct{}{}
		}
	}
	roomIDs := make([]int, 0, len(seen))
	for roomID := range seen {
		roomIDs = append(roomIDs, roomID)
	}
	sort.Ints(roomIDs)
	return roomIDs, nil
}

func mergeRoomMutationIDs(groups ...[]int) []int {
	seen := make(map[int]struct{})
	for _, group := range groups {
		for _, roomID := range group {
			if roomID > 0 {
				seen[roomID] = struct{}{}
			}
		}
	}
	roomIDs := make([]int, 0, len(seen))
	for roomID := range seen {
		roomIDs = append(roomIDs, roomID)
	}
	sort.Ints(roomIDs)
	return roomIDs
}

func lockRoomMutationIDs(roomIDs []int) func() {
	roomIDs = mergeRoomMutationIDs(roomIDs)
	unlocks := make([]func(), 0, len(roomIDs))
	for _, roomID := range roomIDs {
		unlocks = append(unlocks, lockRoomMutation(roomID))
	}
	return func() {
		for index := len(unlocks) - 1; index >= 0; index-- {
			unlocks[index]()
		}
	}
}

func validateRoomMutationIDs(roomIDs []int) error {
	if len(roomIDs) == 0 {
		return nil
	}
	if roomStorage == nil {
		return errors.New("房间存储未初始化")
	}
	for _, roomID := range mergeRoomMutationIDs(roomIDs) {
		room, err := roomStorage.GetByID(roomID)
		if err != nil {
			return fmt.Errorf("读取房间 %d 失败: %w", roomID, err)
		}
		if room == nil {
			return fmt.Errorf("%w: %d", errRoomMutationNotFound, roomID)
		}
	}
	return nil
}

func respondFileMutationError(c *gin.Context, message string, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, errDeleteQuarantineMutation), errors.Is(err, errRoomMutationOwnership),
		errors.Is(err, errManagedPathAlias), errors.Is(err, errManagedPathOutside),
		errors.Is(err, errManagedPathNotRegular):
		status = http.StatusBadRequest
	case errors.Is(err, errRoomMutationNotFound):
		status = http.StatusNotFound
	case errors.Is(err, os.ErrNotExist):
		status = http.StatusNotFound
	case isConflictError(err):
		status = http.StatusConflict
	}
	c.JSON(status, models.ErrorResponse(message+": "+err.Error()))
}

func isConflictError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "同名文件")
}

func sanitizeZipEntryName(name string) (string, error) {
	normalized := strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if normalized == "" {
		return "", errors.New("empty entry")
	}

	cleanName := filepath.Clean(filepath.FromSlash(normalized))
	if cleanName == "." || cleanName == "" {
		return "", errors.New("empty entry")
	}
	if filepath.IsAbs(cleanName) || cleanName == ".." || strings.HasPrefix(cleanName, ".."+string(filepath.Separator)) {
		return "", errors.New("illegal entry path")
	}

	return cleanName, nil
}

func createZipHeaderFromFile(info os.FileInfo, archivePath string) (*zip.FileHeader, error) {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return nil, err
	}

	header.Name = filepath.ToSlash(archivePath)
	if info.IsDir() {
		header.Name += "/"
		header.Method = zip.Store
	} else {
		header.Method = zip.Deflate
	}

	return header, nil
}

func addPathToZip(zipWriter *zip.Writer, sourcePath string, archivePath string) error {
	info, err := validateManagedPathTarget(config.DataDir, sourcePath, false)
	if err != nil {
		return err
	}
	if info == nil {
		return os.ErrNotExist
	}

	header, err := createZipHeaderFromFile(info, archivePath)
	if err != nil {
		return err
	}

	writer, err := zipWriter.CreateHeader(header)
	if err != nil {
		return err
	}

	if info.IsDir() {
		return nil
	}

	file, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = io.Copy(writer, file)
	return err
}

func streamZipArchive(c *gin.Context, sourcePath string, includeRoot bool) error {
	info, err := validateManagedPathTarget(config.DataDir, sourcePath, false)
	if err != nil {
		return err
	}
	if info == nil {
		return os.ErrNotExist
	}

	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", getManagedDownloadName(info, true)))

	zipWriter := zip.NewWriter(c.Writer)
	defer zipWriter.Close()

	if !info.IsDir() {
		return addPathToZip(zipWriter, sourcePath, info.Name())
	}

	rootName := info.Name()
	if includeRoot {
		if err := addPathToZip(zipWriter, sourcePath, rootName); err != nil {
			return err
		}
	}

	return filepath.Walk(sourcePath, func(path string, fileInfo os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == sourcePath {
			return nil
		}
		if _, err := validateManagedPathTarget(config.DataDir, path, false); err != nil {
			return err
		}

		relativePath, err := filepath.Rel(sourcePath, path)
		if err != nil {
			return err
		}

		archivePath := relativePath
		if includeRoot {
			archivePath = filepath.Join(rootName, relativePath)
		}

		return addPathToZip(zipWriter, path, archivePath)
	})
}

func prepareZipExtraction(archivePath string, destinationDir string) (_ *zipExtractionPlan, returnErr error) {
	archiveInfo, err := validateManagedRegularFile(config.DataDir, archivePath, false)
	if err != nil {
		return nil, err
	}
	if archiveInfo == nil {
		return nil, os.ErrNotExist
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, err
	}
	defer func() {
		if returnErr != nil {
			_ = reader.Close()
		}
	}()
	// Opening the archive is itself a TOCTOU boundary. Recheck the path
	// identity after OpenReader so a replacement cannot make the plan refer to
	// a different file than the one that was preflighted.
	openedInfo, err := validateManagedRegularFile(config.DataDir, archivePath, false)
	if err != nil {
		return nil, err
	}
	if openedInfo == nil || !os.SameFile(archiveInfo, openedInfo) {
		return nil, fmt.Errorf("压缩包在打开期间发生变化: %s", archivePath)
	}

	if len(reader.File) == 0 {
		return nil, errors.New("压缩包为空")
	}

	var (
		entryCount       int
		totalExtractSize uint64
		entries          = make([]zipExtractionEntry, 0, len(reader.File))
		outputPaths      = make([]string, 0, len(reader.File))
	)

	for _, file := range reader.File {
		cleanName, err := sanitizeZipEntryName(file.Name)
		if err != nil {
			return nil, fmt.Errorf("压缩包包含非法路径: %s", file.Name)
		}

		entryCount++
		if entryCount > maxArchiveEntries {
			return nil, fmt.Errorf("压缩包文件数量超过限制（最多 %d 个）", maxArchiveEntries)
		}

		if !file.FileInfo().IsDir() {
			if file.UncompressedSize64 > maxArchiveSingleFileSize {
				return nil, fmt.Errorf("压缩包内文件 %s 超过大小限制", cleanName)
			}
			totalExtractSize += file.UncompressedSize64
			if totalExtractSize > maxArchiveTotalExtractSize {
				return nil, fmt.Errorf("压缩包解压后总大小超过限制（最多 %d MB）", maxArchiveTotalExtractSize>>20)
			}
		}

		outputPath := filepath.Join(destinationDir, cleanName)
		relativeOutputPath, err := filepath.Rel(config.DataDir, outputPath)
		if err != nil {
			return nil, errors.New("压缩包包含越界路径")
		}
		resolvedOutputPath, err := resolveDataPath(relativeOutputPath)
		if err != nil || filepath.Clean(resolvedOutputPath) != filepath.Clean(outputPath) {
			return nil, errors.New("压缩包包含越界路径")
		}
		if _, _, err := managedRoomMutationID(outputPath); err != nil {
			return nil, err
		}

		entries = append(entries, zipExtractionEntry{file: file, cleanName: cleanName, outputPath: outputPath})
		outputPaths = append(outputPaths, outputPath)
	}

	roomIDs, err := managedRoomMutationIDs(outputPaths...)
	if err != nil {
		return nil, err
	}
	return &zipExtractionPlan{
		reader:      reader,
		archivePath: archivePath,
		archiveInfo: archiveInfo,
		entries:     entries,
		roomIDs:     roomIDs,
	}, nil
}

func (plan *zipExtractionPlan) close() {
	if plan != nil && plan.reader != nil {
		_ = plan.reader.Close()
	}
}

// extract performs both the collision check and all writes. Its caller must
// already hold every lifecycle lock in plan.roomIDs.
func (plan *zipExtractionPlan) extract(overwrite bool) (int, error) {
	if plan == nil || plan.reader == nil {
		return 0, errors.New("压缩包读取计划不可用")
	}
	if plan.archivePath != "" {
		currentInfo, err := validateManagedRegularFile(config.DataDir, plan.archivePath, false)
		if err != nil {
			return 0, err
		}
		if currentInfo == nil || plan.archiveInfo == nil || !os.SameFile(plan.archiveInfo, currentInfo) {
			return 0, fmt.Errorf("压缩包在解压期间发生变化: %s", plan.archivePath)
		}
	}
	if !overwrite {
		conflicts := make([]string, 0, 5)
		for _, entry := range plan.entries {
			info, err := validateManagedPathTarget(config.DataDir, entry.outputPath, true)
			if err != nil {
				return 0, err
			}
			if info != nil {
				conflicts = append(conflicts, entry.cleanName)
				if len(conflicts) >= 5 {
					break
				}
			}
		}
		if len(conflicts) > 0 {
			return 0, fmt.Errorf("同名文件已存在：%s", strings.Join(conflicts, "、"))
		}
	}

	extractedFiles := 0
	for _, entry := range plan.entries {
		if entry.file.FileInfo().IsDir() {
			if _, err := validateManagedPathTarget(config.DataDir, entry.outputPath, true); err != nil {
				return extractedFiles, err
			}
			if err := os.MkdirAll(entry.outputPath, 0755); err != nil {
				return extractedFiles, err
			}
			if _, err := validateManagedPathTarget(config.DataDir, entry.outputPath, false); err != nil {
				return extractedFiles, err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(entry.outputPath), 0755); err != nil {
			return extractedFiles, err
		}
		if _, err := validateManagedPathTarget(config.DataDir, entry.outputPath, true); err != nil {
			return extractedFiles, err
		}

		readerHandle, err := entry.file.Open()
		if err != nil {
			return extractedFiles, err
		}

		fileMode := entry.file.Mode().Perm()
		if fileMode == 0 {
			fileMode = 0644
		}
		if !overwrite {
			if info, statErr := os.Lstat(entry.outputPath); statErr == nil {
				_ = readerHandle.Close()
				if managedPathIsReparsePoint(info) || info.Mode()&os.ModeSymlink != 0 {
					return extractedFiles, fmt.Errorf("%w: %s", errManagedPathAlias, entry.outputPath)
				}
				return extractedFiles, fmt.Errorf("同名文件已存在：%s", entry.cleanName)
			} else if !os.IsNotExist(statErr) {
				_ = readerHandle.Close()
				return extractedFiles, statErr
			}
		}
		if err := writeManagedFileAtomic(entry.outputPath, readerHandle, fileMode, int64(maxArchiveSingleFileSize)); err != nil {
			_ = readerHandle.Close()
			return extractedFiles, err
		}
		if err := readerHandle.Close(); err != nil {
			return extractedFiles, err
		}
		extractedFiles++
	}

	return extractedFiles, nil
}

func extractZipArchive(archivePath string, destinationDir string, overwrite bool) (int, error) {
	plan, err := prepareZipExtraction(archivePath, destinationDir)
	if err != nil {
		return 0, err
	}
	defer plan.close()

	unlock := lockRoomMutationIDs(plan.roomIDs)
	defer unlock()
	if err := validateRoomMutationIDs(plan.roomIDs); err != nil {
		return 0, err
	}
	return plan.extract(overwrite)
}

func ListFiles(c *gin.Context) {
	relativePath := c.Query("path")
	if relativePath == "" {
		relativePath = "."
	}

	fullPath, err := resolveDataPath(relativePath)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法目录路径"))
		return
	}
	unlock, err := lockManagedRoomRead(fullPath)
	if err != nil {
		respondFileMutationError(c, "读取目录失败", err)
		return
	}
	defer unlock()
	if _, err := validateManagedPathTarget(config.DataDir, fullPath, true); err != nil {
		respondFileMutationError(c, "读取目录失败", err)
		return
	}

	if _, err := os.Stat(fullPath); os.IsNotExist(err) {
		c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
			"path":   relativePath,
			"files":  []gin.H{},
			"exists": false,
		}))
		return
	}

	entries, err := os.ReadDir(fullPath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("读取目录失败: "+err.Error()))
		return
	}

	files := []gin.H{}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}

		files = append(files, gin.H{
			"name":        entry.Name(),
			"isDir":       entry.IsDir(),
			"isDirectory": entry.IsDir(),
			"size":        info.Size(),
			"modifiedAt":  info.ModTime().Format(time.RFC3339),
			"path":        filepath.ToSlash(filepath.Join(strings.TrimPrefix(relativePath, "./"), entry.Name())),
		})
	}

	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"path":   relativePath,
		"files":  files,
		"exists": true,
	}))
}

func ReadFile(c *gin.Context) {
	relativePath := c.Query("path")
	if relativePath == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("缺少文件路径"))
		return
	}

	fullPath, err := resolveDataPath(relativePath)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法文件路径"))
		return
	}
	unlock, err := lockManagedRoomRead(fullPath)
	if err != nil {
		respondFileMutationError(c, "读取文件失败", err)
		return
	}
	defer unlock()
	if _, err := validateManagedRegularFile(config.DataDir, fullPath, false); err != nil {
		respondFileMutationError(c, "读取文件失败", err)
		return
	}

	file, err := os.Open(fullPath)
	if err != nil {
		respondFileMutationError(c, "读取文件失败", err)
		return
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		respondFileMutationError(c, "读取文件失败", err)
		return
	}
	text := string(content)
	if isManagedRoomLogPath(fullPath) {
		// A room log keeps the capture class markers; the file viewer shows
		// every captured line as "[STDOUT] " / "[STDERR] " like the console.
		// Downloading the file returns it unchanged, and WriteFile refuses to
		// save the shown text back.
		text = utils.DisplayRoomLogText(text)
	}

	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"path":    relativePath,
		"content": text,
	}))
}

func WriteFile(c *gin.Context) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误"))
		return
	}

	fullPath, err := resolveDataPath(req.Path)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法文件路径"))
		return
	}
	if isManagedRoomLogPath(fullPath) {
		// The file viewer shows a room log without its capture class
		// markers (ReadFile), so saving it back would turn every Part and
		// Uncertain line into a Whole one and shrink the file under the log
		// monitor, which would then read it again from the start.
		c.JSON(http.StatusBadRequest, models.ErrorResponse("房间控制台日志为只读，不能在文件管理器中保存"))
		return
	}
	roomIDs, err := managedRoomMutationIDs(fullPath)
	if err != nil {
		respondFileMutationError(c, "拒绝写入文件", err)
		return
	}
	unlock := lockRoomMutationIDs(roomIDs)
	defer unlock()
	if err := validateRoomMutationIDs(roomIDs); err != nil {
		respondFileMutationError(c, "写入文件失败", err)
		return
	}
	if _, err := validateManagedPathTarget(config.DataDir, fullPath, true); err != nil {
		respondFileMutationError(c, "拒绝写入文件", err)
		return
	}

	if err := writeManagedFileAtomic(fullPath, strings.NewReader(req.Content), 0644, 0); err != nil {
		respondFileMutationError(c, "写入文件失败", err)
		return
	}

	c.JSON(http.StatusOK, models.MessageResponse("文件保存成功"))
}

func UploadFile(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("获取文件失败"))
		return
	}

	targetPath := c.PostForm("path")
	if targetPath == "" {
		targetPath = "."
	}
	extractAfterUpload := strings.EqualFold(c.PostForm("extract"), "true")

	fileName := filepath.Base(file.Filename)
	if fileName == "" || fileName == "." {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法文件名"))
		return
	}
	if extractAfterUpload && !strings.EqualFold(filepath.Ext(fileName), ".zip") {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("仅支持对 zip 文件执行自动解压"))
		return
	}

	fullPath, err := resolveDataPath(targetPath, fileName)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法上传路径"))
		return
	}
	targetRoomIDs, err := managedRoomMutationIDs(fullPath)
	if err != nil {
		respondFileMutationError(c, "拒绝上传文件", err)
		return
	}
	unlockTarget := lockRoomMutationIDs(targetRoomIDs)
	defer unlockTarget()
	if err := validateRoomMutationIDs(targetRoomIDs); err != nil {
		respondFileMutationError(c, "上传文件失败", err)
		return
	}

	if _, err := validateManagedPathTarget(config.DataDir, fullPath, true); err != nil {
		respondFileMutationError(c, "拒绝上传文件", err)
		return
	}

	if err := saveManagedUploadedFile(file, fullPath); err != nil {
		respondFileMutationError(c, "保存文件失败", err)
		return
	}

	responseData := gin.H{
		"path": fileName,
	}

	if extractAfterUpload {
		plan, err := prepareZipExtraction(fullPath, filepath.Dir(fullPath))
		if err != nil {
			respondFileMutationError(c, "文件已上传，但自动解压失败", err)
			return
		}
		defer plan.close()

		additionalRoomIDs := make([]int, 0, len(plan.roomIDs))
		heldRoomIDs := make(map[int]struct{}, len(targetRoomIDs))
		for _, roomID := range targetRoomIDs {
			heldRoomIDs[roomID] = struct{}{}
		}
		for _, roomID := range plan.roomIDs {
			if _, held := heldRoomIDs[roomID]; !held {
				additionalRoomIDs = append(additionalRoomIDs, roomID)
			}
		}
		// A ZIP stored inside one room can only extract below that same room.
		// Reject an unexpected ownership transition instead of taking a lower
		// lifecycle key while a higher key is already held.
		if len(targetRoomIDs) > 0 && len(additionalRoomIDs) > 0 {
			respondFileMutationError(c, "文件已上传，但自动解压失败", errRoomMutationOwnership)
			return
		}
		unlockAdditional := lockRoomMutationIDs(additionalRoomIDs)
		defer unlockAdditional()
		if err := validateRoomMutationIDs(mergeRoomMutationIDs(targetRoomIDs, additionalRoomIDs)); err != nil {
			respondFileMutationError(c, "文件已上传，但自动解压失败", err)
			return
		}
		extractedFiles, err := plan.extract(false)
		if err != nil {
			respondFileMutationError(c, "文件已上传，但自动解压失败", err)
			return
		}

		responseData["extractedFiles"] = extractedFiles
		responseData["uploadedArchive"] = fileName
		c.JSON(http.StatusOK, models.SuccessResponse(responseData))
		return
	}

	c.JSON(http.StatusOK, models.SuccessResponse(responseData))
}

func RenameFile(c *gin.Context) {
	var req struct {
		OldPath string `json:"oldPath"`
		NewPath string `json:"newPath"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误"))
		return
	}
	if strings.TrimSpace(req.OldPath) == "" || strings.TrimSpace(req.NewPath) == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("缺少路径参数"))
		return
	}
	oldFull, err := resolveDataPath(req.OldPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法源路径"))
		return
	}
	newFull, err := resolveDataPath(req.NewPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法目标路径"))
		return
	}
	oldRoomID, oldOwned, err := managedRoomMutationID(oldFull)
	if err != nil {
		respondFileMutationError(c, "拒绝重命名", err)
		return
	}
	newRoomID, newOwned, err := managedRoomMutationID(newFull)
	if err != nil {
		respondFileMutationError(c, "拒绝重命名", err)
		return
	}
	roomIDs, err := managedRoomMutationIDs(oldFull, newFull)
	if err != nil {
		respondFileMutationError(c, "拒绝重命名", err)
		return
	}
	unlock := lockRoomMutationIDs(roomIDs)
	defer unlock()
	if _, err := validateManagedPathTarget(config.DataDir, oldFull, false); err != nil {
		respondFileMutationError(c, "拒绝重命名", err)
		return
	}
	// Ownership is a policy decision, not a filesystem-existence decision.
	// Check it before validating the destination parent so a cross-room move
	// is rejected consistently even when the other room directory is absent.
	if oldOwned != newOwned || (oldOwned && oldRoomID != newRoomID) {
		respondFileMutationError(c, "拒绝重命名", errRoomMutationOwnership)
		return
	}
	if _, err := validateManagedPathTarget(config.DataDir, filepath.Dir(newFull), false); err != nil {
		respondFileMutationError(c, "拒绝重命名", err)
		return
	}
	if _, err := validateManagedPathTarget(config.DataDir, newFull, true); err != nil {
		respondFileMutationError(c, "拒绝重命名", err)
		return
	}
	if err := validateRoomMutationIDs(roomIDs); err != nil {
		respondFileMutationError(c, "重命名失败", err)
		return
	}
	if _, err := os.Stat(oldFull); os.IsNotExist(err) {
		c.JSON(http.StatusNotFound, models.ErrorResponse("源文件不存在"))
		return
	}
	if _, err := os.Stat(newFull); err == nil {
		c.JSON(http.StatusConflict, models.ErrorResponse("目标文件已存在"))
		return
	}
	if err := os.Rename(oldFull, newFull); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("重命名失败: "+err.Error()))
		return
	}
	c.JSON(http.StatusOK, models.MessageResponse("重命名成功"))
}

func DeleteFile(c *gin.Context) {
	relativePath := c.Query("path")
	if relativePath == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("缺少文件路径"))
		return
	}

	fullPath, err := resolveDataPath(relativePath)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法文件路径"))
		return
	}
	roomIDs, err := managedRoomMutationIDs(fullPath)
	if err != nil {
		respondFileMutationError(c, "拒绝删除文件", err)
		return
	}
	unlock := lockRoomMutationIDs(roomIDs)
	defer unlock()
	if err := validateRoomMutationIDs(roomIDs); err != nil {
		respondFileMutationError(c, "删除文件失败", err)
		return
	}
	if _, err := validateManagedPathTarget(config.DataDir, fullPath, false); err != nil {
		respondFileMutationError(c, "拒绝删除文件", err)
		return
	}

	if err := os.Remove(fullPath); err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("删除文件失败: "+err.Error()))
		return
	}

	c.JSON(http.StatusOK, models.MessageResponse("文件删除成功"))
}

func ExtractFile(c *gin.Context) {
	var req struct {
		Path      string `json:"path"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("参数错误"))
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("缺少压缩包路径"))
		return
	}
	if !strings.EqualFold(filepath.Ext(req.Path), ".zip") {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("当前仅支持解压 zip 文件"))
		return
	}

	fullPath, err := resolveDataPath(req.Path)
	if err != nil {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("非法压缩包路径"))
		return
	}
	if _, err := validateManagedRegularFile(config.DataDir, fullPath, false); err != nil {
		respondFileMutationError(c, "拒绝解压", err)
		return
	}
	sourceRoomIDs, err := managedRoomMutationIDs(fullPath)
	if err != nil {
		respondFileMutationError(c, "拒绝解压", err)
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		c.JSON(http.StatusNotFound, models.ErrorResponse("压缩包不存在"))
		return
	}
	if info.IsDir() {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("只能解压 zip 文件"))
		return
	}

	plan, err := prepareZipExtraction(fullPath, filepath.Dir(fullPath))
	if err != nil {
		respondFileMutationError(c, "解压失败", err)
		return
	}
	defer plan.close()

	if len(sourceRoomIDs) > 0 && !reflectSameRoomOwnership(sourceRoomIDs, plan.roomIDs) {
		respondFileMutationError(c, "解压失败", errRoomMutationOwnership)
		return
	}
	roomIDs := mergeRoomMutationIDs(sourceRoomIDs, plan.roomIDs)
	unlock := lockRoomMutationIDs(roomIDs)
	defer unlock()
	if err := validateRoomMutationIDs(roomIDs); err != nil {
		respondFileMutationError(c, "解压失败", err)
		return
	}
	extractedFiles, err := plan.extract(req.Overwrite)
	if err != nil {
		respondFileMutationError(c, "解压失败", err)
		return
	}

	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"path":           req.Path,
		"extractedFiles": extractedFiles,
	}))
}

func reflectSameRoomOwnership(sourceRoomIDs []int, outputRoomIDs []int) bool {
	allowed := make(map[int]struct{}, len(sourceRoomIDs))
	for _, roomID := range sourceRoomIDs {
		allowed[roomID] = struct{}{}
	}
	for _, roomID := range outputRoomIDs {
		if _, ok := allowed[roomID]; !ok {
			return false
		}
	}
	return true
}

func DownloadFile(c *gin.Context) {
	relativePath := c.Query("path")
	if strings.TrimSpace(relativePath) == "" {
		c.JSON(http.StatusBadRequest, models.ErrorResponse("缺少文件路径"))
		return
	}

	archiveDownload := strings.EqualFold(c.DefaultQuery("archive", "false"), "true")
	if err := serveManagedFileDownload(c, relativePath, archiveDownload); err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			c.JSON(http.StatusNotFound, models.ErrorResponse("文件不存在"))
		default:
			c.JSON(http.StatusBadRequest, models.ErrorResponse("文件下载失败: "+err.Error()))
		}
	}
}

func getManagedDownloadName(info os.FileInfo, archive bool) string {
	if info == nil {
		return "download"
	}

	name := info.Name()
	if info.IsDir() || archive {
		if strings.HasSuffix(strings.ToLower(name), ".zip") {
			return name
		}
		return name + ".zip"
	}
	return name
}
