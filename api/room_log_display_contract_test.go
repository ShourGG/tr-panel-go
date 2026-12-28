package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"

	"github.com/gin-gonic/gin"
)

const markedRoomLog = "[STDOUT] 正在侦听端口7777\n" +
	"[STDOUT+] <bob> hi\n" +
	"[STDOUT+] zed已加入。\n" +
	"[STDOUT?] alice已离开。\n" +
	"[STDERR+] at Terraria.Main.DedServ()\n" +
	"[STDERR?] x\n" +
	"[STDOUT] <bob> [STDOUT+] stays\n"

const displayedRoomLog = "[STDOUT] 正在侦听端口7777\n" +
	"[STDOUT] <bob> hi\n" +
	"[STDOUT] zed已加入。\n" +
	"[STDOUT] alice已离开。\n" +
	"[STDERR] at Terraria.Main.DedServ()\n" +
	"[STDERR] x\n" +
	"[STDOUT] <bob> [STDOUT+] stays\n"

// The room log keeps the capture class markers, but the console views and
// the file viewer show every captured line as "[STDOUT] " / "[STDERR] ".
func TestRoomLogViewsShowCapturedLinesWithoutClassMarkers(t *testing.T) {
	_, dataDir := configureFileMutationTest(t, 3)
	oldLogsDir := config.LogsDir
	config.LogsDir = filepath.Join(dataDir, "logs")
	t.Cleanup(func() { config.LogsDir = oldLogsDir })
	if err := os.MkdirAll(config.LogsDir, 0755); err != nil {
		t.Fatal(err)
	}
	logPath := config.RoomLogFile(3)
	if err := os.WriteFile(logPath, []byte(markedRoomLog), 0644); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/logs/server/:id", GetServerLogs)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/logs/server/3", nil))
	var logs struct {
		Data struct {
			Logs string `json:"logs"`
		} `json:"data"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &logs) != nil {
		t.Fatalf("GET server logs status=%d body=%s", response.Code, response.Body.String())
	}
	if want := strings.TrimSuffix(displayedRoomLog, "\n"); logs.Data.Logs != want {
		t.Fatalf("server logs=%q\nwant %q", logs.Data.Logs, want)
	}

	response = performFileMutationJSONRequest(t, ReadFile, http.MethodGet, "/mutation?path=logs%2Froom-3.log", "")
	var file struct {
		Data struct {
			Content string `json:"content"`
		} `json:"data"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &file) != nil {
		t.Fatalf("read room log status=%d body=%s", response.Code, response.Body.String())
	}
	if file.Data.Content != displayedRoomLog {
		t.Fatalf("file viewer content=%q\nwant %q", file.Data.Content, displayedRoomLog)
	}
	if raw, err := os.ReadFile(logPath); err != nil || string(raw) != markedRoomLog {
		t.Fatalf("room log on disk=%q err=%v, want the markers kept", raw, err)
	}

	// Saving the shown text back would rewrite every marker; the room log
	// is read-only in the file manager.
	body, _ := json.Marshal(map[string]string{"path": "logs/room-3.log", "content": displayedRoomLog})
	response = performFileMutationJSONRequest(t, WriteFile, http.MethodPost, "/mutation", string(body))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("save room log status=%d body=%s, want 400", response.Code, response.Body.String())
	}
	if raw, err := os.ReadFile(logPath); err != nil || string(raw) != markedRoomLog {
		t.Fatalf("room log on disk after a refused save=%q err=%v", raw, err)
	}
	// Other files under logs/ stay writable.
	response = performFileMutationJSONRequest(t, WriteFile, http.MethodPost, "/mutation", `{"path":"logs/notes.txt","content":"x"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("save logs/notes.txt status=%d body=%s", response.Code, response.Body.String())
	}

	// Other files that merely contain marker-like text are shown verbatim.
	other := filepath.Join(dataDir, "rooms", "room-3", "notes.log")
	if err := os.MkdirAll(filepath.Dir(other), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte(markedRoomLog), 0644); err != nil {
		t.Fatal(err)
	}
	response = performFileMutationJSONRequest(t, ReadFile, http.MethodGet, "/mutation?path=rooms%2Froom-3%2Fnotes.log", "")
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &file) != nil || file.Data.Content != markedRoomLog {
		t.Fatalf("other file status=%d content=%q, want it unchanged", response.Code, file.Data.Content)
	}
}
