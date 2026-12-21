package utils

import "strings"

// roomLogDisplayPrefixes maps the class markers of captured room log lines
// to the plain stream prefix. The room log keeps the markers (the log
// monitor, the crash tail and QA read them); the web UI shows every captured
// line the way it did before they existed.
var roomLogDisplayPrefixes = [...]struct{ marked, plain string }{
	{"[STDOUT+] ", "[STDOUT] "},
	{"[STDOUT?] ", "[STDOUT] "},
	{"[STDERR+] ", "[STDERR] "},
	{"[STDERR?] ", "[STDERR] "},
}

// DisplayRoomLogLine renders one room log line for the web UI: a "[STDOUT+] ",
// "[STDOUT?] ", "[STDERR+] " or "[STDERR?] " prefix at byte 0 is shown as
// "[STDOUT] " / "[STDERR] ". Nothing else changes, and server text after the
// prefix is never touched.
func DisplayRoomLogLine(line string) string {
	if !strings.HasPrefix(line, "[STD") {
		return line
	}
	for _, prefix := range roomLogDisplayPrefixes {
		if strings.HasPrefix(line, prefix.marked) {
			return prefix.plain + line[len(prefix.marked):]
		}
	}
	return line
}

// DisplayRoomLogText applies DisplayRoomLogLine to every line of a room log
// excerpt, keeping its line endings.
func DisplayRoomLogText(text string) string {
	if !strings.Contains(text, "[STD") {
		return text
	}
	var builder strings.Builder
	builder.Grow(len(text))
	for len(text) > 0 {
		end := strings.IndexByte(text, '\n')
		if end < 0 {
			builder.WriteString(DisplayRoomLogLine(text))
			break
		}
		builder.WriteString(DisplayRoomLogLine(text[:end]))
		builder.WriteByte('\n')
		text = text[end+1:]
	}
	return builder.String()
}
