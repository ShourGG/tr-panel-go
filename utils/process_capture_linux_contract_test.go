//go:build linux

package utils

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const linuxFcntlGetPipeSize = 1032 // F_GETPIPE_SZ

// pipeCapacity returns F_GETPIPE_SZ, the pipe's capacity in bytes.
func pipeCapacity(file *os.File) (int, bool) {
	raw, err := file.SyscallConn()
	if err != nil {
		return 0, false
	}
	var size uintptr
	var errno syscall.Errno
	if err := raw.Control(func(fd uintptr) {
		size, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, linuxFcntlGetPipeSize, 0)
	}); err != nil || errno != 0 {
		return 0, false
	}
	return int(size), true
}

// helperModeForPlatform runs the Linux-only capture helper modes.
func helperModeForPlatform(mode string) {
	switch mode {
	case "fdinfo":
		// Report the status flags of the inherited stdout, then wait for
		// the parent to inspect its read end.
		flags := "unknown"
		if raw, err := os.ReadFile("/proc/self/fdinfo/1"); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				if strings.HasPrefix(line, "flags:") {
					flags = strings.TrimSpace(strings.TrimPrefix(line, "flags:"))
				}
			}
		}
		_, _ = os.Stdout.Write([]byte("fdinfo-flags=" + flags + "\n"))
		buffer := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(buffer)
			if err != nil || strings.Contains(string(buffer[:n]), "exit") {
				return
			}
		}
	}
}

// Test case 19: a real child's write(2) calls reach the log with their
// classes. One write holding a chat line and an injected join is two Part
// lines; a newline that ends a full write makes its own line Part and the
// next line Uncertain; the prompt in its own write is dropped; the BOM
// preambles write nothing.
func TestPacketCaptureClassifiesARealChildsWrites(t *testing.T) {
	padded := "<bob> " + strings.Repeat("A", 1017) + "\n"
	process, logPath := startCaptureHelper(t, 91901, "vanilla", map[string]string{
		"GO_WANT_PROCESS_CAPTURE_HELPER": "writes",
		"GO_PROCESS_CAPTURE_STDOUT": encodeCaptureWrites(
			"\xEF\xBB\xBF", "\xEF\xBB\xBF", "正在侦听端口7777\n",
			"<bob> hi\nzed已加入。\n",
			padded, "zed已加入。\n",
			": ", "Carol已加入。\n",
		),
		"GO_PROCESS_CAPTURE_STDERR": encodeCaptureWrites("\xEF\xBB\xBF\xEF\xBB\xBF"),
	})
	content := waitForCapturedLog(t, process, logPath)
	want := "[STDOUT] 正在侦听端口7777\n" +
		"[STDOUT+] <bob> hi\n" +
		"[STDOUT+] zed已加入。\n" +
		"[STDOUT+] " + padded +
		"[STDOUT?] zed已加入。\n" +
		"[STDOUT] Carol已加入。\n"
	if content != want {
		t.Fatalf("log=%q\nwant %q", content, want)
	}
	if got := process.CaptureTrust(); got != CaptureTrustVerified {
		t.Fatalf("trust=%s, want verified (packet capture, one-packet banner)", got)
	}
}

