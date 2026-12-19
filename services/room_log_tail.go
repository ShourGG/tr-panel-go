package services

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"terraria-panel/config"
)

// RoomLogTailMaxBytes bounds how much of a room log is read again when the
// sessions of a stopped or crashed room are closed. A room log is truncated
// at every start, and the lines the log monitor had not read yet when the
// room died are at most a few polls old, so the tail is enough to find them.
const RoomLogTailMaxBytes int64 = 256 << 10

// PlayerLeavesInRoomLogTail reads at most RoomLogTailMaxBytes from the end of
// the room's log and returns the players whose last join or leave line there
// is a leave, mapped to the latest time that leave can have happened.
//
// The log monitor polls the log every few seconds and stops once the room's
// process is gone, so leave lines printed just before a crash, a stop or a
// panel restart may never have been applied. The lines carry no time of
// their own; every one of them was written no later than the log's last
// modification, which is therefore returned for each leave.
func PlayerLeavesInRoomLogTail(roomID int, serverType string) (map[string]time.Time, error) {
	var announcements tshockJoinAnnouncements
	if logMonitorServerIsTShock(serverType) {
		announcements = readRoomTShockJoinAnnouncements(roomID)
	}
	return playerLeavesInLogTail(config.RoomLogFile(roomID), serverType, announcements, RoomLogTailMaxBytes)
}

// playerLeavesInLogTail names players the way the log monitor does for a room
// whose TShock adds announcements to its join lines.
func playerLeavesInLogTail(logPath, serverType string, announcements tshockJoinAnnouncements, maxBytes int64) (map[string]time.Time, error) {
	file, err := os.Open(logPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || maxBytes <= 0 {
		return nil, nil
	}
	start := info.Size() - maxBytes
	if start > 0 {
		// Also read the byte before the window: when it is a newline the
		// window starts with a whole line, which the skip below then keeps.
		start--
	} else {
		start = 0
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(io.LimitReader(file, info.Size()-start))
	if start > 0 {
		// The window may start inside a line; skip to the next whole one.
		if _, err := reader.ReadString('\n'); err != nil {
			return nil, nil
		}
	}

	lastEvent := make(map[string]logMonitorEventKind)
	for {
		rawLine, readErr := reader.ReadString('\n')
		if rawLine != "" {
			event := parseLogMonitorEvent(strings.TrimRight(rawLine, "\r\n"), serverType)
			switch {
			case event.addressLine:
				// It repeats the join line just before it, or it is a silent
				// join the monitor only accepts with live evidence; on its
				// own it may be chat (see applyTShockAddressLine).
			case event.kind == logMonitorEventJoin:
				lastEvent[event.joinName(announcements)] = event.kind
			case event.kind == logMonitorEventLeave:
				lastEvent[event.playerName] = event.kind
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}

	var leaves map[string]time.Time
	for playerName, kind := range lastEvent {
		if kind != logMonitorEventLeave {
			continue
		}
		if leaves == nil {
			leaves = make(map[string]time.Time)
		}
		leaves[playerName] = info.ModTime()
	}
	return leaves, nil
}
