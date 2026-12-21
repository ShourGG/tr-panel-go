package websocket

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// Room logs keep the capture class markers; the log streams show every
// captured line as "[STDOUT] " / "[STDERR] ". The plugin server's PTY log
// (room 0) is sent unchanged.
func TestWebsocketRoomLogLinesHideClassMarkers(t *testing.T) {
	for _, testCase := range []struct {
		roomID int
		line   string
		want   string
	}{
		{1, "[STDOUT+] <bob> hi", "[STDOUT] <bob> hi"},
		{1, "[STDOUT?] zed已加入。", "[STDOUT] zed已加入。"},
		{1, "[STDERR+] at x", "[STDERR] at x"},
		{1, "[STDERR?] y", "[STDERR] y"},
		{1, "[STDOUT] z", "[STDOUT] z"},
		{0, "[STDOUT+] plugin text", "[STDOUT+] plugin text"},
	} {
		if got := websocketLogLine(testCase.roomID, testCase.line); got != testCase.want {
			t.Fatalf("websocketLogLine(%d, %q)=%q, want %q", testCase.roomID, testCase.line, got, testCase.want)
		}
	}
}

const websocketMarkedRoomLog = "[STDOUT] 正在侦听端口7777\n" +
	"[STDOUT+] <bob> hi\n" +
	"[STDOUT+] zed已加入。\n" +
	"[STDOUT?] alice已离开。\n" +
	"[STDERR+] at Terraria.Main.DedServ()\n" +
	"[STDERR?] x\n"

var websocketDisplayedRoomLog = []string{
	"[STDOUT] 正在侦听端口7777",
	"[STDOUT] <bob> hi",
	"[STDOUT] zed已加入。",
	"[STDOUT] alice已离开。",
	"[STDERR] at Terraria.Main.DedServ()",
	"[STDERR] x",
}

type websocketLogTestServer struct {
	server   *httptest.Server
	logPath  string
	finished chan string
}

// newWebsocketLogTestServer serves the three websocket handlers that send
// room log lines over a temporary logs directory holding a marked room log.
// Each handler reports on finished when it has returned, so the test can
// wait until the handler has released the log before the directory goes.
func newWebsocketLogTestServer(t *testing.T, roomID int) *websocketLogTestServer {
	t.Helper()
	oldLogsDir := config.LogsDir
	config.LogsDir = t.TempDir()
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
	fixture := &websocketLogTestServer{logPath: config.RoomLogFile(roomID), finished: make(chan string, 8)}
	if err := os.WriteFile(fixture.logPath, []byte(websocketMarkedRoomLog), 0644); err != nil {
		t.Fatalf("write room log: %v", err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handle := func(name string, handler gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			defer func() { fixture.finished <- name }()
			handler(c)
		}
	}
	router.GET("/ws", handle("client", HandleWebSocket))
	router.GET("/ws/logs/:id", handle("room", HandleRoomLogs))
	router.GET("/ws/server/logs", handle("server", HandleServerLogs))
	fixture.server = httptest.NewServer(router)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (fixture *websocketLogTestServer) dial(t *testing.T, path string) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(fixture.server.URL, "http") + path
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", path, err)
	}
	return conn
}

// closeAndWait closes the client side and waits until the handler returned.
func (fixture *websocketLogTestServer) closeAndWait(t *testing.T, conn *websocket.Conn, handler string) {
	t.Helper()
	_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	_ = conn.Close()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case name := <-fixture.finished:
			if name == handler {
				return
			}
		case <-deadline:
			t.Fatalf("the %s handler did not return after the client closed", handler)
		}
	}
}

func (fixture *websocketLogTestServer) appendLine(t *testing.T, line string) {
	t.Helper()
	file, err := os.OpenFile(fixture.logPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open room log: %v", err)
	}
	defer file.Close()
	if _, err := file.WriteString(line + "\n"); err != nil {
		t.Fatalf("append room log: %v", err)
	}
}

type websocketTestMessage struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// readLogMessages reads messages until stop accepts one or the deadline
// passes, and returns the "log" messages it saw.
func readLogMessages(t *testing.T, conn *websocket.Conn, deadline time.Time, stop func(websocketTestMessage) bool) ([]string, bool) {
	t.Helper()
	var logs []string
	for {
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			return logs, false
		}
		var message websocketTestMessage
		if err := json.Unmarshal(data, &message); err != nil {
			t.Fatalf("message %q: %v", data, err)
		}
		if message.Type == "log" {
			logs = append(logs, message.Message)
		}
		if stop(message) {
			return logs, true
		}
	}
}

func assertNoClassMarkers(t *testing.T, path string, logs []string) {
	t.Helper()
	for _, message := range logs {
		if strings.Contains(message, "[STDOUT+]") || strings.Contains(message, "[STDOUT?]") ||
			strings.Contains(message, "[STDERR+]") || strings.Contains(message, "[STDERR?]") {
			t.Fatalf("%s sent a class marker: %q", path, message)
		}
	}
}

