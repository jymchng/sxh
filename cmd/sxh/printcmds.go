package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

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
	"compact":      headlessRun.printCompact,
}

// printCommandNames are the built-in commands print mode runs, for the
// init message's slash_commands.
func printCommandNames() []string {
	names := []string{"clear", "color", "compact", "config", "context", "cost", "effort", "fast", "goal", "mcp", "model",
		"output-style", "rename", "usage"}
	sort.Strings(names)
	return names
}

// slashCommand runs "/name args" of a print run.
func (r headlessRun) slashCommand(ctx context.Context, snap state.Snapshot, name, args string) slashOutcome {
	lname := strings.ToLower(name)
	builtin := app.PrintCommandKind(lname) == "builtin"
	custom := r.customCommand(ctx, name)
	if !builtin && !custom {
		return slashOutcome{} // not a command of this session: the model reads it
	}
	if fn := printLocal[lname]; fn != nil && !custom {
		if text, ok := fn(r, ctx, args); ok {
			return slashOutcome{handled: true, text: text}
		}
	}
	o := app.Options{Link: r.link, Caps: r.caps, Role: daemonlink.RoleController, Snapshot: snap,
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
	case out.Notice != "" && !out.Dialog:
		return slashOutcome{handled: true, text: out.Notice}
	}
	return slashOutcome{handled: true, text: "/" + lname + " isn't available in this environment."}
}

// customCommand reports whether name is a custom command, a skill or an
// MCP prompt of the session (commands.list), by name or alias.
func (r headlessRun) customCommand(ctx context.Context, name string) bool {
	var cmds struct {
		Commands []struct {
			Name    string   `json:"name"`
			Aliases []string `json:"aliases"`
		} `json:"commands"`
	}
	if r.link.Call(ctx, "commands.list", map[string]any{"session_id": r.sid}, &cmds) != nil {
		return false
	}
	for _, c := range cmds.Commands {
		if c.Name == name || strings.EqualFold(c.Name, name) {
			return true
		}
		for _, a := range c.Aliases {
			if strings.EqualFold(a, name) {
				return true
			}
		}
	}
	return false
}

// localDone writes the answer of a local command: the text, or the
// result message with num_turns 0 and local_command.
func (r headlessRun) localDone(name, args string, out slashOutcome, start time.Time) int {
	if !r.structured() {
		if out.text != "" {
			fmt.Fprintln(r.out, term.Sanitize(out.text, term.Prose))
		} else {
			fmt.Fprintln(r.out)
		}
		return exitOK
	}
	lname := strings.ToLower(name)
	if out.forkChild != "" {
		// A forked skill: its subagent's messages carry Claude Code's
		// parent id "forked-command-<skill>", and the command is "custom".
		r.forwardChild(context.Background(), out.forkChild, "forked-command-"+lname)
		r.ccLocal("", "", out.text)
		lname = "custom"
	} else {
		r.ccLocal(lname, args, out.text)
	}
	text := out.text
	r.finishCC(ccResult{Type: "result", Subtype: "success", Result: &text, SessionID: r.sid,
		DurationMS: time.Since(start).Milliseconds(), ModelUsage: map[string]ccModelUsage{}, Denials: []ccDenial{},
		LocalCommand: lname, UUID: ccUUID(r.sid, "local-result", lname, args, start.String())})
	return exitOK
}

func (r headlessRun) printNothing(context.Context, string) (string, bool) { return "", true }

// printCompact is /compact: the conversation is summarized; Claude Code
// prints nothing.
func (r headlessRun) printCompact(ctx context.Context, args string) (string, bool) {
	p := map[string]any{"session_id": r.sid}
	if a := strings.TrimSpace(args); a != "" {
		p["instructions"] = a
	}
	if err := r.link.Call(ctx, "session.compact", p, nil); err != nil {
		return "Error: " + err.Error(), true
	}
	return "", true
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
	cur := ""
	if l.Session != nil {
		cur = l.Session.Model
	}
	var names []string
	seen := map[string]bool{}
	for _, m := range l.Models {
		id := m.Provider + "/" + m.Model
		if !seen[id] {
			seen[id] = true
			names = append(names, id)
		}
	}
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
	return strings.Join(usageview.SessionBlock(u), "\n"), true
}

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
