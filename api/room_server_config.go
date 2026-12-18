package api

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"

	"terraria-panel/config"
	"terraria-panel/models"
)

// tModLoaderRoomConfigSuffix names the generated per-room tModLoader server
// config (data/configs/room-<id>-tmodloader.txt). Deletion and file-manager
// ownership checks use the same suffix as the generator.
const tModLoaderRoomConfigSuffix = "-tmodloader.txt"

func tModLoaderRoomConfigPath(roomID int) string {
	return filepath.Join(config.DataDir, "configs", fmt.Sprintf("room-%d%s", roomID, tModLoaderRoomConfigSuffix))
}

// writeRoomServerConfigFile publishes a generated server config. Every such
// file carries the room password, so it is kept owner-readable only.
// os.WriteFile keeps the mode of an existing file, and a file-manager save or
// upload republishes these room-owned paths as 0644, so an existing file is
// tightened before the password is written into it.
func writeRoomServerConfigFile(path string, content string) error {
	if err := os.Chmod(path, 0600); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("设置配置文件权限失败: %w", err)
	}
	return os.WriteFile(path, []byte(content), 0600)
}

// roomServerConfigPatterns match the generated per-room server configs in
// data/configs (see generatedRoomConfigPaths).
var roomServerConfigPatterns = []string{"room-*-config.txt", "room-*-tshock.properties", "room-*" + tModLoaderRoomConfigSuffix}

// RestrictRoomServerConfigPermissions runs at startup and makes the existing
// generated room configs owner-readable only. A start rewrites the config of
// its room with mode 0600 (writeRoomServerConfigFile), but v1.5.4 and earlier
// wrote the vanilla and TShock configs, which contain the room password, with
// mode 0644, and a room that is not started again would keep such a file.
// Only regular files with the generated names are changed (no symlinks). It
// returns how many files were tightened. Windows has no such permission bits.
func RestrictRoomServerConfigPermissions() (int, error) {
	if runtime.GOOS == "windows" {
		return 0, nil
	}
	configDir := filepath.Join(config.DataDir, "configs")
	entries, err := os.ReadDir(configDir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	tightened := 0
	var failures []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !matchesRoomServerConfigName(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Mode().Perm()&0077 == 0 {
			continue
		}
		if err := os.Chmod(filepath.Join(configDir, entry.Name()), 0600); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", entry.Name(), err))
			continue
		}
		tightened++
	}
	if len(failures) > 0 {
		return tightened, fmt.Errorf("收紧房间配置文件权限失败: %s", strings.Join(failures, "; "))
	}
	return tightened, nil
}

func matchesRoomServerConfigName(name string) bool {
	for _, pattern := range roomServerConfigPatterns {
		if matched, _ := filepath.Match(pattern, name); matched {
			return true
		}
	}
	return false
}

// serverConfigWriter renders Terraria-style "key=value" server config lines.
// Terraria's Main.LoadDedConfig reads the file with StreamReader.ReadLine,
// which ends a line at CR, LF or CRLF. A stored room value containing either
// character could therefore append arbitrary extra keys (for example a second
// world= or port=), so such values are rejected instead of being written.
type serverConfigWriter struct {
	builder strings.Builder
	err     error
}

func (writer *serverConfigWriter) comment(text string) {
	writer.line("#", "", text)
}

func (writer *serverConfigWriter) set(key string, label string, value string) {
	writer.line(key+"=", label, value)
}

func (writer *serverConfigWriter) line(prefix string, label string, value string) {
	if writer.err != nil {
		return
	}
	if err := rejectServerConfigLineBreak(label, value); err != nil {
		writer.err = err
		return
	}
	writer.builder.WriteString(prefix)
	writer.builder.WriteString(value)
	writer.builder.WriteByte('\n')
}

func (writer *serverConfigWriter) content() (string, error) {
	if writer.err != nil {
		return "", writer.err
	}
	return writer.builder.String(), nil
}

func rejectServerConfigLineBreak(label string, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		if label == "" {
			label = "配置值"
		}
		return fmt.Errorf("%s不能包含换行符", label)
	}
	return nil
}

