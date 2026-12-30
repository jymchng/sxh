package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/envx"
	"io"
	"os"
	"os/signal"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/linear"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/pkg/client"
)

// configDirWarning names a config directory variable that still holds
// "~" (D352-07): Claude Code 2.1.352 says so on standard error in print
// mode and goes on.
func configDirWarning(errw io.Writer) {
	if _, n := sxhhome.TildeNotice(); n != "" {
		fmt.Fprintln(errw, n)
	}
}

// maxStdin is Claude Code's cap on piped stdin in print mode.
const maxStdin = 10 << 20

// stdinWait is how long print mode waits for the first byte of piped
// stdin (Claude Code 2.1.341, live: a pipe left open with nothing in it
// gives its warning after 3 s and the run goes on).
var stdinWait = 3 * time.Second

// stdinSilentWarning is Claude Code's warning when piped stdin stays
// silent for stdinWait.
const stdinSilentWarning = "Warning: no stdin data received in 3s, proceeding without it. If piping from a slow command, redirect stdin explicitly: < /dev/null to skip, or wait longer."

// readStdinPrompt reads the piped prompt as Claude Code 2.1.341 does
// (live): it waits stdinWait for the first byte; with none, it warns and
// goes on without stdin; once data came it reads to the end, however
// long that takes. At most 10 MB (more is Claude Code's error); a read
// error is its warning.
func readStdinPrompt(in io.Reader, errw io.Writer) (string, bool) {
	type chunk struct {
		b   []byte
		err error
	}
	first := make(chan chunk, 1)
	go func() {
		buf := make([]byte, 64<<10)
		n, err := in.Read(buf)
		for n == 0 && err == nil {
			n, err = in.Read(buf)
		}
		first <- chunk{buf[:n], err}
	}()
	var c chunk
	select {
	case c = <-first:
	case <-time.After(stdinWait):
		fmt.Fprintln(errw, stdinSilentWarning)
		return "", true
	}
	b := c.b
	err := c.err
	if err == nil {
		var rest []byte
		rest, err = io.ReadAll(io.LimitReader(in, int64(maxStdin+1-len(b))))
		b = append(b, rest...)
	}
	if err == io.EOF {
		err = nil
	}
	if len(b) > maxStdin {
		fmt.Fprintln(errw, "Error: piped stdin input exceeds 10MB. Pass large content as a file path in your prompt instead.")
		return "", false
	}
	if err != nil {
		fmt.Fprintf(errw, "Warning: stdin is unreadable (getInputPrompt: piped stdin unreadable: %v), proceeding without piped input.\n", err)
		return "", true
	}
	return string(b), true
}

// promptToolMissing is the error of a permission prompt denied because
// the --permission-prompt-tool tool does not exist (the daemon's note is
// Claude Code's message), "" for any other event.
func promptToolMissing(promptTool bool, e state.Event) string {
	if !promptTool || e.Type != "permission.denied" {
		return ""
	}
	var p struct {
		ResolvedBy string `json:"resolved_by"`
		Note       string `json:"note"`
	}
	if e.Decode(&p) != nil || !strings.HasPrefix(p.ResolvedBy, "tool:") ||
		!strings.HasPrefix(p.Note, "Error: MCP tool ") || !strings.Contains(p.Note, "(passed via --permission-prompt-tool) not found.") {
		return ""
	}
	return p.Note
}

// featurePromptToolAtCall: the daemon ends a turn at its first tool
// call when the session's permission prompt tool does not exist, as
// Claude Code 2.1.358 does (a run that calls no tool ends as usual;
// parity runs oddcli2/prompt-tool-bogus*). The turn fails with the error
// code codePromptToolMissing and Claude Code's text.
const (
	featurePromptToolAtCall = "permission_prompt_tool_at_call"
	codePromptToolMissing   = "prompt_tool_missing"
)

// promptToolGone is the text of a turn the daemon ended because the
// permission prompt tool does not exist, "" for any other turn.
func promptToolGone(t *state.Turn) string {
	if t == nil || t.Status != state.TurnFailed || t.Metadata["error_code"] != codePromptToolMissing {
		return ""
	}
	if i := strings.Index(t.Error, "Error: MCP tool "); i >= 0 {
		return t.Error[i:]
	}
	return t.Error
}

