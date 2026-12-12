package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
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

// TestHookRowsBeforeTheFirstTurn: the SessionStart hooks of a session's
// first prompt run before its turn is stored. Their rows are kept, ahead
// of the first prompt, as Claude Code 2.1.339 writes the rows of its
// SessionStart hooks at the head of the transcript (parentUuid null,
// before the first user row).
func TestHookRowsBeforeTheFirstTurn(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{
		files: map[string]string{
			"fail.sh": "echo oops >&2\nexit 1\n",
			"say.sh":  `echo '{"systemMessage":"hello from hook"}'` + "\n",
		},
		configure: func(c *config.Config) {
			c.Hooks.SessionStart = hookList(
				config.HookSpec{Command: "sh fail.sh"},
				config.HookSpec{Command: "sh say.sh"},
			)
		},
	})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	if tr := e.run(e.c, sid, "hello first"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	items, err := e.c.ConversationList(context.Background(), sid, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, it := range items {
		var c map[string]any
		_ = json.Unmarshal(it.Content, &c)
		switch {
		case it.Type == "system" && c["subtype"] != nil:
			text, _ := c["text"].(string)
			if c["subtype"] == "hook_success" {
				// The run itself: no text (no client draws it), with
				// what the hook printed and how long it ran.
				if c["duration_ms"] == nil || c["exit_code"] != float64(0) {
					t.Errorf("hook_success row: %v", c)
				}
				text, _ = c["stdout"].(string)
				text = strings.TrimSpace(text)
			}
			order = append(order, c["subtype"].(string)+"|"+c["hook_name"].(string)+"|"+text)
		case it.Type == "user_message":
			order = append(order, "user")
		}
	}
	want := []string{
		"hook_non_blocking_error|SessionStart:startup|SessionStart:startup hook error: Failed with non-blocking status code: oops",
		`hook_success|SessionStart:startup|{"systemMessage":"hello from hook"}`,
		"hook_system_message|SessionStart:startup|SessionStart:startup says: hello from hook",
		"user",
	}
	if strings.Join(order, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows = %q\nwant %q", order, want)
	}
	// The model read none of the rows.
	for _, req := range e.d.Fake().Requests() {
		if txt := reqText(req); strings.Contains(txt, "hello from hook") || strings.Contains(txt, "non-blocking status") {
			t.Fatalf("a hook row reached the model: %s", txt)
		}
	}
}

// TestQuestionDialogHooks (EXT-01): an AskUserQuestion dialog runs the
// hooks of Claude Code's permission prompt for the tool. A
// PermissionRequest hook (matcher AskUserQuestion) gets {questions} and
// may answer with updatedInput.answers; when no hook answers, the
// permission_prompt Notification ("Claude needs your permission") runs
// once the dialog has waited.
func TestQuestionDialogHooks(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "hooks.jsonl")
	script := `in=$(cat); printf '%s\n' "$in" >> '` + logf + `'; case "$in" in ` +
		`*'Which color?'*) echo '{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow","updatedInput":{"answers":{"Which color?":"Blue"}}}}}';; esac`
	e := newEnv(t, envOpts{interactions: true, configure: func(c *config.Config) {
		c.Hooks.PermissionRequest = hookList(config.HookSpec{Matcher: "AskUserQuestion", Command: script})
		c.Hooks.Notification = hookList(config.HookSpec{Command: `cat >> '` + logf + `'; echo >> '` + logf + `'`})
		c.Hooks.PostToolUse = hookList(config.HookSpec{Matcher: "AskUserQuestion", Command: `cat >> '` + logf + `'; echo >> '` + logf + `'`})
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	read := func(event string) []map[string]any {
		b, _ := os.ReadFile(logf)
		var out []map[string]any
		for _, l := range strings.Split(string(b), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil && m["hook_event_name"] == event {
				out = append(out, m)
			}
		}
		return out
	}
	question := func(q string) json.RawMessage {
		return json.RawMessage(`{"questions":[{"question":"` + q + `","header":"Pick","multiSelect":false,"options":[{"label":"Blue","description":"b"},{"label":"Red","description":"r"}]}]}`)
	}

	// No hook answers: the dialog waits, the notification runs.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "q1", Tool: "AskUserQuestion", Args: question("Which database?")},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.submit(sid, "ask")
	waitFor(t, "the permission_prompt notification", func() bool {
		for _, n := range read("Notification") {
			if n["notification_type"] == "permission_prompt" {
				return n["message"] == "Claude needs your permission"
			}
		}
		return false
	})
	reqs := read("PermissionRequest")
	if len(reqs) != 1 || reqs[0]["tool_name"] != "AskUserQuestion" {
		t.Fatalf("PermissionRequest inputs = %v", reqs)
	}
	if in, _ := reqs[0]["tool_input"].(map[string]any); in == nil || in["questions"] == nil {
		t.Fatalf("PermissionRequest tool_input = %v", reqs[0]["tool_input"])
	}
	list, err := e.c.InteractionList(ctx, client.InteractionListOptions{SessionID: sid, State: "PENDING"})
	if err != nil || len(list) != 1 {
		t.Fatalf("pending interactions = %v (%v)", list, err)
	}
	if _, err := e.c.InteractionAnswer(ctx, list[0].ID, map[string]any{"answers": map[string]any{"Which database?": "Blue"}}, ""); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(sid, tr.ID)

	// The hook answers: nobody is asked.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "q2", Tool: "AskUserQuestion", Args: question("Which color?")},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "ask again"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	all := e.d.Fake().Requests()
	if txt := reqText(all[len(all)-1]); !strings.Contains(txt, `\"Which color?\"=\"Blue\"`) {
		t.Fatalf("the hook's answer did not reach the model: %s", txt)
	}
	// PostToolUse gets Claude Code's result object: {questions, answers}.
	post := read("PostToolUse")
	if len(post) != 2 {
		t.Fatalf("PostToolUse inputs = %v", post)
	}
	resp, _ := post[1]["tool_response"].(map[string]any)
	if answers, _ := resp["answers"].(map[string]any); answers["Which color?"] != "Blue" || resp["questions"] == nil {
		t.Fatalf("AskUserQuestion tool_response = %v", post[1]["tool_response"])
	}
}

// TestBackgroundAgentNotification (EXT-01): a background agent that
// ends runs the parent session's agent_completed Notification hooks
// with Claude Code's "<label> finished".
func TestBackgroundAgentNotification(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "notify.jsonl")
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.Notification = hookList(config.HookSpec{Matcher: "agent_completed", Command: `cat >> '` + logf + `'; echo >> '` + logf + `'`})
	})
	if _, err := e.c.WorkspaceTrustSet(context.Background(), e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	taskArgs, _ := json.Marshal(map[string]any{"description": "look around", "prompt": "CHILD look around", "run_in_background": true})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: taskArgs}}},
			{Text: []string{"parent done"}},
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{{Text: []string{"child found 42"}}}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}},
	}})
	if tr := e.run(e.c, sid, "delegate"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	var n map[string]any
	waitFor(t, "the agent_completed notification", func() bool {
		b, _ := os.ReadFile(logf)
		for _, l := range strings.Split(string(b), "\n") {
			if json.Unmarshal([]byte(l), &n) == nil && n["notification_type"] == "agent_completed" {
				return true
			}
		}
		return false
	})
	if n["message"] != "look around finished" || n["session_id"] != sid || n["hook_event_name"] != "Notification" {
		t.Fatalf("notification = %v", n)
	}
}

