package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	steamCMDInstallerMaxDownloadSize = 128 << 20
	steamCMDInstallerMaxExpandedSize = 1 << 30
	steamCMDInstallerMaxEntries      = 20000
	steamCMDAkamaiUpdateURL          = "https://client-update.akamai.steamstatic.com/"
)

var errSteamCMDInstallerIdleTimeout = errors.New("SteamCMD installer body read idle timeout")

type steamCMDInstallHooks struct {
	httpClient               *http.Client
	installerURLs            map[string][]string
	downloadAttempts         int
	requestTimeout           time.Duration
	idleTimeout              time.Duration
	retryDelay               func(int) time.Duration
	commandContext           func(context.Context, string, ...string) *exec.Cmd
	initializationPackageURL string
	initializationAttempts   int
	initializationTimeout    time.Duration
	initializationRetryDelay func(int) time.Duration
	rename                   func(string, string) error
	removeAll                func(string) error
	syncDirectory            func(string) error
	now                      func() time.Time
}

func defaultSteamCMDInstallHooks() steamCMDInstallHooks {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 30 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.ExpectContinueTimeout = 30 * time.Second
	var initializationPackageURL string
	updateCDN := strings.TrimSpace(os.Getenv("STEAMCMD_UPDATE_CDN"))
	if updateCDN == "" || strings.EqualFold(updateCDN, "akamai") {
		initializationPackageURL = steamCMDAkamaiUpdateURL
	}
	return steamCMDInstallHooks{
		initializationPackageURL: initializationPackageURL,
		httpClient:               &http.Client{Transport: transport},
		installerURLs: map[string][]string{
			"linux": {
				"https://steamcdn-a.akamaihd.net/client/installer/steamcmd_linux.tar.gz",
				"https://media.steampowered.com/client/steamcmd_linux.tar.gz",
			},
			"windows": {
				"https://steamcdn-a.akamaihd.net/client/installer/steamcmd.zip",
				"https://media.steampowered.com/installer/steamcmd.zip",
			},
		},
		downloadAttempts:       3,
		requestTimeout:         10 * time.Minute,
		idleTimeout:            30 * time.Second,
		retryDelay:             func(attempt int) time.Duration { return time.Duration(attempt) * time.Second },
		commandContext:         exec.CommandContext,
		initializationAttempts: 2,
		initializationTimeout:  15 * time.Minute,
		initializationRetryDelay: func(attempt int) time.Duration {
			return time.Duration(attempt) * 2 * time.Second
		},
		rename:        os.Rename,
		removeAll:     os.RemoveAll,
		syncDirectory: roomDeletionSyncDirectory,
		now:           time.Now,
	}
}

func installSteamCMDForRuntime(goos, targetDir string, hooks steamCMDInstallHooks) error {
	if goos != "linux" && goos != "windows" {
		return fmt.Errorf("不支持的操作系统: %s", goos)
	}
	if err := validateSteamCMDInstallHooks(goos, hooks); err != nil {
		return err
	}
	parentDir := filepath.Dir(targetDir)
	if err := os.MkdirAll(parentDir, 0755); err != nil {
		return fmt.Errorf("创建 SteamCMD 父目录失败: %w", err)
	}
	// The staging directory becomes data/steamcmd, so it gets the mode of the
	// panel's other directories instead of os.MkdirTemp's 0700.
	stageDir, err := createStageDirectory(parentDir, ".steamcmd-stage-", publishedDirectoryMode)
	if err != nil {
		return fmt.Errorf("创建 SteamCMD 隔离安装目录失败: %w", err)
	}
	defer hooks.removeAll(stageDir)

	archiveName := "steamcmd_linux.tar.gz"
	if goos == "windows" {
		archiveName = "steamcmd.zip"
	}
	archivePath := filepath.Join(stageDir, "."+archiveName+".download")
	if err := downloadSteamCMDInstaller(goos, archivePath, hooks); err != nil {
		return fmt.Errorf("下载 SteamCMD 失败: %w", err)
	}
	if err := extractSteamCMDInstaller(goos, archivePath, stageDir); err != nil {
		return fmt.Errorf("解压 SteamCMD 失败: %w", err)
	}
	if err := os.Remove(archivePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("清理 SteamCMD 安装包失败: %w", err)
	}
	if err := copySteamCMDPreservedData(targetDir, stageDir); err != nil {
		return fmt.Errorf("保留 SteamCMD Workshop 数据失败: %w", err)
	}
	launcherPath, runtimePath := steamCMDPathsForRuntime(goos, stageDir)
	if err := validateStagedSteamCMD(goos, launcherPath, runtimePath); err != nil {
		return err
	}

	log.Printf("初始化 SteamCMD 隔离候选...")
	if err := runSteamCMDInitialization(goos, stageDir, launcherPath, hooks); err != nil {
		return err
	}
	if err := validateStagedSteamCMD(goos, launcherPath, runtimePath); err != nil {
		return fmt.Errorf("SteamCMD 初始化后校验失败: %w", err)
	}
	if err := syncSteamCMDRuntimeTree(stageDir); err != nil {
		return fmt.Errorf("同步 SteamCMD 初始化结果失败: %w", err)
	}
	if err := writeSteamCMDReadyMarkerAt(stageDir); err != nil {
		return fmt.Errorf("写入 SteamCMD 就绪标记失败: %w", err)
	}
	if err := replaceSteamCMDInstallationDirectory(stageDir, targetDir, hooks); err != nil {
		return fmt.Errorf("发布 SteamCMD 安装目录失败: %w", err)
	}
	log.Printf("SteamCMD 安装完成")
	return nil
}

