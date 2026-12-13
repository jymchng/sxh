package app

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Print mode (`sxh -p "/name args"`) runs a slash command through the
// same table as the terminal UI: the command's Run, the custom commands
// and the skills of the session. RunPrintCommand drives a model without
// a terminal and reports what the command did: the output it recorded in
// the conversation (session.record_local_command), the turn it
// submitted, or that it opened a dialog, which print mode cannot show
// (Claude Code: "/help isn't available in this environment.").

// PrintOutcome is what a slash command did in print mode.
type PrintOutcome struct {
	// Recorded: the command recorded Output as its result (Stderr when
	// it recorded an error).
	Recorded bool
	Output   string
	Stderr   bool
	// Turn is the turn the command submitted (a custom command, a skill,
	// a prompt command), nil when it submitted none.
	Turn *state.Turn
	// Dialog: the command opened a dialog and did nothing else.
	Dialog bool
	// ForkChild is the subagent session of a forked skill the command
	// ran (skills.run), "" for any other command.
	ForkChild string
	// Notice is the last notice the command showed (a failure, mostly),
	// when it neither recorded, submitted nor opened a dialog.
	Notice string
	// Notices are the notice rows the command added to the conversation
	// of this client only (Claude Code's "Unknown command: /foo", the
	// arguments of an unknown command), in order.
	Notices []string
	// DialogText is the dialog the command opened, drawn flat: its rows
	// without colour, trailing blanks or empty rows (Claude Code's
	// screen-reader mode draws a dialog as flat text).
	DialogText []string
	// Exec: the command handed the terminal to another program (the
	// editor of /keybindings or /memory) and waits for it: the caller
	// runs it with RunExec, then reports its end with ExecDone. A caller
	// without a terminal leaves it.
	Exec bool
	// Compact is /compact's compaction turn (session.compact), nil for
	// any other command; CompactRecord says what to record when it ends.
	Compact *state.Turn
	// Quit: the command quit the terminal UI (/background, /exit); the
	// session keeps running in sxh-daemon.
	Quit bool
	// Clipboard is the text the command put on the clipboard through
	// the terminal (OSC 52), which a run without a terminal leaves to
	// its caller ("" none).
	Clipboard string
	// Session is the session the command moved to (/clear, /resume
	// <id>, /branch), "" when it stayed in the one it started in. The
	// model attached it and detached the old one.
	Session string
}

// PrintCommandKind reports what a name is in this client: "builtin" (a
// command of the table) or "" (not a built-in: a custom command, a skill
// or nothing).
func PrintCommandKind(name string) string {
	if _, ok := commands.Lookup(name); ok {
		return "builtin"
	}
	return ""
}

// printLink records what the command asked the daemon for.
type printLink struct {
	daemonlink.Link
	mu       sync.Mutex
	out      PrintOutcome
	inflight atomic.Int64
	last     atomic.Int64 // UnixNano of the last RPC start or end
}

func (l *printLink) touch() { l.last.Store(time.Now().UnixNano()) }

func (l *printLink) Call(ctx context.Context, method string, params, result any) error {
	l.inflight.Add(1)
	l.touch()
	err := l.Link.Call(ctx, method, params, result)
	if method == "session.record_local_command" && err == nil {
		if p, ok := params.(map[string]any); ok {
			l.mu.Lock()
			if s, ok := p["stdout"].(string); ok {
				l.out.Recorded, l.out.Output, l.out.Stderr = true, s, false
			} else if s, ok := p["stderr"].(string); ok {
				l.out.Recorded, l.out.Output, l.out.Stderr = true, s, true
			}
			l.mu.Unlock()
		}
	}
	if method == "session.compact" && err == nil && result != nil {
		// /compact's compaction turn: the caller follows it (linear mode
		// records the outcome when it ends, as the terminal UI does).
		if t, ok := result.(*state.Turn); ok && t.ID != "" {
			l.mu.Lock()
			l.out.Compact = &state.Turn{ID: t.ID, SessionID: t.SessionID}
			l.mu.Unlock()
		}
	}
	if method == "skills.run" && err == nil && result != nil {
		var run struct {
			Child string `json:"child_session_id"`
		}
		if b, merr := json.Marshal(result); merr == nil && json.Unmarshal(b, &run) == nil {
			l.mu.Lock()
			l.out.ForkChild = run.Child
			l.mu.Unlock()
		}
	}
	l.inflight.Add(-1)
	l.touch()
	return err
}

