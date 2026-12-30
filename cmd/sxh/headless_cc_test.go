package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

// printDaemon starts a daemon and a session in a workspace with a custom
// command, a skill and a forked skill.
func printDaemon(t *testing.T) (*daemontest.Daemon, daemonlink.Link, daemonlink.Capabilities, string, string) {
	t.Helper()
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "print-" + t.Name(), Heartbeat: 200 * time.Millisecond, ModelRequesting: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	write := func(rel, text string) {
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".sxh/commands/mycmd.md", "CUSTOMCMD $ARGUMENTS\n")
	write(".sxh/skills/forky/SKILL.md", "---\ndescription: Forked skill\ncontext: fork\n---\nFORKEDSKILL $ARGUMENTS\n")
	// Project commands and skills load only from a trusted folder.
	if err := link.Call(ctx, "workspace.trust.set", map[string]any{"path": ws, "trusted": true}, nil); err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "print", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return d, link, caps, info.ID, ws
}

func ndjson(t *testing.T, out string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		lines = append(lines, m)
	}
	return lines
}

func kinds(lines []map[string]any) string {
	var out []string
	for _, m := range lines {
		k, _ := m["type"].(string)
		if st, _ := m["subtype"].(string); st != "" {
			k += "/" + st
		}
		out = append(out, k)
	}
	return strings.Join(out, " ")
}

// Claude Code 2.1.358 (live, 2026-12-30): an EnterWorktree call that
// would have asked is refused in the question's words; its
// permission_denied line has the type "safetyCheck" and why it asks.
func TestPrintEnterWorktreeRefusal(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	ws, err := filepath.EvalSymlinks(ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", ws}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", a, err, out)
		}
	}
	// As `sxh -p` configures its session.
	if err := link.Call(context.Background(), "session.attach", map[string]any{"session_id": sid, "client_id": link.ClientID(), "role": string(daemonlink.RoleController)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := link.Call(context.Background(), "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli",
		"settings": json.RawMessage(`{"permissions":{"denyInsteadOfPrompting":true}}`)}, nil); err != nil {
		t.Fatal(err)
	}
	none := filepath.Join(ws, ".sxh-worktrees", "none")
	args, _ := json.Marshal(map[string]any{"path": none})
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "main", Match: "^enter$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{{ID: "call_1", Name: "EnterWorktree", Args: args}}},
		{Text: []string{"could not"}},
	}}}})
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid)}
	if code := r.run(context.Background(), "enter", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	lines := ndjson(t, out.String())
	if got := kinds(lines); got != "system/init assistant system/permission_denied user assistant result/success" {
		t.Fatalf("lines: %s\n%s", got, out.String())
	}
	den := lines[2]
	want := `Enter the worktree at "` + none + `"? This moves the session's working directory and write access there, and loads project configuration (CLAUDE.md, settings) from that location.`
	if den["message"] != want || den["decision_reason_type"] != "safetyCheck" ||
		den["decision_reason"] != `permission-root relocation to "`+none+"\" \u2014 a model-supplied worktree outside .sxh-worktrees/" {
		t.Errorf("permission_denied: %v", den)
	}
	if got := lines[3]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)["content"]; got != want {
		t.Errorf("result: %v", got)
	}
}

// HEAD-04, HEAD-05: stream-json against sxh-daemon is Claude Code's
// message sequence (captured from 2.1.339): init with the session's
// lists, the assistant tool_use, permission_denied for the call nobody
// may approve in print mode, its error tool_result as a user message,
// the answer, and the result with permission_denials.
func TestPrintStreamJSONDeniedCall(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	args, _ := json.Marshal(map[string]any{"command": "touch zz", "description": "make a file"})
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "main", Match: "^make it$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{{ID: "call_1", Name: "Bash", Args: args}}},
		{Text: []string{"could not"}},
	}}}})
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid)}
	if code := r.run(context.Background(), "make it", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	lines := ndjson(t, out.String())
	if got := kinds(lines); got != "system/init assistant system/permission_denied user assistant result/success" {
		t.Fatalf("lines: %s\n%s", got, out.String())
	}
	init := lines[0]
	for _, k := range []string{"cwd", "session_id", "tools", "mcp_servers", "model", "permissionMode", "slash_commands", "apiKeySource",
		"claude_code_version", "output_style", "agents", "skills", "plugins", "uuid", "original_cwd", "additional_directories",
		"sandbox_enabled", "terminal_slash_commands", "analytics_disabled", "product_feedback_disabled", "served_by_anthropic",
		"view_mode", "written_at"} {
		if _, ok := init[k]; !ok {
			t.Errorf("init has no %s: %v", k, init)
		}
	}
	if s := strings.Join(anyStrings(init["tools"]), ","); !strings.Contains(s, "Bash") || !strings.Contains(s, "Read") {
		t.Errorf("init tools = %s", s)
	}
	if s := strings.Join(anyStrings(init["slash_commands"]), ","); !strings.Contains(s, "mycmd") || !strings.Contains(s, "forky") || !strings.Contains(s, "model") {
		t.Errorf("init slash_commands = %s", s)
	}
	if s := strings.Join(anyStrings(init["skills"]), ","); !strings.Contains(s, "forky") || strings.Contains(s, "mycmd") {
		t.Errorf("init skills = %s", s)
	}
	use := lines[1]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
	if use["type"] != "tool_use" || use["id"] != "call_1" || use["name"] != "Bash" || lines[1]["parent_tool_use_id"] != nil {
		t.Errorf("tool_use line: %v", lines[1])
	}
	den := lines[2]
	if den["tool_name"] != "Bash" || den["tool_use_id"] != "call_1" || den["message"] == "" {
		t.Errorf("permission_denied: %v", den)
	}
	res := lines[3]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
	if res["type"] != "tool_result" || res["tool_use_id"] != "call_1" || res["is_error"] != true || res["content"] != den["message"] {
		t.Errorf("tool_result line: %v", lines[3])
	}
	last := lines[5]
	dl, _ := last["permission_denials"].([]any)
	if len(dl) != 1 {
		t.Fatalf("permission_denials: %v", last)
	}
	d0 := dl[0].(map[string]any)
	if d0["tool_name"] != "Bash" || d0["tool_use_id"] != "call_1" || d0["tool_input"].(map[string]any)["command"] != "touch zz" {
		t.Errorf("denial: %v", d0)
	}
	if last["result"] != "could not" || last["is_error"] != false || last["terminal_reason"] != "completed" || last["modelUsage"] == nil {
		t.Errorf("result: %v", last)
	}
	if _, err := os.Stat(filepath.Join(ws, "zz")); err == nil {
		t.Error("the denied command ran")
	}
}

