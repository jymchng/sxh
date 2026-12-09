package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// hookRowsOf returns the hook rows (system items with a subtype) of a
// session, in order.
func hookRowsOf(t *testing.T, e *env, sid string) []map[string]any {
	t.Helper()
	items, err := e.c.ConversationList(context.Background(), sid, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	for _, it := range items {
		if it.Type != "system" {
			continue
		}
		var c map[string]any
		if json.Unmarshal(it.Content, &c) == nil && c["subtype"] != nil {
			rows = append(rows, c)
		}
	}
	return rows
}

// TestHookRows (EXT-01): what Claude Code shows about hooks is stored as
// rows of the conversation: a hook that exits with another code than 0
// and 2 gives "<hook> hook error" with "Failed with non-blocking status
// code: <stderr>", a systemMessage "<hook> says: …", a PostToolUse
// block "<hook> hook returned blocking error", and the Stop hooks one
// stop_hook_summary with their errors. A Stop hook that answers
// continue: false ends the turn (no "Stop hook feedback" turn).
func TestHookRows(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{
		files: map[string]string{
			"a.txt":    "x",
			"fail.sh":  "echo boom >&2\nexit 1\n",
			"say.sh":   `echo '{"systemMessage":"heads up"}'` + "\n",
			"block.sh": "echo not like this >&2\nexit 2\n",
			"lint.sh":  "echo lint failed >&2\nexit 3\n",
			"halt.sh":  `echo '{"continue":false,"stopReason":"enough for today"}'` + "\n",
		},
		configure: func(c *config.Config) {
			c.Hooks.PostToolUse = hookList(
				config.HookSpec{Matcher: "Read", Command: "sh fail.sh"},
				config.HookSpec{Matcher: "Read", Command: "sh say.sh"},
				config.HookSpec{Matcher: "Read", Command: "sh block.sh"},
			)
			c.Hooks.Stop = hookList(
				config.HookSpec{Command: "sh lint.sh"},
				config.HookSpec{Command: "sh halt.sh"},
			)
		},
	})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"a.txt"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	var rows []map[string]any
	waitFor(t, "the stop hook summary", func() bool {
		rows = hookRowsOf(t, e, sid)
		return len(rows) > 0 && rows[len(rows)-1]["subtype"] == "stop_hook_summary"
	})
	by := map[string]map[string]any{}
	for _, r := range rows {
		by[r["subtype"].(string)] = r
	}
	if r := by["hook_non_blocking_error"]; r == nil || r["hook_name"] != "PostToolUse:Read" ||
		r["stderr"] != "Failed with non-blocking status code: boom" || r["exit_code"] != float64(1) || r["tool_use_id"] != "c1" {
		t.Fatalf("non-blocking error row = %v", r)
	}
	if r := by["hook_system_message"]; r == nil || r["content"] != "heads up" || r["text"] != "PostToolUse:Read says: heads up" {
		t.Fatalf("system message row = %v", r)
	}
	if r := by["hook_blocking_error"]; r == nil || r["blocking_error"] != "[sh block.sh]: not like this" {
		t.Fatalf("blocking error row = %v", r)
	}
	sum := by["stop_hook_summary"]
	if sum == nil || sum["hook_count"] != float64(2) || sum["prevented_continuation"] != true || sum["stop_reason"] != "enough for today" {
		t.Fatalf("stop hook summary = %v", sum)
	}
	if errs, _ := sum["hook_errors"].([]any); len(errs) != 1 || errs[0] != "Failed with non-blocking status code: lint failed" {
		t.Fatalf("stop hook errors = %v", sum["hook_errors"])
	}
	if infos, _ := sum["hook_infos"].([]any); len(infos) != 2 || infos[0].(map[string]any)["command"] != "sh lint.sh" {
		t.Fatalf("stop hook infos = %v", sum["hook_infos"])
	}
	if txt, _ := sum["text"].(string); !strings.HasPrefix(txt, "Ran 2 stop hooks\nenough for today\nStop hook error: ") {
		t.Fatalf("stop hook summary text = %q", txt)
	}
	// continue: false ended the turn: no turn follows.
	turns, err := e.c.TurnList(context.Background(), sid, 10)
	if err != nil || len(turns) != 1 {
		t.Fatalf("turns = %d (%v), want the one turn", len(turns), err)
	}
	// The model read none of the rows.
	for _, req := range e.d.Fake().Requests() {
		if txt := reqText(req); strings.Contains(txt, "heads up") || strings.Contains(txt, "non-blocking status") {
			t.Fatalf("a hook row reached the model: %s", txt)
		}
	}
}
