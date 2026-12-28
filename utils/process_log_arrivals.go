package utils

import (
	"sort"
	"sync"
	"time"
)

// logArrivalJournalLimit is a hard cap on how many output lines a process
// remembers the arrival time of. Entries are kept until the log monitor has
// read their lines (ReleaseLogLinesThrough), so unread lines keep exact times
// under a chat flood; past the cap the older half is forgotten. A forgotten
// line is reported with an upper bound of its arrival (see LogLineArrival).
const logArrivalJournalLimit = 1 << 16

type logLineArrival struct {
	end int64
	at  time.Time
}

// logArrivalJournal records when each pipe-mode output line reached the
// panel, keyed by the log offset just past the line's newline. The room log
// carries no time of its own and is polled, so without it a join or leave
// would be dated when the monitor happened to read it. Both output readers
// write through the journal, which also keeps their offsets exact.
type logArrivalJournal struct {
	mu       sync.Mutex
	started  bool
	tracking bool
	// start is the log offset the first captured line begins at.
	start int64
	next  int64
	// dropped is set once the hard cap has made the journal forget lines.
	dropped bool
	// forgotten is set once any line was released or dropped;
	// forgottenEnd/forgottenAt are the end offset and arrival of the newest
	// of them.
	forgotten    bool
	forgottenEnd int64
	forgottenAt  time.Time
	entries      []logLineArrival
}

// writeOutputLine appends one captured output line, with the prefix of its
// stream and class, to the process log and records the time it was read from
// the child.
func (p *Process) writeOutputLine(stream string, class OutputLineClass, line string, arrivedAt time.Time) {
	journal := &p.logArrivals
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if !journal.started {
		journal.started = true
		journal.tracking = p.logStartOffsetKnown
		journal.start = p.logStartOffset
		journal.next = p.logStartOffset
	}
	written, err := p.logWriter.Write([]byte(roomLogLinePrefix(stream, class) + line + "\n"))
	if !journal.tracking {
		return
	}
	if err != nil {
		// A failed or short write leaves the file offset unknown. Stop
		// answering instead of attaching times to the wrong lines.
		journal.tracking = false
		journal.entries = nil
		return
	}
	journal.next += int64(written)
	if len(journal.entries) >= logArrivalJournalLimit {
		half := logArrivalJournalLimit / 2
		journal.forgetLocked(journal.entries[half-1])
		kept := copy(journal.entries, journal.entries[half:])
		journal.entries = journal.entries[:kept]
		journal.dropped = true
	}
	journal.entries = append(journal.entries, logLineArrival{end: journal.next, at: arrivedAt})
}

func (journal *logArrivalJournal) forgetLocked(newest logLineArrival) {
	if !journal.forgotten || newest.end > journal.forgottenEnd {
		journal.forgotten = true
		journal.forgottenEnd = newest.end
		journal.forgottenAt = newest.at
	}
}

// releaseThrough forgets the lines that end at or before offset end.
func (journal *logArrivalJournal) releaseThrough(end int64) {
	if journal == nil {
		return
	}
	journal.mu.Lock()
	defer journal.mu.Unlock()
	entries := journal.entries
	index := sort.Search(len(entries), func(i int) bool { return entries[i].end > end })
	if index == 0 {
		return
	}
	journal.forgetLocked(entries[index-1])
	kept := copy(entries, entries[index:])
	journal.entries = entries[:kept]
	// A flood can leave a large backing array behind; give it back once
	// most of it is unused.
	if cap(journal.entries) > 1024 && len(journal.entries) < cap(journal.entries)/4 {
		journal.entries = append(make([]logLineArrival, 0, 2*len(journal.entries)+16), journal.entries...)
	}
}

// arrival reports when the line that ends at offset end was read from the
// child; see Process.LogLineArrival.
func (journal *logArrivalJournal) arrival(end int64) (time.Time, bool) {
	if journal == nil {
		return time.Time{}, false
	}
	journal.mu.Lock()
	defer journal.mu.Unlock()
	entries := journal.entries
	index := sort.Search(len(entries), func(i int) bool { return entries[i].end >= end })
	if index < len(entries) && entries[index].end == end {
		return entries[index].at, true
	}
	if index == 0 && journal.tracking && journal.forgotten && end > journal.start && end <= journal.forgottenEnd {
		if len(entries) > 0 {
			return entries[0].at, true
		}
		return journal.forgottenAt, true
	}
	return time.Time{}, false
}

// LogLineArrival reports when the output line that ends at byte offset end of
// this process's log was read from the child. Only lines captured from the
// stdout/stderr pipes into a file log are recorded. For a captured line the
// journal no longer holds (released after the monitor read it, or forgotten
// past the hard cap), the oldest remembered arrival is reported: the line
// arrived no later than that. Dating it when the monitor happens to read it
// would put it after newer lines whose arrival is known, and a leave read
// late would then close a session after the rejoin.
func (p *Process) LogLineArrival(end int64) (time.Time, bool) {
	if p == nil {
		return time.Time{}, false
	}
	return p.logArrivals.arrival(end)
}

// ReleaseLogLinesThrough tells the process that the log monitor has read
// every line ending at or before offset end, so their arrival times no longer
// need to be remembered exactly. Lines after it are kept (up to the hard cap)
// until they are released, including after the process exits, where the
// crash-tail reader dates the leaves the monitor never read through
// ProcessExit.LogLineArrival.
func (p *Process) ReleaseLogLinesThrough(end int64) {
	if p == nil {
		return
	}
	p.logArrivals.releaseThrough(end)
}

// LogLineArrival reports when the output line that ends at byte offset end of
// the exited process's log was read from the child, like
// Process.LogLineArrival. It answers from the journal of the exited process,
// including the lines its readers wrote while draining after the exit.
func (exit ProcessExit) LogLineArrival(end int64) (time.Time, bool) {
	return exit.lineArrivals.arrival(end)
}

// NewProcessExitForTest builds an exit record whose journal knows the given
// line arrivals, keyed by the log offset just past each line. The panel never
// calls it; it lets other packages' tests stub LastProcessExit.
func NewProcessExitForTest(identity ProcessIdentity, exitedAt time.Time, arrivals map[int64]time.Time) ProcessExit {
	journal := &logArrivalJournal{started: true, tracking: true}
	for end, at := range arrivals {
		journal.entries = append(journal.entries, logLineArrival{end: end, at: at})
	}
	sort.Slice(journal.entries, func(i, j int) bool { return journal.entries[i].end < journal.entries[j].end })
	if len(journal.entries) > 0 {
		journal.next = journal.entries[len(journal.entries)-1].end
	}
	return ProcessExit{Identity: identity, ExitedAt: exitedAt, lineArrivals: journal}
}
