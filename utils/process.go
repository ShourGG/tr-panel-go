package utils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"terraria-panel/models"
)

// Process command errors are exported so API callers can distinguish a
// retryable transport timeout/cancellation from a stale process identity or a
// permanently unavailable command channel.  The concrete error also carries
// the PID/generation that was observed at the write boundary.
var (
	ErrProcessNotRunning              = errors.New("process is not running")
	ErrProcessGenerationMismatch      = errors.New("process generation mismatch")
	ErrProcessCommandTimeout          = errors.New("process command write timed out")
	ErrProcessCommandCanceled         = errors.New("process command write canceled")
	ErrProcessCommandTransportClosed  = errors.New("process command transport unavailable")
	ErrProcessCommandInvalid          = errors.New("process command contains an invalid separator")
	ErrProcessCommandShortWrite       = errors.New("process command short write")
	ErrProcessCommandTransportStuck   = errors.New("process command transport did not stop after cancellation")
	ErrProcessCommandOutcomeUnknown   = errors.New("process command outcome is unknown")
	ErrProcessRegistryIdentityChanged = errors.New("process registry identity changed")
	ErrProcessGenerationExhausted     = errors.New("process generation exhausted")
)

// adminTokenOutputPattern is only used as a redacted detection signal. The
// API-side generation-bound watcher reads the original room log and persists
// the command after re-checking the process identity. Process output readers
// must never append the token (or a token marker containing it) back into the
// same log, otherwise the secret is duplicated and can be re-consumed by an
// older watcher.
var adminTokenOutputPattern = regexp.MustCompile(`(?i)/(?:setup|auth)\s+\d+`)

// Short aliases keep the transport vocabulary convenient for callers that do
// not need the Process prefix.  They intentionally point at the same sentinel
// values, so errors.Is works with either spelling.
var (
	ErrCommandTimeout  = ErrProcessCommandTimeout
	ErrCommandCanceled = ErrProcessCommandCanceled
)

type ProcessCommandError struct {
	PID        int
	Generation uint64
	Written    int
	Cause      error
}

func (e *ProcessCommandError) Error() string {
	if e == nil {
		return "process command failed"
	}
	if e.Cause == nil {
		return fmt.Sprintf("process command failed (pid=%d generation=%d)", e.PID, e.Generation)
	}
	return fmt.Sprintf("process command failed (pid=%d generation=%d, written=%d): %v", e.PID, e.Generation, e.Written, e.Cause)
}

func (e *ProcessCommandError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

type ProcessIdentity struct {
	PID        int
	Generation uint64
}

// processTransportState is separate from Process.mu because a caller may
// still be blocked inside an arbitrary io.Writer implementation after the
// command context has expired.  The state lets the caller poison the
// transport and make close/deadline operations one-shot without racing a
// second command against the late goroutine.
type processTransportState struct {
	mu               sync.Mutex
	poisoned         bool
	closeStarted     bool
	closeDone        chan struct{}
	closeErr         error
	deadlineInFlight bool
	writeInFlight    int
}

type Process struct {
	cmd        *exec.Cmd
	pid        int
	generation uint64
	stdin      io.WriteCloser
	ptyFile    *os.File
	usePTY     bool
	serverType string
	roomID     int
	// logStartOffset is captured before the child is started. When a runtime
	// reuses an append-only log path, consumers can use this boundary to
	// separate the new process generation from the old tail.
	logStartOffset      int64
	logStartOffsetKnown bool
	logArrivals         logArrivalJournal
	// capture is how stdout/stderr are captured and whether the class
	// markers of the captured lines can be trusted (CaptureTrust).
	capture processCaptureState
	// commandLease prevents a stopped process from being replaced in the
	// registry while a command write is still in flight.  A replacement takes
	// the write side; command sends take the read side for their full bounded
	// write lifetime.
	commandLease           sync.RWMutex
	mu                     sync.Mutex
	commandTransportClosed bool
	transport              processTransportState
	logWriter              io.Writer
	outputBuffer           []string
	bufferMu               sync.RWMutex
	maxBufferLines         int
	outputWG               sync.WaitGroup
	outputClosers          []io.Closer
	waitDone               chan struct{}
	closeLogOnce           sync.Once
}

func processLogStartOffset(logWriter io.Writer) (int64, bool) {
	file, ok := logWriter.(*os.File)
	if !ok || file == nil {
		return 0, false
	}
	info, err := file.Stat()
	if err != nil || info == nil || !info.Mode().IsRegular() || info.Size() < 0 {
		return 0, false
	}
	return info.Size(), true
}

var (
	processes          = make(map[int]*Process)
	processGenerations = make(map[int]uint64)
	processExits       = make(map[int]ProcessExit)
	processMu          sync.RWMutex
)

// ProcessExit is the reaper's record of when a room process exited. Unlike
// the registry entry, which Stop removes, it is kept until the next
// generation of the same room starts, so player-session cleanup that runs
// later (a lifecycle call or a runtime sync long after a crash) can close the
// sessions at the real exit time instead of the time the exit was noticed.
type ProcessExit struct {
	Identity ProcessIdentity
	ExitedAt time.Time
	// lineArrivals is the exited process's arrival journal; see
	// ProcessExit.LogLineArrival.
	lineArrivals *logArrivalJournal
}

// LastProcessExit returns the exit record of the room's most recent process
// generation started by this panel instance, if that process has exited.
func LastProcessExit(roomID int) (ProcessExit, bool) {
	processMu.RLock()
	defer processMu.RUnlock()
	exit, exists := processExits[roomID]
	return exit, exists
}

// ResetProcessExitsForTest drops every exit record. The panel never calls it.
// Records are keyed only by room ID and every test database hands out room
// IDs from 1, while a stopped room row (PID 0) accepts any record as its
// exit evidence. Test fixtures that create a fresh database call this, so a
// room cannot silently take the exit time of another test's child process.
func ResetProcessExitsForTest() {
	processMu.Lock()
	defer processMu.Unlock()
	processExits = make(map[int]ProcessExit)
}

func (p *Process) recordExit(exitedAt time.Time) {
	if p == nil || p.roomID <= 0 {
		return
	}
	processMu.Lock()
	defer processMu.Unlock()
	// A newer generation can only start after this reaper closes waitDone, and
	// its start clears the room's record. Never let an older generation
	// overwrite evidence that belongs to a newer one.
	if previous, exists := processExits[p.roomID]; exists && previous.Identity.Generation > p.generation {
		return
	}
	processExits[p.roomID] = ProcessExit{Identity: p.Identity(), ExitedAt: exitedAt, lineArrivals: &p.logArrivals}
}

// tModLoader saves the .wld/.twld pair as part of the `exit` command.  A
// normal small-world shutdown already takes longer than the generic five
// second console grace period, so keep a separate bounded wait before the
// destructive kill fallback is considered.
const tModLoaderGracefulStopTimeout = 60 * time.Second

const ptyOutputDrainTimeout = 2 * time.Second

const (
	defaultProcessCommandTimeout     = 5 * time.Second
	processCommandLockPollInterval   = 5 * time.Millisecond
	processCommandCancelDrainTimeout = 1 * time.Second
	processCommandCloseTimeout       = 1 * time.Second
	// A sender may consume its five-second deadline and the bounded
	// cancellation drain before releasing the shared lease. Stop waits a small
	// additional margin so a normal sender/stop race does not report a false
	// shutdown failure.
	processStopLeaseTimeout = defaultProcessCommandTimeout + processCommandCancelDrainTimeout + 2*time.Second
)

func (state *processTransportState) isPoisoned() bool {
	if state == nil {
		return false
	}
	state.mu.Lock()
	poisoned := state.poisoned
	state.mu.Unlock()
	return poisoned
}

func (state *processTransportState) poison() {
	if state == nil {
		return
	}
	state.mu.Lock()
	state.poisoned = true
	state.mu.Unlock()
}

func (state *processTransportState) beginWrite() bool {
	if state == nil {
		return true
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.poisoned {
		return false
	}
	state.writeInFlight++
	return true
}

func (state *processTransportState) endWrite() {
	if state == nil {
		return
	}
	state.mu.Lock()
	if state.writeInFlight > 0 {
		state.writeInFlight--
	}
	state.mu.Unlock()
}

// hasInFlightOperation reports whether code owned by the old transport can
// still run after a bounded command call returned. A dead Process must remain
// as a registry tombstone while this is true; otherwise a replacement
// generation could be published while a late writer, deadline setter, or
// closer still owns the previous transport.
func (state *processTransportState) hasInFlightOperation() bool {
	if state == nil {
		return false
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.writeInFlight > 0 || state.deadlineInFlight {
		return true
	}
	if !state.closeStarted || state.closeDone == nil {
		return false
	}
	select {
	case <-state.closeDone:
		return false
	default:
		return true
	}
}

func callProcessTransportCloser(closeWriter func() error) (err error) {
	if closeWriter == nil {
		return nil
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("process command transport close panicked: %v", recovered)
		}
	}()
	return closeWriter()
}

func callProcessDeadlineSetter(setter writeDeadlineSetter, deadline time.Time) (err error) {
	if setter == nil {
		return nil
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("process command deadline setter panicked: %v", recovered)
		}
	}()
	return setter.SetWriteDeadline(deadline)
}

func callProcessWriter(writer io.Writer, payload []byte) (n int, err error) {
	if writer == nil {
		return 0, ErrProcessCommandTransportClosed
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			// A writer can panic after copying bytes into its underlying stream.
			// Go cannot recover a trustworthy byte count from that path, so a
			// panic is always outcome-unknown even when the named n result is 0.
			err = fmt.Errorf("%w: process command writer panicked: %v", ErrProcessCommandOutcomeUnknown, recovered)
		}
	}()
	return writer.Write(payload)
}

