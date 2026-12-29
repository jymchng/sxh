package state

import "testing"

// OWN-129: the agent a session runs as, as the header and the prompt's
// rule name it (Claude Code 2.1.358, live, captures
// cc-2.1.358/session-marks: `@rev · <folder>` and `──── rev ─` under
// --agent rev, in the foreground and for a --bg job; `@claude` and
// `claude` for a task of the agents view and under --agent claude, for
// which sxh writes its own name; nothing for a --bg job without an
// agent or a session moved with /background).
func TestSessionAgent(t *testing.T) {
	for _, tc := range []struct {
		what string
		s    SessionInfo
		want string
	}{
		{"a plain session", SessionInfo{}, ""},
		{"--agent rev", SessionInfo{Config: map[string]string{"settings": `{"agent":"rev"}`}}, "rev"},
		{"--agent claude", SessionInfo{Config: map[string]string{"settings": `{"agent":" claude "}`}}, "sxh"},
		{"a task of the agents view", SessionInfo{Metadata: map[string]string{MetaStartedFrom: StartedFromAgents}}, "sxh"},
		{"a task of the agents view with other settings", SessionInfo{Config: map[string]string{"settings": `{"model":"opus"}`},
			Metadata: map[string]string{MetaStartedFrom: StartedFromAgents}}, "sxh"},
		{"a --bg job without an agent", SessionInfo{Config: map[string]string{"background": "true", "settings": `{"verbose":true}`}}, ""},
		{"settings that are no object", SessionInfo{Config: map[string]string{"settings": `nonsense`}}, ""},
	} {
		if got := SessionAgent(tc.s); got != tc.want {
			t.Errorf("%s: agent %q, want %q", tc.what, got, tc.want)
		}
		mark := ""
		if tc.want != "" {
			mark = "@" + tc.want
		}
		if got := HeaderMark(tc.s); got != mark {
			t.Errorf("%s: header mark %q, want %q", tc.what, got, mark)
		}
	}
}