// TestAsyncRewakeHook (EXT-02): an asyncRewake hook runs in the
// background without holding the tool call; when it exits with code 2
// its stderr wakes the idle session as a <task-notification> ("Stop
// hook feedback").
func TestAsyncRewakeHook(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{
		files: map[string]string{"a.txt": "x"},
		configure: func(c *config.Config) {
			c.Hooks.PostToolUse = hookList(config.HookSpec{Matcher: "Read", Command: "sleep 0.5; echo the build broke >&2; exit 2", AsyncRewake: true})
		},
	})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"a.txt"}`)},
		fake.TextStep{Chunks: []string{"done"}},
		fake.TextStep{Chunks: []string{"looking at the build"}},
	)
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "the turn the hook woke", func() bool {
		turns, err := e.c.TurnList(context.Background(), sid, 10)
		return err == nil && len(turns) == 2 && turns[0].Status == "COMPLETED"
	})
	reqs := e.d.Fake().Requests()
	txt := reqText(reqs[len(reqs)-1])
	for _, want := range []string{"task-notification", "Stop hook feedback", `Stop hook blocking error from command`, "the build broke"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("the wake-up lacks %q: %s", want, txt)
		}
	}
}

// TestAsyncRewakeHookTexts (EXT-02): the hook keys rewakeMessage and
// rewakeSummary replace the prefix of the model's text and the summary
// of the wake-up, as in Claude Code 2.1.337 (f4t).
func TestAsyncRewakeHookTexts(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{
		files: map[string]string{"a.txt": "x"},
		configure: func(c *config.Config) {
			c.Hooks.PostToolUse = hookList(config.HookSpec{Matcher: "Read", Command: "echo the build broke >&2; exit 2", AsyncRewake: true,
				RewakeMessage: "The linter says:", RewakeSummary: "Lint feedback"})
		},
	})
	if caps, err := e.c.Capabilities(context.Background()); err != nil || !caps.Has("hook_rewake") {
		t.Fatalf("hook_rewake is not advertised (%v)", err)
	}
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"a.txt"}`)},
		fake.TextStep{Chunks: []string{"done"}},
		fake.TextStep{Chunks: []string{"looking at the build"}},
	)
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	var txt string
	waitFor(t, "the wake-up", func() bool {
		reqs := e.d.Fake().Requests()
		txt = reqPlain(reqs[len(reqs)-1])
		return strings.Contains(txt, "task-notification")
	})
	for _, want := range []string{"<summary>Lint feedback</summary>", "The linter says: the build broke"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("the wake-up lacks %q: %s", want, txt)
		}
	}
	for _, not := range []string{"Stop hook feedback", "Stop hook blocking error"} {
		if strings.Contains(txt, not) {
			t.Fatalf("the wake-up still has the default %q: %s", not, txt)
		}
	}
}

