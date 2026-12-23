package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Knowledge 06:133 (Claude Code 2.1.346, capture cc-2.1.346/roster): a
// child that starts while named agents run gets their names in the last
// text block of its first user message; the first named child gets none.
func TestRosterOfNamedSiblingsAtAChildsStart(t *testing.T) {
	h := start(t)
	agent := func(name, prompt string) []byte {
		b, _ := json.Marshal(map[string]any{"description": name + " work", "prompt": prompt, "name": name, "subagent_type": "general-purpose", "run_in_background": true})
		return b
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "a1", Name: "Agent", Args: agent("alpha", "CHILD alpha work")}),
			calls(fake.ToolCall{ID: "a2", Name: "Agent", Args: agent("beta", "CHILD beta work")}),
			text("started"),
		}},
		{Name: "alpha", Match: "^CHILD alpha work", Steps: []fake.ScriptStep{{Text: []string{"alpha done"}, Hold: "alpha-hold"}}},
		{Name: "beta", Match: "^CHILD beta work", Steps: []fake.ScriptStep{text("beta done")}},
	}})
	p := h.headlessSession("root", "controller")
	h.waitTurn(p, h.submit(p, "go"), "COMPLETED")
	h.eventually("beta ran", func() bool { return len(h.d.Fake().RequestsFor("beta")) > 0 })
	h.d.Fake().Release("alpha-hold")

	last := func(rule string) string {
		blocks := h.req(rule, 0).Messages[0].Blocks
		tb, _ := blocks[len(blocks)-1].(providers.TextBlock)
		return tb.Text
	}
	want := "<system-reminder>\nOther agents active in this session, addressable via SendMessage({to: name, message}): main, alpha.\n</system-reminder>"
	if application.RosterReminderText([]string{"main", "alpha"}) != want {
		t.Fatalf("roster text = %q", application.RosterReminderText([]string{"main", "alpha"}))
	}
	if got := last("beta"); got != want {
		t.Fatalf("beta's first message ends with %q, want the roster", got)
	}
	if got := last("alpha"); strings.Contains(got, "Other agents active") {
		t.Fatalf("alpha, the first named child, got a roster: %q", got)
	}
}

// Claude Code 2.1.354 (live, captures/cc-2.1.354/told/agent-messages): a
// named agent stays in the roster after it has ended, as SendMessage
// still reaches it.
func TestRosterKeepsEndedAgents(t *testing.T) {
	h := start(t)
	agent := func(name, prompt string) []byte {
		b, _ := json.Marshal(map[string]any{"description": name + " work", "prompt": prompt, "name": name, "subagent_type": "general-purpose", "run_in_background": true})
		return b
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "a1", Name: "Agent", Args: agent("alpha", "CHILD alpha work")}), text("started")}},
		{Name: "again", Match: "^again$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "a2", Name: "Agent", Args: agent("beta", "CHILD beta work")}), text("started")}},
		{Name: "alpha", Match: "^CHILD alpha work", Steps: []fake.ScriptStep{text("alpha done")}},
		{Name: "beta", Match: "^CHILD beta work", Steps: []fake.ScriptStep{text("beta done")}},
	}})
	p := h.headlessSession("root", "controller")
	h.waitTurn(p, h.submit(p, "go"), "COMPLETED")
	h.eventually("alpha ended", func() bool { return len(h.events(p, "subagent.completed")) == 1 })
	h.waitTurn(p, h.submitIdle(p, "again"), "COMPLETED")
	h.eventually("beta ran", func() bool { return len(h.d.Fake().RequestsFor("beta")) > 0 })
	blocks := h.req("beta", 0).Messages[0].Blocks
	if tb, _ := blocks[len(blocks)-1].(providers.TextBlock); !strings.Contains(tb.Text, "): main, alpha.") {
		t.Fatalf("beta's first message ends with %q, want alpha in the roster", tb.Text)
	}
}

// A subagent's SendMessage to its own name is queued and reaches it at
// its next tool round (Claude Code 2.1.354, live, zfj_slow).
func TestSubagentMessagesItself(t *testing.T) {
	h := start(t)
	args, _ := json.Marshal(map[string]any{"description": "work", "prompt": "CHILD self work", "name": "helper", "subagent_type": "general-purpose", "run_in_background": true})
	send, _ := json.Marshal(map[string]any{"to": "helper", "message": "go on please", "summary": "go on"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "a1", Name: "Agent", Args: args}), text("started")}},
		{Name: "self", Match: "^CHILD self work", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "s1", Name: "SendMessage", Args: send}), text("done")}},
	}})
	p := h.headlessSession("root", "controller")
	h.waitTurn(p, h.submit(p, "go"), "COMPLETED")
	child := h.children(p)
	if len(child) != 1 {
		t.Fatalf("children: %v", child)
	}
	h.eventually("the child ended", func() bool { return len(h.events(child[0], "turn.completed")) == 1 })
	b, _ := json.Marshal(h.d.Fake().Requests())
	for _, want := range []string{"Message queued for delivery to helper at its next tool round", `\ngo on please\n\u003c/agent-message`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("missing %q in %s", want, b)
		}
	}
}
