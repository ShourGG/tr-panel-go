package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
)

func TestPlayerLeavesInRoomLogTailReportsPlayersWhoseLastLineIsALeave(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "room-1.log")
	lines := []string{
		"[STDOUT] 203.0.113.9:5000正在连接……",
		"[STDOUT] x(1)已加入。",
		"[STDOUT] Rejoined已加入。",
		"[STDOUT] Rejoined已离开。",
		"[STDOUT] Rejoined已加入。",
		"[STDOUT] <bob> Faked已离开。",
		"[STDOUT] Faked已加入。",
		"[STDOUT] x(1)已离开。",
		"[STDOUT] Player One has left.",
	}
	if err := os.WriteFile(logPath, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	lastWrite := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(logPath, lastWrite, lastWrite); err != nil {
		t.Fatalf("set log time: %v", err)
	}

	leaves, err := playerLeavesInLogTail(logPath, "vanilla", tshockJoinAnnouncements{}, RoomLogTailMaxBytes, nil)
	if err != nil {
		t.Fatalf("read tail: %v", err)
	}
	want := map[string]time.Time{"x(1)": lastWrite, "Player One": lastWrite}
	if len(leaves) != len(want) {
		t.Fatalf("leaves=%v, want %v", leaves, want)
	}
	for name, at := range want {
		if got, ok := leaves[name]; !ok || !got.Equal(at) {
			t.Fatalf("leaves=%v, want %v", leaves, want)
		}
	}
}

// The tail read is bounded; a line cut by the window start is skipped
// instead of being parsed as a shorter name.
func TestPlayerLeavesInRoomLogTailReadsABoundedWindow(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "room-2.log")
	var content strings.Builder
	content.WriteString("[STDOUT] Early已离开。\n")
	filler := "[STDOUT] 正在重置游戏对象 50%\n"
	for content.Len() < int(RoomLogTailMaxBytes)+len(filler) {
		content.WriteString(filler)
	}
	content.WriteString("[STDOUT] Late已离开。\n")
	if err := os.WriteFile(logPath, []byte(content.String()), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}

	leaves, err := playerLeavesInLogTail(logPath, "vanilla", tshockJoinAnnouncements{}, RoomLogTailMaxBytes, nil)
	if err != nil {
		t.Fatalf("read tail: %v", err)
	}
	if _, ok := leaves["Late"]; !ok || len(leaves) != 1 {
		t.Fatalf("leaves=%v, want only Late from inside the window", leaves)
	}

	// Cut "[STDOUT] Cut已离开。" right after "[STDOUT] C": the remaining
	// "ut已离开。" must not become a leave of player "ut".
	cutLine := "[STDOUT] Cut已离开。\n"
	tail := cutLine[len("[STDOUT] C"):] + "[STDOUT] Next已加入。\n"
	if err := os.WriteFile(logPath, []byte(cutLine+"[STDOUT] Next已加入。\n"), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	leaves, err = playerLeavesInLogTail(logPath, "vanilla", tshockJoinAnnouncements{}, int64(len(tail)), nil)
	if err != nil || len(leaves) != 0 {
		t.Fatalf("leaves=%v err=%v, want the cut line skipped", leaves, err)
	}
}

// A window that starts exactly at the start of a line keeps that line.
func TestPlayerLeavesInRoomLogTailKeepsALineStartingAtTheWindow(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "room-3.log")
	lastLine := "[STDOUT] Edge已离开。\n"
	if err := os.WriteFile(logPath, []byte("[STDOUT] Edge已加入。\n"+lastLine), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}

	leaves, err := playerLeavesInLogTail(logPath, "vanilla", tshockJoinAnnouncements{}, int64(len(lastLine)), nil)
	if err != nil {
		t.Fatalf("read tail: %v", err)
	}
	if _, ok := leaves["Edge"]; !ok || len(leaves) != 1 {
		t.Fatalf("leaves=%v, want Edge from the line that starts the window", leaves)
	}

	// One byte less cuts the line, which is then skipped.
	leaves, err = playerLeavesInLogTail(logPath, "vanilla", tshockJoinAnnouncements{}, int64(len(lastLine))-1, nil)
	if err != nil || len(leaves) != 0 {
		t.Fatalf("leaves=%v err=%v, want the cut line skipped", leaves, err)
	}
}

func TestPlayerLeavesInRoomLogTailWithoutLog(t *testing.T) {
	leaves, err := playerLeavesInLogTail(filepath.Join(t.TempDir(), "missing.log"), "vanilla", tshockJoinAnnouncements{}, RoomLogTailMaxBytes, nil)
	if err != nil || leaves != nil {
		t.Fatalf("leaves=%v err=%v, want nothing for a missing log", leaves, err)
	}
}

// The tail names players the way the log monitor does: a TShock room's
// country is only removed with GeoIP on, and an address line, which may be
// chat on its own, neither starts nor ends a stay.
func TestPlayerLeavesInRoomLogTailNamesTShockPlayersLikeTheMonitor(t *testing.T) {
	oldLogsDir := config.LogsDir
	config.LogsDir = t.TempDir()
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
	lines := []string{
		"[STDOUT] Bob has joined.",
		"[STDOUT] Bob has left.",
		"[STDOUT] Bob (China) has joined.",
		"[STDOUT] Carol (Germany) has joined.",
		"[STDOUT] Carol has left.",
		"[STDOUT] Dave has joined.",
		"[STDOUT] Dave has left.",
		"[STDOUT] Dave has joined. IP: 203.0.113.9",
		"[STDOUT] Erin (China) has joined.",
		"[STDOUT] Erin (China) has left.",
	}
	lastWrite := time.Now().Add(-time.Hour).Truncate(time.Second)
	writeLog := func(t *testing.T, roomID int) {
		t.Helper()
		logPath := config.RoomLogFile(roomID)
		if err := os.WriteFile(logPath, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
			t.Fatalf("write log: %v", err)
		}
		if err := os.Chtimes(logPath, lastWrite, lastWrite); err != nil {
			t.Fatalf("set log time: %v", err)
		}
	}
	testCases := []struct {
		name   string
		tshock tshockJoinAnnouncements
		want   []string
	}{
		// Bob rejoined from China, and "Erin (China) has joined." is Erin
		// from China, so the leave names another player, "Erin (China)".
		{name: "GeoIP on", tshock: tshockGeoIPAndAddress, want: []string{"Carol", "Dave", "Erin (China)"}},
		// "Bob (China)" and "Carol (Germany)" are other players.
		{name: "GeoIP off", tshock: tshockAddress, want: []string{"Bob", "Carol", "Dave", "Erin (China)"}},
	}
	for index, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			roomID := 70 + index
			writeRoomTShockConfig(t, roomID, testCase.tshock)
			writeLog(t, roomID)
			leaves, err := PlayerLeavesInRoomLogTail(roomID, "tshock", nil)
			if err != nil {
				t.Fatalf("read tail: %v", err)
			}
			if len(leaves) != len(testCase.want) {
				t.Fatalf("leaves=%v, want %v", leaves, testCase.want)
			}
			for _, name := range testCase.want {
				if at, ok := leaves[name]; !ok || !at.Equal(lastWrite) {
					t.Fatalf("leaves=%v, want %v at %s", leaves, testCase.want, lastWrite)
				}
			}
		})
	}
}