// closeBounded is a process-wide one-shot close.  Once a close is in flight,
// later callers wait for the same operation instead of invoking a custom
// Close method a second time concurrently with its late completion.
func (state *processTransportState) closeBounded(closeWriter func() error) error {
	if state == nil {
		return closeProcessWriterBounded(closeWriter)
	}
	state.mu.Lock()
	state.poisoned = true
	if closeWriter == nil {
		state.mu.Unlock()
		return nil
	}
	if state.closeStarted {
		done := state.closeDone
		state.mu.Unlock()
		return waitProcessTransportClose(done, state)
	}
	state.closeStarted = true
	state.closeDone = make(chan struct{})
	done := state.closeDone
	state.mu.Unlock()

	go func() {
		err := callProcessTransportCloser(closeWriter)
		state.mu.Lock()
		state.closeErr = err
		close(done)
		state.mu.Unlock()
	}()
	return waitProcessTransportClose(done, state)
}

func waitProcessTransportClose(done <-chan struct{}, state *processTransportState) error {
	timer := time.NewTimer(processCommandCloseTimeout)
	defer timer.Stop()
	select {
	case <-done:
		if state == nil {
			return nil
		}
		state.mu.Lock()
		err := state.closeErr
		state.mu.Unlock()
		return err
	case <-timer.C:
		return ErrProcessCommandTransportStuck
	}
}

// setDeadlineBounded serializes deadline setter calls for one transport.  A
// setter that outlives its bounded wait remains quarantined; reset/late calls
// cannot start another setter while the first one is still executing.
func (state *processTransportState) setDeadlineBounded(ctx context.Context, setter writeDeadlineSetter, deadline time.Time) (error, bool) {
	if state == nil {
		return setProcessWriteDeadlineBounded(ctx, setter, deadline)
	}
	if setter == nil {
		return nil, true
	}
	state.mu.Lock()
	if state.poisoned {
		state.mu.Unlock()
		return ErrProcessCommandTransportClosed, false
	}
	if state.deadlineInFlight {
		state.poisoned = true
		state.mu.Unlock()
		return ErrProcessCommandTransportStuck, false
	}
	state.deadlineInFlight = true
	state.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		err := callProcessDeadlineSetter(setter, deadline)
		state.mu.Lock()
		state.deadlineInFlight = false
		state.mu.Unlock()
		done <- err
	}()

	if ctx == nil {
		ctx = context.Background()
	}
	timeout := processCommandCloseTimeout
	if deadline, hasDeadline := ctx.Deadline(); hasDeadline {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	if timeout <= 0 {
		timeout = time.Nanosecond
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err, true
	case <-ctx.Done():
		state.poison()
		return ctx.Err(), false
	case <-timer.C:
		state.poison()
		if err := ctx.Err(); err != nil {
			return err, false
		}
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			return context.DeadlineExceeded, false
		}
		return ErrProcessCommandTransportStuck, false
	}
}

func nextProcessGenerationLocked(roomID int) uint64 {
	current := processGenerations[roomID]
	if current >= models.MaxPersistedProcessGeneration {
		// Returning zero is an internal exhaustion marker.  The start lock turns
		// it into ErrProcessGenerationExhausted before any child is launched;
		// allocating past SQLite's signed INTEGER range would otherwise start a
		// process whose identity cannot be written back to the room row.
		return 0
	}
	return current + 1
}

func allocateProcessGenerationLocked(roomID int) (uint64, error) {
	generation := nextProcessGenerationLocked(roomID)
	if generation == 0 {
		return 0, ErrProcessGenerationExhausted
	}
	return generation, nil
}

// SeedProcessGeneration raises the in-memory floor used by the next process
// for a room. The floor is loaded from the persisted room identity before a
// service restart can allocate generation 1 again, so a recycled PID cannot
// accidentally match an old database generation. It never lowers an existing
// floor and is safe to call for a room that has no prior generation.
func SeedProcessGeneration(roomID int, persistedGeneration uint64) {
	if roomID <= 0 || persistedGeneration == 0 {
		return
	}
	if persistedGeneration > models.MaxPersistedProcessGeneration {
		// A malformed or externally supplied value beyond SQLite's range must
		// leave the room permanently fail-closed rather than wrap or lower the
		// monotonic floor.
		persistedGeneration = models.MaxPersistedProcessGeneration
	}
	processMu.Lock()
	if processGenerations[roomID] < persistedGeneration {
		processGenerations[roomID] = persistedGeneration
	}
	processMu.Unlock()
}

