package models

import (
	"testing"
	"time"
)

// Test case 55: session durations are rounded half up to whole seconds.
func TestSessionSecondsRoundsHalfUp(t *testing.T) {
	join := time.Date(2026, 12, 21, 4, 0, 0, 123456789, time.UTC)
	for _, testCase := range []struct {
		elapsed time.Duration
		want    int
	}{
		{0, 0},
		{499 * time.Millisecond, 0},
		{500 * time.Millisecond, 1},
		{2499900 * time.Microsecond, 2},
		{2500 * time.Millisecond, 3},
		{2997 * time.Millisecond, 3},
		{-time.Second, 0},
		{10*time.Minute + 400*time.Millisecond, 600},
	} {
		if got := SessionSeconds(join, join.Add(testCase.elapsed)); got != testCase.want {
			t.Fatalf("SessionSeconds(+%s)=%d, want %d", testCase.elapsed, got, testCase.want)
		}
	}
	// The instants count, not the zones they are written in.
	shanghai := time.FixedZone("CST", 8*60*60)
	if got := SessionSeconds(join.In(shanghai), join.Add(1500*time.Millisecond)); got != 2 {
		t.Fatalf("SessionSeconds across zones=%d, want 2", got)
	}
	if got := RoundedSeconds(3 * 1400 * time.Millisecond); got != 4 {
		t.Fatalf("RoundedSeconds(4.2s)=%d, want 4", got)
	}
	if got := RoundedSeconds(-time.Hour); got != 0 {
		t.Fatalf("RoundedSeconds(-1h)=%d, want 0", got)
	}
}

func TestOnlineSessionDurationStringRounds(t *testing.T) {
	session := &PlayerSession{JoinTime: time.Now().Add(-59*time.Second - 600*time.Millisecond)}
	if got := session.GetDurationString(); got != "1分钟" {
		t.Fatalf("online for 59.6 s: %q, want 1分钟", got)
	}
}
