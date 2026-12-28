package models

import "time"

// SessionSeconds is the play time of a session from join to leave in whole
// seconds, rounded half up. Every place that stores a session duration or
// adds it to total_play_time uses it, so the stored duration and the play
// time agree. Truncating instead lost up to a second per session, always in
// the same direction. A leave at or before the join is 0.
func SessionSeconds(join, leave time.Time) int {
	if !leave.After(join) {
		return 0
	}
	return RoundedSeconds(leave.Sub(join))
}

// RoundedSeconds rounds a non-negative duration half up to whole seconds;
// a negative duration is 0. Sums of several durations are added exactly and
// rounded once.
func RoundedSeconds(duration time.Duration) int {
	if duration <= 0 {
		return 0
	}
	return int((duration + 500*time.Millisecond) / time.Second)
}
