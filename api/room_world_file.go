package api

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"terraria-panel/config"
	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

func roomWorldExtension(serverType string) string {
	if strings.EqualFold(strings.TrimSpace(serverType), "tmodloader") {
		return ".twld"
	}
	return ".wld"
}

func normalizeRoomWorldFile(serverType string, worldFile string) string {
	worldExt := roomWorldExtension(serverType)
	name := strings.TrimSpace(worldFile)
	if name == "" {
		return worldExt
	}

	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimSpace(path.Base(name))
	if name == "" || name == "." || name == "/" {
		return worldExt
	}

	lowerName := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lowerName, ".twld"):
		name = name[:len(name)-len(".twld")]
	case strings.HasSuffix(lowerName, ".wld"):
		name = name[:len(name)-len(".wld")]
	}
	return name + worldExt
}

func detectSingleRoomWorldFile(roomDir string, serverType string) string {
	worldExt := roomWorldExtension(serverType)
	detected := make(map[string]string)
	for _, worldDir := range roomWorldDirectories(roomDir, serverType) {
		entries, err := os.ReadDir(worldDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), worldExt) {
				continue
			}
			key := strings.ToLower(entry.Name())
			if _, exists := detected[key]; !exists {
				detected[key] = entry.Name()
			}
		}
	}
	if len(detected) != 1 {
		return ""
	}
	for _, name := range detected {
		return name
	}
	return ""
}

// findWorldFileInDir returns the path of the world file worldFileName in dir.
// A file whose extension differs only in case also matches (Foo.WLD for
// Foo.wld): the existing-world list (listRoomWorldFiles) offers such a file,
// a room's world name always ends in a lower-case extension
// (normalizeRoomWorldFile), and worlds imported before v1.5.5 kept the
// uploaded extension. Without this a case-sensitive file system would not find
// the world the user picked.
func findWorldFileInDir(dir string, worldFileName string) (string, bool) {
	exact := filepath.Join(dir, worldFileName)
	if _, err := os.Stat(exact); err == nil {
		return exact, true
	}
	ext := filepath.Ext(worldFileName)
	if ext == "" {
		return "", false
	}
	stem := strings.TrimSuffix(worldFileName, ext)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		name := entry.Name()
		entryExt := filepath.Ext(name)
		if entry.IsDir() || !strings.EqualFold(entryExt, ext) || strings.TrimSuffix(name, entryExt) != stem {
			continue
		}
		return filepath.Join(dir, name), true
	}
	return "", false
}

