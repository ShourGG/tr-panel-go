package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"terraria-panel/models"

	"github.com/gin-gonic/gin"
)

// invalidRoomParameterCode is returned with HTTP 400 when a room create or
// update request carries a value the panel does not accept. The response also
// names the request field ("field") and explains the accepted values
// ("message").
const invalidRoomParameterCode = "INVALID_ROOM_PARAMETER"

// Accepted room port and player limits. The room form offers the same ranges;
// Terraria's maxplayers setting cannot exceed 255.
const (
	roomPortMin       = 1024
	roomPortMax       = 65535
	roomMaxPlayersMin = 1
	roomMaxPlayersMax = 255
)

// The accepted world-creation values are the ones the start mapping
// understands (roomWorldSizeValue, roomDifficultyValue, roomEvilValue),
// compared the same way: trimmed and case-insensitive. Besides the names the
// room form sends, the numeric and legacy aliases that mapping still honours
// are accepted. An empty value keeps the default.
var (
	roomWorldSizeValues  = []string{"small", "medium", "large", "1", "2", "3"}
	roomDifficultyValues = []string{"journey", "normal", "expert", "master", "0", "1", "2", "3"}
	roomEvilTypeValues   = []string{"random", "corruption", "corrupt", "crimson", "1", "2"}
)

type roomParameterError struct {
	Field   string
	Message string
}

func (err *roomParameterError) Error() string {
	return err.Message
}

func respondInvalidRoomParameter(c *gin.Context, err *roomParameterError) {
	c.JSON(http.StatusBadRequest, gin.H{
		"success": false,
		"code":    invalidRoomParameterCode,
		"field":   err.Field,
		"message": err.Message,
	})
}

// validateRoomParameters checks the fields of room for which check(field)
// is true. Create checks every field. Update checks only the fields the
// request changes, so a room stored by an earlier version with a value that
// is no longer accepted can still be renamed or otherwise edited.
//
// Text that reaches a generated "key=value" server config (password, world
// name, seed) must not contain CR or LF: Terraria reads that file line by
// line, so a line break would append arbitrary settings. Other control
// characters are rejected too, here and for the room name, which is written
// to the panel logs. serverConfigWriter repeats the line-break check when a
// room starts, for rooms stored before this validation existed.
func validateRoomParameters(room *models.Room, check func(field string) bool) *roomParameterError {
	if check("name") {
		if strings.TrimSpace(room.Name) == "" {
			return &roomParameterError{Field: "name", Message: "房间名称不能为空"}
		}
		if err := rejectRoomControlCharacters("name", "房间名称", room.Name); err != nil {
			return err
		}
	}
	if check("port") && (room.Port < roomPortMin || room.Port > roomPortMax) {
		return &roomParameterError{Field: "port",
			Message: fmt.Sprintf("端口必须是 %d–%d 之间的整数", roomPortMin, roomPortMax)}
	}
	if check("maxPlayers") && (room.MaxPlayers < roomMaxPlayersMin || room.MaxPlayers > roomMaxPlayersMax) {
		return &roomParameterError{Field: "maxPlayers",
			Message: fmt.Sprintf("最大玩家数必须是 %d–%d 之间的整数", roomMaxPlayersMin, roomMaxPlayersMax)}
	}
	for _, text := range []struct{ field, label, value string }{
		{"password", "房间密码", room.Password},
		{"worldFile", "世界名称", room.WorldFile},
		{"seed", "世界种子", room.Seed},
	} {
		if !check(text.field) {
			continue
		}
		if err := rejectRoomControlCharacters(text.field, text.label, text.value); err != nil {
			return err
		}
	}
	for _, choice := range []struct {
		field, value, message string
		allowed               []string
	}{
		{"worldSize", room.WorldSize, "世界大小无效，只能是 small（小）、medium（中）或 large（大）", roomWorldSizeValues},
		{"difficulty", room.Difficulty, "难度无效，只能是 journey（旅程）、normal（普通）、expert（专家）或 master（大师）", roomDifficultyValues},
		{"evilType", room.EvilType, "邪恶类型无效，只能是 random（随机）、corruption（腐化）或 crimson（猩红）", roomEvilTypeValues},
	} {
		if check(choice.field) && !isAllowedRoomChoice(choice.value, choice.allowed) {
			return &roomParameterError{Field: choice.field, Message: choice.message}
		}
	}
	if check("modProfile") && room.ModProfile != "" {
		// applyModConfigToRoom looks the profile up by its numeric ID.
		if id, err := strconv.Atoi(room.ModProfile); err != nil || id <= 0 || strconv.Itoa(id) != room.ModProfile {
			return &roomParameterError{Field: "modProfile", Message: "模组配置方案无效，请重新选择"}
		}
	}
	return nil
}

func rejectRoomControlCharacters(field string, label string, value string) *roomParameterError {
	if strings.ContainsFunc(value, unicode.IsControl) {
		return &roomParameterError{Field: field, Message: label + "不能包含换行符或其他控制字符"}
	}
	return nil
}

func isAllowedRoomChoice(value string, allowed []string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return true
	}
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

// roomParameterChanged reports whether an update changes the field of the
// stored room (see validateRoomParameters).
func roomParameterChanged(before *models.Room, after *models.Room, field string) bool {
	switch field {
	case "name":
		return before.Name != after.Name
	case "port":
		return before.Port != after.Port
	case "maxPlayers":
		return before.MaxPlayers != after.MaxPlayers
	case "password":
		return before.Password != after.Password
	case "worldFile":
		return before.WorldFile != after.WorldFile
	case "seed":
		return before.Seed != after.Seed
	case "worldSize":
		return before.WorldSize != after.WorldSize
	case "difficulty":
		return before.Difficulty != after.Difficulty
	case "evilType":
		return before.EvilType != after.EvilType
	case "modProfile":
		return before.ModProfile != after.ModProfile
	default:
		return true
	}
}