func (l *printLink) Submit(ctx context.Context, sessionID, input string, o daemonlink.SubmitOptions) (state.Turn, error) {
	l.inflight.Add(1)
	l.touch()
	t, err := l.Link.Submit(ctx, sessionID, input, o)
	if err == nil {
		l.mu.Lock()
		l.out.Turn = &t
		l.mu.Unlock()
	}
	l.inflight.Add(-1)
	l.touch()
	return t, err
}

func (l *printLink) Configure(ctx context.Context, sessionID string, changes map[string]any) (state.SessionInfo, error) {
	l.inflight.Add(1)
	l.touch()
	defer func() { l.inflight.Add(-1); l.touch() }()
	return l.Link.Configure(ctx, sessionID, changes)
}

func (l *printLink) done() (PrintOutcome, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.out, l.out.Recorded || l.out.Turn != nil
}

// printQuiet is how long nothing may happen (no message, no daemon call)
// before a command counts as finished; printWait bounds the whole run.
const (
	printQuiet = 600 * time.Millisecond
	printWait  = 10 * time.Minute
)

// RunPrintCommand runs "/name args" without a terminal. o is the model's
// options (link, capabilities, snapshot, role, workspace), as for the
// terminal UI.
func RunPrintCommand(ctx context.Context, o Options, name, args string) PrintOutcome {
	r, out := StartCommand(ctx, o, name, args)
	r.Close()
	return out
}

// CommandRun is a slash command run without a terminal whose dialog may
// stay open: linear mode draws the dialog flat and sends it the keys the
// user types (Claude Code's screen-reader mode is the same interface
// drawn flat), until the dialog closes.
type CommandRun struct {
	ctx     context.Context
	cancel  context.CancelFunc
	m       *Model
	link    *printLink
	msgs    chan tea.Msg
	quiet   time.Time
	base    int // dialogs open before the command
	startID string
	seen    map[string]bool
	clip    string // the last OSC 52 text the model asked for
	quit    bool   // the model asked to quit
	// pending is the program the model asked to run on the terminal
	// (tea.Exec), until the caller runs it.
	pending *pendingExec
}

// pendingExec is a tea.Exec request: the program and its callback.
type pendingExec struct {
	cmd tea.ExecCommand
	fn  tea.ExecCallback
}

// StartCommand runs "/name args" like RunPrintCommand and keeps the run:
// while the outcome has Dialog set, Keys answers the dialog. Close ends
// the run.
func StartCommand(ctx context.Context, o Options, name, args string) (*CommandRun, PrintOutcome) {
	ctx, cancel := context.WithCancel(ctx)
	link := &printLink{Link: o.Link}
	link.touch()
	o.Link, o.Ctx = link, ctx
	o.Prompt, o.Prefill, o.PrintMode = "", "", true
	m := New(o)
	// No animation frames: nothing is drawn.
	m.ticker.Schedule = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }
	r := &CommandRun{ctx: ctx, cancel: cancel, m: m, link: link, msgs: make(chan tea.Msg, 256), quiet: time.Now()}
	r.exec(m.Init())
	r.handle(tea.WindowSizeMsg{Width: 120, Height: 40})
	r.handle(daemonlink.ConnMsg{SessionID: m.s.ID(), State: state.ConnConnected})
	r.settle(nil) // the session's lists (custom commands, models, settings)

	r.base = m.dlg.Len()
	r.startID = m.s.ID()
	r.seen = map[string]bool{}
	for _, it := range m.s.Items() {
		r.seen[it.ID] = true
	}
	r.exec(m.submit(composer.Submission{Command: strings.ToLower(name), Args: args, Text: commandLine(name, args)}))
	return r, r.step()
}

// Close ends the run.
func (r *CommandRun) Close() { r.cancel() }

// Keys sends key presses to the open dialog ("enter", "esc", "up",
// "down", "left", "right", "tab", "space", "backspace", or one
// character each) and reports what followed. A closed run or dialog
// does nothing.
func (r *CommandRun) Keys(keys []string) PrintOutcome {
	if r.ctx.Err() != nil || r.m.dlg.Len() <= r.base {
		return PrintOutcome{}
	}
	r.restart()
	for _, k := range keys {
		r.handle(keyPress(k))
	}
	return r.step()
}

