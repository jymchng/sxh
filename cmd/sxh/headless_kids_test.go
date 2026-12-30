package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// kidScript is a parent that starts an agent, the agent's two calls
// (each response slow by delay ms) and the answer to its notification.
func kidScript(ws string, background bool, delay int) *fake.Script {
	args, _ := json.Marshal(map[string]any{"description": "Look around", "prompt": "CHILD look", "run_in_background": background})
	read, _ := json.Marshal(map[string]any{"file_path": filepath.Join(ws, "notes.txt")})
	more, _ := json.Marshal(map[string]any{"file_path": filepath.Join(ws, "more.txt")})
	return &fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "call_9", Name: "Agent", Args: args}}},
			{Text: []string{"parent done"}},
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "kid_1", Name: "Read", Args: read}}, FirstTokenDelayMS: delay},
			{ToolCalls: []fake.ToolCall{{ID: "kid_2", Name: "Read", Args: more}}, FirstTokenDelayMS: delay},
			{Text: []string{"child report"}, FirstTokenDelayMS: delay},
		}},
		{Name: "second", Match: "^second$", Steps: []fake.ScriptStep{{Text: []string{"second answer"}}}},
		{Name: "notice", Match: "task-notification", Steps: []fake.ScriptStep{{Text: []string{"lead saw it"}}}},
	}}
}

// lineKind names a stream-json line for an order check: "tu", "tr" and
// "tx" for an assistant's tool call, a tool result and a text, with
// "c:" before a subagent's; a system line by its subtype.
func lineKind(m map[string]any) string {
	switch m["type"] {
	case "assistant", "user":
		k := "tx"
		if msg, _ := m["message"].(map[string]any); msg != nil {
			if c, _ := msg["content"].([]any); len(c) > 0 {
				if b, _ := c[0].(map[string]any); b != nil {
					k = map[string]string{"tool_use": "tu", "tool_result": "tr"}[fmt.Sprint(b["type"])]
					if k == "" {
						k = "tx"
					}
				}
			}
		}
		if m["type"] == "user" && k == "tx" {
			k = "prompt"
		}
		if m["parent_tool_use_id"] != nil {
			k = "c:" + k
		}
		return k
	case "system":
		return fmt.Sprint(m["subtype"])
	}
	return fmt.Sprint(m["type"])
}

// kidKinds are the kinds of the lines that keep says to keep.
func kidKinds(lines []map[string]any, keep func(string) bool) string {
	var out []string
	for _, m := range lines {
		if k := lineKind(m); keep(k) {
			out = append(out, k)
		}
	}
	return strings.Join(out, " ")
}

func agentLine(k string) bool {
	return strings.HasPrefix(k, "c:") || strings.HasPrefix(k, "task_")
}

// Claude Code 2.1.358 (live, parity runs oddagent/bg and fg): a subagent's
// lines are written as the agent works, each call with one
// task_progress that says what the call does: after the call's line for
// a background agent (before it for one in the foreground, which the
// parity run oddagent/fg holds). They follow
// the agent's task_started and precede its task_updated and
// task_notification. The order asserted here is that of each stream's
// stored events, whatever the machine's speed.
func TestStreamJSONAgentLinesAsTheyHappen(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	kidFiles(t, ws)
	d.Fake().SetScript(kidScript(ws, true, 0))
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, verbose: true,
		cc: newCCOut(sid), waitBackground: true, denyPrompts: true, workspace: ws}
	if code := r.run(context.Background(), "delegate", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	lines := ndjson(t, out.String())
	const want = "task_started c:tu task_progress c:tr c:tu task_progress c:tr c:tx task_updated task_notification"
	if got := kidKinds(lines, agentLine); got != want {
		t.Fatalf("agent lines %q, want %q", got, want)
	}
	var progress []string
	for _, m := range lines {
		if m["subtype"] == "task_progress" {
			u, _ := m["usage"].(map[string]any)
			progress = append(progress, fmt.Sprint(m["description"], "|", m["last_tool_name"], "|", u["tool_uses"]))
		}
		// A subagent's result that worked has no tool_use_result.
		if _, has := m["tool_use_result"]; lineKind(m) == "c:tr" && has {
			t.Errorf("a subagent's result with tool_use_result: %v", m["tool_use_result"])
		}
	}
	if want := "Reading notes.txt|Read|1 Reading more.txt|Read|2"; strings.Join(progress, " ") != want {
		t.Errorf("task_progress %q, want %q", progress, want)
	}
}