// ProcessGenerationFloorForTest reports the room's current in-memory
// generation floor (the next start allocates floor+1). It is read-only and the
// panel never calls it. The floor is process-global, keyed only by room ID,
// and never lowered, while every test database hands out room IDs from 1, so
// tests in other packages that assert exact generations use it to compute
// their expectation relative to the floor left by earlier tests or -count
// iterations.
func ProcessGenerationFloorForTest(roomID int) uint64 {
	processMu.RLock()
	defer processMu.RUnlock()
	return processGenerations[roomID]
}

// lockProcessStart serializes registration and, when replacing a naturally
// exited process, takes that process's command lease before the registry lock.
// This lock order matches command send (lease, then registry) and prevents the
// classic inversion where start held processMu while waiting for an in-flight
// command that itself needed processMu to complete its identity check.
func lockProcessStart(roomID int) (uint64, func(), error) {
	for {
		processMu.Lock()
		previous, exists := processes[roomID]
		if !exists {
			generation, generationErr := allocateProcessGenerationLocked(roomID)
			if generationErr != nil {
				processMu.Unlock()
				return 0, nil, generationErr
			}
			return generation, processMu.Unlock, nil
		}
		if previous.IsRunning() {
			processMu.Unlock()
			return 0, nil, fmt.Errorf("进程已在运行中")
		}
		processMu.Unlock()

		previous.commandLease.Lock()
		processMu.Lock()
		current, stillExists := processes[roomID]
		if stillExists && current == previous {
			if previous.transport.hasInFlightOperation() {
				processMu.Unlock()
				previous.commandLease.Unlock()
				return 0, nil, fmt.Errorf("%w: previous process transport still has a late operation", ErrProcessCommandTransportStuck)
			}
			generation, generationErr := allocateProcessGenerationLocked(roomID)
			if generationErr != nil {
				processMu.Unlock()
				previous.commandLease.Unlock()
				return 0, nil, generationErr
			}
			return generation, func() {
				processMu.Unlock()
				previous.commandLease.Unlock()
			}, nil
		}
		processMu.Unlock()
		previous.commandLease.Unlock()
		// A concurrent starter changed the registry while this goroutine was
		// waiting. Re-read it and either fail on the live generation or lock the
		// newly observed exited generation.
	}
}

