package utils

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// TestProcessCaptureHelper is the child process of the capture contracts.
// It does nothing unless GO_WANT_PROCESS_CAPTURE_HELPER selects a mode, and
// it exits without printing the test framework's PASS line.
func TestProcessCaptureHelper(t *testing.T) {
	mode := os.Getenv("GO_WANT_PROCESS_CAPTURE_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "writes":
		// Each base64 item is one write(2) of its own.
		gap := time.Duration(0)
		if milliseconds, err := strconv.Atoi(os.Getenv("GO_PROCESS_CAPTURE_GAP_MS")); err == nil {
			gap = time.Duration(milliseconds) * time.Millisecond
		}
		for _, stream := range []struct {
			file *os.File
			env  string
		}{{os.Stdout, "GO_PROCESS_CAPTURE_STDOUT"}, {os.Stderr, "GO_PROCESS_CAPTURE_STDERR"}} {
			for _, encoded := range strings.Split(os.Getenv(stream.env), ",") {
				if encoded == "" {
					continue
				}
				packet, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil {
					os.Exit(92)
				}
				if _, err := stream.file.Write(packet); err != nil {
					os.Exit(93)
				}
				if gap > 0 {
					time.Sleep(gap)
				}
			}
		}
	case "env":
		state := "absent"
		if _, set := os.LookupEnv(dotnetAnsiRedirectionEnv); set {
			state = "present"
		}
		_, _ = os.Stdout.Write([]byte("ansi-redirection=" + state + "\n"))
	case "leave-then-bom":
		// A leave line, then 1.5 s later the BOM-only stderr fragment Mono
		// flushes at exit, without a newline.
		markFile := os.Getenv("GO_PROCESS_CAPTURE_MARK_FILE")
		_ = os.WriteFile(markFile, []byte(strconv.FormatInt(time.Now().UnixNano(), 10)), 0644)
		_, _ = os.Stdout.Write([]byte("玩家甲已离开。\n"))
		time.Sleep(1500 * time.Millisecond)
		_, _ = os.Stderr.Write([]byte("\xEF\xBB\xBF\xEF\xBB\xBF"))
	default:
		helperModeForPlatform(mode)
	}
	os.Exit(0)
}

func encodeCaptureWrites(writes ...string) string {
	encoded := make([]string, 0, len(writes))
	for _, write := range writes {
		encoded = append(encoded, base64.StdEncoding.EncodeToString([]byte(write)))
	}
	return strings.Join(encoded, ",")
}

func startCaptureHelper(t *testing.T, roomID int, serverType string, env map[string]string) (*Process, string) {
	t.Helper()
	removeProcessFixture(roomID)
	forgetProcessExitFixture(roomID)
	logPath := filepath.Join(t.TempDir(), "room-"+strconv.Itoa(roomID)+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	process, err := StartProcess(roomID, os.Args[0], []string{"-test.run=^TestProcessCaptureHelper$", "--"}, "", env, logFile, serverType)
	if err != nil {
		_ = logFile.Close()
		t.Fatalf("start capture helper: %v", err)
	}
	cleanupProcessForLifecycleTest(t, roomID, process)
	t.Cleanup(func() { forgetProcessExitFixture(roomID) })
	return process, logPath
}

// waitForCapturedLog waits until the helper has exited and its readers have
// written everything (the reaper closes the log after the drain).
func waitForCapturedLog(t *testing.T, process *Process, logPath string) string {
	t.Helper()
	if !process.waitForExit(10 * time.Second) {
		t.Fatal("capture helper did not exit")
	}
	process.outputWG.Wait()
	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	return string(content)
}

// captureLogOutput collects the panel log written while fn runs.
func captureLogOutput(t *testing.T, fn func()) string {
	t.Helper()
	var buffer lockedBuffer
	previousWriter := log.Writer()
	previousFlags := log.Flags()
	log.SetOutput(&buffer)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(previousWriter)
		log.SetFlags(previousFlags)
	}()
	fn()
	return buffer.String()
}

type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

