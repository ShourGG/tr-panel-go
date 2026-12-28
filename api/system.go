package api

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"terraria-panel/buildinfo"
	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/utils"
	"time"

	"github.com/gin-gonic/gin"
)

var (
	cachedCPU             float64
	cachedMemory          float64
	cachedUploadSpeed     uint64
	cachedDownloadSpeed   uint64
	lastUpdateTime        time.Time
	resourceMutex         sync.RWMutex
	cacheExpiration       = 5 * time.Second
	isUpdating            bool
	lastCPUIdle           uint64
	lastCPUTotal          uint64
	lastNetworkRXBytes    uint64
	lastNetworkTXBytes    uint64
	lastNetworkSampleTime time.Time
	panelStartedAt        = time.Now().UTC()
	cachedPublicIP        string
	lastPublicIPLookupAt  time.Time
	publicIPLookupRunning bool
	publicIPMutex         sync.Mutex
	publicIPSuccessTTL    = 10 * time.Minute
	publicIPFailureTTL    = 1 * time.Minute
	// The lookups are replaceable in tests, which must not depend on the
	// host's interfaces or reach the external endpoints.
	publicIPInterfaceLookup = getPublicIPFromInterfaces
	publicIPExternalLookup  = detectPublicIP
)

const (
	updateChannelStable = "stable"
	updateChannelDev    = "dev"
	githubRepoReleases  = "https://github.com/ShourGG/tr-panel-go/releases"

	// Release assets published by tools/publish-release.ps1; tr.sh verifies the
	// same SHA256SUMS entry before it installs the binary.
	panelReleaseBinaryAsset    = "terraria-panel"
	panelReleaseChecksumsAsset = "SHA256SUMS"
	panelBinaryMinimumSize     = 1024 * 1024
	releaseChecksumsMaxSize    = 64 * 1024
	// panelBinaryMaxSize caps a binary download, far above any release
	// (tens of MiB): a source that sends an endless body cannot fill the disk
	// that also holds the worlds and backups.
	panelBinaryMaxSize = 256 * 1024 * 1024

	// panelUpgradeTempPrefix starts the names of the files an upgrade downloads
	// into next to the binary (createPanelUpgradeFile); SelfUpgrade removes the
	// ones an upgrade that was killed mid-download left behind.
	panelUpgradeTempPrefix = ".tr-panel-upgrade-"

	// panelChecksumsGitHubTimeout bounds the first SHA256SUMS download, the one
	// straight from github.com: a host that cannot reach GitHub falls back to
	// the mirrors after this long instead of after cfg.DownloadTimeout.
	panelChecksumsGitHubTimeout = 10 * time.Second

	// releaseSourceGitHubAPI is the source fetchChannelRelease reports for a
	// release JSON that came from api.github.com itself rather than a proxy.
	releaseSourceGitHubAPI = ""
)

