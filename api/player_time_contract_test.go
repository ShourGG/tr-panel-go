package api

import (
	"testing"
	"time"
)

func TestParsePlayerTimeTreatsSQLiteNaiveTimestampAsUTC(t *testing.T) {
	oldLocal := time.Local
	time.Local = time.FixedZone("QA+08", 8*60*60)
	t.Cleanup(func() { time.Local = oldLocal })

	parsed, ok := parsePlayerTime("2026-08-26 08:30:00")
	if !ok || parsed == nil {
		t.Fatalf("parsePlayerTime returned ok=%v value=%v", ok, parsed)
	}
	want := time.Date(2026, time.August, 26, 8, 30, 0, 0, time.UTC).In(time.Local)
	if !parsed.Equal(want) {
		t.Fatalf("naive SQLite timestamp=%v, want instant %v", parsed, want)
	}
	if _, offset := parsed.Zone(); offset != 8*60*60 {
		t.Fatalf("naive SQLite timestamp zone offset=%d, want +08:00", offset)
	}
}

func TestParsePlayerTimePreservesExplicitOffset(t *testing.T) {
	oldLocal := time.Local
	time.Local = time.FixedZone("QA+08", 8*60*60)
	t.Cleanup(func() { time.Local = oldLocal })

	parsed, ok := parsePlayerTime("2026-08-26T08:30:00+02:00")
	if !ok || parsed == nil {
		t.Fatalf("parsePlayerTime returned ok=%v value=%v", ok, parsed)
	}
	want := time.Date(2026, time.August, 26, 8, 30, 0, 0, time.FixedZone("", 2*60*60))
	if !parsed.Equal(want) {
		t.Fatalf("explicit-offset timestamp=%v, want instant %v", parsed, want)
	}
	if _, offset := parsed.Zone(); offset != 2*60*60 {
		t.Fatalf("explicit-offset timestamp zone offset=%d, want +02:00", offset)
	}
}
