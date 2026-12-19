package utils

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// logArrivalJournalLimit bounds how many output lines a process remembers the
// arrival time of. The log monitor reads a room log every few seconds and only
// needs the lines written since its previous read. A line whose arrival has
// already been forgotten is reported with the oldest remembered arrival, the
// latest time it can have arrived (see LogLineArrival).
const logArrivalJournalLimit = 4096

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
	// dropped is set once the oldest entries have been forgotten.
	dropped bool
	entries []logLineArrival
}

// writeOutputLine appends one captured output line to the process log and
// records the time it was read from the child.
func (p *Process) writeOutputLine(prefix, line string, arrivedAt time.Time) {
	journal := &p.logArrivals
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if !journal.started {
		journal.started = true
		journal.tracking = p.logStartOffsetKnown
		journal.start = p.logStartOffset
		journal.next = p.logStartOffset
	}
	written, err := fmt.Fprintf(p.logWriter, "[%s] %s\n", prefix, line)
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
		kept := copy(journal.entries, journal.entries[logArrivalJournalLimit/2:])
		journal.entries = journal.entries[:kept]
		journal.dropped = true
	}
	journal.entries = append(journal.entries, logLineArrival{end: journal.next, at: arrivedAt})
}

// LogLineArrival reports when the output line that ends at byte offset end of
// this process's log was read from the child. Only lines captured from the
// stdout/stderr pipes into a file log are recorded. For a captured line that
// is older than every remembered one, the oldest remembered arrival is
// reported: the line arrived no later than that. Dating it when the monitor
// happens to read it would put it after newer lines whose arrival is known,
// and a leave read late would then close a session after the rejoin.
func (p *Process) LogLineArrival(end int64) (time.Time, bool) {
	if p == nil {
		return time.Time{}, false
	}
	journal := &p.logArrivals
	journal.mu.Lock()
	defer journal.mu.Unlock()
	entries := journal.entries
	index := sort.Search(len(entries), func(i int) bool { return entries[i].end >= end })
	if index < len(entries) && entries[index].end == end {
		return entries[index].at, true
	}
	if index == 0 && len(entries) > 0 && journal.tracking && journal.dropped && end > journal.start {
		return entries[0].at, true
	}
	return time.Time{}, false
}