// escapeTerrariaSafeArgument protects a password from Terraria's decoding.
// Both "password=" in LoadDedConfig and the -password launch parameter pass
// the value through Main.ConvertFromSafeArgument (Uri.UnescapeDataString), so
// a literal "%41" would otherwise become "A". Escaping only '%' is sufficient
// for an exact round trip because no other percent sequences remain.
//
// This is not specific to tModLoader. The IL of Terraria.Main.LoadDedConfig
// does the same in the vanilla 1.4.4.9 TerrariaServer.exe and in the
// OTAPI.dll shipped with TShock 5.2.4 and 6.2.1 (the "password=" literal is
// followed by a call to Main.ConvertFromSafeArgument, whose body calls
// System.Uri.UnescapeDataString), so vanilla and TShock configs use it too.
func escapeTerrariaSafeArgument(value string) string {
	return strings.ReplaceAll(value, "%", "%25")
}

// unescapesAsTerrariaSafeArgument reports whether Terraria's
// Uri.UnescapeDataString changes value. It decodes every %XX sequence of an
// ASCII byte and every run of %XX sequences that forms valid UTF-8 ("%C3%A9"
// is "é"); a sequence that is not valid UTF-8 ("%FF", a lone "%C3") is kept
// as it is.
func unescapesAsTerrariaSafeArgument(value string) bool {
	var run []byte
	flush := func() bool {
		for len(run) > 0 {
			// Every byte of the run is >= 0x80, so a decoded rune is at least
			// two bytes long; an invalid byte decodes to (RuneError, 1).
			_, size := utf8.DecodeRune(run)
			if size > 1 {
				return true
			}
			run = run[1:]
		}
		return false
	}
	for index := 0; index < len(value); {
		if value[index] == '%' && index+2 < len(value) && isHexDigit(value[index+1]) && isHexDigit(value[index+2]) {
			decoded := unhex(value[index+1])<<4 | unhex(value[index+2])
			if decoded < utf8.RuneSelf {
				return true
			}
			run = append(run, decoded)
			index += 3
			continue
		}
		if flush() {
			return true
		}
		index++
	}
	return flush()
}