func anyStrings(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, _ := e.(string)
		out = append(out, s)
	}
	return out
}

// Slash commands in print mode (Claude Code 2.1.339 captures): a local
// command answers without a turn, a dialog command is not available, a
// custom command runs as a turn, an unknown name goes to the model.
func TestPrintSlashCommands(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "custom", Match: "CUSTOMCMD zed", Steps: []fake.ScriptStep{{Text: []string{"custom ran"}}}},
		// The records of the local commands run before it are in the
		// same user message (Claude Code 2.1.351), so not anchored to
		// the text's start.
		{Name: "unknown", Match: "(?m)^/(nosuchcmd arg|skill-doctor)$", Steps: []fake.ScriptStep{{Text: []string{"no such command"}}}},
	}})
	run := func(format, prompt string) string {
		t.Helper()
		var out bytes.Buffer
		r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: format, denyPrompts: true, workspace: ws}
		if code := r.run(context.Background(), prompt, make(chan os.Signal)); code != exitOK {
			t.Fatalf("%s: exit %d: %s", prompt, code, out.String())
		}
		return out.String()
	}
	for prompt, want := range map[string]string{
		"/color red":       "Session color set to: red\n",
		"/color bogus":     "\"bogus\" isn't an available color. Options: red, blue, green, yellow, purple, orange, pink, cyan, default\n",
		"/rename foo bar":  "Session renamed to: foo bar\n",
		"/help":            "/help isn't available in this environment.\n",
		"/theme":           "/theme isn't available in this environment.\n",
		"/effort":          "Usage: /effort <low|medium|high|xhigh|max|auto|ultracode [on|off]>\n",
		"/mcp bogus":       "\"bogus\" isn't a recognized /mcp action. Try reconnect, enable, or disable.\n",
		"/mcp reconnect x": "There's no MCP server named \"x\". Run `/mcp` in the terminal to see configured servers.\n",
		"/clear":           "\n",
		"/mycmd zed":       "custom ran\n",
		"/nosuchcmd arg":   "no such command\n",
		// As Claude Code 2.1.354 (live, xslash).
		"/skill-doctor":     "no such command\n",
		"/schedule":         "/schedule isn't available in this environment.\n",
		"/plan do it":       "/plan isn't available in this environment.\n",
		"/keybindings-help": "This skill can only be invoked by the model, not directly by users. Ask the model to use the \"keybindings-help\" skill for you.\n",
	} {
		if got := run(formatText, prompt); got != want {
			t.Errorf("%s:\n got %q\nwant %q", prompt, got, want)
		}
	}
	if got := run(formatText, "/model"); !strings.HasPrefix(got, "Current model: `") || !strings.Contains(got, "\nUsage: /model <name>. Available: ") {
		t.Errorf("/model: %q", got)
	}
	if got := run(formatText, "/mcp"); !strings.HasPrefix(got, "No MCP servers are configured.") {
		t.Errorf("/mcp: %q", got)
	}
	if got := run(formatText, "/output-style"); !strings.HasPrefix(got, "Output style: default\n\nAvailable styles:\n- default (current)\n") || !strings.HasSuffix(got, "\n\nUsage: /output-style <style>\n") {
		t.Errorf("/output-style: %q", got)
	}
	if got := run(formatText, "/config"); !strings.HasPrefix(got, "Usage: /config key=value [key=value ...]\n  ") || !strings.Contains(got, "\n  verbose=true|false") {
		t.Errorf("/config: %q", got)
	}
	// json: no model call, num_turns 0 and the command's name.
	var res map[string]any
	if err := json.Unmarshal([]byte(run(formatJSON, "/color blue")), &res); err != nil {
		t.Fatal(err)
	}
	if res["result"] != "Session color set to: blue" || res["num_turns"] != 0.0 || res["local_command"] != "color" || res["is_error"] != false || res["subtype"] != "success" {
		t.Errorf("json result: %v", res)
	}
	// stream-json: init, the synthetic assistant message, the result.
	lines := ndjson(t, run(formatStreamJSON, "/color green"))
	if got := kinds(lines); got != "system/init assistant result/success" {
		t.Fatalf("stream lines: %s", got)
	}
	msg := lines[1]["message"].(map[string]any)
	if msg["model"] != "<synthetic>" || lines[1]["local_command_source"] != "<local-command-stdout>Session color set to: green</local-command-stdout>" {
		t.Errorf("synthetic message: %v", lines[1])
	}
	// A path is not a command.
	if _, _, ok := slashLine("/tmp/file.txt explain"); ok {
		t.Error("a path was taken for a command")
	}
	if name, args, ok := slashLine("/code-review  high --fix"); !ok || name != "code-review" || args != "high --fix" {
		t.Errorf("slashLine: %q %q %v", name, args, ok)
	}
}