// keyPress is the key press of a key name or a character.
func keyPress(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	}
	rs := []rune(k)
	if len(rs) == 0 {
		return tea.KeyPressMsg{}
	}
	return tea.KeyPressMsg{Code: rs[0], Text: k}
}

// step settles the run and reports what the command did since the last
// step.
func (r *CommandRun) step() PrintOutcome {
	m, link := r.m, r.link
	r.quiet = time.Now()
	link.touch()
	r.settle(func() bool {
		if r.pending != nil {
			return true // the program waits for the terminal
		}
		_, done := link.done()
		return done && m.dlg.Len() <= r.base
	})
	out, done := link.done()
	out.Clipboard, r.clip = r.clip, ""
	out.Quit = r.quit
	out.Exec = r.pending != nil
	if id := m.s.ID(); id != r.startID {
		out.Session = id
		r.startID = id
	} else {
		out.Notices = commandNotices(m.s, r.seen)
	}
	if m.dlg.Len() > r.base {
		out.Dialog = true
		out.DialogText = flatDialog(m)
		return out
	}
	if done {
		return out
	}
	out.Notice = m.toasts.Current(m.now)
	return out
}

func (r *CommandRun) exec(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if msg == nil {
			return
		}
		select {
		case r.msgs <- msg:
		case <-r.ctx.Done():
		}
	}()
}

func (r *CommandRun) handle(msg tea.Msg) {
	r.quiet = time.Now()
	switch v := msg.(type) {
	case tea.BatchMsg:
		for _, c := range v {
			r.exec(c)
		}
		return
	case tea.QuitMsg:
		r.quit = true
		return
	case anim.FrameMsg:
		return
	}
	// tea.Sequence's message: a slice of commands, run in order.
	if rv := reflect.ValueOf(msg); rv.Kind() == reflect.Slice && rv.Type().Elem() == reflect.TypeOf(tea.Cmd(nil)) {
		cmds := make([]tea.Cmd, rv.Len())
		for i := range cmds {
			cmds[i], _ = rv.Index(i).Interface().(tea.Cmd)
		}
		r.exec(func() tea.Msg {
			for _, c := range cmds {
				if c == nil {
					continue
				}
				if out := c(); out != nil {
					select {
					case r.msgs <- out:
					case <-r.ctx.Done():
						return nil
					}
				}
			}
			return nil
		})
		return
	}
	if p := execRequest(msg); p != nil {
		r.pending = p
		return
	}
	if rt := reflect.TypeOf(msg); rt.String() == "tea.setClipboardMsg" && rt.Kind() == reflect.String {
		r.clip = reflect.ValueOf(msg).String()
		return
	}
	if _, key := msg.(tea.KeyPressMsg); !key && strings.HasPrefix(reflect.TypeOf(msg).String(), "tea.") {
		if _, ok := msg.(tea.WindowSizeMsg); !ok {
			return // the program's own messages (cursor, title, …)
		}
	}
	_, next := r.m.Update(msg)
	r.exec(next)
}

// settle pumps messages until nothing happened for printQuiet (or stop
// says so).
func (r *CommandRun) settle(stop func() bool) {
	deadline := time.NewTimer(printWait)
	defer deadline.Stop()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case msg := <-r.msgs:
			r.handle(msg)
		case <-tick.C:
			if stop != nil && stop() {
				return
			}
			last := time.Unix(0, r.link.last.Load())
			if r.link.inflight.Load() == 0 && time.Since(r.quiet) > printQuiet && time.Since(last) > printQuiet {
				return
			}
		case <-deadline.C:
			return
		case <-r.ctx.Done():
			return
		}
	}
}

// commandNotices are the texts of the notice rows added to s since seen
// (commandNotice: rows of this client only).
func commandNotices(s *state.Session, seen map[string]bool) []string {
	var out []string
	for _, it := range s.Items() {
		if seen[it.ID] || it.Type != state.ItemSystem || !strings.HasPrefix(it.ID, "command-notice-") {
			continue
		}
		var v struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(it.Content, &v) == nil && v.Text != "" {
			out = append(out, v.Text)
		}
	}
	return out
}

// flatDialogWidth is the width a dialog is drawn at for flat text.
const flatDialogWidth = 100

