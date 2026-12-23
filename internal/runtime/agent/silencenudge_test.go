package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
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

// runSilentSteps runs one turn of 14 tool steps (step 4's response has
// white space only, step 7's has text) and a final answer, and returns
// the provider and the store.
func runSilentSteps(t *testing.T, model string, child bool) (*fake.Fake, *memStore) {
	t.Helper()
	return runSteps(t, model, child, 14)
}

func runSteps(t *testing.T, model string, child bool, n int) (*fake.Fake, *memStore) {
	t.Helper()
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteFile("a.txt", []byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := builtin.RegisterAll(reg, ws, builtin.DefaultShellConfig()); err != nil {
		t.Fatal(err)
	}
	var steps []fake.Step
	for i := 0; i < n; i++ {
		call := fake.ToolCall{ID: fmt.Sprintf("c%d", i), Name: "Read", Args: json.RawMessage(`{"path":"a.txt"}`)}
		text := ""
		switch i {
		case 4:
			text = "  \n "
		case 7:
			text = "Progress note."
		}
		steps = append(steps, fake.MultiToolCallStep{Calls: []fake.ToolCall{call}, Text: text})
	}
	steps = append(steps, fake.TextStep{Chunks: []string{"done"}})
	f := fake.New("fake-1", steps...)
	exec := tools.NewExecutor(reg, nil, 5*time.Second, observability.NewNopLogger(), observability.NewRegistry())
	st := &memStore{items: map[string][]conversation.Item{}}
	cfg := DefaultConfig()
	cfg.Resolve = func(context.Context) (ModelSettings, error) {
		return ModelSettings{Model: model, ChildAgent: child}, nil
	}
	loop := New(f, "fake", reg, exec, st, nil, cfg, observability.NewNopLogger())
	tr := TurnRequest{SessionID: "ses_quiet", TurnID: "trn_quiet", WorkspacePath: ws.Root(), Model: model}
	if _, err := loop.Run(context.Background(), tr); err != nil {
		t.Fatal(err)
	}
	return f, st
}

// nudgesAfter lists, for each system message holding the silence nudge,
// how many tool-result messages come before it.
func nudgesAfter(t *testing.T, msgs []providers.Message) []int {
	t.Helper()
	var at []int
	results := 0
	for _, m := range msgs {
		switch m.Role {
		case providers.RoleTool:
			results++
		case providers.RoleSystem:
			if m.Text() == SilenceNudgeText {
				at = append(at, results)
			}
		}
	}
	return at
}

// TOOL-121 (Claude Code 2.1.341, live, parity capture
// silence-nudge.txt): after the fifth tool step in a row whose response
// has no text for the user (white space is none), a mid-conversation
// system message tells the model the user has not heard from it; the
// count starts again after it and after a response with text. It is
// kept in the history.
func TestSilenceNudge(t *testing.T) {
	if SilenceNudgeText != "The user hasn't heard from you in a while. As you continue, keep them updated when there's something to tell — a finding, a change of plan." {
		t.Fatalf("text %q", SilenceNudgeText)
	}
	f, st := runSilentSteps(t, "claude-opus-5-5", false)
	reqs := f.Requests()
	if len(reqs) != 15 {
		t.Fatalf("provider calls = %d", len(reqs))
	}
	// Steps 0-4 are silent: the nudge follows step 4's results; steps
	// 8-12 are the next five (step 7 spoke).
	if got := nudgesAfter(t, reqs[14].Messages); fmt.Sprint(got) != "[5 13]" {
		t.Fatalf("request: nudges after results %v", got)
	}
	if last := reqs[5].Messages[len(reqs[5].Messages)-1]; last.Role != providers.RoleSystem || last.Text() != SilenceNudgeText {
		t.Fatalf("the sixth call does not end with the nudge: %+v", last)
	}
	if got := nudgesAfter(t, HistoryToMessages(st.items["ses_quiet"])); fmt.Sprint(got) != "[5 13]" {
		t.Fatalf("history: nudges after results %v", got)
	}
}

// TOOL-121: only some models get the nudge, and never a subagent.
func TestSilenceNudgeScope(t *testing.T) {
	for _, c := range []struct {
		model string
		child bool
		want  bool
	}{
		{"claude-opus-5-5", true, false},
		{"claude-opus-4-8", false, false},
		{"claude-fable-5-2", false, false},
		{"gpt-6-luna", false, false},
		{"us.anthropic.claude-sonnet-5-5[1m]", false, true},
		{"claude-fable-5-1", false, true},
		{"claude-mythos-5-1", false, true},
	} {
		f, _ := runSilentSteps(t, c.model, c.child)
		reqs := f.Requests()
		if got := len(nudgesAfter(t, reqs[len(reqs)-1].Messages)) > 0; got != c.want {
			t.Errorf("%s (subagent %v): nudge %v", c.model, c.child, got)
		}
	}
}

// Claude Code 2.1.354 (live, zquiet): the nudge comes at most three
// times without a text for the user between them.
func TestSilenceNudgeAtMostThree(t *testing.T) {
	f, _ := runSteps(t, "claude-opus-5-6", false, 34)
	reqs := f.Requests()
	if got, want := nudgesAfter(t, reqs[len(reqs)-1].Messages), []int{5, 13, 18, 23}; !reflect.DeepEqual(got, want) {
		t.Fatalf("nudges after %v tool steps, want %v", got, want)
	}
}
