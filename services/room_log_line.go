package services

import (
	"regexp"
	"strings"

	"terraria-panel/utils"
)

// roomLogLineRegexp is the panel's capture prefix at byte 0 of a room log
// line: "[STDOUT] " / "[STDERR] " (Whole), "[STDOUT+] " / "[STDERR+] " (Part)
// and "[STDOUT?] " / "[STDERR?] " (Uncertain). The capture layer splits at
// every newline the server prints, so server text never starts a log line
// and nothing a player types can stand in for this prefix.
var roomLogLineRegexp = regexp.MustCompile(`^\[(STDOUT|STDERR)([+?]?)\] `)

// parseRoomLogLine splits one room log line into the stream, the framing
// class the capture layer recorded and the server's text. Exactly one panel
// prefix is removed, at byte 0; a line without it is not server output and is
// ignored. Nothing else is removed from the text: no ANSI sequence, no ": "
// prompt (the capture layer drops a prompt only when it arrives as its own
// write), no logger tag and no clock. A player's name or chat that looks like
// any of them stays part of the text.
func parseRoomLogLine(raw string) (stream string, class utils.OutputLineClass, content string, ok bool) {
	line := strings.TrimRight(raw, "\r\n")
	match := roomLogLineRegexp.FindStringSubmatchIndex(line)
	if match == nil {
		return "", utils.OutputLineWhole, "", false
	}
	stream = line[match[2]:match[3]]
	switch line[match[4]:match[5]] {
	case "+":
		class = utils.OutputLinePart
	case "?":
		class = utils.OutputLineUncertain
	default:
		class = utils.OutputLineWhole
	}
	return stream, class, strings.TrimSpace(line[match[1]:]), true
}

// roomLogMode is how the monitor uses the framing classes of one room
// generation's log.
type roomLogMode uint8

const (
	// roomLogFramed applies the class rules: Whole lines are events, Part
	// lines never are, and Uncertain joins and leaves are parked until later
	// Whole lines confirm them.
	roomLogFramed roomLogMode = iota
	// roomLogLegacy handles every prefixed line as Whole, as the panel did
	// before the capture layer recorded classes. It is used when the classes
	// cannot be relied on: byte-stream capture (non-Linux builds, or packet
	// pipes unavailable) or packet capture that lost its trust (a read held
	// more than one packet, the banner self-test failed, or QA has not cleared
	// the server type). A trust that drops while the process runs switches
	// only the lines written after the drop (roomLogModeState.legacyFrom).
	roomLogLegacy
)

func (mode roomLogMode) String() string {
	if mode == roomLogLegacy {
		return "legacy"
	}
	return "framed"
}

// roomLogModeForTrust maps the capture trust of a room process to the mode
// its log is read in.
func roomLogModeForTrust(trust utils.CaptureTrust) roomLogMode {
	switch trust {
	case utils.CaptureTrustVerified, utils.CaptureTrustUnverified:
		return roomLogFramed
	default:
		return roomLogLegacy
	}
}
