package utils

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// CaptureTrust is how far the class markers a room process's output reader
// writes ("[STDOUT] ", "[STDOUT+] ", "[STDOUT?] ") can be relied on.
type CaptureTrust uint8

const (
	// CaptureTrustUnverified: packet capture is in effect and nothing
	// contradicts it, but the stdout banner self-test has not run yet.
	CaptureTrustUnverified CaptureTrust = iota
	// CaptureTrustVerified: the first "Listening on port" banner was a Whole
	// line that arrived as exactly one packet.
	CaptureTrustVerified
	// CaptureTrustUntrusted: packet capture was set up, but a read returned
	// more than one packet, the pipe lost O_DIRECT, the banner self-test
	// failed, or QA has not cleared the room's server type
	// (framingTrustedByQA).
	CaptureTrustUntrusted
	// CaptureTrustLegacy: byte-stream capture (non-Linux builds, or pipe2
	// with O_DIRECT failed). Every line is written as "[STDOUT] ".
	CaptureTrustLegacy
)

func (trust CaptureTrust) String() string {
	switch trust {
	case CaptureTrustVerified:
		return "verified"
	case CaptureTrustUntrusted:
		return "untrusted"
	case CaptureTrustLegacy:
		return "legacy"
	default:
		return "unverified"
	}
}

// framingTrustedByQA is the release-time table of server types whose console
// writers QA has shown to keep one write per Console call (checks A3, A5, A6
// and A9 of the v1.5.7 log design). A type that is missing or false reports
// CaptureTrustUntrusted, and the log monitor then handles its lines without
// the class rules. Set an entry to false when QA finds a writer that splits
// at newlines or per character.
var framingTrustedByQA = map[string]bool{
	"vanilla":    true,
	"tmodloader": true,
	"tshock":     true,
}

func normalizeCaptureServerType(serverType string) string {
	return strings.ToLower(strings.TrimSpace(serverType))
}

func framingTrustedForServerType(serverType string) bool {
	return framingTrustedByQA[normalizeCaptureServerType(serverType)]
}

// consoleBufferUnitsByQA is the release-time table of console writer buffer
// sizes, in UTF-16 units, that QA has measured per server type (checks A3
// and A16 of the v1.5.7 log design: strace of long chats). A type without an
// entry uses defaultOutputFullUnits, which is right for the smallest buffer
// in use (.NET, 256 units). Vanilla runs on Mono, whose buffer is believed
// to be 1024 units; until QA confirms that, a vanilla chat of about 248
// characters or more makes the next real join or leave Uncertain. Never add
// an entry larger than the measured buffer: a mid-call flush shorter than Tu
// would make a newline-injected line Whole.
var consoleBufferUnitsByQA = map[string]int{}

// outputFramerPolicyFor returns the framer policy of one stream of a room
// process. Every server type the panel runs prints the ": " prompt.
func outputFramerPolicyFor(serverType, stream string) outputFramerPolicy {
	policy := outputFramerPolicy{fullUnits: defaultOutputFullUnits}
	if units := consoleBufferUnitsByQA[normalizeCaptureServerType(serverType)]; units-2 > defaultOutputFullUnits {
		policy.fullUnits = units - 2
	}
	switch normalizeCaptureServerType(serverType) {
	case "vanilla", "tmodloader", "tshock":
		policy.dropPrompt = true
	}
	if stream == "STDOUT" {
		policy.selfTest = isOutputListeningBanner
	}
	return policy
}

// processCaptureMode is how a process's stdout/stderr are captured.
type processCaptureMode uint8

const (
	// processCaptureNone: no pipe readers (PTY processes, test fixtures).
	processCaptureNone processCaptureMode = iota
	processCapturePacket
	processCaptureLegacy
)

// processCaptureState is the trust bookkeeping of one process. The stream
// readers update it; CaptureTrust reads it from other goroutines.
type processCaptureState struct {
	mu              sync.Mutex
	mode            processCaptureMode
	untrustedReason string
	selfTest        outputSelfTest
	degradedLogged  bool
	// dropped is set when the trust dropped while the process ran (tripwire
	// or failed self-test) rather than at its start. droppedAt is the room log
	// offset the next line was written at then: the lines in front of it
	// were captured while the framing was still trusted. droppedAtKnown is
	// false when the log offset is not tracked.
	dropped        bool
	droppedAt      int64
	droppedAtKnown bool
}

// CaptureTrustState is a process's capture trust together with the room log
// offset it applies from.
type CaptureTrustState struct {
	Trust CaptureTrust
	// From is the log offset of the first line Trust applies to, when
	// FromKnown. For a trust that dropped while the process ran it is where
	// the next line was written when it dropped; the lines in front of it
	// keep the classes the trusted framing gave them. Otherwise it is the
	// offset the process started writing at.
	From      int64
	FromKnown bool
}