func isHexDigit(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

func unhex(c byte) byte {
	switch {
	case '0' <= c && c <= '9':
		return c - '0'
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// warnChangedPercentPassword logs when the start that is about to rewrite
// configPath changes which password a vanilla or TShock room enforces. v1.5.4
// and earlier wrote the password unescaped, so Terraria decoded its %XX
// sequences ("abc%41" was enforced as "abcA"); it is now enforced exactly as
// stored and shown in the panel. The warning is logged once per room: only
// while the config on disk is still the unescaped one an earlier version
// wrote for this password, and only if Terraria really decoded it. A room
// created or started since the upgrade has no such config. tModLoader configs
// were already escaped.
func warnChangedPercentPassword(room *models.Room, configPath string) {
	if !unescapesAsTerrariaSafeArgument(room.Password) {
		return
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		return
	}
	oldFormat := false
	for _, line := range strings.Split(string(content), "\n") {
		if strings.TrimRight(line, "\r") == "password="+room.Password {
			oldFormat = true
			break
		}
	}
	if !oldFormat {
		return
	}
	log.Printf("[WARN] 房间 #%d 的密码包含 %%XX 形式的字符（例如 %%41）。v1.5.4 及更早版本写入 Vanilla/TShock 配置时，泰拉瑞亚会把这类字符解码，"+
		"实际生效的密码与面板中显示的不同；现在按面板中显示的原样生效，之前用解码后的密码进入的玩家需要改用面板中显示的密码", room.ID)
}

// buildVanillaServerConfig renders the vanilla dedicated server's -config
// file. The dedicated server's config has no world-evil key and no launch
// option for it, so autocreated vanilla worlds always get a random evil.
func buildVanillaServerConfig(room *models.Room, worldPath string, roomDir string, worldExists bool) (string, error) {
	writer := &serverConfigWriter{}
	writer.set("maxplayers", "最大玩家数", strconv.Itoa(room.MaxPlayers))
	writer.set("world", "世界文件路径", worldPath)
	writer.set("worldpath", "世界目录", roomDir+"/")
	writer.set("port", "端口", strconv.Itoa(room.Port))
	// Escaping leaves CR/LF untouched, so set() still rejects them.
	writer.set("password", "房间密码", escapeTerrariaSafeArgument(room.Password))
	writer.set("worldname", "世界名称", strings.TrimSuffix(room.WorldFile, ".wld"))
	writer.set("autocreate", "世界大小", roomAutocreateValue(worldExists, room.WorldSize))
	writer.set("difficulty", "世界难度", roomDifficultyValue(room.Difficulty))
	writer.set("worldrollbackstokeep", "", "10")
	writer.set("language", "", "zh-Hans")
	writer.set("seed", "世界种子", strings.TrimSpace(room.Seed))
	return writer.content()
}

// buildTShockServerConfig renders the room's TShock -config file. Terraria's
// config parser has no world-evil key; TShock takes the evil only from its
// -worldevil launch option (see appendRoomWorldCreationArgs).
func buildTShockServerConfig(room *models.Room, worldPath string, roomDir string, roomTShockDir string, worldExists bool) (string, error) {
	writer := &serverConfigWriter{}
	writer.comment(fmt.Sprintf(" TShock Server Configuration - Room %d", room.ID))
	writer.set("config", "TShock 配置目录", roomTShockDir+"/")
	writer.set("world", "世界文件路径", worldPath)
	writer.set("worldpath", "世界目录", roomDir+"/")
	writer.set("port", "端口", strconv.Itoa(room.Port))
	writer.set("maxplayers", "最大玩家数", strconv.Itoa(room.MaxPlayers))
	// Escaping leaves CR/LF untouched, so set() still rejects them.
	writer.set("password", "房间密码", escapeTerrariaSafeArgument(room.Password))
	writer.set("worldname", "世界名称", strings.TrimSuffix(room.WorldFile, ".wld"))
	writer.set("autocreate", "世界大小", roomAutocreateValue(worldExists, room.WorldSize))
	writer.set("difficulty", "世界难度", roomDifficultyValue(room.Difficulty))
	writer.set("language", "", "zh-Hans")
	writer.set("upnp", "", "0")
	writer.set("priority", "", "1")
	writer.set("motd", "TShock 配置目录", roomTShockDir+"/motd.txt")
	writer.set("seed", "世界种子", strings.TrimSpace(room.Seed))
	return writer.content()
}

// buildTModLoaderServerConfig renders the config passed with "-config".
//
// tModLoader's dedicated server has no -difficulty or -worldevil launch
// parameter; world creation settings are honored only through the
// LoadDedConfig keys world, autocreate, worldname, difficulty and seed.
// LaunchInitializer.LoadServerParameters applies -config after -port,
// -maxplayers, -password, -worldname, -autocreate and -world, so the config
// is the single source for those values and the launcher must not repeat
// them on the command line. There is no world-evil key: tModLoader always
// picks the evil biome randomly when it autocreates a world.
//
// For an existing world only world= and autocreate=0 are relevant: the
// world header overrides the name and game mode on load, so creation-only
// keys are omitted to keep the file faithful to what takes effect.
func buildTModLoaderServerConfig(room *models.Room, worldPath string, worldExists bool) (string, error) {
	writer := &serverConfigWriter{}
	writer.comment(fmt.Sprintf(" tModLoader server config generated by TR Panel for room %d.", room.ID))
	writer.comment(" Regenerated on every start; manual edits are overwritten.")
	// world= must stay the first key. LoadDedConfig applies lines in order, and
	// on tModLoader 1.4.4 world= replaces Main.ActiveWorldFileData while
	// difficulty= writes the game mode into that object, so a difficulty line
	// placed before world= would be silently discarded.
	writer.set("world", "世界文件路径", worldPath)
	writer.set("port", "端口", strconv.Itoa(room.Port))
	writer.set("maxplayers", "最大玩家数", strconv.Itoa(room.MaxPlayers))
	if room.Password != "" {
		// Escaping leaves CR/LF untouched, so set() still rejects them.
		writer.set("password", "房间密码", escapeTerrariaSafeArgument(room.Password))
	}
	if worldExists {
		writer.set("autocreate", "世界大小", "0")
		return writer.content()
	}
	worldName := strings.TrimSuffix(filepath.Base(worldPath), ".wld")
	writer.set("autocreate", "世界大小", roomWorldSizeValue(room.WorldSize))
	writer.set("worldname", "世界名称", worldName)
	writer.set("difficulty", "世界难度", roomDifficultyValue(room.Difficulty))
	writer.set("seed", "世界种子", strings.TrimSpace(room.Seed))
	return writer.content()
}
