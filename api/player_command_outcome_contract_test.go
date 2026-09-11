package api

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"terraria-panel/utils"
)

func TestPlayerCommandDispatchErrorKeepsOutcomeUnknownDistinctFromNotApplied(t *testing.T) {
	raw := errors.Join(utils.ErrProcessCommandOutcomeUnknown, utils.ErrProcessCommandTimeout)
	err := wrapPlayerCommandDispatchError(raw)

	if !errors.Is(err, ErrPlayerCommandDispatchUncertain) {
		t.Fatalf("dispatch error=%v, want ErrPlayerCommandDispatchUncertain", err)
	}
	if errors.Is(err, ErrPlayerCommandNotApplied) {
		t.Fatalf("outcome-unknown dispatch was misclassified as ErrPlayerCommandNotApplied: %v", err)
	}
	if !errors.Is(err, utils.ErrProcessCommandOutcomeUnknown) || !errors.Is(err, utils.ErrProcessCommandTimeout) {
		t.Fatalf("dispatch error=%v lost underlying transport sentinels", err)
	}
	if got := playerActionErrorStatus(err); got != http.StatusServiceUnavailable {
		t.Fatalf("outcome-unknown player status=%d, want %d", got, http.StatusServiceUnavailable)
	}
}

func TestPlayerCommandDispatchErrorKeepsKnownTimeoutNotApplied(t *testing.T) {
	err := wrapPlayerCommandDispatchError(utils.ErrProcessCommandTimeout)

	if !errors.Is(err, ErrPlayerCommandNotApplied) {
		t.Fatalf("known timeout error=%v, want ErrPlayerCommandNotApplied", err)
	}
	if errors.Is(err, ErrPlayerCommandDispatchUncertain) {
		t.Fatalf("known timeout was misclassified as dispatch uncertainty: %v", err)
	}
	if got := playerActionErrorStatus(err); got != http.StatusGatewayTimeout {
		t.Fatalf("known timeout player status=%d, want %d", got, http.StatusGatewayTimeout)
	}
}

func TestApplyPlayerBanStatePreservesDispatchUncertainty(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "online", "DispatchUncertain", false)
	player := &playerActionTarget{
		ID:     fixture.playerID,
		Name:   fixture.playerName,
		RoomID: fixture.room.ID,
	}
	raw := errors.Join(utils.ErrProcessCommandOutcomeUnknown, utils.ErrProcessCommandCanceled)

	err := applyPlayerBanState(player, true, "contract", func() error { return raw })
	if !errors.Is(err, ErrPlayerCommandDispatchUncertain) {
		t.Fatalf("ban dispatch error=%v, want ErrPlayerCommandDispatchUncertain", err)
	}
	if errors.Is(err, ErrPlayerCommandNotApplied) {
		t.Fatalf("ban dispatch uncertainty was misclassified as not-applied: %v", err)
	}
	if !errors.Is(err, utils.ErrProcessCommandOutcomeUnknown) || !errors.Is(err, utils.ErrProcessCommandCanceled) {
		t.Fatalf("ban dispatch error=%v lost underlying transport sentinels", err)
	}
	if got := playerActionErrorStatus(err); got != http.StatusServiceUnavailable {
		t.Fatalf("ban dispatch uncertainty status=%d, want %d", got, http.StatusServiceUnavailable)
	}
	assertPlayerActionState(t, fixture.playerID, false, 0)
}

func TestPlayerActionErrorStatusMapsProcessTransportSentinels(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "generation mismatch", err: utils.ErrProcessGenerationMismatch, want: http.StatusConflict},
		{name: "not running", err: utils.ErrProcessNotRunning, want: http.StatusConflict},
		{name: "registry identity changed", err: utils.ErrProcessRegistryIdentityChanged, want: http.StatusConflict},
		{name: "transport closed", err: utils.ErrProcessCommandTransportClosed, want: http.StatusConflict},
		{name: "short write", err: utils.ErrProcessCommandShortWrite, want: http.StatusServiceUnavailable},
		{name: "transport stuck", err: utils.ErrProcessCommandTransportStuck, want: http.StatusServiceUnavailable},
		{name: "invalid command", err: utils.ErrProcessCommandInvalid, want: http.StatusBadRequest},
		{name: "bare not applied", err: ErrPlayerCommandNotApplied, want: http.StatusServiceUnavailable},
		{
			name: "not applied keeps generation mismatch mapping",
			err:  fmt.Errorf("%w: %w", ErrPlayerCommandNotApplied, utils.ErrProcessGenerationMismatch),
			want: http.StatusConflict,
		},
		{
			name: "applied state uncertainty wins over timeout",
			err:  fmt.Errorf("%w: %w", ErrPlayerCommandAppliedStateUncertain, utils.ErrProcessCommandTimeout),
			want: http.StatusServiceUnavailable,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := playerActionErrorStatus(test.err); got != test.want {
				t.Fatalf("playerActionErrorStatus(%v)=%d, want %d", test.err, got, test.want)
			}
		})
	}
}
