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

// OWN-051 (Claude Code 2.1.337 zXs, Nio, AUs): a 400k window of the
// user settings is raised to 2·load + 13000 + the answer's room when
// the load is over half of its threshold.
func TestRaiseForLoad(t *testing.T) {
	const model = "claude-opus-5-5"
	user := `{"modelSettings": {"claude-opus-5-5": {"autoCompactWindow": 400000}}}`
	flag := `{"autoCompactRaisedForLoad": true}`
	window, reserve := int64(400000), int64(20000)
	threshold := window - reserve - autoCompactBuffer // 367000; half 183500
	base := func() compactPolicy {
		return compactPolicy{Enabled: true, Window: 1000000, Configured: window, ConfiguredSource: "settings"}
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
	if got := m.raiseForLoad(&p, raiseSnap(t, user, flag), "s", model, window, threshold, reserve, raiseGate{headless: true}); got != want {
		t.Fatalf("raised = %d, want %d", got, want)
	}
	for name, c := range map[string]struct {
		user, flag  string
		remote      bool
		pol         func(*compactPolicy)
		interactive bool
	}{
		"no flag":           {user, "", false, nil, false},
		"flag false":        {user, `{"autoCompactRaisedForLoad": false}`, false, nil, false},
		"user file key":     {`{"autoCompactRaisedForLoad": true, "modelSettings": {"claude-opus-5-5": {"autoCompactWindow": 400000}}}`, "", false, nil, false},
		"remote":            {user, flag, true, nil, false},
		"interactive":       {user, flag, false, nil, true},
		"auto-compact off":  {user, flag, false, func(p *compactPolicy) { p.Enabled = false }, false},
		"window from env":   {user, flag, false, func(p *compactPolicy) { p.ConfiguredSource = "env" }, false},
		"no user window":    {`{}`, flag, false, nil, false},
		"model window only": {user, flag, false, func(p *compactPolicy) { p.Window = 400000 }, false},
	} {
		p := base()
		if c.pol != nil {
			c.pol(&p)
		}
		if got := m.raiseForLoad(&p, raiseSnap(t, c.user, c.flag), "s", model, window, threshold, reserve, raiseGate{remote: c.remote, headless: !c.interactive}); got != 0 {
			t.Errorf("%s: raised to %d", name, got)
		}
	}
	// A smaller prompt since the compaction keeps the load under half.
	m.trackLoad(cs, 150000)
	p = base()
	if got := m.raiseForLoad(&p, raiseSnap(t, user, flag), "s", model, window, threshold, reserve, raiseGate{headless: true}); got != 0 {
		t.Fatalf("raised with a prompt under half the threshold: %d", got)
	}
	// A compaction forgets the load.
	delete(m.loads, "s")
	if got := m.raiseForLoad(&p, raiseSnap(t, user, flag), "s", model, window, threshold, reserve, raiseGate{headless: true}); got != 0 {
		t.Fatal("raised without a measured load")
	}
}
