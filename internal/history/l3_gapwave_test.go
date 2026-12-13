package history_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// Daemon-level tests of the gap wave of 2026-12-13 (package P4): each
// runs a real daemon with the scripted provider.

func bashArgs(command string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"command": command})
	return b
}

// allowAll lets every tool run without approval.
func allowAll(c *config.Config) {
	c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"*"}, Effect: "allow"}}
}

// Knowledge 15:108 (Claude Code 2.1.337 and 2.1.346): when the working
// directory is deleted the session keeps running, and a shell command is
// refused with Claude Code's text until the directory is back.
func TestL3BashWhenWorkingDirectoryIsDeleted(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: allowAll})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "b1", Tool: "Bash", Args: bashArgs("echo one")},
		fake.TextStep{Chunks: []string{"gone"}},
		fake.ToolCallStep{CallID: "b2", Tool: "Bash", Args: bashArgs("echo two")},
		fake.TextStep{Chunks: []string{"back"}},
	)
	if err := os.RemoveAll(e.ws); err != nil {
		t.Fatal(err)
	}
	e.run(t, "run it")
	want := application.WorkingDirectoryGoneText(e.ws)
	if r := resultOf(t, f, "b1"); !r.IsError || r.Content != want {
		t.Fatalf("the Bash result is not Claude Code's text:\n got %q\nwant %q", r.Content, want)
	}
	// Once the directory is back, commands run again.
	if err := os.MkdirAll(e.ws, 0o755); err != nil {
		t.Fatal(err)
	}
	e.run(t, "again")
	if r := resultOf(t, f, "b2"); r.IsError || strings.TrimSpace(r.Content) != "two" {
		t.Fatalf("the command did not run after the directory came back: %+v", r)
	}
}

// resultOf returns the tool result the model received for callID.
func resultOf(t *testing.T, f *fake.Fake, callID string) providers.ToolResultBlock {
	t.Helper()
	for _, req := range f.Requests() {
		for _, m := range req.Messages {
			for _, b := range m.Blocks {
				if r, ok := b.(providers.ToolResultBlock); ok && r.CallID == callID {
					return r
				}
			}
		}
	}
	t.Fatalf("no tool result for %s", callID)
	return providers.ToolResultBlock{}
}

