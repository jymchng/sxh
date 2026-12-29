package history

import (
	"os"
	"path/filepath"
	"strings"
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
		{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "The following skills are available for use with the Skill tool:\n- x"}}},
	}
	cs := &agent.CallState{TurnInfo: agent.TurnInfo{SessionID: "s"}, Request: &providers.Request{Model: model, Messages: msgs}, Dynamic: []string{"CLAUDE.md contents"}}
	m.trackLoad(cs, 200000)
	// "hello": two quarter-tokens and a third more (Claude Code's count
	// for the load, TestConversationTokensAsClaudeCode); the listing and
	// the instructions are load.
	conv := int64(3)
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

// OWN-122, COMPACT-29: the raise is told before the first request that
// would have been compacted without it, once for each value (Claude
// Code 2.1.358, live, parity run autocompact/raised: not after a
// response of 300000 tokens, after the one of 400000).
func TestRaiseToTell(t *testing.T) {
	m := &Module{}
	pol := compactPolicy{RaisedFrom: 400000, RaisedOver: 367000, Configured: 631900}
	if m.raiseToTell("s", pol, 300000) {
		t.Error("told under the threshold of the window that was raised")
	}
	if !m.raiseToTell("s", pol, 400000) {
		t.Error("not told at the first request the raise matters for")
	}
	if m.raiseToTell("s", pol, 410000) {
		t.Error("told twice")
	}
	pol.Configured = 700000
	if !m.raiseToTell("s", pol, 410000) {
		t.Error("a new value was not told")
	}
	if m.raiseToTell("s", compactPolicy{Configured: 400000}, 410000) {
		t.Error("told without a raise")
	}
}

// OWN-122, COMPACT-30: the conversation's part of a request, for the
// load, is counted as Claude Code 2.1.358 counts it (live, probes a1 to
// e4 and x0 to x6 of 2026-12-29): a third of a token a character of the
// prompts, the tool calls, the tool results and the notices that are
// neither listings nor the date.
func TestConversationTokensAsClaudeCode(t *testing.T) {
	text := func(role providers.Role, parts ...string) providers.Message {
		m := providers.Message{Role: role}
		for _, p := range parts {
			m.Blocks = append(m.Blocks, providers.TextBlock{Text: p})
		}
		return m
	}
	env := "# Environment\n" + strings.Repeat("e", 787)
	model := "You are powered by the model named " + strings.Repeat("m", 92)
	date := "Today's date is 2026-12-29."
	first := []providers.Message{
		text(providers.RoleUser, "instructions", "parity a2: go"),
		text(providers.RoleSystem, env, model,
			"The following deferred tools are now available via ToolSearch. "+strings.Repeat("d", 300),
			"Available agent types for the Agent tool:\n"+strings.Repeat("a", 1500),
			"The following skills are available for use with the Skill tool:\n"+strings.Repeat("s", 6000), date),
	}
	// Claude Code: 341 tokens, give or take 5 (the raised window passes
	// from 632k to 632.1k between first responses of 299861 and 299871
	// tokens, probes x0 to x6: 2·(299866−341)+33000 = 632050): the
	// prompt of 13 characters, the environment of 801 and the model of
	// 127, each notice with its 37 characters of tags; not the date,
	// whose 21 tokens would make it 362.
	got := conversationTokens(first, []string{"instructions"})
	if got < 336 || got > 342 {
		t.Errorf("first request: %d tokens, want about 339", got)
	}
	if without := conversationTokens([]providers.Message{first[0], text(providers.RoleSystem, env, model)}, []string{"instructions"}); without != got {
		t.Errorf("the listings and the date are counted: %d with them, %d without", got, without)
	}
	if raised := 2*(300000-got) + 33000; raised < 632250 || raised >= 632350 {
		t.Errorf("raised window %d: not 632.3k", raised)
	}
	// A tool call and its result: a third of their characters (6019
	// and 6001 characters: 624.3k).
	round := append(append([]providers.Message(nil), first...),
		providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{Name: "Bash", Input: []byte(`{"command":"echo ` + strings.Repeat("y", 6000) + `"}`)}}},
		providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{Content: strings.Repeat("y", 6000) + "\n"}}})
	if raised := 2*(300000-conversationTokens(round, []string{"instructions"})) + 33000; raised < 624250 || raised >= 624350 {
		t.Errorf("raised window with a round %d: not 624.3k", raised)
	}
	// The summary of a compaction is load.
	if n := conversationTokens([]providers.Message{text(providers.RoleUser, summaryPreamble+" x")}, nil); n != 0 {
		t.Errorf("summary counted: %d", n)
	}
}