// A forked skill in print mode runs in its subagent and its result is
// the answer; stream-json carries the subagent's messages with Claude
// Code's parent id "forked-command-<skill>" and local_command "custom".
func TestPrintForkedSkill(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "fork", Match: "FORKEDSKILL bob", Steps: []fake.ScriptStep{{Text: []string{"fork result"}}}},
	}})
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, denyPrompts: true, workspace: ws}
	if code := r.run(context.Background(), "/forky bob", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	lines := ndjson(t, out.String())
	last := lines[len(lines)-1]
	if last["result"] != "fork result" || last["local_command"] != "custom" || last["num_turns"] != 0.0 {
		t.Fatalf("result: %v\n%s", last, out.String())
	}
	forked := 0
	for _, l := range lines {
		if l["parent_tool_use_id"] == "forked-command-forky" {
			forked++
		}
	}
	if forked < 2 {
		t.Errorf("want the subagent's prompt and answer with parent forked-command-forky:\n%s", out.String())
	}
}

// Print-mode details: the stdin cap and the --json-schema errors are
// Claude Code's.
func TestPrintStdinCapAndSchemaErrors(t *testing.T) {
	var errw bytes.Buffer
	if _, ok := readStdinPrompt(bytes.NewReader(make([]byte, maxStdin+1)), &errw); ok ||
		errw.String() != "Error: piped stdin input exceeds 10MB. Pass large content as a file path in your prompt instead.\n" {
		t.Fatalf("over the cap: %q", errw.String())
	}
	if text, ok := readStdinPrompt(strings.NewReader("hello"), &errw); !ok || text != "hello" {
		t.Fatalf("stdin: %q %v", text, ok)
	}
	err := checkJSONSchemaFlag(`{"type":"nope"}`)
	if err == nil || err.Error() != "Error: --json-schema is not a valid JSON Schema: data/type must be equal to one of the allowed values, data/type must be array, data/type must match a schema in anyOf" {
		t.Fatalf("bad schema: %v", err)
	}
	if err := checkJSONSchemaFlag(`xx`); err == nil || !strings.HasPrefix(err.Error(), "Error: --json-schema is not valid JSON: ") {
		t.Fatalf("not JSON: %v", err)
	}
	if err := checkJSONSchemaFlag(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`); err != nil {
		t.Fatalf("good schema: %v", err)
	}
	if err := checkJSONSchemaFlag(`{"type":"object","properties":{"n":{"type":"int"}}}`); err == nil || !strings.Contains(err.Error(), "data/properties/n/type must be equal to one of the allowed values") {
		t.Fatalf("nested: %v", err)
	}
}

// HEAD-24: piped stdin that stays open and silent is waited for 3 s
// (shortened here), then Claude Code's warning is printed and the run
// goes on with the prompt argument alone; stdin whose first bytes came
// in time is read to its end, however long that takes, and joined to
// the argument with one newline, as it came.
func TestPrintStdinOpenPipe(t *testing.T) {
	old := stdinWait
	stdinWait = 200 * time.Millisecond
	t.Cleanup(func() { stdinWait = old })

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close() // never closed before the read: the pipe stays open
	var errw bytes.Buffer
	o := &options{args: []string{"hello there"}}
	start := time.Now()
	prompt, code, done := printInput(o, r, &errw)
	if done || code != 0 || prompt != "hello there" {
		t.Fatalf("open pipe: %q %d %v", prompt, code, done)
	}
	if el := time.Since(start); el < stdinWait || el > 5*time.Second {
		t.Fatalf("waited %v", el)
	}
	if errw.String() != stdinSilentWarning+"\n" ||
		stdinSilentWarning != "Warning: no stdin data received in 3s, proceeding without it. If piping from a slow command, redirect stdin explicitly: < /dev/null to skip, or wait longer." {
		t.Fatalf("warning: %q", errw.String())
	}

	// Without an argument, the silent pipe leaves no input: Claude
	// Code's warning, then its error.
	errw.Reset()
	r2, w2, _ := os.Pipe()
	defer r2.Close()
	defer w2.Close()
	if c, done := readPrintInput(&options{}, r2, &errw); !done || c != exitError ||
		errw.String() != stdinSilentWarning+"\nError: Input must be provided either through stdin or as a prompt argument when using --print\n" {
		t.Fatalf("no input: %d %v %q", c, done, errw.String())
	}

	// Data in time, the end long after the wait: all of it is read.
	errw.Reset()
	r3, w3, _ := os.Pipe()
	defer r3.Close()
	w3.WriteString("piped ")
	go func() {
		time.Sleep(3 * stdinWait)
		w3.WriteString("words\n")
		w3.Close()
	}()
	prompt, _, done = printInput(o, r3, &errw)
	if done || prompt != "hello there\npiped words\n" || errw.Len() != 0 {
		t.Fatalf("slow pipe: %q %q", prompt, errw.String())
	}
}

// HEAD-24: a print-mode prompt of nothing but white space is Claude
// Code's error; an empty one its other error.
func TestPrintWhitespaceInput(t *testing.T) {
	var errw bytes.Buffer
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if c, done := readPrintInput(&options{args: []string{"   "}}, null, &errw); !done || c != exitError ||
		errw.String() != "Error: Input contained only whitespace. Provide a prompt with text through stdin or as a prompt argument when using --print\n" {
		t.Fatalf("white space: %q", errw.String())
	}
}

// A prompt given as the last value of a tool list flag (Claude Code
// 2.1.353, live: `claude -p --allowedTools Bash "say hi"`).
func TestPromptReadAsToolListValue(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	for _, c := range []struct {
		args       []string
		want       string
		value, flg string
	}{
		{[]string{"-p", "--allowedTools", "Bash", "say hi"}, "\"say hi\" was read as a value of --allowedTools, not as a prompt · put a prompt before --allowedTools, or after -- on its own\n" +
			"sxh stopped before granting tools · for a tool list, use one value, such as --allowedTools \"Read,Grep\"\n", "say hi", "--allowedTools"},
		{[]string{"-p", "--disallowedTools", "Bash", "say hi"}, "\"say hi\" was read as a value of --disallowedTools, not as a prompt · put a prompt before --disallowedTools, or after -- on its own\n" +
			"Error: Input must be provided either through stdin or as a prompt argument when using --print\n", "say hi", "--disallowedTools"},
		{[]string{"-p", "--allowedTools", "Bash", "Read"}, "Error: Input must be provided either through stdin or as a prompt argument when using --print\n", "", ""},
		{[]string{"-p", "--allowedTools", "say hi"}, "Error: Input must be provided either through stdin or as a prompt argument when using --print\n", "", ""},
	} {
		v, f := toolListPromptOf(c.args)
		if v != c.value || f != c.flg {
			t.Errorf("%q: %q %q", c.args, v, f)
		}
		var errw bytes.Buffer
		if code, done := readPrintInput(&options{toolListPrompt: v, toolListFlag: f}, null, &errw); !done || code != exitError || errw.String() != c.want {
			t.Errorf("%q: %d %v %q", c.args, code, done, errw.String())
		}
	}
}

// HEAD-03: --prompt-suggestions with stream-json and --verbose prints a
// prompt_suggestion message after the result, as Claude Code.
func TestPrintPromptSuggestion(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "turn", Match: "^say hi$", Steps: []fake.ScriptStep{{Text: []string{"hi"}}}},
		{Name: "suggest", Match: ".", Steps: []fake.ScriptStep{{Text: []string{"run the tests"}}}},
	}})
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, verbose: true, suggest: true,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid)}
	if code := r.run(context.Background(), "say hi", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	lines := ndjson(t, out.String())
	last := lines[len(lines)-1]
	if last["type"] != "prompt_suggestion" || last["suggestion"] != "run the tests" || last["session_id"] != sid || last["uuid"] == "" {
		t.Fatalf("last line %v\n%s", last, kinds(lines))
	}
	if prev := lines[len(lines)-2]; prev["type"] != "result" {
		t.Fatalf("the suggestion does not follow the result: %s", kinds(lines))
	}
}

// HEAD-03: CLAUDE_CODE_EXIT_AFTER_STOP_DELAY ends a stream-json input
// run when nothing follows a finished turn for that long.
func TestPrintExitAfterStopDelay(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "turn", Match: ".", Steps: []fake.ScriptStep{{Text: []string{"hi"}}}}}})
	t.Setenv("SXH_EXIT_AFTER_STOP_DELAY", "300")
	pr, pw := io.Pipe() // never closed: only the delay ends the run
	defer pw.Close()
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, verbose: true,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid)}
	done := make(chan int, 1)
	go func() { done <- r.runStream(context.Background(), pr, "say hi", false, make(chan os.Signal)) }()
	select {
	case code := <-done:
		if code != exitOK {
			t.Fatalf("exit %d: %s", code, out.String())
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the run did not end after the delay")
	}
}

// CONF-148: the daemon's note for a --permission-prompt-tool that names
// no MCP tool is Claude Code's error, which ends sxh -p.
func TestPromptToolMissing(t *testing.T) {
	note := "Error: MCP tool foo (passed via --permission-prompt-tool) not found. Available MCP tools: none"
	ev := func(by, n string) state.Event {
		b, _ := json.Marshal(map[string]string{"resolved_by": by, "note": n})
		e := state.Event{}
		e.Type, e.Payload = "permission.denied", b
		return e
	}
	if got := promptToolMissing(true, ev("tool:foo", note)); got != note {
		t.Fatalf("got %q", got)
	}
	if promptToolMissing(false, ev("tool:foo", note)) != "" || promptToolMissing(true, ev("user", note)) != "" ||
		promptToolMissing(true, ev("tool:foo", "nope from tool")) != "" {
		t.Fatal("another denial ends the run")
	}
}

// OWN-122 (a-prompt-tool-missing-request): the daemon ends the turn at
// its first tool call when the permission prompt tool does not exist;
// the run prints Claude Code's text and exits with status 1. Any other
// failed turn is not taken for it.
func TestPromptToolGone(t *testing.T) {
	note := "Error: MCP tool foo (passed via --permission-prompt-tool) not found. Available MCP tools: none"
	gone := &state.Turn{Status: state.TurnFailed, Error: "agent: " + note, Metadata: map[string]string{"error_code": "prompt_tool_missing"}}
	if got := promptToolGone(gone); got != note {
		t.Fatalf("got %q", got)
	}
	if promptToolGone(nil) != "" || promptToolGone(&state.Turn{Status: state.TurnFailed, Error: note, Metadata: map[string]string{"error_code": "internal"}}) != "" ||
		promptToolGone(&state.Turn{Status: state.TurnCompleted, Metadata: gone.Metadata}) != "" {
		t.Fatal("another turn is taken for one the missing prompt tool ended")
	}
}

// HEAD (knowledge 15:108): a turn that starts in a deleted working
// directory gets Claude Code 2.1.346's stream-json warning, once.
func TestStreamJSONWarnsDeletedCwd(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1", WorkspacePath: dir}})
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, format: formatStreamJSON, cc: newCCOut("ses-1")}
	r.warnCwdGone(s)
	r.warnCwdGone(s)
	var msg map[string]any
	if strings.Count(out.String(), "\n") != 1 || json.Unmarshal(out.Bytes(), &msg) != nil {
		t.Fatalf("want one line: %q", out.String())
	}
	want := "The session's working directory " + dir + " no longer exists; shell commands cannot start there and relative file paths that use it will fail until it is restored."
	if msg["type"] != "system" || msg["subtype"] != "informational" || msg["level"] != "warning" || msg["content"] != want {
		t.Errorf("message %v", msg)
	}
	out.Reset()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r.warnCwdGone(s)
	text := headlessRun{sid: "ses-1", out: &out, cc: newCCOut("ses-1")}
	_ = os.Remove(dir)
	text.warnCwdGone(s)
	if out.Len() != 0 {
		t.Errorf("no warning wanted: %q", out.String())
	}
}

// Knowledge 15:7: the web searches sxh-daemon counted (usage totals
// web_search_requests) are modelUsage's webSearchRequests and the
// usage's server_tool_use.web_search_requests, for this run only.
func TestModelUsageWebSearchRequests(t *testing.T) {
	row := func(n int64) client.ModelUsage {
		return client.ModelUsage{Provider: "gateway", Model: "gpt-6-luna",
			UsageTotals: client.UsageTotals{Input: 10 * n, Output: n, Requests: n, WebSearchRequests: n}}
	}
	base := &client.SessionUsage{ByModel: []client.ModelUsage{row(1)}}
	after := &client.SessionUsage{ByModel: []client.ModelUsage{row(4)}}
	mu := modelUsageSince(after, base, map[string]modelFact{})
	if got := mu["gpt-6-luna"].WebSearchRequests; got != 3 {
		t.Errorf("webSearchRequests %d, want 3", got)
	}
	u := usageOf(diffTotals(after.ByModel[0].UsageTotals, base.ByModel[0].UsageTotals))
	if u.ServerToolUse.WebSearchRequests != 3 {
		t.Errorf("server_tool_use %+v", u.ServerToolUse)
	}
}

// Claude Code 2.1.351 (parity harness bash/denied and permtool,
// 2026-12-17): a result counts the run's tool calls by kind, refused or
// not, once a call was refused; none otherwise.
func TestResultToolCalls351(t *testing.T) {
	c := &ccOut{calls: map[string]ccCall{}, denied: map[string]bool{}}
	if c.toolCallCounts() != nil {
		t.Fatal("tool_calls without a refusal")
	}
	// A Bash call counts by its command (OWN-122, live 2.1.358,
	// oddkinds): "e" only reads, refused or not.
	for _, x := range []struct{ id, name, cmd string }{{"a", "Bash", "rm x"}, {"b", "Bash", "echo $HOME"}, {"c", "Read", ""}, {"d", "Bash", "touch f"}, {"e", "Bash", "ls /etc"}} {
		// only_reads is the daemon's word (ARCH-01: the client does not
		// read shell commands).
		c.calls[x.id] = ccCall{name: x.name, input: json.RawMessage(`{"command":` + strconv.Quote(x.cmd) + `}`), onlyReads: x.id == "e"}
		c.mainCalls = append(c.mainCalls, x.id)
	}
	c.denied["a"], c.denied["d"], c.denied["e"] = true, true, true
	c.denials = []ccDenial{{ToolUseID: "a"}, {ToolUseID: "d"}, {ToolUseID: "e"}}
	b, _ := json.Marshal(c.toolCallCounts())
	if want := `{"refused":{"read_only":1,"sent":0,"may_change":2},"not_refused":{"read_only":1,"sent":0,"may_change":1}}`; string(b) != want {
		t.Fatalf("tool_calls = %s, want %s", b, want)
	}
	// An older daemon says nothing of the command: the call may change.
	if readOnlyBash(ccCall{name: "Bash", input: json.RawMessage(`{"command":"ls /etc"}`)}) || readOnlyBash(ccCall{name: "Write", onlyReads: true}) {
		t.Fatal("readOnlyBash without the daemon's word, or for another tool")
	}
	// A call of a tool the session does not have may change (live,
	// oddsettings/deny-read: Read under a deny rule).
	if !noSuchTool("<tool_use_error>Error: No such tool available: Read. Read is disabled for this session.</tool_use_error>") || noSuchTool("1\talpha") {
		t.Fatal("noSuchTool")
	}
	call := c.calls["c"]
	call.missing = true
	c.calls["c"] = call
	b, _ = json.Marshal(c.toolCallCounts())
	if want := `{"refused":{"read_only":1,"sent":0,"may_change":2},"not_refused":{"read_only":0,"sent":0,"may_change":2}}`; string(b) != want {
		t.Fatalf("tool_calls with a missing tool = %s, want %s", b, want)
	}
}

// Claude Code 2.1.351 (parity harness, model/opus-4-6.json,
// 2026-12-17): modelUsage maxOutputTokens is the model's default output
// limit, which session.usage states per row (default_max_tokens); the
// limit model.list knows is only the fallback of an older daemon.
func TestModelUsageDefaultMaxTokens(t *testing.T) {
	row := client.ModelUsage{Provider: "anthropic", Model: "claude-opus-4-6", DefaultMaxTokens: 64000,
		UsageTotals: client.UsageTotals{Input: 100, Output: 10, Requests: 1}}
	facts := map[string]modelFact{"anthropic/claude-opus-4-6": {maxOutput: 128000}}
	mu := modelUsageSince(&client.SessionUsage{ByModel: []client.ModelUsage{row}}, nil, facts)
	if got := mu["claude-opus-4-6"].MaxOutputTokens; got != 64000 {
		t.Errorf("maxOutputTokens %d, want 64000", got)
	}
	row.DefaultMaxTokens = 0
	mu = modelUsageSince(&client.SessionUsage{ByModel: []client.ModelUsage{row}}, nil, facts)
	if got := mu["claude-opus-4-6"].MaxOutputTokens; got != 128000 {
		t.Errorf("older daemon: maxOutputTokens %d, want 128000", got)
	}
}

// Claude Code 2.1.351 (parity harness thinking/*.stream-json,
// 2026-12-17): a response's thinking comes before its text as
// system/thinking_tokens (four characters a token) and an assistant
// message with the signed thinking block, thinking_duration_ms and
// thinking_display; sxh reads the block from the item's thinking_replay.
func TestStreamJSONThinkingMessage(t *testing.T) {
	var out bytes.Buffer
	c := newCCOut("ses-1")
	c.initDone = true
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: c}
	it := &state.Item{ID: "itm-1", Type: state.ItemAssistant, Content: json.RawMessage(`{"text":"Thought about it.","message_id":"msg_1",` +
		`"thinking_replay":{"model":"claude-opus-5-5","blocks":[{"type":"thinking","thinking":"Let me think about the parity check.","signature":"c2ln"}]}}`)}
	r.ccItem(it, nil)
	r.ccItem(it, nil) // message.updated: written once
	lines := ndjson(t, out.String())
	if len(lines) != 3 {
		t.Fatalf("lines = %v", lines)
	}
	if lines[0]["subtype"] != "thinking_tokens" || lines[0]["estimated_tokens"] != float64(9) || lines[0]["estimated_tokens_delta"] != float64(9) {
		t.Errorf("thinking_tokens = %v", lines[0])
	}
	msg, _ := lines[1]["message"].(map[string]any)
	block, _ := msg["content"].([]any)[0].(map[string]any)
	if lines[1]["type"] != "assistant" || msg["id"] != "msg_1" || block["type"] != "thinking" || block["signature"] != "c2ln" ||
		block["thinking"] != "Let me think about the parity check." || lines[1]["thinking_display"] != "updates" || lines[1]["thinking_duration_ms"] == nil {
		t.Errorf("thinking message = %v", lines[1])
	}
	msg, _ = lines[2]["message"].(map[string]any)
	if block, _ := msg["content"].([]any)[0].(map[string]any); block["type"] != "text" {
		t.Errorf("text message = %v", lines[2])
	}
}

// HEAD-05: Claude Code 2.1.351 signed in against Anthropic's API keeps
// original_cwd and additional_directories in its init (captured
// 2026-12-18, docs/cc-parity/captures/cc-2.1.351/races) and lists no
// capabilities sxh would have to answer: sxh claims none.
// Against Anthropic's API with an API key (sxh never signs in to
// claude.ai), Claude Code 2.1.351 leaves out original_cwd and
// additional_directories.
func TestInitServedByAnthropicDropsPlaces(t *testing.T) {
	_, link, caps, sid, ws := printDaemon(t)
	r := headlessRun{link: link, caps: caps, sid: sid, out: &bytes.Buffer{}, errw: &bytes.Buffer{}, format: formatStreamJSON,
		workspace: ws, cc: newCCOut(sid)}
	msg := map[string]any{"served_by_anthropic": true}
	r.initPlaces(context.Background(), msg, ws)
	if _, ok := msg["original_cwd"]; ok {
		t.Errorf("original_cwd = %v, want none", msg["original_cwd"])
	}
	if _, ok := msg["additional_directories"]; ok {
		t.Errorf("additional_directories: %v", msg)
	}
	if msg["served_by_anthropic"] != true || msg["analytics_disabled"] != true {
		t.Errorf("served_by_anthropic/analytics_disabled: %v", msg)
	}
	// written_at: in the stream, not in the array of json --verbose
	// (OWN-122, live 2.1.358, oddcli/verbose-json).
	if _, ok := msg["written_at"]; !ok {
		t.Error("stream-json init without written_at")
	}
	r.format = formatJSON
	arr := map[string]any{}
	r.initPlaces(context.Background(), arr, ws)
	if _, ok := arr["written_at"]; ok {
		t.Error("json --verbose init with written_at")
	}
	r.format = formatStreamJSON
	// The SDK protocol's capabilities sxh honours (headless_sdk.go).
	if c, _ := msg["capabilities"].([]string); strings.Join(c, ",") != strings.Join(sdkCapabilities, ",") || !containsString(c, "interrupt_receipt_v1") {
		t.Errorf("capabilities = %#v, want %v", msg["capabilities"], sdkCapabilities)
	}
}

// An MCP call moved to the background keeps a -p run waiting until it
// ends, so its notification turn runs (Claude Code 2.1.353, capture
// cc-2.1.353/mcp-autobg-print).
func TestBackgroundWaitCountsMCPTasks(t *testing.T) {
	s := state.New()
	now := time.Now()
	var w bgWait
	ev := func(typ, payload string) state.Event {
		var e state.Event
		e.Type, e.Payload = typ, json.RawMessage(payload)
		return e
	}
	w.noteMCP(ev("mcp.task_started", `{"task_id":"m1","server":"slow","tool":"ping"}`))
	if items, _ := w.bgWork(s, now); len(items) != 1 || items[0].id != "m1" || items[0].desc != "slow/ping" {
		t.Fatalf("running MCP task: %+v", items)
	}
	w.noteMCP(ev("mcp.task_ended", `{"task_id":"m1","status":"completed"}`))
	if items, _ := w.bgWork(s, now); len(items) != 0 {
		t.Fatalf("ended MCP task still waited for: %+v", items)
	}
}

// The init line names a --plugin-dir plugin as Claude Code 2.1.358 does
// (live, captures cc-2.1.358/extensions-runtime, case sk2): its folder,
// "<name>@inline" and its version, before the built-in plugins.
func TestInitPluginDirEntry(t *testing.T) {
	d, link, caps, sid, ws := printDaemon(t)
	dir := filepath.Join(d.Dir, "plug")
	if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude-plugin", "plugin.json"), []byte(`{"name":"plug","version":"1.2.3"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := link.Call(ctx, "session.attach", map[string]any{"session_id": sid, "client_id": link.ClientID(), "role": string(daemonlink.RoleController)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := link.Call(ctx, "session.configure", map[string]any{"session_id": sid, "plugin_dirs": dir}, nil); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "main", Match: "^hi$", Steps: []fake.ScriptStep{{Text: []string{"hello"}}}}}})
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: sid, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON,
		denyPrompts: true, workspace: ws, cc: newCCOut(sid)}
	if code := r.run(ctx, "hi", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	plugins, _ := ndjson(t, out.String())[0]["plugins"].([]any)
	if len(plugins) < 2 {
		t.Fatalf("plugins = %v", plugins)
	}
	first, _ := plugins[0].(map[string]any)
	if first["name"] != "plug" || first["path"] != dir || first["source"] != "plug@inline" || first["version"] != "1.2.3" {
		t.Errorf("first plugin = %v", first)
	}
	if last, _ := plugins[len(plugins)-1].(map[string]any); last["path"] != "builtin" {
		t.Errorf("last plugin = %v", last)
	}
}

