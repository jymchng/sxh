package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
)

// stopDuringSleep runs a response of two calls, a Bash `sleep 30` and a
// Write, and cancels the turn with cause while the sleep runs. It returns
// the stored results by call id (the item's content), the last model
// message of the rebuilt history, and the run's error.
func stopDuringSleep(t *testing.T, cause error) (map[string]map[string]any, providers.Message, error, *p0env) {
	t.Helper()
	env := newP0Env(t)
	f := fake.New("fake-1", fake.MultiToolCallStep{Calls: []fake.ToolCall{
		{ID: "c1", Name: "Bash", Args: json.RawMessage(`{"command":"sleep 30"}`)},
		{ID: "c2", Name: "Write", Args: json.RawMessage(`{"content":"x","path":"never.txt"}`)},
	}}, fake.TextStep{Chunks: []string{"late"}})
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_a", "sleep")
	ctx, cancel := context.WithCancelCause(context.Background())
	go func() {
		for i := 0; i < 400 && len(env.store.ephemeralOf(event.ToolStarted)) == 0; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond) // the command runs
		cancel(cause)
	}()
	start := time.Now()
	_, err := loop.Run(ctx, env.turn("trn_a"))
	if err == nil {
		t.Fatal("a stopped turn ended without an error")
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("the tool was not stopped")
	}
	if _, serr := os.Stat(filepath.Join(env.ws.Root(), "never.txt")); serr == nil {
		t.Fatal("the call after the stopped one ran")
	}
	items := env.store.snapshot()
	results := map[string]map[string]any{}
	for _, it := range items {
		if it.Type != conversation.ToolResult {
			continue
		}
		var c map[string]any
		if derr := json.Unmarshal(it.Content, &c); derr != nil {
			t.Fatal(derr)
		}
		results[c["call_id"].(string)] = c
	}
	msgs := HistoryToMessages(items)
	return results, msgs[len(msgs)-1], err, env
}

// modelResults reads the tool results of a model message by call id.
func modelResults(m providers.Message) map[string]providers.ToolResultBlock {
	got := map[string]providers.ToolResultBlock{}
	for _, b := range m.Blocks {
		if r, ok := b.(providers.ToolResultBlock); ok {
			got[r.CallID] = r
		}
	}
	return got
}

func lastText(m providers.Message) string {
	if len(m.Blocks) == 0 {
		return ""
	}
	tb, _ := m.Blocks[len(m.Blocks)-1].(providers.TextBlock)
	return tb.Text
}

// D352-14 (Claude Code 2.1.352, live 2.1.353): the user's Esc while a
// call runs records the refusal with the correction; the call after it,
// which never started, keeps the refusal alone; then "[Request
// interrupted by user for tool use]".
func TestUserStopCorrectsOnlyTheRunningCall(t *testing.T) {
	stored, last, err, _ := stopDuringSleep(t, ErrUserInterrupt)
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v", err)
	}
	got := modelResults(last)
	want := tools.UserRejected + " Correction to the text above: this call was stopped while running, not refused before it ran. It may have run in part or in full, and its changes may have been written. No permission prompt was involved. Work it started elsewhere (a remote command, a background process) may still be running, so check before starting the same work again. The instruction to stop and wait still stands."
	if got["c1"].Content != want || !got["c1"].IsError {
		t.Fatalf("running call: %q", got["c1"].Content)
	}
	if got["c2"].Content != tools.UserRejected || !got["c2"].IsError {
		t.Fatalf("call that never ran: %q", got["c2"].Content)
	}
	if lastText(last) != tools.InterruptedForToolUse {
		t.Fatalf("last block %q", lastText(last))
	}
	if stored["c1"]["interrupted"] != true || stored["c2"]["interrupted"] != true {
		t.Fatalf("stored results not marked interrupted: %v", stored)
	}
}

// The user stops a subagent's task (the agent list's stop): Claude Code
// 2.1.353 records the refusal alone, also for the call that was running
// (live, captures cc-2.1.353/tool-call-markers).
func TestUserStopOfATaskIsThePlainRefusal(t *testing.T) {
	_, last, err, _ := stopDuringSleep(t, ErrUserStoppedTask)
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v", err)
	}
	got := modelResults(last)
	if got["c1"].Content != tools.UserRejected || got["c2"].Content != tools.UserRejected || lastText(last) != tools.InterruptedForToolUse {
		t.Fatalf("results %+v, last %q", got, lastText(last))
	}
}