func StartProcess(roomID int, command string, args []string, workDir string, envVars map[string]string, logWriter io.Writer, serverType string) (*Process, error) {
	generation, unlockStart, err := lockProcessStart(roomID)
	if err != nil {
		return nil, err
	}
	defer unlockStart()
	cmd := exec.Command(command, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	// Always an explicit environment, so the variables that would put
	// terminal control sequences into the captured output can be removed.
	cmd.Env = processChildEnvironment(envVars)
	logStartOffset, logStartOffsetKnown := processLogStartOffset(logWriter)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 stdin 管道失败: %v", err)
	}
	capture, err := prepareProcessOutputCapture(cmd)
	if err != nil {
		stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		capture.abort()
		return nil, err
	}
	untrustedReason := capture.started()
	p := &Process{
		cmd:                 cmd,
		pid:                 cmd.Process.Pid,
		generation:          generation,
		stdin:               stdin,
		usePTY:              false,
		serverType:          serverType,
		roomID:              roomID,
		logStartOffset:      logStartOffset,
		logStartOffsetKnown: logStartOffsetKnown,
		logWriter:           logWriter,
		waitDone:            make(chan struct{}),
		outputClosers:       []io.Closer{capture.stdout, capture.stderr},
	}
	p.capture.mode = capture.mode
	p.capture.untrustedReason = untrustedReason
	p.logProcessCaptureMode(capture.legacyReason)
	p.outputWG.Add(2)
	if capture.mode == processCapturePacket {
		go p.readFramedOutput(capture.stdout, "STDOUT")
		go p.readFramedOutput(capture.stderr, "STDERR")
	} else {
		go p.readOutput(capture.stdout, "STDOUT")
		go p.readOutput(capture.stderr, "STDERR")
	}
	go p.reap()
	processGenerations[roomID] = generation
	processes[roomID] = p
	delete(processExits, roomID)
	return p, nil
}
func StartProcessWithPTY(roomID int, command string, args []string, workDir string, envVars map[string]string, logWriter io.Writer, serverType string) (*Process, error) {
	generation, unlockStart, err := lockProcessStart(roomID)
	if err != nil {
		return nil, err
	}
	defer unlockStart()
	cmd := exec.Command(command, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	if len(envVars) > 0 {
		cmd.Env = os.Environ()
		for k, v := range envVars {
			cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
		}
	}
	logStartOffset, logStartOffsetKnown := processLogStartOffset(logWriter)
	ptyFile, err := pty.Start(cmd)
	if err != nil {
		return nil, fmt.Errorf("创建 PTY 失败: %v", err)
	}
	p := &Process{
		cmd:                 cmd,
		pid:                 cmd.Process.Pid,
		generation:          generation,
		ptyFile:             ptyFile,
		usePTY:              true,
		serverType:          serverType,
		roomID:              roomID,
		logStartOffset:      logStartOffset,
		logStartOffsetKnown: logStartOffsetKnown,
		logWriter:           logWriter,
		outputBuffer:        make([]string, 0, 1000),
		maxBufferLines:      1000,
		waitDone:            make(chan struct{}),
	}
	p.outputWG.Add(1)
	go p.readPTYOutput()
	go p.reap()
	processGenerations[roomID] = generation
	processes[roomID] = p
	delete(processExits, roomID)
	log.Printf("[INFO] 进程启动成功 (PTY模式) - PID: %d, Room: %d, Type: %s", p.pid, roomID, serverType)
	return p, nil
}
func (p *Process) readPTYOutput() {
	defer p.outputWG.Done()
	buf := make([]byte, 1024)
	for {
		n, err := p.ptyFile.Read(buf)
		if err != nil {
			if err != io.EOF && !errors.Is(err, os.ErrClosed) && !errors.Is(err, syscall.EIO) {
				log.Printf("[ERROR] PTY 读取错误: %v", err)
			}
			break
		}
		if n > 0 {
			output := string(buf[:n])
			p.addToBuffer(output)
			if p.logWriter != nil {
				fmt.Fprint(p.logWriter, output)
				if f, ok := p.logWriter.(*os.File); ok {
					f.Sync()
				}
			}
			if p.roomID == 0 {
				filtered := filterANSIEscapeSequences(output)
				if filtered != "" {
					BroadcastPluginServerLog(filtered)
				}
			}
			if p.serverType == "tshock" && adminTokenOutputPattern.MatchString(output) {
				p.captureAdminToken(output)
			}
		}
	}
}

var BroadcastPluginServerLog func(string) = func(msg string) {
}

func (p *Process) addToBuffer(output string) {
	p.bufferMu.Lock()
	defer p.bufferMu.Unlock()
	filtered := filterANSIEscapeSequences(output)
	if filtered == "" {
		return
	}
	p.outputBuffer = append(p.outputBuffer, filtered)
	if len(p.outputBuffer) > p.maxBufferLines {
		p.outputBuffer = p.outputBuffer[len(p.outputBuffer)-p.maxBufferLines:]
	}
}
func filterANSIEscapeSequences(output string) string {
	output = regexp.MustCompile(`\x1b\][^\x07\x1b\n]*(\x07|\x1b\\)?`).ReplaceAllString(output, "")
	output = regexp.MustCompile(`\x1b\[[0-9;]*[HJKsu]`).ReplaceAllString(output, "")
	output = regexp.MustCompile(`\x1b\[[0-9;]*[ABCDEFGSTf]`).ReplaceAllString(output, "")
	output = strings.ReplaceAll(output, "\r\n", "\n")
	output = strings.ReplaceAll(output, "\r", "")
	return output
}
func (p *Process) GetOutputBuffer() string {
	p.bufferMu.RLock()
	defer p.bufferMu.RUnlock()
	return strings.Join(p.outputBuffer, "")
}

// reap is the only goroutine allowed to call exec.Cmd.Wait. Letting each
// caller wait independently races with Stop and leaves quickly failed Unix
// children as zombies, for which signal 0 can still look alive.
func (p *Process) reap() {
	if p == nil || p.cmd == nil {
		return
	}
	// Mark the command channel unusable as soon as Wait observes process exit.
	// This is intentionally independent of Process.mu: Stop may be waiting on
	// waitDone while holding that mutex, and a reaper that tried to acquire it
	// here would deadlock shutdown. The transport state is the synchronized
	// source of truth for late writers.
	var drained bool
	if p.usePTY {
		// PTY readers do not reliably observe EOF until the child has been
		// reaped and the master side is closed (notably with ConPTY on
		// Windows). Waiting for the reader first can therefore deadlock the
		// only reaper forever. The PTY is owned by Process, so closing it after
		// Wait is also what releases a blocked read without truncating a live
		// child's output.
		_ = p.cmd.Wait()
		exitedAt := time.Now()
		p.transport.poison()
		p.recordExit(exitedAt)
		drained = p.drainPTYOutput()
	} else {
		// The output pipes must be drained concurrently with Wait. Waiting
		// for readers first can deadlock when a descendant inherits a pipe and
		// keeps it open after the direct child exits. The readers see EOF once
		// every write end is closed (Cmd.Wait also closes the read ends of
		// legacy StdoutPipe/StderrPipe capture); drainOutputPipes then joins
		// the readers before the process-owned log writer is closed, and
		// closes the read ends itself when a descendant keeps them open.
		_ = p.cmd.Wait()
		exitedAt := time.Now()
		p.transport.poison()
		p.recordExit(exitedAt)
		// Stdin is process-owned too. Closing it after Wait releases a custom
		// late writer, while the one-shot transport state prevents a second
		// Close from Stop or a cancellation path.
		if p.stdin != nil {
			_ = p.transport.closeBounded(p.stdin.Close)
		}
		drained = p.drainOutputPipes()
	}
	if drained {
		p.closeLogWriter()
	} else {
		// A descendant can keep an output handle open beyond the bounded drain.
		// Do not close the log writer while a reader can still write to it;
		// finish ownership asynchronously when the readers finally leave.
		go func() {
			p.outputWG.Wait()
			p.closeLogWriter()
		}()
	}
	close(p.waitDone)
}

func (p *Process) drainOutputPipes() bool {
	drained := make(chan struct{})
	go func() {
		p.outputWG.Wait()
		close(drained)
	}()
	timer := time.NewTimer(ptyOutputDrainTimeout)
	defer timer.Stop()
	select {
	case <-drained:
		return true
	case <-timer.C:
		// Cmd.Wait normally closes these pipes. Keep a bounded fallback for a
		// platform-specific reader that remains blocked after the child was
		// reaped; the handles belong to this Process and are safe to close here.
		for _, closer := range p.outputClosers {
			if closer != nil {
				_ = closer.Close()
			}
		}
		fallback := time.NewTimer(processCommandCloseTimeout)
		defer fallback.Stop()
		select {
		case <-drained:
			return true
		case <-fallback.C:
			log.Printf("[WARN] 进程 %d 输出管道未在有界窗口内关闭", p.pid)
			return false
		}
	}
}

func (p *Process) drainPTYOutput() bool {
	drained := make(chan struct{})
	go func() {
		p.outputWG.Wait()
		close(drained)
	}()
	timer := time.NewTimer(ptyOutputDrainTimeout)
	defer timer.Stop()
	select {
	case <-drained:
		// The child closed its slave side and the reader drained naturally.
		if p.ptyFile != nil {
			_ = p.transport.closeBounded(p.ptyFile.Close)
		}
		return true
	case <-timer.C:
		// A descendant may still hold the slave side open. Closing the owned
		// master is the bounded fallback that releases the blocked reader.
		if p.ptyFile != nil {
			_ = p.transport.closeBounded(p.ptyFile.Close)
		}
		fallback := time.NewTimer(processCommandCloseTimeout)
		defer fallback.Stop()
		select {
		case <-drained:
			return true
		case <-fallback.C:
			log.Printf("[WARN] 进程 %d PTY 输出未在有界窗口内关闭", p.pid)
			return false
		}
	}
}

func (p *Process) closeLogWriter() {
	p.closeLogOnce.Do(func() {
		if p == nil || p.logWriter == nil {
			return
		}
		if file, ok := p.logWriter.(*os.File); ok {
			if file == os.Stdout || file == os.Stderr || file == os.Stdin {
				return
			}
			_ = file.Close()
			return
		}
		if closer, ok := p.logWriter.(io.Closer); ok {
			_ = closer.Close()
		}
	})
}

func (p *Process) waitForExit(timeout time.Duration) bool {
	if p == nil || p.waitDone == nil {
		return false
	}
	if timeout <= 0 {
		select {
		case <-p.waitDone:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.waitDone:
		return true
	case <-timer.C:
		return false
	}
}

func (p *Process) IsRunning() bool {
	if p == nil {
		return false
	}
	if p.cmd == nil || p.cmd.Process == nil {
		return false
	}
	if p.waitDone != nil {
		select {
		case <-p.waitDone:
			return false
		default:
			return true
		}
	}
	err := p.cmd.Process.Signal(syscall.Signal(0))
	return err == nil
}
func (p *Process) GetPID() int {
	if p == nil {
		return 0
	}
	return p.pid
}

func (p *Process) Generation() uint64 {
	if p == nil {
		return 0
	}
	return p.generation
}

// LogStartOffset returns the byte offset that was present in the process log
// immediately before this generation was started. The value is unavailable
// for wrapped or non-file writers, so callers must honor the boolean result.
func (p *Process) LogStartOffset() (int64, bool) {
	if p == nil || !p.logStartOffsetKnown {
		return 0, false
	}
	return p.logStartOffset, true
}

func (p *Process) Identity() ProcessIdentity {
	if p == nil {
		return ProcessIdentity{}
	}
	return ProcessIdentity{PID: p.pid, Generation: p.generation}
}

// IsCurrent reports whether this exact process object is still the registered
// process for its room.  Pointer identity is checked in addition to PID and
// generation because Windows can recycle a PID after a process exits.
func (p *Process) IsCurrent() bool {
	return p != nil && p.isCurrentGeneration(0)
}

func (p *Process) isCurrentGeneration(expectedGeneration uint64) bool {
	if p == nil {
		return false
	}
	processMu.RLock()
	current, exists := processes[p.roomID]
	processMu.RUnlock()
	if !exists || current != p {
		return false
	}
	if expectedGeneration != 0 && p.generation != expectedGeneration {
		return false
	}
	return true
}

func lockProcessLeaseContext(ctx context.Context, lease *sync.RWMutex) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		if lease.TryRLock() {
			return nil
		}
		timer := time.NewTimer(processCommandLockPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func lockProcessLeaseExclusiveContext(ctx context.Context, lease *sync.RWMutex) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		if lease.TryLock() {
			return nil
		}
		timer := time.NewTimer(processCommandLockPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func lockProcessMutexContext(ctx context.Context, mutex *sync.Mutex) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		if mutex.TryLock() {
			return nil
		}
		timer := time.NewTimer(processCommandLockPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func boundedProcessCommandContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, defaultProcessCommandTimeout)
}

func processCommandError(p *Process, cause error, written int) error {
	if cause == nil {
		return nil
	}
	if p == nil {
		return &ProcessCommandError{Cause: cause, Written: written}
	}
	return &ProcessCommandError{
		PID:        p.pid,
		Generation: p.generation,
		Written:    written,
		Cause:      cause,
	}
}

func processCommandContextError(ctx context.Context) error {
	if ctx == nil || ctx.Err() == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.Join(ErrProcessCommandTimeout, context.DeadlineExceeded)
	}
	return errors.Join(ErrProcessCommandCanceled, context.Canceled)
}

// normalizeProcessWriteError preserves the transport error while translating
// an OS-level write deadline into the public command-timeout contract. A
// deadline-aware pipe can report os.ErrDeadlineExceeded before the context
// timer goroutine has published ctx.Err(), so checking only the context loses
// the intended classification on Unix.
func normalizeProcessWriteError(ctx context.Context, err error, deadlineSet bool) error {
	if err == nil || !deadlineSet {
		return err
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return err
	}
	if contextErr := processCommandContextError(ctx); contextErr != nil {
		// A cancellation watcher also interrupts a deadline-aware writer by
		// setting its deadline to now. Preserve the caller's cancellation
		// classification instead of misreporting it as a timeout.
		return errors.Join(ErrProcessCommandOutcomeUnknown, contextErr, err)
	}
	return errors.Join(ErrProcessCommandOutcomeUnknown, ErrProcessCommandTimeout, context.DeadlineExceeded, err)
}

func normalizeProcessCommand(command string) ([]byte, error) {
	if strings.TrimSpace(command) == "" {
		return nil, ErrProcessCommandInvalid
	}
	if strings.ContainsAny(command, "\r\x00") {
		return nil, ErrProcessCommandInvalid
	}
	if strings.Contains(command, "\n") {
		if !strings.HasSuffix(command, "\n") || strings.Count(command, "\n") != 1 {
			return nil, ErrProcessCommandInvalid
		}
		command = strings.TrimSuffix(command, "\n")
		if strings.TrimSpace(command) == "" {
			return nil, ErrProcessCommandInvalid
		}
	}
	return []byte(command + "\n"), nil
}

type processWriteResult struct {
	n   int
	err error
}

type writeDeadlineSetter interface {
	SetWriteDeadline(time.Time) error
}

// setProcessWriteDeadlineBounded calls an optional deadline setter without
// allowing a broken/custom implementation to hold the process mutation lock
// forever.  A setter that does not return in the bounded window poisons the
// command transport; its goroutine may finish later, but the transport is
// never reused by this Process.
func setProcessWriteDeadlineBounded(ctx context.Context, setter writeDeadlineSetter, deadline time.Time) (error, bool) {
	if setter == nil {
		return nil, true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	done := make(chan error, 1)
	go func() {
		done <- callProcessDeadlineSetter(setter, deadline)
	}()
	timeout := processCommandCloseTimeout
	if deadline, hasDeadline := ctx.Deadline(); hasDeadline {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	if timeout <= 0 {
		timeout = time.Nanosecond
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err, true
	case <-ctx.Done():
		return ctx.Err(), false
	case <-timer.C:
		// When the bounded timer was shortened to the caller's deadline, its
		// wake-up can race the context channel. Re-check ctx.Err so an expired
		// request is not mislabeled as a custom transport stall.
		if err := ctx.Err(); err != nil {
			return err, false
		}
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			return context.DeadlineExceeded, false
		}
		return ErrProcessCommandTransportStuck, false
	}
}

// closeProcessWriterBounded prevents a custom transport implementation from
// turning a canceled or failed command into an unbounded lock hold. The close
// goroutine owns the eventual completion; its buffered result means a late
// close cannot block forever trying to report back after the caller has
// returned.
func closeProcessWriterBounded(closeWriter func() error) error {
	if closeWriter == nil {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		done <- callProcessTransportCloser(closeWriter)
	}()
	timer := time.NewTimer(processCommandCloseTimeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return ErrProcessCommandTransportStuck
	}
}

// writeProcessCommand performs a bounded write. A command stream is line
// framed, so a partial write or a write error leaves the transport state
// unknowable. In either case the writer is closed and the caller must poison
// that generation rather than appending another command to a possibly partial
// line.
func (p *Process) writeProcessCommand(ctx context.Context, writer io.Writer, closeWriter func() error, payload []byte) (int, error, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if contextErr := processCommandContextError(ctx); contextErr != nil {
		return 0, contextErr, false
	}
	if writer == nil {
		return 0, ErrProcessCommandTransportClosed, true
	}
	var state *processTransportState
	if p != nil {
		state = &p.transport
		if state.isPoisoned() {
			return 0, ErrProcessCommandTransportClosed, true
		}
	}
	closeTransport := func() error {
		if state != nil {
			return state.closeBounded(closeWriter)
		}
		return closeProcessWriterBounded(closeWriter)
	}
	poisonTransport := func() {
		if state != nil {
			state.poison()
		}
	}

	// SetWriteDeadline is an optimization for *os.File pipes and PTYs. The
	// write still runs in a goroutine because io.Writer does not require a
	// deadline-aware implementation to honor that optional method. Closing the
	// transport on cancellation is the portable escape hatch. Deadline setter
	// calls themselves are bounded as custom implementations are allowed to
	// block.
	var setter writeDeadlineSetter
	deadlineSet := false
	if candidate, ok := writer.(writeDeadlineSetter); ok {
		if deadline, hasDeadline := ctx.Deadline(); hasDeadline {
			setDeadline := setProcessWriteDeadlineBounded
			if state != nil {
				setDeadline = state.setDeadlineBounded
			}
			if err, completed := setDeadline(ctx, candidate, deadline); !completed {
				poisonTransport()
				closeErr := closeTransport()
				return 0, errors.Join(ErrProcessCommandOutcomeUnknown, processCommandContextError(ctx), err, closeErr), true
			} else if err == nil {
				setter = candidate
				deadlineSet = true
			}
		}
	}
	if state != nil && state.isPoisoned() {
		return 0, ErrProcessCommandTransportClosed, true
	}

	resetDeadline := func() error {
		if !deadlineSet {
			return nil
		}
		if state != nil && state.isPoisoned() {
			return ErrProcessCommandTransportClosed
		}
		var err error
		var completed bool
		if state != nil {
			err, completed = state.setDeadlineBounded(context.Background(), setter, time.Time{})
		} else {
			err, completed = setProcessWriteDeadlineBounded(context.Background(), setter, time.Time{})
		}
		if !completed {
			return errors.Join(ErrProcessCommandTransportStuck, err)
		}
		return err
	}
	if state != nil && !state.beginWrite() {
		return 0, ErrProcessCommandTransportClosed, true
	}

	result := make(chan processWriteResult, 1)
	go func() {
		n, err := callProcessWriter(writer, payload)
		if state != nil {
			// Publish the in-flight transition before notifying the caller. This
			// prevents a completed writer from racing resetDeadline or a
			// one-shot close in the caller goroutine.
			state.endWrite()
		}
		result <- processWriteResult{n: n, err: err}
	}()
	select {
	case completed := <-result:
		resetErr := resetDeadline()
		if completed.err == nil {
			if resetErr != nil {
				poisonTransport()
				closeErr := closeTransport()
				return completed.n, errors.Join(ErrProcessCommandOutcomeUnknown, resetErr, closeErr), true
			}
			return completed.n, nil, false
		}
		completed.err = normalizeProcessWriteError(ctx, completed.err, deadlineSet)
		if resetErr != nil {
			completed.err = errors.Join(completed.err, resetErr)
		}
		poisonTransport()
		closeErr := closeTransport()
		if closeErr != nil {
			completed.err = errors.Join(completed.err, closeErr)
		}
		return completed.n, completed.err, true
	case <-ctx.Done():
		// Prefer a write that completed just before cancellation. This avoids
		// closing a healthy transport when the command was fully delivered.
		select {
		case completed := <-result:
			resetErr := resetDeadline()
			if completed.err == nil {
				if resetErr != nil {
					poisonTransport()
					closeErr := closeTransport()
					return completed.n, errors.Join(ErrProcessCommandOutcomeUnknown, processCommandContextError(ctx), resetErr, closeErr), true
				}
				return completed.n, nil, false
			}
			completed.err = normalizeProcessWriteError(ctx, completed.err, deadlineSet)
			if resetErr != nil {
				completed.err = errors.Join(completed.err, resetErr)
			}
			poisonTransport()
			closeErr := closeTransport()
			if closeErr != nil {
				completed.err = errors.Join(completed.err, closeErr)
			}
			return completed.n, completed.err, true
		default:
		}

		poisonTransport()
		closeErr := closeTransport()
		// A close normally releases an anonymous pipe/PTY write immediately.
		// Bound the drain so a broken custom writer cannot hold the room lock
		// forever; the transport remains poisoned in that exceptional case.
		timer := time.NewTimer(processCommandCancelDrainTimeout)
		defer timer.Stop()
		select {
		case completed := <-result:
			resetErr := resetDeadline()
			poisonTransport()
			if completed.err != nil {
				return completed.n, errors.Join(ErrProcessCommandOutcomeUnknown, processCommandContextError(ctx), resetErr, completed.err), true
			}
			return completed.n, errors.Join(ErrProcessCommandOutcomeUnknown, processCommandContextError(ctx), resetErr, closeErr), true
		case <-timer.C:
			resetErr := resetDeadline()
			poisonTransport()
			return 0, errors.Join(ErrProcessCommandOutcomeUnknown, processCommandContextError(ctx), resetErr, ErrProcessCommandTransportStuck), true
		}
	}
}

// writeConsoleCommandLocked is shared by SendCommand and Stop. The caller
// must hold p.mu; commandTransportClosed is deliberately mutated only under
// that lock. Keeping Stop on this path prevents a full stdin pipe from making
// shutdown unbounded or from appending an exit command after a partial save.
func (p *Process) writeConsoleCommandLocked(ctx context.Context, command string) (int, error) {
	if contextErr := processCommandContextError(ctx); contextErr != nil {
		return 0, processCommandError(p, contextErr, 0)
	}
	payload, err := normalizeProcessCommand(command)
	if err != nil {
		return 0, processCommandError(p, err, 0)
	}
	writer, closeWriter, err := p.commandTransportLocked()
	if err != nil {
		return 0, processCommandError(p, err, 0)
	}
	n, writeErr, transportClosed := p.writeProcessCommand(ctx, writer, closeWriter, payload)
	if transportClosed {
		p.commandTransportClosed = true
	}
	if writeErr != nil {
		// A zero-byte write to a pipe that has already been closed is a known
		// transport conflict, even when the OS reports only a platform-specific
		// PathError. Preserve the original error while exposing the stable
		// sentinel used by API callers and the outbox state machine. Partial
		// writes remain outcome-unknown and are intentionally not downgraded.
		if n == 0 && isProcessTransportClosedError(writeErr) {
			writeErr = errors.Join(ErrProcessCommandTransportClosed, writeErr)
		}
		if contextErr := processCommandContextError(ctx); contextErr != nil {
			// If writeProcessCommand returned before invoking the writer (the
			// context was already canceled/expired), zero bytes are a known
			// failure and the transport remains reusable. Only a cancellation
			// that raced an in-flight writer is outcome-unknown; that path closes
			// and poisons the transport and reports transportClosed=true.
			if n == 0 && !transportClosed &&
				(errors.Is(writeErr, ErrProcessCommandCanceled) || errors.Is(writeErr, ErrProcessCommandTimeout)) {
				return n, processCommandError(p, errors.Join(contextErr, writeErr), n)
			}
			return n, processCommandError(p, errors.Join(ErrProcessCommandOutcomeUnknown, contextErr, writeErr), n)
		}
		return n, processCommandError(p, writeErr, n)
	}
	if n != len(payload) {
		// io.Writer is expected to return a non-nil error for a short write,
		// but custom transports occasionally violate that contract. Poison the
		// stream explicitly so a subsequent command cannot join the fragment.
		if !p.commandTransportClosed {
			p.transport.poison()
			closeErr := p.transport.closeBounded(closeWriter)
			p.commandTransportClosed = true
			if closeErr != nil {
				return n, processCommandError(p, errors.Join(ErrProcessCommandShortWrite, closeErr), n)
			}
		}
		return n, processCommandError(p, ErrProcessCommandShortWrite, n)
	}
	return n, nil
}

func (p *Process) writeStopCommandLocked(command string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultProcessCommandTimeout)
	defer cancel()
	return p.writeConsoleCommandLocked(ctx, command)
}

func (p *Process) closeCommandTransportLocked() error {
	if p == nil {
		return nil
	}
	if p.commandTransportClosed {
		p.transport.poison()
		return nil
	}
	p.commandTransportClosed = true
	var closeWriter func() error
	if p.usePTY {
		if p.ptyFile != nil {
			closeWriter = p.ptyFile.Close
		}
	} else if p.stdin != nil {
		closeWriter = p.stdin.Close
	}
	return p.transport.closeBounded(closeWriter)
}

func (p *Process) commandTransportLocked() (io.Writer, func() error, error) {
	if p == nil || p.commandTransportClosed || p.transport.isPoisoned() {
		return nil, nil, ErrProcessCommandTransportClosed
	}
	if p.usePTY {
		if p.ptyFile == nil {
			return nil, nil, ErrProcessCommandTransportClosed
		}
		return p.ptyFile, p.ptyFile.Close, nil
	}
	if p.stdin == nil {
		return nil, nil, ErrProcessCommandTransportClosed
	}
	return p.stdin, p.stdin.Close, nil
}

func (p *Process) sendCommandContext(ctx context.Context, expectedGeneration uint64, command string) error {
	ctx, cancel := boundedProcessCommandContext(ctx)
	defer cancel()
	if err := processCommandContextError(ctx); err != nil {
		return processCommandError(p, err, 0)
	}
	if p == nil {
		return processCommandError(nil, ErrProcessNotRunning, 0)
	}
	if err := lockProcessLeaseContext(ctx, &p.commandLease); err != nil {
		if contextErr := processCommandContextError(ctx); contextErr != nil {
			return processCommandError(p, contextErr, 0)
		}
		return processCommandError(p, err, 0)
	}
	defer p.commandLease.RUnlock()
	if err := lockProcessMutexContext(ctx, &p.mu); err != nil {
		if contextErr := processCommandContextError(ctx); contextErr != nil {
			return processCommandError(p, contextErr, 0)
		}
		return processCommandError(p, err, 0)
	}
	defer p.mu.Unlock()

	if !p.isCurrentGeneration(expectedGeneration) {
		return processCommandError(p, ErrProcessGenerationMismatch, 0)
	}
	if !p.IsRunning() {
		return processCommandError(p, ErrProcessNotRunning, 0)
	}
	n, err := p.writeConsoleCommandLocked(ctx, command)
	if err != nil {
		return err
	}
	if n == 0 {
		return processCommandError(p, ErrProcessGenerationMismatch, n)
	}
	if !p.isCurrentGeneration(expectedGeneration) {
		return processCommandError(p, errors.Join(ErrProcessCommandOutcomeUnknown, ErrProcessGenerationMismatch), n)
	}
	if !p.IsRunning() {
		return processCommandError(p, errors.Join(ErrProcessCommandOutcomeUnknown, ErrProcessNotRunning), n)
	}
	return nil
}

// SendCommandContext writes exactly one console line and returns when the
// caller context is canceled or the bounded default timeout expires.  The
// process registry identity is checked both before and after the write.
func (p *Process) SendCommandContext(ctx context.Context, command string) error {
	return p.sendCommandContext(ctx, 0, command)
}

// SendCommandContextForGeneration is the strict form used by lifecycle-aware
// callers.  A command captured for an old generation is rejected even when a
// PID has been recycled or a new Process object has been installed.
func (p *Process) SendCommandContextForGeneration(ctx context.Context, generation uint64, command string) error {
	if generation == 0 {
		return processCommandError(p, ErrProcessGenerationMismatch, 0)
	}
	return p.sendCommandContext(ctx, generation, command)
}

func (p *Process) SendCommand(command string) error {
	return p.sendCommandContext(context.Background(), 0, command)
}
func (p *Process) Stop() error {
	if p == nil {
		return fmt.Errorf("进程未运行")
	}
	// Keep the lock order identical to SendCommand: command lease first,
	// process mutex second. This excludes new command writers and prevents a
	// replacement from publishing a new generation while shutdown is still
	// using the old transport.
	leaseCtx, leaseCancel := context.WithTimeout(context.Background(), processStopLeaseTimeout)
	defer leaseCancel()
	if err := lockProcessLeaseExclusiveContext(leaseCtx, &p.commandLease); err != nil {
		if contextErr := processCommandContextError(leaseCtx); contextErr != nil {
			return processCommandError(p, contextErr, 0)
		}
		return processCommandError(p, err, 0)
	}
	defer p.commandLease.Unlock()
	return p.stopWithLeaseLocked()
}

// stopWithLeaseLocked performs shutdown while the caller owns the exclusive
// command lease.  The lease is also the registry replacement barrier: a
// naturally exited process cannot be replaced until this method returns.
func (p *Process) stopWithLeaseLocked() error {
	if p == nil {
		return fmt.Errorf("进程未运行")
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd == nil || p.cmd.Process == nil {
		return fmt.Errorf("进程未运行")
	}
	if !p.IsRunning() {
		_ = p.waitForExit(time.Second)
		return nil
	}
	pid := p.cmd.Process.Pid
	fmt.Printf("[INFO] ========== 开始正常关闭进程 ==========\n")
	fmt.Printf("[INFO] 进程 PID: %d\n", pid)
	fmt.Printf("[INFO] 服务器类型: %s\n", p.serverType)
	if p.serverType == "tshock" {
		fmt.Println("[INFO] TShock 服务器使用 SIGTERM 信号正常关闭")
		fmt.Println("[INFO] TShock 会自动保存世界并退出")
		// Keep a PTY open until the child exits so the reaper can drain the
		// final shutdown output. Pipe-based stdin can be closed immediately.
		if !p.usePTY && p.stdin != nil {
			_ = p.closeCommandTransportLocked()
		}
		if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			fmt.Printf("[ERROR] 发送 SIGTERM 信号失败: %v\n", err)
			fmt.Printf("[WARN] 尝试强制关闭进程...\n")
			return p.killAndWait(pid)
		}
		fmt.Println("[INFO] SIGTERM 信号已发送，等待服务器正常退出（10秒）...")
		if p.waitForExit(10 * time.Second) {
			fmt.Printf("[SUCCESS] TShock 服务器已正常退出 (PID: %d)\n", pid)
			return nil
		}
		fmt.Printf("[WARN] 进程 %d 未在10秒内退出，强制关闭 (SIGKILL)\n", pid)
		return p.killAndWait(pid)
	}
	if p.serverType == "tmodloader" {
		// tModLoader's `exit` command performs the final world save itself.
		// Sending `save` first starts a second asynchronous save and the old
		// five-second wait then kills the process while .wld/.twld are still
		// being written.  Send one exit command and give that save a bounded,
		// substantially longer grace period.
		fmt.Println("[INFO] tModLoader 使用 exit 命令执行最终 .wld/.twld 保存")
		written, writeErr := p.writeStopCommandLocked("exit")
		exitSent := writeErr == nil && written == len("exit\n")
		if writeErr != nil {
			fmt.Printf("[ERROR] 发送 tModLoader exit 命令失败: %v\n", writeErr)
		}
		if p.stdin != nil {
			if err := p.closeCommandTransportLocked(); err != nil && !errors.Is(err, os.ErrClosed) {
				fmt.Printf("[WARN] 关闭 tModLoader stdin 管道失败: %v\n", err)
			}
		}
		if !exitSent {
			fmt.Println("[WARN] tModLoader 无可用控制台通道，改用 SIGTERM 请求退出")
			if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
				fmt.Printf("[ERROR] tModLoader SIGTERM 失败: %v\n", err)
				return p.killAndWait(pid)
			}
		}
		fmt.Printf("[INFO] 等待 tModLoader 完成世界保存并退出（%s）...\n", tModLoaderGracefulStopTimeout)
		if p.waitForExit(tModLoaderGracefulStopTimeout) {
			fmt.Printf("[SUCCESS] tModLoader 服务器已正常退出 (PID: %d)\n", pid)
			return nil
		}
		fmt.Printf("[WARN] tModLoader 进程 %d 未在%s内退出，强制关闭 (SIGKILL)\n", pid, tModLoaderGracefulStopTimeout)
		return p.killAndWait(pid)
	}
	if p.stdin != nil || (p.usePTY && p.ptyFile != nil) {
		fmt.Printf("[INFO] stdin 管道状态: 可用\n")
		fmt.Println("[INFO] ========== 第1步：发送 save 命令 ==========")
		n, err := p.writeStopCommandLocked("save")
		if err != nil {
			fmt.Printf("[ERROR] 发送 save 命令失败: %v\n", err)
			fmt.Printf("[ERROR] stdin 管道可能已关闭或损坏\n")
		} else {
			fmt.Printf("[SUCCESS] save 命令已发送 (写入 %d 字节)\n", n)
			fmt.Println("[INFO] 等待 2 秒，让服务器保存世界...")
			time.Sleep(2 * time.Second)
			fmt.Println("[INFO] 等待完成")
		}
		exitCommand := "exit"
		fmt.Printf("[INFO] ========== 第2步：发送 %s 命令 ==========\n", exitCommand)
		n, err = p.writeStopCommandLocked(exitCommand)
		if err != nil {
			fmt.Printf("[ERROR] 发送 %s 命令失败: %v\n", exitCommand, err)
			fmt.Printf("[ERROR] stdin 管道可能已关闭或损坏\n")
		} else {
			fmt.Printf("[SUCCESS] %s 命令已发送 (写入 %d 字节)\n", exitCommand, n)
		}
		fmt.Println("[INFO] ========== 第3步：关闭 stdin 管道 ==========")
		if err := p.closeCommandTransportLocked(); err != nil {
			fmt.Printf("[WARN] 关闭 stdin 管道失败: %v\n", err)
		} else {
			fmt.Println("[SUCCESS] stdin 管道已关闭")
		}
		fmt.Println("[INFO] 等待服务器正常退出（5秒）...")
		if p.waitForExit(5 * time.Second) {
			fmt.Printf("[INFO] 进程 %d 已通过控制台命令正常退出\n", pid)
			return nil
		}
		fmt.Printf("[WARN] 进程 %d 未响应 exit 命令，强制关闭 (SIGKILL)\n", pid)
		return p.killAndWait(pid)
	}
	fmt.Printf("[WARN] 没有 stdin 管道，使用信号关闭进程 %d (SIGTERM)...\n", pid)
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		fmt.Printf("[WARN] SIGTERM失败，强制杀死进程: %v\n", err)
		return p.killAndWait(pid)
	}
	if p.waitForExit(5 * time.Second) {
		fmt.Printf("[INFO] 进程 %d 已正常退出\n", pid)
		return nil
	}
	fmt.Printf("[WARN] 进程 %d 未退出，强制关闭 (SIGKILL)\n", pid)
	return p.killAndWait(pid)
}