// TestModStderrLine: a print run puts on stderr the row of a plugin
// whose hooks module did not load (Claude Code 2.1.358, live, capture
// cc-2.1.358/extensions-runtime, case md2).
func TestModStderrLine(t *testing.T) {
	item := func(content string) state.Event {
		return state.Event{Item: &state.Item{Type: "system", Content: json.RawMessage(content)}}
	}
	text := "badmod: hooks module did not load: /p/hooks/register.js does not parse: Unexpected token (3:0)"
	if got := modStderrLine(item(`{"text":"` + text + `","subtype":"mod_notice","plugin":"badmod","stderr":true}`)); got != text {
		t.Fatalf("line %q", got)
	}
	for _, c := range []string{`{"text":"x: y","subtype":"mod_notice"}`, `{"text":"x","subtype":"other","stderr":true}`, `"plain"`} {
		if got := modStderrLine(item(c)); got != "" {
			t.Fatalf("%s: line %q", c, got)
		}
	}
	if got := modStderrLine(state.Event{}); got != "" {
		t.Fatalf("no item: %q", got)
	}
}

// TestPrintDisabledSkill: `sxh -p /name` of a skill that skillOverrides
// turns off is answered by its folder's name, whichever name was typed
// (Claude Code 2.1.358, live, capture cc-2.1.358/extensions-runtime,
// case sk4).
func TestPrintDisabledSkill(t *testing.T) {
	link := &daemonlink.FakeLink{CallFn: func(method string, _, result any) error {
		if method != "commands.list" {
			t.Fatalf("called %s", method)
		}
		return json.Unmarshal([]byte(`{"commands":[{"name":"other"}],"disabled":[{"name":"dp","aliases":["deploy-prod"]}]}`), result)
	}}
	r := headlessRun{link: link, sid: "ses_1"}
	for typed, want := range map[string]string{"dp": "dp", "deploy-prod": "dp", "other": "", "nosuch": ""} {
		if _, _, got := r.customCommand(context.Background(), typed); got != want {
			t.Errorf("%s: disabled %q, want %q", typed, got, want)
		}
	}
}

