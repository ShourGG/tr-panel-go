package utils

import (
	"bytes"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// OutputLineClass is what the capture layer knows about the boundaries of a
// captured output line. It is written into the room log prefix (see
// roomLogLinePrefix), because the arrival journal is bounded and the crash
// tail is read after the process is gone.
//
// Every room server prints its console through a synchronized, auto-flushing
// writer: one Console.Write/WriteLine call ends with one write(2), and a call
// is only flushed early when the writer's buffer (256 UTF-16 units on .NET,
// believed 1024 on Mono) is full. A packet-mode pipe keeps those write
// boundaries, so the framer can tell where a newline sits inside a call.
type OutputLineClass uint8

const (
	// OutputLineWhole is a line that starts and ends at a call boundary.
	// "[STDOUT] " / "[STDERR] ".
	OutputLineWhole OutputLineClass = iota
	// OutputLinePart is a line next to a newline inside one write: one call
	// printed several lines (multi-line chat, a name holding "\n", a stack
	// trace), or a piece of an over-long line. Never an event.
	// "[STDOUT+] " / "[STDERR+] ".
	OutputLinePart
	// OutputLineUncertain is a line that starts right after a newline that
	// ended a full write, which may have been an early flush in the middle of
	// a call, and ends at the end of a call. "[STDOUT?] " / "[STDERR?] ".
	OutputLineUncertain
)

func (class OutputLineClass) String() string {
	switch class {
	case OutputLinePart:
		return "part"
	case OutputLineUncertain:
		return "uncertain"
	default:
		return "whole"
	}
}

// marker is the character the class adds after the stream name in the log
// prefix.
func (class OutputLineClass) marker() string {
	switch class {
	case OutputLinePart:
		return "+"
	case OutputLineUncertain:
		return "?"
	default:
		return ""
	}
}

// roomLogLinePrefix is the panel prefix at byte 0 of every captured line:
// "[STDOUT] ", "[STDOUT+] ", "[STDOUT?] " and the same for STDERR. Server
// text can never occupy byte 0, because the framer splits at every newline.
func roomLogLinePrefix(stream string, class OutputLineClass) string {
	return "[" + stream + class.marker() + "] "
}

// newlineKind is what the framer knows about one newline.
type newlineKind uint8

const (
	// nlTerminal ends a write that was not full: the call ended there.
	nlTerminal newlineKind = iota
	// nlEmbedded has more bytes of the same write after it: one call
	// printed both sides.
	nlEmbedded
	// nlUncertain ends a full write, which may have been a mid-call flush.
	nlUncertain
)

// classifyOutputLine classifies a line by the newlines in front of and
// behind it:
//   - a newline inside a write on either side: one call printed several
//     lines, so the line is Part;
//   - a line that ends at a newline that ended a full write is Part as well.
//     Every real event line is one short write of its own (assumption A6), so
//     its own newline always ends a short write. Only the head or a middle
//     piece of a longer call, or one write of a long line, ends a full write;
//   - a line that starts after a full write and ends a short one is
//     Uncertain: either a real line printed right after a long one, or the
//     last line of a call whose earlier writes were full. One call therefore
//     yields at most one Uncertain line;
//   - otherwise the line is a call of its own, Whole.
func classifyOutputLine(start, end newlineKind) OutputLineClass {
	switch {
	case start == nlEmbedded || end == nlEmbedded || end == nlUncertain:
		return OutputLinePart
	case start == nlUncertain:
		return OutputLineUncertain
	default:
		return OutputLineWhole
	}
}

const (
	// outputPacketMax is PIPE_BUF. A write of at most this many bytes is one
	// packet of a packet-mode pipe; a longer one is split into packets of
	// exactly this size, and no read ever returns more than one packet.
	outputPacketMax = 4096
	// outputReadBufferSize is larger than any packet, so a packet-mode read
	// never discards the excess of a packet.
	outputReadBufferSize = 64 << 10
	// defaultOutputFullUnits (Tu) is the smallest write, in UTF-16 units,
	// that may be an early flush of a longer call: the smallest console
	// buffer in use (.NET, 256 units) minus 2. Raise it for vanilla (Mono,
	// believed 1024 units) only after QA confirms that buffer size.
	defaultOutputFullUnits = 254
	// maxCapturedLineBytes caps a captured line. A longer line is written as
	// Part pieces and capture continues. With the prefix and the newline a
	// log line stays below 64 KiB, the token limit of bufio.Scanner readers.
	maxCapturedLineBytes = 64<<10 - 64
)

// outputListeningBannerRegexp is the server's "Listening on port" line
// (Terraria 1.4.4.9 zh-Hans "侦听端口<port>", 1.4.5+ "正在侦听端口<port>",
// English "Listening on port <port>"). It is one Console.WriteLine printed
// before any socket exists, so no player can influence it; the stdout
// self-test checks how it was captured.
var outputListeningBannerRegexp = regexp.MustCompile(`^(?:(?:正在)?侦听端口|Listening on port )\d+$`)

func isOutputListeningBanner(content []byte) bool {
	return outputListeningBannerRegexp.Match(content)
}

// outputSocketEndpointRegexp finds a socket endpoint ("203.0.113.5:7777",
// "[2001:db8::1]:7777"). Every server prints one when it accepts a socket
// ("{endpoint} is connecting...", "{endpoint}正在连接……"), in whatever
// language it runs, and no player text can reach the console before that.
var outputSocketEndpointRegexp = regexp.MustCompile(`(?:\d{1,3}(?:\.\d{1,3}){3}|\[[0-9A-Fa-f:.]+\]):\d{1,5}`)

// endsOutputSelfTestWindow reports whether a line may be the first one after
// which player text can reach the console: a line holding a socket endpoint,
// or the connection sentence of the languages the panel knows.
func endsOutputSelfTestWindow(content []byte) bool {
	return outputSocketEndpointRegexp.Match(content) ||
		bytes.Contains(content, []byte("正在连接")) || bytes.Contains(content, []byte("is connecting"))
}

type outputFramerPolicy struct {
	// fullUnits is Tu: a write of at least this many UTF-16 units may have
	// been flushed in the middle of a call.
	fullUnits int
	// dropPrompt drops the console prompt ": " when it arrives as its own
	// 2-byte write at a line start.
	dropPrompt bool
	// selfTest recognizes the banner the stdout self-test checks; nil for
	// stderr. The test only runs while no player text can have reached the
	// console (see endsOutputSelfTestWindow).
	selfTest func(content []byte) bool
}

// outputSelfTest is the result of the stdout banner self-test.
type outputSelfTest uint8

const (
	outputSelfTestPending outputSelfTest = iota
	outputSelfTestPassed
	outputSelfTestFailed
)

// framedOutputLine is one line the framer emits. content does not include
// the newline (or a "\r" in front of it) and is only valid during the call.
type framedOutputLine struct {
	class   OutputLineClass
	content []byte
	// packets is the number of packets (reads) that carried the line,
	// including its newline.
	packets int
	at      time.Time
}

// outputFramer turns the packets of one output stream into classified lines.
// It is not safe for concurrent use; each stream reader owns one.
type outputFramer struct {
	policy outputFramerPolicy
	emit   func(framedOutputLine)
	// observe is told when degraded or selfTest changes.
	observe func(*outputFramer)

	// started is set by the first byte that is not a byte order mark.
	started bool
	// degraded is set when a read returned more than one packet can hold:
	// packet framing is not in effect and every line becomes Uncertain.
	degraded bool
	selfTest outputSelfTest
	// selfTestClosed is set by the first line after which player text can
	// reach the console. A banner after it is ignored: a player who chats
	// "x\n正在侦听端口1" must not be able to fail the self-test and so turn
	// the room's framing off. A test that has not run by then stays pending
	// (CaptureTrustUnverified).
	selfTestClosed bool

	// unframedReads is set when the pipe is known not to keep write
	// boundaries from the start (its write end lacks O_DIRECT): the classes
	// are still written, but the room is read in legacy mode.
	unframedReads bool

	line        []byte
	linePackets int
	// lineStart is the newline in front of line.
	lineStart newlineKind
}

// framingUnreliable reports whether this stream's packet boundaries can no
// longer be relied on; the room's log is then read in legacy mode.
func (framer *outputFramer) framingUnreliable() bool {
	return framer.degraded || framer.unframedReads || framer.selfTest == outputSelfTestFailed
}

func newOutputFramer(policy outputFramerPolicy, emit func(framedOutputLine)) *outputFramer {
	if policy.fullUnits <= 0 {
		policy.fullUnits = defaultOutputFullUnits
	}
	return &outputFramer{policy: policy, emit: emit, lineStart: nlTerminal}
}

// trust is the framing trust this stream alone supports.
func (framer *outputFramer) trust() CaptureTrust {
	switch {
	case framer.degraded || framer.selfTest == outputSelfTestFailed:
		return CaptureTrustUntrusted
	case framer.selfTest == outputSelfTestPassed:
		return CaptureTrustVerified
	default:
		return CaptureTrustUnverified
	}
}

var utf8ByteOrderMark = []byte{0xEF, 0xBB, 0xBF}

func trimLeadingByteOrderMarks(p []byte) []byte {
	for bytes.HasPrefix(p, utf8ByteOrderMark) {
		p = p[len(utf8ByteOrderMark):]
	}
	return p
}

// utf16Units is the length of p in UTF-16 code units, the unit the console
// writers buffer. Invalid bytes count one each.
func utf16Units(p []byte) int {
	units := 0
	for len(p) > 0 {
		r, size := utf8.DecodeRune(p)
		if r >= 0x10000 && size == 4 {
			units += 2
		} else {
			units++
		}
		p = p[size:]
	}
	return units
}

// packet processes the bytes of one read. In packet mode that is exactly one
// write of the child.
func (framer *outputFramer) packet(p []byte, at time.Time) {
	if len(p) == 0 {
		return
	}
	// 1. Tripwire: no packet-mode read returns more than one packet.
	if len(p) > outputPacketMax && !framer.degraded {
		framer.degraded = true
		framer.notify()
	}
	// 2. Preamble: the runtimes write byte order marks as their own writes
	// before the first line. A write of only BOMs at a line start later in
	// the stream is dropped as well; no player-controlled call is BOM-only.
	if !framer.started {
		p = trimLeadingByteOrderMarks(p)
		if len(p) == 0 {
			return
		}
		framer.started = true
	} else if len(framer.line) == 0 && len(trimLeadingByteOrderMarks(p)) == 0 {
		return
	}
	// 3. Prompt: the console prompt is a whole call of its own, so the call
	// in front of it has ended.
	if framer.policy.dropPrompt && !framer.degraded && len(framer.line) == 0 && string(p) == ": " {
		framer.lineStart = nlTerminal
		return
	}
	// 4. Fullness: a write this long may have been flushed mid-call.
	full := framer.degraded || len(p) >= outputPacketMax || !utf8.Valid(p) ||
		utf16Units(p) >= framer.policy.fullUnits
	// 5. Newlines.
	start := 0
	for {
		index := bytes.IndexByte(p[start:], '\n')
		if index < 0 {
			break
		}
		newline := start + index
		var end newlineKind
		switch {
		case framer.degraded:
			end = nlUncertain
		case newline < len(p)-1:
			end = nlEmbedded
		case full:
			end = nlUncertain
		default:
			end = nlTerminal
		}
		framer.appendToLine(p[start:newline], at)
		framer.endLine(end, framer.linePackets+1, at)
		start = newline + 1
	}
	// 6. Remainder.
	if start < len(p) {
		framer.appendToLine(p[start:], at)
		framer.linePackets++
	}
}

// eof flushes a line the stream ended without a newline, unless it holds
// nothing but byte order marks and whitespace: the BOM-only fragment Mono
// flushes at exit must not reach the log (it would move the log's mtime past
// the real last line).
func (framer *outputFramer) eof(at time.Time) {
	if len(framer.line) == 0 {
		return
	}
	if strings.TrimSpace(strings.ReplaceAll(string(framer.line), "\ufeff", "")) == "" {
		framer.line = framer.line[:0]
		framer.linePackets = 0
		return
	}
	end := nlTerminal
	if framer.degraded {
		end = nlUncertain
	}
	framer.endLine(end, framer.linePackets, at)
}

// appendToLine appends bytes to the pending line and writes pieces of an
// over-long line as Part lines, so capture never stops on a long line.
func (framer *outputFramer) appendToLine(segment []byte, at time.Time) {
	framer.line = append(framer.line, segment...)
	if len(framer.line) <= maxCapturedLineBytes {
		return
	}
	// A degraded read can be up to outputReadBufferSize bytes, so the line
	// can hold several pieces at once.
	offset := 0
	for len(framer.line)-offset > maxCapturedLineBytes {
		// Cut in front of a character, never inside one (at most
		// utf8.UTFMax-1 bytes back; invalid bytes are cut anywhere).
		cut := offset + maxCapturedLineBytes
		for back := 0; back < utf8.UTFMax-1 && !utf8.RuneStart(framer.line[cut]); back++ {
			cut--
		}
		framer.emitLine(OutputLinePart, framer.line[offset:cut], framer.linePackets+1, at)
		framer.linePackets = 0
		framer.lineStart = nlEmbedded
		offset = cut
	}
	// Move the rest to the front of the same buffer (copy handles the
	// overlap); the emitted pieces were only valid during emit.
	framer.line = framer.line[:copy(framer.line, framer.line[offset:])]
}

func (framer *outputFramer) endLine(end newlineKind, packets int, at time.Time) {
	content := bytes.TrimSuffix(framer.line, []byte{'\r'})
	class := classifyOutputLine(framer.lineStart, end)
	if framer.degraded {
		// Reads no longer follow writes, so no newline position means
		// anything: every line is Uncertain (pieces of an over-long line
		// stay Part).
		if framer.lineStart == nlEmbedded {
			class = OutputLinePart
		} else {
			class = OutputLineUncertain
		}
	}
	// Once the framing is known to be unreliable (a read held more than one
	// packet, the banner self-test failed, or the pipe does not keep write
	// boundaries at all) the room is read in legacy mode, and the prompt may
	// reach a line other than as its own 2-byte packet: merged into a read
	// with the line behind it, or split by a writer that writes per
	// character. Like the legacy byte-stream reader the framer then drops one
	// leading prompt per line, so that a join or leave printed right after a
	// console command is not taken for chat (": " is the chat separator).
	if framer.policy.dropPrompt && framer.lineStart != nlEmbedded && framer.framingUnreliable() {
		content = bytes.TrimPrefix(content, []byte(": "))
	}
	framer.emitLine(class, content, packets, at)
	framer.line = framer.line[:0]
	framer.linePackets = 0
	framer.lineStart = end
}

func (framer *outputFramer) emitLine(class OutputLineClass, content []byte, packets int, at time.Time) {
	if framer.policy.selfTest != nil && framer.selfTest == outputSelfTestPending && !framer.selfTestClosed {
		switch {
		case framer.policy.selfTest(content):
			// The banner is one WriteLine printed before any socket exists:
			// it must be Whole and one packet. A merged read or a writer that
			// splits per character fails it.
			if class == OutputLineWhole && packets == 1 && !framer.degraded {
				framer.selfTest = outputSelfTestPassed
			} else {
				framer.selfTest = outputSelfTestFailed
			}
			framer.notify()
		case endsOutputSelfTestWindow(content):
			framer.selfTestClosed = true
		}
	}
	if framer.emit != nil {
		framer.emit(framedOutputLine{class: class, content: content, packets: packets, at: at})
	}
}

func (framer *outputFramer) notify() {
	if framer.observe != nil {
		framer.observe(framer)
	}
}