// packetReadCloser returns one packet per Read, like a packet-mode pipe.
type packetReadCloser struct {
	packets [][]byte
}

func (reader *packetReadCloser) Read(p []byte) (int, error) {
	if len(reader.packets) == 0 {
		return 0, io.EOF
	}
	n := copy(p, reader.packets[0])
	reader.packets = reader.packets[1:]
	return n, nil
}

func (reader *packetReadCloser) Close() error { return nil }

func newPacketCaptureProcess(t *testing.T, roomID int, serverType string) (*Process, string, int64) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "room.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	if _, err := logFile.WriteString("[STDOUT] earlier generation\n"); err != nil {
		t.Fatalf("write earlier output: %v", err)
	}
	start, known := processLogStartOffset(logFile)
	if !known {
		t.Fatal("log start offset unknown")
	}
	process := &Process{roomID: roomID, serverType: serverType, logWriter: logFile, logStartOffset: start, logStartOffsetKnown: true}
	process.capture.mode = processCapturePacket
	return process, logPath, start
}

// Test case 18: the packet reader end to end over a pipe that keeps write
// boundaries (io.Pipe matches each Write with one Read): every class prefix
// lands in the log and each line's journal offset is exact.
func TestFramedOutputReaderWritesClassPrefixesAndExactOffsets(t *testing.T) {
	process, logPath, start := newPacketCaptureProcess(t, 91801, "vanilla")
	pipeReader, pipeWriter := io.Pipe()
	process.outputWG.Add(1)
	done := make(chan struct{})
	go func() {
		process.readFramedOutput(pipeReader, "STDOUT")
		close(done)
	}()
	padded := "<bob> " + strings.Repeat("A", 1017) + "\n"
	writes := []string{
		"\xEF\xBB\xBF", "\xEF\xBB\xBF", "Error Logging Enabled.\n",
		"正在侦听端口7777\n",
		": ", "Carol has joined.\n",
		"<bob> hi\nzed已加入。\n",
		padded, "zed已加入。\n",
		"a\r\n",
		"tail without newline",
	}
	for _, write := range writes {
		if _, err := io.WriteString(pipeWriter, write); err != nil {
			t.Fatalf("write %q: %v", write, err)
		}
	}
	_ = pipeWriter.Close()
	<-done

	wantLines := []string{
		"[STDOUT] Error Logging Enabled.",
		"[STDOUT] 正在侦听端口7777",
		"[STDOUT] Carol has joined.",
		"[STDOUT+] <bob> hi",
		"[STDOUT+] zed已加入。",
		"[STDOUT+] " + strings.TrimSuffix(padded, "\n"),
		"[STDOUT?] zed已加入。",
		"[STDOUT] a",
		"[STDOUT] tail without newline",
	}
	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if want := "[STDOUT] earlier generation\n" + strings.Join(wantLines, "\n") + "\n"; string(content) != want {
		t.Fatalf("log=%q\nwant %q", content, want)
	}
	end := start
	for _, line := range wantLines {
		end += int64(len(line) + 1)
		if _, known := process.LogLineArrival(end); !known {
			t.Fatalf("no arrival for %q ending at %d", line, end)
		}
		if _, known := process.LogLineArrival(end - 1); known {
			t.Fatalf("arrival reported inside %q", line)
		}
	}
	if got := process.CaptureTrust(); got != CaptureTrustVerified {
		t.Fatalf("trust=%s, want verified after a one-packet banner", got)
	}
}

// F12 at the process level: a read longer than one packet makes the process
// untrusted and is logged once.
func TestFramedOutputTripwireIsLoggedOnce(t *testing.T) {
	process, logPath, _ := newPacketCaptureProcess(t, 91802, "vanilla")
	merged := []byte(strings.Repeat("A", 3000) + "\n" + strings.Repeat("B", 3000) + "\n")
	reader := &packetReadCloser{packets: [][]byte{merged, merged, []byte("zed已加入。\n")}}
	output := captureLogOutput(t, func() {
		process.outputWG.Add(1)
		process.readFramedOutput(reader, "STDOUT")
	})
	if count := strings.Count(output, "reason=tripwire"); count != 1 {
		t.Fatalf("tripwire logged %d times, want once:\n%s", count, output)
	}
	if got := process.CaptureTrust(); got != CaptureTrustUntrusted {
		t.Fatalf("trust=%s, want untrusted", got)
	}
	content, _ := os.ReadFile(logPath)
	if !strings.HasSuffix(string(content), "[STDOUT?] zed已加入。\n") || strings.Contains(string(content), "[STDOUT] A") {
		t.Fatalf("log after the tripwire=%q, want every line Uncertain", content)
	}
}