// flatDialog draws the top dialog as plain rows.
func flatDialog(m *Model) []string {
	d := m.dlg.Top()
	if d == nil {
		return nil
	}
	env := m.env()
	h := d.Height(env, flatDialogWidth)
	if h <= 0 || h > 400 {
		h = 400
	}
	var out []string
	for _, l := range d.View(env, flatDialogWidth, h) {
		l = strings.TrimRight(term.StripANSI(l), " ")
		if decorative(l) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// CustomCommand is a command of commands.list (a custom command, a
// skill, a plugin command or an MCP prompt) as the "/" menu lists it.
type CustomCommand struct {
	Name, ArgHint string
	// Label is the menu description: "desc (user)", "(plugin) desc".
	Label   string
	Aliases []string
	// Unlisted: it runs when typed but no menu shows it.
	Unlisted bool
}

// CustomCommands decodes a commands.list result as the "/" menu reads
// it (linear mode's command list, cmd/sxh).
func CustomCommands(raw json.RawMessage) []CustomCommand {
	var out []CustomCommand
	seen := map[string]bool{}
	for _, c := range decodeCustomCmds(raw) {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		out = append(out, CustomCommand{Name: name, ArgHint: c.ArgumentHint, Label: customLabel(c), Aliases: c.Aliases, Unlisted: c.Unlisted})
	}
	return out
}

// decorative reports a row with nothing to read: blank, or only rules
// and borders (box drawing and block characters).
func decorative(l string) bool {
	for _, r := range l {
		if r != ' ' && (r < 0x2500 || r > 0x259f) {
			return false
		}
	}
	return true
}

// CompactRecord is what the terminal UI records for a /compact whose
// compaction turn ended with status (and error): Claude Code's
// "Compacted (ctrl+o to see full summary)", the failure as the command's
// stderr, or nothing for a compaction the user stopped (keep false).
func CompactRecord(status, errMsg string) (text string, stderr, keep bool) {
	switch status {
	case state.TurnCompleted:
		return compactedText, false, true
	case state.TurnCancelled, state.TurnInterrupted:
		return "", false, false
	}
	if errMsg == "" {
		return "Error during compaction: unknown error", true, true
	}
	return compactFailure(errMsg), true, true
}

// execRequest reads a tea.Exec message (bubbletea's unexported execMsg:
// the program and its callback), nil for any other message.
func execRequest(msg tea.Msg) *pendingExec {
	rt := reflect.TypeOf(msg)
	if rt == nil || rt.String() != "tea.execMsg" || rt.Kind() != reflect.Struct {
		return nil
	}
	v := reflect.New(rt).Elem()
	v.Set(reflect.ValueOf(msg))
	field := func(name string) any {
		f := v.FieldByName(name)
		if !f.IsValid() {
			return nil
		}
		return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Interface()
	}
	c, _ := field("cmd").(tea.ExecCommand)
	fn, _ := field("fn").(tea.ExecCallback)
	if c == nil {
		return nil
	}
	return &pendingExec{cmd: c, fn: fn}
}

// RunExec runs the program the command asked for on the given terminal
// streams, blocking until it exits (Exec is set in the outcome). The
// caller has stopped reading the terminal meanwhile.
func (r *CommandRun) RunExec(in io.Reader, out, errw io.Writer) error {
	p := r.pending
	if p == nil {
		return nil
	}
	if in != nil {
		p.cmd.SetStdin(in)
	}
	p.cmd.SetStdout(out)
	p.cmd.SetStderr(errw)
	return p.cmd.Run()
}

// ExecDone reports the end of the program RunExec ran and what the
// command did then.
func (r *CommandRun) ExecDone(err error) PrintOutcome {
	p := r.pending
	r.pending = nil
	r.restart()
	if p != nil && p.fn != nil {
		if msg := p.fn(err); msg != nil {
			r.handle(msg)
		}
	}
	return r.step()
}

// restart starts a new step: what the command did is counted again from
// here.
func (r *CommandRun) restart() {
	r.link.mu.Lock()
	r.link.out = PrintOutcome{}
	r.link.mu.Unlock()
	for k := range r.seen {
		delete(r.seen, k)
	}
	for _, it := range r.m.s.Items() {
		r.seen[it.ID] = true
	}
}