// worldFileNameTaken reports whether dir already holds worldFileName: an
// entry with exactly that name (Lstat, so a dangling symlink counts too) or a
// world file whose name differs only in the extension's case, which rooms
// treat as the same world (findWorldFileInDir).
func worldFileNameTaken(dir string, worldFileName string) (bool, error) {
	if _, err := os.Lstat(filepath.Join(dir, worldFileName)); err == nil {
		return true, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	_, found := findWorldFileInDir(dir, worldFileName)
	return found, nil
}

// resolveWorldFilePath returns path, or the path of the file next to it whose
// name differs only in the extension's case (see findWorldFileInDir).
func resolveWorldFilePath(path string) string {
	if found, ok := findWorldFileInDir(filepath.Dir(path), filepath.Base(path)); ok {
		return found
	}
	return path
}

// trimWorldExtension removes worldExt from a world file name, ignoring case.
func trimWorldExtension(worldFileName string, worldExt string) string {
	if len(worldFileName) >= len(worldExt) && strings.EqualFold(worldFileName[len(worldFileName)-len(worldExt):], worldExt) {
		return worldFileName[:len(worldFileName)-len(worldExt)]
	}
	return worldFileName
}

func roomWorldDirectories(roomDir string, serverType string) []string {
	if strings.EqualFold(strings.TrimSpace(serverType), "tmodloader") {
		return []string{filepath.Join(roomDir, "Worlds"), roomDir}
	}
	return []string{roomDir}
}

func normalizeRoomWorldFileForDir(serverType string, worldFile string, roomDir string) string {
	if strings.TrimSpace(worldFile) == "" {
		if detected := detectSingleRoomWorldFile(roomDir, serverType); detected != "" {
			return normalizeRoomWorldFile(serverType, detected)
		}
	}
	return normalizeRoomWorldFile(serverType, worldFile)
}

// Values of models.Room.WorldSource. An empty source marks a room created
// before the field existed and keeps the legacy world lookup.
const (
	roomWorldSourceNew      = "new"
	roomWorldSourceExisting = "existing"
)

func normalizeRoomWorldSource(raw string) (string, bool) {
	switch source := strings.ToLower(strings.TrimSpace(raw)); source {
	case "", roomWorldSourceNew, roomWorldSourceExisting:
		return source, true
	default:
		return "", false
	}
}

// roomWorldNotFoundCode is returned when a room created to use an existing
// world is started but that world is no longer anywhere. Such a room must not
// generate a random world under the chosen name: the user picked a specific
// world, and a generated one would later hide a shared world of that name
// (room worlds are listed and copied before shared ones).
const roomWorldNotFoundCode = "WORLD_NOT_FOUND"

func roomWorldDisplayName(room *models.Room) string {
	return strings.TrimSuffix(room.WorldFile, roomWorldExtension(room.ServerType))
}

func respondRoomWorldNotFound(c *gin.Context, room *models.Room) {
	message := fmt.Sprintf("找不到房间「%s」选择的已有世界「%s」：房间目录、其他房间和共享世界中都没有这个世界文件，它可能已被删除或移走。"+
		"房间不会改为生成一个新世界。请重新导入这个世界文件后再启动，或删除此房间后重新创建并选择其他世界",
		room.Name, roomWorldDisplayName(room))
	log.Printf("[ERROR] 房间 #%d: %s", room.ID, message)
	c.JSON(http.StatusConflict, gin.H{
		"success":   false,
		"code":      roomWorldNotFoundCode,
		"message":   message,
		"worldFile": room.WorldFile,
	})
}

// respondRoomWorldGenerating refuses to start a room whose world is a shared
// world that is still being generated. Starting now would make the server
// create a different world under the same name.
func respondRoomWorldGenerating(c *gin.Context, room *models.Room) {
	message := fmt.Sprintf("房间「%s」使用的世界「%s」仍在生成中，请等待生成完成后再启动房间",
		room.Name, roomWorldDisplayName(room))
	log.Printf("[WARN] 房间 #%d: %s", room.ID, message)
	c.JSON(http.StatusConflict, gin.H{
		"success":   false,
		"code":      worldGenerationInProgressCode,
		"message":   message,
		"worldFile": room.WorldFile,
	})
}

// listRoomWorldFiles returns the worlds offered as "existing worlds" for a
// server type: worlds in room directories first, then shared worlds. A name
// found in several places is listed once, from the first location, which is
// also the copy source StartRoom picks for an existing-world room.
func listRoomWorldFiles(serverType string) []WorldInfo {
	worldExt := roomWorldExtension(serverType)
	var worlds []WorldInfo
	seen := make(map[string]bool)
	add := func(dir string, source string) {
		files, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, file := range files {
			if file.IsDir() || !strings.EqualFold(filepath.Ext(file.Name()), worldExt) {
				continue
			}
			// Foo.WLD and Foo.wld are the same room world name: the copy at
			// start ignores the extension's case (findWorldFileInDir).
			key := trimWorldExtension(file.Name(), worldExt) + worldExt
			if seen[key] {
				continue
			}
			seen[key] = true
			worlds = append(worlds, WorldInfo{Name: file.Name(), Source: source, Path: filepath.Join(dir, file.Name())})
		}
	}
	roomsDir := filepath.Join(config.DataDir, "rooms")
	if roomDirs, err := os.ReadDir(roomsDir); err == nil {
		for _, roomDir := range roomDirs {
			if !roomDir.IsDir() {
				continue
			}
			for _, worldDir := range roomWorldDirectories(filepath.Join(roomsDir, roomDir.Name()), serverType) {
				add(worldDir, "房间: "+roomDir.Name())
			}
		}
	}
	add(config.SharedWorldsDir, "共享世界")
	return worlds
}

// findRoomWorldNameConflict reports where a world named like a new room's
// world already exists (as an existing-world choice), is being generated as a
// shared world, or is already claimed by another room that has not generated
// it yet. A new world must not share
// that name: the room would otherwise be confused with, or in older releases
// silently replaced by, the other world.
func findRoomWorldNameConflict(serverType string, worldFile string, rooms []models.Room) (string, bool) {
	worldExt := roomWorldExtension(serverType)
	if strings.EqualFold(worldFile, worldExt) {
		return "", false
	}
	for _, world := range listRoomWorldFiles(serverType) {
		if strings.EqualFold(world.Name, worldFile) {
			return world.Source, true
		}
	}
	// A shared world that is still being generated is not listed yet, but it
	// is published under this name when it is ready.
	if worldExt == ".wld" && worldGenerations.generating(worldFile) {
		return "正在生成的共享世界", true
	}
	for _, other := range rooms {
		if roomWorldExtension(other.ServerType) != worldExt {
			continue
		}
		if strings.EqualFold(normalizeRoomWorldFile(other.ServerType, other.WorldFile), worldFile) {
			return fmt.Sprintf("房间「%s」已使用该世界名", other.Name), true
		}
	}
	return "", false
}