// A trust that drops while the process runs applies from the log offset of
// the first line written after the drop: the lines in front of it keep the
// classes the trusted framing gave them. A trust that is untrusted from the
// start applies from the process's log start offset.
func TestCaptureTrustDropRecordsItsLogOffset(t *testing.T) {
	selfTest, logPath, start := newPacketCaptureProcess(t, 91804, "vanilla")
	_ = captureLogOutput(t, func() {
		selfTest.outputWG.Add(1)
		selfTest.readFramedOutput(&packetReadCloser{packets: [][]byte{
			[]byte("Error Logging Enabled.\n"), []byte("正在侦听端口"), []byte("7777\n"), []byte("x\n"),
		}}, "STDOUT")
	})
	state := selfTest.CaptureTrustState()
	wantFrom := start + int64(len("[STDOUT] Error Logging Enabled.\n"))
	if state.Trust != CaptureTrustUntrusted || !state.FromKnown || state.From != wantFrom {
		t.Fatalf("failed self-test: state=%+v, want untrusted from %d", state, wantFrom)
	}
	if content, _ := os.ReadFile(logPath); !strings.HasPrefix(string(content[wantFrom:]), "[STDOUT] 正在侦听端口7777\n") {
		t.Fatalf("log from the drop offset=%q, want the banner line", content[wantFrom:])
	}

	tripwire, _, start := newPacketCaptureProcess(t, 91805, "vanilla")
	_ = captureLogOutput(t, func() {
		tripwire.outputWG.Add(1)
		tripwire.readFramedOutput(&packetReadCloser{packets: [][]byte{
			[]byte("a\n"), []byte(strings.Repeat("A", 3000) + "\n" + strings.Repeat("B", 3000) + "\n"),
		}}, "STDOUT")
	})
	state = tripwire.CaptureTrustState()
	if wantFrom := start + int64(len("[STDOUT] a\n")); state.Trust != CaptureTrustUntrusted || !state.FromKnown || state.From != wantFrom {
		t.Fatalf("tripwire: state=%+v, want untrusted from %d", state, wantFrom)
	}

	fromStart, _, start := newPacketCaptureProcess(t, 91806, "vanilla")
	fromStart.capture.untrustedReason = "o_direct-missing"
	_ = captureLogOutput(t, func() {
		fromStart.outputWG.Add(1)
		fromStart.readFramedOutput(&packetReadCloser{packets: [][]byte{[]byte("a\n"), []byte("正在侦听端口"), []byte("7777\n")}}, "STDOUT")
	})
	if state := fromStart.CaptureTrustState(); state.Trust != CaptureTrustUntrusted || !state.FromKnown || state.From != start {
		t.Fatalf("untrusted from the start: state=%+v, want untrusted from the log start %d", state, start)
	}
	if state := (&Process{roomID: 91807, serverType: "vanilla"}).CaptureTrustState(); state.Trust != CaptureTrustLegacy {
		t.Fatalf("byte-stream capture: state=%+v", state)
	}
}

