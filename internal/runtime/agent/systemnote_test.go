package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// countingFake is a fake provider with token counting.
type countingFake struct {
	*fake.Fake
	mu     sync.Mutex
	models []string
	tokens int
}

func (c *countingFake) CountTokens(_ context.Context, model, _ string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.models = append(c.models, model)
	return c.tokens, nil
}

// TOOL-20 (Claude Code 2.1.341, parity capture read-state/partial-view):
// the tools count tokens with the turn's provider and model, and a
// result's system note (Read's PARTIAL view banner) follows the tool
// results as a mid-conversation system message, in the running request
// and in the stored history.
func TestToolSystemNoteAndTokenCount(t *testing.T) {
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i := 1; i <= 7000; i++ {
		b.WriteString("line of some text\n")
	}
	if err := ws.WriteFile("big.txt", []byte(b.String())); err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := builtin.RegisterAll(reg, ws, builtin.DefaultShellConfig()); err != nil {
		t.Fatal(err)
	}
	f := &countingFake{Fake: fake.New("fake-1",
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"big.txt"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	), tokens: 42743}
	exec := tools.NewExecutor(reg, nil, 5*time.Second, observability.NewNopLogger(), observability.NewRegistry())
	st := &memStore{items: map[string][]conversation.Item{}}
	loop := New(f, "fake", reg, exec, st, nil, DefaultConfig(), observability.NewNopLogger())
	tr := TurnRequest{SessionID: "ses_note", TurnID: "trn_note", WorkspacePath: ws.Root(), Model: "claude-opus-5-5"}
	if _, err := loop.Run(context.Background(), tr); err != nil {
		t.Fatal(err)
	}
	if len(f.models) != 1 || f.models[0] != "claude-opus-5-5" {
		t.Fatalf("counted with %v", f.models)
	}
	want := "[Truncated: PARTIAL view — " + filepath.Join(ws.Root(), "big.txt") + ": showing lines 1-"
	check := func(where string, msgs []providers.Message) {
		t.Helper()
		n := len(msgs)
		for n > 0 && msgs[n-1].Role == providers.RoleAssistant {
			n--
		}
		if n < 2 || msgs[n-1].Role != providers.RoleSystem || msgs[n-2].Role != providers.RoleTool {
			t.Fatalf("%s: no system message after the results: %+v", where, msgs)
		}
		if text := msgs[n-1].Text(); !strings.HasPrefix(text, want) || !strings.Contains(text, "(42743 tokens, cap 25000)") {
			t.Fatalf("%s: system message %q", where, text)
		}
		for _, bl := range msgs[n-2].Blocks {
			if r, ok := bl.(providers.ToolResultBlock); ok && strings.Contains(r.Content, "PARTIAL") {
				t.Fatalf("%s: the banner is in the result", where)
			}
		}
	}
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("provider calls = %d", len(reqs))
	}
	check("request", reqs[1].Messages)
	check("history", HistoryToMessages(st.items["ses_note"]))
}

// Claude Code 2.1.341 (live): a call to Glob or Grep, off in the
// session, points to the shell.
func TestUnavailableSearchTools(t *testing.T) {
	for name, want := range map[string]string{
		"Glob": "<tool_use_error>Error: No such tool available: Glob. Glob is not available in this session — find files with `find` via the Bash tool instead.</tool_use_error>",
		"Grep": "<tool_use_error>Error: No such tool available: Grep. Grep is not available in this session — search file contents with `grep` via the Bash tool instead.</tool_use_error>",
		"LSP":  "<tool_use_error>Error: No such tool available: LSP. LSP is disabled for this session, in subagents as well as here.</tool_use_error>",
		"Nope": "<tool_use_error>Error: No such tool available: Nope</tool_use_error>",
	} {
		if got := UnavailableToolText(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
