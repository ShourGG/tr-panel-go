package utils

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"terraria-panel/config"
	"time"
)

type DownloadOptions struct {
	URL                string
	FilePath           string
	OnProgress         func(int)
	Retries            int
	Timeout            time.Duration
	UseGitHubMirror    bool
	MirrorURL          string
	MirrorAllowedRepos []string
}

func DownloadWithRetry(opts DownloadOptions) error {
	var lastErr error
	urls := BuildDownloadURLs(opts.URL, opts.UseGitHubMirror, opts.MirrorURL, opts.MirrorAllowedRepos)
	for attempt := 0; attempt <= opts.Retries; attempt++ {
		for i, url := range urls {
			if attempt > 0 || i > 0 {
				fmt.Printf("Retry attempt %d/%d, trying URL %d/%d\n", attempt+1, opts.Retries, i+1, len(urls))
				time.Sleep(time.Second * time.Duration(attempt+1))
			}
			fmt.Printf("Downloading from: %s\n", url)
			err := downloadFile(url, opts.FilePath, opts.OnProgress, opts.Timeout)
			if err == nil {
				fmt.Printf("Download successful\n")
				return nil
			}
			lastErr = err
			fmt.Printf("Download failed: %v\n", err)
		}
	}
	return fmt.Errorf("download failed after %d retries: %v", opts.Retries, lastErr)
}

// HTTPStatusError is the error of a download whose (final, after redirects)
// response was not 200 OK, so that a caller can tell a definite answer such
// as 404 Not Found from a network failure.
type HTTPStatusError struct {
	StatusCode int
	Status     string
}

func (e *HTTPStatusError) Error() string {
	return "bad status: " + e.Status
}

// DownloadLimits bounds one DownloadOnce call.
type DownloadLimits struct {
	// IdleTimeout is the downloader's usual timeout: for connecting, for the
	// response headers and for each read of the body. 0 means none.
	IdleTimeout time.Duration
	// Deadline bounds the whole download, so that a source that sends a byte
	// now and then, never idle for IdleTimeout, cannot hold it forever.
	// 0 means none.
	Deadline time.Duration
	// MaxBytes fails the download as soon as the body would exceed it; no
	// more than MaxBytes are ever written to the file. 0 means no limit.
	MaxBytes int64
}

// DownloadOnce fetches url into filePath from exactly that URL, once: no
// mirror, no retry. For callers that walk sources and retry rounds themselves,
// whose own error then reports what they tried (DownloadWithRetry's error
// would say "after 0 retries" for every single attempt).
func DownloadOnce(url string, filePath string, limits DownloadLimits) error {
	ctx := context.Background()
	if limits.Deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limits.Deadline)
		defer cancel()
	}
	err := downloadFileContext(ctx, url, filePath, nil, limits.IdleTimeout, limits.MaxBytes)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("download did not finish within %s: %v", limits.Deadline, err)
	}
	return err
}

var defaultGitHubMirrors = []string{
	"https://gh-proxy.org/",
	"https://ghfast.top/",
	"https://cors.isteed.cc/",
	"https://gh.noki.icu/",
}

// BuildDownloadURLs only sends approved GitHub repository URLs through a
// mirror. The original URL is always kept as the final fallback.
func BuildDownloadURLs(originalURL string, useGitHubMirror bool, mirrorURL string, allowedRepos []string) []string {
	urls := make([]string, 0, len(defaultGitHubMirrors)+2)
	seen := make(map[string]struct{})
	appendURL := func(value string) {
		if value == "" {
			return
		}
		if _, exists := seen[value]; exists {
			return
		}
		seen[value] = struct{}{}
		urls = append(urls, value)
	}

	if useGitHubMirror && IsGitHubMirrorAllowedURL(originalURL, allowedRepos) {
		mirrors := make([]string, 0, len(defaultGitHubMirrors)+1)
		if normalized := normalizeMirrorURL(mirrorURL); normalized != "" {
			mirrors = append(mirrors, normalized)
		}
		for _, candidate := range defaultGitHubMirrors {
			if normalized := normalizeMirrorURL(candidate); normalized != "" {
				mirrors = append(mirrors, normalized)
			}
		}

		for _, mirror := range mirrors {
			appendURL(mirror + originalURL)
		}
	}

	appendURL(originalURL)
	return urls
}