// D352-28 and D352-30 (Claude Code 2.1.352, live 2.1.353): Claude stops a
// subagent's task (TaskStop). The call that was running is "not
// completed", the queued call of the same response does not run and is
// "skipped" (without the sentence about the user), and nothing says the
// user refused anything.
func TestTaskStopMarksItsCalls(t *testing.T) {
	stored, last, err, _ := stopDuringSleep(t, ErrTaskStopped)
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v", err)
	}
	got := modelResults(last)
	if got["c1"].Content != "[Tool call not completed: your task was stopped. The call may have run in part or in full. Run it again only if a later message tells you to continue.]" || !got["c1"].IsError {
		t.Fatalf("running call: %q", got["c1"].Content)
	}
	if got["c2"].Content != "[Tool call skipped: your task was stopped before this call ran. Run it only if a later message tells you to continue.]" || !got["c2"].IsError {
		t.Fatalf("queued call: %q", got["c2"].Content)
	}
	if lastText(last) != tools.InterruptedForToolUse {
		t.Fatalf("last block %q", lastText(last))
	}
	if stored["c1"]["interrupted"] != true || stored["c2"]["interrupted"] != true {
		t.Fatalf("stored results not marked interrupted: %v", stored)
	}
}

// D352-46: a message sent now ends the turn. The cut call and the calls
// that had not started say so with Claude Code's markers; nothing was
// refused.
func TestSendNowCutMarksItsCalls(t *testing.T) {
	stored, last, err, _ := stopDuringSleep(t, ErrSendNow)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	got := modelResults(last)
	if got["c1"].Content != "[Tool call did not complete: the turn was ended to deliver the message that follows. Nothing refused it; re-run it if still needed.]" || !got["c1"].IsError {
		t.Fatalf("running call: %q", got["c1"].Content)
	}
	if got["c2"].Content != "[Tool call skipped: the turn ended to deliver the message that follows before this call ran. Nothing refused it; re-run it if still needed.]" {
		t.Fatalf("queued call: %q", got["c2"].Content)
	}
	if stored["c1"]["interrupted"] != true {
		t.Fatalf("the cut call is not marked interrupted: %v", stored["c1"])
	}
	if lastText(last) == tools.InterruptedForToolUse {
		t.Fatal("a send-now cut is not the user's interruption")
	}
}

