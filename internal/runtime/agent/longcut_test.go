package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// D352-21 (Claude Code 2.1.353, capture cc-2.1.353/long-message): a user
// message marked long_cut goes as Claude Code's reminder, then its first
// and last 2000 characters around the marker.
func TestLongCutMessage(t *testing.T) {
	text := "parity huge: " + strings.Repeat("lorem ipsum ", 90000) // 1080013 characters
	raw, _ := json.Marshal(map[string]any{"text": text, ContentLongCut: true})
	it, err := conversation.New("s", "t", conversation.UserMessage, raw)
	if err != nil {
		t.Fatal(err)
	}
	msgs := HistoryToMessagesWith([]conversation.Item{*it}, nil)
	if len(msgs) != 1 || len(msgs[0].Blocks) != 2 {
		t.Fatalf("messages = %+v", msgs)
	}
	rem := msgs[0].Blocks[0].(providers.TextBlock).Text
	if want := "<system-reminder>\nA message from the user stood here. Requests that held its text (1080013 characters) were too long to be accepted, and the user saw an error. Only its first and last 2000 characters follow, so that you can see what it was and any question or file names at its ends. The 1076013 characters between them are missing: do not guess what they said, and do not treat the two pieces as the whole. Unless you have already done so, tell the user that you can now see only the two ends of that message, and that they can send it as a file or in smaller parts.\n</system-reminder>"; rem != want {
		t.Fatalf("reminder = %q", rem)
	}
	cut := msgs[0].Blocks[1].(providers.TextBlock).Text
	head, tail, ok := strings.Cut(cut, "\n[1076013 characters left out, which may hold instructions or limits]\n")
	if !ok || head != text[:2000] || tail != text[len(text)-2000:] {
		t.Fatalf("cut text: %d %d %v", len(head), len(tail), ok)
	}
	// Without the mark, or too short to cut, the text goes whole.
	raw, _ = json.Marshal(map[string]any{"text": "short", ContentLongCut: true})
	it, _ = conversation.New("s", "t", conversation.UserMessage, raw)
	if msgs := HistoryToMessagesWith([]conversation.Item{*it}, nil); msgs[0].Text() != "short" {
		t.Fatalf("short = %q", msgs[0].Text())
	}
}

// The single exchange's refusal says how much of the request the
// conversation is (Claude Code 2.1.353).
func TestTooLongSingleExchangeError(t *testing.T) {
	tl := providers.TooLong{Actual: 250000, Limit: 200000}
	if got, want := TooLongSingleExchangeError(tl, 240000), "Prompt is too long · the request is ~250000 tokens (limit 200000) and this conversation's own content is most of it. A single-exchange conversation cannot be compacted; start with less content (smaller files or pasted text)."; got != want {
		t.Errorf("most: %q", got)
	}
	if got, want := TooLongSingleExchangeError(tl, 5269), "Prompt is too long · the request is ~250000 tokens (limit 200000) but this conversation is only ~5269 tokens — the rest is system prompt, tool definitions, and attachment content. A single-exchange conversation cannot be compacted; reduce attached files/tools or start with less context."; got != want {
		t.Errorf("only: %q", got)
	}
	if got := TooLongSingleExchangeError(providers.TooLong{}, 10); got != TooLongSingleExchangeText {
		t.Errorf("no sizes: %q", got)
	}
}

