package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"terraria-panel/models"
	"terraria-panel/scheduler"

	"github.com/gin-gonic/gin"
)

func (fixture *roomDeletionAPIFixture) restart() *httptest.ResponseRecorder {
	return fixture.request(http.MethodPost, fmt.Sprintf("/rooms/%d/restart", fixture.room.ID))
}

// A restart runs the start lifecycle without a client and used to wrap the
// start's reply into a 500 "start room returned HTTP 409: {json}", which the
// room list showed verbatim instead of the WORLD_NOT_FOUND explanation.
func TestRestartRoomAnswersWithTheStartRefusal(t *testing.T) {
	for _, serverType := range []string{"vanilla", "tshock", "tmodloader"} {
		t.Run(serverType, func(t *testing.T) {
			fixture := newRoomStartFixture(t, serverType, func(*models.Room) {})
			setFixtureRoomWorldSource(t, fixture, roomWorldSourceExisting)
			fixture.router.POST("/rooms/:id/restart", RestartRoom)
			capture := installTModLoaderLaunchCapture(t)

			start := fixture.start()
			restart := fixture.restart()
			if restart.Code != http.StatusConflict || restart.Code != start.Code || restart.Body.String() != start.Body.String() {
				t.Fatalf("RESTART = %d %s, want the START reply %d %s", restart.Code, restart.Body.String(), start.Code, start.Body.String())
			}
			if contentType := restart.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
				t.Fatalf("RESTART content type = %q, want JSON", contentType)
			}
			var body roomWorldStartRefusal
			if err := json.Unmarshal(restart.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode restart reply %q: %v", restart.Body.String(), err)
			}
			if body.Success == nil || *body.Success || body.Code != roomWorldNotFoundCode || body.WorldFile != fixture.room.WorldFile ||
				!strings.Contains(body.Message, "不会改为生成一个新世界") || strings.Contains(body.Message, "HTTP") {
				t.Fatalf("RESTART reply %+v, want the WORLD_NOT_FOUND explanation", body)
			}
			if capture.calls != 0 {
				t.Fatalf("server launched %d time(s) although the world is missing", capture.calls)
			}

			// Scheduled restarts only log the error: it is the reply's message.
			err := RestartRoomByID(fixture.room.ID)
			var reply *roomStartReplyError
			if !errors.As(err, &reply) || reply.Status != http.StatusConflict || reply.Code != roomWorldNotFoundCode {
				t.Fatalf("RestartRoomByID error = %#v, want the 409 %s start reply", err, roomWorldNotFoundCode)
			}
			text := err.Error()
			if !strings.Contains(text, roomWorldNotFoundCode) || !strings.Contains(text, body.Message) ||
				strings.Contains(text, "{") || strings.Contains(text, "returned HTTP") {
				t.Fatalf("scheduled restart error %q is not the readable start message", text)
			}
			// The scheduler stores this text as the task's last run error.
			taskErr := scheduler.NewRestartHandler(roomStorage, RestartRoomByID).RestartRoom(fixture.room.ID)
			if taskErr == nil || !strings.Contains(taskErr.Error(), body.Message) || strings.Contains(taskErr.Error(), "{") {
				t.Fatalf("scheduled restart task error = %v, want the readable start message", taskErr)
			}
		})
	}
}

// A start that fails without a code (models.ErrorResponse) is passed through
// the same way, keeping its status instead of a generic 500 wrapper.
func TestRestartRoomAnswersWithTheStartFailure(t *testing.T) {
	fixture := newRoomStartFixture(t, "vanilla", func(*models.Room) {})
	setFixtureRoomWorldSource(t, fixture, "")
	fixture.router.POST("/rooms/:id/restart", RestartRoom)
	installTModLoaderLaunchCapture(t)

	restart := fixture.restart()
	var body models.Response
	if err := json.Unmarshal(restart.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode restart reply %q: %v", restart.Body.String(), err)
	}
	want := "启动失败: " + errTModLoaderLaunchCaptured.Error()
	if restart.Code != http.StatusInternalServerError || body.Success || body.Error != want {
		t.Fatalf("RESTART = %d %s, want 500 with error %q", restart.Code, restart.Body.String(), want)
	}
	if text := RestartRoomByID(fixture.room.ID).Error(); text != "启动房间失败："+want {
		t.Fatalf("scheduled restart error = %q", text)
	}
}

func TestRoomStartReplyErrorReadsEveryReplyShape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name      string
		reply     func(*gin.Context)
		wantCode  string
		wantError string
	}{
		{
			name: "error response",
			reply: func(c *gin.Context) {
				c.JSON(http.StatusBadRequest, models.ErrorResponse("房间配置无效: 世界种子不能包含换行符"))
			},
			wantError: "启动房间失败：房间配置无效: 世界种子不能包含换行符",
		},
		{
			name: "coded response",
			reply: func(c *gin.Context) {
				c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "ROOM_PROCESS_RECONCILIATION_FAILED", "message": "无法确认进程状态"})
			},
			wantCode:  "ROOM_PROCESS_RECONCILIATION_FAILED",
			wantError: "启动房间失败（ROOM_PROCESS_RECONCILIATION_FAILED）：无法确认进程状态",
		},
		{
			name:      "no body",
			reply:     func(c *gin.Context) { c.Status(http.StatusInternalServerError) },
			wantError: "启动房间失败：HTTP 500",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			tc.reply(context)
			context.Writer.WriteHeaderNow()
			reply := newRoomStartReplyError(recorder)
			if reply.Status != recorder.Code || reply.Code != tc.wantCode || reply.Error() != tc.wantError {
				t.Fatalf("reply = %+v (%q), want code %q error %q", reply, reply.Error(), tc.wantCode, tc.wantError)
			}

			// The HTTP restart answers with the original status and body.
			forwarded := httptest.NewRecorder()
			forwardContext, _ := gin.CreateTestContext(forwarded)
			if !respondRoomStartReply(forwardContext, fmt.Errorf("wrapped: %w", reply)) {
				t.Fatal("a wrapped start reply was not recognised")
			}
			forwardContext.Writer.WriteHeaderNow()
			if forwarded.Code != recorder.Code || forwarded.Body.String() != recorder.Body.String() {
				t.Fatalf("forwarded %d %q, want %d %q", forwarded.Code, forwarded.Body.String(), recorder.Code, recorder.Body.String())
			}
		})
	}
	if respondRoomStartReply(nil, errors.New("other")) {
		t.Fatal("an unrelated error was treated as a start reply")
	}
}