func (p *Process) killAndWait(pid int) error {
	if p.IsRunning() {
		if err := p.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			// A child can have exited after IsRunning observed waitDone but
			// before TerminateProcess/Kill runs (Windows commonly reports this
			// as ERROR_ACCESS_DENIED). Give the single reaper a short window to
			// publish the terminal state before treating the kill as failed.
			if p.waitForExit(time.Second) {
				return nil
			}
			return err
		}
	}
	if p.waitForExit(5 * time.Second) {
		fmt.Printf("[SUCCESS] 进程 %d 已强制终止\n", pid)
		return nil
	}
	return fmt.Errorf("进程 %d 无法终止", pid)
}
func GetProcess(roomID int) (*Process, bool) {
	processMu.RLock()
	defer processMu.RUnlock()
	p, exists := processes[roomID]
	return p, exists
}
func GetPluginServerOutputBuffer() string {
	p, exists := GetProcess(0)
	if !exists || p == nil {
		return ""
	}
	return p.GetOutputBuffer()
}
func StopProcess(roomID int) error {
	processMu.RLock()
	p, exists := processes[roomID]
	processMu.RUnlock()
	if !exists {
		return fmt.Errorf("进程不存在")
	}
	if err := p.Stop(); err != nil {
		return err
	}
	processMu.Lock()
	if current, stillExists := processes[roomID]; stillExists && current == p {
		// Keep a dead-process tombstone until every bounded transport callback
		// has actually returned. lockProcessStart will refuse replacement while
		// the tombstone still owns a late operation.
		if !p.transport.hasInFlightOperation() {
			delete(processes, roomID)
		}
	}
	processMu.Unlock()
	return nil
}