// checkPromptTool is the same error found before the prompt is sent
// (a daemon without featurePromptToolAtCall): the error for a
// --permission-prompt-tool that names no MCP tool: not an
// mcp__<server>__<tool> name, or one of a server the session does not
// have. A tool of a server not yet connected is checked when a prompt
// is asked (the daemon's note, promptToolMissing). "" when it may exist.
func checkPromptTool(ctx context.Context, link daemonlink.Link, sid, name string) string {
	if name == "" || name == promptToolStdio {
		return ""
	}
	var l struct {
		Servers []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Tools  []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"servers"`
	}
	if err := link.Call(ctx, "mcp.list", map[string]any{"session_id": sid}, &l); err != nil {
		return ""
	}
	var available []string
	known := false
	rest, ok := strings.CutPrefix(name, "mcp__")
	for _, srv := range l.Servers {
		if ok && strings.HasPrefix(rest, srv.Name+"__") && len(rest) > len(srv.Name)+2 {
			known = true
		}
		if srv.Status == "connected" {
			for _, t := range srv.Tools {
				available = append(available, t.Name)
			}
		}
	}
	if known {
		return ""
	}
	list := "none"
	if len(available) > 0 {
		list = strings.Join(available, ", ")
	}
	return "Error: MCP tool " + name + " (passed via --permission-prompt-tool) not found. Available MCP tools: " + list
}

// printInput is the prompt of a print-mode run: the prompt argument,
// and piped stdin (Claude Code: the argument, a newline, then stdin). done is set when stdin cannot be used.
// sayKeyHelperFailed prints Claude Code's stderr line about an
// apiKeyHelper that failed (2.1.358, live: "apiKeyHelper failed: exited
// 3: <its stderr>"; the run goes on with the environment's key), once a
// run.
func (r headlessRun) sayKeyHelperFailed(e state.Event) {
	var p struct {
		Message string `json:"message"`
	}
	if r.keyHelperTold == nil || *r.keyHelperTold || e.Decode(&p) != nil || p.Message == "" {
		return
	}
	*r.keyHelperTold = true
	fmt.Fprintln(r.errw, "apiKeyHelper failed: "+term.Sanitize(p.Message, term.Inline))
}

func printInput(o *options, in *os.File, errw io.Writer) (prompt string, code int, done bool) {
	prompt = strings.Join(o.args, " ")
	if o.inputFormat != formatStreamJSON && !isatty.IsTerminal(in.Fd()) {
		piped, ok := readStdinPrompt(in, errw)
		if !ok {
			return "", exitError, true
		}
		o.printPiped = o.printPiped || strings.TrimSpace(piped) != ""
		// Claude Code 2.1.341 (live): the argument, a newline, then
		// stdin as it came ("hello there\npiped words\n").
		switch {
		case prompt == "":
			prompt = piped
		case piped != "":
			prompt = prompt + "\n" + piped
		}
	}
	return prompt, 0, false
}

// toolListPromptOf finds a prompt the command line gave as the last of
// several values of a tool list flag (--allowedTools Bash "fix the
// tests"): a value with white space in it. It returns the value and the
// flag as typed.
func toolListPromptOf(args []string) (value, flag string) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--allowedTools", "--allowed-tools", "--tools", "--disallowedTools", "--disallowed-tools":
		case "--":
			return "", ""
		default:
			continue
		}
		j := i + 1
		for j < len(args) && !strings.HasPrefix(args[j], "-") {
			j++
		}
		if vals := args[i+1 : j]; len(vals) >= 2 && strings.ContainsAny(vals[len(vals)-1], " \t\n") {
			value, flag = vals[len(vals)-1], args[i]
		}
		i = j - 1
	}
	return value, flag
}

// modStderrLine is the line of a module's row that a print run puts on
// stderr (the daemon marks it; Claude Code 2.1.358, live, capture
// cc-2.1.358/extensions-runtime, case md2: "<plugin>: hooks module did
// not load: <reason>"), "" for any other event.
func modStderrLine(e state.Event) string {
	if e.Item == nil || len(e.Item.Content) == 0 {
		return ""
	}
	var c struct {
		Text    string `json:"text"`
		Subtype string `json:"subtype"`
		Stderr  bool   `json:"stderr"`
	}
	if json.Unmarshal(e.Item.Content, &c) != nil || c.Subtype != "mod_notice" || !c.Stderr {
		return ""
	}
	return c.Text
}

// noInputError is Claude Code's refusal of a print-mode run without a
// prompt: no input at all, or input of nothing but white space.
func noInputError(prompt string) string {
	if prompt != "" {
		return "Error: Input contained only whitespace. Provide a prompt with text through stdin or as a prompt argument when using --print"
	}
	return "Error: Input must be provided either through stdin or as a prompt argument when using --print"
}

// readPrintInput reads the input of a print-mode run before sxh-daemon
// is reached, as Claude Code reads it before anything else, and refuses
// a run without any (Claude Code's message, status 1).
func readPrintInput(o *options, in *os.File, errw io.Writer) (code int, done bool) {
	if o.toolListPrompt != "" {
		// Claude Code 2.1.353 (live): a prompt after a tool list flag's
		// values is one of them; a list that grants tools stops the run,
		// even with input on stdin.
		fmt.Fprintf(errw, "%q was read as a value of %s, not as a prompt \u00b7 put a prompt before %s, or after -- on its own\n",
			o.toolListPrompt, o.toolListFlag, o.toolListFlag)
		if !strings.HasPrefix(o.toolListFlag, "--disallowed") {
			fmt.Fprintf(errw, "sxh stopped before granting tools \u00b7 for a tool list, use one value, such as %s \"Read,Grep\"\n", o.toolListFlag)
			return exitError, true
		}
	}
	prompt, code, done := printInput(o, in, errw)
	if done {
		return code, true
	}
	o.printPrompt, o.printInputRead = prompt, true
	noPromptOK := o.rewindFiles != "" || o.initOnly || (o.replyOnResume && (o.resume.set || o.cont))
	if strings.TrimSpace(prompt) == "" && o.inputFormat != formatStreamJSON && !noPromptOK {
		fmt.Fprintln(errw, noInputError(prompt))
		return exitError, true
	}
	return 0, false
}

// headless runs `sxh -p "<prompt>"` (D15): submit, wait for the turn,
// print the reply, exit with 0 ok / 1 error / 5 not found / 10 turn failed
// / 11 approval needed / 130 interrupted. A call that would ask for
// permission is denied, as in Claude Code's print mode (HEAD-05);
// --permission-prompts host leaves it pending in the daemon so another
// client can decide it.
func headless(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, o *options, workspace string) int {
	configDirWarning(os.Stderr)
	streamIn := o.inputFormat == formatStreamJSON
	prompt := strings.Join(o.args, " ")
	if o.printInputRead {
		prompt = o.printPrompt
	} else if p, code, done := printInput(o, os.Stdin, os.Stderr); done {
		return code
	} else {
		prompt = p
	}
	// Claude Code sends the prompt as it came, spaces and newlines
	// included; only a prompt of nothing but white space is refused.
	raw := prompt
	prompt = strings.TrimSpace(prompt)
	if msg := resumeOptionsError(o); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		return exitError
	}
	noPromptOK := o.rewindFiles != "" || o.initOnly || (o.replyOnResume && (o.resume.set || o.cont))
	if prompt == "" && !streamIn && !noPromptOK {
		fmt.Fprintln(os.Stderr, noInputError(raw))
		return exitError
	}
	if prompt != "" {
		prompt = raw
	}
	if !validOutputFormat(o.outputFormat) {
		fmt.Fprintf(os.Stderr, "sxh: --output-format %s: want text, json or stream-json\n", o.outputFormat)
		return exitError
	}
	if o.fromPR.set {
		id, err := fromPR(ctx, link, workspace, o.fromPR.val, false, nil, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return exitError
		}
		o.resume = optValue{set: true, val: id}
	}
	if o.resume.set && o.resume.val == "" {
		fmt.Fprintln(os.Stderr, "Error: --resume requires a valid session ID or session title when used with --print. Usage: sxh -p --resume <session-id|title>")
		return exitError
	}
	sel := printSelection(o, workspace, caps.Gate)
	planned := false
	if c, ok := link.(*daemonlink.Client); ok && caps.Features[featureSessionOpen] {
		// The run's requests up to its attach in one session.open
		// (startup_open.go, PERF-BOOT-10).
		planned = openPrint(ctx, c, caps, o, workspace, streamIn, o.permPrompts != "host")
	}
	sid, code, err := selectSession(ctx, link, sel, nil, os.Stderr)
	if untrusted(err) {
		workspaceTrust(ctx, link, caps, workspace, term.Caps{}, false, true, os.Stderr)
		return exitError
	}
	if err != nil {
		if msg := err.Error(); strings.HasPrefix(msg, "No conversation found") || strings.HasPrefix(msg, "Error: ") {
			fmt.Fprintln(os.Stderr, msg) // Claude Code's own lines
			return code
		}
		fmt.Fprintln(os.Stderr, "sxh:", err)
		return code
	}
	if (o.cont || o.resume.set) && !o.forkSession {
		// The key check compares the key the session began with and the
		// one it uses now: this shell's (OWN-100), sent first, as Claude
		// Code compares the key of the process that resumes.
		if !o.noShellEnv && o.role == string(daemonlink.RoleApprover) {
			// A refusal is reported by applyLaunchEnv below.
			_ = daemonlink.ApplySessionKeys(ctx, link, caps, sid, os.Environ())
		}
		if msg := keySwitchRefusal(ctx, link, caps, sid, o.allowAccountSwitch, os.LookupEnv); msg != "" {
			fmt.Fprintln(os.Stderr, msg)
			return exitError
		}
	}
	// The settings first: --managed-settings and --settings can
	// restrict the model --model names.
	if code := applySettingsFlags(ctx, link, caps, sid, o, os.Stderr); code != 0 {
		return code
	}
	if code := applySessionFlags(ctx, link, caps, sid, o); code != 0 {
		return code
	}
	if msg := unknownAgentFlag(ctx, link, sid, o.agent); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		return exitError
	}
	// Code Mode: -p gets it only after its opt-in was accepted in the
	// terminal (CODEMODE-01).
	_, _ = codeModeStart(ctx, link, caps, sid, false, false, nil, os.Stderr)
	if o.initOnly {
		return exitOK // --init-only: the Setup and SessionStart hooks ran
	}
	if o.maxBudget > 0 && caps.Features["agent_max_budget"] {
		// The daemon refuses new agents at the limit and stops the
		// background ones (docs/protocol/agents.md).
		_, _ = link.Configure(ctx, sid, map[string]any{"max_budget_usd": strconv.FormatFloat(o.maxBudget, 'f', -1, 64)})
	}
	if !streamIn && caps.Features["process_deadline"] {
		// One text prompt: Claude Code limits this run's background
		// commands to 10 minutes, not 30 (docs/protocol/processes.md).
		_, _ = link.Configure(ctx, sid, map[string]any{"print_single_shot": "true"})
	}
	if code, done := applyResumeAt(ctx, link, caps, sid, o, os.Stdout, os.Stderr); done || code != 0 {
		return code
	}
	if prompt == "" && !streamIn && o.replyOnResume {
		if prompt = replyPrompt(ctx, link, sid); prompt == "" {
			return exitOK // nothing waits for a reply
		}
	}
	r := headlessRun{link: link, caps: caps, sid: sid, out: os.Stdout, errw: os.Stderr, format: o.outputFormat, unsavedTold: new(bool), budgetWarned: new(bool), keyHelperTold: new(bool), modelSignal: new(string),
		maxTurns: o.maxTurns, maxBudget: o.maxBudget, denyPrompts: o.permPrompts != "host",
		partial: o.includePartial, hookEvents: o.includeHooks, forwardSub: o.forwardSub, promptTool: o.promptTool != "",
		suggest: o.promptSuggest != nil && *o.promptSuggest && o.outputFormat == formatStreamJSON && o.verbose,
		verbose: o.verbose, sxhEvents: o.sxhEvents, noSlash: o.noSlash, piped: o.printPiped, resumed: o.cont || o.resume.set, workspace: workspace, socket: o.daemonSocket,
		cc: newCCOut(sid), waitBackground: !streamIn, setupFrom: o.setupFrom, setupTrigger: o.setupTrigger}
	if c, ok := link.(*daemonlink.Client); ok && !planned && !streamIn && o.promptTool == "" && caps.Features[featureSessionOpen] {
		// The model check and the run's attach in one session.open
		// (startup_open.go, PERF-BOOT-10).
		openRun(ctx, c, r)
	}
	if streamIn && o.outputFormat == formatStreamJSON {
		// Claude Code's SDK control protocol (headless_sdk.go): control
		// responses are written while a turn writes its messages.
		r.out = &lockedWriter{w: os.Stdout}
		r.sdk = newSDKCtl(r, o.promptTool == promptToolStdio, wantsBypass(o), sdkMCPNames(o.launchFlags.mcpSkipped))
		r.sdk.levels, r.sdk.bare = o.launchFlags.proactivity != "", o.launchFlags.bare
		r.promptTool = r.promptTool && o.promptTool != promptToolStdio
		if o.settings != "" {
			if obj, err := resolveSettings(o.settings); err == nil {
				_ = json.Unmarshal(obj, &r.sdk.flags)
			}
		}
	}
	*r.unsavedTold = o.noPersist // nothing is to be kept
	r.warnUnknownModel(ctx)
	if msg, fatal := sandboxStartNotice(ctx, link, sid); msg != "" {
		fmt.Fprint(os.Stderr, msg)
		if fatal {
			return exitError
		}
	}
	if !caps.Features[featurePromptToolAtCall] {
		// An older daemon: the name is checked before the prompt is sent.
		if msg := checkPromptTool(ctx, link, sid, o.promptTool); msg != "" {
			fmt.Fprintln(os.Stderr, msg)
			return exitError
		}
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	if streamIn {
		code = r.runStream(ctx, os.Stdin, prompt, o.replayUser, sigs)
	} else {
		code = r.run(ctx, prompt, sigs)
	}
	sessionEnd(link, caps, sid, os.Stderr)
	if code != exitTerminated {
		r.tellUnsaved(ctx)
	}
	if o.noPersist && !o.cont && !o.resume.set {
		// --no-session-persistence: the session is not kept, so it
		// cannot be resumed (Claude Code's print-mode flag).
		discardSession(ctx, link, sid)
	}
	return code
}

type headlessRun struct {
	link daemonlink.Link
	caps daemonlink.Capabilities
	sid  string
	out  io.Writer
	errw io.Writer
	// keyHelperTold: the apiKeyHelper's failure was printed.
	keyHelperTold *bool
	// setupFrom: the session's event sequence before the launch's Setup
	// hooks ran (options.setupFrom); the run's first turn writes their
	// stream lines and sets it to -1.
	setupFrom *int64
	// setupTrigger: what ran them ("init", "maintenance"): Claude Code
	// names their lines by it (hook_name "Setup:init"; live, 2.1.358,
	// parity run oddhooks/setup-sys).
	setupTrigger string
	// modelSignal holds the unknown-model signal line until the run's
	// first model request (warnUnknownModel, modelRequested); nil: the
	// line is printed at once.
	modelSignal *string
	format      string // text (""), json or stream-json
	// images are the prompt's (stream-json input).
	images []daemonlink.SubmitImage
	// budgetWarned: stderr said that --max-budget-usd cannot count the
	// calls of a model without a price (once a run).
	budgetWarned *bool
	// unsavedTold: stderr said that the transcript cannot be written
	// (once a run, whatever its turns)
	unsavedTold *bool
	// hookWarned: the managed-hook failures already named on stderr.
	hookWarned map[string]bool

	// maxTurns stops the turn after that many model calls (--max-turns;
	// 0 = no limit); maxBudget after that cost in USD (--max-budget-usd;
	// 0 = none), the turn's subagents included. denyPrompts denies every
	// approval the turn asks for (print mode's default) instead of
	// leaving it to another client (--permission-prompts host).
	maxTurns    float64
	maxBudget   float64
	denyPrompts bool
	// partial and hookEvents add stream_event lines and every hook's
	// hook_started/hook_response to stream-json
	// (--include-partial-messages, --include-hook-events).
	partial, hookEvents bool
	// forwardSub writes the text and thinking of the turn's subagents to
	// stream-json, each line with the parent_tool_use_id of the call that
	// started the subagent (--forward-subagent-text).
	forwardSub bool
	// promptTool: an MCP tool answers the permission prompts
	// (--permission-prompt-tool), so pending approvals are waited for.
	promptTool bool
	// verbose: `json --verbose` prints every message as one array.
	verbose bool
	// suggest asks for a prompt suggestion after every turn and prints
	// it as a prompt_suggestion message (--prompt-suggestions with
	// stream-json and --verbose, as Claude Code).
	suggest bool
	// sxhEvents adds sxh-daemon's own events to stream-json as
	// {"type":"event"} lines (--include-sxh-events).
	sxhEvents bool
	// noSlash: --disable-slash-commands; a "/name" prompt is text.
	noSlash bool
	// piped: part of the prompt came from piped stdin, so a command's
	// arguments are untrusted (commands.render piped_arguments).
	piped bool
	// waitBackground: after a completed turn the run waits for the
	// session's background agents and commands and runs each
	// notification turn, with its own result, as Claude Code 2.1.339's
	// print mode does (one prompt, not --input-format stream-json).
	waitBackground bool
	// followBG: the run's input is a stream (--input-format
	// stream-json): a turn's result is written at once, and what the
	// session's background work does afterwards is followed between
	// the host's messages (idle; headless_idle.go).
	followBG bool
	// idle: this run follows the background work after a turn of such
	// a run: it submits nothing, and a turn the daemon starts for a
	// notification becomes its turn.
	idle bool
	// resumed: the session was continued or resumed (the SessionStart
	// hook's source is "resume").
	resumed   bool
	workspace string
	// socket is sxh-daemon's socket (init messaging_socket_path).
	socket string
	// cc builds Claude Code's messages (nil: none are written).
	cc *ccOut
	// mcpSkipped: the --mcp-config entries left out (init
	// mcp_server_errors; the key is omitted when there are none).
	mcpSkipped []mcpSkip
	// sdk serves Claude Code's SDK control protocol (stream-json input
	// and output; nil otherwise).
	sdk *sdkCtl
}

// startSource is the SessionStart source of this run's hooks.
func (r headlessRun) startSource() string {
	if r.resumed {
		return "resume"
	}
	return "startup"
}

// structured reports the json and stream-json formats.
func (r headlessRun) structured() bool {
	return r.format == formatJSON || r.format == formatStreamJSON
}

// forwardSubagent writes the messages of a subagent once it completed
// (subagent.completed reaches the parent before the parent goes on), as
// Claude Code's stream-json messages, each with the parent_tool_use_id
// of the call that started it and the subagent's agent_id,
// subagent_type and task_description: its tool calls and results and
// a background agent's texts and API error (a foreground agent's report
// is the Agent call's result), and with --forward-subagent-text every
// text and thinking block. A workflow's agents are not written: its
// task_progress shows them (Claude Code 2.1.354, captures
// cc-2.1.354/print/subagent-stream.txt). calls maps the subagent
// sessions to their call ids (subagent.started).
func (r headlessRun) forwardSubagent(ctx context.Context, s *state.Session, e state.Event, calls map[string]string) {
	var p struct {
		Child  string `json:"child_session_id"`
		CallID string `json:"call_id"`
		Flow   string `json:"workflow_run_id"`
	}
	if e.Decode(&p) != nil || p.Child == "" {
		return
	}
	if p.Flow != "" {
		calls[p.Child] = ownedByWorkflow
	}
	if calls[p.Child] == ownedByWorkflow {
		return
	}
	if e.Type == "subagent.started" {
		calls[p.Child] = p.CallID
	}
	if p.CallID == "" {
		p.CallID = calls[p.Child]
	}
	if r.cc != nil && p.CallID != "" {
		info := ccSub{agentID: p.Child}
		if a := r.agentOf(s, p.Child); a != nil {
			info.typ, info.desc = a.Type, a.Description
		}
		r.cc.subs()[p.CallID] = info
	}
	if e.Type == "subagent.started" {
		// Its lines are written as they happen (headless_kids.go).
		r.watchChild(ctx, s, p.Child, p.CallID)
		return
	}
	late := r.childMonitors(ctx, s, p.Child)
	r.forwardChild(ctx, p.Child, p.CallID, r.agentOf(s, p.Child))
	for _, e := range late {
		r.ccMonitor(s, e, p.Child)
	}
}

// ownedByWorkflow stands for the call id of a workflow's agent
// (forwardSubagent).
const ownedByWorkflow = "\x00workflow"

// forwardChild writes a subagent session's user, assistant and reasoning
// items with the given parent_tool_use_id. a is the subagent (nil for a
// forked command).
func (r headlessRun) forwardChild(ctx context.Context, child, parent string, a *state.Subagent) {
	snap, err := r.link.Attach(ctx, child, daemonlink.RoleObserver)
	if err != nil {
		return
	}
	defer r.link.Detach(context.Background(), child)
	cs := state.New()
	cs.Load(snap)
	k := r.unwatchChild(child)
	if k == nil {
		k = &ccKid{child: child, parent: parent}
	}
	k.denied = r.childDenials(ctx, child)
	r.forwardItems(cs, k, a, true)
	if a != nil && a.Failure != nil && a.Background {
		if t := cs.LastTurn(); t != nil {
			r.ccChildAPIError(t, a, parent)
		}
	}
}

// forwardItems writes the lines of a subagent session's items that were
// not written yet. final: the agent has finished and cs is its whole
// session; before that the last item is left when it is a text that may
// still grow.
func (r headlessRun) forwardItems(cs *state.Session, k *ccKid, a *state.Subagent, final bool) {
	child, parent, denied := k.child, k.parent, k.denied
	items := cs.Items()
	report, texts := "", r.forwardSub || a == nil || a.Background
	if !final {
		for len(items) > 0 {
			if t := items[len(items)-1].Type; t == state.ItemToolCall || t == state.ItemToolResult || t == state.ItemUser {
				break
			}
			items = items[:len(items)-1]
		}
	}
	for _, it := range items {
		if final && it.Type == state.ItemAssistant && strings.TrimSpace(it.Text()) != "" {
			report = it.ID
		}
	}
	for _, it := range items {
		switch it.Type {
		case state.ItemToolCall, state.ItemToolResult:
			if it.Type == state.ItemToolResult && r.cc != nil {
				if id, out, isErr := it.ToolResult(); denied[id].tool != "" {
					r.ccChildDenied(cs, child, id, denied[id], out)
				} else if isErr && !r.cc.written[it.ID] && worktreePathRefusal(out) {
					r.ccWorktreeDenied(id, child, toolUseErrorText(out))
				}
			}
			// The call's task_progress: after its line for a background
			// agent, before it for one in the foreground (Claude Code
			// 2.1.358, live, oddagent/bg and fg).
			progress := it.Type == state.ItemToolCall && r.cc != nil && !r.cc.written[it.ID] && a != nil
			if progress {
				k.calls++
				if known := r.cc.agents[child]; known != nil {
					known.ToolUseCount = max(known.ToolUseCount, k.calls)
				}
				if !a.Background {
					r.ccCallProgress(a, k, it)
				}
			}
			r.ccItem(it, parent)
			if progress && a.Background {
				r.ccCallProgress(a, k, it)
			}
		case "context":
			if texts {
				r.ccItem(it, parent)
			}
		case state.ItemUser, state.ItemReasoning:
			if it.Type == state.ItemUser && r.cc != nil && r.cc.prompted[child] {
				// Written when the foreground agent started (ccTask).
				delete(r.cc.prompted, child)
				continue
			}
			if r.forwardSub || strings.HasPrefix(parent, "forked-command-") {
				r.ccItem(it, parent)
			}
		case state.ItemAssistant:
			if texts {
				r.ccItem(it, parent)
			}
			if it.ID == report && r.cc != nil {
				r.cc.reports()[child] = ccReport{uuid: ccUUID(it.ID), text: it.Text()}
			}
		}
	}
}

// childDenials are a subagent's calls nobody allowed (its
// permission.blocked events), by call id: Claude Code 2.1.351 lists them
// in the result's permission_denials and writes their permission_denied
// with the subagent's agent_id (live 2026-12-17, D347-13).
func (r headlessRun) childDenials(ctx context.Context, child string) map[string]ccPendingDenial {
	var page struct {
		Events []struct {
			Payload json.RawMessage `json:"payload"`
		} `json:"events"`
	}
	if err := r.link.Call(ctx, "events.replay", map[string]any{"session_id": child, "after": 0, "types": []string{"permission.blocked"}}, &page); err != nil {
		return nil
	}
	out := map[string]ccPendingDenial{}
	for _, e := range page.Events {
		var p struct {
			CallID  string `json:"call_id"`
			Tool    string `json:"tool"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		}
		if json.Unmarshal(e.Payload, &p) != nil || p.CallID == "" || p.Tool == "" {
			continue
		}
		if p.Message == "" {
			p.Message = p.Reason
		}
		out[p.CallID] = ccPendingDenial{tool: p.Tool, reason: p.Message}
	}
	return out
}