// Tu stays at the .NET default unless QA has recorded a larger console buffer
// for the server type (vanilla Mono = 1024 units -> Tu = 1022).
func TestConsoleBufferUnitsOnlyRaiseTuFromTheQATable(t *testing.T) {
	if got := outputFramerPolicyFor("Vanilla", "STDOUT").fullUnits; got != 1022 {
		t.Fatalf("vanilla with QA-measured 1024-unit Mono buffer: fullUnits=%d, want 1022", got)
	}
	for _, serverType := range []string{"tmodloader", "tshock", ""} {
		if got := outputFramerPolicyFor(serverType, "STDOUT").fullUnits; got != defaultOutputFullUnits {
			t.Fatalf("%q fullUnits=%d, want %d (.NET 256-unit buffer)", serverType, got, defaultOutputFullUnits)
		}
	}
	consoleBufferUnitsByQA["custom-test"] = 512
	t.Cleanup(func() { delete(consoleBufferUnitsByQA, "custom-test") })
	if got := outputFramerPolicyFor("custom-test", "STDOUT").fullUnits; got != 510 {
		t.Fatalf("custom-test fullUnits=%d, want 510", got)
	}
}

func TestCaptureTrustCombinesModeSelfTestAndQATable(t *testing.T) {
	newProcess := func(serverType string, mode processCaptureMode) *Process {
		process := &Process{roomID: 91803, serverType: serverType}
		process.capture.mode = mode
		return process
	}
	if got := (*Process)(nil).CaptureTrust(); got != CaptureTrustLegacy {
		t.Fatalf("nil process trust=%s", got)
	}
	if got := newProcess("vanilla", processCaptureLegacy).CaptureTrust(); got != CaptureTrustLegacy {
		t.Fatalf("legacy capture trust=%s", got)
	}
	if got := newProcess("vanilla", processCaptureNone).CaptureTrust(); got != CaptureTrustLegacy {
		t.Fatalf("PTY/fixture trust=%s", got)
	}
	for _, serverType := range []string{"vanilla", "tmodloader", "tshock"} {
		if got := newProcess(serverType, processCapturePacket).CaptureTrust(); got != CaptureTrustUnverified {
			t.Fatalf("%s before the banner: trust=%s, want unverified", serverType, got)
		}
	}
	if got := newProcess("", processCapturePacket).CaptureTrust(); got != CaptureTrustUntrusted {
		t.Fatalf("server type QA has not cleared: trust=%s", got)
	}
	verified := newProcess("tmodloader", processCapturePacket)
	verified.capture.selfTest = outputSelfTestPassed
	if got := verified.CaptureTrust(); got != CaptureTrustVerified {
		t.Fatalf("passed self-test: trust=%s", got)
	}
	missingDirect := newProcess("tmodloader", processCapturePacket)
	missingDirect.capture.selfTest = outputSelfTestPassed
	missingDirect.capture.untrustedReason = "o_direct-missing"
	if got := missingDirect.CaptureTrust(); got != CaptureTrustUntrusted {
		t.Fatalf("O_DIRECT missing: trust=%s", got)
	}

	previous := framingTrustedByQA["tshock"]
	framingTrustedByQA["tshock"] = false
	t.Cleanup(func() { framingTrustedByQA["tshock"] = previous })
	tshock := newProcess("TShock", processCapturePacket)
	tshock.capture.selfTest = outputSelfTestPassed
	if got := tshock.CaptureTrust(); got != CaptureTrustUntrusted {
		t.Fatalf("server type failed QA: trust=%s", got)
	}
}

// The legacy reader cannot see write boundaries: every line is Whole, the
// prompt of the panel's server types is dropped once, and the BOM preamble
// and BOM-only fragment are not written.
func TestLegacyOutputReaderDropsPromptAndByteOrderMarks(t *testing.T) {
	var writer bytes.Buffer
	process := &Process{roomID: 91804, serverType: "vanilla", logWriter: &writer}
	process.outputWG.Add(1)
	process.readOutput(strings.NewReader("\ufeff\ufeffError Logging Enabled.\n: Carol has joined.\n: : x\n<bob> a: b\n\ufeff\ufeff"), "STDOUT")
	want := "[STDOUT] Error Logging Enabled.\n[STDOUT] Carol has joined.\n[STDOUT] : x\n[STDOUT] <bob> a: b\n"
	if writer.String() != want {
		t.Fatalf("log=%q, want %q", writer.String(), want)
	}

	writer.Reset()
	process = &Process{roomID: 91804, logWriter: &writer}
	process.outputWG.Add(1)
	process.readOutput(strings.NewReader(": kept\n"), "STDOUT")
	if writer.String() != "[STDOUT] : kept\n" {
		t.Fatalf("unknown server type log=%q, want the prompt kept", writer.String())
	}
}

