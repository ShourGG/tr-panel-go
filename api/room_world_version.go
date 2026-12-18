package api

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"terraria-panel/config"
)

// terrariaWorldReleases maps a Terraria version to the release number that
// version writes into the first int32 of a .wld header (Main.curRelease). A
// server refuses to load a world whose release is newer than its own.
//
// Source: TEdit's versions.json "gameVersionToSaveVersion" table (TEdit
// commit cb2cc93947, 2026-12-02), whose save versions TEdit reads and writes
// in world headers. Cross-checks: 1.4.4.9 = 279 and 1.4.5.6 = 319 match the
// network protocol numbers seen in QA with TShock 5.2.4 and TShock 6.1.0.
// Versions after the newest entry are unknown and never block a copy.
var terrariaWorldReleases = map[string]int{
	"1.4.0.1": 225, "1.4.0.2": 226, "1.4.0.3": 227, "1.4.0.4": 228, "1.4.0.5": 230,
	"1.4.1": 232, "1.4.1.1": 233, "1.4.1.2": 234,
	"1.4.2": 235, "1.4.2.1": 236, "1.4.2.2": 237, "1.4.2.3": 238,
	"1.4.3": 242, "1.4.3.1": 243, "1.4.3.2": 244, "1.4.3.3": 245, "1.4.3.4": 246, "1.4.3.5": 247, "1.4.3.6": 248,
	"1.4.4": 269, "1.4.4.1": 270, "1.4.4.2": 271, "1.4.4.3": 272, "1.4.4.4": 273, "1.4.4.5": 274,
	"1.4.4.6": 275, "1.4.4.7": 276, "1.4.4.8": 277, "1.4.4.8.1": 278, "1.4.4.9": 279,
	"1.4.5.0": 315, "1.4.5.1": 315, "1.4.5.2": 315, "1.4.5.3": 316, "1.4.5.4": 317,
	"1.4.5.5": 318, "1.4.5.6": 319, "1.4.5.7": 325, "1.4.5.8": 326,
	"1.4.6.0": 329, "1.4.6.1": 329, "1.4.6.2": 329,
}

var terrariaVersionPattern = regexp.MustCompile(`^1(\.[0-9]+){2,4}$`)

// terrariaFileTypeWorld is FileType.World in the "relogic" metadata block
// that follows the release number in every world saved since release 135.
const terrariaFileTypeWorld = 2

// readTerrariaWorldRelease returns the release number stored in a .wld
// header. Files that do not look like a Terraria world are reported as an
// error so callers can skip the check instead of blocking on garbage.
func readTerrariaWorldRelease(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	header := make([]byte, 12)
	read, err := io.ReadFull(file, header)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, err
	}
	if read < 4 {
		return 0, fmt.Errorf("world header is truncated")
	}
	release := int(int32(binary.LittleEndian.Uint32(header[:4])))
	if release <= 0 || release > 10000 {
		return 0, fmt.Errorf("world header release %d is out of range", release)
	}
	if release >= 135 && (read < len(header) || string(header[4:11]) != "relogic" || header[11] != terrariaFileTypeWorld) {
		return 0, fmt.Errorf("world header has no Terraria world signature")
	}
	return release, nil
}

type roomServerWorldSupport struct {
	TerrariaVersion string
	Release         int
	Source          string
}

// detectRoomServerWorldSupport resolves the newest world release the server
// that would run this room can load. The Terraria version is read from the
// installed server assembly (Main.versionNumber, e.g. "v1.4.5.8"); a vanilla
// install without its .NET assembly falls back to the panel's version marker.
// ok is false when the version is unknown or newer than the release table.
func detectRoomServerWorldSupport(serverType string, roomDir string) (roomServerWorldSupport, bool) {
	var assemblies []string
	marker := ""
	switch serverType {
	case "vanilla":
		vanillaDir := filepath.Join(config.ServersDir, "vanilla")
		if serverBin, err := findVanillaServerBinary(vanillaDir); err == nil {
			assemblies = append(assemblies, filepath.Join(filepath.Dir(serverBin), "TerrariaServer.exe"))
		}
		marker = filepath.Join(vanillaDir, ".installed_version")
	case "tshock":
		// A started room runs its own copy of the TShock package; before the
		// first start only the shared package exists.
		for _, tshockDir := range []string{filepath.Join(roomDir, "tshock"), filepath.Join(config.ServersDir, "tshock")} {
			assemblies = append(assemblies, filepath.Join(tshockDir, "bin", "OTAPI.dll"), filepath.Join(tshockDir, "OTAPI.dll"))
		}
	case "tmodloader":
		assemblies = append(assemblies, filepath.Join(config.ServersDir, "tModLoader", "tModLoader.dll"))
	default:
		return roomServerWorldSupport{}, false
	}

	version, source := "", ""
	for _, assembly := range assemblies {
		if info, err := os.Stat(assembly); err != nil || !info.Mode().IsRegular() {
			continue
		}
		detected, err := readAssemblyTerrariaVersion(assembly)
		if err != nil {
			log.Printf("[WARN] 无法从 %s 识别 Terraria 版本: %v", assembly, err)
			break
		}
		version, source = detected, assembly
		break
	}
	if version == "" && marker != "" {
		if raw, ok := readTrimmedFile(marker); ok && terrariaVersionPattern.MatchString(raw) {
			version, source = raw, marker
		}
	}
	release, known := terrariaWorldReleases[version]
	if !known {
		return roomServerWorldSupport{TerrariaVersion: version, Source: source}, false
	}
	return roomServerWorldSupport{TerrariaVersion: version, Release: release, Source: source}, true
}