// runCost is what the run cost so far in USD, its subagents included
// (session.usage with children, less the usage before the run); ok is
// false when the daemon cannot say.
func (r headlessRun) runCost(ctx context.Context, before *client.SessionUsage) (float64, bool) {
	after := r.usageSnap(ctx)
	if after == nil {
		return 0, false
	}
	var base client.UsageTotals
	if before != nil {
		base = before.Totals
	}
	return diffTotals(after.Totals, base).CostUSD()
}

// limitHit checks a usage.recorded event of the turn against --max-turns
// and --max-budget-usd. It returns the result subtype, Claude Code's
// text-mode message and its `errors` entry when a limit stops the turn.
// The budget counts the turn's subagents (the session's usage with its
// children); the events' own cost is the fallback.
//
// daemonLimit: the daemon ends the turn at --max-turns itself (the turn
// was submitted with max_turns, feature turn_max_turns): no request
// follows the last allowed one, and the run ends with the turn
// (endedAtLimit). Without it the run stops the turn when the next
// request is announced, which that request can outrun.
func (r headlessRun) limitHit(ctx context.Context, e state.Event, turnID string, daemonLimit bool, calls *int, cost *float64, before *client.SessionUsage) (subtype, msg, reason string) {
	budget := func() (string, string, string) {
		amount := strconv.FormatFloat(r.maxBudget, 'f', -1, 64)
		return "error_max_budget_usd", "Error: Exceeded USD budget (" + amount + ")", "Reached maximum budget ($" + amount + ")"
	}
	if e.Type == "subagent.completed" && r.maxBudget > 0 {
		r.warnUnpricedBudget(ctx, before)
		if usd, ok := r.runCost(ctx, before); ok && usd >= r.maxBudget {
			return budget()
		}
		return "", "", ""
	}
	if _, own := requestingOf(e, turnID); own && !daemonLimit && r.maxTurns != 0 && *calls > 0 && float64(*calls+1) > r.maxTurns {
		// The request after the last allowed one: its tool calls ran
		// and their results are written.
		return r.maxTurnsHit()
	}
	if e.Type != "usage.recorded" {
		return "", "", ""
	}
	var u struct {
		TurnID       string  `json:"turn_id"`
		StopReason   string  `json:"stop_reason"`
		CostMicroUSD float64 `json:"cost_micro_usd"`
		Purpose      string  `json:"purpose"`
	}
	if e.Decode(&u) != nil || u.TurnID != turnID {
		return "", "", ""
	}
	if u.Purpose != "compaction" {
		*calls++ // a summary request is no turn of --max-turns
	}
	*cost += u.CostMicroUSD / 1e6
	if r.maxBudget > 0 {
		r.warnUnpricedBudget(ctx, before)
		spent := *cost
		if usd, ok := r.runCost(ctx, before); ok && usd > spent {
			spent = usd
		}
		if spent >= r.maxBudget {
			return budget()
		}
	}
	// Another model call follows a tool use; the limit stops it. Claude
	// Code 2.1.358 (live, parity run oddcli/max-turns-1) writes the
	// calls and their results first: with a daemon that announces its
	// model requests the run stops at the next one (above).
	if r.maxTurns != 0 && !daemonLimit && float64(*calls+1) > r.maxTurns && u.StopReason == "tool_use" && !r.caps.Features["model_requesting"] {
		return r.maxTurnsHit()
	}
	return "", "", ""
}

// metaMaxTurns is the metadata of a turn submitted with max_turns, and
// reasonMaxTurns the error of a turn the daemon ended at that limit
// (application.MetaMaxTurns, ReasonMaxTurns).
const (
	metaMaxTurns   = "max_turns"
	reasonMaxTurns = "max_turns"
)

// submitLimit is the max_turns a prompt is submitted with: --max-turns
// when the daemon applies it.
func (r headlessRun) submitLimit() float64 {
	if r.caps.Features["turn_max_turns"] {
		return r.maxTurns
	}
	return 0
}

// endedAtLimit reports a turn the daemon ended at --max-turns.
func endedAtLimit(t *state.Turn) bool {
	return t != nil && t.Status == state.TurnCancelled && t.Error == reasonMaxTurns && t.Metadata[metaMaxTurns] != ""
}

