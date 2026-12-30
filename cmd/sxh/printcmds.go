package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// Slash commands in print mode (`sxh -p "/name args"`), as Claude Code
// 2.1.339 runs them (captures in docs/cc-parity/captures/print-mode):
//
//   - a custom command or a skill expands and runs as a turn (a forked
//     skill runs in its subagent and its result is the answer);
//   - a local command runs and its output is the answer, without a model
//     call: result.num_turns 0, result.local_command, and a synthetic
//     assistant message in stream-json;
//   - a command that needs the terminal UI answers "/name isn't
//     available in this environment.";
//   - any other "/name" goes to the model as text.
//
// The commands run through the terminal UI's own table
// (app.RunPrintCommand); the ones whose terminal form is a dialog and
// that Claude Code answers with text in print mode are below.

// slashOutcome is what a "/name" prompt did.
type slashOutcome struct {
	// handled: text is the answer, and no turn runs.
	handled bool
	text    string
	// turn is the turn the command submitted (run it as the prompt's).
	turn *state.Turn
	// forkChild is the subagent session of a forked skill; its result is
	// text.
	forkChild string
	// compact: turn is /compact's compaction turn (compactDone ends
	// the run).
	compact bool
	// failed: a custom command or skill could not build its prompt (its
	// shell expansion failed or was not allowed); text is the reason.
	// Claude Code 2.1.346 (live): text and json exit 1, stream-json 0.
	failed bool
	// goal: turn is the first turn of the goal /goal set; the run goes
	// on through the goal's continuations until the goal is met or ends
	// (Claude Code's goal is a Stop hook of the one print run).
	goal string
}

// renderLink notes why sxh-daemon refused to build the prompt of a
// custom command or skill (commands.render, skills.run): Claude Code's
// `Shell command failed for pattern "<p>": <output>` or `Shell command
// permission check failed for pattern "<p>": <reason>`.
type renderLink struct {
	daemonlink.Link
	mu     sync.Mutex
	reason string
	// piped: the run's input came in on piped stdin; commands.render is
	// asked with piped_arguments, and pipedNotRun counts the shell
	// expansions it left unrun for that (Claude Code 2.1.348).
	piped       bool
	pipedNotRun int
	// ignored: the commands whose allowed-tools the session does not
	// apply (commands.render allowed_tools_ignored), "/name (source)".
	ignored []string
	// ignoredPersonal: the same for the person's own commands under
	// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (reason personal_config).
	ignoredPersonal []string
	// raw: the output format is text or json, where a review's findings
	// are not formatted.
	raw bool
}

func (l *renderLink) Call(ctx context.Context, method string, params, out any) error {
	if p, ok := params.(map[string]any); ok && l.piped && method == "commands.render" {
		q := make(map[string]any, len(p)+1)
		for k, v := range p {
			q[k] = v
		}
		q["piped_arguments"] = true
		params = q
		var raw json.RawMessage
		err := l.Link.Call(ctx, method, params, &raw)
		if err == nil {
			var n struct {
				PipedNotRun int `json:"piped_not_run"`
			}
			if json.Unmarshal(raw, &n) == nil && n.PipedNotRun > 0 {
				l.mu.Lock()
				l.pipedNotRun += n.PipedNotRun
				l.mu.Unlock()
			}
			l.noteIgnored(raw)
			if out != nil && len(raw) > 0 {
				err = json.Unmarshal(raw, out)
			}
			return err
		}
		l.mu.Lock()
		l.reason = renderFailure(err)
		l.mu.Unlock()
		return err
	}
	if p, ok := params.(map[string]any); ok && l.raw && method == "skills.run" {
		q := maps.Clone(p)
		q["raw"] = true
		params = q
	}
	if method == "commands.render" {
		var raw json.RawMessage
		err := l.Link.Call(ctx, method, params, &raw)
		if err != nil {
			l.mu.Lock()
			l.reason = renderFailure(err)
			l.mu.Unlock()
			return err
		}
		l.noteIgnored(raw)
		if out != nil && len(raw) > 0 {
			return json.Unmarshal(raw, out)
		}
		return nil
	}
	err := l.Link.Call(ctx, method, params, out)
	if err != nil && (method == "commands.render" || method == "skills.run") {
		l.mu.Lock()
		l.reason = renderFailure(err)
		l.mu.Unlock()
	}
	return err
}