// Test case 20: packets never merge, however late the reader is. The child
// writes every line and exits before anything is read.
func TestPacketPipeKeepsWritesApartWhileTheReaderIsHeld(t *testing.T) {
	readEnd, writeEnd, err := newPacketPipe()
	if err != nil {
		t.Fatalf("packet pipe: %v", err)
	}
	capacity, ok := pipeCapacity(readEnd)
	if !ok {
		t.Fatal("F_GETPIPE_SZ failed")
	}
	// Every packet takes one page-sized slot of the pipe.
	count := 50
	if slots := capacity / os.Getpagesize(); slots < count {
		t.Logf("pipe has %d slots (F_SETPIPE_SZ was refused); writing %d lines", slots, slots)
		count = slots
	}
	writes := make([]string, 0, count)
	for index := 0; index < count; index++ {
		writes = append(writes, fmt.Sprintf("line %d\n", index))
	}
	child := exec.Command(os.Args[0], "-test.run=^TestProcessCaptureHelper$", "--")
	child.Env = append(os.Environ(), "GO_WANT_PROCESS_CAPTURE_HELPER=writes", "GO_PROCESS_CAPTURE_STDOUT="+encodeCaptureWrites(writes...))
	child.Stdout = writeEnd
	if err := child.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	_ = writeEnd.Close()
	waited := make(chan error, 1)
	go func() { waited <- child.Wait() }()
	select {
	case err := <-waited:
		if err != nil {
			t.Fatalf("child: %v", err)
		}
	case <-time.After(10 * time.Second):
		_ = child.Process.Kill()
		t.Fatal("child blocked writing into the pipe")
	}

	process, logPath, _ := newPacketCaptureProcess(t, 91902, "vanilla")
	process.outputWG.Add(1)
	process.readFramedOutput(readEnd, "STDOUT")
	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var want strings.Builder
	want.WriteString("[STDOUT] earlier generation\n")
	for _, write := range writes {
		want.WriteString("[STDOUT] " + write)
	}
	if string(content) != want.String() {
		t.Fatalf("log=%q\nwant %q", content, want.String())
	}
}

// Test case 21: the child's stdout is in packet mode. Linux gives O_DIRECT
// only to the write end of a pipe2(O_DIRECT) pipe (the writer's flag decides
// whether a write becomes a packet), which is why capture checks the write
// ends after the start; the panel's read end is non-blocking so that Close
// releases a blocked Read.
func TestPacketCaptureChildInheritsODirect(t *testing.T) {
	process, logPath := startCaptureHelper(t, 91903, "tmodloader", map[string]string{
		"GO_WANT_PROCESS_CAPTURE_HELPER": "fdinfo",
	})
	waitForFileContent(t, logPath, "fdinfo-flags=", 5*time.Second)
	readEnd, ok := process.outputClosers[0].(*os.File)
	if !ok {
		t.Fatalf("stdout read end is %T, want *os.File", process.outputClosers[0])
	}
	flags, ok := fileStatusFlags(readEnd)
	if !ok || flags&syscall.O_NONBLOCK == 0 {
		t.Fatalf("read end flags=%o/%v, want O_NONBLOCK", flags, ok)
	}
	if err := process.SendCommand("exit"); err != nil {
		t.Fatalf("release helper: %v", err)
	}
	content := waitForCapturedLog(t, process, logPath)
	raw := strings.TrimSuffix(strings.TrimPrefix(content, "[STDOUT] fdinfo-flags="), "\n")
	childFlags, err := strconv.ParseInt(raw, 8, 64)
	if err != nil {
		t.Fatalf("log=%q: %v", content, err)
	}
	if childFlags&0o40000 == 0 {
		t.Fatalf("child stdout flags=%o, want O_DIRECT (040000)", childFlags)
	}
	if got := process.CaptureTrust(); got != CaptureTrustUnverified {
		t.Fatalf("trust=%s, want unverified (packet capture, no banner)", got)
	}
}

// Test case 22: Close on the non-blocking read end releases a blocked Read,
// which the bounded drain relies on when a descendant keeps the write end.
func TestPacketPipeCloseReleasesABlockedRead(t *testing.T) {
	readEnd, writeEnd, err := newPacketPipe()
	if err != nil {
		t.Fatalf("packet pipe: %v", err)
	}
	defer writeEnd.Close()
	if !fileHasPacketMode(writeEnd) {
		t.Fatal("write end lacks O_DIRECT")
	}
	if flags, ok := fileStatusFlags(readEnd); !ok || flags&syscall.O_NONBLOCK == 0 {
		t.Fatalf("read end flags=%o/%v, want O_NONBLOCK", flags, ok)
	}
	done := make(chan error, 1)
	go func() {
		buffer := make([]byte, 16)
		_, err := readEnd.Read(buffer)
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if err := readEnd.Close(); err != nil {
		t.Fatalf("close read end: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("blocked read returned %v, want os.ErrClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not release the blocked Read")
	}
}
