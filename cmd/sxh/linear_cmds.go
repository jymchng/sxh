package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/linear"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/version"
)

// Slash commands in linear mode (OWN-048, A11Y-03). Claude Code's
// screen-reader mode is its whole interface drawn flat, so every command
// works there; linear mode runs the terminal UI's own commands the same
// way (docs/tui/linear-commands.md lists each one):
//
//   - a command that records its output, sends a prompt or calls the
//     daemon runs through the terminal UI's table without a terminal
//     (app.RunPrintCommand, as print mode does): skills, plugin
//     commands, MCP prompts, /compact, /clear, /model <name>, /cost;
//     its record and its turn reach the conversation, which prints them;
//   - a command whose terminal form is a dialog has its linear form: a
//     numbered list and plain prompts (linear.Menu, linear_dialogs.go),
//     or, for a dialog that only shows things, the dialog drawn flat;
//   - a command with no linear form answers in Claude Code's words where
//     its screen-reader mode has an answer, otherwise
//     "/<name> isn't available in linear mode"; it never reaches the
//     model as a prompt.

// linearCCText are the commands Claude Code's screen-reader mode answers
// with a sentence, because they are about the fullscreen renderer
// (bundle 2.1.337: /tui's qm() branch, /focus outside fullscreen).
var linearCCText = map[string]string{
	"tui":   "Screen-reader mode always uses the classic renderer, so the tui setting has no effect while it is active.",
	"focus": "Focus view needs the fullscreen renderer. Run /tui fullscreen to switch (this restarts and resumes your session).",
}

// linearUnknown are the commands Claude Code leaves out of its
// screen-reader mode (isEnabled is false outside the fullscreen
// renderer): typed, they are unknown commands.
var linearUnknown = map[string]bool{"scroll-speed": true}

// linearRefused are the commands with no linear form: views of the
// fullscreen interface.
var linearRefused = map[string]bool{
	"hub":   true, // the agent hub is a fullscreen view
	"back":  true, // returns from a subagent's fullscreen view
	"radio": true, // an audio player with its own screen
}

// linearRefusedText is linear mode's answer for a command with no
// linear form.
func linearRefusedText(name string) string {
	return "/" + name + " isn't available in linear mode"
}

// command runs a typed "/name args" line; it reports false when the line
// is not a command (a path such as "/tmp/x" is a prompt).
func (d *linearDriver) command(line string) bool {
	if line == "/" {
		d.help("")
		return true
	}
	name, args, ok := slashLine(line)
	if !ok {
		return false
	}
	lname := strings.ToLower(name)
	custom := d.customCommand(lname)
	if !custom {
		switch lname {
		case "exit", "quit":
			d.quit = true
			return true
		case "interrupt", "stop":
			if t := d.s.ActiveTurn(); t != nil {
				_ = d.link.Cancel(d.ctx, d.sid, t.ID)
			}
			return true
		case "diff":
			linearDiff(d.ctx, d.link, d.dcaps, d.sid, d.p, d.out)
			return true
		case "help":
			d.help(args)
			return true
		}
		if text := linearCCText[lname]; text != "" {
			d.record(lname, args, text)
			return true
		}
		if linearUnknown[lname] {
			d.p.Notice("Unknown command: /" + lname)
			return true
		}
		if linearRefused[lname] {
			d.p.Notice(linearRefusedText(lname))
			return true
		}
	}
	d.run(name, args, custom)
	return true
}