// noteIgnored keeps the commands of a commands.render result (and of
// the ones stacked after it) whose allowed-tools are not applied.
func (l *renderLink) noteIgnored(raw json.RawMessage) {
	type ignored struct {
		Ignored *struct {
			From   string `json:"from"`
			Reason string `json:"reason"`
		} `json:"allowed_tools_ignored"`
	}
	var r struct {
		ignored
		Stacked []ignored `json:"stacked"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range append([]ignored{r.ignored}, r.Stacked...) {
		if c.Ignored == nil || c.Ignored.From == "" {
			continue
		}
		switch c.Ignored.Reason {
		case "managed_rules_only":
			if !slices.Contains(l.ignored, c.Ignored.From) {
				l.ignored = append(l.ignored, c.Ignored.From)
			}
		case "personal_config":
			if !slices.Contains(l.ignoredPersonal, c.Ignored.From) {
				l.ignoredPersonal = append(l.ignoredPersonal, c.Ignored.From)
			}
		}
	}
}

// personalToolsIgnoredWarning is Claude Code 2.1.337's stderr line for
// a command of the person's own files under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (`Khs`, reason personal_config).
func personalToolsIgnoredWarning(from string) string {
	return "allowed-tools from " + from + " ignored: this session doesn't let your own skills and commands pre-approve tools (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG), so their tool calls are checked like any other call, and their inline shell commands run only if this session's permission rules already allow them."
}

// allowedToolsIgnoredWarning is what Claude Code 2.1.337 prints on
// stderr in print mode with text output (`Khs`), u being "/name
// (source)".
func allowedToolsIgnoredWarning(from string) string {
	return "allowed-tools from " + from + " ignored: your organization restricts permission rules to managed settings (allowManagedPermissionRulesOnly). Ask an admin to add the rules it needs to managed settings."
}

func (l *renderLink) failure() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reason
}

// renderFailure is the daemon's reason for a refused render: the
// error's message, or the text its data carries.
func renderFailure(err error) string {
	var re *daemonlink.RPCError
	if !errors.As(err, &re) {
		return err.Error()
	}
	shell := func(t string) (string, bool) {
		if i := strings.Index(t, "Shell command "); i >= 0 {
			return t[i:], true
		}
		return "", false
	}
	for _, v := range []any{re.Data, re.Message} {
		switch d := v.(type) {
		case string:
			if t, ok := shell(d); ok {
				return t
			}
		case map[string]any:
			for _, k := range []string{"message", "detail", "error", "reason"} {
				if s, _ := d[k].(string); s != "" {
					if t, ok := shell(s); ok {
						return t
					}
				}
			}
		}
	}
	if d, ok := re.Data.(string); ok && strings.TrimSpace(d) != "" {
		return strings.TrimPrefix(d, re.Message+": ")
	}
	if re.Message != "" {
		return re.Message
	}
	return err.Error()
}

// slashLine splits a prompt that is a slash command: "/name args". A
// path ("/tmp/x") is not one.
func slashLine(prompt string) (name, args string, ok bool) {
	if !strings.HasPrefix(prompt, "/") {
		return "", "", false
	}
	rest := prompt[1:]
	name, args, _ = strings.Cut(rest, " ")
	if i := strings.IndexAny(name, "\n\t"); i >= 0 {
		name, args = name[:i], strings.TrimSpace(rest[i:])
	}
	if name == "" || strings.Contains(name, "/") {
		return "", "", false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == ':', r == '.':
		default:
			return "", "", false
		}
	}
	return name, strings.TrimSpace(args), true
}

// printLocal are the commands print mode answers itself, in the order
// of Claude Code's init slash_commands.
var printLocal = map[string]func(r headlessRun, ctx context.Context, args string) (string, bool){
	"model":        headlessRun.printModel,
	"effort":       headlessRun.printEffort,
	"mcp":          headlessRun.printMCP,
	"output-style": headlessRun.printOutputStyle,
	"usage":        headlessRun.printUsage,
	"cost":         headlessRun.printUsage,
	"fast":         headlessRun.printFast,
	"clear":        headlessRun.printNothing,
	"reset":        headlessRun.printNothing,
	"new":          headlessRun.printNothing,
	"context":      headlessRun.printContext,
	// Claude Code's hidden command for remote workflows.
	"__remote-workflow": headlessRun.printRemoteWorkflow,
}

// printCommandNames are the built-in commands print mode runs, for the
// init message's slash_commands.
//
// They are Claude Code 2.1.351's built-in commands of its print-mode
// init (captured), in its order, that sxh has: /cost runs (as in Claude
// Code) without being listed. ccFrontCommands come first in that list,
// the skills among them included; printCommandNames leaves them out.
func printCommandNames(listed ...string) []string {
	var names []string
	for _, name := range ccPrintCommands {
		// listed: the daemon's commands (/init and /security-review are
		// skills there, commands in Claude Code's list).
		if printLocal[name] != nil || app.PrintCommandKind(name) == "builtin" || containsString(listed, name) {
			names = append(names, name)
		}
	}
	return names
}

// ccFrontCommands open Claude Code 2.1.351's print-mode init
// slash_commands (captured, every stream-json parity run), before the
// skills: built-in commands and two bundled skills.
var ccFrontCommands = []string{"compact", "clear", "goal", "usage", "code-review", "context", "loop", "reload-skills"}

// ccPrintCommands are the other built-in commands of Claude Code
// 2.1.351's print-mode init slash_commands, in its order, after the
// skills. /init and /security-review are among them: Claude Code lists
// them as commands, not skills.
var ccPrintCommands = []string{"agents", "auto-mode-setup", "autocompact", "color", "config", "output-style",
	"effort", "fast", "focus", "heapdump", "init", "mcp", "model", "__remote-workflow", "workflow-launch-exec",
	"reload-plugins", "rename", "security-review", "insights", "recap", "list-agents", "team-onboarding"}

// ccFrontBuiltin reports a front command that is a built-in command
// print mode runs (not a skill).
func ccFrontBuiltin(name string) bool {
	return printLocal[name] != nil || app.PrintCommandKind(name) == "builtin"
}

// remoteWorkflowNotRemote is Claude Code 2.1.351's answer to
// /__remote-workflow outside a remote session (live, exit 0).
const remoteWorkflowNotRemote = "remote-workflow: error[not-remote-session]: this command only runs inside a remote (CCR) session (CLAUDE_CODE_REMOTE is not set). Use the Workflow tool locally."

// printRemoteWorkflow is /__remote-workflow: sxh never runs as a remote
// (CCR) session.
func (r headlessRun) printRemoteWorkflow(context.Context, string) (string, bool) {
	return remoteWorkflowNotRemote, true
}

// slashCommand runs "/name args" of a print run.
func (r headlessRun) slashCommand(ctx context.Context, snap state.Snapshot, name, args string) slashOutcome {
	lname := strings.ToLower(name)
	builtin := app.PrintCommandKind(lname) == "builtin" && lname != "skill-doctor"
	custom, modelOnly, disabled := r.customCommand(ctx, name)
	switch {
	case disabled != "":
		return slashOutcome{handled: true, text: app.DisabledSkillText(disabled)}
	case modelOnly:
		return slashOutcome{handled: true, text: app.ModelOnlyText(name)}
	case !custom && (lname == "schedule" || lname == "plan"):
		// Commands of a terminal or of claude.ai: Claude Code 2.1.354
		// answers so, and sends the model /skill-doctor (live, xslash).
		return slashOutcome{handled: true, text: "/" + lname + " isn't available in this environment."}
	case !builtin && !custom:
		return slashOutcome{} // not a command of this session: the model reads it
	}
	if lname == "compact" && !custom {
		return r.printCompact(ctx, args)
	}
	if lname == "goal" && !custom {
		return r.printGoal(ctx, args)
	}
	if fn := printLocal[lname]; fn != nil && !custom {
		if text, ok := fn(r, ctx, args); ok {
			return slashOutcome{handled: true, text: text}
		}
	}
	rl := &renderLink{Link: r.link, piped: r.piped, raw: r.format != "stream-json"}
	o := app.Options{Link: rl, Caps: r.caps, Role: daemonlink.RoleController, Snapshot: snap,
		Term: term.Caps{Glyphs: term.Unicode}, Workspace: r.workspace, Version: version.String()}
	if lname == "config" && !custom {
		// /config key=value saves the setting, as in Claude Code.
		store := prefStore(r.link, r.workspace)
		if pv, err := store.Load(ctx); err == nil {
			o.Prefs, o.PrefValues = store, pv
		}
		if strings.TrimSpace(args) == "" {
			args = "help"
		}
	}
	out := app.RunPrintCommand(ctx, o, name, args)
	if rl.pipedNotRun > 0 {
		fmt.Fprintln(r.errw, pipedShellWarning(name))
	}
	if r.format == formatText {
		for _, from := range rl.ignoredPersonal {
			fmt.Fprintln(r.errw, personalToolsIgnoredWarning(from))
		}
		for _, from := range rl.ignored {
			fmt.Fprintln(r.errw, allowedToolsIgnoredWarning(from))
		}
	}
	switch {
	case out.Turn != nil:
		return slashOutcome{turn: out.Turn}
	case out.Recorded:
		text := out.Output
		if lname == "config" {
			text = strings.Replace(text, "Run /config to open settings, or /config key=value to set one directly.", "Usage: /config key=value [key=value ...]", 1)
			text = strings.ReplaceAll(text, "Run /config to open settings.", "Run /config to see what's available.")
		}
		return slashOutcome{handled: true, text: text, forkChild: out.ForkChild}
	case custom && rl.failure() != "":
		return slashOutcome{handled: true, text: rl.failure(), failed: true}
	case out.Notice != "" && !out.Dialog:
		return slashOutcome{handled: true, text: out.Notice}
	}
	return slashOutcome{handled: true, text: "/" + lname + " isn't available in this environment."}
}

// ccHiddenCommands are the commands Claude Code 2.1.351's print-mode
// init lists that its unknown-command note does not count (probed with
// and without the bundled skills: four fewer than the init's list).
var ccHiddenCommands = []string{"agents", "heapdump", "__remote-workflow", "workflow-launch-exec"}

// unknownCommand is turn.submit's unknown_command for a prompt that
// starts with /name, which the session has no command for: the commands
// the init lists, without the hidden ones (none under
// --disable-slash-commands). nil when the daemon lacks the feature.
func (r headlessRun) unknownCommand(ctx context.Context, name string) *daemonlink.UnknownCommand {
	if !r.caps.Gate(gateUnknownCommand) {
		return nil
	}
	u := &daemonlink.UnknownCommand{Name: name, Available: []string{}}
	if r.noSlash {
		return u
	}
	var cmds struct {
		Commands []ccListedCommand `json:"commands"`
	}
	if r.link.Call(ctx, "commands.list", map[string]any{"session_id": r.sid}, &cmds) != nil {
		return u
	}
	slash, _ := ccSlashOrder(cmds.Commands)
	for _, n := range slash {
		if !containsString(ccHiddenCommands, n) {
			u.Available = append(u.Available, n)
		}
	}
	return u
}

// gateUnknownCommand opens turn.submit unknown_command.
const gateUnknownCommand daemonlink.Gate = "unknown_command"

// customCommand reports whether name is a custom command, a skill or an
// MCP prompt of the session (commands.list), by name or alias.
//
// modelOnly: name is a skill only the model may invoke.
//
// disabled: the skill skillOverrides turns off that name names ("" for
// none).
func (r headlessRun) customCommand(ctx context.Context, name string) (custom, modelOnly bool, disabled string) {
	var cmds struct {
		ModelOnly []struct {
			Name string `json:"name"`
		} `json:"model_only"`
		Disabled []struct {
			Name    string   `json:"name"`
			Aliases []string `json:"aliases"`
		} `json:"disabled"`
		Commands []struct {
			Name    string   `json:"name"`
			Aliases []string `json:"aliases"`
		} `json:"commands"`
	}
	if r.link.Call(ctx, "commands.list", map[string]any{"session_id": r.sid}, &cmds) != nil {
		return false, false, ""
	}
	for _, c := range cmds.Commands {
		if c.Name == name || strings.EqualFold(c.Name, name) {
			return true, false, ""
		}
		for _, a := range c.Aliases {
			if strings.EqualFold(a, name) {
				return true, false, ""
			}
		}
	}
	for _, c := range cmds.ModelOnly {
		if strings.EqualFold(c.Name, name) {
			return false, true, ""
		}
	}
	for _, c := range cmds.Disabled {
		if c.Name == name || containsString(c.Aliases, name) {
			return false, false, c.Name
		}
	}
	return false, false, ""
}

// localDone writes the answer of a local command: the text, or the
// result message with num_turns 0 and local_command.
func (r headlessRun) localDone(name, args string, out slashOutcome, start time.Time) int {
	code := exitOK
	if out.failed && r.format != formatStreamJSON {
		code = exitError // D346-35; stream-json keeps 0 (live 2.1.346)
	}
	if !r.structured() {
		if out.text != "" {
			fmt.Fprintln(r.out, term.Sanitize(out.text, term.Prose))
		} else {
			fmt.Fprintln(r.out)
		}
		return code
	}
	lname := strings.ToLower(name)
	switch {
	case out.forkChild != "":
		// A forked skill: its subagent's messages carry Claude Code's
		// parent id "forked-command-<skill>", and the command is "custom".
		r.forwardChild(context.Background(), out.forkChild, "forked-command-"+lname, nil)
		r.ccLocal("", "", out.text)
		lname = "custom"
	case out.failed:
		r.ccLocalFailed(lname, args, out.text)
		lname = "custom"
	default:
		r.ccLocal(lname, args, out.text)
	}
	text := out.text
	zero := 0.0 // no model call: Claude Code's cost is 0
	res := ccResult{Type: "result", Subtype: "success", Result: &text, SessionID: r.sid,
		DurationMS: time.Since(start).Milliseconds(), ModelUsage: map[string]ccModelUsage{}, Denials: []ccDenial{},
		Usage: usageOf(client.UsageTotals{}), TotalCostUSD: &zero, WrittenAt: ccTime(time.Now()),
		LocalCommand: lname, UUID: ccUUID(r.sid, "local-result", lname, args, start.String())}
	r.ccResultExtras(&res, nil)
	r.finishCC(res)
	return code
}

func (r headlessRun) printNothing(context.Context, string) (string, bool) { return "", true }

// printCompact is /compact: the compaction turn runs as the run's turn
// (compactDone writes its messages). stream-json starts with Claude
// Code's status "compacting", before init. Nothing to compact prints
// Claude Code 2.1.341's "Error: No messages to compact" as the command's
// output (2.1.339 printed a blank line; captured, all three formats,
// with no status line).
func (r headlessRun) printCompact(ctx context.Context, args string) slashOutcome {
	p := map[string]any{"session_id": r.sid}
	if a := strings.TrimSpace(args); a != "" {
		p["instructions"] = a
	}
	var t state.Turn
	if err := r.link.Call(ctx, "session.compact", p, &t); err != nil {
		var re *daemonlink.RPCError
		if errors.As(err, &re) && re.Message == "nothing_to_compact" {
			return r.nothingToCompact(ctx, args)
		}
		return slashOutcome{handled: true, text: "Error during compaction: " + err.Error()}
	}
	if t.ID == "" {
		return r.nothingToCompact(ctx, args)
	}
	if r.structured() {
		r.emit(map[string]any{"type": "system", "subtype": "status", "status": "compacting", "session_id": r.sid,
			"uuid": ccUUID(r.sid, "compacting", ccTime(time.Now())), "written_at": ccTime(time.Now())})
	}
	return slashOutcome{turn: &t, compact: true}
}

// nothingToCompact is /compact with no conversation: the message, and
// the command's record with it as stderr, which Claude Code 2.1.358
// sends with the next request of the session (live,
// tests/parity/told/auto-compact, variant empty).
func (r headlessRun) nothingToCompact(ctx context.Context, args string) slashOutcome {
	const text = "Error: No messages to compact"
	_ = r.link.Call(ctx, "session.record_local_command", map[string]any{"session_id": r.sid, "command": "compact",
		"args": strings.TrimSpace(args), "stderr": text, "plain": true, "idempotency_key": newKey()}, nil)
	return slashOutcome{handled: true, text: text}
}

// goalClearWords are Claude Code's words that clear the goal.
var goalClearWords = []string{"clear", "stop", "off", "reset", "none", "cancel"}

// printGoal runs /goal in print mode, as Claude Code 2.1.351 (live,
// captures/cc-2.1.351/r3-dmn/goal-p.txt): a condition sets the goal and
// its first turn is the run's turn ("Goal set: <condition>" is the
// local command's message); no argument tells the goal's state; a clear
// word clears it.
func (r headlessRun) printGoal(ctx context.Context, args string) slashOutcome {
	cond := strings.TrimSpace(args)
	if cond == "" {
		var g struct {
			Goal *struct {
				Condition   string     `json:"condition"`
				Evaluations int        `json:"evaluations"`
				LastReason  string     `json:"last_reason"`
				PausedAt    *time.Time `json:"paused_at"`
			} `json:"goal"`
		}
		if err := r.link.Call(ctx, "session.goal.get", map[string]any{"session_id": r.sid}, &g); err != nil {
			return slashOutcome{handled: true, text: err.Error(), failed: true}
		}
		if g.Goal == nil {
			return slashOutcome{handled: true, text: "No goal set. Usage: `/goal <condition>`"}
		}
		return slashOutcome{handled: true, text: goalStatusText(g.Goal.Condition, g.Goal.Evaluations, g.Goal.LastReason, g.Goal.PausedAt != nil)}
	}
	for _, w := range goalClearWords {
		if strings.EqualFold(cond, w) {
			var g struct {
				Goal *struct {
					Condition string `json:"condition"`
				} `json:"goal"`
			}
			_ = r.link.Call(ctx, "session.goal.get", map[string]any{"session_id": r.sid}, &g)
			var c struct {
				Cleared bool `json:"cleared"`
			}
			if err := r.link.Call(ctx, "session.goal.clear", map[string]any{"session_id": r.sid}, &c); err != nil {
				return slashOutcome{handled: true, text: err.Error(), failed: true}
			}
			if !c.Cleared || g.Goal == nil {
				return slashOutcome{handled: true, text: "No goal set"}
			}
			return slashOutcome{handled: true, text: "Goal cleared: " + g.Goal.Condition}
		}
	}
	// 8,000 UTF-16 units (Claude Code 2.1.358, live: auto-goal long and
	// huge; 4,000 before 2.1.354).
	if n := len(utf16.Encode([]rune(cond))); n > 8000 {
		return slashOutcome{handled: true, text: fmt.Sprintf("Goal condition is limited to 8000 characters (got %d)", n)}
	}
	var set struct {
		Condition string `json:"condition"`
		TurnID    string `json:"turn_id"`
	}
	if err := r.link.Call(ctx, "session.goal.set", map[string]any{"session_id": r.sid, "condition": cond}, &set); err != nil {
		return slashOutcome{handled: true, text: err.Error(), failed: true}
	}
	if set.Condition != "" {
		cond = set.Condition
	}
	if set.TurnID == "" {
		return slashOutcome{handled: true, text: "Goal set: " + cond}
	}
	if r.structured() {
		r.ccLocal("goal", args, "Goal set: "+cond)
	}
	return slashOutcome{turn: &state.Turn{ID: set.TurnID}, goal: cond}
}

// goalStatusText is Claude Code 2.1.351's answer to /goal without an
// argument while a goal is active (live): "Goal active: <condition>
// (<n> turns)" and "Last check: <reason>", or "(not yet evaluated)".
// A paused goal's wording is read from the bundle's strings ("Goal
// paused: ", "Send a message to continue, or run /goal clear.").
func goalStatusText(cond string, evaluations int, reason string, paused bool) string {
	state := "not yet evaluated"
	switch {
	case evaluations == 1:
		state = "1 turn"
	case evaluations > 1:
		state = fmt.Sprintf("%d turns", evaluations)
	}
	head := "Goal active: "
	if paused {
		head = "Goal paused: "
	}
	text := head + cond + " (" + state + ")"
	if reason != "" && evaluations > 0 {
		text += "\nLast check: " + reason
	}
	if paused {
		text += "\nSend a message to continue, or run /goal clear."
	}
	return text
}

// compactDone ends a /compact run once its turn ended, with Claude Code
// 2.1.339's messages (captured): status compact_result, init,
// compact_boundary (trigger, pre_tokens, post_tokens), the
// continuation message the model reads next, the command's
// "<local-command-stdout>Compacted </local-command-stdout>", and a result
// of local_command compact with an empty text.
func (r headlessRun) compactDone(ctx context.Context, s *state.Session, t *state.Turn, args string, start time.Time, before *client.SessionUsage) int {
	if t.Status != state.TurnCompleted {
		msg := t.ErrorMessage
		if msg == "" {
			msg = t.Error
		}
		if !r.structured() {
			fmt.Fprintln(r.out, "Error during compaction: "+term.Sanitize(msg, term.Inline))
			return exitError
		}
		r.emit(map[string]any{"type": "system", "subtype": "status", "status": nil, "compact_result": "failed", "compact_error": msg,
			"session_id": r.sid, "uuid": ccUUID(r.sid, t.ID, "compact-failed"), "written_at": ccTime(time.Now())})
		res := r.result(ctx, s, t.ID, "error_during_execution", start, before)
		r.finishCC(res)
		return exitError
	}
	// The command's record, as the terminal UI and linear mode keep it:
	// Claude Code 2.1.358 sends it with the next request of a resumed
	// print session (live, tests/parity/told/auto-compact).
	if text, stderr, keep := app.CompactRecord(t.Status, ""); keep && !stderr {
		_ = r.link.Call(ctx, "session.record_local_command", map[string]any{"session_id": r.sid, "command": "compact",
			"args": strings.TrimSpace(args), "stdout": text, "plain": true, "idempotency_key": newKey()}, nil)
	}
	if !r.structured() {
		fmt.Fprintln(r.out)
		return exitOK
	}
	r.emit(map[string]any{"type": "system", "subtype": "status", "status": nil, "compact_result": "success", "session_id": r.sid,
		"uuid": ccUUID(r.sid, t.ID, "compacted"), "written_at": ccTime(time.Now())})
	var item *state.Item
	var parent string
	for _, it := range s.Items() {
		if it.Type == "compaction" && it.TurnID == t.ID {
			item = it
		} else if item == nil {
			parent = it.ID
		}
	}
	var c compactionContent
	if item != nil {
		_ = json.Unmarshal(item.Content, &c)
	}
	boundary := map[string]any{"type": "system", "subtype": "compact_boundary", "session_id": r.sid,
		"uuid": ccUUID(r.sid, t.ID, "boundary"), "written_at": ccTime(time.Now()),
		"compact_metadata": map[string]any{"trigger": "manual", "pre_tokens": c.TokensBefore, "post_tokens": c.TokensAfter,
			"cumulative_dropped_tokens": 0, "duration_ms": time.Since(start).Milliseconds()}}
	if parent != "" {
		boundary["logical_parent_uuid"] = ccUUID(parent)
	}
	r.emit(boundary)
	if item != nil {
		r.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": c.text()},
			"session_id": r.sid, "parent_tool_use_id": nil, "uuid": ccUUID(item.ID), "timestamp": ccTime(item.CreatedAt),
			"isReplay": false, "isSynthetic": true})
	}
	r.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "<local-command-stdout>Compacted </local-command-stdout>"},
		"session_id": r.sid, "parent_tool_use_id": nil, "uuid": ccUUID(r.sid, t.ID, "compact-stdout"), "timestamp": ccTime(time.Now()),
		// Claude Code 2.1.339 records no args here, instructions or not.
		"isReplay": true, "local_command_run": map[string]any{"command": "compact", "args": ""}})
	res := r.result(ctx, s, t.ID, "success", start, before)
	empty := ""
	res.Result, res.NumTurns, res.StopReason, res.LocalCommand = &empty, 0, nil, "compact"
	// A local command's result (captured): no api_error_status,
	// terminal_reason or timing.
	res.APIError, res.Terminal = nil, ""
	res.TTFTMS, res.TTFTStreamMS, res.TimeToRequestMS, res.FirstContentFrameMS = nil, nil, nil, nil
	res.Usage = usageOf(client.UsageTotals{})
	r.finishCC(res)
	return exitOK
}

// compactionContent is a compaction item's content (the daemon's
// history.Compaction).
type compactionContent struct {
	Summary        string   `json:"summary"`
	TokensBefore   int64    `json:"tokens_before"`
	TokensAfter    int64    `json:"tokens_after"`
	ToolsUsed      []string `json:"tools_used"`
	Kept           bool     `json:"kept"`
	TranscriptPath string   `json:"transcript_path"`
	Automatic      bool     `json:"automatic"`
	NoResume       bool     `json:"no_resume"`
	Trigger        string   `json:"trigger"`
	Truncated      bool     `json:"truncated"`
}

// text is the continuation message the model reads after the
// compaction, in Claude Code's words (the daemon's history.SummaryText).
func (c compactionContent) text() string {
	summary := c.Summary
	if i := strings.Index(summary, "<summary>"); i >= 0 {
		if j := strings.Index(summary[i:], "</summary>"); j >= 0 {
			summary = "Summary:\n" + strings.TrimSpace(summary[i+len("<summary>"):i+j])
		}
	}
	t := "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\n" +
		"<system-reminder>\n<tools-used-before-summary>" + strings.Join(c.ToolsUsed, ", ") + "</tools-used-before-summary>\n</system-reminder>\n" +
		strings.TrimSpace(summary)
	if c.TranscriptPath != "" {
		t += "\n\nIf you need specific details from before compaction (like exact code snippets, error messages, or content you generated), read the full transcript at: " + c.TranscriptPath
	}
	if c.Truncated {
		// The summary does not cover the starting prompt
		// (history.SummaryText).
		t += "\n\nNote: part of the earlier conversation was too large to include and is NOT covered by this summary"
		if c.TranscriptPath != "" {
			t += " (the full transcript mentioned above still has it)"
		}
		t += ". If the task turns out to depend on something from that part, say so plainly rather than guessing at it."
	}
	// A print-mode /compact is manual: since Claude Code 2.1.347 the
	// instruction to resume follows only a compaction in the middle of a
	// turn (D347-11, history.Compaction.Resumes). The message Claude
	// Code 2.1.351 writes ends with the transcript line (captured); the
	// newline the daemon's text has after it is the one every text block
	// gets in a request when another block follows it.
	if c.Automatic && !c.NoResume && c.Trigger != "idle" {
		// A compaction in the middle of a turn (history.Compaction.Resumes;
		// Claude Code 2.1.358, live, parity run autocompact).
		t += "\nContinue the conversation from where it left off without asking the user any further questions. Resume directly \u2014 do not acknowledge the summary, do not recap what was happening, do not preface with \"I'll continue\" or similar. Pick up the last task as if the break never happened."
	}
	if c.Kept {
		// One blank line before it (Claude Code 2.1.358, live:
		// auto-compact-kept; history.SummaryText).
		t += "\n\nThe messages after this summary are the most recent messages from before compaction, kept verbatim. The summary was written without seeing them, so something it says has not happened yet may already have happened in them."
	}
	return t
}

// printModel is /model without a name: the current model and the usage
// line. With a name the terminal UI's command sets it for this session.
func (r headlessRun) printModel(ctx context.Context, args string) (string, bool) {
	if strings.TrimSpace(args) != "" {
		return "", false
	}
	var l client.ModelList
	if err := r.link.Call(ctx, "model.list", map[string]any{"session_id": r.sid}, &l); err != nil {
		return "Error: " + err.Error(), true
	}
	cur, provider := "", ""
	if l.Session != nil {
		cur, provider = l.Session.Model, l.Session.Provider
		// Claude Code: the display name, "(default)" when no model was
		// chosen; opusplan by what it does.
		switch {
		case strings.EqualFold(l.Session.Configured, "opusplan"):
			cur = ccprompt.OpusPlanName
		default:
			if m, ok := l.Find(l.Session.Provider, l.Session.Model); ok && m.Display != "" && m.Source != "alias" {
				cur = m.Display
			} else {
				cur = ccprompt.ModelName(l.Session.Model)
			}
		}
		if l.Session.Configured == "" {
			cur += " (default)"
		}
	}
	// The names /model takes: Claude Code's aliases on a provider that
	// serves them (its alias rows), else the aliases of the session's
	// provider (in its order), else its models' ids; then "default".
	var names []string
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, m := range l.Models {
		if m.Provider == provider && m.Source == "alias" {
			for _, a := range claudemodel.Aliases {
				add(a)
			}
			break
		}
	}
	for _, m := range l.Models {
		if m.Provider == provider {
			for _, a := range m.Aliases {
				add(a)
			}
		}
	}
	if len(names) == 0 {
		for _, m := range l.Models {
			add(m.Provider + "/" + m.Model)
		}
	}
	add("default")
	return "Current model: `" + cur + "`\nUsage: /model <name>. Available: " + strings.Join(names, ", ") + ", or a full model ID.", true
}

// printEffort is /effort without a level: Claude Code's usage line.
func (r headlessRun) printEffort(_ context.Context, args string) (string, bool) {
	if strings.TrimSpace(args) != "" {
		return "", false
	}
	return "Usage: /effort <low|medium|high|xhigh|max|auto|ultracode [on|off]>", true
}

// printMCP is /mcp in print mode: a count of the servers, and Claude
// Code's refusals of the actions that need the terminal.
func (r headlessRun) printMCP(ctx context.Context, args string) (string, bool) {
	var l struct {
		Servers []struct {
			Name    string `json:"name"`
			Status  string `json:"status"`
			Enabled *bool  `json:"enabled"`
		} `json:"servers"`
	}
	if err := r.link.Call(ctx, "mcp.list", map[string]any{"session_id": r.sid}, &l); err != nil {
		return "Error: " + err.Error(), true
	}
	const usage = "Usage: /mcp [reconnect|enable|disable [<server>|all]]. With no server name, applies to all."
	f := strings.Fields(args)
	if len(f) == 0 {
		if len(l.Servers) == 0 {
			return "No MCP servers are configured. Add one with `sxh mcp add`.\n" + usage, true
		}
		connected, disabled := 0, 0
		for _, s := range l.Servers {
			switch {
			case s.Status == "disabled" || (s.Enabled != nil && !*s.Enabled):
				disabled++
			case s.Status == "connected" || s.Status == "ready" || s.Status == "running":
				connected++
			}
		}
		noun := "servers"
		if len(l.Servers) == 1 {
			noun = "server"
		}
		return fmt.Sprintf("%d MCP %s: %d connected, %d not connected, %d disabled. Use `/mcp` in the terminal for details.",
			len(l.Servers), noun, connected, len(l.Servers)-connected-disabled, disabled), true
	}
	switch strings.ToLower(f[0]) {
	case "reconnect", "enable", "disable":
	default:
		return `"` + f[0] + `" isn't a recognized /mcp action. Try reconnect, enable, or disable.`, true
	}
	if len(f) > 1 && !strings.EqualFold(f[1], "all") {
		known := false
		for _, s := range l.Servers {
			known = known || s.Name == f[1]
		}
		if !known {
			return `There's no MCP server named "` + f[1] + `". Run ` + "`/mcp`" + ` in the terminal to see configured servers.`, true
		}
	}
	return "Reconnect, enable, and disable aren't available in this session.", true
}