// CaptureTrust reports how the class markers of this process's log lines
// can be used. See CaptureTrust's values.
func (p *Process) CaptureTrust() CaptureTrust {
	return p.CaptureTrustState().Trust
}

// CaptureTrustState reports CaptureTrust and the log offset it applies from.
func (p *Process) CaptureTrustState() CaptureTrustState {
	if p == nil {
		return CaptureTrustState{Trust: CaptureTrustLegacy}
	}
	state := &p.capture
	state.mu.Lock()
	defer state.mu.Unlock()
	result := CaptureTrustState{From: p.logStartOffset, FromKnown: p.logStartOffsetKnown}
	switch {
	case state.mode != processCapturePacket:
		result.Trust = CaptureTrustLegacy
	case !framingTrustedForServerType(p.serverType):
		result.Trust = CaptureTrustUntrusted
	case state.untrustedReason != "" || state.selfTest == outputSelfTestFailed:
		result.Trust = CaptureTrustUntrusted
		if state.dropped {
			result.From, result.FromKnown = state.droppedAt, state.droppedAtKnown
		}
	case state.selfTest == outputSelfTestPassed:
		result.Trust = CaptureTrustVerified
	default:
		result.Trust = CaptureTrustUnverified
	}
	return result
}

// nextLogLineOffset returns the log offset the next captured line will be
// written at, or false when it is not tracked.
func (p *Process) nextLogLineOffset() (int64, bool) {
	journal := &p.logArrivals
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if !journal.started {
		return p.logStartOffset, p.logStartOffsetKnown
	}
	return journal.next, journal.tracking
}

// observeFramer records what a stream's framer found out about the capture.
// The framer reports a tripwire before it writes any line of that read, and
// a failed self-test before it writes the banner line, so the next log
// offset is where the untrusted lines begin.
func (p *Process) observeFramer(stream string, framer *outputFramer) {
	nextOffset, nextOffsetKnown := p.nextLogLineOffset()
	state := &p.capture
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.dropped && state.untrustedReason == "" && state.selfTest != outputSelfTestFailed &&
		(framer.degraded || framer.selfTest == outputSelfTestFailed) {
		state.dropped = true
		state.droppedAt, state.droppedAtKnown = nextOffset, nextOffsetKnown
	}
	if framer.degraded && !state.degradedLogged {
		state.degradedLogged = true
		if state.untrustedReason == "" {
			state.untrustedReason = "tripwire"
		}
		log.Printf("[WARN] 房间 %d 输出捕获 capture=packet trust=untrusted reason=tripwire stream=%s (PID=%d generation=%d): 一次读取超过一个数据包，分帧不可用", p.roomID, stream, p.pid, p.generation)
	}
	if framer.selfTest != outputSelfTestPending && state.selfTest == outputSelfTestPending {
		state.selfTest = framer.selfTest
		if framer.selfTest == outputSelfTestPassed {
			log.Printf("[INFO] 房间 %d 输出捕获 capture=packet trust=verified (PID=%d generation=%d)", p.roomID, p.pid, p.generation)
		} else {
			log.Printf("[ERROR] 房间 %d 输出捕获 capture=packet trust=untrusted reason=self-test (PID=%d generation=%d): 监听端口横幅未作为单个完整数据包到达", p.roomID, p.pid, p.generation)
		}
	}
}

// processOutputCapture is the stdout/stderr plumbing of one child before
// and right after it is started.
type processOutputCapture struct {
	mode         processCaptureMode
	legacyReason string
	stdout       io.ReadCloser
	stderr       io.ReadCloser
	// stdoutWrite and stderrWrite are the parent's copies of the packet
	// pipes' write ends; they are closed once the child holds its own.
	stdoutWrite *os.File
	stderrWrite *os.File
}

// newPacketPipeFunc is replaceable so tests can force the legacy fallback.
var newPacketPipeFunc = newPacketPipe

var errPacketCaptureUnsupported = errors.New("packet-mode pipes are only available on Linux")

// prepareProcessOutputCapture connects the child's stdout and stderr to
// packet-mode pipes, or to the byte-stream pipes of os/exec when packet
// pipes cannot be created.
func prepareProcessOutputCapture(cmd *exec.Cmd) (*processOutputCapture, error) {
	capture := &processOutputCapture{mode: processCapturePacket}
	stdoutRead, stdoutWrite, err := newPacketPipeFunc()
	if err == nil {
		stderrRead, stderrWrite, stderrErr := newPacketPipeFunc()
		if stderrErr == nil {
			capture.stdout, capture.stdoutWrite = stdoutRead, stdoutWrite
			capture.stderr, capture.stderrWrite = stderrRead, stderrWrite
			cmd.Stdout = stdoutWrite
			cmd.Stderr = stderrWrite
			return capture, nil
		}
		_ = stdoutRead.Close()
		_ = stdoutWrite.Close()
		err = stderrErr
	}

	capture = &processOutputCapture{mode: processCaptureLegacy, legacyReason: err.Error()}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	capture.stdout = stdout
	capture.stderr = stderr
	return capture, nil
}

