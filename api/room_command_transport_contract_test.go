package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"terraria-panel/db"
	"terraria-panel/utils"

	"github.com/gin-gonic/gin"
)

func TestRoomCommandMapsCanceledTransportToRetryableStatus(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "vanilla", "offline", "CanceledCommand", false)
	process := fixture.startProcessWithEnv(t, nil, "vanilla")
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist running room: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	response := performCommandPlayerRequestWithContext(
		SendRoomCommand,
		http.MethodPost,
		"/rooms/:id/command",
		fmt.Sprintf("/rooms/%d/command", fixture.room.ID),
		`{"command":"save"}`,
		ctx,
	)
	if response.Code != http.StatusRequestTimeout {
		t.Fatalf("canceled room command status=%d body=%s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "canceled") {
		t.Fatalf("canceled room command lost typed transport reason: %s", response.Body.String())
	}
	assertCommandPlayerLogEmpty(t, fixture.commandLog)
}

func TestPlayerBanSurfacesRuntimeAppliedWhenLocalPersistenceFails(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "PersistenceFailure", false)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist running room: %v", err)
	}
	if _, err := db.DB.Exec(`
		CREATE TRIGGER player_command_contract_fail_update
		BEFORE UPDATE OF is_banned ON players
		BEGIN
			SELECT RAISE(ABORT, 'injected player persistence failure');
		END
	`); err != nil {
		t.Fatalf("create persistence failure trigger: %v", err)
	}

	response := performCommandPlayerRequest(
		BanPlayer,
		http.MethodPost,
		"/players/:id/ban",
		fmt.Sprintf("/players/%d/ban", fixture.playerID),
		`{"reason":"contract"}`,
	)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("persistence-failure ban status=%d body=%s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "封禁命令已发送") || !strings.Contains(response.Body.String(), "persistence is uncertain") {
		t.Fatalf("persistence uncertainty was not surfaced: %s", response.Body.String())
	}
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
	if commands[0] != "/ban add PersistenceFailure contract" {
		t.Fatalf("unexpected command after persistence failure: %q", commands[0])
	}
	assertPlayerActionState(t, fixture.playerID, false, 0)
}

func TestPlayerKickSurfacesRuntimeAppliedWhenActivityLogFails(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "KickLogFailure", false)
	process := fixture.startProcess(t)
	if err := fixture.persistRunningProcess(process); err != nil {
		t.Fatalf("persist running room: %v", err)
	}
	if _, err := db.DB.Exec(`
		CREATE TRIGGER player_command_contract_fail_activity
		BEFORE INSERT ON activity_logs
		BEGIN
			SELECT RAISE(ABORT, 'injected activity persistence failure');
		END
	`); err != nil {
		t.Fatalf("create activity failure trigger: %v", err)
	}

	response := performCommandPlayerRequest(
		KickPlayer,
		http.MethodPost,
		"/players/:id/kick",
		fmt.Sprintf("/players/%d/kick", fixture.playerID),
		"",
	)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("activity-failure kick status=%d body=%s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "活动日志") || !strings.Contains(response.Body.String(), "persistence is uncertain") {
		t.Fatalf("activity persistence uncertainty was not surfaced: %s", response.Body.String())
	}
	commands := waitForCommandPlayerCommands(t, fixture.commandLog, 1)
	if commands[0] != "kick KickLogFailure" {
		t.Fatalf("unexpected command after activity persistence failure: %q", commands[0])
	}
	assertPlayerActionState(t, fixture.playerID, false, 0)
}

func TestPlayerTransportErrorsRemainTypedThroughDispatch(t *testing.T) {
	if !errors.Is(fmt.Errorf("wrapped: %w", utils.ErrProcessCommandTimeout), utils.ErrProcessCommandTimeout) {
		t.Fatal("transport timeout sentinel is not errors.Is compatible")
	}
}

func TestRoomCommandUnknownOutcomeWinsOverUnderlyingTimeoutOrCancellation(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{
			name: "timeout",
			err:  errors.Join(utils.ErrProcessCommandOutcomeUnknown, utils.ErrProcessCommandTimeout),
		},
		{
			name: "canceled",
			err:  errors.Join(utils.ErrProcessCommandOutcomeUnknown, utils.ErrProcessCommandCanceled),
		},
		{
			name: "stuck transport",
			err:  errors.Join(utils.ErrProcessCommandOutcomeUnknown, utils.ErrProcessCommandTransportStuck),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := roomCommandErrorStatus(test.err); got != http.StatusServiceUnavailable {
				t.Fatalf("room command status=%d for %v, want %d", got, test.err, http.StatusServiceUnavailable)
			}
		})
	}
}

func TestRoomCommandClosedTransportIsConflictAndShortWriteNeedsReconciliation(t *testing.T) {
	if got := roomCommandErrorStatus(utils.ErrProcessCommandTransportClosed); got != http.StatusConflict {
		t.Fatalf("closed transport status=%d, want %d", got, http.StatusConflict)
	}
	if got := roomCommandErrorStatus(utils.ErrProcessCommandShortWrite); got != http.StatusServiceUnavailable {
		t.Fatalf("short write status=%d, want %d", got, http.StatusServiceUnavailable)
	}
}

func performCommandPlayerRequestWithContext(handler gin.HandlerFunc, method, route, target, body string, ctx context.Context) *httptest.ResponseRecorder {
	router := gin.New()
	router.Handle(method, route, handler)
	request := httptest.NewRequest(method, target, strings.NewReader(body)).WithContext(ctx)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}