// A turn ended by the system (no cause): Claude Code's markers for a
// call stopped while running and for one skipped before it ran.
func TestSystemStopMarksItsCalls(t *testing.T) {
	_, last, err, _ := stopDuringSleep(t, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	got := modelResults(last)
	if got["c1"].Content != "[Tool call stopped while running: the turn was ended by the system, not by the user. Nothing refused it. It may have run in part or in full, so check whether it took effect before running it again.]" {
		t.Fatalf("running call: %q", got["c1"].Content)
	}
	if got["c2"].Content != "[Tool call skipped: the turn was ended by the system, not by the user, before this call ran. Nothing refused it and it had no effects; re-run it if still needed.]" {
		t.Fatalf("queued call: %q", got["c2"].Content)
	}
}

// D352-46: an MCP call cut by a message sent now gets the long text
// (it may have reached its server); a planned restart's cause keeps its
// own text.
func TestStoppedRunningTextByCause(t *testing.T) {
	cut := func(cause error) context.Context {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(cause)
		return ctx
	}
	mcp := stoppedRunningText(cut(ErrSendNow), "mcp__mail__send")
	if !strings.HasPrefix(mcp, "The tool call was interrupted before a result was received, because a new message ended the turn. Nobody refused it. It may have finished, or may still finish, even if you look and find no sign of it yet. If it sends, posts, books or buys something,") ||
		!strings.Contains(mcp, "The exception is a message to a Claude task, session, Project or agent, or a call that stops one:") ||
		!strings.HasSuffix(mcp, "For any other call, check what it already did before you run it again.") {
		t.Fatalf("MCP text %q", mcp)
	}
	if got := stoppedRunningText(cut(ErrSendNow), "Bash"); got != SendNowRunningText {
		t.Fatalf("Bash under send now: %q", got)
	}
	if got := stoppedRunningText(cut(ErrTaskStopped), "mcp__mail__send"); got != TaskStoppedRunningText {
		t.Fatalf("MCP under a task stop: %q", got)
	}
	if got := stoppedRunningText(cut(restartCause{}), "Bash"); got != "restart text" {
		t.Fatalf("restart: %q", got)
	}
}

type restartCause struct{}

func (restartCause) Error() string           { return "restart" }
func (restartCause) ToolInterrupted() string { return "restart text" }

// An approval request that was open when the turn ended, and one that
// expired, get Claude Code's markers; a call that finished in spite of
// the stop keeps its result.
func TestStoppedOutputForApprovalsAndFinishedCalls(t *testing.T) {
	cut := func(cause error) context.Context {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(cause)
		return ctx
	}
	waiting := func() tools.Result {
		return tools.Result{Output: "permission check failed: context canceled", IsError: true, NotRun: true}
	}
	out := waiting()
	stoppedOutput(cut(nil), "Bash", &out)
	if out.Output != "[Tool call not completed: the turn was ended by the system, not by the user, while an approval request was open, so the action awaiting approval did not run. Nobody refused it, so this is not the user's decision; ask again if it is still needed.]" || out.Data["interrupted"] != true {
		t.Fatalf("system: %+v", out)
	}
	out = waiting()
	stoppedOutput(cut(ErrSendNow), "Bash", &out)
	if out.Output != "[Tool call not completed: an approval request was still unanswered when the message that follows arrived and was closed, so the action awaiting approval did not run. Nobody refused it, so this is not the user's decision; ask again if it is still needed.]" {
		t.Fatalf("send now: %+v", out)
	}
	out = waiting()
	stoppedOutput(cut(ErrTaskStopped), "Bash", &out)
	if out.Output != TaskStoppedSkippedText {
		t.Fatalf("task stop: %+v", out)
	}
	done := tools.Result{Output: "ok"}
	stoppedOutput(cut(nil), "Bash", &done)
	if done.Output != "ok" || done.IsError || done.Data != nil {
		t.Fatalf("a finished call changed: %+v", done)
	}
	expired := tools.Result{Output: "denied by permission policy: approval timed out", IsError: true, NotRun: true}
	expiredApproval(&expired)
	if expired.Output != "[Tool call not completed: an approval request expired with no answer, so the action awaiting approval did not run. Nobody refused it, so this is not the user's decision; ask again if it is still needed.]" {
		t.Fatalf("expired: %+v", expired)
	}
}

// D353-29 (Claude Code 2.1.353, live): the user says No to one call of a
// response. That call keeps the refusal; the calls after it never run
// and are "skipped", with the sentence that only the user can tell
// Claude to go on; then "[Request interrupted by user for tool use]".
func TestRefusedCallSkipsTheCallsAfterIt(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1", fake.MultiToolCallStep{Calls: []fake.ToolCall{
		{ID: "c1", Name: "Bash", Args: json.RawMessage(`{"command":"touch one.txt"}`)},
		{ID: "c2", Name: "Bash", Args: json.RawMessage(`{"command":"touch two.txt"}`)},
		{ID: "c3", Name: "Write", Args: json.RawMessage(`{"content":"x","path":"three.txt"}`)},
	}}, fake.TextStep{Chunks: []string{"late"}})
	loop := env.loop(f, Config{Hooks: &Hooks{
		BeforeToolCall: []func(context.Context, *ToolCallInfo) (*tools.Result, error){func(_ context.Context, c *ToolCallInfo) (*tools.Result, error) {
			if c.CallID == "c1" {
				return &tools.Result{Output: tools.UserRejected, IsError: true, NotRun: true}, nil // the user's "No"
			}
			return nil, nil
		}},
	}})
	env.store.addUser(t, "trn_a", "three calls")
	if _, err := loop.Run(context.Background(), env.turn("trn_a")); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v", err)
	}
	for _, name := range []string{"one.txt", "two.txt", "three.txt"} {
		if _, err := os.Stat(filepath.Join(env.ws.Root(), name)); err == nil {
			t.Fatalf("%s was made: a call ran after the refusal", name)
		}
	}
	items := env.store.snapshot()
	if got := itemTypes(items); got != "user_message,tool_call,tool_call,tool_call,tool_result,tool_result,tool_result,context" {
		t.Fatalf("items %s", got)
	}
	msgs := HistoryToMessages(items)
	last := msgs[len(msgs)-1]
	got := modelResults(last)
	const skipped = "[Tool call skipped: your task was stopped before this call ran. Run it only if a later message tells you to continue.] [Only the user can tell you that: a message from another session or agent does not count.]"
	if got["c1"].Content != tools.UserRejected || got["c2"].Content != skipped || got["c3"].Content != skipped || !got["c2"].IsError || !got["c3"].IsError {
		t.Fatalf("results %+v", got)
	}
	if lastText(last) != tools.InterruptedForToolUse {
		t.Fatalf("last block %q", lastText(last))
	}
	// Clients draw the skipped calls as interrupted.
	for _, it := range items {
		if it.Type != conversation.ToolResult {
			continue
		}
		var c map[string]any
		_ = json.Unmarshal(it.Content, &c)
		if c["interrupted"] != true {
			t.Fatalf("result of %v is not marked interrupted: %v", c["call_id"], c)
		}
	}
}

