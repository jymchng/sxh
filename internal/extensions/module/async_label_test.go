package extmodule

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/hooks"
)

// OWN-122 (a-hook-async-context-order): what a background hook says
// reaches the model under Claude Code 2.1.358's words, its systemMessage
// too (live, parity runs oddhooks/pre-async-slow and pre-async-ctx).
func TestBackgroundHookAnswerWords(t *testing.T) {
	for _, tc := range []struct {
		o    hooks.Outcome
		want string
	}{
		{hooks.Outcome{JSON: true, SystemMessage: "later"}, "PreToolUse:Bash hook additional context: later"},
		{hooks.Outcome{JSON: true, AdditionalContext: "late context"}, "PreToolUse:Bash hook additional context: late context"},
		{hooks.Outcome{JSON: true}, ""},
	} {
		m := &Module{}
		m.asyncHookDone(hooks.PreToolUse, hooks.Payload{ToolName: "Bash"}, tc.o)
		if got := m.asyncNotice(context.Background(), ""); got != tc.want {
			t.Errorf("%+v: the model is told %q, want %q", tc.o, got, tc.want)
		}
	}
}
