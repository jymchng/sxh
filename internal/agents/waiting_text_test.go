package agents

import "testing"

// TestWaitingText: Claude Code's label of an agent waiting on its own
// background work (2.1.337 Eat/NRn; live 2.1.353 `waiting on 4
// subagents`, captures cc-2.1.353/agent-panel-tree; AGENT-11, AGENT-37).
func TestWaitingText(t *testing.T) {
	for _, tc := range []struct {
		w    Waiting
		want string
	}{
		{Waiting{Shells: 1}, "waiting on 1 shell"},
		{Waiting{Shells: 2, Monitors: 1}, "waiting on 1 shell, 1 monitor"},
		{Waiting{Shells: 2, Monitors: 2}, "waiting on 2 monitors"},
		{Waiting{Agents: 4}, "waiting on 4 subagents"},
		{Waiting{Shells: 1, Agents: 1, Descriptions: []string{"build"}}, "waiting on 1 shell, 1 subagent"},
		{Waiting{}, "waiting"},
	} {
		if got := tc.w.Text(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.w, got, tc.want)
		}
	}
}