func validateSteamCMDInstallHooks(goos string, hooks steamCMDInstallHooks) error {
	if hooks.httpClient == nil || hooks.downloadAttempts < 1 || hooks.requestTimeout <= 0 || hooks.idleTimeout <= 0 ||
		hooks.retryDelay == nil || hooks.commandContext == nil || hooks.initializationAttempts < 1 || hooks.initializationTimeout <= 0 ||
		hooks.initializationRetryDelay == nil ||
		hooks.rename == nil || hooks.removeAll == nil || hooks.syncDirectory == nil || hooks.now == nil {
		return fmt.Errorf("SteamCMD 安装流程缺少必要的事务步骤")
	}
	if len(hooks.installerURLs[goos]) == 0 {
		return fmt.Errorf("SteamCMD 安装流程缺少 %s 官方下载地址", goos)
	}
	return nil
}

func steamCMDPathsForRuntime(goos, root string) (string, string) {
	if goos == "windows" {
		path := filepath.Join(root, "steamcmd.exe")
		return path, path
	}
	return filepath.Join(root, "steamcmd.sh"), filepath.Join(root, "linux32", "steamcmd")
}

type steamCMDInstallerHTTPError struct {
	statusCode int
}

func (e steamCMDInstallerHTTPError) Error() string {
	return fmt.Sprintf("HTTP %d", e.statusCode)
}

func (e steamCMDInstallerHTTPError) retryable() bool {
	return e.statusCode == http.StatusTooManyRequests || e.statusCode >= http.StatusInternalServerError
}

func downloadSteamCMDInstaller(goos, archivePath string, hooks steamCMDInstallHooks) error {
	var failures []string
	for sourceIndex, sourceURL := range hooks.installerURLs[goos] {
		for attempt := 1; attempt <= hooks.downloadAttempts; attempt++ {
			if attempt > 1 {
				delay := hooks.retryDelay(attempt - 1)
				if delay > 0 {
					time.Sleep(delay)
				}
			}
			log.Printf("下载 SteamCMD（官方源 %d/%d，尝试 %d/%d）: %s", sourceIndex+1, len(hooks.installerURLs[goos]), attempt, hooks.downloadAttempts, sourceURL)
			err := downloadSteamCMDInstallerOnce(goos, sourceURL, archivePath, hooks)
			if err == nil {
				return nil
			}
			failures = append(failures, fmt.Sprintf("source %d attempt %d: %v", sourceIndex+1, attempt, err))
			var statusErr steamCMDInstallerHTTPError
			if errors.As(err, &statusErr) && !statusErr.retryable() {
				break
			}
			if errors.Is(err, errSteamCMDInstallerInvalidArchive) {
				break
			}
		}
	}
	return fmt.Errorf("所有官方源均失败: %s", strings.Join(failures, "; "))
}

var errSteamCMDInstallerInvalidArchive = errors.New("invalid SteamCMD installer archive")