// setupHookEvent reports the record of a Setup hook's run.
func setupHookEvent(e state.Event) bool {
	var p struct {
		Event string `json:"event"`
	}
	return e.Type == "hook.executed" && e.Decode(&p) == nil && p.Event == "Setup"
}

// maxTurnsHit is the result of a run stopped by --max-turns. The number
// is written as it was given (1.5, -1).
func (r headlessRun) maxTurnsHit() (subtype, msg, reason string) {
	n := strconv.FormatFloat(r.maxTurns, 'f', -1, 64)
	return "error_max_turns", "Error: Reached max turns (" + n + ")", "Reached maximum number of turns (" + n + ")"
}

func (r headlessRun) run(ctx context.Context, prompt string, sigs <-chan os.Signal) int {
	defer r.flushDeferred()
	role := daemonlink.RoleController
	if r.denyPrompts || (r.sdk != nil && r.sdk.stdio) {
		role = daemonlink.RoleApprover // it answers the prompts itself
	}
	snap, err := daemonlink.AttachTail(ctx, r.link, r.sid, role, 0)
	if err != nil {
		fmt.Fprintln(r.errw, "sxh: attach:", err)
		return exitError
	}
	defer r.link.Detach(daemonlink.ExitReason(context.Background(), "other"), r.sid)
	// The runs of one input stream share their state (headless_idle.go).
	s, shared := r.cc.streamState(r.followBG)
	seenBefore := r.sdk.lastSeen()
	// A reload forgets the workflows (the snapshot has none): those an
	// earlier run of the stream saw are kept, or the run that follows
	// the background work would not know one that still runs.
	var workflows []state.Workflow
	if shared {
		for _, w := range s.Workflows() {
			workflows = append(workflows, *w)
		}
	}
	s.Load(snap)
	if len(workflows) > 0 {
		s.SeedWorkflows(workflows)
	}
	msgs := make(chan tea.Msg, 256)
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	cursor := snap.Cursor
	adoptID, adoptAfter := r.sdk.adopting()
	if adoptID != "" && adoptAfter > 0 && adoptAfter < cursor {
		// A turn the daemon started by itself: its events since the
		// run's last turn.
		cursor = adoptAfter
	}
	// The launch's Setup hooks ran before this attach: their events are
	// read again for their hook_started and hook_response lines, which
	// Claude Code 2.1.358 writes before the init (live, parity runs
	// oddhooks/setup-sys and setup-fail). Nothing else of that stretch
	// is looked at: the snapshot has it.
	setupTo := int64(0)
	if r.setupFrom != nil && *r.setupFrom >= 0 {
		if adoptID == "" && *r.setupFrom < cursor {
			cursor, setupTo = *r.setupFrom, snap.Cursor
		}
		*r.setupFrom = -1
	}
	if last := seenBefore; last > 0 && last < cursor && setupTo == 0 &&
		(r.idle || (r.followBG && r.cc != nil && r.cc.bgEver)) {
		// What happened since the run's last turn (or idle run) read
		// its last event: between two runs of an input stream that
		// started background work no event is skipped, or an agent that
		// ended just then would never get its task_notification.
		cursor = last
	}
	r.sdk.seen(cursor) // what the run reads from here on, not what the snapshot is ahead of it
	go func() {
		_ = r.link.Stream(sctx, r.sid, cursor, daemonlink.SenderFunc(func(m tea.Msg) {
			select {
			case msgs <- m:
			case <-sctx.Done():
			}
		}))
	}()
	structured := r.structured()
	if r.cc == nil && structured {
		r.cc = newCCOut(r.sid)
	}
	if r.cc != nil && r.idle {
		r.cc.initDone = true // no turn yet: a notification's turn brings its init
		// ... and names no message of the host.
		r.cc.userUUID, r.cc.userUUIDs = "", nil
		r.cc.uuidOnAssistant, r.cc.uuidOnStart = false, false
	}
	if r.cc != nil && r.followBG && !r.idle {
		r.cc.subDenials = nil // as for the notification's turn, below
	}
	if r.cc != nil && !r.idle {
		r.cc.lastInterrupted = false
		r.cc.lastFailed = false
		r.cc.userUUID = r.sdk.userUUID()
		r.cc.userUUIDs = nil
		r.cc.startNamed = r.cc.userUUID != ""
		r.cc.uuidOnAssistant, r.cc.uuidOnStart = false, false // a new turn
		r.warnCwdGone(s)
		r.cc.newTurn(func() any { return r.initMessage(ctx, s) })
	}
	start := time.Now()
	var before *client.SessionUsage
	if structured || r.maxBudget > 0 {
		before = r.usageSnap(ctx)
	}
	if r.cc != nil && r.cc.runBefore == nil {
		r.cc.runBefore = before
		if r.resumed && before != nil {
			// Claude Code 2.1.351 keeps the session's cost state in its
			// transcript (cost-state records) and restores it when the
			// session is continued or resumed: the result's modelUsage,
			// cost and API time then cover the whole session (captured:
			// /compact after -c counts the earlier turn too).
			r.cc.runBefore = &client.SessionUsage{}
		}
	}
	var turn state.Turn
	compacting, compactArgs := false, ""
	// goal: the condition /goal set; the run follows the goal's
	// continuations (goalFollow).
	goal := ""
	// unknown: the prompt starts with a slash command this session has
	// no command for (Claude Code 2.1.351's note before the prompt).
	var unknown *daemonlink.UnknownCommand
	if name, args, ok := slashLine(strings.TrimSpace(prompt)); ok {
		out := slashOutcome{}
		if !r.noSlash {
			out = r.slashCommand(ctx, snap, name, args)
		}
		switch {
		case out.handled:
			return r.localDone(name, args, out, start)
		case out.turn != nil:
			turn = *out.turn
			compacting, compactArgs = out.compact, args
			goal = out.goal
		default:
			unknown = r.unknownCommand(ctx, name)
		}
	}
	gf := goalFollow{condition: goal}
	// replayTo: the events up to this sequence are read before the
	// turn's state is looked at (a turn followed from behind).
	replayTo := int64(0)
	// behind: the turn is one the daemon's queue carried, and its end was
	// not read yet. The snapshot (or a later batch's state) can be ahead
	// of the events that were read, whose lines come before the result.
	behind := false
	var parked []state.Event // sdkHoldRequest, afterCall
	afterCall := ""          // the call whose result a compaction's live events wait for
	held := func() bool {
		if afterCall != "" && hasToolResult(s, afterCall) {
			afterCall = ""
		}
		return afterCall != "" || r.sdk.holding()
	}
	if turn.ID == "" && adoptID != "" {
		if r.cc != nil {
			r.cc.adoptedTurn = adoptID
		}
		turn = state.Turn{ID: adoptID}
		if t := s.Turn(adoptID); t != nil {
			turn = *t
		}
		if r.sdk.carried() && cursor < snap.Cursor {
			// A message the daemon's queue carried: its turn began (and
			// may have ended) before the run followed it. Its lines are
			// written from its events, so the turn is not judged from
			// the snapshot before they were all read.
			replayTo = snap.Cursor
			behind = true
		} else if adoptAfter > 0 {
			// As is a turn the daemon started by itself (a scheduled
			// fire), read from before its start: judged from a snapshot
			// that already showed its end, its result had no
			// stop_reason and no times (parity run sdk/cron on a busy
			// machine).
			behind = true
		} else {
			// It may have ended before the stream caught up: look once.
			msgs <- daemonlink.EventsMsg{}
		}
	}
	if turn.ID == "" && !r.idle {
		// The end of background work can have started its notification's
		// turn since the run looked: the message then waits behind it
		// (without queue the daemon refuses it as busy).
		mayWait := r.followBG && r.cc != nil && r.cc.bgEver && r.sdk != nil && r.sdk.caps.Gate(daemonlink.GateTurnQueue)
		turn, err = r.link.Submit(ctx, r.sid, prompt, daemonlink.SubmitOptions{IdempotencyKey: newKey(), UnknownCommand: unknown, Images: r.images, MaxTurns: r.submitLimit(), Queue: mayWait})
		if err != nil {
			fmt.Fprintln(r.errw, submitFailure(err))
			return exitError
		}
		if mayWait && turn.Status == state.TurnQueued {
			r.sdk.waitBehind(turn.ID)
			return exitBehind
		}
	}
	if !r.idle {
		r.sdk.setTurn(turn.ID)
	}
	if !r.sdk.carried() && !r.idle {
		// Claude Code writes the init as it takes the message (probe3):
		// the host sees the turn start. A turn the daemon's queue
		// carried says with its start which prompts start it together
		// (sdkEvent): its init follows that.
		r.sdkInit()
	}
	// unchecked: the turn's calls auto mode could not check (Claude Code
	// 2.1.337: the result is marked an error, stderr gets the reason
	// unless the output is stream-json, and the run exits 1).
	unchecked := ""
	finish := func(subtype string, pending []headlessApproval, reason string) {
		if subtype == "success" && r.cc != nil {
			unchecked = uncheckedError(r.cc.denials)
		}
		// The messages the turn took in mid-turn end before its result.
		r.sdk.endFolds(r.cc != nil && r.cc.lastInterrupted)
		if structured {
			res := r.result(context.Background(), s, turn.ID, subtype, start, before)
			res.PendingApprovals = pending
			if h, text := promptHookOf(s, turn.ID); h != nil {
				h.result(&res, text)
			}
			if reason != "" && res.Terminal != "api_error" && res.StopReason != nil && *res.StopReason == "refusal" {
				reason = "" // said by the result
			}
			if reason != "" && res.Terminal != "api_error" && res.Terminal != "conversation_ended" && res.Terminal != "blocking_limit" {
				res.Errors = []string{reason}
			}
			if unchecked != "" {
				res.IsError = true
				res.Errors = append(res.Errors, unchecked)
			}
			if r.cc != nil {
				// Claude Code 2.1.351 holds the result of a turn that
				// ends while a background agent runs, and writes it
				// before the next result or at the end of the run
				// (probed: a subagent slower than its main turn; a
				// background command does not hold it, parity bgbash).
				r.cc.holdResult = r.format == formatStreamJSON && r.waitBackground && !r.idle && subtype == "success" &&
					unchecked == "" && liveBackgroundAgent(s)
			}
			r.finishCC(res)
			if subtype == "success" {
				r.promptSuggestion(ctx)
			}
		}
		if r.waitBackground && subtype == "success" && unchecked == "" {
			return // the run waits for the background work (bgWait)
		}
		if note := backgroundNote(s, r.sid); note != "" && !r.followBG {
			fmt.Fprintln(r.errw, note)
		}
	}
	// The background wait (Claude Code's print mode): after a completed
	// turn, while a background agent or command of the session runs or
	// a notification turn is queued, the run goes on; the next turn of
	// the session (the notification) becomes the run's turn.
	var wait bgWait
	if r.cc != nil && r.cc.tasks != nil {
		// The MCP calls an earlier run of the input stream saw move to
		// the background still count (Claude Code 2.1.358 follows one
		// through a later turn and past the end of the input; live,
		// parity run oddend/mcp-earlier-sdk).
		for id, t := range r.cc.tasks.mcp {
			if wait.mcp == nil {
				wait.mcp = map[string]string{}
			}
			wait.mcp[id] = t.desc
		}
	}
	if !r.idle {
		r.aliveFrom(&wait, s)
	}
	wait.owed = &owedNotices{}
	if r.cc != nil {
		if r.cc.owed == nil {
			r.cc.owed = wait.owed
		}
		wait.owed = r.cc.owed
	}
	done := map[string]bool{}
	results := 0
	calls, cost := 0, 0.0
	var limit *limitStop // a limit stopped the run (--max-turns, --max-budget-usd)
	denied := map[string]bool{}
	subCalls := map[string]string{}
	running := map[string]bool{} // forwarded subagents not yet completed
	// bgStarted: background work (an agent, command, monitor, workflow,
	// MCP task or loop wakeup) was started during the run. Without it,
	// and with nothing of the session busy, the run ends as soon as its
	// result is out (PERF-BOOT-01; Claude Code 2.1.346 `claude -p` exits
	// right after the answer when nothing was started in the background).
	bgStarted := false
	kids := r.kidEvents()
	// adopt makes a turn the daemon started for a notification the
	// run's turn, with its own init and result.
	adopt := func(next state.Turn) {
		turn, wait.active = next, false
		start, calls = time.Now(), 0
		if structured || r.maxBudget > 0 {
			before = r.usageSnap(ctx)
		}
		if r.cc != nil {
			r.cc.initDone = false
			r.cc.newTurn(func() any { return r.initMessage(ctx, s) })
			r.cc.origin = map[string]any{"kind": "task-notification", "producer": "session-task", "runId": r.cc.lastEnded}
		}
	}
	var idleWake <-chan struct{}
	if r.idle {
		r.sdk.oursInto(done)
		wait.errw = r.errw
		wait.start()
		bgStarted = true
		idleWake = r.sdk.idleWake
	}
	// taken: the host sent a message (or a scheduled turn waits): the
	// turn loop takes it, and the next idle run goes on from here.
	taken := func() bool { return r.idle && wait.active && r.sdk.queued() }
	if taken() {
		return exitOK
	}
	if r.idle {
		// The wait's grace is for the turn that follows the end of
		// background work: it counts from the last event about such
		// work, so a run with nothing left to follow ends at once
		// (Claude Code exits as soon as its input ends then; live,
		// parity run sdk/rewind).
		wait.quiet = r.cc.bgSeen
		if wait.over(s, done) {
			return wait.end(r, s)
		}
	}
	var fgDue chan string // nil without stream-json's lines: never ready
	if r.cc != nil && r.cc.fg != nil {
		fgDue = r.cc.fg.due
	}
	for {
		select {
		case <-r.aliveDue(&wait, s):
			r.keepAlive()
		case <-r.workflowDue():
			r.workflowLines()
		case <-idleWake:
			if taken() {
				wait.ticker.Stop()
				return exitOK
			}
		case <-wait.tick:
			if taken() {
				wait.ticker.Stop()
				return exitOK
			}
			if wait.over(s, done) {
				return wait.end(r, s)
			}
		case km := <-kids:
			r.childEvents(s, km) // a subagent's lines as they happen
		case callID := <-fgDue:
			r.fgDue(callID) // a command that runs in the foreground for long
		case sig := <-sigs:
			if wait.active {
				// Nothing of the run is running in the foreground.
				if sig == syscall.SIGTERM {
					return exitTerminated
				}
				return wait.end(r, s)
			}
			_ = r.link.Cancel(context.Background(), r.sid, turn.ID)
			if sig == syscall.SIGTERM {
				// Claude Code 2.1.339: SIGTERM ends the run at once,
				// without a result, with status 143.
				return exitTerminated
			}
			// SIGINT ends the turn cleanly, as Claude Code's print mode
			// does: the interruption, an error_during_execution result
			// ("Execution error" in text), status 0.
			r.interrupted(s, turn.ID, finish)
			return exitOK
		case m := <-msgs:
			ev, ok := m.(daemonlink.EventsMsg)
			if !ok {
				continue
			}
			evs := ev.Events
			for i := 0; ; i++ {
				// The live events that came while a request's line waits
				// for a stored event (sdkHoldRequest) follow that line.
				if len(parked) > 0 && !held() {
					evs = slices.Insert(slices.Clone(evs), i, parked...)
					parked = nil
				}
				if i >= len(evs) {
					break
				}
				e := evs[i]
				if id := followsCall(e, turn.ID); id != "" && afterCall == "" && !hasToolResult(s, id) {
					afterCall = id
				}
				if e.Sequence <= 0 && held() {
					parked = append(parked, e)
					continue
				}
				if e.Sequence > 0 && e.Sequence <= setupTo {
					if r.cc != nil && setupHookEvent(e) {
						r.ccHook(e)
					}
					continue
				}
				if ch := s.Apply(e); ch.Duplicate && shared && e.Sequence > seenBefore && backgroundEvent(e.Type) {
					// Behind the snapshot, and not read by an earlier
					// run of the stream: the snapshot does not tell
					// what it did to the background work.
					s.ApplyEphemeral(e)
				}
				r.sdk.seen(e.Sequence)
				if e.Sequence >= replayTo {
					replayTo = 0
				}
				if behind && endsTurn(e, turn.ID) {
					behind, replayTo = false, 0
				}
				r.sdkEvent(e, turn.ID)
				gf.event(e)
				if gf.follows() && !wait.active {
					// A continuation of the goal /goal set becomes the
					// run's turn (Claude Code's Stop hook feedback), before
					// its first event is written.
					if t := s.Turn(turn.ID); t != nil && t.Status == state.TurnCompleted {
						if next := gf.next(s, done, turn.ID); next != nil {
							done[turn.ID] = true
							if r.cc != nil {
								r.cc.goalTurns++
								r.cc.chain = append(r.cc.chain, turn.ID)
							}
							if r.maxTurns > 0 && float64(calls+1) > r.maxTurns {
								// Claude Code counts the continuation as a
								// turn of the run and stops at --max-turns;
								// the goal stays.
								_ = r.link.Cancel(context.Background(), r.sid, next.ID)
								sub, msg, reason := r.maxTurnsHit()
								r.limitText(msg)
								finish(sub, nil, reason)
								return exitError
							}
							if fb := gf.stop[turn.ID]; fb != nil && next.Metadata["stop_hook_after_turn"] == turn.ID {
								delete(gf.stop, turn.ID)
								r.ccStopFeedback(fb)
							}
							turn = *next
							r.sdk.setTurn(turn.ID)
							if r.cc != nil && next.Metadata["trigger"] == "goal_continue" {
								r.ccGoalFeedback(gf.condition, gf.reason)
							}
						}
					}
				}
				wait.noteMCP(e)
				wait.owed.note(s, e)
				if !bgStarted && startsBackground(s, e) {
					bgStarted = true
				}
				if bgStarted && r.cc != nil {
					r.cc.bgEver = true
				}
				if r.cc != nil && backgroundEvent(e.Type) && !r.sdk.endedByRewind(processOf(e)) {
					r.cc.bgSeen = time.Now()
				}
				if wait.active {
					wait.activity()
					if next := s.ActiveTurn(); next != nil && r.sdk.carries(next.ID) && (!r.sdk.isBehind() || startedTurn(e) == next.ID) {
						// A message of the SDK host that waited in the
						// daemon's queue: the run's next turn
						// (headless_sdk_fold.go), followed by the turn loop.
						// While it waits behind another turn (waitBehind),
						// that one's events come first, though the snapshot
						// may show the message's turn already.
						if wait.ticker != nil {
							wait.ticker.Stop()
						}
						return exitOK
					}
					if next := s.ActiveTurn(); next != nil && !done[next.ID] && !r.idle {
						// The notification turn: the run's next turn,
						// with its own init and result.
						adopt(*next)
					}
					if id := startedTurn(e); r.idle && id != "" && !done[id] {
						// The same in an idle run, which reads the
						// events since the last turn again: the turn is
						// taken where its start is read, not where the
						// state (which may be ahead) shows it, so that
						// its init follows the lines before it.
						if next := s.Turn(id); next != nil {
							// A result lists the calls refused since its
							// turn began: what a background agent was
							// refused between two turns is in neither
							// result (Claude Code 2.1.358, live, parity
							// run oddrefuse/sub-sdkset: four refusals
							// before the first result, which lists
							// them, one after it, and none in the
							// notification's result).
							r.cc.subDenials = nil
							adopt(*next)
							r.sdk.setTurn(id)
							behind = e.Sequence <= snap.Cursor
						}
					}
				}
				if r.sxhEvents && r.format == formatStreamJSON {
					r.streamEvents([]state.Event{e})
				}
				// A finished subagent's messages come before its
				// task_updated and task_notification, as in Claude Code.
				forwardFirst := r.format == formatStreamJSON && e.Type == "subagent.completed"
				if forwardFirst {
					r.forwardSubagent(ctx, s, e, subCalls)
				}
				r.modelRequested(e)
				r.ccEvent(s, e, turn.ID)
				if msg := promptToolMissing(r.promptTool, e); msg != "" {
					// Claude Code ends the run when the permission prompt
					// tool it was given does not exist.
					_ = r.link.Cancel(context.Background(), r.sid, turn.ID)
					fmt.Fprintln(r.errw, msg)
					return exitError
				}
				if e.Type == "hook.executed" {
					if r.hookWarned == nil {
						r.hookWarned = map[string]bool{}
					}
					if msg := managedHookWarning(e, r.hookWarned); msg != "" {
						fmt.Fprintln(r.errw, msg)
					}
				}
				if msg := modStderrLine(e); msg != "" {
					fmt.Fprintln(r.errw, msg)
				}
				if e.Type == "session.transcript_health" {
					r.sayUnsaved(e.Payload)
				}
				if e.Type == "provider.key_helper_failed" {
					r.sayKeyHelperFailed(e)
				}
				if e.Type == "agent.budget_halt" {
					// Claude Code's stderr line: "Budget limit reached ($X
					// of $Y); stopping background agents."
					var p struct {
						Message string `json:"message"`
					}
					if e.Decode(&p) == nil && p.Message != "" {
						fmt.Fprintln(r.errw, p.Message)
					}
				}
				if r.format == formatStreamJSON && (e.Type == "subagent.started" || e.Type == "subagent.completed") {
					var p struct {
						Child string `json:"child_session_id"`
					}
					if r.forwardSub && e.Decode(&p) == nil && p.Child != "" {
						running[p.Child] = e.Type == "subagent.started"
					}
					if !forwardFirst {
						r.forwardSubagent(ctx, s, e, subCalls)
					}
				}
				if sub, msg, reason := r.limitHit(ctx, e, turn.ID, turn.Metadata[metaMaxTurns] != "", &calls, &cost, before); sub != "" && limit == nil {
					_ = r.link.Cancel(context.Background(), r.sid, turn.ID)
					limit = &limitStop{sub: sub, msg: msg, reason: reason}
				}
			}
			if limit != nil {
				// The results of the calls that ran may still be on their
				// way (model.requesting is not a stored event and can
				// arrive before them): the run ends when they are written,
				// or with the cancelled turn.
				t := s.Turn(turn.ID)
				if r.cc == nil || int(r.cc.toolResults) >= len(r.cc.mainCalls) || t == nil || state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted {
					r.limitText(limit.msg)
					finish(limit.sub, nil, limit.reason)
					return exitError
				}
				continue
			}
			if wait.active {
				if wait.over(s, done) {
					return wait.end(r, s)
				}
				continue
			}
			if replayTo > 0 {
				continue // more of the turn's events are on their way
			}
			var pending []headlessApproval
			for _, a := range s.PendingApprovals() {
				if a.TurnID != turn.ID {
					continue
				}
				subject := a.Tool
				if call := s.ToolCallItem(a.CallID); call != nil {
					_, name, args := call.ToolCall()
					subject = linear.ToolTitle(name, args)
				}
				pending = append(pending, headlessApproval{ApprovalID: a.ID, Tool: a.Tool, Subject: subject, Reason: a.Reason})
			}
			if len(pending) > 0 && r.promptTool {
				continue // the permission prompt tool answers them
			}
			if r.sdk != nil && r.sdk.stdio {
				// --permission-prompt-tool stdio: the SDK host answers
				// each prompt, question and plan approval (can_use_tool).
				r.sdk.askInteractions(ctx, s, turn.ID)
				if len(pending) > 0 {
					r.sdk.askPending(ctx, s, turn.ID)
					continue
				}
			}
			if len(pending) > 0 && r.denyPrompts {
				// Nobody answers: anything that would prompt is denied
				// (a daemon with permissions.denyInsteadOfPrompting
				// never gets this far).
				for _, a := range pending {
					if denied[a.ApprovalID] {
						continue
					}
					denied[a.ApprovalID] = true
					note := "sxh requested permissions to use " + a.Tool + ", but you haven't granted it yet."
					if a.Reason == sandboxOverrideReason || strings.HasPrefix(a.Reason, sandboxOverrideReason+"\n") {
						// Claude Code 2.1.351: a call that sets
						// dangerouslyDisableSandbox is refused in its
						// decision reason's words (the prompt's explainer,
						// on the lines after it, is for a person).
						note = sandboxOverrideReason
					}
					if _, err := r.link.Decide(ctx, a.ApprovalID, daemonlink.Decision{Note: note}); err != nil {
						fmt.Fprintln(r.errw, "sxh: deny:", err)
					}
				}
				continue
			}
			if len(pending) > 0 {
				fmt.Fprintf(r.errw, "sxh: approval needed: %s\napprove it with: sxh --resume %s\n", term.Sanitize(pending[0].Subject, term.Inline), r.sid)
				finish("error_approval_needed", pending, "")
				return exitNeedsApprov
			}
			t := s.Turn(turn.ID)
			if t == nil || !(state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
				continue
			}
			if behind {
				continue // its last events are on their way
			}
			if t.Status == state.TurnCompleted && anyTrue(running) {
				// --forward-subagent-text: the subagents run in the
				// background; their text is written when they complete,
				// before the result.
				continue
			}
			if msg := promptToolGone(t); msg != "" {
				// Claude Code ends the run with the error alone and
				// status 1: no result is written.
				fmt.Fprintln(r.errw, msg)
				return exitError
			}
			if endedAtLimit(t) {
				// The daemon ended the turn in place of the request after
				// the last allowed one; the calls' results are written.
				sub, msg, reason := r.maxTurnsHit()
				r.limitText(msg)
				finish(sub, nil, reason)
				return exitError
			}
			if compacting {
				return r.compactDone(ctx, s, t, compactArgs, start, before)
			}
			if t.Status == state.TurnCompleted && (gf.waiting(s) || gf.stopWaiting(turn.ID)) {
				// The goal's evaluation decides: a continuation becomes
				// the run's turn (above); a met or ended goal ends the
				// run with this turn.
				continue
			}
			switch t.Status {
			case state.TurnCompleted:
				if !structured {
					if results > 0 {
						fmt.Fprintln(r.out) // Claude Code: a blank line between the results
					}
					r.printReply(s, turn.ID)
				}
				finish("success", nil, "")
				results++
				if unchecked != "" {
					if r.format != formatStreamJSON {
						fmt.Fprintln(r.errw, "Error: "+unchecked)
					}
					return exitError
				}
				if !r.waitBackground {
					return exitOK
				}
				done[turn.ID] = true
				// The SDK host's messages in the daemon's queue are the
				// turn loop's to follow, not this turn's to wait for.
				r.sdk.turnOver(done)
				if !bgStarted && !sessionBusy(s, done, time.Now()) {
					return wait.end(r, s) // nothing to wait for: no grace
				}
				wait.errw = r.errw
				wait.notice = waitNoticeOnStderr(r.format, isTerminal(r.errw), isTerminal(r.out))
				wait.start()
				if wait.over(s, done) {
					return wait.end(r, s)
				}
				continue
			case state.TurnFailed:
				// Claude Code 2.1.339 prints a failure as the result: a
				// provider failure's text (Claude Code's words, the raw
				// error stays in the structured result) on stdout, and
				// exits 1.
				if !structured {
					switch {
					case t.ErrorMessage != "":
						fmt.Fprintln(r.out, term.Sanitize(printModeErrorText(t.ErrorMessage), term.Prose))
					case t.Metadata["error_code"] == "structured_output":
						fmt.Fprintln(r.out, "Error: "+term.Sanitize(t.Error, term.Prose))
					default:
						fmt.Fprint(r.out, "Execution error")
						if t.Error != "" {
							fmt.Fprintln(r.errw, "sxh: turn failed:", term.Sanitize(t.Error, term.Inline))
						}
					}
				}
				finish("error_during_execution", nil, t.Error)
				if r.cc != nil {
					r.cc.lastFailed = true
				}
				return exitTurnFailed
			default:
				if h, text := promptHookOf(s, turn.ID); h != nil {
					r.promptHooked(text, finish)
					return exitOK
				}
				// Interrupted by another client.
				r.interrupted(s, turn.ID, finish)
				return exitOK
			}
		}
	}
}