// tailUntilSeen appends marked lines until one of them arrives through the
// tail of the stream (the tail seeks to the end asynchronously, so a line
// appended too early is never sent), and checks every log message on the way.
//
// The connection is read by one goroutine with one deadline for the whole
// wait, while this goroutine keeps appending lines. A gorilla/websocket
// connection is unusable after a read times out: every later read fails at
// once, and the 1000th panics. So the wait must never time out a read and
// then read again.
func (fixture *websocketLogTestServer) tailUntilSeen(t *testing.T, conn *websocket.Conn, path string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	_ = conn.SetReadDeadline(deadline)
	messages := make(chan websocketTestMessage)
	readErr := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				readErr <- err
				return
			}
			var message websocketTestMessage
			if err := json.Unmarshal(data, &message); err != nil {
				readErr <- fmt.Errorf("message %q: %v", data, err)
				return
			}
			select {
			case messages <- message:
			case <-stop:
				return
			}
		}
	}()

	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	attempt := 0
	fixture.appendLine(t, fmt.Sprintf("[STDOUT?] tail-%d已加入。", attempt))
	for {
		select {
		case message := <-messages:
			if message.Type != "log" {
				continue
			}
			assertNoClassMarkers(t, path, []string{message.Message})
			if strings.Contains(message.Message, "tail-") {
				if !strings.HasPrefix(message.Message, "[STDOUT] tail-") {
					t.Fatalf("%s tailed %q, want the line shown as [STDOUT]", path, message.Message)
				}
				return
			}
		case <-ticker.C:
			attempt++
			fixture.appendLine(t, fmt.Sprintf("[STDOUT?] tail-%d已加入。", attempt))
		case err := <-readErr:
			t.Fatalf("%s never tailed an appended line (%d appended): %v", path, attempt+1, err)
		}
	}
}

// Every path that sends room log lines to the web UI (history and tail of the
// room log stream, history and tail of the server log stream, and the
// subscribe history of /ws) shows them without class markers.
func TestWebsocketRoomLogStreamsHideClassMarkers(t *testing.T) {
	const roomID = 5

	t.Run("room log stream", func(t *testing.T) {
		fixture := newWebsocketLogTestServer(t, roomID)
		path := fmt.Sprintf("/ws/logs/%d", roomID)
		conn := fixture.dial(t, path)
		logs, live := readLogMessages(t, conn, time.Now().Add(10*time.Second), func(message websocketTestMessage) bool {
			return message.Type == "info" && strings.Contains(message.Message, "开始实时推送日志")
		})
		if !live {
			t.Fatalf("%s did not start tailing; history %q", path, logs)
		}
		if strings.Join(logs, "\n") != strings.Join(websocketDisplayedRoomLog, "\n") {
			t.Fatalf("%s history=%q\nwant %q", path, logs, websocketDisplayedRoomLog)
		}
		fixture.tailUntilSeen(t, conn, path)
		fixture.closeAndWait(t, conn, "room")
	})

	t.Run("server log stream", func(t *testing.T) {
		fixture := newWebsocketLogTestServer(t, roomID)
		conn := fixture.dial(t, "/ws/server/logs")
		history := 0
		logs, complete := readLogMessages(t, conn, time.Now().Add(10*time.Second), func(message websocketTestMessage) bool {
			if message.Type == "log" {
				history++
			}
			return history == len(websocketDisplayedRoomLog)
		})
		if !complete || strings.Join(logs, "\n") != strings.Join(websocketDisplayedRoomLog, "\n") {
			t.Fatalf("server log history=%q\nwant %q", logs, websocketDisplayedRoomLog)
		}
		fixture.tailUntilSeen(t, conn, "/ws/server/logs")
		fixture.closeAndWait(t, conn, "server")
	})

	t.Run("subscribe history", func(t *testing.T) {
		fixture := newWebsocketLogTestServer(t, roomID)
		conn := fixture.dial(t, "/ws")
		if err := conn.WriteJSON(map[string]interface{}{"type": "subscribe", "roomId": roomID}); err != nil {
			t.Fatalf("subscribe: %v", err)
		}
		history := 0
		logs, complete := readLogMessages(t, conn, time.Now().Add(10*time.Second), func(message websocketTestMessage) bool {
			if message.Type == "log" {
				history++
			}
			return history == len(websocketDisplayedRoomLog)
		})
		if !complete || strings.Join(logs, "\n") != strings.Join(websocketDisplayedRoomLog, "\n") {
			t.Fatalf("subscribe history=%q\nwant %q", logs, websocketDisplayedRoomLog)
		}
		fixture.closeAndWait(t, conn, "client")
	})
}
