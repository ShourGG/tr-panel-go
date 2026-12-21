package services

import (
	"bufio"
	"errors"
	"io"
	"os"
	"time"

	"terraria-panel/config"
	"terraria-panel/utils"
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
// their own. lineArrival, when not nil, reports when the line that ends at a
// given byte offset of the log reached the panel (the arrival journal of the
// process that wrote the log, see utils.ProcessExit.LogLineArrival); a leave
// it does not know, and every leave without it, gets the log's last
// modification, which no line was written after.
//
// Only Whole lines ("[STDOUT] ", "[STDERR] ") are read, through the same
// parser as the monitor. A real leave on a Part or Uncertain line is skipped;
// the session then closes with the room's exit evidence, later than the real
// leave but never earlier.
func PlayerLeavesInRoomLogTail(roomID int, serverType string, lineArrival func(endOffset int64) (time.Time, bool)) (map[string]time.Time, error) {
	var announcements tshockJoinAnnouncements
	if logMonitorServerIsTShock(serverType) {
		announcements = readRoomTShockJoinAnnouncements(roomID)
	}
	return playerLeavesInLogTail(config.RoomLogFile(roomID), serverType, announcements, RoomLogTailMaxBytes, lineArrival)
}

// playerLeavesInLogTail names players the way the log monitor does for a room
// whose TShock adds announcements to its join lines.
func playerLeavesInLogTail(logPath, serverType string, announcements tshockJoinAnnouncements, maxBytes int64, lineArrival func(int64) (time.Time, bool)) (map[string]time.Time, error) {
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
	// offset is the absolute log offset just past the bytes read so far; the
	// arrival journal is keyed by the offset just past each line.
	offset := start
	if start > 0 {
		// The window may start inside a line; skip to the next whole one.
		skipped, err := reader.ReadString('\n')
		offset += int64(len(skipped))
		if err != nil {
			return nil, nil
		}
	}

	type lastLine struct {
		kind logMonitorEventKind
		end  int64
	}
	lastEvent := make(map[string]lastLine)
	for {
		rawLine, readErr := reader.ReadString('\n')
		offset += int64(len(rawLine))
		if _, class, content, ok := parseRoomLogLine(rawLine); ok && class == utils.OutputLineWhole {
			event := parseLogMonitorEvent(content, serverType)
			switch {
			case event.addressLine:
				// It repeats the join line just before it, or it is a silent
				// join the monitor only accepts with live evidence; on its
				// own it may be chat (see applyTShockAddressLine).
			case event.kind == logMonitorEventJoin:
				lastEvent[event.joinName(announcements)] = lastLine{kind: event.kind, end: offset}
			case event.kind == logMonitorEventLeave:
				lastEvent[event.playerName] = lastLine{kind: event.kind, end: offset}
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
	for playerName, last := range lastEvent {
		if last.kind != logMonitorEventLeave {
			continue
		}
		if leaves == nil {
			leaves = make(map[string]time.Time)
		}
		leftAt := info.ModTime()
		if lineArrival != nil {
			if arrivedAt, known := lineArrival(last.end); known {
				leftAt = arrivedAt
			}
		}
		leaves[playerName] = leftAt
	}
	return leaves, nil
}
