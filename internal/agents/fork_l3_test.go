package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TOOL-90: the Agent tool's subagent_type "fork" (Claude Code 2.1.337)
// starts a child holding a copy of the caller's conversation, in the
// background; the call that forks is not part of the copy. The agent
// types notice lists the session's types.
func TestForkInheritsTheConversation(t *testing.T) {
	h := start(t)
	args, _ := json.Marshal(map[string]any{"description": "fork job", "prompt": "FORKCHILD go", "subagent_type": "fork"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "first", Match: "^remember FORKMARK-17$", Steps: []fake.ScriptStep{text("noted FORKMARK")}},
		{Name: "parent", Match: "^fork it$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "f1", Name: "Agent", Args: args}), text("forked"),
		}},
		{Name: "child", Match: "Your directive: FORKCHILD go$", Steps: []fake.ScriptStep{text("fork report")}},
		{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "remember FORKMARK-17"), "COMPLETED")
	h.waitTurn(sid, h.submit(sid, "fork it"), "COMPLETED")
	h.eventually("the fork's request", func() bool { return len(h.d.Fake().RequestsFor("child")) == 1 })
	creq := h.d.Fake().RequestsFor("child")[0]
	// As in Claude Code: the forking call stays, answered "Fork
	// started", and the directive follows in the same message.
	var texts []string
	copied := false
	for _, m := range creq.Messages {
		texts = append(texts, m.Text())
		for _, b := range m.Blocks {
			if u, ok := b.(providers.ToolUseBlock); ok && u.Name == "Agent" {
				copied = true
			}
		}
	}
	lastMsg := creq.Messages[len(creq.Messages)-1]
	if tr, ok := lastMsg.Blocks[0].(providers.ToolResultBlock); !copied || !ok || tr.Content != "Fork started \u2014 that fork is you." ||
		!strings.HasPrefix(lastMsg.Blocks[len(lastMsg.Blocks)-1].(providers.TextBlock).Text, "<fork-boilerplate>\nYou are a worker fork.") {
		t.Fatalf("the forking call and directive: %+v", lastMsg)
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, "remember FORKMARK-17") || !strings.Contains(all, "noted FORKMARK") {
		t.Fatalf("the fork lacks the parent's conversation:\n%s", all)
	}
	if strings.Count(all, "FORKCHILD go") != 1 {
		t.Fatalf("the fork's prompt:\n%s", all)
	}
	started := h.events(sid, "subagent.started")
	if len(started) != 1 || payload(started[0])["background"] != true {
		t.Fatalf("subagent.started %v", started)
	}
	preq := h.d.Fake().RequestsFor("parent")[0]
	if !strings.Contains(requestText(preq), "Available agent types for the Agent tool:\n- Explore: ") {
		t.Fatalf("no agent types notice:\n%s", requestText(preq))
	}
	h.eventually("notification turn", func() bool { return len(h.d.Fake().RequestsFor("notice")) == 1 })
}
