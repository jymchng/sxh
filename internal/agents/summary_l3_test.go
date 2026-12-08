package agents_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// PROMPT-21: a running background child gets Claude Code's progress
// label: its last request again (same system prompt and tools) with the
// "Describe your most recent action" question appended, the one-line
// reply as the overview's summary and in subagent.summary to the parent.
func TestBackgroundChildProgressLabel(t *testing.T) {
	defer application.SetAgentSummaryEveryForTest(150 * time.Millisecond)()
	h := start(t)
	if err := os.WriteFile(filepath.Join(h.ws, "notes.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rd, _ := json.Marshal(map[string]any{"file_path": filepath.Join(h.ws, "notes.txt")})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "label", Match: "Describe your most recent action", Then: "repeat_last", Steps: []fake.ScriptStep{text("Reading notes.txt")}},
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "reader", "READER go", true)),
			text("started"),
		}},
		{Name: "child", Match: "^READER", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "r1", Name: "Read", Args: rd}),
			calls(fake.ToolCall{ID: "r2", Name: "Read", Args: rd}),
			{Text: []string{"done"}, Hold: "child-hold"},
		}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	defer h.d.Fake().Release("child-hold")
	sid := h.session("p", "approver")
	st, err := h.c.Subscribe(h.ctx, sid, 0, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Unsubscribe()
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")
	var child string
	h.eventually("the label in the overview", func() bool {
		ov, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{WorkspacePath: h.ws})
		if err != nil {
			return false
		}
		for _, e := range ov.Sessions {
			if e.Kind == "subagent" && e.Summary == "Reading notes.txt" {
				child = e.SessionID
				return true
			}
		}
		return false
	})
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	for {
		ev, ok := st.Next(ctx)
		if !ok {
			t.Fatal("no subagent.summary in the parent")
		}
		if ev.Type == "subagent.summary" && strings.Contains(string(ev.Payload), `"summary":"Reading notes.txt"`) && strings.Contains(string(ev.Payload), child) {
			break
		}
	}
	reqs := h.d.Fake().RequestsFor("label")
	if len(reqs) == 0 {
		t.Fatal("no label request")
	}
	r := reqs[0]
	childReqs := h.d.Fake().RequestsFor("child")
	if r.System != childReqs[0].System || len(r.Tools) != len(childReqs[0].Tools) || len(r.Messages) != len(childReqs[1].Messages)+1 {
		for i, c := range childReqs {
			t.Logf("child %d: %d messages, system same %v, tools %d/%d", i, len(c.Messages), c.System == r.System, len(c.Tools), len(r.Tools))
		}
		t.Fatalf("label request: system/tools differ from the child's, or %d messages", len(r.Messages))
	}
	if txt := requestText(r); !strings.HasSuffix(strings.TrimSpace(txt), strings.TrimSpace(ccprompt.AgentSummaryPrompt(""))) {
		t.Fatalf("label request text %q", txt)
	}
	// One label per change of the conversation: no more requests while
	// the child holds.
	n := len(h.d.Fake().RequestsFor("label"))
	time.Sleep(500 * time.Millisecond)
	if m := len(h.d.Fake().RequestsFor("label")); m != n {
		t.Fatalf("%d label requests for an unchanged conversation (was %d)", m, n)
	}
}