func IsGitHubMirrorAllowedURL(rawURL string, allowedRepos []string) bool {
	repo, ok := githubRepositoryFromURL(rawURL)
	if !ok {
		return false
	}

	if len(allowedRepos) == 0 {
		allowedRepos = []string{"ShourGG/tr-panel-go"}
	}

	for _, allowed := range allowedRepos {
		if strings.EqualFold(strings.TrimSpace(allowed), repo) {
			return true
		}
	}
	return false
}

func githubRepositoryFromURL(rawURL string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", false
	}

	parts := strings.Split(strings.Trim(parsed.EscapedPath(), "/"), "/")
	host := strings.ToLower(parsed.Hostname())
	switch host {
	case "github.com", "raw.githubusercontent.com":
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return "", false
		}
		return strings.ToLower(parts[0] + "/" + parts[1]), true
	case "api.github.com":
		if len(parts) < 3 || !strings.EqualFold(parts[0], "repos") || parts[1] == "" || parts[2] == "" {
			return "", false
		}
		return strings.ToLower(parts[1] + "/" + parts[2]), true
	default:
		return "", false
	}
}

func normalizeMirrorURL(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	if !strings.HasSuffix(parsed.Path, "/") {
		parsed.Path += "/"
	}
	return parsed.String()
}
func downloadFile(url string, filepath string, onProgress func(int), timeout time.Duration) error {
	return downloadFileContext(context.Background(), url, filepath, onProgress, timeout, 0)
}

