package utils

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// readOutputInto runs the pipe reader of a process over reader until EOF.
func readOutputInto(process *Process, reader io.Reader) {
	process.outputWG.Add(1)
	process.readOutput(reader, "STDOUT")
}

// The pipe reader stamps every line with the time it was read from the
// child, keyed by the log offset just past the line, so a consumer that
// polls the log later can still date the line correctly.
func TestProcessOutputRecordsWhenEachLogLineArrived(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "room-1.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	defer logFile.Close()
	// Output of an earlier generation that reused the path is not this
	// process's and must not get times.
	if _, err := logFile.WriteString("[STDOUT] earlier generation\n"); err != nil {
		t.Fatalf("write earlier output: %v", err)
	}
	start, known := processLogStartOffset(logFile)
	if !known {
		t.Fatal("file log start offset is unknown")
	}
	process := &Process{roomID: 1, logWriter: logFile, logStartOffset: start, logStartOffsetKnown: true}

	pipeReader, pipeWriter := io.Pipe()
	done := make(chan struct{})
	go func() {
		readOutputInto(process, pipeReader)
		close(done)
	}()
	waitForLogSize := func(size int64) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if info, err := os.Stat(logPath); err == nil && info.Size() >= size {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("log did not reach %d bytes", size)
			}
			time.Sleep(time.Millisecond)
		}
	}

	firstLine := "[STDOUT] 203.0.113.9:5000正在连接……\n"
	secondLine := "[STDOUT] 玩家甲已加入。\n"
	firstEnd := start + int64(len(firstLine))
	secondEnd := firstEnd + int64(len(secondLine))

	beforeFirst := time.Now()
	if _, err := io.WriteString(pipeWriter, "203.0.113.9:5000正在连接……\n"); err != nil {
		t.Fatalf("write first line: %v", err)
	}
	waitForLogSize(firstEnd)
	afterFirst := time.Now()
	time.Sleep(50 * time.Millisecond)
	beforeSecond := time.Now()
	if _, err := io.WriteString(pipeWriter, "玩家甲已加入。\n"); err != nil {
		t.Fatalf("write second line: %v", err)
	}
	_ = pipeWriter.Close()
	<-done
	afterSecond := time.Now()

	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if want := "[STDOUT] earlier generation\n" + firstLine + secondLine; string(content) != want {
		t.Fatalf("log content=%q, want %q", content, want)
	}
	firstAt, ok := process.LogLineArrival(firstEnd)
	if !ok || firstAt.Before(beforeFirst) || firstAt.After(afterFirst) {
		t.Fatalf("first line arrival=%s known=%v, want between %s and %s", firstAt, ok, beforeFirst, afterFirst)
	}
	secondAt, ok := process.LogLineArrival(secondEnd)
	if !ok || secondAt.Before(beforeSecond) || secondAt.After(afterSecond) {
		t.Fatalf("second line arrival=%s known=%v, want between %s and %s", secondAt, ok, beforeSecond, afterSecond)
	}
	for _, offset := range []int64{start, firstEnd - 1, secondEnd + 1} {
		if at, ok := process.LogLineArrival(offset); ok {
			t.Fatalf("offset %d is not the end of a line of this process but has arrival %s", offset, at)
		}
	}
}

func TestProcessOutputArrivalJournalIsBounded(t *testing.T) {
	logFile, err := os.Create(filepath.Join(t.TempDir(), "room-2.log"))
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	defer logFile.Close()
	process := &Process{roomID: 2, logWriter: logFile, logStartOffsetKnown: true}

	var output strings.Builder
	var ends []int64
	var offset int64
	lines := logArrivalJournalLimit*2 + 10
	for index := 0; index < lines; index++ {
		line := fmt.Sprintf("line %d", index)
		output.WriteString(line + "\n")
		offset += int64(len("[STDOUT] " + line + "\n"))
		ends = append(ends, offset)
	}
	readOutputInto(process, strings.NewReader(output.String()))

	process.logArrivals.mu.Lock()
	recorded := len(process.logArrivals.entries)
	process.logArrivals.mu.Unlock()
	if recorded > logArrivalJournalLimit || recorded < logArrivalJournalLimit/2 {
		t.Fatalf("journal holds %d entries, want between %d and %d", recorded, logArrivalJournalLimit/2, logArrivalJournalLimit)
	}
	if _, ok := process.LogLineArrival(ends[len(ends)-1]); !ok {
		t.Fatal("newest line has no arrival")
	}
	process.logArrivals.mu.Lock()
	oldestKept := process.logArrivals.entries[0]
	process.logArrivals.mu.Unlock()
	if oldestKept.end <= ends[0] {
		t.Fatalf("oldest remembered line ends at %d, want the first line (%d) forgotten past the limit", oldestKept.end, ends[0])
	}
	// A forgotten line arrived no later than the oldest remembered one. It
	// used to report no arrival, so the monitor dated it when it read the
	// line, after newer lines whose arrival is known.
	if at, ok := process.LogLineArrival(ends[0]); !ok || !at.Equal(oldestKept.at) {
		t.Fatalf("forgotten line arrival = %s, %v; want the oldest remembered arrival %s", at, ok, oldestKept.at)
	}
	// Offsets in front of the first captured line were not written by it.
	if at, ok := process.LogLineArrival(0); ok {
		t.Fatalf("arrival %s reported for the start of the log", at)
	}
}

// A late-read leave whose arrival was forgotten must not be dated after the
// rejoin that follows it in the log.
func TestForgottenLogLineIsNotDatedAfterNewerLines(t *testing.T) {
	logFile, err := os.Create(filepath.Join(t.TempDir(), "room-4.log"))
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	defer logFile.Close()
	process := &Process{roomID: 4, logWriter: logFile, logStartOffsetKnown: true}
	base := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	var offset int64
	write := func(line string, at time.Time) int64 {
		process.writeOutputLine("STDOUT", OutputLineWhole, line, at)
		offset += int64(len("[STDOUT] " + line + "\n"))
		return offset
	}
	leaveEnd := write("Bob has left.", base)
	for index := 0; index < logArrivalJournalLimit; index++ {
		write(fmt.Sprintf("mod output %d", index), base.Add(time.Minute))
	}
	rejoinEnd := write("Bob has joined.", base.Add(2*time.Minute))

	leaveAt, leaveKnown := process.LogLineArrival(leaveEnd)
	rejoinAt, rejoinKnown := process.LogLineArrival(rejoinEnd)
	if !rejoinKnown || !rejoinAt.Equal(base.Add(2*time.Minute)) {
		t.Fatalf("rejoin arrival = %s, %v", rejoinAt, rejoinKnown)
	}
	if !leaveKnown || leaveAt.After(rejoinAt) || leaveAt.Before(base) {
		t.Fatalf("forgotten leave arrival = %s, %v; want between its real arrival %s and the rejoin %s", leaveAt, leaveKnown, base, rejoinAt)
	}
}

// Without a file whose start offset is known (a wrapped writer), offsets
// cannot be trusted and no arrival is reported.
func TestProcessOutputArrivalNeedsAKnownLogOffset(t *testing.T) {
	var writer bytes.Buffer
	process := &Process{roomID: 3, logWriter: &writer}
	readOutputInto(process, strings.NewReader("玩家甲已加入。\n"))
	if writer.String() != "[STDOUT] 玩家甲已加入。\n" {
		t.Fatalf("log content=%q", writer.String())
	}
	if at, ok := process.LogLineArrival(int64(writer.Len())); ok {
		t.Fatalf("arrival %s reported for a writer without a known offset", at)
	}
}
