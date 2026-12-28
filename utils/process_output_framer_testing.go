package utils

import "time"

// FramedRoomLogLine is one line the packet framer writes to a room log: the
// panel prefix with its class marker and the server text, without the
// newline, and the time the packet that ended it was read.
type FramedRoomLogLine struct {
	Text string
	At   time.Time
}

// FrameRoomOutputForTest runs the packet framer of one stream ("STDOUT" or
// "STDERR") of a room process of serverType over writes, each read as one
// packet at the matching time, then ends the stream. It returns the room log
// lines packet capture writes for them. fullUnits overrides Tu when > 0.
//
// The panel never calls it. Tests of other packages use it to feed the log
// monitor exactly what packet capture produces for simulated console writers.
func FrameRoomOutputForTest(serverType, stream string, fullUnits int, writes [][]byte, times []time.Time) []FramedRoomLogLine {
	policy := outputFramerPolicyFor(serverType, stream)
	if fullUnits > 0 {
		policy.fullUnits = fullUnits
	}
	var lines []FramedRoomLogLine
	framer := newOutputFramer(policy, func(line framedOutputLine) {
		lines = append(lines, FramedRoomLogLine{
			Text: roomLogLinePrefix(stream, line.class) + string(line.content),
			At:   line.at,
		})
	})
	var last time.Time
	for index, write := range writes {
		at := time.Now()
		if index < len(times) {
			at = times[index]
		}
		framer.packet(write, at)
		last = at
	}
	framer.eof(last)
	return lines
}