func downloadSteamCMDInstallerOnce(goos, sourceURL, archivePath string, hooks steamCMDInstallHooks) (resultErr error) {
	_ = os.Remove(archivePath)
	ctx, cancel := context.WithTimeout(context.Background(), hooks.requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "Terraria-Panel/1.0")
	resp, err := hooks.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return steamCMDInstallerHTTPError{statusCode: resp.StatusCode}
	}
	if resp.ContentLength > steamCMDInstallerMaxDownloadSize {
		return fmt.Errorf("%w: compressed package is too large (%d bytes)", errSteamCMDInstallerInvalidArchive, resp.ContentLength)
	}

	out, err := os.OpenFile(archivePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("创建临时安装包失败: %w", err)
	}
	outClosed := false
	defer func() {
		if !outClosed {
			if closeErr := out.Close(); resultErr == nil && closeErr != nil {
				resultErr = fmt.Errorf("关闭临时安装包失败: %w", closeErr)
			}
		}
		if resultErr != nil {
			_ = os.Remove(archivePath)
		}
	}()

	written, err := copySteamCMDResponseWithIdleTimeout(out, resp.Body, hooks.idleTimeout, steamCMDInstallerMaxDownloadSize)
	if err != nil {
		return fmt.Errorf("读取安装包失败: %w", err)
	}
	if resp.ContentLength >= 0 && written != resp.ContentLength {
		return fmt.Errorf("%w: Content-Length=%d, received=%d", errSteamCMDInstallerInvalidArchive, resp.ContentLength, written)
	}
	if err := out.Sync(); err != nil {
		return fmt.Errorf("同步临时安装包失败: %w", err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("关闭临时安装包失败: %w", err)
	}
	outClosed = true
	if err := inspectSteamCMDInstaller(goos, archivePath, resp.Header.Get("Content-Type")); err != nil {
		return fmt.Errorf("%w: %v", errSteamCMDInstallerInvalidArchive, err)
	}
	return nil
}

func copySteamCMDResponseWithIdleTimeout(dst io.Writer, body io.ReadCloser, idleTimeout time.Duration, maxBytes int64) (int64, error) {
	var written int64
	buffer := make([]byte, 256*1024)
	for {
		type readResult struct {
			n   int
			err error
		}
		result := make(chan readResult, 1)
		go func() {
			n, err := body.Read(buffer)
			result <- readResult{n: n, err: err}
		}()
		timer := time.NewTimer(idleTimeout)
		var read readResult
		select {
		case read = <-result:
			if !timer.Stop() {
				<-timer.C
			}
		case <-timer.C:
			_ = body.Close()
			return written, fmt.Errorf("%w after %s", errSteamCMDInstallerIdleTimeout, idleTimeout)
		}
		if read.n > 0 {
			if written+int64(read.n) > maxBytes {
				return written, fmt.Errorf("download exceeds %d bytes", maxBytes)
			}
			n, writeErr := dst.Write(buffer[:read.n])
			written += int64(n)
			if writeErr != nil {
				return written, writeErr
			}
			if n != read.n {
				return written, io.ErrShortWrite
			}
		}
		if read.err == io.EOF {
			return written, nil
		}
		if read.err != nil {
			return written, read.err
		}
	}
}

func inspectSteamCMDInstaller(goos, archivePath, contentType string) error {
	header := make([]byte, 512)
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	n, readErr := file.Read(header)
	_ = file.Close()
	if readErr != nil && readErr != io.EOF {
		return readErr
	}
	header = header[:n]
	trimmed := bytes.TrimSpace(bytes.ToLower(header))
	if bytes.HasPrefix(trimmed, []byte("<!doctype html")) || bytes.HasPrefix(trimmed, []byte("<html")) ||
		bytes.HasPrefix(trimmed, []byte("<head")) || bytes.HasPrefix(trimmed, []byte("<body")) {
		return fmt.Errorf("received HTML instead of SteamCMD archive (content-type %q)", contentType)
	}
	if strings.Contains(strings.ToLower(contentType), "application/json") ||
		(len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')) {
		return fmt.Errorf("received JSON instead of SteamCMD archive (content-type %q)", contentType)
	}
	if goos == "windows" {
		if len(header) < 4 || !bytes.Equal(header[:2], []byte{'P', 'K'}) {
			return fmt.Errorf("invalid ZIP signature")
		}
		return inspectSteamCMDZip(archivePath)
	}
	if len(header) < 2 || header[0] != 0x1f || header[1] != 0x8b {
		return fmt.Errorf("invalid gzip signature")
	}
	return inspectSteamCMDTarGzip(archivePath)
}

