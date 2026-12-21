package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// After an API error, Claude Code 2.1.339 says in the empty prompt what
// to do next; the next prompt takes it away.
func TestErrorPlaceholder(t *testing.T) {
	for _, tc := range []struct {
		meta map[string]string
		code string
		want string
	}{
		{map[string]string{"error_class": "billing_error", "error_message": "x"}, "", placeholderFixed},
		{map[string]string{"error_class": "overloaded", "error_message": "x"}, "", placeholderTryAgain},
		{map[string]string{"error_api": "tool_history_mismatch", "error_message": "x"}, "", placeholderRewind},
		{map[string]string{"error_api": "usage_limit_reached", "error_message": "x"}, "", ""},
		{map[string]string{"error_class": "invalid_request", "error_status": "413", "error_message": "x"}, "", placeholderRewind},
		{map[string]string{"error_status": "451", "error_class": "overloaded", "error_message": "x"}, "", ""},
		{map[string]string{"error_message": "x"}, "auth", placeholderFixed},
		{map[string]string{"error_message": "x", "error_status": "400"}, "bad_request", ""},
		{map[string]string{}, "", ""},
		// turn.failed carries the class (feature turn_error_class): the
		// message text is never read.
		{map[string]string{"error_class": "billing_error", "error_message": "Credit balance is too low", "error_status": "400"}, "bad_request", placeholderFixed},
		{map[string]string{"error_api": "prompt_too_long", "error_class": "invalid_request", "error_message": "Prompt is too long", "error_status": "400"}, "bad_request", placeholderFixed},
		{map[string]string{"error_message": "Credit balance is too low", "error_status": "400"}, "bad_request", ""},
	} {
		if got := errorRemedy(tc.meta, tc.code); got != tc.want {
			t.Errorf("%v %q: %q, want %q", tc.meta, tc.code, got, tc.want)
		}
	}
	f := newTUI4Fixture(t, nil)
	f.emit(f.ev("turn.failed", map[string]any{"turn_id": "t9", "status": "FAILED", "error": "raw", "error_code": "billing",
		"error_message": "Credit balance too low · Add funds: https://platform.claude.com/spending/billing", "error_class": "billing_error"}))
	// Claude Code 2.1.352's words (parity run errors/credit.tui).
	if got := f.m.comp.Placeholder(); got != "Once fixed, send a message" {
		t.Fatalf("placeholder %q", got)
	}
	if placeholderTryAgain != "Send a message to try again" {
		t.Fatalf("try-again placeholder %q", placeholderTryAgain)
	}
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t10"}))
	if got := f.m.comp.Placeholder(); got != "" {
		t.Fatalf("placeholder after the next turn %q", got)
	}
}

// D348-09 (Claude Code 2.1.351, live): a turn a background notice
// started that fails leaves the prompt as it is; there is no message to
// resend.
func TestErrorPlaceholderNotForNotices(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	st := f.ev("turn.started", map[string]any{"turn_id": "t11"})
	st.Turn = &state.Turn{ID: "t11", Status: state.TurnRunning, Metadata: map[string]string{"source": "task_notification"}}
	f.emit(st)
	f.emit(f.ev("turn.failed", map[string]any{"turn_id": "t11", "status": "FAILED", "error_code": "rate_limit",
		"error_message": "API Error: Request rejected (429)", "error_class": "rate_limit", "error_status": 429}))
	if got := f.m.comp.Placeholder(); got != "" {
		t.Fatalf("placeholder %q after a notice's turn failed", got)
	}
}