// TestAsyncRewakeWakeLimit (EXT-02): asyncRewake Stop hooks that keep
// waking the model are held after CLAUDE_CODE_STOP_HOOK_BLOCK_CAP wakes
// (Claude Code's JTn): the next wake-up starts no turn, hook.rewake_held
// tells the user, and the text reaches the model with its next request
// under the summary "... (started no turn: hook wake limit reached)". A
// turn the user starts resets the count.
func TestAsyncRewakeWakeLimit(t *testing.T) {
	t.Setenv("CLAUDE_CODE_STOP_HOOK_BLOCK_CAP", "2")
	e := newEnv(t, envOpts{
		configure: func(c *config.Config) {
			c.Hooks.Stop = hookList(config.HookSpec{Command: "echo not done yet >&2; exit 2", AsyncRewake: true})
		},
	})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	// The user's turn and the two turns the hook woke; the third exit 2
	// is held.
	waitFor(t, "hook.rewake_held", func() bool { return len(e.events(sid, "hook.rewake_held")) == 1 })
	held := e.events(sid, "hook.rewake_held")[0]
	msg, _ := held["message"].(string)
	if !strings.HasPrefix(msg, "A background hook woke Claude 2 consecutive times\u2014holding its output for the next turn. For Stop/SubagentStop hooks, check stop_hook_active") ||
		held["hook_event"] != "Stop" || held["limit"] != float64(2) {
		t.Fatalf("hook.rewake_held = %v", held)
	}
	time.Sleep(500 * time.Millisecond)
	turns, err := e.c.TurnList(context.Background(), sid, 10)
	if err != nil || len(turns) != 3 {
		t.Fatalf("turns = %d (%v), want 3: the held wake-up starts none", len(turns), err)
	}
	// The next turn gets the held text, and resets the count: its Stop
	// hook wakes the model again.
	if tr := e.run(e.c, sid, "and now?"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	var got string
	for _, r := range e.d.Fake().Requests() {
		if s := reqPlain(r); strings.Contains(s, "hook wake limit reached") {
			got = s
		}
	}
	if !strings.Contains(got, "<summary>Stop hook feedback (started no turn: hook wake limit reached)</summary>") ||
		!strings.Contains(got, `Stop hook blocking error from command "Stop": not done yet`) {
		t.Fatalf("the held wake-up did not reach the model: %s", got)
	}
	waitFor(t, "a wake-up after the reset", func() bool {
		turns, err := e.c.TurnList(context.Background(), sid, 10)
		return err == nil && len(turns) >= 5
	})
	if n := len(e.events(sid, "hook.rewake_held")); n > 2 {
		t.Fatalf("hook.rewake_held recorded %d times", n)
	}
}

// TestAsyncRewakeBrokenInstall (EXT-02): an asyncRewake hook whose
// interpreter could not open the hook's own script is reported once as a
// broken installation, in Claude Code's words; the identical repeat is
// dropped.
func TestAsyncRewakeBrokenInstall(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "gone", "check.sh")
	e := newEnv(t, envOpts{
		files: map[string]string{"a.txt": "x"},
		configure: func(c *config.Config) {
			c.Hooks.PostToolUse = hookList(config.HookSpec{Matcher: "Read", AsyncRewake: true,
				Command: "echo \"sh: 0: cannot open " + missing + ": No such file\" >&2; exit 2 # sh " + missing})
		},
	})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "read", Match: "^read", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Read", Args: json.RawMessage(`{"path":"a.txt"}`)}}},
			{Text: []string{"done"}},
		}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	var txt string
	waitFor(t, "the broken-installation report", func() bool {
		reqs := e.d.Fake().Requests()
		txt = reqPlain(reqs[len(reqs)-1])
		return strings.Contains(txt, "task-notification")
	})
	for _, want := range []string{
		"<summary>PostToolUse hook could not open check.sh</summary>",
		"PostToolUse:Read hook could not run: " + missing + " cannot be opened, so its command exited with code 2 without doing any work. This is a broken hook installation, not feedback on your work; it is reported this once and identical repeats are dropped. Interpreter output: sh: 0: cannot open " + missing,
	} {
		if !strings.Contains(txt, want) {
			t.Fatalf("the report lacks %q: %s", want, txt)
		}
	}
	waitFor(t, "the turn the report started", func() bool {
		turns, err := e.c.TurnList(context.Background(), sid, 10)
		return err == nil && len(turns) == 2 && turns[0].Status == "COMPLETED"
	})
	// The same failure again wakes nobody.
	if tr := e.run(e.c, sid, "read it again"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	time.Sleep(time.Second)
	if turns, err := e.c.TurnList(context.Background(), sid, 10); err != nil || len(turns) != 3 {
		t.Fatalf("turns = %d (%v), want 3: the repeat starts none", len(turns), err)
	}
}