// printOutputStyle is /output-style without a name: the current style
// and the list. With a name the terminal UI's command sets it.
func (r headlessRun) printOutputStyle(ctx context.Context, args string) (string, bool) {
	if strings.TrimSpace(args) != "" {
		return "", false
	}
	var l struct {
		Current string `json:"current"`
		Styles  []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"styles"`
	}
	if err := r.link.Call(ctx, "output_style.list", map[string]any{"session_id": r.sid}, &l); err != nil {
		return "Error: " + err.Error(), true
	}
	if l.Current == "" {
		l.Current = "default"
	}
	lines := []string{"Output style: " + l.Current, "", "Available styles:"}
	for _, s := range l.Styles {
		if d := printStyleDescriptions[s.Name]; d != "" {
			s.Description = d
		}
		// Claude Code: "- Concise (current): <description>", "- default".
		line := "- " + s.Name
		if strings.EqualFold(s.Name, l.Current) {
			line += " (current)"
		}
		if s.Description != "" && !strings.EqualFold(s.Name, "default") {
			line += ": " + s.Description
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", "Usage: /output-style <style>")
	return strings.Join(lines, "\n"), true
}

// printUsage is /usage (and /cost): the session block of the Usage tab.
func (r headlessRun) printUsage(ctx context.Context, _ string) (string, bool) {
	var u usageview.Usage
	if err := r.link.Call(ctx, "session.usage", map[string]any{"session_id": r.sid, "include_children": true}, &u); err != nil {
		return "Error: " + err.Error(), true
	}
	// Claude Code's print-mode figures: the wall time of the process at
	// least, and no change recorded is 0 lines.
	u.WallMS = max(u.WallMS, time.Since(processStart).Milliseconds())
	if u.LinesAdded == nil && u.LinesRemoved == nil {
		var zero int64
		u.LinesAdded, u.LinesRemoved = &zero, &zero
	}
	return strings.Join(usageview.SessionBlock(u), "\n"), true
}

// processStart is when this sxh process started (/cost's wall time).
var processStart = time.Now()

// printStyleDescriptions are the built-in styles' lines in Claude Code's
// print-mode /output-style list.
var printStyleDescriptions = map[string]string{
	"Proactive":   "Claude executes immediately, minimizes interruptions, and prefers action over planning",
	"Concise":     "Claude responds tersely, leading with results and skipping preamble and narration",
	"Explanatory": "Claude explains its implementation choices and codebase patterns",
	"Learning":    "Claude pauses and asks you to write small pieces of code for hands-on practice",
}

// printFast is /fast [on|off]: session.fast_mode, the choice kept to the
// session (Claude Code does not save it in print mode).
func (r headlessRun) printFast(ctx context.Context, args string) (string, bool) {
	f := strings.Fields(args)
	if len(f) > 1 {
		return "", false
	}
	mode := ""
	if len(f) == 1 {
		mode = strings.ToLower(f[0])
	}
	var res struct {
		Changed bool   `json:"changed"`
		Text    string `json:"text"`
	}
	if err := r.link.Call(ctx, "session.fast_mode", map[string]any{"session_id": r.sid, "mode": mode}, &res); err != nil {
		return "Couldn't change fast mode. Try again.", true
	}
	if res.Changed {
		res.Text += " (this session only)"
	}
	return res.Text, true
}

// printContext is /context in print mode: Claude Code 2.1.339's
// "## Context Usage" markdown report (every row), not the terminal's
// grid. The figures are session.context's; stream-json carries them as
// the message's context_usage.
func (r headlessRun) printContext(ctx context.Context, _ string) (string, bool) {
	sid := map[string]any{"session_id": r.sid}
	var c usageview.Context
	// Counted with the provider's count_tokens, as Claude Code 2.1.351
	// counts them (feature context_count_tokens).
	if err := r.link.Call(ctx, "session.context", map[string]any{"session_id": r.sid, "count": true}, &c); err != nil {
		return "Error: " + err.Error(), true
	}
	o := usageview.ContextOptions{ModelName: c.Model, ModelID: c.Model, Unbounded: true}
	var instr struct {
		Files []usageview.InstructionFile `json:"files"`
	}
	if r.link.Call(ctx, "instructions.list", sid, &instr) == nil {
		o.Instructions = instr.Files
	}
	var mem struct {
		Entries []usageview.MemoryEntry `json:"entries"`
	}
	if r.link.Call(ctx, "memory.list", sid, &mem) == nil {
		o.Memory = mem.Entries
	}
	if r.cc != nil {
		r.cc.contextUsage = contextUsage(c)
	}
	return usageview.ContextMeta(c, o), true
}

// contextUsage is the context_usage of Claude Code's /context message.
func contextUsage(c usageview.Context) map[string]any {
	var cats []any
	var total int64
	for _, x := range usageview.Categories(c) {
		cat := map[string]any{"name": x.Name, "tokens": x.Tokens, "kind": x.Kind}
		// Claude Code 2.1.358 names each category by an id as well
		// (live, parity run slash/context-json: system_prompt,
		// system_tools, system_tools_deferred, skills, messages,
		// autocompact_buffer, free_space; 2.1.354 had none). They are
		// the ids of get_context_usage (ccCategory), which also has the
		// categories that run did not show.
		if id := ccCategory[x.Name][0]; id != "" {
			cat["id"] = id
		}
		cats = append(cats, cat)
		if x.Kind == "used" {
			total += x.Tokens
		}
	}
	// The window the report is drawn against (the auto-compact window
	// when it is the smaller one): Claude Code 2.1.351's raw_max_tokens
	// and percentage are the text's "/ 400k (5%)" (captured).
	win := c.Window()
	pct := int64(0)
	if win > 0 {
		pct = int64(math.Round(float64(c.EstimatedTokens) * 100 / float64(win)))
	}
	mcp := []any{}
	for _, t := range c.MCPTools {
		mcp = append(mcp, map[string]any{"name": t.Name, "serverName": t.Server, "tokens": t.Tokens, "isLoaded": t.Loaded})
	}
	agents := []any{}
	for _, a := range c.Agents {
		agents = append(agents, map[string]any{"agentType": a.Name, "source": a.Source, "tokens": a.Tokens})
	}
	skills := []any{}
	for _, k := range c.Skills {
		src := k.Source
		if src == "bundled" || src == "builtin" {
			src = "built-in" // Claude Code 2.1.351's name (captured)
		}
		skills = append(skills, map[string]any{"name": k.Name, "source": src, "tokens": k.Tokens})
	}
	return map[string]any{"model": c.Model, "total_tokens": c.EstimatedTokens, "raw_max_tokens": win, "percentage": pct,
		"categories": cats, "mcp_tools": mcp, "memory_files": []any{}, "agents": agents, "skills": skills}
}

// pipedShellWarning is Claude Code 2.1.348's stderr line when a skill or
// command left a shell expansion unrun because it reads piped
// arguments (D348-62; captured live from 2.1.351, with sxh's name).
func pipedShellWarning(name string) string {
	return "Warning: /" + name + " didn't run a shell command that reads piped text. To run it, pipe nothing in and type only arguments you trust in the prompt: sxh -p \"/" + name + " <arguments>\""
}
