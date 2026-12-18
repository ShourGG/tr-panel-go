package api

import (
	"bytes"
	"fmt"
	"log"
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

// v1.5.4 wrote vanilla and TShock passwords unescaped, so Terraria decoded
// "%41" to "A". The password is now enforced as shown; a start of a room
// whose stored password is affected says so in the panel log.
func TestStartWarnsWhenAPercentPasswordIsNowEnforcedAsShown(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock"} {
		for _, tc := range []struct {
			password string
			warn     bool
		}{
			{password: "abc%41", warn: true},
			{password: "pa%2fss", warn: true},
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

				startRoomToLaunch(t, fixture, capture)
				warning := fmt.Sprintf("[WARN] 房间 #%d 的密码包含 %%XX 形式的字符", fixture.room.ID)
				if got := strings.Contains(output.String(), warning); got != tc.warn {
					t.Fatalf("warning logged=%v, want %v; log:\n%s", got, tc.warn, output.String())
				}
				if tc.warn && strings.Contains(output.String(), tc.password) {
					t.Fatalf("the warning must not print the room password; log:\n%s", output.String())
				}
			})
		}
	}
}