// StopProcessForIdentity stops exactly the process generation observed by the
// caller.  It closes the check-to-stop race in room lifecycle handlers: once
// the expected process is found, its command lease is acquired before the
// registry is checked again and shutdown begins.  A replacement generation is
// therefore reported as an identity change instead of being stopped by room
// ID alone.
func StopProcessForIdentity(roomID int, expected ProcessIdentity) error {
	if roomID <= 0 || expected.PID <= 0 || expected.Generation == 0 {
		return ErrProcessRegistryIdentityChanged
	}
	processMu.RLock()
	p, exists := processes[roomID]
	processMu.RUnlock()
	if !exists || p == nil {
		return ErrProcessRegistryIdentityChanged
	}
	if p.Identity() != expected {
		return ErrProcessRegistryIdentityChanged
	}

	leaseCtx, leaseCancel := context.WithTimeout(context.Background(), processStopLeaseTimeout)
	defer leaseCancel()
	if err := lockProcessLeaseExclusiveContext(leaseCtx, &p.commandLease); err != nil {
		if contextErr := processCommandContextError(leaseCtx); contextErr != nil {
			return processCommandError(p, contextErr, 0)
		}
		return processCommandError(p, err, 0)
	}
	defer p.commandLease.Unlock()

	processMu.RLock()
	current, stillExists := processes[roomID]
	identityMatches := stillExists && current == p && current != nil && current.Identity() == expected
	processMu.RUnlock()
	if !identityMatches {
		return ErrProcessRegistryIdentityChanged
	}
	if err := p.stopWithLeaseLocked(); err != nil {
		return err
	}

	processMu.Lock()
	if current, stillExists := processes[roomID]; stillExists && current == p && current.Identity() == expected {
		if !p.transport.hasInFlightOperation() {
			delete(processes, roomID)
		}
	}
	processMu.Unlock()
	return nil
}
func (p *Process) captureAdminToken(line string) {
	if p == nil || !adminTokenOutputPattern.MatchString(line) {
		return
	}
	// Deliberately do not include the matched command in this message. The
	// room-level watcher owns persistence and can redact the value at every
	// logging boundary.
	log.Printf("[INFO] 检测到 TShock 管理员令牌输出 (房间 ID: %d)", p.roomID)
}