// TestInitServers: the init's mcp_servers in Claude Code 2.1.358's order
// (by scope, each as written) with "pending" for a server that has not
// answered (live, capture cc-2.1.358/extensions-runtime, cases in1, in3).
func TestInitServers(t *testing.T) {
	got := ccInitServers([]ccListedServer{
		{Name: "al", Status: "connected", Scope: "local", Order: 200002},
		{Name: "ap", Status: "connected", Scope: "project", Order: 100001},
		{Name: "hl", Status: "connecting", Scope: "local", Order: 200001},
		{Name: "zl", Status: "failed", Scope: "local", Order: 200000},
		{Name: "zu", Status: "idle", Scope: "user", Order: 0},
	}, nil)
	b, _ := json.Marshal(got)
	want := `[{"name":"zu","source":"user","status":"pending"},{"name":"ap","source":"project","status":"connected"},` +
		`{"name":"zl","source":"local","status":"failed"},{"name":"hl","source":"local","status":"pending"},{"name":"al","source":"local","status":"connected"}]`
	if string(b) != want {
		t.Fatalf("mcp_servers = %s", b)
	}
}

// TestSlashOrder358: the init's slash_commands and skills in Claude Code
// 2.1.358's order (live, capture cc-2.1.358/extensions-runtime, case
// in1 with a plugin).
func TestSlashOrder358(t *testing.T) {
	sk := func(name, scope string) ccListedCommand {
		return ccListedCommand{Name: name, Kind: "skill", Scope: scope, Source: scope}
	}
	cmds := []ccListedCommand{
		sk("Buser", "user"), sk("UPPER", "project"), {Name: "aaa", Kind: "command", Scope: "user"}, sk("badname", "project"),
		sk("code-review", "bundled"), sk("dataviz", "bundled"),
		{Name: "deep-research", Kind: "command", Scope: "bundled", Source: "workflow"},
		{Name: "emptyfm", Kind: "skill", Scope: "project", Undescribed: true}, sk("loop", "bundled"),
		{Name: "pc", Kind: "command", Scope: "project"},
		{Name: "plug:folder", Kind: "skill", Scope: "user", Source: "plugin:plug", Plugin: "plug"},
		{Name: "plug:pcmd", Kind: "command", Scope: "user", Source: "plugin:plug", Plugin: "plug"},
		{Name: "plug:psk", Kind: "skill", Scope: "user", Source: "plugin:plug", Plugin: "plug"},
		sk("uskill", "user"), sk("zfirst", "project"), sk("zuser", "user"),
		{Name: "hidden", Kind: "skill", Scope: "user", Unlisted: true},
	}
	slash, skills := ccSlashOrder(cmds)
	head := "Buser uskill zuser badname emptyfm UPPER zfirst aaa pc compact plug:pcmd plug:folder plug:psk clear "
	if got := strings.Join(slash, " "); !strings.HasPrefix(got, head) {
		t.Fatalf("slash_commands = %s", got)
	}
	if i, j := indexOf(slash, "reload-skills"), indexOf(slash, "deep-research"); i < 0 || j != i+1 || indexOf(slash, "dataviz") != j+1 {
		t.Fatalf("the bundled skills do not follow the front commands: %v", slash)
	}
	if got := strings.Join(skills, " "); got != "Buser uskill zuser badname UPPER zfirst deep-research plug:folder plug:psk dataviz code-review loop" {
		t.Fatalf("skills = %s", got)
	}
}

func indexOf(list []string, v string) int {
	for i, s := range list {
		if s == v {
			return i
		}
	}
	return -1
}