// limitText writes the text of a run stopped by --max-turns or
// --max-budget-usd as Claude Code 2.1.351 does (live, captures/
// cc-2.1.351/r3-dmn/goal-p.txt): the text output is the error, on
// stdout and without a newline (as "Execution error"); json and
// stream-json have it in the result only.
func (r headlessRun) limitText(msg string) {
	if !r.structured() {
		fmt.Fprint(r.out, msg)
	}
}

// interrupted ends a run whose turn was interrupted as Claude Code
// 2.1.339 does: stream-json writes the "[Request interrupted by user]"
// user message, the result is error_during_execution with
// terminal_reason aborted_streaming, and text prints "Execution error"
// (without a newline).
func (r headlessRun) interrupted(s *state.Session, turnID string, finish func(string, []headlessApproval, string)) {
	if !r.structured() {
		fmt.Fprint(r.out, "Execution error")
		return
	}
	if r.cc != nil {
		r.cc.lastInterrupted = true
		// The interrupt's answer comes before the interruption's line.
		r.sdk.answerWaiting()
		r.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "text", "text": "[Request interrupted by user]"}}},
			"parent_tool_use_id": nil, "session_id": r.sid, "uuid": ccUUID(r.sid, turnID, "interrupted"), "timestamp": ccTime(time.Now())})
	}
	finish("error_interrupted", nil, "")
}