func inspectSteamCMDTarGzip(archivePath string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gzipReader.Close()
	tarReader := tar.NewReader(gzipReader)
	var total int64
	entries := 0
	foundLauncher := false
	foundRuntime := false
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			if _, trailerErr := io.Copy(io.Discard, gzipReader); trailerErr != nil {
				return trailerErr
			}
			break
		}
		if err != nil {
			return err
		}
		entries++
		if entries > steamCMDInstallerMaxEntries {
			return fmt.Errorf("archive contains too many entries")
		}
		cleanName, err := cleanSteamCMDArchivePath(header.Name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg, tar.TypeRegA:
		default:
			return fmt.Errorf("unsupported tar entry type for %q", header.Name)
		}
		if header.Size < 0 || total+header.Size > steamCMDInstallerMaxExpandedSize {
			return fmt.Errorf("archive expands beyond limit")
		}
		total += header.Size
		if _, err := io.CopyN(io.Discard, tarReader, header.Size); err != nil {
			return fmt.Errorf("read %q: %w", header.Name, err)
		}
		name := filepath.ToSlash(cleanName)
		foundLauncher = foundLauncher || name == "steamcmd.sh"
		foundRuntime = foundRuntime || name == "linux32/steamcmd"
	}
	if closeErr := gzipReader.Close(); closeErr != nil {
		return closeErr
	}
	if !foundLauncher || !foundRuntime {
		return fmt.Errorf("archive missing SteamCMD launcher or linux32 runtime")
	}
	return nil
}

func inspectSteamCMDZip(archivePath string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	if len(reader.File) > steamCMDInstallerMaxEntries {
		return fmt.Errorf("archive contains too many entries")
	}
	var total uint64
	foundLauncher := false
	for _, entry := range reader.File {
		cleanName, err := cleanSteamCMDArchivePath(entry.Name)
		if err != nil {
			return err
		}
		if entry.Mode()&os.ModeSymlink != 0 || (!entry.FileInfo().IsDir() && !entry.Mode().IsRegular()) {
			return fmt.Errorf("unsupported ZIP entry type for %q", entry.Name)
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		total += entry.UncompressedSize64
		if total > steamCMDInstallerMaxExpandedSize {
			return fmt.Errorf("archive expands beyond limit")
		}
		source, err := entry.Open()
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(io.Discard, source)
		closeErr := source.Close()
		if copyErr != nil {
			return fmt.Errorf("read %q: %w", entry.Name, copyErr)
		}
		if closeErr != nil {
			return closeErr
		}
		foundLauncher = foundLauncher || strings.EqualFold(filepath.ToSlash(cleanName), "steamcmd.exe")
	}
	if !foundLauncher {
		return fmt.Errorf("archive missing steamcmd.exe")
	}
	return nil
}

func cleanSteamCMDArchivePath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') || filepath.IsAbs(filepath.FromSlash(name)) {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	cleaned := filepath.Clean(filepath.FromSlash(name))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || filepath.VolumeName(cleaned) != "" {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	return cleaned, nil
}

func extractSteamCMDInstaller(goos, archivePath, stageDir string) error {
	if goos == "windows" {
		return extractSteamCMDZip(archivePath, stageDir)
	}
	return extractSteamCMDTarGzip(archivePath, stageDir)
}

func extractSteamCMDTarGzip(archivePath, stageDir string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gzipReader.Close()
	tarReader := tar.NewReader(gzipReader)
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		cleanName, err := cleanSteamCMDArchivePath(header.Name)
		if err != nil {
			return err
		}
		target := filepath.Join(stageDir, cleanName)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		case tar.TypeReg, tar.TypeRegA:
		default:
			return fmt.Errorf("unsupported tar entry type for %q", header.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		mode := header.FileInfo().Mode().Perm()
		if mode == 0 {
			mode = 0644
		}
		if strings.HasSuffix(filepath.ToSlash(cleanName), ".sh") || strings.HasSuffix(filepath.ToSlash(cleanName), "/steamcmd") {
			mode = 0755
		}
		if err := writeSteamCMDArchiveFile(target, mode, tarReader); err != nil {
			return fmt.Errorf("extract %q: %w", header.Name, err)
		}
	}
}

