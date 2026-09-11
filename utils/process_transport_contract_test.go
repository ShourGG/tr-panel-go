package utils

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type blockingProcessTransport struct {
	released    chan struct{}
	writeDone   chan struct{}
	releaseOnce sync.Once
}

func newBlockingProcessTransport() *blockingProcessTransport {
	return &blockingProcessTransport{
		released:  make(chan struct{}),
		writeDone: make(chan struct{}),
	}
}

func (w *blockingProcessTransport) Write([]byte) (int, error) {
	<-w.released
	close(w.writeDone)
	return 0, io.ErrClosedPipe
}

func (w *blockingProcessTransport) Close() error {
	w.releaseOnce.Do(func() { close(w.released) })
	return nil
}

type shortProcessTransport struct {
	closed chan struct{}
	once   sync.Once
}

func (w *shortProcessTransport) Write(payload []byte) (int, error) {
	if len(payload) == 0 {
		return 0, nil
	}
	return 1, nil
}

func (w *shortProcessTransport) Close() error {
	w.once.Do(func() { close(w.closed) })
	return nil
}

type errorProcessTransport struct {
	closed chan struct{}
	once   sync.Once
	err    error
}

type blockingCloseProcessTransport struct {
	closeStarted chan struct{}
	release      chan struct{}
	closeDone    chan struct{}
	once         sync.Once
}

type blockingDeadlineProcessTransport struct {
	deadlineCalls chan int
	deadlineBlock chan struct{}
	deadlineCount int
	deadlineMu    sync.Mutex
	closeOnce     sync.Once
	closed        chan struct{}
}

type countingBlockingCloseProcessTransport struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
	once    sync.Once
}

func (w *countingBlockingCloseProcessTransport) Close() error {
	w.calls.Add(1)
	w.once.Do(func() { close(w.started) })
	<-w.release
	return nil
}

type blockingFirstDeadlineProcessTransport struct {
	calls   atomic.Int32
	release chan struct{}
}

func (w *blockingFirstDeadlineProcessTransport) SetWriteDeadline(time.Time) error {
	if w.calls.Add(1) == 1 {
		<-w.release
	}
	return nil
}

type countingProcessTransport struct {
	mu     sync.Mutex
	writes int
}

type panickingProcessTransport struct {
	closed     chan struct{}
	closeOnce  sync.Once
	sideEffect atomic.Int32
}

func (w *panickingProcessTransport) Write([]byte) (int, error) {
	w.sideEffect.Add(1)
	panic("injected writer panic after side effect")
}

func (w *panickingProcessTransport) Close() error {
	w.closeOnce.Do(func() { close(w.closed) })
	return nil
}

type uninterruptibleProcessTransport struct {
	started chan struct{}
	release chan struct{}
	done    chan struct{}
	once    sync.Once
}

func (w *uninterruptibleProcessTransport) Write(payload []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	close(w.done)
	return len(payload), nil
}

func (w *uninterruptibleProcessTransport) Close() error { return nil }

func (w *countingProcessTransport) Write(payload []byte) (int, error) {
	w.mu.Lock()
	w.writes++
	w.mu.Unlock()
	return len(payload), nil
}

func (w *countingProcessTransport) Close() error { return nil }

func (w *countingProcessTransport) writeCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writes
}

type blockingStopTransport struct {
	underlying  io.WriteCloser
	started     chan struct{}
	released    chan struct{}
	startOnce   sync.Once
	releaseOnce sync.Once
}

func (w *blockingStopTransport) Write([]byte) (int, error) {
	w.startOnce.Do(func() { close(w.started) })
	<-w.released
	return 0, io.ErrClosedPipe
}

func (w *blockingStopTransport) Close() error {
	w.releaseOnce.Do(func() { close(w.released) })
	if w.underlying == nil {
		return nil
	}
	return w.underlying.Close()
}

func (w *errorProcessTransport) Write([]byte) (int, error) {
	return 1, w.err
}

func (w *errorProcessTransport) Close() error {
	w.once.Do(func() { close(w.closed) })
	return nil
}