// A line longer than bufio.Scanner's token limit must not end the legacy
// reader: nothing would drain the pipe any more, and the server would block
// in its next console write. Like the framer, the reader writes the line in
// Part pieces of at most maxCapturedLineBytes, cut in front of a character,
// and goes on with the next line.
func TestLegacyOutputReaderKeepsReadingAfterAnOverLongLine(t *testing.T) {
	var writer bytes.Buffer
	process := &Process{roomID: 91806, serverType: "vanilla", logWriter: &writer}
	long := ": " + strings.Repeat("中", 30000) + "x"
	process.outputWG.Add(1)
	process.readOutput(strings.NewReader(long+"\r\n: alice已离开。\n"+strings.Repeat("A", maxCapturedLineBytes)+"\nend"), "STDOUT")

	lines := strings.Split(strings.TrimSuffix(writer.String(), "\n"), "\n")
	var pieces []string
	for _, line := range lines {
		if !strings.HasPrefix(line, "[STDOUT+] ") {
			break
		}
		piece := strings.TrimPrefix(line, "[STDOUT+] ")
		if len(piece) > maxCapturedLineBytes || !utf8.ValidString(piece) {
			t.Fatalf("piece of %d bytes (valid UTF-8 %v), want at most %d bytes cut between characters", len(piece), utf8.ValidString(piece), maxCapturedLineBytes)
		}
		pieces = append(pieces, piece)
	}
	if len(pieces) < 2 || strings.Join(pieces, "") != strings.TrimPrefix(long, ": ") {
		t.Fatalf("the over-long line came out as %d pieces that do not rebuild it", len(pieces))
	}
	rest := lines[len(pieces):]
	want := []string{"[STDOUT] alice已离开。", "[STDOUT] " + strings.Repeat("A", maxCapturedLineBytes), "[STDOUT] end"}
	if strings.Join(rest, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines after the over-long one = %.200q, want %.200q", rest, want)
	}
}

// When reading fails, the rest of the pipe is still drained, so the child
// never blocks on a full pipe.
func TestLegacyOutputReaderDrainsThePipeAfterAReadError(t *testing.T) {
	reader := &failingThenDataReader{data: []byte(strings.Repeat("x\n", 1000))}
	process := &Process{roomID: 91807, logWriter: io.Discard}
	process.outputWG.Add(1)
	process.readOutput(reader, "STDOUT")
	if reader.reads < 2 {
		t.Fatalf("the reader stopped after the error without draining (reads=%d)", reader.reads)
	}
}

// failingThenDataReader fails its first read; later reads return data, once.
type failingThenDataReader struct {
	data  []byte
	reads int
}

