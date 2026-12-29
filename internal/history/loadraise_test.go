package history

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
)

func raiseSnap(t *testing.T, user, inline string) *settings.Snapshot {
	t.Helper()
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(dir, "user.json")
	if err := os.WriteFile(userFile, []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	st := settings.NewStore(settings.Paths{User: userFile}, nil, dir)
	return st.SnapshotFor(settings.Request{Workspace: ws, Trusted: true, Inline: inline})
}

// OWN-051, COMPACT-29 (Claude Code 2.1.358, live): the 400k window of
// a 1M model that nobody configured is raised to 2·load + 13000 + the
// answer's room when the load is over half of its threshold, in any
// session; a configured window never is, whatever
// autoCompactRaisedForLoad says.
func TestRaiseForLoad(t *testing.T) {
	const model = "claude-opus-5-5"
	user := `{}`
	flag := ``
	window, reserve := int64(400000), int64(20000)
	threshold := window - reserve - autoCompactBuffer // 367000; half 183500
	base := func() compactPolicy {
		return compactPolicy{Enabled: true, Window: 1000000, AutoWindow: window, Source: "experiment"}
	}
	m := &Module{}
	// The load is measured on a model call: prompt minus conversation.
	msgs := []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "CLAUDE.md contents"}, providers.TextBlock{Text: "hello"}}},
		{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "skills listing"}}},
	}
	cs := &agent.CallState{TurnInfo: agent.TurnInfo{SessionID: "s"}, Request: &providers.Request{Model: model, Messages: msgs}, Dynamic: []string{"CLAUDE.md contents"}}
	m.trackLoad(cs, 200000)
	conv := EstimateMessage(providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hello"}}})
	if got := m.loads["s"]; got.minPrompt != 200000 || got.load != 200000-conv {
		t.Fatalf("track = %+v (conversation %d)", got, conv)
	}
	load := 200000 - conv
	want := min(2*load+autoCompactBuffer+reserve, 1000000)

	p := base()
	if got := m.raiseForLoad(&p, raiseSnap(t, user, flag), "s", model, window, threshold, reserve, raiseGate{}); got != want {
		t.Fatalf("raised = %d, want %d", got, want)
	}
	// The setting changes nothing.
	for _, f := range []string{`{"autoCompactRaisedForLoad": false}`, `{"autoCompactRaisedForLoad": true}`} {
		p := base()
		if got := m.raiseForLoad(&p, raiseSnap(t, user, f), "s", model, window, threshold, reserve, raiseGate{}); got != want {
			t.Errorf("%s: raised = %d, want %d", f, got, want)
		}
	}
	for name, c := range map[string]struct {
		remote bool
		pol    func(*compactPolicy)
	}{
		"remote":               {true, nil},
		"auto-compact off":     {false, func(p *compactPolicy) { p.Enabled = false }},
		"window from settings": {false, func(p *compactPolicy) { p.Configured, p.ConfiguredSource = 400000, "settings" }},
		"window from env":      {false, func(p *compactPolicy) { p.Configured, p.ConfiguredSource = 400000, "env" }},
		"ratio":                {false, func(p *compactPolicy) { p.Ratio = 0.8 }},
		"model window only":    {false, func(p *compactPolicy) { p.Window = 400000 }},
	} {
		p := base()
		if c.pol != nil {
			c.pol(&p)
		}
		if got := m.raiseForLoad(&p, raiseSnap(t, user, flag), "s", model, window, threshold, reserve, raiseGate{remote: c.remote}); got != 0 {
			t.Errorf("%s: raised to %d", name, got)
		}
	}
	// A smaller prompt since the compaction keeps the load under half.
	m.trackLoad(cs, 150000)
	p = base()
	if got := m.raiseForLoad(&p, raiseSnap(t, user, flag), "s", model, window, threshold, reserve, raiseGate{}); got != 0 {
		t.Fatalf("raised with a prompt under half the threshold: %d", got)
	}
	// A compaction forgets the load.
	delete(m.loads, "s")
	if got := m.raiseForLoad(&p, raiseSnap(t, user, flag), "s", model, window, threshold, reserve, raiseGate{}); got != 0 {
		t.Fatal("raised without a measured load")
	}
}