// started closes the parent's copies of the write ends, so the readers see
// EOF when the child (and every descendant holding them) exits. It returns
// why packet framing cannot be trusted, or "" when it can. O_DIRECT is
// checked on the write ends: the child shares their open file descriptions,
// the writer's flag decides whether a write becomes a packet, and Linux does
// not give the read end of a pipe2(O_DIRECT) pipe the flag at all.
func (capture *processOutputCapture) started() string {
	if capture == nil || capture.mode != processCapturePacket {
		return ""
	}
	reason := ""
	if !fileHasPacketMode(capture.stdoutWrite) || !fileHasPacketMode(capture.stderrWrite) {
		reason = captureReasonODirectMissing
	}
	_ = capture.stdoutWrite.Close()
	_ = capture.stderrWrite.Close()
	return reason
}

// captureReasonODirectMissing is the untrusted reason of a packet capture
// whose pipe write ends lack O_DIRECT: reads then do not follow writes.
const captureReasonODirectMissing = "o_direct-missing"

// abort releases every pipe end after a failed start.
func (capture *processOutputCapture) abort() {
	if capture == nil {
		return
	}
	for _, closer := range []io.Closer{capture.stdout, capture.stderr} {
		if closer != nil {
			_ = closer.Close()
		}
	}
	for _, file := range []*os.File{capture.stdoutWrite, capture.stderrWrite} {
		if file != nil {
			_ = file.Close()
		}
	}
}

// readFramedOutput reads one packet-mode stream. Each read returns exactly
// one write of the child; the pipe is never wrapped in a buffered reader,
// which would merge writes and lose their boundaries.
func (p *Process) readFramedOutput(reader io.ReadCloser, stream string) {
	defer p.outputWG.Done()
	defer reader.Close()
	framer := newOutputFramer(outputFramerPolicyFor(p.serverType, stream), func(line framedOutputLine) {
		p.handleCapturedLine(stream, line.class, line.content, line.at)
	})
	framer.observe = func(framer *outputFramer) { p.observeFramer(stream, framer) }
	p.capture.mu.Lock()
	framer.unframedReads = p.capture.untrustedReason == captureReasonODirectMissing
	p.capture.mu.Unlock()
	buffer := make([]byte, outputReadBufferSize)
	for {
		n, err := reader.Read(buffer)
		arrivedAt := time.Now()
		if n > 0 {
			framer.packet(buffer[:n], arrivedAt)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
				log.Printf("[WARN] 房间 %d 输出读取结束 stream=%s: %v", p.roomID, stream, err)
			}
			framer.eof(time.Now())
			return
		}
	}
}

// handleCapturedLine writes one classified line to the room log and looks
// for the TShock admin token in Whole lines.
func (p *Process) handleCapturedLine(stream string, class OutputLineClass, content []byte, arrivedAt time.Time) {
	line := string(content)
	if p.logWriter != nil {
		p.writeOutputLine(stream, class, line, arrivedAt)
	}
	if class == OutputLineWhole && p.serverType == "tshock" && adminTokenOutputPattern.MatchString(line) {
		p.captureAdminToken(line)
	}
}

// readOutput is the legacy byte-stream reader (non-Linux builds, or when a
// packet pipe cannot be created). It cannot see write boundaries, so every
// line is written as Whole. Like the packet framer it drops the byte order
// marks the runtimes write first and a BOM-only fragment, and for the server
// types that print a ": " prompt it drops one leading ": " per line. Like
// the framer it never stops on a long line: a line longer than
// maxCapturedLineBytes is written as Part pieces. Should the pipe fail
// anyway, the rest of it is drained, so the child never blocks on a full
// pipe.
func (p *Process) readOutput(reader io.Reader, stream string) {
	defer p.outputWG.Done()
	dropPrompt := outputFramerPolicyFor(p.serverType, stream).dropPrompt
	// The scanner's default token limit, bufio.MaxScanTokenSize, is above
	// maxCapturedLineBytes, so the splitter always cuts a piece before the
	// buffer is full.
	scanner := bufio.NewScanner(reader)
	var splitter cappedLineSplitter
	scanner.Split(splitter.split)
	first := true
	for scanner.Scan() {
		arrivedAt := time.Now()
		raw := scanner.Text()
		class := OutputLineWhole
		if splitter.piece {
			class = OutputLinePart
		}
		if strings.Contains(raw, "\ufeff") && strings.TrimSpace(strings.ReplaceAll(raw, "\ufeff", "")) == "" {
			continue
		}
		line := raw
		if first {
			line = strings.TrimLeft(line, "\ufeff")
			first = false
		}
		if dropPrompt && !splitter.continued {
			line = strings.TrimPrefix(line, ": ")
		}
		p.handleCapturedLine(stream, class, []byte(line), arrivedAt)
	}
	if err := scanner.Err(); err != nil {
		log.Printf("[WARN] 房间 %d 输出读取中断 stream=%s: %v，其余输出将被丢弃", p.roomID, stream, err)
		_, _ = io.Copy(io.Discard, reader)
	}
}

