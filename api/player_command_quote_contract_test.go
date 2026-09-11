package api

import (
	"errors"
	"testing"

	"terraria-panel/utils"
)

func TestFormatPlayerConsoleArgumentQuotesParserSpecialCharacters(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "Alice", want: "Alice"},
		{name: "unicode", in: "玩家甲", want: "玩家甲"},
		{name: "space", in: "Alice Bob", want: `"Alice Bob"`},
		{name: "quote", in: `Alice"Bob`, want: `"Alice\"Bob"`},
		{name: "backslash", in: `Alice\Bob`, want: `"Alice\\Bob"`},
		{name: "punctuation", in: "Alice#1", want: `"Alice#1"`},
		{name: "preserve outer whitespace", in: " Alice ", want: `" Alice "`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := formatPlayerConsoleArgument(test.in); got != test.want {
				t.Fatalf("formatPlayerConsoleArgument(%q)=%q want=%q", test.in, got, test.want)
			}
		})
	}
}

func TestValidatePlayerCommandFieldRejectsOuterPlayerWhitespace(t *testing.T) {
	if err := validatePlayerCommandField("玩家名", " Alice "); err == nil {
		t.Fatal("player name with outer whitespace was accepted")
	}
	if err := validatePlayerCommandField("原因", " reason "); err != nil {
		t.Fatalf("non-identity reason with outer whitespace was rejected: %v", err)
	}
}

func TestBuildPlayerCommandsPreserveRuntimeGrammarAndQuoteArguments(t *testing.T) {
	tests := []struct {
		name       string
		roomType   string
		playerName string
		reason     string
		build      func(*playerActionTarget, string) (string, error)
		want       string
	}{
		{
			name:       "vanilla kick with ordinary name",
			roomType:   "vanilla",
			playerName: "Alice",
			build: func(player *playerActionTarget, _ string) (string, error) {
				return buildPlayerKickCommand(player)
			},
			want: "kick Alice",
		},
		{
			name:       "vanilla kick preserves spaces as one argument",
			roomType:   "vanilla",
			playerName: "Alice Bob",
			build: func(player *playerActionTarget, _ string) (string, error) {
				return buildPlayerKickCommand(player)
			},
			want: `kick "Alice Bob"`,
		},
		{
			name:       "tshock ban quotes player and reason",
			roomType:   "tshock",
			playerName: `Alice\Bob`,
			reason:     `griefing "evidence"`,
			build:      buildPlayerBanCommand,
			want:       `/ban add "Alice\\Bob" "griefing \"evidence\""`,
		},
		{
			name:       "tshock unban quotes unicode punctuation",
			roomType:   "tshock",
			playerName: "玩家#1",
			build: func(player *playerActionTarget, _ string) (string, error) {
				return buildPlayerUnbanCommandForTicket(player, 42)
			},
			want: `/ban del 42`,
		},
		{
			name:       "vanilla ban does not append unsupported reason syntax",
			roomType:   "vanilla",
			playerName: "Alice",
			reason:     "reason with spaces",
			build:      buildPlayerBanCommand,
			want:       "ban Alice",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			player := &playerActionTarget{Name: test.playerName, RoomType: test.roomType}
			got, err := test.build(player, test.reason)
			if err != nil {
				t.Fatalf("build command failed: %v", err)
			}
			if got != test.want {
				t.Fatalf("built command=%q want=%q", got, test.want)
			}
		})
	}
}

func TestBuildPlayerCommandsRejectSeparatorsAndOversizedNames(t *testing.T) {
	for _, test := range []struct {
		name string
		call func() (string, error)
	}{
		{
			name: "kick newline",
			call: func() (string, error) {
				return buildPlayerKickCommand(&playerActionTarget{Name: "Alice\nBob"})
			},
		},
		{
			name: "tshock ban reason NUL",
			call: func() (string, error) {
				return buildPlayerBanCommand(&playerActionTarget{Name: "Alice", RoomType: "tshock"}, "bad\x00reason")
			},
		},
		{
			name: "unban invalid ticket",
			call: func() (string, error) {
				return buildPlayerUnbanCommandForTicket(&playerActionTarget{Name: "Alice", RoomType: "tshock"}, 0)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := test.call(); err == nil {
				t.Fatal("malformed/oversized player command was accepted")
			}
		})
	}
}

func TestWrapPlayerCommandDispatchErrorTreatsWrittenGenerationFailureAsUncertain(t *testing.T) {
	raw := &utils.ProcessCommandError{
		PID:        123,
		Generation: 7,
		Written:    4,
		Cause:      utils.ErrProcessGenerationMismatch,
	}
	err := wrapPlayerCommandDispatchError(raw)
	if !errors.Is(err, ErrPlayerCommandDispatchUncertain) {
		t.Fatalf("written generation failure=%v, want dispatch uncertainty", err)
	}
	if errors.Is(err, ErrPlayerCommandNotApplied) {
		t.Fatalf("written generation failure=%v was misclassified as not-applied", err)
	}
}

func TestWrapPlayerCommandDispatchErrorTreatsAnyWrittenTransportFailureAsUncertain(t *testing.T) {
	tests := []struct {
		name  string
		cause error
	}{
		{name: "timeout", cause: utils.ErrProcessCommandTimeout},
		{name: "canceled", cause: utils.ErrProcessCommandCanceled},
		{name: "opaque", cause: errors.New("writer returned an opaque failure")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := &utils.ProcessCommandError{
				PID:        123,
				Generation: 7,
				Written:    1,
				Cause:      test.cause,
			}
			err := wrapPlayerCommandDispatchError(raw)
			if !errors.Is(err, ErrPlayerCommandDispatchUncertain) {
				t.Fatalf("written %s failure=%v, want dispatch uncertainty", test.name, err)
			}
			if errors.Is(err, ErrPlayerCommandNotApplied) {
				t.Fatalf("written %s failure=%v was misclassified as not-applied", test.name, err)
			}
		})
	}
}
