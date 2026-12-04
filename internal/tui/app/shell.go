package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// "!" shell mode (COMP-19, BE-D1 session.shell, gated on user_shell).
// Enter in shell mode runs the command in the session workspace with no
// permission prompt. While it runs, the live area shows `! cmd` and the
// streamed process.output of that shell id; the finished command is the
// durable user_shell item, rendered `! cmd` then `⎿ output` untruncated.
// A command run while a turn is active is deferred by the daemon: its
// item lands when the turn ends, and the live area keeps the result until
// then. The daemon does not start a model turn after the command.

func init() {
	RegisterSubmitHook(func(m *Model, sub composer.Submission) (tea.Cmd, bool) {
		if !sub.Shell {
			return nil, false
		}
		// Claude Code queues `!` input typed while a turn runs and runs
		// it when the turn has ended (midturn.go).
		if strings.TrimSpace(sub.Text) != "" && m.queueWhileBusy(localInput{text: sub.Text, kind: inputShell}) {
			return nil, true
		}
		return m.runShell(sub.Text), true
	})
	RegisterLiveRows(func(m *Model, w int) []string { return m.shellLiveRows(w) })
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		m.pruneShells()
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(shellDoneMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.shellDone(msg.(shellDoneMsg)) }
	})
	transcript.RegisterItemRenderer(state.ItemUserShell, renderUserShell)
}

// shellRun is a "!" command this client started.
type shellRun struct {
	key     string // idempotency key
	command string
	shellID string // from process.output (started) or the result
	result  *shellResult
}

type shellRuns struct{ runs []*shellRun }

// shellResult is the session.shell result.
type shellResult struct {
	ShellID    string `json:"shell_id"`
	ItemID     string `json:"item_id"`
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
	Deferred   bool   `json:"deferred"`
}

type shellDoneMsg struct {
	key string
	res shellResult
	err error
}

func (m *Model) runShell(command string) tea.Cmd {
	if why := m.shellUnavailable(); why != "" {
		m.toasts.Show(why, m.now, 4*time.Second)
		m.comp.SetShellMode(true)
		m.comp.SetValue(command)
		return nil
	}
	run := &shellRun{key: newIdemKey(), command: command}
	st := feature[shellRuns](m, "shell")
	st.runs = append(st.runs, run)
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var res shellResult
		err := link.Call(ctx, "session.shell", map[string]any{
			"session_id": sid, "command": command, "idempotency_key": run.key,
		}, &res)
		return shellDoneMsg{key: run.key, res: res, err: err}
	}
}

func (m *Model) shellDone(r shellDoneMsg) tea.Cmd {
	st := feature[shellRuns](m, "shell")
	for i, run := range st.runs {
		if run.key != r.key {
			continue
		}
		if r.err != nil {
			st.runs = append(st.runs[:i], st.runs[i+1:]...)
			m.toasts.Show("! "+run.command+" failed: "+r.err.Error(), m.now, 6*time.Second)
			if m.comp.Empty() { // nothing typed is lost
				m.comp.SetShellMode(true)
				m.comp.SetValue(run.command)
			}
			return nil
		}
		res := r.res
		run.result = &res
		if res.ShellID != "" {
			run.shellID = res.ShellID
		}
		if res.Deferred {
			m.toasts.Show("the command ran; its output joins the conversation when the turn ends", m.now, 5*time.Second)
		}
	}
	m.pruneShells()
	return nil
}

// pruneShells drops runs whose user_shell item is in the mirror, and
// adopts the shell id of a started live command with the same text.
func (m *Model) pruneShells() {
	st := feature[shellRuns](m, "shell")
	if len(st.runs) == 0 {
		return
	}
	claimed := map[string]bool{}
	for _, run := range st.runs {
		if run.shellID != "" {
			claimed[run.shellID] = true
		}
	}
	for _, run := range st.runs {
		if run.shellID != "" {
			continue
		}
		for _, l := range m.s.LiveShells() {
			if !claimed[l.ID] && l.Command == run.command {
				run.shellID, claimed[l.ID] = l.ID, true
				break
			}
		}
	}
	keep := st.runs[:0]
	for _, run := range st.runs {
		if run.result != nil && (m.s.Item(run.result.ItemID) != nil || m.hasShellItem(run.shellID)) {
			continue
		}
		keep = append(keep, run)
	}
	st.runs = keep
}