func extractSteamCMDZip(archivePath, stageDir string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, entry := range reader.File {
		cleanName, err := cleanSteamCMDArchivePath(entry.Name)
		if err != nil {
			return err
		}
		target := filepath.Join(stageDir, cleanName)
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}
		if entry.Mode()&os.ModeSymlink != 0 || !entry.Mode().IsRegular() {
			return fmt.Errorf("unsupported ZIP entry type for %q", entry.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		source, err := entry.Open()
		if err != nil {
			return err
		}
		mode := entry.Mode().Perm()
		if mode == 0 {
			mode = 0644
		}
		writeErr := writeSteamCMDArchiveFile(target, mode, source)
		closeErr := source.Close()
		if writeErr != nil {
			return fmt.Errorf("extract %q: %w", entry.Name, writeErr)
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func writeSteamCMDArchiveFile(target string, mode os.FileMode, source io.Reader) (resultErr error) {
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); resultErr == nil && closeErr != nil {
			resultErr = closeErr
		}
	}()
	if _, err := io.Copy(file, source); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	return nil
}

func copySteamCMDPreservedData(existingDir, stageDir string) error {
	for _, name := range []string{"steamapps", "userdata"} {
		source := filepath.Join(existingDir, name)
		if _, err := os.Lstat(source); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		if err := copySteamCMDTreeNoFollow(source, filepath.Join(stageDir, name)); err != nil {
			return err
		}
	}
	return nil
}

func copySteamCMDTreeNoFollow(source, target string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || managedPathIsReparsePoint(info) {
		return fmt.Errorf("refusing SteamCMD preserved-data alias: %s", source)
	}
	if info.IsDir() {
		if err := os.MkdirAll(target, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copySteamCMDTreeNoFollow(filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name())); err != nil {
				return err
			}
		}
		return roomDeletionSyncDirectory(target)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing non-regular SteamCMD preserved data: %s", source)
	}
	opened, err := os.Open(source)
	if err != nil {
		return err
	}
	defer opened.Close()
	openedInfo, err := opened.Stat()
	if err != nil || !os.SameFile(info, openedInfo) {
		return fmt.Errorf("SteamCMD preserved data changed while opening: %s", source)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, opened); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func validateStagedSteamCMD(goos, launcherPath, runtimePath string) error {
	for _, path := range []string{launcherPath, runtimePath} {
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("SteamCMD 安装不完整，缺少运行文件 %s: %w", path, err)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || managedPathIsReparsePoint(info) {
			return fmt.Errorf("SteamCMD 运行文件不是普通文件: %s", path)
		}
		if goos == "linux" {
			if err := os.Chmod(path, 0755); err != nil {
				return fmt.Errorf("设置 SteamCMD 可执行权限失败 %s: %w", path, err)
			}
		}
	}
	return nil
}

func runSteamCMDInitialization(goos, stageDir, launcherPath string, hooks steamCMDInstallHooks) error {
	failures := make([]string, 0, hooks.initializationAttempts)
	for attempt := 1; attempt <= hooks.initializationAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), hooks.initializationTimeout)
		args := []string{"+quit"}
		if goos == "linux" && attempt == 1 && hooks.initializationPackageURL != "" {
			args = []string{"-overridepackageurl", hooks.initializationPackageURL, "+quit"}
			log.Printf("SteamCMD 首次自更新使用 Valve Akamai 节点")
		}
		command := hooks.commandContext(ctx, launcherPath, args...)
		command.Dir = stageDir
		command.WaitDelay = 5 * time.Second
		configureSteamCMDInitializationCommand(command)
		output, commandErr := command.CombinedOutput()
		contextErr := ctx.Err()
		cancel()

		if commandErr == nil && contextErr == nil {
			return nil
		}
		message := strings.TrimSpace(string(output))
		if len(message) > 2000 {
			message = message[len(message)-2000:]
		}
		var failure string
		if errors.Is(contextErr, context.DeadlineExceeded) {
			failure = fmt.Sprintf("尝试 %d/%d 超时（%s）", attempt, hooks.initializationAttempts, hooks.initializationTimeout)
		} else if message != "" {
			failure = fmt.Sprintf("尝试 %d/%d: %v | %s", attempt, hooks.initializationAttempts, commandErr, message)
		} else {
			failure = fmt.Sprintf("尝试 %d/%d: %v", attempt, hooks.initializationAttempts, commandErr)
		}
		failures = append(failures, failure)
		if attempt < hooks.initializationAttempts {
			delay := hooks.initializationRetryDelay(attempt)
			log.Printf("SteamCMD 初始化失败，将复用 staging 缓存并在 %s 后重试: %s", delay, failure)
			if delay > 0 {
				time.Sleep(delay)
			}
		}
	}
	return fmt.Errorf("初始化 SteamCMD 失败: %s", strings.Join(failures, "; "))
}