// panelReleaseTagPattern is tr.sh's validate_version_tag: vX.Y.Z with an
// optional prerelease suffix such as v1.5.7-dev.2. A tag that matches it is a
// single URL path segment, so it can go into the asset URL as is.
var panelReleaseTagPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.-]*)?$`)

// selfUpgradeMu lets one in-panel upgrade run at a time, so a second request
// cannot replace the binary or its .bak while the first one installs it. After
// a successful install it stays locked until the service restarts: the binary
// on disk is already the new version, and upgrading again would overwrite the
// .bak of the previous version with it.
var selfUpgradeMu sync.Mutex

var (
	// githubReleaseAPISources are the prefixes fetchChannelRelease puts in
	// front of the api.github.com URL, in the order it tries them: GitHub
	// itself (releaseSourceGitHubAPI), then two third-party proxies for hosts
	// that cannot reach api.github.com. A proxy can answer anything, which is
	// why installVerifiedPanelRelease never lets the proxy that served the
	// release JSON also supply the SHA256SUMS the binary is checked against.
	githubReleaseAPISources = []string{releaseSourceGitHubAPI, "https://cors.isteed.cc/", "https://gh.noki.icu/"}

	// The SelfUpgrade steps outside this process are replaceable in tests,
	// which must not reach GitHub, replace the test binary or restart a service.
	fetchSelfUpgradeRelease = fetchChannelRelease
	selfUpgradeExecutable   = func() (string, error) {
		execPath, err := os.Executable()
		if err != nil {
			return "", err
		}
		execPath, _ = filepath.EvalSymlinks(execPath)
		return execPath, nil
	}
	restartPanelService = func() {
		time.Sleep(1 * time.Second)
		log.Printf("[升级] 执行 systemctl restart tr-panel ...")
		exec.Command("systemctl", "restart", "tr-panel").Run()
	}
	// panelUpgradeGitHubSource is the source that reaches GitHub itself: ""
	// puts nothing in front of the github.com asset URL. Tests point it at a
	// test server.
	panelUpgradeGitHubSource = ""
	// panelUpgradeSources lists where a release asset is downloaded from, as
	// prefixes of its URL in the order utils.DownloadWithRetry tries them: the
	// configured mirror, the default mirrors, then GitHub itself
	// (panelUpgradeGitHubSource).
	panelUpgradeSources = func(cfg *config.Config, assetURL string) []string {
		urls := utils.BuildDownloadURLs(assetURL, cfg.UseGitHubMirror, cfg.GitHubMirrorURL, cfg.GitHubMirrorAllowedRepos)
		prefixes := make([]string, 0, len(urls))
		for _, sourceURL := range urls {
			prefix := strings.TrimSuffix(sourceURL, assetURL)
			if prefix == "" {
				prefix = panelUpgradeGitHubSource
			}
			prefixes = append(prefixes, prefix)
		}
		return prefixes
	}
	panelUpgradeRetryDelay = func(attempt int) time.Duration {
		return time.Duration(attempt) * time.Second
	}
	// panelUpgradeDownloadOnce fetches one release asset from one source.
	panelUpgradeDownloadOnce = utils.DownloadOnce
	// panelChecksumsDownloadDeadline and panelBinaryDownloadDeadline bound one
	// download of SHA256SUMS or of the binary from one source, however
	// steadily it trickles in: cfg.DownloadTimeout is only an idle timeout, and
	// SelfUpgrade holds selfUpgradeMu, refusing every other upgrade, until the
	// download ends. The binary's deadline leaves a slow link (50 KB/s for a
	// 30 MB binary) enough time; tr.sh gives curl 180 seconds.
	panelChecksumsDownloadDeadline = 60 * time.Second
	panelBinaryDownloadDeadline    = 10 * time.Minute
	// syncPanelUpgradeFile and syncPanelUpgradeDirectory flush the verified
	// binary before it replaces the running one, and the program directory
	// after both renames (installVerifiedPanelRelease).
	syncPanelUpgradeFile      = syncRoomDeletionRegularFile
	syncPanelUpgradeDirectory = roomDeletionSyncDirectory
)

type githubReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	// Digest is the "sha256:<hex>" GitHub computed for the uploaded asset.
	// Only trusted when the release JSON came from api.github.com itself.
	Digest string `json:"digest"`
}

type githubRelease struct {
	TagName     string               `json:"tag_name"`
	Name        string               `json:"name"`
	Body        string               `json:"body"`
	HTMLURL     string               `json:"html_url"`
	Draft       bool                 `json:"draft"`
	Prerelease  bool                 `json:"prerelease"`
	PublishedAt string               `json:"published_at"`
	Assets      []githubReleaseAsset `json:"assets"`
}

type parsedReleaseVersion struct {
	Major        int
	Minor        int
	Patch        int
	PreLabel     string
	PreNumber    int
	HasPreNumber bool
	Valid        bool
}

func getInstalledTModLoaderTerrariaVersion() string {
	version, ok := getInstalledGameVersion("tmodloader")
	if !ok || strings.TrimSpace(version) == "" {
		return ""
	}

	if release, found := resolveTModLoaderReleaseOption(version); found {
		if terrariaVersion := strings.TrimSpace(release.TerrariaVersion); terrariaVersion != "" {
			return terrariaVersion
		}
	}

	return ""
}

func InitSystemMonitoring() {
	updateSystemResources()

	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		for range ticker.C {
			updateSystemResources()
		}
	}()
}

func updateSystemResources() {
	resourceMutex.Lock()
	if isUpdating {
		resourceMutex.Unlock()
		return
	}
	isUpdating = true
	resourceMutex.Unlock()

	defer func() {
		resourceMutex.Lock()
		isUpdating = false
		resourceMutex.Unlock()
	}()

	cpuUsage := calculateCPUUsageIncremental()
	if lastUpdateTime.IsZero() && cpuUsage == 0 {
		time.Sleep(200 * time.Millisecond)
		cpuUsage = calculateCPUUsageIncremental()
	}

	memUsage := calculateMemoryUsage()
	uploadSpeed, downloadSpeed := calculateNetworkSpeeds()

	resourceMutex.Lock()
	cachedCPU = cpuUsage
	cachedMemory = memUsage
	cachedUploadSpeed = uploadSpeed
	cachedDownloadSpeed = downloadSpeed
	lastUpdateTime = time.Now()
	resourceMutex.Unlock()
}

func ensureSystemResourcesFresh() {
	resourceMutex.RLock()
	needsUpdate := lastUpdateTime.IsZero() || time.Since(lastUpdateTime) > cacheExpiration
	resourceMutex.RUnlock()
	if needsUpdate {
		updateSystemResources()
	}
}

func calculateCPUUsageIncremental() float64 {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return cachedCPU
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return cachedCPU
	}

	fields := strings.Fields(scanner.Text())
	if len(fields) < 5 {
		return cachedCPU
	}

	idle, _ := strconv.ParseUint(fields[4], 10, 64)
	total := uint64(0)
	for i := 1; i < len(fields); i++ {
		val, _ := strconv.ParseUint(fields[i], 10, 64)
		total += val
	}

	if lastCPUTotal == 0 {
		lastCPUIdle = idle
		lastCPUTotal = total
		return 0
	}

	idleDelta := float64(idle - lastCPUIdle)
	totalDelta := float64(total - lastCPUTotal)

	lastCPUIdle = idle
	lastCPUTotal = total

	if totalDelta == 0 {
		return cachedCPU
	}

	usage := (1.0 - idleDelta/totalDelta) * 100.0
	if usage < 0 {
		return 0
	}
	if usage > 100 {
		return 100
	}
	return usage
}

func readMemInfo() (uint64, uint64) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer file.Close()

	var memTotal uint64
	var memAvailable uint64

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}

		switch fields[0] {
		case "MemTotal:":
			memTotal, _ = strconv.ParseUint(fields[1], 10, 64)
		case "MemAvailable:":
			memAvailable, _ = strconv.ParseUint(fields[1], 10, 64)
		}
	}

	return memTotal * 1024, memAvailable * 1024
}

func calculateMemoryUsage() float64 {
	memTotal, memAvailable := readMemInfo()
	if memTotal == 0 {
		return 0
	}

	usage := (1.0 - float64(memAvailable)/float64(memTotal)) * 100.0
	if usage < 0 {
		return 0
	}
	if usage > 100 {
		return 100
	}
	return usage
}

func readNetworkTotals() (uint64, uint64) {
	file, err := os.Open("/proc/net/dev")
	if err != nil {
		return 0, 0
	}
	defer file.Close()

	var rxBytes uint64
	var txBytes uint64

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.Contains(line, ":") {
			continue
		}

		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}

		iface := strings.TrimSpace(parts[0])
		if iface == "lo" {
			continue
		}

		fields := strings.Fields(parts[1])
		if len(fields) < 16 {
			continue
		}

		rx, _ := strconv.ParseUint(fields[0], 10, 64)
		tx, _ := strconv.ParseUint(fields[8], 10, 64)
		rxBytes += rx
		txBytes += tx
	}

	return rxBytes, txBytes
}

func calculateNetworkSpeeds() (uint64, uint64) {
	now := time.Now()
	rxBytes, txBytes := readNetworkTotals()

	if lastNetworkSampleTime.IsZero() {
		lastNetworkRXBytes = rxBytes
		lastNetworkTXBytes = txBytes
		lastNetworkSampleTime = now
		return 0, 0
	}

	elapsed := now.Sub(lastNetworkSampleTime).Seconds()
	if elapsed <= 0 {
		return cachedUploadSpeed, cachedDownloadSpeed
	}

	var downloadSpeed uint64
	var uploadSpeed uint64

	if rxBytes >= lastNetworkRXBytes {
		downloadSpeed = uint64(float64(rxBytes-lastNetworkRXBytes) / elapsed)
	}
	if txBytes >= lastNetworkTXBytes {
		uploadSpeed = uint64(float64(txBytes-lastNetworkTXBytes) / elapsed)
	}

	lastNetworkRXBytes = rxBytes
	lastNetworkTXBytes = txBytes
	lastNetworkSampleTime = now

	return uploadSpeed, downloadSpeed
}

func getCPUUsage() float64 {
	ensureSystemResourcesFresh()
	resourceMutex.RLock()
	defer resourceMutex.RUnlock()
	return cachedCPU
}

func getMemoryUsage() float64 {
	ensureSystemResourcesFresh()
	resourceMutex.RLock()
	defer resourceMutex.RUnlock()
	return cachedMemory
}

func getNetworkSpeeds() (uint64, uint64) {
	ensureSystemResourcesFresh()
	resourceMutex.RLock()
	defer resourceMutex.RUnlock()
	return cachedUploadSpeed, cachedDownloadSpeed
}

func getOSInfo() string {
	osInfo := runtime.GOOS
	if runtime.GOOS != "linux" {
		return osInfo
	}

	file, err := os.Open("/etc/os-release")
	if err != nil {
		return osInfo
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), "\"")
		}
	}

	return osInfo
}

func getCPUModel() string {
	file, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return runtime.GOARCH
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "model name") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[1])
			}
		}
	}

	return runtime.GOARCH
}

func getSystemUptimeSeconds() int {
	file, err := os.Open("/proc/uptime")
	if err != nil {
		return 0
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return 0
	}

	fields := strings.Fields(scanner.Text())
	if len(fields) == 0 {
		return 0
	}

	uptime, _ := strconv.ParseFloat(fields[0], 64)
	return int(uptime)
}

func getHostnameAndIPs() (string, []string) {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "-"
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return hostname, []string{}
	}

	localIPs := []string{}
	seen := make(map[string]struct{})

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}

			ip := ipNet.IP.To4()
			if ip == nil {
				continue
			}

			ipText := ip.String()
			if _, exists := seen[ipText]; exists {
				continue
			}
			seen[ipText] = struct{}{}
			localIPs = append(localIPs, ipText)
		}
	}

	return hostname, localIPs
}

// getConfiguredPublicIPStatus returns the public IP and whether the external
// lookup is still running. It never waits for the network: SERVER_IP and the
// interface addresses are local, and the external lookup only fills a cache
// in the background (see getPublicIPFromCache).
func getConfiguredPublicIPStatus() (string, bool) {
	if ip := strings.TrimSpace(os.Getenv("SERVER_IP")); ip != "" {
		return ip, false
	}
	if ip := publicIPInterfaceLookup(); ip != "" {
		return ip, false
	}
	return getPublicIPFromCache()
}

func isRoutablePublicIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsPrivate() || ip.IsUnspecified() {
		return false
	}
	return true
}

func getPublicIPFromInterfaces() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}

	ipv6Fallback := ""
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}

			ip := ipNet.IP
			if !isRoutablePublicIP(ip) {
				continue
			}

			if ipv4 := ip.To4(); ipv4 != nil {
				return ipv4.String()
			}

			if ipv6Fallback == "" {
				ipv6Fallback = ip.String()
			}
		}
	}

	return ipv6Fallback
}

// getPublicIPFromCache answers from the result of the last external lookup and
// reports whether a lookup is running. When that result has expired (success
// and failure have their own TTL) it starts one lookup in the background and
// answers with the previous result at once: with outbound traffic blocked the
// lookup tries every endpoint until it times out (16s), and no request may
// wait for that. Before the first lookup has finished the IP is "" and the
// lookup is reported as running; after a lookup without any result it is "-".
func getPublicIPFromCache() (string, bool) {
	publicIPMutex.Lock()
	defer publicIPMutex.Unlock()

	age := time.Since(lastPublicIPLookupAt)
	fresh := !lastPublicIPLookupAt.IsZero() &&
		((cachedPublicIP != "" && age < publicIPSuccessTTL) || (cachedPublicIP == "" && age < publicIPFailureTTL))
	if !fresh && !publicIPLookupRunning {
		publicIPLookupRunning = true
		go refreshPublicIPCache()
	}

	switch {
	case cachedPublicIP != "":
		return cachedPublicIP, publicIPLookupRunning
	case lastPublicIPLookupAt.IsZero():
		return "", publicIPLookupRunning
	default:
		return "-", publicIPLookupRunning
	}
}

// refreshPublicIPCache runs one external lookup. A failed lookup keeps the
// previous address, as the synchronous lookup did.
func refreshPublicIPCache() {
	detected := publicIPExternalLookup()

	publicIPMutex.Lock()
	defer publicIPMutex.Unlock()
	publicIPLookupRunning = false
	lastPublicIPLookupAt = time.Now()
	if detected != "" {
		cachedPublicIP = detected
	}
}

// publicIPLookupEndpoints answer with the caller's address as plain text.
var publicIPLookupEndpoints = []string{
	"https://api.ipify.org",
	"https://api64.ipify.org",
	"https://ifconfig.me/ip",
	"https://ifconfig.io/ip",
	"https://ip.sb",
	"https://ipinfo.io/ip",
	"https://checkip.amazonaws.com",
	"https://ipv4.icanhazip.com",
}

// publicIPLookupTimeout bounds the request to one endpoint.
const publicIPLookupTimeout = 2 * time.Second

// publicIPLookupHTTPClient sends the lookups directly, never through
// HTTP_PROXY/HTTPS_PROXY. README and .env.example offer those variables for
// reaching Steam, and an endpoint asked through the proxy answers with the
// proxy's exit address, which would then be shown as this server's IP (for
// example on the plugin server page).
var publicIPLookupHTTPClient = newPublicIPLookupHTTPClient()

func newPublicIPLookupHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Timeout: publicIPLookupTimeout, Transport: transport}
}

func detectPublicIP() string {
	client := publicIPLookupHTTPClient
	for _, endpoint := range publicIPLookupEndpoints {
		req, err := http.NewRequest(http.MethodGet, endpoint, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "terraria-panel/1.0")

		resp, err := client.Do(req)
		if err != nil {
			continue
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 128))
		resp.Body.Close()
		if readErr != nil || resp.StatusCode != http.StatusOK {
			continue
		}

		ipText := strings.TrimSpace(string(body))
		if net.ParseIP(ipText) != nil {
			return ipText
		}
	}

	return ""
}

// diskInfoProbe runs df for /api/system/info. df stats every mount, so a
// single hung network mount (a stale NFS or CIFS share) would otherwise hold
// the request forever; see statusCommandProbe.
var diskInfoProbe = newStatusCommandProbe("df", "可能有挂载点无响应（如失效的 NFS/CIFS 共享），期间系统信息不含磁盘数据", runStatusCommand)

func getDiskInfo() ([]gin.H, float64) {
	output, err := diskInfoProbe.output("df", "-B1", "-PT")
	if err != nil {
		return []gin.H{}, 0
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) <= 1 {
		return []gin.H{}, 0
	}

	skipFsTypes := map[string]bool{
		"tmpfs": true, "devtmpfs": true, "squashfs": true,
		"efivarfs": true, "overlay": true, "none": true,
	}

	disks := make([]gin.H, 0, len(lines)-1)
	rootUsage := 0.0

	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}

		fstype := fields[1]
		mount := fields[len(fields)-1]

		if skipFsTypes[fstype] {
			continue
		}
		if mount == "/snap" || strings.HasPrefix(mount, "/snap/") {
			continue
		}
		if mount == "/boot/efi" || mount == "/boot" {
			continue
		}

		total, err1 := strconv.ParseUint(fields[2], 10, 64)
		used, err2 := strconv.ParseUint(fields[3], 10, 64)
		avail, err3 := strconv.ParseUint(fields[4], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || total == 0 {
			continue
		}

		if total < 1*1024*1024*1024 {
			continue
		}

		usedPercent := float64(used) / float64(total) * 100
		disks = append(disks, gin.H{
			"device":       fields[0],
			"fstype":       fstype,
			"mountpoint":   mount,
			"total":        total,
			"used":         used,
			"free":         avail,
			"usagePercent": usedPercent,
		})

		if mount == "/" {
			rootUsage = usedPercent
		}
	}

	if rootUsage == 0 && len(disks) > 0 {
		if percent, ok := disks[0]["usagePercent"].(float64); ok {
			rootUsage = percent
		}
	}

	return disks, rootUsage
}

func getPanelVersion() string {
	return buildinfo.Version
}

func normalizeUpdateChannel(channel string) string {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case updateChannelDev:
		return updateChannelDev
	default:
		return updateChannelStable
	}
}

func getConfiguredUpdateChannel() string {
	cfg := config.Load()
	return normalizeUpdateChannel(cfg.UpdateChannel)
}

func parseReleaseVersion(tag string) parsedReleaseVersion {
	raw := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if raw == "" {
		return parsedReleaseVersion{}
	}

	basePart := raw
	prePart := ""
	if dashIndex := strings.Index(raw, "-"); dashIndex >= 0 {
		basePart = raw[:dashIndex]
		prePart = raw[dashIndex+1:]
	}

	baseSegments := strings.Split(basePart, ".")
	if len(baseSegments) != 3 {
		return parsedReleaseVersion{}
	}

	major, err := strconv.Atoi(baseSegments[0])
	if err != nil {
		return parsedReleaseVersion{}
	}

	minor, err := strconv.Atoi(baseSegments[1])
	if err != nil {
		return parsedReleaseVersion{}
	}

	patch, err := strconv.Atoi(baseSegments[2])
	if err != nil {
		return parsedReleaseVersion{}
	}

	parsed := parsedReleaseVersion{
		Major: major,
		Minor: minor,
		Patch: patch,
		Valid: true,
	}

	if prePart == "" {
		return parsed
	}

	preSegments := strings.Split(prePart, ".")
	parsed.PreLabel = preSegments[0]
	if len(preSegments) > 1 {
		if preNumber, err := strconv.Atoi(preSegments[len(preSegments)-1]); err == nil {
			parsed.PreNumber = preNumber
			parsed.HasPreNumber = true
		}
	}

	return parsed
}

func parseReleasePublishedAt(value string) time.Time {
	publishedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}
	}
	return publishedAt
}

// compareReleasePriority orders releases by version (1.5.6 > 1.5.6-dev.3 >
// 1.5.3-dev.3, dev.10 > dev.9), the same order tr.sh's select_release_tag
// uses. A parseable vX.Y.Z tag always beats an unparseable one; publish time
// only decides between tags the version order cannot tell apart.
func compareReleasePriority(a githubRelease, b githubRelease) int {
	validA := parseReleaseVersion(a.TagName).Valid
	validB := parseReleaseVersion(b.TagName).Valid
	switch {
	case validA && validB:
		if result := compareVersionTags(a.TagName, b.TagName); result != 0 {
			return result
		}
	case validA:
		return 1
	case validB:
		return -1
	}

	publishedAtA := parseReleasePublishedAt(a.PublishedAt)
	publishedAtB := parseReleasePublishedAt(b.PublishedAt)
	switch {
	case publishedAtA.After(publishedAtB):
		return 1
	case publishedAtA.Before(publishedAtB):
		return -1
	default:
		return strings.Compare(strings.TrimSpace(a.TagName), strings.TrimSpace(b.TagName))
	}
}

// releaseTagIsPrerelease reports a prerelease tag (vX.Y.Z-label), whatever
// the release JSON's "prerelease" flag says: like tr.sh's
// version_is_prerelease, any "-" makes a tag a prerelease.
func releaseTagIsPrerelease(tag string) bool {
	return strings.Contains(strings.TrimSpace(tag), "-")
}

// selectLatestChannelRelease picks the highest version of the channel: the dev
// channel considers prereleases and stable releases alike, so a dev machine
// still reaches a stable release that is newer than every prerelease; the
// stable channel only ever considers stable releases. A proxy that serves the
// release JSON (fetchChannelRelease) controls the "prerelease" flag, so the
// stable channel also skips every prerelease tag.
func selectLatestChannelRelease(releases []githubRelease, channel string) *githubRelease {
	var selected *githubRelease
	for i := range releases {
		release := &releases[i]
		if release.Draft {
			continue
		}

		if channel != updateChannelDev && (release.Prerelease || releaseTagIsPrerelease(release.TagName)) {
			continue
		}

		if selected == nil || compareReleasePriority(*release, *selected) > 0 {
			selected = release
		}
	}

	return selected
}

// fetchChannelRelease returns the latest release of the channel and the
// source that served the release JSON: releaseSourceGitHubAPI when it came
// from api.github.com itself, otherwise the prefix of the proxy
// (githubReleaseAPISources). installVerifiedPanelRelease needs the source: a
// proxy decides which tag the panel upgrades to, so it must not also supply
// the checksum of that tag's binary.
func fetchChannelRelease(channel string) (*githubRelease, string, error) {
	apiPath := "https://api.github.com/repos/ShourGG/tr-panel-go/releases?per_page=20"
	apiClient := &http.Client{Timeout: 15 * time.Second}

	var releases []githubRelease
	source := ""
	var lastErr error
	for _, prefix := range githubReleaseAPISources {
		apiURL := prefix + apiPath
		log.Printf("[升级] 尝试获取版本列表: %s", apiURL)
		resp, err := apiClient.Get(apiURL)
		if err != nil {
			lastErr = err
			continue
		}

		func() {
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				lastErr = fmt.Errorf("unexpected status: %d", resp.StatusCode)
				return
			}

			var decoded []githubRelease
			if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
				lastErr = err
				return
			}

			releases = decoded
			lastErr = nil
		}()

		if lastErr == nil {
			source = prefix
			break
		}
	}

	if lastErr != nil {
		return nil, "", fmt.Errorf("无法连接 GitHub Releases API: %w", lastErr)
	}
	if source != releaseSourceGitHubAPI {
		log.Printf("[升级] 版本列表来自第三方代理 %s（api.github.com 不可用）；SHA256SUMS 不会从该代理获取", source)
	}

	if release := selectLatestChannelRelease(releases, channel); release != nil {
		return release, source, nil
	}

	if channel == updateChannelDev {
		return nil, "", fmt.Errorf("当前没有可用的开发版预发布或正式版发布")
	}

	return nil, "", fmt.Errorf("当前没有可用的正式版发布")
}

func findReleaseAssetDownloadURL(release *githubRelease, assetName string) string {
	if release == nil {
		return ""
	}

	for _, asset := range release.Assets {
		if asset.Name == assetName {
			return asset.BrowserDownloadURL
		}
	}

	return ""
}

// releaseChecksumFor returns the lowercase SHA-256 that a release's SHA256SUMS
// lists for assetName. Like tr.sh's download_release_binary it uses the first
// "<sha256>  <name>" line of the asset and tolerates the CRLF line endings of
// releases up to v1.5.4.
func releaseChecksumFor(sums []byte, assetName string) (string, bool) {
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[1] != assetName {
			continue
		}
		checksum := strings.ToLower(fields[0])
		if len(checksum) != sha256.Size*2 {
			return "", false
		}
		if _, err := hex.DecodeString(checksum); err != nil {
			return "", false
		}
		return checksum, true
	}
	return "", false
}

// downloadPanelReleaseAsset fetches sourceURL into path from exactly that
// source, once, within limits: tryPanelUpgradeSources walks the sources and
// the retry rounds itself, so that it can verify what each source delivered
// before moving on, and its own error reports the sources and rounds it
// actually tried.
func downloadPanelReleaseAsset(sourceURL string, path string, limits utils.DownloadLimits) error {
	log.Printf("[升级] 下载 %s", sourceURL)
	return panelUpgradeDownloadOnce(sourceURL, path, limits)
}

// panelReleaseAssetURL is where GitHub serves assetName of release tag in this
// repository, built like tr.sh's get_release_download_url builds it.
func panelReleaseAssetURL(tag string, assetName string) string {
	return githubRepoReleases + "/download/" + tag + "/" + assetName
}

// panelReleaseAssetURLs returns the GitHub URLs of the release's binary and
// SHA256SUMS. When api.github.com is unreachable the release JSON comes from a
// third-party proxy (see fetchChannelRelease), and such a proxy must not get to
// choose where the binary or the SHA256SUMS it is checked against come from:
// the tag has to be a release tag (tr.sh's validate_version_tag) and both
// assets have to be listed under the URL GitHub gives them in this repository.
// Mirrors are only put in front of these URLs afterwards (panelUpgradeSources,
// panelChecksumsSources), as tr.sh puts its mirror in front of the URL
// get_release_download_url builds.
func panelReleaseAssetURLs(release *githubRelease) (string, string, error) {
	tag := release.TagName
	if !panelReleaseTagPattern.MatchString(tag) {
		log.Printf("[升级] 拒绝非法的 release tag %q", tag)
		return "", "", fmt.Errorf("拒绝升级：版本号 %q 不是合法的 release tag（应为 vX.Y.Z 或 vX.Y.Z-预发布标识），版本信息可能来自异常或被篡改的代理", tag)
	}
	if findReleaseAssetDownloadURL(release, panelReleaseBinaryAsset) == "" {
		return "", "", fmt.Errorf("未找到可下载的二进制文件")
	}
	if findReleaseAssetDownloadURL(release, panelReleaseChecksumsAsset) == "" {
		return "", "", fmt.Errorf("版本 %s 没有提供 SHA256SUMS 校验文件，已拒绝安装未经校验的二进制", tag)
	}
	urls := make([]string, 0, 2)
	for _, assetName := range []string{panelReleaseBinaryAsset, panelReleaseChecksumsAsset} {
		listed := findReleaseAssetDownloadURL(release, assetName)
		want := panelReleaseAssetURL(tag, assetName)
		if listed != want {
			log.Printf("[升级] 拒绝 %s 的下载地址 %q，应为 %s", assetName, listed, want)
			return "", "", fmt.Errorf("拒绝升级：版本 %s 的 %s 下载地址不是本仓库的 GitHub Releases 地址 %s，版本信息可能来自被篡改的代理", tag, assetName, want)
		}
		urls = append(urls, want)
	}
	return urls[0], urls[1], nil
}

// createPanelUpgradeFile creates an empty file of its own in dir for one
// download, so that a concurrent upgrade (or tr.sh, which uses tr-panel.new)
// can never rewrite a binary after it has been verified.
func createPanelUpgradeFile(dir string) (string, error) {
	file, err := os.CreateTemp(dir, panelUpgradeTempPrefix+"*")
	if err != nil {
		return "", err
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// removeStalePanelUpgradeFiles deletes the download files (panelUpgradeTempPrefix)
// that an upgrade killed or crashed mid-download left in dir: its deferred
// removal never ran. Call it only with selfUpgradeMu held, so that no upgrade
// is downloading into one of them. Lists dir instead of using filepath.Glob,
// which would read glob characters in the directory name as a pattern.
func removeStalePanelUpgradeFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Printf("[升级] 无法检查程序目录中遗留的下载临时文件: %v", err)
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), panelUpgradeTempPrefix) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := os.Remove(path); err != nil {
			log.Printf("[升级] 无法删除上次升级遗留的下载临时文件 %s: %v", path, err)
			continue
		}
		log.Printf("[升级] 已删除上次升级遗留的下载临时文件 %s", path)
	}
}

// panelReleaseVerification says what an installed binary was verified against.
type panelReleaseVerification struct {
	// ChecksumsSource names where the SHA256SUMS came from (panelUpgradeSourceName).
	ChecksumsSource string
	// ChecksumsFromGitHub: SHA256SUMS came from github.com itself, not a mirror.
	ChecksumsFromGitHub bool
	// DigestChecked: the binary also matched the digest api.github.com lists for it.
	DigestChecked bool
}

// fromGitHub reports whether GitHub itself vouched for the binary: its
// SHA256SUMS came from github.com, or it matched the digest api.github.com
// lists. Otherwise the check was against a mirror's copy of SHA256SUMS, which
// catches a broken or truncated download but not a mirror that forges both.
func (v panelReleaseVerification) fromGitHub() bool {
	return v.ChecksumsFromGitHub || v.DigestChecked
}

func (v panelReleaseVerification) summary() string {
	switch {
	case v.ChecksumsFromGitHub && v.DigestChecked:
		return "已通过 SHA-256 校验：与直接从 GitHub 获取的 SHA256SUMS 及 GitHub API 列出的 digest 一致"
	case v.ChecksumsFromGitHub:
		return "已通过 SHA-256 校验：与直接从 GitHub 获取的 SHA256SUMS 一致"
	case v.DigestChecked:
		return fmt.Sprintf("已通过 SHA-256 校验：与 GitHub API 列出的 digest 一致（SHA256SUMS 是镜像 %s 提供的副本）", v.ChecksumsSource)
	default:
		return fmt.Sprintf("已通过 SHA-256 校验，但无法直接从 GitHub 获取 SHA256SUMS，校验所用的是镜像 %s 提供的副本：只能确认下载完整，不能确认文件来自 GitHub 官方发布", v.ChecksumsSource)
	}
}

// panelUpgradeSourceName names a download source in logs and messages.
func panelUpgradeSourceName(source string) string {
	if source == panelUpgradeGitHubSource {
		return "GitHub 直连"
	}
	return source
}

// panelUpgradeSourceHost is the host a source prefix sends its requests to,
// whatever scheme, port or path it uses: whoever runs a host answers on all of
// them. "" for no prefix (GitHub itself).
func panelUpgradeSourceHost(prefix string) string {
	if prefix == "" {
		return ""
	}
	parsed, err := url.Parse(prefix)
	if err != nil || parsed.Hostname() == "" {
		return strings.ToLower(prefix)
	}
	return strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
}

// panelChecksumsSources is where installVerifiedPanelRelease looks for
// SHA256SUMS, in this order: GitHub itself, then the download sources except
// any on the host of releaseSource, the proxy that served the release JSON. A
// proxy that chose the tag must not also supply the checksum of its binary.
func panelChecksumsSources(sources []string, releaseSource string) []string {
	result := []string{panelUpgradeGitHubSource}
	excluded := panelUpgradeSourceHost(releaseSource)
	for _, source := range sources {
		if source == panelUpgradeGitHubSource {
			continue
		}
		if excluded != "" && panelUpgradeSourceHost(source) == excluded {
			log.Printf("[升级] 不从 %s 获取 SHA256SUMS：版本信息正是由该代理提供的", source)
			continue
		}
		result = append(result, source)
	}
	return result
}

// panelReleaseDigest returns the lower-case hex SHA-256 the release lists as
// GitHub's digest of assetName ("sha256:<hex>"), or "" when it lists none or
// one of another algorithm. Only meaningful for a release JSON that came from
// api.github.com itself; installVerifiedPanelRelease checks that.
func panelReleaseDigest(release *githubRelease, assetName string) (string, error) {
	for _, asset := range release.Assets {
		if asset.Name != assetName {
			continue
		}
		digest := strings.TrimSpace(asset.Digest)
		if digest == "" {
			return "", nil
		}
		algorithm, value, ok := strings.Cut(digest, ":")
		if !ok || !strings.EqualFold(algorithm, "sha256") {
			log.Printf("[升级] 忽略 %s 不是 SHA-256 的 digest %q", assetName, digest)
			return "", nil
		}
		value = strings.ToLower(value)
		if _, err := hex.DecodeString(value); err != nil || len(value) != sha256.Size*2 {
			return "", fmt.Errorf("GitHub API 列出的 %s digest %q 不是有效的 SHA-256，已拒绝安装", assetName, digest)
		}
		return value, nil
	}
	return "", nil
}

// readPanelReleaseChecksum returns the terraria-panel entry of the SHA256SUMS
// at path; with a digest (see installVerifiedPanelRelease) the entry has to
// match it as well.
func readPanelReleaseChecksum(path string, digest string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("读取 SHA256SUMS 校验文件失败: %v", err)
	}
	sums, err := io.ReadAll(io.LimitReader(file, releaseChecksumsMaxSize))
	file.Close()
	if err != nil {
		return "", fmt.Errorf("读取 SHA256SUMS 校验文件失败: %v", err)
	}
	expected, ok := releaseChecksumFor(sums, panelReleaseBinaryAsset)
	if !ok {
		return "", fmt.Errorf("SHA256SUMS 中没有 %s 的有效校验值，已拒绝安装未经校验的二进制", panelReleaseBinaryAsset)
	}
	if digest != "" && expected != digest {
		return "", fmt.Errorf("SHA256SUMS 中 %s 的校验值 %s 与 GitHub API 列出的 digest %s 不一致，已拒绝安装", panelReleaseBinaryAsset, expected, digest)
	}
	return expected, nil
}

// fetchVerifiedPanelBinary downloads the panel binary from sourceURL into
// binaryPath and checks it against expected, the SHA256SUMS entry tr.sh's
// download_release_binary checks. actual is the SHA-256 of what the source
// delivered, "" when it delivered nothing complete enough to hash. retry
// reports a source that failed to deliver (worth another round), as opposed
// to one that delivered content which failed verification.
func fetchVerifiedPanelBinary(cfg *config.Config, sourceURL, binaryPath, expected string) (actual string, retry bool, err error) {
	limits := utils.DownloadLimits{
		IdleTimeout: time.Duration(cfg.DownloadTimeout) * time.Second,
		Deadline:    panelBinaryDownloadDeadline,
		MaxBytes:    panelBinaryMaxSize,
	}
	if err := downloadPanelReleaseAsset(sourceURL, binaryPath, limits); err != nil {
		return "", true, fmt.Errorf("下载失败: %v", err)
	}
	info, err := os.Stat(binaryPath)
	if err != nil {
		return "", false, fmt.Errorf("检查下载文件失败: %v", err)
	}
	if info.Size() < panelBinaryMinimumSize {
		return "", false, fmt.Errorf("下载不完整 (%d bytes)", info.Size())
	}
	actual, err = computeFileSHA256(binaryPath)
	if err != nil {
		return "", false, fmt.Errorf("计算下载文件的 SHA-256 失败: %v", err)
	}
	if actual != expected {
		return actual, false, fmt.Errorf("SHA-256 校验失败（SHA256SUMS: %s，下载文件: %s），文件可能不完整或已被篡改，已拒绝安装", expected, actual)
	}
	log.Printf("[升级] 下载完成并通过 SHA-256 校验，文件大小 %d bytes，SHA-256 %s", info.Size(), actual)
	return actual, false, nil
}

// githubSaysReleaseAssetMissing reports whether a download from github.com
// itself failed with a definite "no such asset" answer (404 or 410), as
// opposed to a network failure, a timeout or a server error. GitHub serves
// every asset of every release of this repository, so such an answer proves
// that the announced release, or its asset, does not exist: a mirror must not
// then be asked for a copy of it (see installVerifiedPanelRelease).
func githubSaysReleaseAssetMissing(err error) bool {
	var statusErr *utils.HTTPStatusError
	if !errors.As(err, &statusErr) {
		return false
	}
	return statusErr.StatusCode == http.StatusNotFound || statusErr.StatusCode == http.StatusGone
}

// finalPanelUpgradeError makes tryPanelUpgradeSources stop at once and return
// the error it wraps: no other source and no further round could change the
// outcome.
type finalPanelUpgradeError struct{ err error }

func (e finalPanelUpgradeError) Error() string { return e.err.Error() }
func (e finalPanelUpgradeError) Unwrap() error { return e.err }

// tryPanelUpgradeSources calls fetch with each source until one succeeds, in
// rounds like utils.DownloadWithRetry: a source that failed to deliver (fetch
// reports retry) is asked again in the next round, after
// panelUpgradeRetryDelay, for up to retries more rounds; a source that
// delivered content which failed verification is not. A
// finalPanelUpgradeError from fetch ends the search at once. It returns the
// source that succeeded and the rounds it ran, or the last error.
func tryPanelUpgradeSources(retries int, sources []string, step string, fetch func(source string) (bool, error)) (string, int, error) {
	if retries < 0 {
		retries = 0
	}
	rounds := 0
	var lastErr error
	for attempt := 0; attempt <= retries && len(sources) > 0; attempt++ {
		rounds++
		if attempt > 0 {
			time.Sleep(panelUpgradeRetryDelay(attempt))
		}
		var retrySources []string
		for _, source := range sources {
			retry, err := fetch(source)
			if err == nil {
				return source, rounds, nil
			}
			log.Printf("[升级] %s：来源 %s 未通过下载或校验: %v", step, panelUpgradeSourceName(source), err)
			var final finalPanelUpgradeError
			if errors.As(err, &final) {
				return "", rounds, final.err
			}
			lastErr = err
			if retry {
				retrySources = append(retrySources, source)
			}
		}
		sources = retrySources
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有可用的下载源")
	}
	return "", rounds, lastErr
}

// panelBinaryAttempts downloads the binary for one SHA256SUMS candidate after
// another (installVerifiedPanelRelease) and remembers across candidates what
// each source delivered: a source whose binary is known to have another
// checksum is not downloaded from again, and one that failed to deliver in
// every round for an earlier candidate is not waited for again.
type panelBinaryAttempts struct {
	cfg        *config.Config
	binaryURL  string
	binaryPath string
	sources    []string
	// delivered maps a source to the SHA-256 of the binary it delivered.
	delivered map[string]string
	// undelivered holds the sources that failed to deliver for an earlier candidate.
	undelivered map[string]bool
	// candidates and rounds count the SHA256SUMS candidates tried and the
	// tryPanelUpgradeSources rounds run for them.
	candidates int
	rounds     int
}

func newPanelBinaryAttempts(cfg *config.Config, binaryURL string, binaryPath string) *panelBinaryAttempts {
	return &panelBinaryAttempts{
		cfg:         cfg,
		binaryURL:   binaryURL,
		binaryPath:  binaryPath,
		sources:     panelUpgradeSources(cfg, binaryURL),
		delivered:   map[string]string{},
		undelivered: map[string]bool{},
	}
}

// install downloads the binary into binaryPath from the sources, in
// tryPanelUpgradeSources rounds, until one delivers a binary that matches
// expected.
func (a *panelBinaryAttempts) install(expected string) error {
	a.candidates++
	failedToDeliver := map[string]bool{}
	_, rounds, err := tryPanelUpgradeSources(a.cfg.DownloadRetries, a.sources, "下载二进制", func(source string) (bool, error) {
		if a.undelivered[source] {
			return false, fmt.Errorf("核对上一份 SHA256SUMS 时已无法从该来源下载二进制，不再重试")
		}
		if known, ok := a.delivered[source]; ok && known != expected {
			return false, fmt.Errorf("该来源此前下载的二进制（SHA-256 %s）与 SHA256SUMS 中的 %s 不一致，不再重复下载", known, expected)
		}
		actual, retry, err := fetchVerifiedPanelBinary(a.cfg, source+a.binaryURL, a.binaryPath, expected)
		if actual != "" {
			a.delivered[source] = actual
		}
		failedToDeliver[source] = retry
		return retry, err
	})
	a.rounds += rounds
	if err != nil {
		for source, failed := range failedToDeliver {
			if failed {
				a.undelivered[source] = true
			}
		}
	}
	return err
}

// installVerifiedPanelRelease downloads the release binary next to execPath,
// verifies it and only then swaps it in, keeping the previous binary as
// execPath+".bak". On any error the current binary stays untouched and no
// download is left behind.
//
// Trust model (tr.sh's download_release_binary follows the same rules).
// releaseSource is where fetchChannelRelease got the release JSON:
// api.github.com itself (releaseSourceGitHubAPI) or a third-party proxy, which
// can announce any tag, including one it made up. Therefore:
//
//  1. Both assets are this repository's GitHub release assets of the tag
//     (panelReleaseAssetURLs), whatever URLs the release JSON lists.
//  2. SHA256SUMS is fetched first from github.com itself, with the short
//     panelChecksumsGitHubTimeout; only if that fails from the download
//     mirrors, and never from the host that served the release JSON
//     (panelChecksumsSources). A proxy that announced a forged release thus
//     cannot vouch for its own binary. Only a failure to reach GitHub counts:
//     a definite 404 or 410 from github.com (githubSaysReleaseAssetMissing)
//     proves that the tag has no SHA256SUMS there and ends the upgrade, so
//     no mirror can supply one for a made-up tag.
//  3. The binary may come from any source (configured mirror, default
//     mirrors, then GitHub), but has to match that SHA256SUMS entry; a source
//     whose download or verification fails is passed over for the next one.
//  4. When the release JSON came from api.github.com itself and lists a
//     "sha256:" digest for the binary, the SHA256SUMS entry, and with it the
//     binary, has to match that digest too.
//  5. A SHA256SUMS from github.com, or one that matched that digest, is
//     final: when no binary matches it, nothing is installed. A mirror's
//     SHA256SUMS that no binary matches (a broken or forged copy) is not: the
//     next checksum source is asked and the binaries are checked against its
//     SHA256SUMS (panelBinaryAttempts), so a single mirror cannot block the
//     upgrade. Every candidate still comes from a source other than the one
//     that served the release JSON.
//
// A SHA256SUMS that only a mirror delivered (GitHub unreachable, no digest)
// is that mirror's copy: it proves the download intact, not genuine. The
// returned verification says which case applied; SelfUpgrade tells the user.
func installVerifiedPanelRelease(cfg *config.Config, release *githubRelease, releaseSource string, execPath string) (panelReleaseVerification, error) {
	var verification panelReleaseVerification
	binaryURL, checksumsURL, err := panelReleaseAssetURLs(release)
	if err != nil {
		return verification, err
	}
	digest := ""
	if releaseSource == releaseSourceGitHubAPI {
		if digest, err = panelReleaseDigest(release, panelReleaseBinaryAsset); err != nil {
			return verification, err
		}
	} else {
		log.Printf("[升级] 版本信息来自代理 %s：不使用其中的 digest，也不从该代理获取 SHA256SUMS", releaseSource)
	}

	// Next to execPath, so that the final rename stays on one file system.
	dir := filepath.Dir(execPath)
	binaryPath, err := createPanelUpgradeFile(dir)
	if err != nil {
		return verification, fmt.Errorf("无法在程序目录创建下载临时文件: %v", err)
	}
	defer os.Remove(binaryPath)
	checksumsPath, err := createPanelUpgradeFile(dir)
	if err != nil {
		return verification, fmt.Errorf("无法在程序目录创建下载临时文件: %v", err)
	}
	defer os.Remove(checksumsPath)

	// SHA256SUMS: GitHub itself first, then the mirrors the release JSON did
	// not come from; for each one, the binary from any source that matches it.
	checksumsSources := panelChecksumsSources(panelUpgradeSources(cfg, checksumsURL), releaseSource)
	binaries := newPanelBinaryAttempts(cfg, binaryURL, binaryPath)
	// checked maps the binary's SHA-256 of each SHA256SUMS already checked to its source.
	checked := map[string]string{}
	var binaryErr error
	checksumsSource, rounds, err := tryPanelUpgradeSources(cfg.DownloadRetries, checksumsSources, "获取 SHA256SUMS", func(source string) (bool, error) {
		limits := utils.DownloadLimits{
			IdleTimeout: time.Duration(cfg.DownloadTimeout) * time.Second,
			Deadline:    panelChecksumsDownloadDeadline,
			MaxBytes:    releaseChecksumsMaxSize,
		}
		if source == panelUpgradeGitHubSource {
			limits.IdleTimeout = panelChecksumsGitHubTimeout
		}
		if err := downloadPanelReleaseAsset(source+checksumsURL, checksumsPath, limits); err != nil {
			if source == panelUpgradeGitHubSource && githubSaysReleaseAssetMissing(err) {
				return false, finalPanelUpgradeError{fmt.Errorf("GitHub 上没有版本 %s 的 SHA256SUMS（%v）：本仓库没有这个版本或它没有发布校验文件，版本信息可能来自被篡改的代理，已拒绝安装，也不会改用镜像提供的 SHA256SUMS", release.TagName, err)}
			}
			return true, fmt.Errorf("下载 SHA256SUMS 校验文件失败: %v", err)
		}
		expected, err := readPanelReleaseChecksum(checksumsPath, digest)
		if err != nil {
			return false, err
		}
		if previous, ok := checked[expected]; ok {
			return false, fmt.Errorf("SHA256SUMS 与 %s 提供的相同，已核对过，没有下载源的二进制与之一致", panelUpgradeSourceName(previous))
		}
		checked[expected] = source
		if err := binaries.install(expected); err != nil {
			binaryErr = err
			if source == panelUpgradeGitHubSource || digest != "" {
				return false, finalPanelUpgradeError{err}
			}
			log.Printf("[升级] 没有下载源的二进制与镜像 %s 提供的 SHA256SUMS 一致（可能是该镜像的错误或伪造副本），改用下一个来源的 SHA256SUMS", source)
			return false, fmt.Errorf("没有下载源的二进制与该镜像提供的 SHA256SUMS 一致: %v", err)
		}
		return false, nil
	})
	if err != nil {
		if binaryErr != nil {
			checkedNote := ""
			if binaries.candidates > 1 {
				checkedNote = fmt.Sprintf("（已依次核对 %d 份不同来源的 SHA256SUMS）", binaries.candidates)
			}
			return verification, fmt.Errorf("已尝试 %d 个下载源共 %d 轮，均未通过下载或 SHA-256 校验%s，已拒绝安装；最后一个错误: %v", len(binaries.sources), binaries.rounds, checkedNote, binaryErr)
		}
		skipped := ""
		if releaseSource != releaseSourceGitHubAPI {
			skipped = "，不使用提供版本信息的代理 " + releaseSource
		}
		return verification, fmt.Errorf("已从 %d 个来源（先 GitHub 直连，再镜像%s）尝试 %d 轮，均未取得有效的 SHA256SUMS，已拒绝安装未经校验的二进制；最后一个错误: %v", len(checksumsSources), skipped, rounds, err)
	}
	verification.ChecksumsSource = panelUpgradeSourceName(checksumsSource)
	verification.ChecksumsFromGitHub = checksumsSource == panelUpgradeGitHubSource
	verification.DigestChecked = digest != ""
	if !verification.ChecksumsFromGitHub {
		log.Printf("[升级] 无法直接从 GitHub 获取 SHA256SUMS，改用镜像 %s 提供的副本", checksumsSource)
	}
	if err := os.Chmod(binaryPath, 0755); err != nil {
		return verification, fmt.Errorf("设置新版本可执行权限失败: %v", err)
	}
	// The new binary's data must be on disk before it takes execPath: the
	// first rename below moves execPath away, so the second one does not
	// replace an existing name and ext4's auto_da_alloc does not flush it.
	// A crash right after the upgrade would otherwise leave an empty or
	// truncated binary that systemd restarts in a loop.
	if err := syncPanelUpgradeFile(binaryPath); err != nil {
		return verification, fmt.Errorf("写入新版本到磁盘失败: %v", err)
	}
	log.Printf("[升级] 版本 %s %s，开始替换", release.TagName, verification.summary())

	backupPath := execPath + ".bak"
	os.Remove(backupPath)
	if err := os.Rename(execPath, backupPath); err != nil {
		return verification, fmt.Errorf("备份当前版本失败: %v", err)
	}
	if err := os.Rename(binaryPath, execPath); err != nil {
		// Rollback
		os.Rename(backupPath, execPath)
		return verification, fmt.Errorf("替换二进制失败: %v", err)
	}
	// Both renames are durable once their directory is synced. The new binary
	// is in place either way, so a failure here is only logged.
	if err := syncPanelUpgradeDirectory(dir); err != nil {
		log.Printf("[升级] 同步程序目录 %s 失败（替换已完成）: %v", dir, err)
	}
	return verification, nil
}

func trimReleaseVersion(tag string) string {
	return strings.TrimPrefix(strings.TrimSpace(tag), "v")
}

// compareVersionTags compares the panel's SemVer-like release tags without
// treating an older channel release as an upgrade target.
func compareVersionTags(a, b string) int {
	parsedA := parseReleaseVersion(a)
	parsedB := parseReleaseVersion(b)
	if !parsedA.Valid || !parsedB.Valid {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}

	for _, pair := range [][2]int{
		{parsedA.Major, parsedB.Major},
		{parsedA.Minor, parsedB.Minor},
		{parsedA.Patch, parsedB.Patch},
	} {
		if pair[0] > pair[1] {
			return 1
		}
		if pair[0] < pair[1] {
			return -1
		}
	}

	if parsedA.PreLabel == "" && parsedB.PreLabel != "" {
		return 1
	}
	if parsedA.PreLabel != "" && parsedB.PreLabel == "" {
		return -1
	}
	if parsedA.PreLabel != parsedB.PreLabel {
		return strings.Compare(parsedA.PreLabel, parsedB.PreLabel)
	}
	if parsedA.HasPreNumber && parsedB.HasPreNumber {
		return compareInts(parsedA.PreNumber, parsedB.PreNumber)
	}
	if parsedA.HasPreNumber && !parsedB.HasPreNumber {
		return 1
	}
	if !parsedA.HasPreNumber && parsedB.HasPreNumber {
		return -1
	}
	return 0
}

func compareInts(a, b int) int {
	if a > b {
		return 1
	}
	if a < b {
		return -1
	}
	return 0
}

// panelReleasePageURL is the GitHub page of release tag in this repository,
// or the releases list for a tag that is not a release tag. The update dialog
// links it, and the release JSON may come from a proxy (fetchChannelRelease),
// so its html_url is never passed on: a proxy could point it at a look-alike
// page or a javascript: URL.
func panelReleasePageURL(tag string) string {
	if !panelReleaseTagPattern.MatchString(tag) {
		return githubRepoReleases
	}
	return githubRepoReleases + "/tag/" + tag
}

func GetUpdateInfo(c *gin.Context) {
	channel := getConfiguredUpdateChannel()
	currentVersion := getPanelVersion()

	response := gin.H{
		"channel":        channel,
		"currentVersion": currentVersion,
		"latestVersion":  currentVersion,
		"latestTag":      "",
		"hasUpdate":      false,
		"updateUrl":      githubRepoReleases,
		"downloadUrl":    "",
		"checksumsUrl":   "",
		"releaseNotes":   "",
	}

	release, _, err := fetchChannelRelease(channel)
	if err != nil {
		response["error"] = err.Error()
		c.JSON(http.StatusOK, models.SuccessResponse(response))
		return
	}

	latestVersion := trimReleaseVersion(release.TagName)
	response["latestVersion"] = latestVersion
	response["latestTag"] = release.TagName
	response["updateUrl"] = panelReleasePageURL(release.TagName)
	// The update dialog builds its manual upgrade command from these URLs
	// when the in-panel upgrade fails, for instance because SelfUpgrade
	// refused a release whose assets are not this repository's assets of the
	// announced tag. So they pass the same check (panelReleaseAssetURLs):
	// a proxy that served the release JSON must not get to point the command
	// at another release, such as an older genuine one.
	if binaryURL, checksumsURL, err := panelReleaseAssetURLs(release); err == nil {
		response["downloadUrl"] = binaryURL
		response["checksumsUrl"] = checksumsURL
	}
	response["releaseNotes"] = strings.TrimSpace(strings.ReplaceAll(release.Body, "\r\n", "\n"))
	response["hasUpdate"] = compareVersionTags(latestVersion, currentVersion) > 0
	c.JSON(http.StatusOK, models.SuccessResponse(response))
}

// SelfUpgrade handles POST /system/upgrade
func SelfUpgrade(c *gin.Context) {
	if !selfUpgradeMu.TryLock() {
		c.JSON(http.StatusConflict, models.ErrorResponse("面板升级正在进行中，或已升级完成正在等待服务重启，请勿重复操作"))
		return
	}
	// Unlocked again unless the new binary is installed (see selfUpgradeMu).
	installed := false
	defer func() {
		if !installed {
			selfUpgradeMu.Unlock()
		}
	}()

	// 1. The binary to replace. With selfUpgradeMu held no upgrade is
	// downloading next to it, so whatever an upgrade that was killed
	// mid-download left there can go.
	execPath, err := selfUpgradeExecutable()
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse("无法获取当前程序路径: "+err.Error()))
		return
	}
	removeStalePanelUpgradeFiles(filepath.Dir(execPath))

	// 2. The latest release of the configured channel
	currentVersion := getPanelVersion()
	channel := getConfiguredUpdateChannel()
	release, releaseSource, err := fetchSelfUpgradeRelease(channel)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse(err.Error()))
		return
	}

	latestVersion := trimReleaseVersion(release.TagName)
	versionComparison := compareVersionTags(latestVersion, currentVersion)
	if versionComparison == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "已是最新版本 " + currentVersion, "upgraded": false})
		return
	}
	if versionComparison < 0 {
		c.JSON(http.StatusOK, gin.H{
			"success":  true,
			"message":  fmt.Sprintf("当前版本 %s 高于 %s 通道版本 %s，已跳过降级", currentVersion, channel, latestVersion),
			"upgraded": false,
		})
		return
	}

	// 3. Download, verify (see installVerifiedPanelRelease), backup -> replace
	verification, err := installVerifiedPanelRelease(config.Load(), release, releaseSource, execPath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.ErrorResponse(err.Error()))
		return
	}
	installed = true

	log.Printf("[升级] 二进制已替换，版本 %s -> %s，即将重启服务...", currentVersion, latestVersion)

	// 4. Respond first, then restart. A binary checked only against a
	// mirror's copy of SHA256SUMS is reported as such.
	message := fmt.Sprintf("升级成功 %s -> %s，正在重启服务...", currentVersion, latestVersion)
	if !verification.fromGitHub() {
		message += "（注意：" + verification.summary() + "）"
	}
	c.JSON(http.StatusOK, gin.H{
		"success":          true,
		"upgraded":         true,
		"message":          message,
		"oldVersion":       currentVersion,
		"newVersion":       latestVersion,
		"verification":     verification.summary(),
		"verifiedByGitHub": verification.fromGitHub(),
		// The update dialog names the mirror when verifiedByGitHub is false.
		"checksumsSource": verification.ChecksumsSource,
	})

	// Schedule restart after response is sent
	go restartPanelService()
}

func getServerVersionInfo(serverType string) (string, string) {
	switch serverType {
	case "vanilla":
		if version, ok := getInstalledGameVersion("vanilla"); ok {
			return version, version
		}
		return "-", "-"
	case "tmodloader":
		if version, ok := getInstalledGameVersion("tmodloader"); ok {
			if terrariaVersion := getInstalledTModLoaderTerrariaVersion(); terrariaVersion != "" {
				return version, terrariaVersion
			}
			return version, "由当前 tModLoader 版本决定"
		}
		return "-", "-"
	case "tshock":
		// Only GET /api/system/info calls this, every 5s while the dashboard
		// is open: after a dotnet run timed out it fails at once for a while
		// (dotnetRuntimeCheckPolled) instead of waiting on every poll.
		detection := inspectTShockInstallationWith(filepath.Join(config.ServersDir, "tshock"), dotnetRuntimeCheckPolled)
		if version, ok := installedTShockVersion(detection, "6"); ok {
			return version, "1.4.5.6"
		}
		if version, ok := installedTShockVersion(detection, "5"); ok {
			return version, "1.4.4.9"
		}
		return "-", "-"
	default:
		return "-", "-"
	}
}

func getServerTypeDisplayName(serverType string) string {
	switch serverType {
	case "vanilla":
		return "原版"
	case "tmodloader":
		return "tModLoader"
	case "tshock":
		return "TShock"
	default:
		return serverType
	}
}

func getServerRuntimeInfo() gin.H {
	result := gin.H{
		"hasRunningServer": false,
		"runningRoomCount": 0,
		"serverUptime":     0,
		"serverVersion":    "-",
		"terrariaVersion":  "-",
		"serverType":       "-",
		"gamePort":         0,
		"roomName":         "-",
		"roomId":           0,
		"runningRooms":     []gin.H{},
	}

	if roomStorage == nil {
		return result
	}

	rooms, err := roomStorage.GetAll()
	if err != nil {
		return result
	}

	runningRooms := 0
	var selectedRoomID int
	var selectedRoomName string
	var selectedServerType string
	var selectedGamePort int
	var selectedServerUptime int
	var selectedServerVersion string
	var selectedTerrariaVersion string
	runningRoomItems := make([]gin.H, 0)

	for i := range rooms {
		room := &rooms[i]
		if syncRoomRuntimeState(room) {
			runningRooms++
			serverVersion, terrariaVersion := getServerVersionInfo(room.ServerType)
			uptimeSeconds := 0
			if room.StartTime != nil {
				seconds := int(time.Since(*room.StartTime).Seconds())
				if seconds > 0 {
					uptimeSeconds = seconds
				}
			}

			runningRoomItems = append(runningRoomItems, gin.H{
				"id":               room.ID,
				"name":             room.Name,
				"serverType":       room.ServerType,
				"serverTypeText":   getServerTypeDisplayName(room.ServerType),
				"gamePort":         room.Port,
				"uptime":           uptimeSeconds,
				"serverVersion":    serverVersion,
				"terrariaVersion":  terrariaVersion,
				"configuredWorld":  room.WorldFile,
				"maxPlayers":       room.MaxPlayers,
				"configuredStatus": room.Status,
			})

			if selectedRoomID == 0 {
				selectedRoomID = room.ID
				selectedRoomName = room.Name
				selectedServerType = room.ServerType
				selectedGamePort = room.Port
				selectedServerUptime = uptimeSeconds
				selectedServerVersion = serverVersion
				selectedTerrariaVersion = terrariaVersion
			}
		}
	}

	if runningRooms == 0 {
		return result
	}

	result["hasRunningServer"] = true
	result["runningRoomCount"] = runningRooms
	result["serverUptime"] = selectedServerUptime
	result["serverVersion"] = selectedServerVersion
	result["terrariaVersion"] = selectedTerrariaVersion
	result["serverType"] = selectedServerType
	result["gamePort"] = selectedGamePort
	result["roomName"] = selectedRoomName
	result["roomId"] = selectedRoomID
	result["runningRooms"] = runningRoomItems

	return result
}

func GetSystemInfo(c *gin.Context) {
	cpuUsage := getCPUUsage()
	memUsage := getMemoryUsage()
	memTotal, memAvailable := readMemInfo()
	systemUptime := getSystemUptimeSeconds()
	hostname, localIPs := getHostnameAndIPs()
	uploadSpeed, downloadSpeed := getNetworkSpeeds()
	disks, diskUsage := getDiskInfo()
	serverInfo := getServerRuntimeInfo()
	cfg := config.Load()

	publicIP, publicIPDetecting := getConfiguredPublicIPStatus()

	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"cpu":              cpuUsage,
		"memory":           memUsage,
		"disk":             diskUsage,
		"os":               getOSInfo(),
		"arch":             runtime.GOARCH,
		"cpuModel":         getCPUModel(),
		"cpuCores":         runtime.NumCPU(),
		"totalMemory":      memTotal,
		"freeMemory":       memAvailable,
		"uptime":           systemUptime,
		"systemUptime":     systemUptime,
		"hostname":         hostname,
		"localIPs":         localIPs,
		"publicIP":         publicIP,
		"uploadSpeed":      uploadSpeed,
		"downloadSpeed":    downloadSpeed,
		"disks":            disks,
		"panelPort":        cfg.Port,
		"panelVersion":     getPanelVersion(),
		"hasRunningServer": serverInfo["hasRunningServer"],
		"runningRoomCount": serverInfo["runningRoomCount"],
		"serverUptime":     serverInfo["serverUptime"],
		"serverVersion":    serverInfo["serverVersion"],
		"terrariaVersion":  serverInfo["terrariaVersion"],
		"serverType":       serverInfo["serverType"],
		"gamePort":         serverInfo["gamePort"],
		"roomName":         serverInfo["roomName"],
		"roomId":           serverInfo["roomId"],
		"runningRooms":     serverInfo["runningRooms"],
		"goroutine":        runtime.NumGoroutine(),
		"goVersion":        runtime.Version(),
		"goMemory": gin.H{
			"alloc":        float64(m.Alloc) / 1024 / 1024,
			"heapAlloc":    float64(m.HeapAlloc) / 1024 / 1024,
			"totalAlloc":   float64(m.TotalAlloc) / 1024 / 1024,
			"sys":          float64(m.Sys) / 1024 / 1024,
			"numGC":        m.NumGC,
			"numGoroutine": runtime.NumGoroutine(),
		},
		// The external public IP lookup is still running in the background;
		// a later request returns its result in publicIP.
		"publicIPDetecting": publicIPDetecting,
	}))
}

func GetCPU(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"usage": getCPUUsage(),
		},
	})
}

func GetMemory(c *gin.Context) {
	memUsage := getMemoryUsage()
	memTotal, memAvailable := readMemInfo()
	usedMemory := uint64(0)
	if memTotal >= memAvailable {
		usedMemory = memTotal - memAvailable
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"usage": memUsage,
			"used":  usedMemory,
			"free":  memAvailable,
			"total": memTotal,
		},
	})
}

func GetSystemInfoDetail(c *gin.Context) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"cpuCores":  runtime.NumCPU(),
		"goroutine": runtime.NumGoroutine(),
		"memory": gin.H{
			"alloc":      m.Alloc / 1024 / 1024,
			"totalAlloc": m.TotalAlloc / 1024 / 1024,
			"sys":        m.Sys / 1024 / 1024,
		},
	}))
}

func GetPanelStatus(c *gin.Context) {
	c.JSON(http.StatusOK, models.SuccessResponse(gin.H{
		"startedAt":     panelStartedAt.Format(time.RFC3339Nano),
		"startedAtUnix": panelStartedAt.Unix(),
		"now":           time.Now().UTC().Format(time.RFC3339Nano),
	}))
}