// kidFiles writes the files the agent of kidScript reads.
func kidFiles(t *testing.T, ws string) {
	t.Helper()
	for _, f := range []string{"notes.txt", "more.txt"} {
		if err := os.WriteFile(filepath.Join(ws, f), []byte("alpha\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// What a task_progress says a call does (same runs, oddrefuse for
// WebFetch and oddprog for the rest).
func TestCallActivity(t *testing.T) {
	for _, c := range []struct{ tool, args, want string }{
		{"Bash", `{"command":"ls  sub","description":"List the sub folder"}`, "Running List the sub folder"},
		{"Bash", `{"command":"echo hi"}`, "Running echo hi"},
		{"Bash", `{"command":"echo hi","description":""}`, "Running echo hi"},
		// Nothing is trimmed, and only the command is cut.
		{"Bash", `{"command":"  echo  two   spaces  "}`, "Running   echo  two   spaces  "},
		{"Bash", `{"command":"echo one\necho two"}`, "Running echo one\necho two"},
		{"Bash", `{"command":"` + strings.Repeat("x", 50) + `"}`, "Running " + strings.Repeat("x", 50)},
		{"Bash", `{"command":"` + strings.Repeat("y", 51) + `"}`, "Running " + strings.Repeat("y", 49) + "…"},
		{"Bash", `{"command":"echo ` + strings.Repeat("é", 60) + `"}`, "Running echo " + strings.Repeat("é", 44) + "…"},
		{"Bash", `{"command":"echo d","description":"` + strings.Repeat("word ", 30) + `"}`, "Running " + strings.Repeat("word ", 30)},
		{"Bash", `{}`, ""},
		{"Read", `{"file_path":"/w/notes.txt"}`, "Reading notes.txt"},
		{"Read", `{"file_path":"/w/sub/inner.txt"}`, "Reading sub/inner.txt"},
		{"Read", `{"file_path":"/elsewhere/x.txt"}`, "Reading /elsewhere/x.txt"},
		{"Read", `{"file_path":"/w/sub/../sub/a.txt"}`, "Reading sub/a.txt"},
		{"Read", `{"file_path":"/w/../outside.txt"}`, "Reading /w/../outside.txt"},
		{"Read", `{"file_path":"/w/` + strings.Repeat("long", 30) + `.txt"}`, "Reading " + strings.Repeat("long", 30) + ".txt"},
		{"Write", `{"file_path":"/w/sub/deep/new.txt","content":"x"}`, "Writing sub/deep/new.txt"},
		{"Edit", `{"file_path":"/w/notes.txt","old_string":"a","new_string":"b"}`, "Editing notes.txt"},
		{"NotebookEdit", `{"notebook_path":"/w/sub/nb2.ipynb","new_source":"x"}`, "Editing notebook sub/nb2.ipynb"},
		{"NotebookEdit", `{"notebook_path":"/w/../out.ipynb"}`, "Editing notebook /w/../out.ipynb"},
		{"Glob", `{"pattern":"*.txt"}`, "Finding *.txt"},
		{"Glob", `{"pattern":"` + strings.Repeat("g", 80) + `"}`, "Finding " + strings.Repeat("g", 49) + "…"},
		{"Grep", `{"pattern":"alpha"}`, "Searching for alpha"},
		{"Grep", `{"pattern":"` + strings.Repeat("p", 120) + `"}`, "Searching for " + strings.Repeat("p", 49) + "…"},
		{"WebSearch", `{"query":"parity words"}`, "Searching for parity words"},
		{"WebSearch", `{"query":"` + strings.Repeat("q", 80) + `"}`, "Searching for " + strings.Repeat("q", 49) + "…"},
		{"WebFetch", `{"url":"https://example.com/","prompt":"title"}`, "Fetching https://example.com/"},
		{"WebFetch", `{"url":"https://example.com/` + strings.Repeat("a", 120) + `"}`, "Fetching https://example.com/" + strings.Repeat("a", 29) + "…"},
		{"Monitor", `{"command":"echo m","description":"Watch m"}`, "Monitoring: Watch m"},
		{"Monitor", `{"command":"echo m"}`, ""},
		{"Agent", `{"description":"Nested","prompt":"x"}`, "Nested"},
		// The agent's description stands in for these.
		{"TodoWrite", `{"todos":[]}`, ""},
		{"Skill", `{"skill":"hello"}`, ""},
		{"mcp__p__ping", `{}`, ""},
		{"ToolSearch", `{"query":"select:WebFetch"}`, ""},
		{"TaskCreate", `{"subject":"S","description":"D"}`, ""},
		{"SendMessage", `{"to":"x","message":"hi"}`, ""},
		{"Frobnicate", `{"x":1}`, ""},
		{"Read", `{}`, ""},
		{"Grep", `{}`, ""},
	} {
		if got := callActivity(c.tool, json.RawMessage(c.args), "/w"); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}

// kidDelay is how late, in ms, each answer of kidSDK's agent comes.
const kidDelay = 800

// kidSDK starts a run with an input stream against a daemon whose model
// follows kidScript with slow answers for the agent.
func kidSDK(t *testing.T) (h *sdkHost, done chan int, closeIn func()) {
	t.Helper()
	d, link, caps, sid, ws := printDaemon(t)
	kidFiles(t, ws)
	d.Fake().SetScript(kidScript(ws, true, kidDelay))
	pr, pw := io.Pipe()
	h = &sdkHost{t: t, in: pw, fake: d.Fake()}
	r := headlessRun{link: link, caps: caps, sid: sid, out: &lockedWriter{w: h}, errw: io.Discard, format: formatStreamJSON,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid), verbose: true}
	r.sdk = newSDKCtl(r, false, false, nil)
	done = make(chan int, 1)
	go func() { done <- r.runStream(context.Background(), pr, "", false, make(chan os.Signal)) }()
	return h, done, func() { _ = pw.Close() }
}

// An input stream stays open after a turn's result (Claude Code 2.1.358,
// live, parity runs oddagent/sdk, sdk-second and sdk-close): the result is
// not held for the background agent; the agent's lines, its
// task_notification and the turn that answers it (an init and a result
// of its own, no command_lifecycle) follow. A message of the host is
// taken meanwhile, and the run does not end with its input while the
// agent works. The child's responses are slow, so that the first result
// is out before the agent's first call on any machine: the order of the
// two streams' lines is otherwise the machine's timing.
func TestSDKFollowsBackgroundAgent(t *testing.T) {
	// The agent works for longer (three answers, each 800 ms late) than
	// the run waits once nothing is left to wait for (bgWaitGrace): a
	// run that did not know of the agent an earlier run saw start would
	// give up on it (found on two cores, where the agent of the parity
	// scenario outlasted that wait).
	if kidDelay*3 <= int(bgWaitGrace/time.Millisecond) {
		t.Fatalf("the agent's %d ms do not outlast the wait of %v", kidDelay*3, bgWaitGrace)
	}
	result := func(text string) func(map[string]any) bool {
		return func(m map[string]any) bool { return m["type"] == "result" && m["result"] == text }
	}
	sub := func(st string) func(map[string]any) bool {
		return func(m map[string]any) bool { return m["type"] == "system" && m["subtype"] == st }
	}
	check := func(t *testing.T, h *sdkHost) {
		t.Helper()
		h.mu.Lock()
		lines := append([]map[string]any(nil), h.lines...)
		h.mu.Unlock()
		got := kidKinds(lines, func(k string) bool {
			return agentLine(k) || k == "result" || k == "command_lifecycle" || k == "init"
		})
		// The second message's lines, when there are any, are among the
		// agent's: taken out, the rest is in this order.
		const want = "command_lifecycle command_lifecycle init task_started result command_lifecycle " +
			"c:tu task_progress c:tr c:tu task_progress c:tr c:tx task_updated task_notification init result"
		if got != want {
			t.Fatalf("lines %q, want %q", got, want)
		}
		for _, m := range lines {
			if result("lead saw it")(m) {
				if _, has := m["user_message_uuid"]; has {
					t.Errorf("the notification's result names a message of the host: %v", m)
				}
			}
		}
	}
	t.Run("input open", func(t *testing.T) {
		h, done, closeIn := kidSDK(t)
		h.send(foldUser("delegate", "u1", nil))
		h.wait(result("parent done"))
		h.wait(sub("task_notification"))
		h.wait(result("lead saw it"))
		closeIn()
		if code := <-done; code != exitOK {
			t.Fatalf("exit %d", code)
		}
		check(t, h)
	})
	t.Run("input closed while the agent works", func(t *testing.T) {
		h, done, closeIn := kidSDK(t)
		h.send(foldUser("delegate", "u1", nil))
		h.wait(result("parent done"))
		closeIn()
		if code := <-done; code != exitOK {
			t.Fatalf("exit %d", code)
		}
		check(t, h)
	})
	// oddrefuse/sub-sdkset: a result lists the calls refused since its
	// turn began. What the agent was refused between the two turns has
	// its permission_denied line and is in neither result.
	t.Run("a refusal between two turns", func(t *testing.T) {
		user := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(user, []byte(`{"permissions":{"denyInsteadOfPrompting":true}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv(settings.EnvUserFile, user)
		h, done, closeIn := kidSDK(t)
		h.fake.SetScript(&fake.Script{Rules: append([]fake.Rule{{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "kid_1", Name: "Bash", Args: json.RawMessage(`{"command":"make deploy"}`)}}, FirstTokenDelayMS: kidDelay},
			{Text: []string{"child could not"}, FirstTokenDelayMS: kidDelay},
		}}}, kidScript("", true, 0).Rules...)})
		h.send(foldUser("delegate", "u1", nil))
		first := h.wait(result("parent done"))
		h.wait(func(m map[string]any) bool { return m["subtype"] == "permission_denied" && m["tool_use_id"] == "kid_1" })
		second := h.wait(result("lead saw it"))
		closeIn()
		if code := <-done; code != exitOK {
			t.Fatalf("exit %d", code)
		}
		for _, m := range []map[string]any{first, second} {
			if d, _ := m["permission_denials"].([]any); len(d) != 0 {
				t.Errorf("result %q lists %v", m["result"], d)
			}
		}
	})
	// oddagent/sdk-shell-close: the same for a command in the background
	// that outlasts the wait.
	t.Run("a background command, input closed", func(t *testing.T) {
		user := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(user, []byte(`{"permissions":{"allow":["Bash"]}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv(settings.EnvUserFile, user)
		h, done, closeIn := kidSDK(t)
		h.fake.SetScript(&fake.Script{Rules: append([]fake.Rule{{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "call_9", Name: "Bash", Args: json.RawMessage(`{"command":"sleep 3; echo late","run_in_background":true}`)}}},
			{Text: []string{"parent done"}},
		}}}, kidScript("", true, 0).Rules...)})
		h.send(foldUser("delegate", "u1", nil))
		h.wait(result("parent done"))
		closeIn()
		if code := <-done; code != exitOK {
			t.Fatalf("exit %d", code)
		}
		h.mu.Lock()
		lines := append([]map[string]any(nil), h.lines...)
		h.mu.Unlock()
		got := kidKinds(lines, func(k string) bool { return strings.HasPrefix(k, "task_") || k == "result" || k == "init" })
		if want := "init task_started result task_updated task_notification init result"; got != want {
			t.Fatalf("lines %q, want %q", got, want)
		}
	})
	t.Run("a second message while the agent works", func(t *testing.T) {
		h, done, closeIn := kidSDK(t)
		h.send(foldUser("delegate", "u1", nil))
		h.wait(result("parent done"))
		h.wait(lifecycleOf("u1", "completed"))
		h.send(foldUser("second", "u2", nil))
		h.wait(lifecycleOf("u2", "completed"))
		h.wait(result("lead saw it"))
		closeIn()
		if code := <-done; code != exitOK {
			t.Fatalf("exit %d", code)
		}
		h.mu.Lock()
		lines := append([]map[string]any(nil), h.lines...)
		h.mu.Unlock()
		// Every line of the agent is there once, in its order, with the
		// second message's turn somewhere among them.
		if got, want := kidKinds(lines, agentLine), "task_started c:tu task_progress c:tr c:tu task_progress c:tr c:tx task_updated task_notification"; got != want {
			t.Fatalf("agent lines %q, want %q", got, want)
		}
		if got, want := kidKinds(lines, func(k string) bool { return k == "result" }), "result result result"; got != want {
			t.Fatalf("results %q, want %q", got, want)
		}
	})
}

// A foreground agent (Claude Code 2.1.358, live, parity run oddagent/fg):
// each task_progress comes before its call's line; the notification
// names the agent's file and does not call its summary a report; the
// Agent result's meta gives the parts of its text and toolsUsed is the
// note's list; the agent's requests do not ask for thinking updates.
func TestStreamJSONForegroundAgent(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	kidFiles(t, ws)
	d.Fake().SetScript(kidScript(ws, false, 0))
	ctx := context.Background()
	// What sxh -p --output-format stream-json sets (launchflags.go): only
	// a headless session runs an agent in the foreground.
	if _, err := link.Attach(ctx, sid, daemonlink.RoleController); err != nil {
		t.Fatal(err)
	}
	if err := link.Call(ctx, "session.configure", map[string]any{"session_id": sid, "thinking_display": "updates", "entrypoint": "sdk-cli"}, nil); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, verbose: true,
		cc: newCCOut(sid), waitBackground: true, denyPrompts: true, workspace: ws}
	if code := r.run(ctx, "delegate", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	lines := ndjson(t, out.String())
	const want = "task_started c:prompt task_progress c:tu c:tr task_progress c:tu c:tr task_updated task_notification"
	if got := kidKinds(lines, agentLine); got != want {
		t.Fatalf("agent lines %q, want %q", got, want)
	}
	var result bool
	for _, m := range lines {
		if m["subtype"] == "task_notification" {
			if f, _ := m["output_file"].(string); !strings.HasSuffix(f, ".jsonl") {
				t.Errorf("output_file %q", f)
			}
			if _, has := m["summary_is_report"]; has {
				t.Errorf("summary_is_report on a foreground agent's notification")
			}
		}
		res, _ := m["tool_use_result"].(map[string]any)
		if m["parent_tool_use_id"] != nil || res == nil || res["status"] != "completed" {
			continue
		}
		result = true
		if got := fmt.Sprint(res["toolsUsed"]); got != "[Read]" {
			t.Errorf("toolsUsed %s", got)
		}
		meta, _ := m["tool_result_meta"].([]any)
		var kinds []string
		if len(meta) == 1 {
			parts, _ := meta[0].(map[string]any)["parts"].([]any)
			for _, p := range parts {
				kinds = append(kinds, fmt.Sprint(p.(map[string]any)["kind"]))
			}
		}
		if got := strings.Join(kinds, " "); got != "note wording report other wording" {
			t.Errorf("parts %q", got)
		}
	}
	if !result {
		t.Fatalf("no Agent result:\n%s", out.String())
	}
	kid := d.Fake().RequestsFor("child")
	if len(kid) == 0 {
		t.Fatal("no request of the agent")
	}
	for _, q := range kid {
		if q.ThinkingDisplay != "" {
			t.Errorf("the agent's request asks for thinking display %q", q.ThinkingDisplay)
		}
	}
	if lead := d.Fake().RequestsFor("parent"); len(lead) == 0 || lead[0].ThinkingDisplay != "updates" {
		t.Errorf("the lead's request does not ask for updates")
	}
}

// The parts of an agent's result (same run: 84, 475, 15, 1 and 192 of
// 767 characters).
func TestCCAgentParts(t *testing.T) {
	text := handback.Result{Tools: []string{"Bash", "Edit", "Read", "Write"}, Report: "Child report.", Framed: true,
		Trailer: handback.Trailer("a11efd5155c4d22e5", "", "", handback.Usage{Tokens: 110, ToolUses: 9, DurationMs: 573}, true)}.Text()
	b, _ := json.Marshal(ccAgentParts(text))
	const want = `[{"kind":"note","length":84},{"kind":"wording","length":475},{"kind":"report","length":15},{"kind":"other","length":1},{"kind":"wording","length":192}]`
	if string(b) != want || len(text) != 767 {
		t.Errorf("parts %s of %d characters, want %s of 767", b, len(text), want)
	}
	if p := ccAgentParts("Async agent launched successfully."); p != nil {
		t.Errorf("parts of a launch: %v", p)
	}
}

// The usage of a finished agent's result has Claude Code 2.1.358's keys
// (live, oddagent/fg), and toolsUsed is the list of the note.
func TestCCAgentResultUsageAndTools(t *testing.T) {
	res := map[string]any{"status": "completed"}
	ccAgentResult(res, &state.Subagent{Usage: &state.TokenUsage{InputTokens: 100, OutputTokens: 10}})
	b, _ := json.Marshal(res["usage"])
	const want = `{"cache_creation":{"ephemeral_1h_input_tokens":0,"ephemeral_5m_input_tokens":0},"cache_creation_input_tokens":0,"cache_read_input_tokens":0,` +
		`"fallback_credit":null,"inference_geo":"","input_tokens":100,"iterations":[],"output_tokens":10,"output_tokens_details":{"thinking_tokens":0},` +
		`"server_tool_use":{"web_fetch_requests":0,"web_search_requests":0},"service_tier":"standard","speed":"standard"}`
	if string(b) != want {
		t.Errorf("usage %s", b)
	}
	framed := map[string]any{"status": "completed", "harnessSectionHash": "x", "toolsUsedLine": handback.ToolsNote([]string{"Bash", "Read"})}
	ccAgentTotals(framed, json.RawMessage(`{"tools_used":["Bash","Glob","Read","TodoWrite"]}`))
	if got := fmt.Sprint(framed["toolsUsed"]); got != "[Bash Read]" {
		t.Errorf("toolsUsed %s", got)
	}
	none := map[string]any{"status": "completed", "harnessSectionHash": "x"}
	ccAgentTotals(none, json.RawMessage(`{"tools_used":["Glob"]}`))
	if _, has := none["toolsUsed"]; has {
		t.Errorf("toolsUsed without a note: %v", none["toolsUsed"])
	}
}

// slowKids delivers the events of every session but own late, or never.
type slowKids struct {
	daemonlink.Link
	own   string
	delay time.Duration // <0: never
}

func (l slowKids) Stream(ctx context.Context, sid string, after int64, out daemonlink.Sender) error {
	if sid == l.own {
		return l.Link.Stream(ctx, sid, after, out)
	}
	return l.Link.Stream(ctx, sid, after, daemonlink.SenderFunc(func(m tea.Msg) {
		if l.delay < 0 {
			return
		}
		time.Sleep(l.delay)
		out.Send(m)
	}))
}

// The end of a foreground agent stops its monitor. The monitor's closing
// lines come before the agent's, also when the agent's end is read first
// (ci, parity run oddprog on a slow machine: they were lost), and its
// opening lines are never missing.
func TestStreamJSONMonitorOfAFinishedAgent(t *testing.T) {
	defer func(d time.Duration) { kidLateWait = d }(kidLateWait)
	for _, c := range []struct {
		name        string
		delay, wait time.Duration
	}{{"in time", 0, 10 * time.Second}, {"late", 150 * time.Millisecond, 10 * time.Second}, {"never", -1, 100 * time.Millisecond}} {
		t.Run(c.name, func(t *testing.T) {
			kidLateWait = c.wait
			d, link, caps, sid, ws := printDaemon(t)
			sc := kidScript(ws, false, 0)
			sc.Rules[1].Steps = []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{{ID: "kid_1", Name: "Monitor", Args: json.RawMessage(`{"command":"sleep 60","description":"Watch it","timeout_ms":50000}`)}}},
				{Text: []string{"child report"}},
			}
			d.Fake().SetScript(sc)
			ctx := context.Background()
			if err := os.WriteFile(filepath.Join(ws, ".sxh", "settings.json"), []byte(`{"permissions":{"allow":["Monitor","Bash(sleep:*)"]}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := link.Attach(ctx, sid, daemonlink.RoleController); err != nil {
				t.Fatal(err)
			}
			if err := link.Call(ctx, "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			r := headlessRun{link: slowKids{link, sid, c.delay}, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, verbose: true,
				cc: newCCOut(sid), waitBackground: true, denyPrompts: true, workspace: ws}
			if code := r.run(ctx, "delegate", make(chan os.Signal)); code != exitOK {
				t.Fatalf("exit %d", code)
			}
			var got []string
			live := -1
			for _, m := range ndjson(t, out.String()) {
				if m["subtype"] == "background_tasks_changed" {
					live = len(m["tasks"].([]any))
				}
				id, _ := m["task_id"].(string)
				if sub, _ := m["subtype"].(string); id != "" && sub != "task_progress" {
					who := "agent"
					if strings.HasPrefix(id, "mon_") {
						who = "monitor"
					}
					got = append(got, who+" "+sub)
				}
			}
			const want = "agent task_started, monitor task_started, monitor task_updated, monitor task_notification, agent task_updated, agent task_notification"
			if g := strings.Join(got, ", "); g != want {
				t.Errorf("tasks:\n got %s\nwant %s\n%s", g, want, out.String())
			}
			if live != 0 {
				t.Errorf("%d tasks still listed as live", live)
			}
		})
	}
}
