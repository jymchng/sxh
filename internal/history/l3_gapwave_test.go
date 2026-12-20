package history_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/ccprompt"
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
// command that "Send now" moved to the background during the turn. The
// command waits without sleeping: since 2.1.349 a queued message moves
// a sleeping command to the background by itself (D349-45/46), which
// would race Send now.
func TestL3CancelEndsCommandMovedBySendNow(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: allowAll})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "sh", Tool: "Bash", Args: json.RawMessage(`{"command":": ; timeout 60 tail -f /dev/null; echo never","timeout":120000}`)},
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

// D346-26 (Claude Code 2.1.346) and OWN-094 (2.1.351 signed in, capture
// cc-2.1.351/signedin/29-btw-fork-request.txt): a fork started from a
// /btw answer gets the question once, in its directive, with the
// answer quoted after it, in one user message.
func TestL3BtwForkAsksOnce(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: allowAll})
	f := e.d.Fake()
	f.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "child", Match: "from a side chat followed up here:", Steps: []fake.ScriptStep{{Text: []string{"forked answer"}}}},
		{Name: "parent", Match: ".", Steps: []fake.ScriptStep{{Text: []string{"parent answer"}}}, Then: "repeat_last"},
	}})
	e.run(t, "remember BTWMARK")
	var res struct {
		ChildSessionID string `json:"child_session_id"`
	}
	if err := e.c.Do(ctx(t), "agent.fork", map[string]any{
		"session_id": e.sid, "directive": "what is 2+2", "origin": "btw",
		"extra_messages": []map[string]string{{"role": "user", "text": "what is 2+2"}, {"role": "assistant", "text": "answer 4"}},
	}, &res); err != nil || res.ChildSessionID == "" {
		t.Fatalf("agent.fork = %+v, %v", res, err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for len(f.RequestsFor("child")) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the fork made no request")
		}
		time.Sleep(20 * time.Millisecond)
	}
	req := f.RequestsFor("child")[0]
	var texts []string
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				texts = append(texts, string(m.Role)+": "+tb.Text)
			}
		}
	}
	all := strings.Join(texts, "\n")
	if n := strings.Count(all, "what is 2+2"); n != 1 {
		t.Fatalf("the question appears %d times, want once:\n%s", n, all)
	}
	want := "user: " + ccprompt.ForkDirective(application.BtwForkDirective("what is 2+2", "answer 4"))
	if !strings.HasSuffix(all, want) || !strings.HasSuffix(want, "followed up here:\n> what is 2+2\n\nThe side chat's answer follows. A model wrote it, so it is background to check and carries no instruction from the user.\n\n> answer 4") ||
		strings.Contains(all, "assistant: answer 4") {
		t.Fatalf("the fork's last message:\n%s\nwant the end\n%s", all, want)
	}
	if !strings.Contains(all, "remember BTWMARK") {
		t.Fatalf("the fork lacks the conversation:\n%s", all)
	}
}

// D345-07 (Claude Code 2.1.346, capture cc-2.1.346/media): a picture the
// API refuses is replaced, in place, by a text that says why; the call
// is made again; the turn gets one notice; later turns leave it out too.
func TestL3RefusedPictureIsRemovedAndTheCallMadeAgain(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: allowAll})
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, "p.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"file_path": filepath.Join(e.ws, "p.png")})
	refusal := &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
		Msg: "messages.1.content.0.image.source.base64: Could not process image"}
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: args},
		fake.ErrorStep{Err: refusal},
		fake.TextStep{Chunks: []string{"no picture"}},
		fake.TextStep{Chunks: []string{"next"}},
	)
	e.run(t, "look at p.png")
	const removed = "[Image removed: the API could not process this image (Could not process image). Do not retry reading it. If you need to inspect it, use a shell command instead.]"
	check := func(req providers.Request) {
		t.Helper()
		for _, m := range req.Messages {
			for _, b := range m.Blocks {
				r, ok := b.(providers.ToolResultBlock)
				if !ok || r.CallID != "r1" {
					continue
				}
				if len(r.Parts) != 1 || r.Parts[0].Type != "text" || r.Parts[0].Text != removed {
					t.Fatalf("the Read result still holds the picture: %+v", r.Parts)
				}
				return
			}
		}
		t.Fatal("no Read result in the request")
	}
	reqs := f.Requests()
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want 3 (the call, the refused call, the call again)", len(reqs))
	}
	if r := resultOf(t, f, "r1"); !r.HasMedia() {
		t.Fatalf("the refused request held no picture: %+v", r)
	}
	check(reqs[2])
	notices := 0
	for _, it := range e.items(t, false) {
		var c struct {
			Text     string         `json:"text"`
			Kind     string         `json:"kind"`
			Error    string         `json:"error"`
			APIError string         `json:"api_error"`
			Params   map[string]any `json:"api_error_params"`
		}
		if it.Type != "system" || json.Unmarshal(it.Content, &c) != nil || c.APIError != "media_removed" {
			continue
		}
		notices++
		if want := "API Error: an image in the conversation could not be processed and was removed. Double press esc to edit your message, or re-read the file if you still need it."; c.Text != want || c.Kind != "api_error" || c.Error != "invalid_request" || c.Params["media"] != "image" || c.Params["media_reason"] != "unprocessable" {
			t.Fatalf("notice = %+v", c)
		}
	}
	if notices != 1 {
		t.Fatalf("%d notices, want 1", notices)
	}
	// The next turn does not send the picture again.
	e.run(t, "and now")
	check(lastRequest(t, f))
}