func syncSteamCMDRuntimeTree(root string) error {
	directories := make([]string, 0, 16)
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path != root && info.IsDir() {
			switch strings.ToLower(info.Name()) {
			case "steamapps", "userdata":
				return filepath.SkipDir
			}
		}
		if info.Mode()&os.ModeSymlink != 0 || managedPathIsReparsePoint(info) {
			return fmt.Errorf("SteamCMD 初始化结果包含符号链接或 reparse 路径: %s", path)
		}
		if info.IsDir() {
			directories = append(directories, path)
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("SteamCMD 初始化结果包含非普通文件: %s", path)
		}
		if err := syncRoomDeletionRegularFile(path); err != nil {
			return fmt.Errorf("sync %s: %w", path, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for index := len(directories) - 1; index >= 0; index-- {
		if err := roomDeletionSyncDirectory(directories[index]); err != nil {
			return fmt.Errorf("sync directory %s: %w", directories[index], err)
		}
	}
	return nil
}

func writeSteamCMDReadyMarkerAt(directory string) (resultErr error) {
	markerPath := filepath.Join(directory, steamCMDReadyMarkerName)
	temporary, err := os.CreateTemp(directory, ".steamcmd-ready-")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		if resultErr != nil {
			_ = os.Remove(temporaryPath)
		}
	}()
	if _, err := temporary.WriteString("SteamCMD initialization completed\n"); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(markerPath)
	}
	if err := os.Rename(temporaryPath, markerPath); err != nil {
		return err
	}
	return roomDeletionSyncDirectory(directory)
}

func replaceSteamCMDInstallationDirectory(stageDir, targetDir string, hooks steamCMDInstallHooks) error {
	previousDir := ""
	if info, err := os.Lstat(targetDir); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || managedPathIsReparsePoint(info) {
			return fmt.Errorf("旧 SteamCMD 路径不是受管普通目录: %s", targetDir)
		}
		previousDir = filepath.Join(filepath.Dir(targetDir), fmt.Sprintf(".steamcmd-previous-%d", hooks.now().UnixNano()))
		if err := hooks.rename(targetDir, previousDir); err != nil {
			return fmt.Errorf("移动旧 SteamCMD 安装目录失败: %w", err)
		}
		if err := hooks.syncDirectory(filepath.Dir(targetDir)); err != nil {
			if rollbackErr := hooks.rename(previousDir, targetDir); rollbackErr != nil {
				return fmt.Errorf("同步旧 SteamCMD 目录换位失败: %v；回滚旧目录也失败: %v", err, rollbackErr)
			}
			return fmt.Errorf("同步旧 SteamCMD 目录换位失败: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查旧 SteamCMD 安装目录失败: %w", err)
	}
	if err := hooks.rename(stageDir, targetDir); err != nil {
		if previousDir != "" {
			if rollbackErr := hooks.rename(previousDir, targetDir); rollbackErr != nil {
				return fmt.Errorf("写入新 SteamCMD 安装目录失败: %v；回滚旧目录也失败: %v", err, rollbackErr)
			}
		}
		return err
	}
	if err := hooks.syncDirectory(filepath.Dir(targetDir)); err != nil {
		withdrawErr := hooks.rename(targetDir, stageDir)
		var rollbackErr error
		if previousDir != "" && withdrawErr == nil {
			rollbackErr = hooks.rename(previousDir, targetDir)
		}
		if withdrawErr == nil && rollbackErr == nil {
			_ = hooks.syncDirectory(filepath.Dir(targetDir))
			return fmt.Errorf("同步 SteamCMD 发布换位失败，已恢复旧安装: %w", err)
		}
		return fmt.Errorf("同步 SteamCMD 发布换位失败: %v；撤回新候选失败: %v；恢复旧目录失败: %v", err, withdrawErr, rollbackErr)
	}
	if previousDir != "" {
		if err := hooks.removeAll(previousDir); err != nil {
			log.Printf("[WARN] 无法清理已替换的 SteamCMD 旧目录 %s: %v", previousDir, err)
		} else if err := hooks.syncDirectory(filepath.Dir(targetDir)); err != nil {
			log.Printf("[WARN] 无法同步 SteamCMD 旧目录清理结果 %s: %v", previousDir, err)
		}
	}
	return nil
}