// customCommand reports whether name is a custom command, a skill, a
// plugin command or an MCP prompt of the session (commands.list), by
// name or alias.
func (d *linearDriver) customCommand(name string) bool {
	for _, c := range d.customCommands() {
		if strings.EqualFold(c.Name, name) {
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

// customCommands lists the session's commands.list entries.
func (d *linearDriver) customCommands() []app.CustomCommand {
	if !d.dcaps.Gate(daemonlink.GateCommands) {
		return nil
	}
	var raw json.RawMessage
	if d.link.Call(d.ctx, "commands.list", map[string]any{"session_id": d.sid}, &raw) != nil {
		return nil
	}
	return app.CustomCommands(raw)
}

// record keeps "/name args" and text in the conversation as a local
// command (display system, as Claude Code's onDone(text, {display:
// "system"})); the record prints when it lands. Without the feature
// the text is a notice.
func (d *linearDriver) record(name, args, text string) {
	if !d.dcaps.Gate(app.GateLocalCommands) || d.s.ActiveTurn() != nil {
		d.p.Notice(text)
		return
	}
	p := map[string]any{"session_id": d.sid, "command": name, "args": strings.TrimSpace(args), "stdout": text, "idempotency_key": newKey()}
	if d.dcaps.Gate(app.GateLocalCommandDisplay) {
		p["display"] = "system"
	}
	if err := d.link.Call(d.ctx, "session.record_local_command", p, nil); err != nil {
		d.p.Notice(text)
	}
}

// options are the terminal UI model's options for running one command
// of this session.
func (d *linearDriver) options() app.Options {
	ws := d.s.Info().WorkspacePath
	tc := d.tcaps
	if tc.Glyphs == nil {
		tc.Glyphs = term.Unicode
	}
	o := app.Options{Link: d.link, Caps: d.dcaps, Role: d.role, Snapshot: d.snapshot(), Term: tc,
		Workspace: ws, Version: version.String(), Linear: true,
		KeysPath: filepath.Join(sxhConfigDir(), "keybindings.json")}
	store := prefStore(d.link, ws)
	store.SetSession(d.sid)
	if pv, err := store.Load(d.ctx); err == nil {
		o.Prefs, o.PrefValues = store, pv
	}
	return o
}

// snapshot is the session mirror as the snapshot a model starts from.
func (d *linearDriver) snapshot() state.Snapshot {
	snap := state.Snapshot{Session: d.s.Info(), Cursor: d.s.Cursor(), HasMore: d.s.HasOlder(), FirstSeq: d.s.OlderBefore()}
	for _, it := range d.s.Items() {
		snap.Items = append(snap.Items, *it)
	}
	for _, t := range d.s.Turns() {
		snap.Turns = append(snap.Turns, *t)
	}
	for _, a := range d.s.PendingApprovals() {
		snap.Approvals = append(snap.Approvals, *a)
	}
	for _, w := range d.s.Workers() {
		snap.Workers = append(snap.Workers, *w)
	}
	return snap
}

// run runs "/name args" through the terminal UI's command table in its
// own goroutine: the loop keeps printing the session, and a prompt the
// command raises (a shell expansion's approval) is answered meanwhile.
func (d *linearDriver) run(name, args string, custom bool) {
	if custom && d.s.ActiveTurn() != nil {
		// The terminal UI queues it until the turn ends; linear mode
		// takes one prompt at a time, as for typed prompts.
		fmt.Fprintln(d.out, "warning: a turn is running; wait for it or type /interrupt")
		return
	}
	d.closeDialog()
	d.busy = name
	o := d.options()
	go func() {
		r, out := app.StartCommand(d.ctx, o, name, args)
		select {
		case d.done <- func() { d.ran(name, args, r, out) }:
		case <-d.ctx.Done():
			r.Close()
		}
	}()
}

// ran shows what a step of a command did: the command itself, or keys
// typed at its dialog.
func (d *linearDriver) ran(name, args string, r *app.CommandRun, out app.PrintOutcome) {
	d.busy = ""
	if out.Session != "" {
		d.switchTo(out.Session)
	}
	d.p.Clipboard(out.Clipboard)
	for _, n := range out.Notices {
		d.p.Notice(n)
	}
	if out.Exec {
		d.runExec(name, args, r)
		return
	}
	if out.Dialog {
		d.dialogStep(name, r, out)
		return
	}
	r.Close()
	if out.Quit {
		d.quit = true // /background: the session goes on in sxh-daemon
	}
	if d.dlg != nil && d.dlg.run == r {
		d.dlg = nil
		d.p.Notice("dialog closed")
	}
	if out.Compact != nil && out.Session == "" {
		d.compacts[out.Compact.ID] = args
		d.compactsEnded() // it may have ended while the command settled
	}
	switch {
	case out.Turn != nil:
		d.waiting = out.Turn.ID
	case out.Recorded:
		// The record prints when it reaches the conversation.
	case out.Notice != "":
		d.p.Notice(out.Notice)
	}
}

// linearDialog is a command's dialog open in linear mode: the terminal
// UI's own dialog, drawn flat after each answer, taking the typed keys.
type linearDialog struct {
	name string
	run  *app.CommandRun
	last []string // the rows printed last
}

// dialogStep prints the open dialog: all of it when it opens, then the
// rows that changed (the moved selection, a new step), as Claude Code's
// screen-reader mode reads the redrawn dialog.
func (d *linearDriver) dialogStep(name string, r *app.CommandRun, out app.PrintOutcome) {
	if d.dlg == nil || d.dlg.run != r {
		d.closeDialog()
		d.dlg = &linearDialog{name: name, run: r}
		d.p.DialogRows("dialog: /"+name, out.DialogText, nil)
	} else {
		d.p.DialogRows("", out.DialogText, d.dlg.last)
	}
	d.dlg.last = out.DialogText
	if out.Notice != "" {
		d.p.Notice(out.Notice)
	}
}

// closeDialog leaves the open dialog, if any.
func (d *linearDriver) closeDialog() {
	if d.dlg != nil {
		d.dlg.run.Close()
		d.dlg = nil
	}
}

// dialogInput sends a typed line to the open dialog as key presses.
func (d *linearDriver) dialogInput(line string) {
	keys := linear.LineKeys(line)
	dlg := d.dlg
	d.busy = dlg.name
	go func() {
		out := dlg.run.Keys(keys)
		select {
		case d.done <- func() { d.ran(dlg.name, "", dlg.run, out) }:
		case <-d.ctx.Done():
		}
	}()
}

// switchTo attaches the session a command moved to (/clear, /resume,
// /branch) and reads it out.
func (d *linearDriver) switchTo(sid string) {
	snap, err := daemonlink.AttachTail(daemonlink.LoadMods(d.ctx), d.link, sid, d.role, 0)
	if err != nil {
		d.p.Error("attach: " + err.Error())
		return
	}
	d.closeDialog()
	d.load(sid, snap)
	fmt.Fprintf(d.out, "session: %s (%s)\n", term.Sanitize(d.s.Info().Name, term.Inline), sid)
	d.p.PrimeResume(d.s)
	d.p.Sync(d.s)
}

// linearNative are the commands linear mode runs itself.
var linearNative = map[string]bool{"exit": true, "quit": true, "interrupt": true, "stop": true, "diff": true, "help": true}

// linearNote says how a built-in command works in linear mode when it
// differs from the terminal UI ("" when it works the same).
func linearNote(name string) string {
	switch {
	case linearRefused[name], linearUnknown[name]:
		return "not available in linear mode"
	}
	return ""
}

// help is "/" and /help: the commands as plain text; /help <command>
// describes one.
func (d *linearDriver) help(args string) {
	gate := func(g string) bool { return d.dcaps.Gate(daemonlink.Gate(g)) }
	custom := d.customCommands()
	if q := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(args)), "/"); q != "" {
		for _, c := range custom {
			if strings.EqualFold(c.Name, q) {
				d.p.Commands("/"+c.Name, [][]linear.CommandRow{{{Name: c.Name, Args: c.ArgHint, Description: c.Label}}}, nil)
				return
			}
		}
		c, ok := commands.Lookup(q)
		if !ok || c.Hidden {
			d.p.Notice("Unknown command: /" + q)
			return
		}
		note := linearNote(c.Name)
		if why := commands.Availability(c, gate); why != "" {
			note = why
		}
		desc := c.Description
		if len(c.Aliases) > 0 {
			desc += " (also /" + strings.Join(c.Aliases, ", /") + ")"
		}
		d.p.Commands("/"+c.Name, [][]linear.CommandRow{{{Name: c.Name, Args: c.ArgHint, Description: desc, Note: note}}}, nil)
		return
	}
	var builtin, own []linear.CommandRow
	shadow := map[string]bool{}
	for _, c := range custom {
		shadow[strings.ToLower(c.Name)] = true
		if c.Unlisted {
			continue
		}
		own = append(own, linear.CommandRow{Name: c.Name, Args: c.ArgHint, Description: c.Label})
	}
	for _, e := range commands.Entries(gate) {
		c := e.Command
		if shadow[c.Name] || c.Enabled != nil && !linearNative[c.Name] {
			continue
		}
		note := linearNote(c.Name)
		if e.Unavailable != "" {
			note = e.Unavailable
		}
		builtin = append(builtin, linear.CommandRow{Name: c.Name, Args: c.ArgHint, Description: c.Description, Note: note})
	}
	sort.Slice(own, func(i, j int) bool { return own[i].Name < own[j].Name })
	title := fmt.Sprintf("%d built-in", len(builtin))
	if len(own) > 0 {
		title += fmt.Sprintf(", %d skills and custom commands", len(own))
	}
	title += " · type /help <command> for one"
	d.p.Commands(title, [][]linear.CommandRow{builtin, own}, []string{"Built-in commands:", "Skills and custom commands:"})
}

// compactsEnded records the /compact runs whose compaction turn ended,
// as the terminal UI does when it sees the turn end: "/compact" and
// "Compacted (ctrl+o to see full summary)", or the failure.
func (d *linearDriver) compactsEnded() {
	for id, args := range d.compacts {
		t := d.s.Turn(id)
		if t == nil || !(state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
			continue
		}
		delete(d.compacts, id)
		msg := t.ErrorMessage
		if msg == "" {
			msg = t.Error
		}
		text, stderr, keep := app.CompactRecord(t.Status, msg)
		if !keep || !d.dcaps.Gate(app.GateLocalCommands) {
			continue
		}
		stream := "stdout"
		if stderr {
			stream = "stderr"
		}
		p := map[string]any{"session_id": d.sid, "command": "compact", "args": strings.TrimSpace(args), stream: text, "idempotency_key": newKey()}
		if err := d.link.Call(d.ctx, "session.record_local_command", p, nil); err != nil {
			d.p.Notice(text)
		}
	}
}

// runExec hands the terminal to the program a command runs (OWN-053:
// the editor of /keybindings, a file opened from /memory), as Claude
// Code's screen-reader mode does: linear mode stops reading its lines
// and printing while the program runs, then reads again and shows what
// the command did after it.
func (d *linearDriver) runExec(name, args string, r *app.CommandRun) {
	var stdin io.Reader
	stdout, stderr := d.out, d.out
	pi, pausable := d.in.(inputPauser)
	switch {
	case pausable:
		stdin = pi.Terminal()
	default:
		if f, ok := d.in.(*os.File); ok {
			stdin = f
		}
	}
	if f, ok := d.out.(*os.File); ok {
		stdout, stderr = f, os.Stderr
	}
	fmt.Fprintln(d.out, "status: the editor has the terminal · linear mode reads again when it exits")
	if pausable {
		pi.Pause()
	}
	err := r.RunExec(stdin, stdout, stderr)
	if pausable {
		pi.Resume()
	}
	d.busy = name
	go func() {
		out := r.ExecDone(err)
		select {
		case d.done <- func() { d.ran(name, args, r, out) }:
		case <-d.ctx.Done():
			r.Close()
		}
	}()
}
