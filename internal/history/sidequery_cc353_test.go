package history_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// CMD-130 (Claude Code 2.1.353, live:
// docs/cc-parity/captures/cc-2.1.353/btw/cc-btw-request.json): the side
// question's user message is the instruction block, ending in a blank
// line, then the question as typed; the request is marked as a fork of
// the conversation.
func TestL3SideQueryRequestAsClaudeCode353(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"main answer"}}, fake.TextStep{Chunks: []string{"side answer"}})
	e.run(t, "main question")
	res, err := e.c.SessionSideQuery(ctx(t), e.sid, "  what is the codeword  ", "q1")
	if err != nil || res.Answer != "side answer" || res.Synthetic {
		t.Fatalf("side query = %+v, %v", res, err)
	}
	req := lastRequest(t, f)
	last := req.Messages[len(req.Messages)-1]
	if last.Role != providers.RoleUser || len(last.Blocks) < 2 {
		t.Fatalf("last message = %+v", last)
	}
	rem, _ := last.Blocks[len(last.Blocks)-2].(providers.TextBlock)
	q, _ := last.Blocks[len(last.Blocks)-1].(providers.TextBlock)
	if q.Text != "what is the codeword" {
		t.Fatalf("question block = %q", q.Text)
	}
	for _, want := range []string{
		"<system-reminder>This is a side question from the user. You must answer this question directly in a single response.\n\nIMPORTANT CONTEXT:\n- You are a separate, lightweight agent spawned to answer this one question\n",
		"- You have NO tools available - you cannot read files, run commands, search, or take any actions\n",
		"- If you don't know the answer, say so - do not offer to look it up or investigate\n\nSimply answer the question with the information you have.</system-reminder>\n\n",
	} {
		if !strings.Contains(rem.Text, want) {
			t.Errorf("instruction block lacks %q:\n%s", want, rem.Text)
		}
	}
	if !strings.HasSuffix(rem.Text, "</system-reminder>\n\n") || strings.Contains(requestText(req), "Side question (answer only this") {
		t.Errorf("instruction block = %q", rem.Text)
	}
	if !req.Fork || req.Compaction || !req.Cache.SkipWrite {
		t.Errorf("fork %v compaction %v skip-write %v", req.Fork, req.Compaction, req.Cache.SkipWrite)
	}
}

// CMD-130: a reply that is a tool call is not run; the answer is Claude
// Code 2.1.352's text (2.1.351: "(The model tried to call …"), marked
// synthetic.
func TestL3SideQueryToolCallAnswer(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"main answer"}},
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"file_path":"/nowhere"}`)},
	)
	e.run(t, "main question")
	items := len(e.items(t, false))
	res, err := e.c.SessionSideQuery(ctx(t), e.sid, "read it for me", "q1")
	if err != nil {
		t.Fatal(err)
	}
	want := "(Side questions can't run tools. Claude tried to call Read instead of answering directly. Try rephrasing or ask in the main conversation.)"
	if res.Answer != want || !res.Synthetic {
		t.Fatalf("answer = %q synthetic %v", res.Answer, res.Synthetic)
	}
	if got := history.SideToolCallAnswer("Read"); got != want {
		t.Fatalf("SideToolCallAnswer = %q", got)
	}
	if len(e.items(t, false)) != items {
		t.Fatal("the tool call was stored or run")
	}
}

// CMD-130: a failed request answers "(API error: <status> <message>)",
// Claude Code's "API Error: …" in brackets, marked synthetic.
func TestL3SideQueryErrorAnswer(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	apiErr := &providers.Error{
		Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400, Anthropic: true,
		Msg:  `{"type":"error","error":{"type":"invalid_request_error","message":"stub says no"}}`,
		Body: `{"type":"error","error":{"type":"invalid_request_error","message":"stub says no"}}`,
	}
	f.SetSteps(fake.TextStep{Chunks: []string{"main answer"}}, fake.ErrorStep{Err: apiErr})
	e.run(t, "main question")
	res, err := e.c.SessionSideQuery(ctx(t), e.sid, "will this fail?", "q1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Answer != "(API error: 400 stub says no)" || !res.Synthetic {
		t.Fatalf("answer = %q synthetic %v", res.Answer, res.Synthetic)
	}
}