// downloadFileContext is downloadFile, cancelled with ctx and, with maxBytes
// above 0, refusing a body larger than maxBytes.
func downloadFileContext(ctx context.Context, url string, filepath string, onProgress func(int), timeout time.Duration, maxBytes int64) error {
	client := newDownloadHTTPClient(timeout)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return fmt.Errorf("create request failed: %v", err)
	}
	req.Header.Set("User-Agent", "Terraria-Panel/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: resp.StatusCode, Status: resp.Status}
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	totalSize := resp.ContentLength
	if maxBytes > 0 && totalSize > maxBytes {
		return fmt.Errorf("declared size %d bytes exceeds the limit of %d bytes", totalSize, maxBytes)
	}
	if totalSize > 0 {
		fmt.Printf("File size: %.2f MB\n", float64(totalSize)/1024/1024)
	}
	out, err := os.Create(filepath)
	if err != nil {
		return fmt.Errorf("create file failed: %v", err)
	}
	defer out.Close()
	var downloaded int64
	buf := make([]byte, 256*1024)
	lastPercent := -1
	lastReportTime := time.Now()
	startTime := time.Now()
	for {
		n, err := readDownloadChunk(ctx, resp.Body, buf, timeout)
		if n > 0 {
			if maxBytes > 0 && downloaded+int64(n) > maxBytes {
				return fmt.Errorf("body exceeds the limit of %d bytes", maxBytes)
			}
			_, writeErr := out.Write(buf[:n])
			if writeErr != nil {
				return fmt.Errorf("write file failed: %v", writeErr)
			}
			downloaded += int64(n)
			if totalSize > 0 {
				percent := int(downloaded * 100 / totalSize)
				if percent != lastPercent || time.Since(lastReportTime) > time.Second {
					lastPercent = percent
					lastReportTime = time.Now()
					if onProgress != nil {
						onProgress(percent)
					}
					elapsed := time.Since(startTime).Seconds()
					speed := float64(downloaded) / elapsed / 1024 / 1024
					fmt.Printf("Progress: %d%% (%.2f/%.2f MB) Speed: %.2f MB/s\n",
						percent,
						float64(downloaded)/1024/1024,
						float64(totalSize)/1024/1024,
						speed)
				}
			} else {
				virtualPercent := int(downloaded / (1024 * 1024))
				if downloaded > 0 && virtualPercent < 1 {
					virtualPercent = 1
				}
				if virtualPercent > 99 {
					virtualPercent = 99
				}

				if virtualPercent != lastPercent || time.Since(lastReportTime) > time.Second {
					lastPercent = virtualPercent
					lastReportTime = time.Now()
					if onProgress != nil {
						onProgress(virtualPercent)
					}
					elapsed := time.Since(startTime).Seconds()
					speed := float64(downloaded) / elapsed / 1024 / 1024
					fmt.Printf("Downloaded: %.2f MB (virtual progress: %d%%) Speed: %.2f MB/s\n",
						float64(downloaded)/1024/1024,
						virtualPercent,
						speed)
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read failed: %v", err)
		}
	}
	if onProgress != nil {
		onProgress(100)
	}
	elapsed := time.Since(startTime).Seconds()
	avgSpeed := float64(downloaded) / elapsed / 1024 / 1024
	fmt.Printf("Download complete. Total: %.2f MB, Time: %.1fs, Avg Speed: %.2f MB/s\n",
		float64(downloaded)/1024/1024, elapsed, avgSpeed)
	if err := validateDownloadedFile(filepath, contentType); err != nil {
		_ = os.Remove(filepath)
		return fmt.Errorf("downloaded content validation failed: %v", err)
	}
	return nil
}

// Download timeout is an idle timeout for the connection and each body read,
// rather than a total wall-clock limit for a large archive on a slow link.
func newDownloadHTTPClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if timeout > 0 {
		transport.DialContext = (&net.Dialer{Timeout: timeout}).DialContext
		transport.TLSHandshakeTimeout = timeout
		transport.ResponseHeaderTimeout = timeout
		transport.ExpectContinueTimeout = timeout
	}
	return &http.Client{Transport: transport}
}

// readDownloadChunk reads the next chunk of body, failing after timeout
// without data or once ctx is done. The request carries ctx as well, so even
// without a timeout a cancelled ctx ends a pending read.
func readDownloadChunk(ctx context.Context, body io.ReadCloser, buffer []byte, timeout time.Duration) (int, error) {
	if timeout <= 0 {
		return body.Read(buffer)
	}

	type readResult struct {
		n   int
		err error
	}
	result := make(chan readResult, 1)
	go func() {
		n, err := body.Read(buffer)
		result <- readResult{n: n, err: err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case read := <-result:
		return read.n, read.err
	case <-timer.C:
		_ = body.Close()
		return 0, fmt.Errorf("body read idle timeout after %s", timeout)
	case <-ctx.Done():
		_ = body.Close()
		return 0, fmt.Errorf("body read cancelled: %v", ctx.Err())
	}
}

func validateDownloadedFile(filepath string, contentType string) error {
	file, err := os.Open(filepath)
	if err != nil {
		return fmt.Errorf("open file failed: %v", err)
	}
	defer file.Close()

	header := make([]byte, 512)
	n, err := file.Read(header)
	if err != nil && err != io.EOF {
		return fmt.Errorf("read file header failed: %v", err)
	}
	header = header[:n]

	if looksLikeHTML(header) {
		return fmt.Errorf("received HTML instead of archive/binary (content-type: %s, preview: %q)", contentType, sanitizePreview(header))
	}
	if looksLikeJSON(contentType, header) {
		return fmt.Errorf("received JSON instead of archive/binary (content-type: %s, preview: %q)", contentType, sanitizePreview(header))
	}
	return nil
}

func looksLikeHTML(data []byte) bool {
	trimmed := bytes.TrimSpace(bytes.ToLower(data))
	return bytes.HasPrefix(trimmed, []byte("<!doctype html")) ||
		bytes.HasPrefix(trimmed, []byte("<html")) ||
		bytes.HasPrefix(trimmed, []byte("<head")) ||
		bytes.HasPrefix(trimmed, []byte("<body"))
}

func looksLikeJSON(contentType string, data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	if strings.Contains(contentType, "application/json") {
		return true
	}
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}

func sanitizePreview(data []byte) string {
	preview := string(bytes.TrimSpace(data))
	preview = strings.ReplaceAll(preview, "\n", " ")
	preview = strings.ReplaceAll(preview, "\r", " ")
	if len(preview) > 120 {
		preview = preview[:120] + "..."
	}
	return preview
}
func GetDownloadConfig(cfg *config.Config, url string, filepath string, onProgress func(int)) DownloadOptions {
	return DownloadOptions{
		URL:                url,
		FilePath:           filepath,
		OnProgress:         onProgress,
		Retries:            cfg.DownloadRetries,
		Timeout:            time.Duration(cfg.DownloadTimeout) * time.Second,
		UseGitHubMirror:    cfg.UseGitHubMirror,
		MirrorURL:          cfg.GitHubMirrorURL,
		MirrorAllowedRepos: cfg.GitHubMirrorAllowedRepos,
	}
}