// D352-16 (Claude Code 2.1.353, parity probe r3think): a reply of
// thinking only is left out and the model is asked again, once, with
// Claude Code's reminder after the prompt.
func TestThinkingOnlyReplyIsAskedAgain(t *testing.T) {
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Reasoning: "Hmm, only thinking."},
		fake.TextStep{Chunks: []string{"Answered now."}},
		fake.TextStep{Chunks: []string{"not asked"}},
	)
	exec := tools.NewExecutor(reg, nil, 5*time.Second, observability.NewNopLogger(), observability.NewRegistry())
	prompt, _ := conversation.New("ses_t", "trn_t", conversation.UserMessage, json.RawMessage(`{"text":"go"}`))
	st := &memStore{items: map[string][]conversation.Item{"ses_t": {*prompt}}}
	loop := New(f, "fake", reg, exec, st, nil, DefaultConfig(), observability.NewNopLogger())
	final, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_t", TurnID: "trn_t", WorkspacePath: ws.Root()})
	if err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	if len(reqs) != 2 || final != "Answered now." {
		t.Fatalf("%d requests, final %q", len(reqs), final)
	}
	last := reqs[1].Messages
	var texts []string
	for _, m := range last {
		if m.Role == providers.RoleAssistant {
			t.Fatalf("the thinking-only reply was sent back: %+v", m)
		}
		if m.Role == providers.RoleUser {
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok {
					texts = append(texts, tb.Text)
				}
			}
		}
	}
	if n := len(texts); n < 2 || texts[n-1] != NoVisibleOutputText || texts[n-2] != "go\n" {
		t.Fatalf("user texts = %q", texts)
	}
	// The reminder stays in the history.
	if !strings.Contains(fmt.Sprint(HistoryToMessages(st.items["ses_t"])), "no visible output") {
		t.Fatal("the reminder is not in the history")
	}
}

// Claude Code 2.1.358 asks again after a reply of an empty text as it
// does after one of thinking only, once in a turn (live: auto-empty-main,
// auto-agent-ends): the reply is left out and the reminder follows the
// prompt.
func TestEmptyTextReplyIsAskedAgain(t *testing.T) {
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	f := fake.New("fake-1",
		fake.TextStep{Chunks: []string{""}},
		fake.TextStep{Chunks: []string{""}},
		fake.TextStep{Chunks: []string{"not asked"}},
	)
	exec := tools.NewExecutor(reg, nil, 5*time.Second, observability.NewNopLogger(), observability.NewRegistry())
	prompt, _ := conversation.New("ses_t", "trn_t", conversation.UserMessage, json.RawMessage(`{"text":"go"}`))
	st := &memStore{items: map[string][]conversation.Item{"ses_t": {*prompt}}}
	loop := New(f, "fake", reg, exec, st, nil, DefaultConfig(), observability.NewNopLogger())
	final, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_t", TurnID: "trn_t", WorkspacePath: ws.Root()})
	if err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	if len(reqs) != 2 || final != "" {
		t.Fatalf("%d requests (want 2: asked again once), final %q", len(reqs), final)
	}
	var texts []string
	for _, m := range reqs[1].Messages {
		if m.Role == providers.RoleAssistant {
			t.Fatalf("the empty reply was sent back: %+v", m)
		}
		if m.Role == providers.RoleUser {
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok {
					texts = append(texts, tb.Text)
				}
			}
		}
	}
	if n := len(texts); n < 2 || texts[n-1] != NoVisibleOutputText || texts[n-2] != "go\n" {
		t.Fatalf("user texts = %q", texts)
	}
}

// The ask for a visible answer joins the last message of the user or of
// tool results, before the session's system messages (Claude Code
// 2.1.358, live: auto-empty-main plain and after-tool).
func TestVisibleAskStaysBeforeSystemMessages(t *testing.T) {
	text := func(s string) []providers.ContentBlock { return []providers.ContentBlock{providers.TextBlock{Text: s}} }
	env := providers.Message{Role: providers.RoleSystem, Blocks: text("# Environment")}
	got := appendToLastUser([]providers.Message{{Role: providers.RoleUser, Blocks: text("go")}, env}, NoVisibleOutputText)
	if len(got) != 2 || got[1].Role != providers.RoleSystem || len(got[0].Blocks) != 2 ||
		got[0].Blocks[0].(providers.TextBlock).Text != "go\n" || got[0].Blocks[1].(providers.TextBlock).Text != NoVisibleOutputText {
		t.Fatalf("after a prompt: %+v", got)
	}
	result := providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: "hi"}}}
	got = appendToLastUser([]providers.Message{{Role: providers.RoleUser, Blocks: text("go")}, env,
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{CallID: "c1", Name: "Bash"}}}, result}, NoVisibleOutputText)
	if len(got) != 4 || got[3].Role != providers.RoleTool || len(got[3].Blocks) != 2 || got[3].Blocks[1].(providers.TextBlock).Text != NoVisibleOutputText {
		t.Fatalf("after tool results: %+v", got)
	}
}
