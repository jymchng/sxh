package application

import (
	"testing"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/session"
)

// Claude Code 2.1.337's choice of a subagent's mode (bundle: the Agent
// tool's call, shouldRunAsync): interactive sessions always background;
// a -p main session backgrounds unless run_in_background is false; a
// -p subagent runs its own subagents in the foreground unless it asks
// for the background; "background: true" frontmatter always wins.
func TestSubagentRunsInBackgroundAsClaudeCode(t *testing.T) {
	yes, no := true, false
	interactive := &session.Session{Config: map[string]string{}}
	headless := &session.Session{Config: map[string]string{ConfigEntrypoint: EntrypointHeadless}}
	headlessChild := &session.Session{Kind: session.KindSubagent, Config: map[string]string{ConfigEntrypoint: EntrypointHeadless}}
	bg := agents.Definition{Background: true}
	for _, c := range []struct {
		name   string
		parent *session.Session
		def    agents.Definition
		asked  *bool
		want   bool
	}{
		{"interactive default", interactive, agents.Definition{}, nil, true},
		{"interactive false", interactive, agents.Definition{}, &no, true},
		{"headless default", headless, agents.Definition{}, nil, true},
		{"headless false", headless, agents.Definition{}, &no, false},
		{"headless true", headless, agents.Definition{}, &yes, true},
		{"headless child default", headlessChild, agents.Definition{}, nil, false},
		{"headless child true", headlessChild, agents.Definition{}, &yes, true},
		{"frontmatter background", headless, bg, &no, true},
		{"frontmatter background child", headlessChild, bg, nil, true},
	} {
		if got := subagentRunsInBackground(c.parent, c.parent.Config[ConfigEntrypoint] == EntrypointHeadless, false, c.def, c.asked); got != c.want {
			t.Errorf("%s: background = %v, want %v", c.name, got, c.want)
		}
	}
	// Fork mode off (CLAUDE_CODE_FORK_SUBAGENT=0): the interactive
	// session offers run_in_background.
	if !subagentRunsInBackground(interactive, false, true, agents.Definition{}, nil) || subagentRunsInBackground(interactive, false, true, agents.Definition{}, &no) {
		t.Error("fork mode off: an interactive call follows run_in_background")
	}
}