// printReply prints the turn's final answer (replyText) and a line
// end: an empty answer prints the line end alone (Claude Code 2.1.358,
// live: auto-empty-main after-tool, a turn whose last replies were
// empty prints "\n").
func (r headlessRun) printReply(s *state.Session, turnID string) {
	fmt.Fprintln(r.out, term.Sanitize(replyText(s, turnID), term.Prose))
}

// runStream runs --input-format stream-json: every line of in is a
// message, and each user message is a turn, in order (a prompt argument
// goes first). With --replay-user-messages each user message is written
// back on stdout, with the session id, before its turn.
func (r headlessRun) runStream(ctx context.Context, in io.Reader, first string, replay bool, sigs <-chan os.Signal) int {
	if r.sdk != nil {
		return r.runSDK(ctx, in, first, replay, sigs)
	}
	code := exitOK
	if first != "" {
		if code = r.run(ctx, first, sigs); code != exitOK {
			return code
		}
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	// CLAUDE_CODE_EXIT_AFTER_STOP_DELAY (milliseconds): the run ends when
	// no message follows a finished turn for that long (Claude Code's
	// SDK mode).
	idle, ran := exitAfterStopDelay(), first != ""
	lines := make(chan string)
	go func() {
		defer close(lines)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	for {
		var wait <-chan time.Time
		if idle > 0 && ran {
			t := time.NewTimer(idle)
			defer t.Stop()
			wait = t.C
		}
		var line string
		select {
		case l, ok := <-lines:
			if !ok {
				return code
			}
			line = strings.TrimSpace(l)
		case <-wait:
			return code
		}
		if line == "" {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			fmt.Fprintln(r.errw, streamLineError(line))
			return exitError
		}
		if msg["type"] != "user" {
			continue // control messages of Claude Code's SDK host: none in sxh
		}
		text, images := promptOf(msg["message"])
		if replay {
			msg["session_id"] = r.sid
			if _, ok := msg["parent_tool_use_id"]; !ok {
				msg["parent_tool_use_id"] = nil
			}
			if _, ok := msg["uuid"]; !ok {
				msg["uuid"] = ccUUID(r.sid, "replay", line)
			}
			msg["isReplay"] = true
			r.emitReplay(msg)
		}
		if text == "" {
			continue
		}
		turn := r
		turn.images = images
		if code = turn.run(ctx, text, sigs); code != exitOK {
			return code
		}
		ran = true
	}
}

// runSDK is runStream with Claude Code's SDK control protocol: stdin
// is read while turns run, so control requests (interrupt,
// set_permission_mode, ...) are answered at once, user messages queue
// behind the running turn, and the turn's permission prompts and hooks
// can ask the host (headless_sdk.go).
func (r headlessRun) runSDK(ctx context.Context, in io.Reader, first string, replay bool, sigs <-chan os.Signal) int {
	code := exitOK
	c := r.sdk
	c.replay = replay
	r.followBG = r.format == formatStreamJSON && r.cc != nil
	go c.read(ctx, in, func(in io.Reader) lineScanner {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
		return sc
	})
	if first != "" {
		c.mu.Lock()
		c.running = &sdkUser{}
		c.mu.Unlock()
		code = r.run(ctx, first, sigs)
		c.done("completed")
		if code != exitOK {
			return code
		}
		if code = r.followIdle(ctx, sigs); code != exitOK {
			return code
		}
	}
	idle, ran := exitAfterStopDelay(), first != ""
	wctx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go c.watchScheduled(wctx)
	// What still waits in the daemon's queue when the run ends does not
	// run without it.
	defer c.dropQueued(context.WithoutCancel(ctx))
	for {
		var wait <-chan time.Time
		if idle > 0 && ran {
			t := time.NewTimer(idle)
			defer t.Stop()
			wait = t.C
		}
		u, ok, _ := c.next(wait)
		if !ok {
			c.mu.Lock()
			if c.ended {
				code = c.exitCode
			} else if code == exitOK && ran && r.sdkInterrupted() {
				// Claude Code 2.1.351 ends with status 1 when the last
				// turn was interrupted (its result an
				// error_during_execution; parity scenario sdk/idle).
				code = exitError
			}
			c.mu.Unlock()
			return code
		}
		if u.adopt != "" {
			// A scheduled fire the daemon started: its own command
			// uuid, started with its wakeup_source, no queued.
			c.lifecycleWith(u.uuid, "started", map[string]any{"wakeup_source": u.wakeup})
			if r.cc != nil {
				r.cc.initDone = false
			}
			code = r.run(ctx, "", sigs)
			c.done(map[bool]string{true: "cancelled", false: "completed"}[r.sdkInterrupted()])
			if code != exitOK {
				return code
			}
			if code = r.followIdle(ctx, sigs); code != exitOK {
				return code
			}
			ran = true
			continue
		}
		msg := u.msg
		text := u.text
		if replay && msg != nil && !u.begun {
			r.emitReplay(c.replayOf(u))
		}
		if text == "" {
			c.done("completed")
			continue
		}
		if u.turnID != "" {
			// The daemon's queue carried it: the run follows its turn
			// (headless_sdk_fold.go).
			text = ""
		}
		c.waitSDKMCP(ctx) // the host's servers have listed their tools
		if !u.begun {
			c.lifecycle(u.uuid, "started")
		}
		if r.cc != nil {
			// Claude Code 2.1.351 writes an init before each turn of a
			// stream-json input (probe3).
			r.cc.initDone = false
		}
		turn := r
		turn.images = u.images
		code = turn.run(ctx, text, sigs)
		if code == exitBehind {
			// Another turn began first (waitBehind): its lines come
			// first, then this message is taken again.
			if code = r.followIdle(ctx, sigs); code != exitOK {
				return code
			}
			continue
		}
		// Claude Code 2.1.353 ends the command of a turn that failed
		// (an API error as its result) as cancelled, with idle, and
		// goes on with the next message; the run's status is the last
		// turn's (probes errs and long, 2026-12-21). sxh said
		// completed and ended the run.
		failed := r.cc != nil && r.cc.lastFailed
		c.done(map[bool]string{true: "cancelled", false: "completed"}[r.sdkInterrupted() || failed])
		if code != exitOK && !failed {
			return code
		}
		if idle := r.followIdle(ctx, sigs); idle != exitOK {
			return idle
		}
		ran = true
	}
}

// sdkInterrupted reports whether the last turn was interrupted.
func (r headlessRun) sdkInterrupted() bool {
	return r.cc != nil && r.cc.lastInterrupted
}

// exitAfterStopDelay reads CLAUDE_CODE_EXIT_AFTER_STOP_DELAY.
func exitAfterStopDelay() time.Duration {
	v, _ := envx.Lookup("CLAUDE_CODE_EXIT_AFTER_STOP_DELAY")
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
		return time.Duration(n) * time.Millisecond
	}
	return 0
}

// userText is the text of a stream-json user message: its content, a
// string or a list of blocks whose text blocks are joined.
func userText(m any) string {
	mm, _ := m.(map[string]any)
	switch c := mm["content"].(type) {
	case string:
		return strings.TrimSpace(c)
	case []any:
		var parts []string
		for _, b := range c {
			if bm, ok := b.(map[string]any); ok && bm["type"] == "text" {
				if t, _ := bm["text"].(string); t != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}

// noContentText stands for a user message with empty content. Claude
// Code 2.1.352 fixed "-p --input-format stream-json failing with 'This
// model does not support assistant message prefill' when a user
// message with empty content followed a reply": 2.1.353 runs a turn for
// such a message (content "" or []), whose request ends with a user
// message of this text, and a later --continue keeps it (probe empty,
// 2026-12-21). sxh ran no turn for it.
const noContentText = "(no content)"

// userPrompt is userText, with noContentText for a message whose
// content is empty: no text, and no block of another kind (a message
// of images only is not empty).
func userPrompt(m any) string {
	if t := userText(m); t != "" {
		return t
	}
	mm, ok := m.(map[string]any)
	if !ok {
		return ""
	}
	switch c := mm["content"].(type) {
	case string:
		return noContentText
	case []any:
		for _, b := range c {
			if bm, ok := b.(map[string]any); !ok || bm["type"] != "text" {
				return ""
			}
		}
		return noContentText
	}
	return ""
}

// anyTrue reports whether a set has a true entry.
func anyTrue(m map[string]bool) bool {
	for _, v := range m {
		if v {
			return true
		}
	}
	return false
}

// bgWaitGrace is how long the run waits, once nothing of the session
// runs, for the notification turn of the last background task when it
// has not seen it yet (headless_owed.go).
var bgWaitGrace = 2 * time.Second

// bgWait is the run's wait for its session's background work after a
// completed turn.
type bgWait struct {
	active bool
	quiet  time.Time // since when nothing runs (zero: something runs)
	// since is when the wait began, idle when the session last did
	// something (an event): the wait ends after bgWaitCeiling idle.
	since, idle time.Time
	// notice: the wait is announced on stderr (waitNoticeOnStderr);
	// announced holds the work already named, so the line is written
	// again only when new work appears (Claude Code's announcedWork).
	notice    bool
	announced map[string]bool
	errw      io.Writer
	ticker    *time.Ticker
	tick      <-chan time.Time
	// mcp are the MCP calls moved to the background that still run, by
	// task id ("<server>/<tool>"): Claude Code 2.1.353's -p waits for
	// them and runs the turn of their notification (capture
	// cc-2.1.353/mcp-autobg-print).
	mcp map[string]string
	// owed: the ended work whose notification is still to come
	// (headless_owed.go).
	owed *owedNotices
}

// noteMCP follows the MCP tasks of the session (mcp.task_started,
// mcp.task_ended).
func (w *bgWait) noteMCP(e state.Event) {
	var p struct {
		TaskID string `json:"task_id"`
		Server string `json:"server"`
		Tool   string `json:"tool"`
	}
	switch e.Type {
	case "mcp.task_started":
		if e.Decode(&p) == nil && p.TaskID != "" {
			if w.mcp == nil {
				w.mcp = map[string]string{}
			}
			w.mcp[p.TaskID] = p.Server + "/" + p.Tool
		}
	case "mcp.task_ended":
		if e.Decode(&p) == nil {
			delete(w.mcp, p.TaskID)
		}
	}
}

// bgWaitCeiling is Claude Code's idle ceiling on the wait
// (CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS, default 10 minutes; 0: none).
func bgWaitCeiling() time.Duration {
	if v, ok := envx.Lookup("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			return time.Duration(n) * time.Millisecond
		}
	}
	return 10 * time.Minute
}

// bgWaitNoticeAfter is when Claude Code says it waits (on a terminal).
var bgWaitNoticeAfter = 5 * time.Second

// bgDeadlineGrace is how long past a background command's own time
// limit the ceiling still leaves it alone (Claude Code 2.1.337 RD():
// `deadlineAt + 5000 > now`), bgWakeupWindow how long past its due time
// a scheduled wakeup is still waited for (Claude Code's 120000 ms).
const (
	bgDeadlineGrace = 5 * time.Second
	bgWakeupWindow  = 2 * time.Minute
)

// waitNoticeOnStderr is Claude Code's condition for the wait line
// (2.1.337 lm({outputFormat, stderrIsTerminal, stdoutIsTerminal})):
// stderr is a terminal, and not json or stream-json output with stdout
// a terminal too.
func waitNoticeOnStderr(format string, stderrTTY, stdoutTTY bool) bool {
	return stderrTTY && !((format == formatJSON || format == formatStreamJSON) && stdoutTTY)
}

// bgItem is one piece of background work the run waits for.
type bgItem struct{ id, kind, desc string }

// bgWork lists what the run waits for, in Claude Code's words for the
// task kinds (2.1.337: local_bash "shell", a monitor "monitor",
// local_agent "subagent", local_workflow "workflow"), and whether a loop's wakeup is pending
// ("scheduled wakeup": one due no more than bgWakeupWindow ago).
func (w *bgWait) bgWork(s *state.Session, now time.Time) (items []bgItem, wakeups []string) {
	b := s.Background()
	for _, p := range b.Processes() {
		if p.Running() && b.MonitorOfProcess(p.ID) == nil {
			items = append(items, bgItem{p.ID, "shell", firstOf(p.Name, p.Command)})
		}
	}
	for _, m := range b.Monitors() {
		if m.Active() {
			items = append(items, bgItem{m.ID, "monitor", firstOf(m.Description, m.Command)})
		}
	}
	for _, a := range s.Agents().All() {
		if a.Live() {
			items = append(items, bgItem{a.ChildID, "subagent", a.Description})
		}
	}
	for _, wf := range s.Workflows() {
		if wf.Running() {
			items = append(items, bgItem{wf.TaskID, "workflow", firstOf(wf.Description, wf.Name)})
		}
	}
	ids := make([]string, 0, len(w.mcp))
	for id := range w.mcp {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		items = append(items, bgItem{id, "MCP task", w.mcp[id]})
	}
	for _, sc := range b.Schedules() {
		if !sc.Live() || !sc.Enabled || sc.Kind != "once" || sc.CreatedBy != "agent" {
			continue
		}
		due := w.since
		if sc.NextRunAt != nil && sc.NextRunAt.After(due) {
			due = *sc.NextRunAt
		}
		if !now.After(due.Add(bgWakeupWindow)) {
			wakeups = append(wakeups, "wakeup:"+sc.ID)
		}
	}
	return items, wakeups
}

// bgWaitLine is Claude Code's wait line (2.1.337 announceLongWait):
// `Waiting for background work to finish (shell "npm test", subagent
// "Review"). Press Ctrl+C to exit now.`; each description is cut to 60.
func bgWaitLine(items []bgItem, wakeup bool) string {
	var parts []string
	for _, it := range items {
		d := term.Truncate(strings.Join(strings.Fields(term.Sanitize(it.desc, term.Inline)), " "), 60)
		if d != "" {
			parts = append(parts, it.kind+` "`+d+`"`)
		} else {
			parts = append(parts, it.kind)
		}
	}
	if wakeup {
		parts = append(parts, "scheduled wakeup")
	}
	line := "Waiting for background work to finish"
	if len(parts) > 0 {
		line += " (" + strings.Join(parts, ", ") + ")"
	}
	return line + ". Press Ctrl+C to exit now."
}

// announce writes the wait line once the wait lasted bgWaitNoticeAfter,
// and again whenever work not yet named appears.
func (w *bgWait) announce(items []bgItem, wakeups []string) {
	if !w.notice || w.errw == nil || time.Since(w.since) < bgWaitNoticeAfter {
		return
	}
	ids := append([]string(nil), wakeups...)
	for _, it := range items {
		ids = append(ids, it.id)
	}
	fresh := false
	for _, id := range ids {
		if !w.announced[id] {
			fresh = true
		}
	}
	if !fresh {
		return
	}
	if w.announced == nil {
		w.announced = map[string]bool{}
	}
	for _, id := range ids {
		w.announced[id] = true
	}
	fmt.Fprintf(w.errw, "\n%s\n", bgWaitLine(items, len(wakeups) > 0))
}

// activity restarts the idle ceiling (the session did something).
func (w *bgWait) activity() { w.idle = time.Now() }

func (w *bgWait) start() {
	w.active, w.quiet = true, time.Time{}
	w.since, w.idle = time.Now(), time.Now()
	if w.ticker == nil {
		w.ticker = time.NewTicker(bgWaitGrace / 4)
		w.tick = w.ticker.C
	}
}

// withinDeadline reports a background command still inside the time
// limit its call asked for (the Bash call's `timeout`, which sxh-daemon
// honours as the command's background limit): the ceiling does not end
// the wait for it (Claude Code 2.1.346: a command with a `timeout` over
// 10 minutes is no longer stopped early in -p).
func withinDeadline(s *state.Session, now time.Time) bool {
	for _, p := range s.Background().Processes() {
		if !p.Running() || p.CallID == "" || p.StartedAt.IsZero() {
			continue
		}
		call := s.ToolCallItem(p.CallID)
		if call == nil {
			continue
		}
		_, _, args := call.ToolCall()
		var in struct {
			Timeout float64 `json:"timeout"`
		}
		if json.Unmarshal(args, &in) != nil || in.Timeout <= 0 {
			continue
		}
		limit := time.Duration(in.Timeout) * time.Millisecond
		if p.StartedAt.Add(limit + bgDeadlineGrace).After(now) {
			return true
		}
	}
	return false
}

// over reports whether the wait is over: no background agent, command
// or workflow of the session runs, no turn of it is queued or running, no wakeup of
// a loop is due, and that has lasted bgWaitGrace, or no notification of
// ended work is still to come.
func (w *bgWait) over(s *state.Session, done map[string]bool) bool {
	if !w.active {
		return false
	}
	now := time.Now()
	items, wakeups := w.bgWork(s, now)
	if c := bgWaitCeiling(); c > 0 && now.Sub(w.idle) >= c && len(wakeups) == 0 && !withinDeadline(s, now) {
		// Idle too long: what runs keeps running in sxh-daemon. Not
		// while a wakeup is pending, which starts another turn (Claude
		// Code 2.1.354, D354-35).
		return true
	}
	if len(items) > 0 || len(wakeups) > 0 || othersBusy(s, done) {
		w.announce(items, wakeups)
		w.quiet = time.Time{}
		return false
	}
	if w.owed.settled() {
		return true
	}
	if w.quiet.IsZero() {
		w.quiet = time.Now()
		return false
	}
	return time.Since(w.quiet) >= bgWaitGrace
}

// liveBackgroundAgent reports a subagent or a dynamic workflow of the
// session that still runs in the background (Claude Code 2.1.354 holds
// the result for a workflow too, captures/cc-2.1.354/print).
func liveBackgroundAgent(s *state.Session) bool {
	for _, a := range s.Agents().All() {
		if a.Live() && a.Background {
			return true
		}
	}
	return s.RunningWorkflows() > 0
}

// othersBusy reports a running process (the command a monitor watches
// included) or a turn of the session, not yet done by the run, that is
// queued, pending or running.
func othersBusy(s *state.Session, done map[string]bool) bool {
	for _, p := range s.Background().Processes() {
		if p.Running() {
			return true
		}
	}
	for _, t := range s.Turns() {
		if !done[t.ID] && (t.Status == state.TurnQueued || t.Status == state.TurnPending || state.IsActiveTurn(t.Status)) {
			return true
		}
	}
	return false
}

// sessionBusy reports anything the background wait would wait for at
// now: background work (bgWork) or othersBusy.
func sessionBusy(s *state.Session, done map[string]bool, now time.Time) bool {
	w := bgWait{since: now}
	items, wakeups := w.bgWork(s, now)
	return len(items) > 0 || len(wakeups) > 0 || othersBusy(s, done)
}

// startsBackground reports an event (already applied to s) that starts
// background work: a background command or monitor, a background or
// backgrounded subagent, a workflow, an MCP call moved to the
// background, or a schedule (a /loop wakeup). A foreground subagent
// does not count: it ends within its turn.
func startsBackground(s *state.Session, e state.Event) bool {
	switch e.Type {
	case "process.started", "monitor.started", "workflow.started", "mcp.task_started",
		"schedule.created", "subagent.backgrounded":
		return true
	case "subagent.started":
		var p struct {
			Child string `json:"child_session_id"`
		}
		if e.Decode(&p) != nil {
			return true
		}
		a := s.Agents().Get(p.Child)
		return a == nil || a.Background
	}
	return false
}

// end ends the run after the wait: what still runs (a monitor) is
// noted on stderr; the exit status is the last result's (success).
func (w *bgWait) end(r headlessRun, s *state.Session) int {
	if w.ticker != nil {
		w.ticker.Stop()
	}
	if note := backgroundNote(s, r.sid); note != "" {
		fmt.Fprintln(r.errw, note)
	}
	return exitOK
}

// isTerminal reports whether w is a terminal.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// managedHookWarning is print mode's stderr line when a managed hook
// could not run, timed out or answered invalid JSON and the run goes on
// (Claude Code 2.1.348, D348-04; its text is not in the bundle's
// strings, so sxh words it). Each hook and failure is named once.
func managedHookWarning(e state.Event, seen map[string]bool) string {
	var p struct {
		Event       string `json:"event"`
		Command     string `json:"command"`
		Scope       string `json:"scope"`
		Blocked     bool   `json:"blocked"`
		TimedOut    bool   `json:"timed_out"`
		Failed      bool   `json:"failed"`
		InvalidJSON bool   `json:"invalid_json"`
		ExitCode    int    `json:"exit_code"`
	}
	if e.Decode(&p) != nil || p.Scope != "managed" || p.Blocked {
		return ""
	}
	var why string
	switch {
	case p.TimedOut:
		why = "timed out"
	case p.Failed, p.ExitCode == 126, p.ExitCode == 127:
		// 126 and 127: the shell found no command it could run.
		why = "could not run"
	case p.InvalidJSON:
		why = "returned invalid JSON"
	default:
		return ""
	}
	key := p.Event + "\x00" + p.Command + "\x00" + why
	if seen[key] {
		return ""
	}
	seen[key] = true
	return fmt.Sprintf("Warning: a managed %s hook (%s) %s; continuing without it.", p.Event, p.Command, why)
}

// printSelection is the session choice of a print run. --fork-session
// forks the -c/-r session as it does interactively (it was left out
// here, so "sxh -p -r <id> --fork-session" went on in the original
// session; found by the D349-12/D349-24 probes of 2026-12-17).
func printSelection(o *options, workspace string, gate func(daemonlink.Gate) bool) selection {
	return selection{cont: o.cont, resume: o.resume.set, id: o.resume.val, name: o.name, workspace: workspace,
		worktree: o.worktree.set, worktreeName: o.worktree.val, gate: gate, fork: o.forkSession, sessionID: o.sessionID,
		print:       true, // -c with nothing to continue starts a session; --resume's errors (OWN-122)
		untrustedOK: true} // -p shows no trust dialog (LAUNCH-07)
}

// unknownAgentFlag is Claude Code 2.1.358's refusal of --agent with a
// name the session has no agent of, under -p and in the terminal (live,
// parity run oddcli/agent-missing; exit 1, nothing is sent). "" when the agent
// exists, none was asked for, or the daemon cannot list them.
func unknownAgentFlag(ctx context.Context, link daemonlink.Link, sid, agent string) string {
	if agent == "" {
		return ""
	}
	var defs struct {
		Definitions []struct {
			Name string `json:"name"`
		} `json:"definitions"`
	}
	if link.Call(ctx, "agent.definitions.list", map[string]any{"session_id": sid}, &defs) != nil || len(defs.Definitions) == 0 {
		return ""
	}
	names := make([]string, 0, len(defs.Definitions))
	for _, d := range defs.Definitions {
		if d.Name == agent {
			return ""
		}
		names = append(names, d.Name)
	}
	return "--agent '" + agent + "' not found. Available agents: " + strings.Join(names, ", ")
}

// limitStop is the result of a run that a limit stopped.
type limitStop struct{ sub, msg, reason string }

// warnUnpricedBudget says once, on stderr, that --max-budget-usd cannot
// be enforced when a call of the run (the main loop's, a subagent's or
// a fallback model's) has no configured price: sxh ships no prices
// (owner decision), so such calls cost $0 to the limit, which would
// then do nothing without a word. stdout is not touched.
func (r headlessRun) warnUnpricedBudget(ctx context.Context, before *client.SessionUsage) {
	if r.budgetWarned == nil || *r.budgetWarned || r.errw == nil {
		return
	}
	after := r.usageSnap(ctx)
	if after == nil {
		return
	}
	if msg := unpricedBudgetWarning(after, before); msg != "" {
		*r.budgetWarned = true
		fmt.Fprintln(r.errw, msg)
	}
}

// unpricedBudgetWarning is that line ("" when every call since before
// was priced).
func unpricedBudgetWarning(after, before *client.SessionUsage) string {
	was := map[string]int64{}
	if before != nil {
		for _, m := range before.ByModel {
			was[m.Provider+"/"+m.Model] = m.UnpricedRequests
		}
	}
	var names []string
	provider := "<name>"
	for _, m := range after.ByModel {
		if m.UnpricedRequests > was[m.Provider+"/"+m.Model] {
			names = append(names, m.Model)
			if m.Provider != "" {
				provider = m.Provider
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return "Warning: --max-budget-usd cannot be enforced: no price is configured for " + strings.Join(names, ", ") +
		", so its calls count as $0 and the limit may never be reached. Set the price in the settings (providers." + provider +
		".models[].pricing, or the managed modelPricing)."
}

// sessionEnd tells the daemon that the run's process ends: the
// session's SessionEnd hooks run (reason "other") when no client stays
// attached, and the line of each one that failed goes to stderr, as
// Claude Code 2.1.358 writes it (live, parity run oddhooks/end-exit2).
func sessionEnd(link daemonlink.Link, caps daemonlink.Capabilities, sid string, errw io.Writer) {
	if !caps.Features["session_detach_end_hooks"] {
		return
	}
	var res struct {
		Errors []string `json:"session_end_errors"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	if link.Call(ctx, "session.detach", map[string]any{"session_id": sid, "reason": "other", "session_end": true}, &res) != nil {
		return
	}
	for _, line := range res.Errors {
		fmt.Fprintln(errw, line)
	}
}

// followsCall is the id of the call whose result comes before live event
// e of the turn, "" for none: the daemon's live events are not ordered
// against its stored ones, and the lines of a compaction could overtake
// the tool result they follow (docs/protocol/history.md, after_call_id).
func followsCall(e state.Event, turnID string) string {
	if e.Type != "session.compacting" {
		return ""
	}
	var p struct {
		TurnID string `json:"turn_id"`
		After  string `json:"after_call_id"`
	}
	if e.Sequence > 0 || e.Decode(&p) != nil || p.TurnID != turnID {
		return ""
	}
	return p.After
}

// hasToolResult reports whether the result of call id has been read.
func hasToolResult(s *state.Session, id string) bool {
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == state.ItemToolResult {
			if call, _, _ := items[i].ToolResult(); call == id {
				return true
			}
		}
	}
	return false
}

// endsTurn reports whether e is the end of the turn (turn.completed also
// reports a turn that waits, with another status).
func endsTurn(e state.Event, turnID string) bool {
	switch e.Type {
	case "turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted":
	default:
		return false
	}
	var p struct {
		TurnID string `json:"turn_id"`
		Status string `json:"status"`
	}
	if e.Decode(&p) != nil || p.TurnID != turnID {
		return false
	}
	return e.Type != "turn.completed" || p.Status == "" || state.IsTerminalTurn(p.Status) || p.Status == state.TurnInterrupted
}
