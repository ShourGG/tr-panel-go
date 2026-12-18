package api

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"terraria-panel/models"
)

type lockedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *lockedLogBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

// v1.5.4 config files as that version wrote them: the password unescaped.
func writeV154RoomServerConfig(t *testing.T, fixture *roomDeletionAPIFixture, password string) string {
	t.Helper()
	path := roomVanillaConfigPath(fixture.room.ID)
	content := fmt.Sprintf("maxplayers=8\nworld=%s\nport=%d\npassword=%s\nautocreate=0\n",
		filepath.Join(fixture.roomDir, fixture.room.WorldFile), fixture.room.Port, password)
	if fixture.room.ServerType == "tshock" {
		path = roomTShockConfigPath(fixture.room.ID)
		content = fmt.Sprintf("# TShock Server Configuration - Room %d\n", fixture.room.ID) + content
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

// v1.5.4 wrote vanilla and TShock passwords unescaped, so Terraria decoded
// "%41" to "A". The password is now enforced as shown; the first start after
// the upgrade of a room whose enforced password changes says so in the panel
// log. Later starts, rooms that never ran unescaped and passwords Terraria
// did not decode stay quiet.
func TestStartWarnsOnceWhenAPercentPasswordIsNowEnforcedAsShown(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		for _, tc := range []struct {
			password string
			warn     bool
		}{
			{password: "abc%41", warn: true},
			{password: "pa%2fss", warn: true},
			{password: "caf%C3%A9", warn: true},
			// Uri.UnescapeDataString keeps sequences that are not valid UTF-8.
			{password: "abc%FF", warn: false},
			{password: "abc%C3", warn: false},
			{password: "abc%C3%41", warn: true},
			{password: "50%off", warn: false},
			{password: "plain", warn: false},
		} {
			t.Run(fmt.Sprintf("%s/%s", serverType, tc.password), func(t *testing.T) {
				fixture := newRoomStartFixture(t, serverType, func(room *models.Room) { room.Password = tc.password })
				capture := installTModLoaderLaunchCapture(t)
				output := &lockedLogBuffer{}
				previous := log.Writer()
				log.SetOutput(output)
				t.Cleanup(func() { log.SetOutput(previous) })
				warning := fmt.Sprintf("[WARN] 房间 #%d 的密码包含 %%XX 形式的字符", fixture.room.ID)

				writeV154RoomServerConfig(t, fixture, tc.password)
				startRoomToLaunch(t, fixture, capture)
				if got := strings.Contains(output.String(), warning); got != tc.warn {
					t.Fatalf("first start after the upgrade: warning logged=%v, want %v; log:\n%s", got, tc.warn, output.String())
				}
				if tc.warn && strings.Contains(output.String(), tc.password) {
					t.Fatalf("the warning must not print the room password; log:\n%s", output.String())
				}

				// The config is now escaped; the next start has nothing to report.
				output.Reset()
				capture.calls = 0
				startRoomToLaunch(t, fixture, capture)
				if strings.Contains(output.String(), warning) {
					t.Fatalf("the warning was logged again on the next start; log:\n%s", output.String())
				}
			})
		}
	}
}

func TestStartDoesNotWarnAboutAPercentPasswordThatNeverRanUnescaped(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		t.Run(serverType, func(t *testing.T) {
			fixture := newRoomStartFixture(t, serverType, func(room *models.Room) { room.Password = "abc%41" })
			capture := installTModLoaderLaunchCapture(t)
			output := &lockedLogBuffer{}
			previous := log.Writer()
			log.SetOutput(output)
			t.Cleanup(func() { log.SetOutput(previous) })
			warning := fmt.Sprintf("[WARN] 房间 #%d 的密码包含 %%XX 形式的字符", fixture.room.ID)

			// A room created after the upgrade has no config yet.
			startRoomToLaunch(t, fixture, capture)
			if strings.Contains(output.String(), warning) {
				t.Fatalf("a room without an old config was warned about; log:\n%s", output.String())
			}

			// The password was changed since v1.5.4 last wrote the config: the
			// new password never ran unescaped.
			writeV154RoomServerConfig(t, fixture, "old%41")
			output.Reset()
			capture.calls = 0
			startRoomToLaunch(t, fixture, capture)
			if strings.Contains(output.String(), warning) {
				t.Fatalf("a password that never ran unescaped was warned about; log:\n%s", output.String())
			}
		})
	}
}

func TestUnescapesAsTerrariaSafeArgument(t *testing.T) {
	for value, want := range map[string]bool{
		"":           false,
		"plain":      false,
		"%":          false,
		"%4":         false,
		"%4g":        false,
		"100%":       false,
		"%41":        true,
		"%2f":        true,
		"%00":        true,
		"%e2%82%ac":  true,
		"%E2%82":     false,
		"%FF%FE":     false,
		"%C0%AF":     false, // overlong encoding of '/'
		"%ED%A0%80":  false, // UTF-16 surrogate
		"%FF%C3%A9":  true,
		"%C3x%A9":    false,
		"%25":        true,
		"%%41":       true,
		"%C3%A9%":    true,
		"abc%C3%A9z": true,
	} {
		if got := unescapesAsTerrariaSafeArgument(value); got != want {
			t.Errorf("unescapesAsTerrariaSafeArgument(%q) = %v, want %v", value, got, want)
		}
	}
}