func (m *Model) hasShellItem(shellID string) bool {
	if shellID == "" {
		return false
	}
	items := m.s.Items()
	for i := len(items) - 1; i >= 0 && i >= len(items)-50; i-- {
		if it := items[i]; it.Type == state.ItemUserShell && userShellOf(it).ShellID == shellID {
			return true
		}
	}
	return false
}

// shellLiveRows shows this client's running (or deferred) commands.
func (m *Model) shellLiveRows(w int) []string {
	st := feature[shellRuns](m, "shell")
	if len(st.runs) == 0 {
		return nil
	}
	c := transcript.RenderCtx{S: m.s, W: w, O: m.trOptions()}
	var out []string
	for i, run := range st.runs {
		if i > 0 {
			out = append(out, "")
		}
		if run.result != nil {
			r := run.result
			out = append(out, shellBlock(userShell{Command: run.command, Stdout: r.Stdout, Stderr: r.Stderr,
				ExitCode: r.ExitCode, Truncated: r.Truncated, TimedOut: r.TimedOut}, c)...)
			if r.Deferred {
				out = append(out, transcript.ResultRows(c, []string{m.th.Render(theme.Subtle, "joins the conversation when the turn ends")})...)
			}
			continue
		}
		out = append(out, shellHeader(run.command, c)...)
		var rows []string
		if l := m.s.LiveShell(run.shellID); l != nil && l.Output != "" {
			lines := strings.Split(strings.TrimRight(term.Sanitize(l.Output, term.ToolOutput), "\n"), "\n")
			if len(lines) > 5 {
				lines = lines[len(lines)-5:]
			}
			for _, ln := range lines {
				rows = append(rows, m.th.Render(theme.Subtle, term.Truncate(ln, max(w-transcript.ResultIndent, 1))))
			}
		}
		rows = append(rows, m.th.Render(theme.Subtle, "Running"+m.g.Ellipsis))
		out = append(out, transcript.ResultRows(c, rows)...)
	}
	return out
}

// userShell is the user_shell item content.
type userShell struct {
	ShellID    string `json:"shell_id"`
	Command    string `json:"command"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exit_code"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
}

func userShellOf(it *state.Item) userShell {
	var u userShell
	_ = json.Unmarshal(it.Content, &u)
	return u
}

// renderUserShell renders a user_shell item: `! cmd`, then the output
// under `⎿`, untruncated, stderr in the error colour.
func renderUserShell(it *state.Item, c transcript.RenderCtx) []string {
	return shellBlock(userShellOf(it), c)
}

func shellHeader(command string, c transcript.RenderCtx) []string {
	th := c.O.Theme
	lines := term.WrapIndent(term.Sanitize(command, term.Inline), c.W, "! ", "  ")
	for i, l := range lines {
		if i == 0 && strings.HasPrefix(l, "!") {
			l = th.Render(theme.ShellBorder, "!") + l[1:]
		}
		lines[i] = l
	}
	return lines
}

func shellBlock(u userShell, c transcript.RenderCtx) []string {
	th := c.O.Theme
	out := shellHeader(u.Command, c)
	avail := max(c.W-transcript.ResultIndent, 1)
	var rows []string
	add := func(text string, tok theme.Token, plain bool) {
		text = strings.TrimRight(term.Sanitize(text, term.ToolOutput), "\n")
		if text == "" {
			return
		}
		for _, ln := range strings.Split(text, "\n") {
			for _, wl := range term.Wrap(ln, avail) {
				if plain {
					rows = append(rows, wl)
				} else {
					rows = append(rows, th.Render(tok, wl))
				}
			}
		}
	}
	add(u.Stdout, theme.Text, true)
	add(u.Stderr, theme.Error, false)
	if len(rows) == 0 {
		rows = append(rows, th.Render(theme.Subtle, "(No output)"))
	}
	var notes []string
	if u.TimedOut {
		notes = append(notes, "timed out")
	} else if u.ExitCode != 0 {
		notes = append(notes, fmt.Sprintf("exit code %d", u.ExitCode))
	}
	if u.Truncated {
		notes = append(notes, "output truncated by sxh-daemon")
	}
	if len(notes) > 0 {
		tok := theme.Subtle
		if u.TimedOut || u.ExitCode != 0 {
			tok = theme.Error
		}
		rows = append(rows, th.Render(tok, strings.Join(notes, " · ")))
	}
	return append(out, transcript.ResultRows(c, rows)...)
}