const (
	assemblyScanChunk   = 1 << 20
	assemblyScanOverlap = 64
)

// readAssemblyTerrariaVersion finds the Terraria version literal
// ("v1.4.4.9") in a .NET assembly's #US string heap. A heap entry is a length
// byte (2*chars+1), the UTF-16LE text and a one-byte terminal flag, so only
// complete string literals match. The server, OTAPI and tModLoader
// assemblies each contain exactly one such literal (Main.versionNumber);
// anything else is reported as undetermined.
func readAssemblyTerrariaVersion(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	found := map[string]struct{}{}
	window := make([]byte, 0, assemblyScanChunk+assemblyScanOverlap)
	chunk := make([]byte, assemblyScanChunk)
	for {
		read, readErr := io.ReadFull(file, chunk)
		window = append(window, chunk[:read]...)
		collectTerrariaVersionLiterals(window, found)
		if readErr == io.EOF || errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}
		if readErr != nil {
			return "", readErr
		}
		// Keep enough tail to complete a literal split across chunks; any
		// literal is at most 1 + 2*20 + 1 bytes long.
		window = append(window[:0], window[len(window)-assemblyScanOverlap:]...)
	}
	if len(found) != 1 {
		versions := make([]string, 0, len(found))
		for version := range found {
			versions = append(versions, version)
		}
		return "", fmt.Errorf("found %d Terraria version literals %v, want exactly one", len(found), versions)
	}
	for version := range found {
		return version, nil
	}
	return "", nil
}

var utf16VersionPrefix = []byte("v\x001\x00.\x00")

func collectTerrariaVersionLiterals(data []byte, found map[string]struct{}) {
	for offset := 0; ; {
		index := bytes.Index(data[offset:], utf16VersionPrefix)
		if index < 0 {
			return
		}
		start := offset + index
		offset = start + len(utf16VersionPrefix)
		end := offset
		var text strings.Builder
		text.WriteString("1.")
		for end+1 < len(data) && data[end+1] == 0 && (data[end] == '.' || (data[end] >= '0' && data[end] <= '9')) {
			text.WriteByte(data[end])
			end += 2
		}
		version := text.String()
		chars := len(version) + 1 // the leading "v"
		if start == 0 || int(data[start-1]) != 2*chars+1 || end >= len(data) || data[end] > 1 {
			continue
		}
		if terrariaVersionPattern.MatchString(version) {
			found[version] = struct{}{}
		}
	}
}

// worldVersionTooNewError reports a world saved by a newer Terraria than the
// target server. Terraria refuses to load such a world, so it is never copied.
type worldVersionTooNewError struct {
	WorldFile    string
	WorldRelease int
	Server       roomServerWorldSupport
	ServerType   string
}

func (err *worldVersionTooNewError) Error() string {
	return fmt.Sprintf("世界「%s」由更新版本的泰拉瑞亚保存（世界版本 %d），当前 %s 服务端（Terraria %s，最高支持世界版本 %d）无法加载。请先在「游戏安装」中更新服务端，或改用其他世界",
		err.WorldFile, err.WorldRelease, getServerTypeDisplayName(err.ServerType), err.Server.TerrariaVersion, err.Server.Release)
}

// newWorldCopyVersionCheck returns a check for one room start. The server
// version is resolved lazily, once, because it requires scanning a large
// assembly and is only needed when a world is actually about to be copied.
// Unreadable headers and undetermined server versions are logged and allowed,
// preserving the previous behavior when no reliable comparison is possible.
func newWorldCopyVersionCheck(serverType string, roomDir string) func(sourcePath string) error {
	resolved := false
	var support roomServerWorldSupport
	var supportKnown bool
	return func(sourcePath string) error {
		worldRelease, err := readTerrariaWorldRelease(sourcePath)
		if err != nil {
			log.Printf("[WARN] 无法读取世界文件版本，跳过版本检查: %s: %v", sourcePath, err)
			return nil
		}
		if !resolved {
			support, supportKnown = detectRoomServerWorldSupport(serverType, roomDir)
			resolved = true
		}
		if !supportKnown {
			log.Printf("[WARN] 无法确定 %s 服务端支持的世界版本（Terraria 版本: %q，来源: %q），跳过世界版本检查: %s",
				serverType, support.TerrariaVersion, support.Source, sourcePath)
			return nil
		}
		if worldRelease > support.Release {
			return &worldVersionTooNewError{
				WorldFile:    filepath.Base(sourcePath),
				WorldRelease: worldRelease,
				Server:       support,
				ServerType:   serverType,
			}
		}
		return nil
	}
}

func respondWorldVersionTooNew(c *gin.Context, err *worldVersionTooNewError) {
	log.Printf("[ERROR] %s", err.Error())
	c.JSON(http.StatusConflict, gin.H{
		"success":               false,
		"code":                  "WORLD_VERSION_TOO_NEW",
		"message":               err.Error(),
		"worldFile":             err.WorldFile,
		"worldRelease":          err.WorldRelease,
		"serverRelease":         err.Server.Release,
		"serverTerrariaVersion": err.Server.TerrariaVersion,
	})
}