// D345-32 (Claude Code 2.1.345, capture cc-2.1.346/askq): the calls
// before an AskUserQuestion in the same response run; the calls after it
// do not, and get Claude Code's "skipped" result as an error. The model
// decides again with the answer.
func TestL3CallsAfterAQuestionDoNotRun(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: allowAll})
	f := e.d.Fake()
	question := `{"questions":[{"question":"Which color?","header":"Color","options":[{"label":"Red"},{"label":"Blue"}]}]}`
	f.SetSteps(
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "before", Name: "Bash", Args: bashArgs("echo ran-before > before.txt")},
			{ID: "ask", Name: "AskUserQuestion", Args: json.RawMessage(question)},
			{ID: "after1", Name: "Bash", Args: bashArgs("echo ran-after > after.txt")},
			{ID: "after2", Name: "Write", Args: writeArgs("after2.txt", "x")},
		}},
		fake.TextStep{Chunks: []string{"done"}},
	)
	id := e.submit(t, "ask me")
	var pending *client.Interaction
	deadline := time.Now().Add(20 * time.Second)
	for pending == nil && time.Now().Before(deadline) {
		list, err := e.c.InteractionList(context.Background(), client.InteractionListOptions{SessionID: e.sid, State: client.InteractionPending})
		if err == nil && len(list) > 0 {
			pending = &list[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pending == nil {
		t.Fatal("no pending question")
	}
	if _, err := e.c.InteractionAnswer(ctx(t), pending.ID, client.QuestionAnswer{Answers: map[string]any{"Which color?": "Red"}}, ""); err != nil {
		t.Fatal(err)
	}
	e.wait(t, id, "COMPLETED")
	if _, err := os.Stat(e.ws + "/before.txt"); err != nil {
		t.Fatalf("the call before the question did not run: %v", err)
	}
	for _, name := range []string{"after.txt", "after2.txt"} {
		if _, err := os.Stat(e.ws + "/" + name); err == nil {
			t.Fatalf("%s: a call after the question ran", name)
		}
	}
	if r := resultOf(t, f, "ask"); r.IsError || !strings.Contains(r.Content, `"Which color?"="Red"`) {
		t.Fatalf("question result = %+v", r)
	}
	for _, call := range []string{"after1", "after2"} {
		if r := resultOf(t, f, call); !r.IsError || r.Content != agent.SkippedSiblingText {
			t.Fatalf("%s result = %+v", call, r)
		}
	}
}

// D345-16 (Claude Code 2.1.345): Stop and Esc (turn.cancel) end a
// command that "Send now" moved to the background during the turn.
func TestL3CancelEndsCommandMovedBySendNow(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: allowAll})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "sh", Tool: "Bash", Args: json.RawMessage(`{"command":": ; sleep 60; echo never","timeout":120000}`)},
		fake.ScriptStep{Hold: "g", Text: []string{"read it"}},
		fake.TextStep{Chunks: []string{"next"}},
	)
	turnID := e.submit(t, "run the long build")
	pm := application.ProcsOf(e.d.App)
	deadline := time.Now().Add(20 * time.Second)
	for len(pm.ForegroundCalls(e.sid)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the shell never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "one more thing", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnSendNow(ctx(t), e.sid, false); err != nil {
		t.Fatal(err)
	}
	e.wait(t, q.ID, "CANCELLED") // delivered mid-turn
	if err := f.WaitHeld(ctx(t), "g"); err != nil {
		t.Fatal(err)
	}
	moved := func() *client.Process {
		list, err := e.c.ProcessList(ctx(t), client.ProcessListOptions{SessionID: e.sid})
		if err != nil {
			t.Fatal(err)
		}
		for i := range list {
			if list[i].CallID == "sh" {
				return &list[i]
			}
		}
		return nil
	}
	if p := moved(); p == nil || !p.Running() {
		t.Fatalf("the moved command is not running: %+v", p)
	}
	// The user stops the turn: the moved command ends with it.
	if _, err := e.c.TurnCancel(ctx(t), e.sid, turnID); err != nil {
		t.Fatal(err)
	}
	f.Release("g")
	e.wait(t, turnID, "CANCELLED")
	deadline = time.Now().Add(15 * time.Second)
	for {
		if p := moved(); p != nil && !p.Running() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the moved command still runs after the turn was stopped: %+v", moved())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// D346-18 (Claude Code 2.1.346): after /cd into a folder, that folder's
// AGENTS.md (or CLAUDE.md) is loaded for the next request.
func TestL3InstructionsOfTheFolderAfterCd(t *testing.T) {
	e := setup(t, daemontest.Options{})
	sub := e.ws + "/pkg/inner"
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sub+"/AGENTS.md", []byte("INNER-FOLDER-MARKER\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"two"}})
	whole := func() string {
		b, _ := json.Marshal(lastRequest(t, f))
		return string(b)
	}
	e.run(t, "first")
	if strings.Contains(whole(), "INNER-FOLDER-MARKER") {
		t.Fatal("the nested file was loaded before /cd")
	}
	if _, err := e.c.SessionCwdSet(ctx(t), e.sid, "pkg/inner"); err != nil {
		t.Fatal(err)
	}
	e.run(t, "second")
	if got := whole(); !strings.Contains(got, "INNER-FOLDER-MARKER") || !strings.Contains(got, "pkg/inner/AGENTS.md") {
		t.Fatalf("the folder's AGENTS.md was not loaded after /cd:\n%s", got)
	}
	if !contains(e.events(t, e.sid), "instructions.loaded") {
		t.Fatalf("no instructions.loaded event: %v", e.events(t, e.sid))
	}
}

// D346-05 (Claude Code 2.1.346): "Summarize from here" on a message that
// lies before an earlier summary keeps the conversation: the new summary
// is written from the earlier summary and everything after it, and the
// messages before the chosen one stay.
func TestL3SummarizeFromHereBeforeAnEarlierSummary(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}},
		fake.TextStep{Chunks: []string{"second answer"}},
		fake.TextStep{Chunks: []string{"third answer"}},
		fake.TextStep{Chunks: []string{"<summary>EARLIER-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"fourth answer"}},
		fake.TextStep{Chunks: []string{"<summary>LATER-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"fifth answer"}},
	)
	e.run(t, "first question")
	t2 := e.run(t, "second question")
	t3 := e.run(t, "third question")
	// The earlier summary covers turns 3 and later only ("from here" on
	// turn 3), so turn 2 lies before it.
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{FromTurnID: t3})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
	e.run(t, "fourth question")
	// "Summarize from here" on turn 2, a message before that summary.
	ct, err = e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{FromTurnID: t2})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
	in := requestText(lastRequest(t, f))
	for _, want := range []string{"second question", "EARLIER-SUMMARY", "fourth question", "fourth answer"} {
		if !strings.Contains(in, want) {
			t.Fatalf("the summary request lacks %q:\n%s", want, in)
		}
	}
	e.run(t, "fifth question")
	text := requestText(lastRequest(t, f))
	for _, want := range []string{"first question", "first answer", "LATER-SUMMARY", "fifth question"} {
		if !strings.Contains(text, want) {
			t.Fatalf("after the second summary the request lacks %q:\n%s", want, text)
		}
	}
	for _, gone := range []string{"second question", "EARLIER-SUMMARY", "fourth question"} {
		if strings.Contains(text, gone) {
			t.Fatalf("after the second summary the request still has %q:\n%s", gone, text)
		}
	}

	// And on a message that an earlier whole-conversation summary hides.
	f.SetSteps(
		fake.TextStep{Chunks: []string{"<summary>WHOLE-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"sixth answer"}},
		fake.TextStep{Chunks: []string{"<summary>LAST-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"seventh answer"}},
	)
	ct, err = e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
	e.run(t, "sixth question")
	ct, err = e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{FromTurnID: t2})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
	in = requestText(lastRequest(t, f))
	if !strings.Contains(in, "WHOLE-SUMMARY") || !strings.Contains(in, "sixth question") {
		t.Fatalf("the summary request lost the conversation:\n%s", in)
	}
	e.run(t, "seventh question")
	if text := requestText(lastRequest(t, f)); !strings.Contains(text, "LAST-SUMMARY") || !strings.Contains(text, "seventh question") {
		t.Fatalf("the conversation was lost after the summary:\n%s", text)
	}
}