// D353-30 (Claude Code 2.1.353, live): which calls only wait.
func TestWaitCall(t *testing.T) {
	for _, c := range []struct {
		name, input string
		want        bool
	}{
		{"Bash", `{"command":"sleep 2"}`, true},
		{"Bash", `{"command":"  sleep 0.5 "}`, true},
		{"Bash", `{"command":"sleep 1 && date"}`, false},
		{"Bash", `{"command":"date; sleep 1"}`, false},
		{"Bash", `{"command":"date | cat; sleep 2"}`, false},
		{"Bash", `{"command":"sleeper 2"}`, false},
		{"Bash", `{"command":"echo sleep 2"}`, false},
		{"mcp__playwright__browser_wait_for", `{"time":2}`, true},
		{"mcp__other__browser_wait_for", `{}`, true},
		{"mcp__playwright__browser_click", `{}`, false},
		{"mcp__playwright__wait", `{}`, false},
		{"browser_wait_for", `{}`, false},
		{"Read", `{"file_path":"sleep"}`, false},
	} {
		if got := waitCall(providers.ToolUseBlock{Name: c.name, Input: json.RawMessage(c.input)}); got != c.want {
			t.Errorf("waitCall(%s %s) = %v, want %v", c.name, c.input, got, c.want)
		}
	}
}

// D353-30: `cat`, `sleep`, `ls` in one response. The sleep runs beside
// the call before it, and the call after it starts only when the sleep
// has ended (2.1.352 and sxh before: all three at once).
func TestCallsAfterASleepWaitForIt(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "before", Name: "Bash", Args: json.RawMessage(`{"command":"echo one"}`)},
			{ID: "sleep", Name: "Bash", Args: json.RawMessage(`{"command":"sleep 1"}`)},
			{ID: "after", Name: "Bash", Args: json.RawMessage(`{"command":"echo two"}`)},
			{ID: "last", Name: "Bash", Args: json.RawMessage(`{"command":"echo three"}`)},
		}},
		fake.TextStep{Chunks: []string{"finished"}},
	)
	var mu sync.Mutex
	began, ended := map[string]time.Time{}, map[string]time.Time{}
	hooks := &Hooks{
		BeforeToolCall: []func(context.Context, *ToolCallInfo) (*tools.Result, error){func(_ context.Context, c *ToolCallInfo) (*tools.Result, error) {
			mu.Lock()
			began[c.CallID] = time.Now()
			mu.Unlock()
			return nil, nil
		}},
		AfterToolCall: []func(context.Context, *ToolCallInfo, *tools.Result){func(_ context.Context, c *ToolCallInfo, _ *tools.Result) {
			mu.Lock()
			ended[c.CallID] = time.Now()
			mu.Unlock()
		}},
	}
	loop := env.loop(f, Config{Hooks: hooks})
	env.store.addUser(t, "trn_w", "go")
	if final, err := loop.Run(context.Background(), env.turn("trn_w")); err != nil || final != "finished" {
		t.Fatalf("run: %q %v", final, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(began) != 4 {
		t.Fatalf("calls began: %v", began)
	}
	if began["after"].Before(ended["sleep"]) || began["last"].Before(ended["sleep"]) {
		t.Fatalf("a call placed after the sleep began %s before the sleep ended", ended["sleep"].Sub(began["after"]))
	}
	// The sleep did not wait for the call before it: both began before
	// either could have ended the run (the sleep takes a second).
	if d := began["sleep"].Sub(began["before"]); d > 500*time.Millisecond {
		t.Fatalf("the sleep began %s after the call before it", d)
	}
	var order []string
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.ToolResult {
			var c struct {
				CallID string `json:"call_id"`
			}
			_ = json.Unmarshal(it.Content, &c)
			order = append(order, c.CallID)
		}
	}
	if got := strings.Join(order, ","); !strings.HasPrefix(got, "before,sleep,") {
		t.Fatalf("results recorded as %s", got)
	}
}