// cappedLineSplitter is readOutput's bufio.SplitFunc: lines like
// bufio.ScanLines, but a line longer than maxCapturedLineBytes is cut into
// pieces of at most that many bytes, in front of a character, so the token
// limit is never reached. After each token, piece reports whether the token
// belongs to a line that was cut (it is then written as Part, like the
// framer's pieces), and continued whether it is not the first piece of its
// line.
type cappedLineSplitter struct {
	piece     bool
	continued bool
	// open is set while the line being read has already been cut.
	open bool
}

func (s *cappedLineSplitter) split(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if index := bytes.IndexByte(data, '\n'); index >= 0 && index <= maxCapturedLineBytes {
		return index + 1, s.token(bytes.TrimSuffix(data[:index], []byte{'\r'}), false), nil
	}
	if len(data) > maxCapturedLineBytes {
		cut := maxCapturedLineBytes
		for back := 0; back < utf8.UTFMax-1 && !utf8.RuneStart(data[cut]); back++ {
			cut--
		}
		return cut, s.token(data[:cut], true), nil
	}
	if atEOF {
		return len(data), s.token(bytes.TrimSuffix(data, []byte{'\r'}), false), nil
	}
	return 0, nil, nil
}

// token records where token sits in its line; cut is set for a piece that
// does not end the line.
func (s *cappedLineSplitter) token(token []byte, cut bool) []byte {
	s.continued = s.open
	s.piece = s.open || cut
	s.open = cut
	return token
}

// dotnetAnsiRedirectionEnv makes .NET write ANSI colour codes even to a
// redirected console. Room output must stay free of them: the log parser
// removes nothing from server text.
const dotnetAnsiRedirectionEnv = "DOTNET_SYSTEM_CONSOLE_ALLOW_ANSI_COLOR_REDIRECTION"

// processChildEnvironment is the environment of a pipe-captured room child:
// the panel's own environment plus envVars, without the variables that would
// put terminal control sequences into captured output.
func processChildEnvironment(envVars map[string]string) []string {
	environment := make([]string, 0, len(os.Environ())+len(envVars))
	for _, entry := range os.Environ() {
		name := entry
		if index := strings.Index(entry, "="); index > 0 {
			name = entry[:index]
		}
		if strings.EqualFold(name, dotnetAnsiRedirectionEnv) {
			continue
		}
		environment = append(environment, entry)
	}
	for name, value := range envVars {
		if strings.EqualFold(name, dotnetAnsiRedirectionEnv) {
			continue
		}
		environment = append(environment, fmt.Sprintf("%s=%s", name, value))
	}
	return environment
}

// logProcessCaptureMode prints the capture mode once per process generation.
func (p *Process) logProcessCaptureMode(legacyReason string) {
	p.capture.mu.Lock()
	mode := p.capture.mode
	reason := p.capture.untrustedReason
	p.capture.mu.Unlock()
	switch {
	case mode == processCaptureLegacy:
		log.Printf("[WARN] 房间 %d 输出捕获 capture=legacy (PID=%d generation=%d): %s；输出行不带分帧信息", p.roomID, p.pid, p.generation, legacyReason)
	case reason != "":
		log.Printf("[ERROR] 房间 %d 输出捕获 capture=packet trust=untrusted reason=%s (PID=%d generation=%d)", p.roomID, reason, p.pid, p.generation)
	case !framingTrustedForServerType(p.serverType):
		log.Printf("[WARN] 房间 %d 输出捕获 capture=packet trust=untrusted reason=server-type-not-cleared type=%q (PID=%d generation=%d)", p.roomID, p.serverType, p.pid, p.generation)
	default:
		log.Printf("[INFO] 房间 %d 输出捕获 capture=packet trust=unverified (PID=%d generation=%d)", p.roomID, p.pid, p.generation)
	}
}