func (r *failingThenDataReader) Read(p []byte) (int, error) {
	r.reads++
	if r.reads == 1 {
		return 0, errors.New("read |0: input/output error")
	}
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

// The admin-token detection signal only fires for Whole lines.
func TestAdminTokenDetectionIgnoresPartLines(t *testing.T) {
	var writer bytes.Buffer
	process := &Process{roomID: 91805, serverType: "tshock", logWriter: &writer}
	output := captureLogOutput(t, func() {
		process.handleCapturedLine("STDOUT", OutputLinePart, []byte("bob: /setup 123456"), time.Now())
		process.handleCapturedLine("STDOUT", OutputLineUncertain, []byte("/setup 123456"), time.Now())
	})
	if strings.Contains(output, "管理员令牌") {
		t.Fatalf("token detection fired for a Part/Uncertain line: %q", output)
	}
	output = captureLogOutput(t, func() {
		process.handleCapturedLine("STDOUT", OutputLineWhole, []byte("To setup the server, join the game and type /setup 123456"), time.Now())
	})
	if !strings.Contains(output, "管理员令牌") {
		t.Fatalf("token detection did not fire for a Whole line: %q", output)
	}
}

// Test case 24: the child never inherits the variable that makes .NET write
// ANSI colours into redirected output.
func TestStartProcessScrubsDotnetAnsiRedirection(t *testing.T) {
	t.Setenv(dotnetAnsiRedirectionEnv, "1")
	t.Setenv("GO_PROCESS_CAPTURE_INHERITED", "kept")
	environment := processChildEnvironment(map[string]string{dotnetAnsiRedirectionEnv: "true", "EXTRA": "x"})
	var sawInherited, sawExtra bool
	for _, entry := range environment {
		if strings.HasPrefix(strings.ToUpper(entry), dotnetAnsiRedirectionEnv+"=") {
			t.Fatalf("child environment holds %q", entry)
		}
		sawInherited = sawInherited || entry == "GO_PROCESS_CAPTURE_INHERITED=kept"
		sawExtra = sawExtra || entry == "EXTRA=x"
	}
	if !sawInherited || !sawExtra {
		t.Fatalf("child environment lost the panel's own (%v) or the room's (%v) variables", sawInherited, sawExtra)
	}

	process, logPath := startCaptureHelper(t, 91806, "tmodloader", map[string]string{
		"GO_WANT_PROCESS_CAPTURE_HELPER": "env",
		dotnetAnsiRedirectionEnv:         "1",
	})
	if content := waitForCapturedLog(t, process, logPath); content != "[STDOUT] ansi-redirection=absent\n" {
		t.Fatalf("log=%q, want the variable absent in the child", content)
	}
	// Without room variables the environment is still built and scrubbed.
	process, logPath = startCaptureHelper(t, 91806, "tmodloader", nil)
	_ = waitForCapturedLog(t, process, logPath)
	if process.cmd.Env == nil {
		t.Fatal("child inherited the panel environment unfiltered")
	}
	for _, entry := range process.cmd.Env {
		if strings.HasPrefix(entry, dotnetAnsiRedirectionEnv+"=") {
			t.Fatalf("child environment holds %q", entry)
		}
	}
}

// Test case 23: when packet pipes cannot be created, capture falls back to
// the byte-stream reader: "[STDOUT] " lines, one leading ": " dropped, a
// capture=legacy warning.
func TestStartProcessFallsBackToLegacyCapture(t *testing.T) {
	previous := newPacketPipeFunc
	newPacketPipeFunc = func() (*os.File, *os.File, error) { return nil, nil, errors.New("pipe2: invalid argument") }
	t.Cleanup(func() { newPacketPipeFunc = previous })

	var process *Process
	var logPath string
	output := captureLogOutput(t, func() {
		process, logPath = startCaptureHelper(t, 91807, "vanilla", map[string]string{
			"GO_WANT_PROCESS_CAPTURE_HELPER": "writes",
			"GO_PROCESS_CAPTURE_STDOUT":      encodeCaptureWrites(": x\n", "<bob> hi\nzed已加入。\n"),
		})
	})
	if !strings.Contains(output, "capture=legacy") || !strings.Contains(output, "pipe2: invalid argument") {
		t.Fatalf("panel log=%q, want a capture=legacy warning naming the cause", output)
	}
	if got := process.CaptureTrust(); got != CaptureTrustLegacy {
		t.Fatalf("trust=%s, want legacy", got)
	}
	content := waitForCapturedLog(t, process, logPath)
	if want := "[STDOUT] x\n[STDOUT] <bob> hi\n[STDOUT] zed已加入。\n"; content != want {
		t.Fatalf("log=%q, want %q", content, want)
	}
}

// Test case 25 (J1): lines stay in the journal until the monitor releases
// them; a released line reports the oldest remembered arrival.
func TestReleasedLogLinesReportAnUpperBound(t *testing.T) {
	var writer bytes.Buffer
	process := &Process{roomID: 91808, logWriter: &writer, logStartOffsetKnown: true}
	base := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	var ends []int64
	var offset int64
	for index := 0; index < 5; index++ {
		line := "line " + strconv.Itoa(index)
		process.writeOutputLine("STDOUT", OutputLineWhole, line, base.Add(time.Duration(index)*time.Second))
		offset += int64(len("[STDOUT] " + line + "\n"))
		ends = append(ends, offset)
	}

	process.ReleaseLogLinesThrough(ends[1])
	process.logArrivals.mu.Lock()
	kept := len(process.logArrivals.entries)
	process.logArrivals.mu.Unlock()
	if kept != 3 {
		t.Fatalf("journal keeps %d entries after releasing two of five", kept)
	}
	for index, want := range []time.Time{base.Add(2 * time.Second), base.Add(2 * time.Second), base.Add(2 * time.Second), base.Add(3 * time.Second), base.Add(4 * time.Second)} {
		if at, known := process.LogLineArrival(ends[index]); !known || !at.Equal(want) {
			t.Fatalf("line %d arrival=%s/%v, want %s", index, at, known, want)
		}
	}
	if at, known := process.LogLineArrival(ends[4] + 1); known {
		t.Fatalf("offset past the last line reported %s", at)
	}

	// Releasing everything keeps the newest released arrival as the bound.
	process.ReleaseLogLinesThrough(ends[4])
	if at, known := process.LogLineArrival(ends[2]); !known || !at.Equal(base.Add(4*time.Second)) {
		t.Fatalf("released line arrival with an empty journal=%s/%v, want %s", at, known, base.Add(4*time.Second))
	}
	if at, known := process.LogLineArrival(0); known {
		t.Fatalf("start of the log reported %s", at)
	}
	// Releasing an older offset again changes nothing.
	process.ReleaseLogLinesThrough(ends[0])
	if at, known := process.LogLineArrival(ends[4]); !known || !at.Equal(base.Add(4*time.Second)) {
		t.Fatalf("newest released line arrival=%s/%v", at, known)
	}
}

func TestProcessExitForTestAnswersLineArrivals(t *testing.T) {
	at := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	exit := NewProcessExitForTest(ProcessIdentity{PID: 7, Generation: 3}, at.Add(time.Minute), map[int64]time.Time{40: at, 90: at.Add(time.Second)})
	if got, known := exit.LogLineArrival(90); !known || !got.Equal(at.Add(time.Second)) {
		t.Fatalf("arrival=%s/%v", got, known)
	}
	if _, known := exit.LogLineArrival(41); known {
		t.Fatal("offset that is not a line end reported an arrival")
	}
	if _, known := (ProcessExit{}).LogLineArrival(40); known {
		t.Fatal("exit record without a journal reported an arrival")
	}
}

// Test case 26 (J2): a leave line printed 1.5 s before the child exits is
// dated by its arrival through the exit record, and the BOM-only stderr
// fragment flushed at exit writes nothing, so the log's mtime stays at the
// leave line.
func TestExitRecordDatesUnreadLinesByArrival(t *testing.T) {
	markFile := filepath.Join(t.TempDir(), "printed-at")
	process, logPath := startCaptureHelper(t, 91809, "vanilla", map[string]string{
		"GO_WANT_PROCESS_CAPTURE_HELPER": "leave-then-bom",
		"GO_PROCESS_CAPTURE_MARK_FILE":   markFile,
	})
	content := waitForCapturedLog(t, process, logPath)
	leaveLine := "[STDOUT] 玩家甲已离开。\n"
	if content != leaveLine {
		t.Fatalf("log=%q, want only %q (no [STDERR] fragment)", content, leaveLine)
	}
	rawPrinted, err := os.ReadFile(markFile)
	if err != nil {
		t.Fatalf("read print time: %v", err)
	}
	printedNanos, err := strconv.ParseInt(string(rawPrinted), 10, 64)
	if err != nil {
		t.Fatalf("parse print time %q: %v", rawPrinted, err)
	}
	printedAt := time.Unix(0, printedNanos)

	exit, recorded := LastProcessExit(91809)
	if !recorded || exit.Identity != process.Identity() {
		t.Fatalf("exit record=%+v/%v, want the helper's", exit, recorded)
	}
	arrivedAt, known := exit.LogLineArrival(int64(len(leaveLine)))
	if !known {
		t.Fatal("exit record has no arrival for the leave line")
	}
	if gap := arrivedAt.Sub(printedAt); gap < -50*time.Millisecond || gap > 200*time.Millisecond {
		t.Fatalf("leave arrived %s after it was printed, want within 200 ms", gap)
	}
	if !arrivedAt.Before(exit.ExitedAt.Add(-time.Second)) {
		t.Fatalf("leave arrival %s is not at least 1 s before the exit %s", arrivedAt, exit.ExitedAt)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat log: %v", err)
	}
	if info.ModTime().After(arrivedAt.Add(500*time.Millisecond)) || !info.ModTime().Before(exit.ExitedAt.Add(-time.Second)) {
		t.Fatalf("log mtime %s moved past the leave line (arrival %s, exit %s)", info.ModTime(), arrivedAt, exit.ExitedAt)
	}
}

// Test case 27 (J3): the next generation's start clears the exit record and
// with it the old journal.
func TestNextStartClearsExitRecordAndJournal(t *testing.T) {
	process, logPath := startCaptureHelper(t, 91810, "vanilla", map[string]string{
		"GO_WANT_PROCESS_CAPTURE_HELPER": "writes",
		"GO_PROCESS_CAPTURE_STDOUT":      encodeCaptureWrites("玩家甲已离开。\n"),
	})
	content := waitForCapturedLog(t, process, logPath)
	exit, recorded := LastProcessExit(91810)
	if !recorded {
		t.Fatal("no exit record")
	}
	if _, known := exit.LogLineArrival(int64(len(content))); !known {
		t.Fatalf("exit record does not know the arrival of %q", content)
	}
	// Start the next generation directly: startCaptureHelper would forget
	// the record itself.
	next, err := StartProcess(91810, os.Args[0], []string{"-test.run=^TestProcessCaptureHelper$", "--"}, "",
		map[string]string{"GO_WANT_PROCESS_CAPTURE_HELPER": "writes"}, ioDiscardForProcessTest{}, "vanilla")
	if err != nil {
		t.Fatalf("start next generation: %v", err)
	}
	cleanupProcessForLifecycleTest(t, 91810, next)
	if next.Generation() <= process.Generation() {
		t.Fatalf("next generation=%d, want after %d", next.Generation(), process.Generation())
	}
	if stale, recorded := LastProcessExit(91810); recorded {
		t.Fatalf("exit record %+v survived the start of generation %d", stale.Identity, next.Generation())
	}
}

func TestRoomLogLinesAreDisplayedWithoutClassMarkers(t *testing.T) {
	for raw, want := range map[string]string{
		"[STDOUT] zed已加入。":           "[STDOUT] zed已加入。",
		"[STDOUT+] <bob> hi":         "[STDOUT] <bob> hi",
		"[STDOUT?] zed已加入。":          "[STDOUT] zed已加入。",
		"[STDERR+] at Terraria.Main": "[STDERR] at Terraria.Main",
		"[STDERR?] x":                "[STDERR] x",
		"[STDERR] x":                 "[STDERR] x",
		"[STDOUT+]x":                 "[STDOUT+]x",
		"x [STDOUT+] y":              "x [STDOUT+] y",
		"":                           "",
	} {
		if got := DisplayRoomLogLine(raw); got != want {
			t.Fatalf("DisplayRoomLogLine(%q)=%q, want %q", raw, got, want)
		}
	}
	text := "[STDOUT] a\n[STDOUT+] b\r\n[STDERR?] c\n[STDOUT?] [STDOUT+] d"
	if got, want := DisplayRoomLogText(text), "[STDOUT] a\n[STDOUT] b\r\n[STDERR] c\n[STDOUT] [STDOUT+] d"; got != want {
		t.Fatalf("DisplayRoomLogText=%q, want %q", got, want)
	}
}