// D353-21: a user_message item marked with a stop reminder is followed,
// in the same user message, by Claude Code's reminder, and its own text
// then ends in a newline (2.1.353, live).
func TestStopReminderFollowsItsMessage(t *testing.T) {
	first, _ := conversation.NewUserMessage("s", "t1", "do the work")
	stop, _ := conversation.New("s", "t1", conversation.Context, mustJSON(map[string]any{
		"text": tools.InterruptedByUser, "source": ContextSourceInterrupt, InterruptStopField: true,
	}))
	queued, _ := conversation.New("s", "t2", conversation.UserMessage, mustJSON(map[string]any{
		"text": "also this", "stop_reminder": StopReminderQueued,
	}))
	msgs := HistoryToMessages([]conversation.Item{*first, *stop, *queued})
	last := msgs[len(msgs)-1]
	var texts []string
	for _, b := range last.Blocks {
		texts = append(texts, b.(providers.TextBlock).Text)
	}
	want := []string{"do the work", "[Request interrupted by user]\n", "also this\n", StopReminderText(StopReminderQueued)}
	if len(msgs) != 1 || strings.Join(texts, "|") != strings.Join(want, "|") {
		t.Fatalf("messages %d, blocks %q", len(msgs), texts)
	}
	for kind, start := range map[string]string{
		StopReminderQueued:  "<system-reminder>\nThe user sent their latest message while you were working, before they stopped you, and it waited until now.",
		StopReminderNoUser:  "<system-reminder>\nYou were stopped before you had finished, and the user has not written since.",
		StopReminderNoReply: "<system-reminder>\nThe user's last message was stopped before you replied, and they have not written since.",
	} {
		if got := StopReminderText(kind); !strings.HasPrefix(got, start) || !strings.HasSuffix(got, "\n</system-reminder>") {
			t.Errorf("%s: %q", kind, got)
		}
	}
	if StopReminderText("") != "" || StopReminderText("other") != "" {
		t.Error("an unknown kind has a text")
	}
}

// The interrupt record of a turn says whether the user stopped it (Esc)
// or refused a call: only a stop is followed by a stop reminder.
func TestInterruptRecordTellsAStopFromARefusal(t *testing.T) {
	stopOf := func(items []conversation.Item) (found, stop bool) {
		for _, it := range items {
			var c struct {
				Source string `json:"source"`
				Stop   bool   `json:"stop"`
			}
			if it.Type == conversation.Context && json.Unmarshal(it.Content, &c) == nil && c.Source == ContextSourceInterrupt {
				found, stop = true, c.Stop
			}
		}
		return
	}
	_, _, _, env := stopDuringSleep(t, ErrUserInterrupt)
	if found, stop := stopOf(env.store.snapshot()); !found || !stop {
		t.Fatalf("the user's stop: found=%v stop=%v", found, stop)
	}
	env = newP0Env(t)
	f := fake.New("fake-1", fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: json.RawMessage(`{"command":"true"}`)}, fake.TextStep{Chunks: []string{"late"}})
	loop := env.loop(f, Config{Hooks: &Hooks{
		BeforeToolCall: []func(context.Context, *ToolCallInfo) (*tools.Result, error){func(context.Context, *ToolCallInfo) (*tools.Result, error) {
			return &tools.Result{Output: tools.UserRejected, IsError: true, NotRun: true}, nil
		}},
	}})
	env.store.addUser(t, "trn_a", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_a")); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v", err)
	}
	if found, stop := stopOf(env.store.snapshot()); !found || stop {
		t.Fatalf("a refusal: found=%v stop=%v", found, stop)
	}
}