func (w *blockingCloseProcessTransport) Write([]byte) (int, error) {
	return 0, io.ErrClosedPipe
}

func (w *blockingCloseProcessTransport) Close() error {
	w.once.Do(func() { close(w.closeStarted) })
	<-w.release
	close(w.closeDone)
	return nil
}

func (w *blockingDeadlineProcessTransport) Write(payload []byte) (int, error) {
	return len(payload), nil
}

func (w *blockingDeadlineProcessTransport) SetWriteDeadline(time.Time) error {
	w.deadlineMu.Lock()
	w.deadlineCount++
	count := w.deadlineCount
	w.deadlineMu.Unlock()
	select {
	case w.deadlineCalls <- count:
	default:
	}
	if count >= 2 {
		<-w.deadlineBlock
	}
	return nil
}

func (w *blockingDeadlineProcessTransport) Close() error {
	w.closeOnce.Do(func() { close(w.closed) })
	return nil
}

func TestProcessTransportCancellationClosesAndPoisonsLateWriter(t *testing.T) {
	transport := newBlockingProcessTransport()
	process := &Process{pid: 1, generation: 1}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	started := time.Now()
	n, err, closed := process.writeProcessCommand(ctx, transport, transport.Close, []byte("save\n"))
	if !closed {
		t.Fatal("canceled command left the transport reusable")
	}
	if n != 0 {
		t.Fatalf("canceled command wrote %d bytes, want 0", n)
	}
	if !errors.Is(err, ErrProcessCommandOutcomeUnknown) || !errors.Is(err, ErrProcessCommandTimeout) {
		t.Fatalf("canceled command error=%v, want outcome-unknown+timeout", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("canceled command exceeded bounded drain: %s", elapsed)
	}
	select {
	case <-transport.writeDone:
	case <-time.After(time.Second):
		t.Fatal("late writer did not observe transport close")
	}
}

func TestProcessTransportShortWriteClosesBeforeNextCommand(t *testing.T) {
	transport := &shortProcessTransport{closed: make(chan struct{})}
	process := &Process{pid: 2, generation: 1, stdin: transport}

	process.mu.Lock()
	n, err := process.writeConsoleCommandLocked(context.Background(), "save")
	process.mu.Unlock()

	if n != 1 {
		t.Fatalf("short write count=%d, want 1", n)
	}
	if !errors.Is(err, ErrProcessCommandShortWrite) {
		t.Fatalf("short write error=%v, want ErrProcessCommandShortWrite", err)
	}
	if !process.commandTransportClosed {
		t.Fatal("short write did not poison command transport")
	}
	select {
	case <-transport.closed:
	case <-time.After(time.Second):
		t.Fatal("short-write transport was not closed")
	}
	process.mu.Lock()
	_, secondErr := process.writeConsoleCommandLocked(context.Background(), "exit")
	process.mu.Unlock()
	if !errors.Is(secondErr, ErrProcessCommandTransportClosed) {
		t.Fatalf("second command error=%v, want closed transport", secondErr)
	}
}

func TestProcessTransportWriteErrorClosesPartialStream(t *testing.T) {
	sentinel := errors.New("injected partial write")
	transport := &errorProcessTransport{closed: make(chan struct{}), err: sentinel}
	process := &Process{pid: 3, generation: 1, stdin: transport}

	process.mu.Lock()
	n, err := process.writeConsoleCommandLocked(context.Background(), "save")
	process.mu.Unlock()

	if n != 1 {
		t.Fatalf("partial write count=%d, want 1", n)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("write error=%v, want sentinel", err)
	}
	if !process.commandTransportClosed {
		t.Fatal("write error did not poison command transport")
	}
	select {
	case <-transport.closed:
	case <-time.After(time.Second):
		t.Fatal("write-error transport was not closed")
	}
}

func TestProcessTransportWriterPanicAfterSideEffectIsOutcomeUnknown(t *testing.T) {
	transport := &panickingProcessTransport{closed: make(chan struct{})}
	process := &Process{pid: 30, generation: 1, stdin: transport}

	process.mu.Lock()
	n, err := process.writeConsoleCommandLocked(context.Background(), "save")
	process.mu.Unlock()

	if n != 0 {
		t.Fatalf("panicking writer count=%d, want unknown zero report", n)
	}
	if transport.sideEffect.Load() != 1 {
		t.Fatal("panicking writer did not execute its injected side effect")
	}
	if !errors.Is(err, ErrProcessCommandOutcomeUnknown) {
		t.Fatalf("panicking writer error=%v, want outcome-unknown", err)
	}
	if !process.commandTransportClosed || !process.transport.isPoisoned() {
		t.Fatal("panicking writer left command transport reusable")
	}
	select {
	case <-transport.closed:
	case <-time.After(time.Second):
		t.Fatal("panicking writer transport was not closed")
	}
}

func TestProcessReplacementFailsClosedUntilLateTransportOperationFinishes(t *testing.T) {
	const roomID = 97013
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	transport := &uninterruptibleProcessTransport{
		started: make(chan struct{}),
		release: make(chan struct{}),
		done:    make(chan struct{}),
	}
	process := &Process{roomID: roomID, pid: 41, generation: 1, stdin: transport}
	processMu.Lock()
	processes[roomID] = process
	processGenerations[roomID] = process.generation
	processMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	process.commandLease.RLock()
	_, writeErr, closed := process.writeProcessCommand(ctx, transport, transport.Close, []byte("save\n"))
	process.commandLease.RUnlock()
	if !closed || !errors.Is(writeErr, ErrProcessCommandOutcomeUnknown) {
		t.Fatalf("late writer result closed=%v err=%v, want closed outcome-unknown", closed, writeErr)
	}
	select {
	case <-transport.started:
	default:
		t.Fatal("late writer was not started")
	}

	if _, unlock, err := lockProcessStart(roomID); !errors.Is(err, ErrProcessCommandTransportStuck) {
		if unlock != nil {
			unlock()
		}
		t.Fatalf("replacement error=%v, want transport-stuck while writer is late", err)
	}

	close(transport.release)
	select {
	case <-transport.done:
	case <-time.After(time.Second):
		t.Fatal("late writer did not finish after release")
	}
	deadline := time.Now().Add(time.Second)
	for process.transport.hasInFlightOperation() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if process.transport.hasInFlightOperation() {
		t.Fatal("late writer completion was not published to transport state")
	}

	generation, unlock, err := lockProcessStart(roomID)
	if err != nil {
		t.Fatalf("replacement remained blocked after late writer finished: %v", err)
	}
	if unlock == nil {
		t.Fatal("replacement did not return an unlock function")
	}
	unlock()
	if generation != 2 {
		t.Fatalf("replacement generation=%d, want 2", generation)
	}
}

func TestProcessReplacementFailsClosedUntilLateDeadlineSetterFinishes(t *testing.T) {
	const roomID = 97014
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	transport := &blockingFirstDeadlineProcessTransport{release: make(chan struct{})}
	process := &Process{roomID: roomID, pid: 42, generation: 1}
	processMu.Lock()
	processes[roomID] = process
	processGenerations[roomID] = process.generation
	processMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, completed := process.transport.setDeadlineBounded(ctx, transport, time.Now().Add(time.Second)); completed {
		t.Fatal("blocked deadline setter unexpectedly completed")
	}
	if _, unlock, err := lockProcessStart(roomID); !errors.Is(err, ErrProcessCommandTransportStuck) {
		if unlock != nil {
			unlock()
		}
		t.Fatalf("replacement error=%v, want transport-stuck while deadline setter is late", err)
	}

	close(transport.release)
	deadline := time.Now().Add(time.Second)
	for process.transport.hasInFlightOperation() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if process.transport.hasInFlightOperation() {
		t.Fatal("deadline setter remained in flight after release")
	}
	generation, unlock, err := lockProcessStart(roomID)
	if err != nil {
		t.Fatalf("replacement remained blocked after deadline setter finished: %v", err)
	}
	unlock()
	if generation != 2 {
		t.Fatalf("replacement generation=%d, want 2", generation)
	}
}

func TestProcessReplacementFailsClosedUntilLateCloseFinishes(t *testing.T) {
	const roomID = 97015
	removeProcessFixture(roomID)
	t.Cleanup(func() { removeProcessFixture(roomID) })

	transport := &countingBlockingCloseProcessTransport{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	process := &Process{roomID: roomID, pid: 43, generation: 1}
	processMu.Lock()
	processes[roomID] = process
	processGenerations[roomID] = process.generation
	processMu.Unlock()

	if err := process.transport.closeBounded(transport.Close); !errors.Is(err, ErrProcessCommandTransportStuck) {
		t.Fatalf("blocked close error=%v, want transport-stuck", err)
	}
	if _, unlock, err := lockProcessStart(roomID); !errors.Is(err, ErrProcessCommandTransportStuck) {
		if unlock != nil {
			unlock()
		}
		t.Fatalf("replacement error=%v, want transport-stuck while close is late", err)
	}

	close(transport.release)
	deadline := time.Now().Add(time.Second)
	for process.transport.hasInFlightOperation() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if process.transport.hasInFlightOperation() {
		t.Fatal("close remained in flight after release")
	}
	generation, unlock, err := lockProcessStart(roomID)
	if err != nil {
		t.Fatalf("replacement remained blocked after close finished: %v", err)
	}
	unlock()
	if generation != 2 {
		t.Fatalf("replacement generation=%d, want 2", generation)
	}
}

func TestProcessTransportBoundsAStuckCloseAndPoisonsTransport(t *testing.T) {
	transport := &blockingCloseProcessTransport{
		closeStarted: make(chan struct{}),
		release:      make(chan struct{}),
		closeDone:    make(chan struct{}),
	}
	process := &Process{pid: 31, generation: 1, stdin: transport}

	done := make(chan error, 1)
	go func() {
		process.mu.Lock()
		_, err := process.writeConsoleCommandLocked(context.Background(), "save")
		process.mu.Unlock()
		done <- err
	}()
	select {
	case <-transport.closeStarted:
	case <-time.After(time.Second):
		t.Fatal("write-error path did not attempt to close transport")
	}

	select {
	case err := <-done:
		if !errors.Is(err, ErrProcessCommandTransportStuck) {
			t.Fatalf("stuck close error=%v, want ErrProcessCommandTransportStuck", err)
		}
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("stuck close error=%v, lost original write error", err)
		}
	case <-time.After(processCommandCloseTimeout + 500*time.Millisecond):
		t.Fatal("write-error path remained blocked on a custom Close")
	}
	if !process.commandTransportClosed {
		t.Fatal("stuck Close did not poison command transport")
	}
	close(transport.release)
	select {
	case <-transport.closeDone:
	case <-time.After(time.Second):
		t.Fatal("late custom Close did not finish after release")
	}
}

func TestProcessTransportBoundsAStuckDeadlineSetterBeforeWrite(t *testing.T) {
	transport := &blockingDeadlineProcessTransport{
		deadlineCalls: make(chan int, 2),
		deadlineBlock: make(chan struct{}),
		closed:        make(chan struct{}),
	}
	process := &Process{pid: 32, generation: 1}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	started := time.Now()
	_, err, closed := process.writeProcessCommand(ctx, transport, transport.Close, []byte("save\n"))
	if !closed {
		t.Fatal("stuck deadline setter left transport reusable")
	}
	if !errors.Is(err, ErrProcessCommandOutcomeUnknown) {
		t.Fatalf("stuck deadline setter error=%v, want outcome-unknown", err)
	}
	if !errors.Is(err, ErrProcessCommandTimeout) && !errors.Is(err, ErrProcessCommandTransportStuck) {
		t.Fatalf("stuck deadline setter error=%v, want timeout or transport-stuck classification", err)
	}
	if elapsed := time.Since(started); elapsed > processCommandCloseTimeout+500*time.Millisecond {
		t.Fatalf("stuck deadline setter exceeded bounded window: %s", elapsed)
	}
	select {
	case <-transport.closed:
	case <-time.After(time.Second):
		t.Fatal("stuck deadline setter path did not close transport")
	}
	close(transport.deadlineBlock)
}

func TestProcessTransportBoundsDeadlineResetAfterWrite(t *testing.T) {
	transport := &blockingDeadlineProcessTransport{
		deadlineCalls: make(chan int, 2),
		deadlineBlock: make(chan struct{}),
		closed:        make(chan struct{}),
	}
	process := &Process{pid: 33, generation: 1}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	done := make(chan struct{})
	var n int
	var err error
	var closed bool
	go func() {
		n, err, closed = process.writeProcessCommand(ctx, transport, transport.Close, []byte("save\n"))
		close(done)
	}()
	select {
	case call := <-transport.deadlineCalls:
		if call != 1 {
			t.Fatalf("first deadline setter call=%d, want 1", call)
		}
	case <-time.After(time.Second):
		t.Fatal("initial deadline setter was not called")
	}
	select {
	case <-done:
		if n != len("save\n") {
			t.Fatalf("write count=%d, want full payload", n)
		}
		if !closed {
			t.Fatal("stuck deadline reset left transport reusable")
		}
		if !errors.Is(err, ErrProcessCommandOutcomeUnknown) || !errors.Is(err, ErrProcessCommandTransportStuck) {
			t.Fatalf("stuck deadline reset error=%v, want outcome-unknown+transport-stuck", err)
		}
	case <-time.After(processCommandCloseTimeout + 700*time.Millisecond):
		t.Fatal("stuck deadline reset remained unbounded")
	}
	close(transport.deadlineBlock)
}

func TestProcessTransportCloseIsOneShotAfterTimeout(t *testing.T) {
	transport := &countingBlockingCloseProcessTransport{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	state := &processTransportState{}

	firstDone := make(chan error, 1)
	go func() { firstDone <- state.closeBounded(transport.Close) }()
	select {
	case <-transport.started:
	case <-time.After(time.Second):
		t.Fatal("close did not start")
	}
	if err := <-firstDone; !errors.Is(err, ErrProcessCommandTransportStuck) {
		t.Fatalf("first close error=%v, want transport-stuck", err)
	}

	secondDone := make(chan error, 1)
	go func() { secondDone <- state.closeBounded(transport.Close) }()
	select {
	case err := <-secondDone:
		if !errors.Is(err, ErrProcessCommandTransportStuck) {
			t.Fatalf("second close error=%v, want transport-stuck", err)
		}
	case <-time.After(processCommandCloseTimeout + 500*time.Millisecond):
		t.Fatal("second close invoked or waited without a bound")
	}
	if got := transport.calls.Load(); got != 1 {
		t.Fatalf("close was invoked %d times after timeout, want exactly once", got)
	}
	close(transport.release)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && transport.calls.Load() != 1 {
		time.Sleep(time.Millisecond)
	}
	if got := transport.calls.Load(); got != 1 {
		t.Fatalf("late close count=%d, want exactly once", got)
	}
}

func TestProcessTransportPoisonPreventsLateDeadlineReset(t *testing.T) {
	transport := &blockingFirstDeadlineProcessTransport{release: make(chan struct{})}
	state := &processTransportState{}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	if _, completed := state.setDeadlineBounded(ctx, transport, time.Now().Add(time.Second)); completed {
		t.Fatal("blocked deadline setter unexpectedly completed")
	}
	if !state.isPoisoned() {
		t.Fatal("timed-out deadline setter did not poison transport")
	}
	close(transport.release)
	if _, completed := state.setDeadlineBounded(context.Background(), transport, time.Time{}); completed {
		t.Fatal("late deadline reset was allowed after poison")
	}
	if got := transport.calls.Load(); got != 1 {
		t.Fatalf("deadline setter calls=%d, want only the original in-flight call", got)
	}
}

func TestProcessTransportCanceledContextDoesNotInvokeWriter(t *testing.T) {
	transport := &countingProcessTransport{}
	process := &Process{pid: 4, generation: 1, stdin: transport}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	process.mu.Lock()
	_, err := process.writeConsoleCommandLocked(ctx, "save")
	process.mu.Unlock()

	if !errors.Is(err, ErrProcessCommandCanceled) {
		t.Fatalf("canceled command error=%v, want ErrProcessCommandCanceled", err)
	}
	if got := transport.writeCount(); got != 0 {
		t.Fatalf("canceled command invoked writer %d times", got)
	}
}

func TestProcessTransportPreCanceledContextIsKnownZeroByteFailure(t *testing.T) {
	transport := &countingProcessTransport{}
	process := &Process{pid: 5, generation: 1, stdin: transport}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	process.mu.Lock()
	_, err := process.writeConsoleCommandLocked(ctx, "save")
	process.mu.Unlock()

	if !errors.Is(err, ErrProcessCommandCanceled) || errors.Is(err, ErrProcessCommandOutcomeUnknown) {
		t.Fatalf("pre-canceled command error=%v, want known cancellation without outcome-unknown", err)
	}
	if process.commandTransportClosed {
		t.Fatal("pre-canceled command poisoned a transport that was never invoked")
	}
	if got := transport.writeCount(); got != 0 {
		t.Fatalf("pre-canceled command invoked writer %d times", got)
	}

	process.mu.Lock()
	_, err = process.writeConsoleCommandLocked(context.Background(), "version")
	process.mu.Unlock()
	if err != nil {
		t.Fatalf("healthy transport was not reusable after pre-cancel: %v", err)
	}
	if got := transport.writeCount(); got != 1 {
		t.Fatalf("reusable transport write count=%d, want 1", got)
	}
}

func TestProcessTransportPreExpiredContextIsKnownZeroByteFailure(t *testing.T) {
	transport := &countingProcessTransport{}
	process := &Process{pid: 6, generation: 1, stdin: transport}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	process.mu.Lock()
	_, err := process.writeConsoleCommandLocked(ctx, "save")
	process.mu.Unlock()

	if !errors.Is(err, ErrProcessCommandTimeout) || errors.Is(err, ErrProcessCommandOutcomeUnknown) {
		t.Fatalf("pre-expired command error=%v, want known timeout without outcome-unknown", err)
	}
	if process.commandTransportClosed {
		t.Fatal("pre-expired command poisoned a transport that was never invoked")
	}
	if got := transport.writeCount(); got != 0 {
		t.Fatalf("pre-expired command invoked writer %d times", got)
	}
}

func TestNormalizeProcessWriteErrorDeadlineClassification(t *testing.T) {
	wrappedDeadline := errors.Join(errors.New("pipe write"), os.ErrDeadlineExceeded)

	tests := []struct {
		name             string
		ctx              context.Context
		deadlineSet      bool
		wantTimeout      bool
		wantCanceled     bool
		wantContextError error
		wantUnchanged    bool
		writeErr         error
	}{
		{
			name:             "active context with deadline setter",
			ctx:              context.Background(),
			deadlineSet:      true,
			wantTimeout:      true,
			wantContextError: context.DeadlineExceeded,
		},
		{
			name: "expired context deadline",
			ctx: func() context.Context {
				ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				cancel()
				return ctx
			}(),
			deadlineSet:      true,
			wantTimeout:      true,
			wantContextError: context.DeadlineExceeded,
		},
		{
			name: "canceled context",
			ctx: func() context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			}(),
			deadlineSet:      true,
			wantCanceled:     true,
			wantContextError: context.Canceled,
		},
		{
			name:             "nil context",
			ctx:              nil,
			deadlineSet:      true,
			wantTimeout:      true,
			wantContextError: context.DeadlineExceeded,
		},
		{
			name:          "deadline setter unavailable",
			ctx:           context.Background(),
			deadlineSet:   false,
			wantUnchanged: true,
		},
		{
			name:          "ordinary OS error",
			ctx:           context.Background(),
			deadlineSet:   true,
			wantUnchanged: true,
			writeErr:      errors.New("broken pipe"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := wrappedDeadline
			if test.writeErr != nil {
				err = test.writeErr
			}

			got := normalizeProcessWriteError(test.ctx, err, test.deadlineSet)
			if !errors.Is(got, err) {
				t.Fatalf("normalized error=%v, want underlying error %v", got, err)
			}
			if test.writeErr == nil && !errors.Is(got, os.ErrDeadlineExceeded) {
				t.Fatalf("normalized error=%v, lost os.ErrDeadlineExceeded", got)
			}
			if test.wantUnchanged {
				if got != err {
					t.Fatalf("normalized error=%v, want original error identity %v", got, err)
				}
				for _, sentinel := range []error{
					ErrProcessCommandOutcomeUnknown,
					ErrProcessCommandTimeout,
					ErrProcessCommandCanceled,
					context.DeadlineExceeded,
					context.Canceled,
				} {
					if errors.Is(got, sentinel) {
						t.Fatalf("unchanged error=%v unexpectedly matches %v", got, sentinel)
					}
				}
				return
			}

			if !errors.Is(got, ErrProcessCommandOutcomeUnknown) {
				t.Fatalf("normalized error=%v, want ErrProcessCommandOutcomeUnknown", got)
			}
			if !errors.Is(got, test.wantContextError) {
				t.Fatalf("normalized error=%v, want context error %v", got, test.wantContextError)
			}
			if test.wantTimeout {
				if !errors.Is(got, ErrProcessCommandTimeout) {
					t.Fatalf("normalized error=%v, want ErrProcessCommandTimeout", got)
				}
				if errors.Is(got, ErrProcessCommandCanceled) || errors.Is(got, context.Canceled) {
					t.Fatalf("timeout error=%v unexpectedly matches cancellation", got)
				}
			}
			if test.wantCanceled {
				if !errors.Is(got, ErrProcessCommandCanceled) {
					t.Fatalf("normalized error=%v, want ErrProcessCommandCanceled", got)
				}
				if errors.Is(got, ErrProcessCommandTimeout) || errors.Is(got, context.DeadlineExceeded) {
					t.Fatalf("canceled error=%v unexpectedly matches timeout", got)
				}
			}
		})
	}
}

func TestStopBoundsBlockedConsoleWrite(t *testing.T) {
	roomID := 97012
	removeProcessFixture(roomID)
	t.Cleanup(func() {
		if process, exists := GetProcess(roomID); exists && process != nil && process.IsRunning() {
			_ = process.cmd.Process.Kill()
		}
		removeProcessFixture(roomID)
	})

	process, err := StartProcess(
		roomID,
		os.Args[0],
		[]string{"-test.run=TestProcessLifecycleHelper", "--"},
		"",
		map[string]string{"GO_WANT_PROCESS_LIFECYCLE_HELPER": "wait-for-exit"},
		ioDiscardForProcessTest{},
		"tmodloader",
	)
	if err != nil {
		t.Fatalf("start stop helper: %v", err)
	}
	waitForProcessState(t, process, true)
	blocked := &blockingStopTransport{
		underlying: process.stdin,
		started:    make(chan struct{}),
		released:   make(chan struct{}),
	}
	process.stdin = blocked

	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- StopProcess(roomID) }()
	select {
	case <-blocked.started:
	case <-time.After(time.Second):
		t.Fatal("Stop did not reach the blocked console write")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("bounded stop returned an error: %v", err)
		}
	case <-time.After(processStopLeaseTimeout + 3*time.Second):
		t.Fatal("Stop remained blocked on console transport")
	}
	if elapsed := time.Since(started); elapsed > processStopLeaseTimeout+3*time.Second {
		t.Fatalf("Stop exceeded bounded transport window: %s", elapsed)
	}
	select {
	case <-blocked.released:
	default:
		t.Fatal("Stop did not close the blocked transport")
	}
}
