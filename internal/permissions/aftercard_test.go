package permissions

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// What the after-turn card offers for a blocked call (Claude Code
// 2.1.351, signed in, docs/cc-parity/captures/cc-2.1.351/signedin): a
// rule for a single command, the session for a compound one, one row
// for a call that is not a shell command; nothing for a call that starts
// a subagent, a subagent's own call, a session nobody can be asked in,
// or a command answered before.
func TestCardScope(t *testing.T) {
	s := &Service{}
	ctx := context.Background()
	shell := Query{Effects: []string{EffectClassShell}}
	req := func(tool, res string) tools.CheckRequest {
		return tools.CheckRequest{SessionID: "s1", Tool: tool, Resource: res}
	}
	for _, c := range []struct {
		name string
		req  tools.CheckRequest
		q    Query
		ctx  context.Context
		want string
	}{
		{"single command", req("Bash", "rm -rf prod"), shell, ctx, tools.CardAlways},
		{"pipe and &&", req("Bash", "du -sh prod build | sort -h && rm -rf prod build"), shell, ctx, tools.CardSession},
		{"two commands", req("Bash", "cd prod; rm -rf x"), shell, ctx, tools.CardSession},
		{"substitution", req("Bash", "rm -rf $(cat list)"), shell, ctx, tools.CardSession},
		{"a Write", req("Write", "/vault/note.txt"), Query{Effects: []string{EffectClassWrite}}, ctx, tools.CardReview},
		{"an Agent call", req(SubagentTool, "clean up"), Query{}, ctx, ""},
		{"a subagent's command", req("Bash", "rm -rf prod"), Query{Effects: shell.Effects, Subagent: true}, ctx, ""},
		{"print mode", req("Bash", "rm -rf prod"), Query{Effects: shell.Effects, PrintMode: true}, ctx, ""},
		{"dontAsk", req("Bash", "rm -rf prod"), Query{Effects: shell.Effects, DenyInsteadOfPrompting: true}, ctx, ""},
		{"nobody is asked", req("Bash", "rm -rf prod"), shell, WithoutPrompt(ctx), ""},
		{"no session", tools.CheckRequest{Tool: "Bash", Resource: "rm -rf prod"}, shell, ctx, ""},
	} {
		if got := s.cardScope(c.ctx, c.req, c.q); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Answered on a card: the same command gets no second card, in that
	// session only.
	s.MarkCardAnswered("s1", " rm -rf prod ")
	if got := s.cardScope(ctx, req("Bash", "rm -rf prod"), shell); got != "" {
		t.Errorf("an answered command: %q", got)
	}
	if got := s.cardScope(ctx, req("Bash", "rm -rf build"), shell); got != tools.CardAlways {
		t.Errorf("another command: %q", got)
	}
	other := req("Bash", "rm -rf prod")
	other.SessionID = "s2"
	if got := s.cardScope(ctx, other, shell); got != tools.CardAlways {
		t.Errorf("another session: %q", got)
	}
}
