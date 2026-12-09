package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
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
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	link := &printLink{Link: o.Link}
	link.touch()
	o.Link, o.Ctx = link, ctx
	o.Prompt, o.Prefill, o.PrintMode = "", "", true
	m := New(o)
	// No animation frames: nothing is drawn.
	m.ticker.Schedule = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }

	msgs := make(chan tea.Msg, 256)
	var running atomic.Int64
	var exec func(cmd tea.Cmd)
	exec = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		running.Add(1)
		go func() {
			defer running.Add(-1)
			msg := cmd()
			if msg == nil {
				return
			}
			select {
			case msgs <- msg:
			case <-ctx.Done():
			}
		}()
	}
	quiet := time.Now()
	handle := func(msg tea.Msg) {
		quiet = time.Now()
		switch v := msg.(type) {
		case tea.BatchMsg:
			for _, c := range v {
				exec(c)
			}
			return
		case anim.FrameMsg, tea.QuitMsg:
			return
		}
		// tea.Sequence's message: a slice of commands, run in order.
		if rv := reflect.ValueOf(msg); rv.Kind() == reflect.Slice && rv.Type().Elem() == reflect.TypeOf(tea.Cmd(nil)) {
			cmds := make([]tea.Cmd, rv.Len())
			for i := range cmds {
				cmds[i], _ = rv.Index(i).Interface().(tea.Cmd)
			}
			exec(func() tea.Msg {
				for _, c := range cmds {
					if c == nil {
						continue
					}
					if out := c(); out != nil {
						select {
						case msgs <- out:
						case <-ctx.Done():
							return nil
						}
					}
				}
				return nil
			})
			return
		}
		if strings.HasPrefix(reflect.TypeOf(msg).String(), "tea.") {
			if _, ok := msg.(tea.WindowSizeMsg); !ok {
				return // the program's own messages (cursor, title, …)
			}
		}
		_, next := m.Update(msg)
		exec(next)
	}
	// settle pumps messages until nothing happened for printQuiet (or
	// stop says so).
	settle := func(stop func() bool) {
		deadline := time.NewTimer(printWait)
		defer deadline.Stop()
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case msg := <-msgs:
				handle(msg)
			case <-tick.C:
				if stop != nil && stop() {
					return
				}
				last := time.Unix(0, link.last.Load())
				if link.inflight.Load() == 0 && time.Since(quiet) > printQuiet && time.Since(last) > printQuiet {
					return
				}
			case <-deadline.C:
				return
			case <-ctx.Done():
				return
			}
		}
	}
	exec(m.Init())
	handle(tea.WindowSizeMsg{Width: 120, Height: 40})
	handle(daemonlink.ConnMsg{SessionID: m.s.ID(), State: state.ConnConnected})
	settle(nil) // the session's lists (custom commands, models, settings)

	before := m.dlg.Len()
	exec(m.submit(composer.Submission{Command: strings.ToLower(name), Args: args, Text: commandLine(name, args)}))
	quiet = time.Now()
	link.touch()
	settle(func() bool {
		_, done := link.done()
		return done
	})
	out, done := link.done()
	if done {
		return out
	}
	if m.dlg.Len() > before {
		out.Dialog = true
		return out
	}
	out.Notice = m.toasts.Current(m.now)
	return out
}