// TestHookUsageFields (EXT-24): a Stop hook is told the background work
// in flight and the schedules that will wake the session
// (background_tasks, session_crons: empty lists when there is none); a
// SessionStart hook of a resumed session gets the seconds since the last
// response, the context in tokens and whether the prompt cache likely
// expired.
func TestHookUsageFields(t *testing.T) {
	logf := filepath.Join(t.TempDir(), "hooks.jsonl")
	logCmd := `cat >> '` + logf + `'; echo >> '` + logf + `'`
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.Stop = hookList(config.HookSpec{Command: logCmd})
		c.Hooks.SessionStart = hookList(config.HookSpec{Command: logCmd})
	})
	read := func(event string) []map[string]any {
		b, _ := os.ReadFile(logf)
		var out []map[string]any
		for _, l := range strings.Split(string(b), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil && m["hook_event_name"] == event {
				out = append(out, m)
			}
		}
		return out
	}
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"one"}, Usage: providers.Usage{InputTokens: 1200, OutputTokens: 34}})
	if tr := e.run(e.c, sid, "first"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "the Stop hook", func() bool { return len(read("Stop")) == 1 })
	stop := read("Stop")[0]
	if tasks, ok := stop["background_tasks"].([]any); !ok || len(tasks) != 0 {
		t.Fatalf("background_tasks = %#v", stop["background_tasks"])
	}
	if crons, ok := stop["session_crons"].([]any); !ok || len(crons) != 0 {
		t.Fatalf("session_crons = %#v", stop["session_crons"])
	}
	if start := read("SessionStart"); len(start) != 1 || start[0]["source"] != "startup" || start[0]["seconds_since_last_response"] != nil {
		t.Fatalf("SessionStart at startup = %v", start)
	}

	e.d.Restart(t)
	e.c = e.d.Client(t)
	if _, err := e.c.SessionAttach(context.Background(), sid, "controller"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"two"}})
	if tr := e.run(e.c, sid, "second"); tr.Status != "COMPLETED" {
		t.Fatalf("turn after the restart = %+v", tr)
	}
	waitFor(t, "the SessionStart hook of the resumed session", func() bool { return len(read("SessionStart")) == 2 })
	resume := read("SessionStart")[1]
	if resume["source"] != "resume" {
		t.Fatalf("SessionStart after a restart = %v", resume)
	}
	secs, ok := resume["seconds_since_last_response"].(float64)
	if expired, has := resume["prompt_cache_likely_expired"].(bool); !ok || secs < 0 || !has || expired || resume["context_tokens"] != float64(1234) {
		t.Fatalf("resume fields = %v (usage.recorded: %d)", resume, len(e.events(sid, "usage.recorded")))
	}
}

// reqPlain is every string of a model request, unescaped, one per line.
func reqPlain(req providers.Request) string {
	b, _ := json.Marshal(req)
	var v any
	_ = json.Unmarshal(b, &v)
	var sb strings.Builder
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case string:
			sb.WriteString(t)
			sb.WriteByte('\n')
		case []any:
			for _, e := range t {
				walk(e)
			}
		case map[string]any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	return sb.String()
}
