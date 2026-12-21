package api

import (
	"net/http"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
)

// invalidWorldFileNameCode is returned with HTTP 400 when a world file name
// that would become a room's world name, by an import into the shared worlds
// or by a backup restore, contains a control character. Room create and
// update refuse such a name too (INVALID_ROOM_PARAMETER, field worldFile): it
// is written to the generated "key=value" server config, where a line break
// would add arbitrary settings.
const invalidWorldFileNameCode = "INVALID_WORLD_FILE_NAME"

const worldFileNameControlCharacterMessage = "世界文件名不能包含换行符或其他控制字符"

const worldFileNameInvalidMessage = "世界文件名不合法：扩展名前需要有名称，且不能包含 / 或 \\"

func worldFileNameHasControlCharacters(name string) bool {
	return strings.ContainsFunc(name, unicode.IsControl)
}

func respondInvalidWorldFileName(c *gin.Context, message string, extra gin.H) {
	body := gin.H{
		"success": false,
		"code":    invalidWorldFileNameCode,
		"error":   message,
	}
	for key, value := range extra {
		body[key] = value
	}
	c.JSON(http.StatusBadRequest, body)
}

// lowerWorldFileExtension returns name with its .wld or .twld extension in
// lower case, the form a room's world name always has
// (normalizeRoomWorldFile). Other names are returned unchanged.
func lowerWorldFileExtension(name string) string {
	ext := filepath.Ext(name)
	if strings.EqualFold(ext, ".wld") || strings.EqualFold(ext, ".twld") {
		return strings.TrimSuffix(name, ext) + strings.ToLower(ext)
	}
	return name
}
