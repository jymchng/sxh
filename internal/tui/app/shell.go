package app

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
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
// then.
//
// As in Claude Code 2.1.336 (docs/cc-parity/midturn-queue.md §6): with
// the daemon's shell_respond feature a model turn follows the command
// and answers its output (session.shell {respond: true}; the turn has no
// prompt row); Esc while the command runs stops it (session.shell_cancel),
// records nothing and puts the command back in the composer; input typed
// meanwhile waits until the command and its answer are over.
//
// With the daemon's shell_background feature (Claude Code 2.1.336 too):
// Ctrl+B moves the running command to the background
// (session.shell_background; cmd_tasks.go promoteShell), the hint for it
// shows under the command after bangHintAfter, a command still running
// at its timeout moves there by itself; either way its rows show the
// report the model gets and no turn answers it. The output of a
// successful command above 30000 characters is saved to a file: the rows
// show the path and the preview the model gets.

// GateShellRespond opens session.shell {respond} and session.shell_cancel.
const GateShellRespond daemonlink.Gate = "shell_respond"

// GateShellBackground opens session.shell_background (Ctrl+B on a "!"
// command).
const GateShellBackground daemonlink.Gate = "shell_background"

// bangHintAfter is how long a "!" command runs before the hint to move
// it to the background shows (Claude Code 2.1.336: at 2 s).
const bangHintAfter = 2 * time.Second

func init() {
	daemonlink.RegisterGate(GateShellRespond, []string{"session.shell_cancel"})
	daemonlink.RegisterGate(GateShellBackground, []string{"session.shell_background"})
	RegisterDeadlineHook(func(m *Model) time.Time {
		// The `Running… (Ns)` row counts seconds.
		for _, run := range feature[shellRuns](m, "shell").runs {
			if run.result == nil && !run.started.IsZero() {
				return m.now.Truncate(time.Second).Add(time.Second)
			}
		}
		return time.Time{}
	})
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
	started time.Time
}

type shellRuns struct {
	runs    []*shellRun
	replies map[string]bool // turns answering a command, until they end
}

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
	// Interrupted: stopped by Esc (session.shell_cancel); nothing recorded.
	Interrupted bool `json:"interrupted"`
	// ReplyTurnID is the model turn answering the command.
	ReplyTurnID string `json:"reply_turn_id"`
	// Background: moved to the background ("user" | "timeout"); Stdout
	// is the report.
	Background string `json:"background"`
	// OutputFile: the output was saved there (OutputSize UTF-16 units);
	// Stdout is the preview.
	OutputFile string `json:"output_file"`
	OutputSize int64  `json:"output_size"`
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
	run := &shellRun{key: newIdemKey(), command: command, started: m.now}
	st := feature[shellRuns](m, "shell")
	st.runs = append(st.runs, run)
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	params := map[string]any{"session_id": sid, "command": command, "idempotency_key": run.key}
	// respondToBashCommands false (Claude Code): the output joins the
	// context and no turn answers it.
	if m.gate(string(GateShellRespond)) && m.prefs.Bool(prefs.RespondToBash, true) {
		params["respond"] = true
	}
	return func() tea.Msg {
		var res shellResult
		err := link.Call(ctx, "session.shell", params, &res)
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
		if res.Interrupted {
			// Esc stopped it: Claude Code drops the rows and gives the
			// command back to the composer.
			st.runs = append(st.runs[:i], st.runs[i+1:]...)
			if m.comp.Empty() {
				m.comp.SetShellMode(true)
				m.comp.SetValue(run.command)
			}
			return nil
		}
		run.result = &res
		if res.ShellID != "" {
			run.shellID = res.ShellID
		}
		if res.ReplyTurnID != "" {
			if st.replies == nil {
				st.replies = map[string]bool{}
			}
			st.replies[res.ReplyTurnID] = true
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
	for id := range st.replies {
		if t := m.s.Turn(id); t != nil && !state.IsActiveTurn(t.Status) && t.Status != state.TurnQueued {
			delete(st.replies, id)
		}
	}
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
				ExitCode: r.ExitCode, Truncated: r.Truncated, TimedOut: r.TimedOut, Background: r.Background,
				OutputFile: r.OutputFile, OutputSize: r.OutputSize, PreviewMore: r.OutputFile != ""}, c, false)...)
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
		// Claude Code: `Running…` until a second has passed, then
		// `Running… (Ns)`; under output lines only `(Ns)`.
		elapsed := time.Duration(0)
		if !run.started.IsZero() {
			elapsed = m.now.Sub(run.started)
		}
		running := "Running" + m.g.Ellipsis
		if secs := int(elapsed / time.Second); secs >= 1 {
			if len(rows) > 0 {
				running = fmt.Sprintf("(%ds)", secs)
			} else {
				running += fmt.Sprintf(" (%ds)", secs)
			}
		}
		rows = append(rows, m.th.Render(theme.Subtle, running))
		if hint := m.bangBackgroundHint(); hint != "" && elapsed >= bangHintAfter {
			rows = append(rows, m.th.Render(theme.Subtle, "("+hint+")"))
		}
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
	// Background: moved to the background; Stdout is the report.
	Background string `json:"background"`
	// OutputFile, OutputSize, OutputCut, PreviewMore: the output was
	// saved to a file; Stdout is its preview.
	OutputFile  string `json:"output_file"`
	OutputSize  int64  `json:"output_size"`
	OutputCut   int64  `json:"output_cut"`
	PreviewMore bool   `json:"preview_more"`
}

func userShellOf(it *state.Item) userShell {
	var u userShell
	_ = json.Unmarshal(it.Content, &u)
	return u
}

// renderUserShell renders a user_shell item: `! cmd`, then the output
// under `⎿`. As in Claude Code 2.1.336 only the latest command's output
// is shown whole (its latestBashOutputUUID); an older one is collapsed
// to its first rows and `… +N lines` (collapseOutput), and ctrl+o
// (Detailed) expands them all.
func renderUserShell(it *state.Item, c transcript.RenderCtx) []string {
	return shellBlock(userShellOf(it), c, !c.O.Detailed && !latestUserShell(it, c.S))
}

// latestUserShell reports whether it is the session's latest user_shell
// item.
func latestUserShell(it *state.Item, s *state.Session) bool {
	if s == nil {
		return true
	}
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == state.ItemUserShell {
			return items[i].ID == it.ID
		}
	}
	return true
}

// shellHeader is the command row, as Claude Code 2.1.336 draws it: `! `
// in the shell colour and the command, on the bash band.
func shellHeader(command string, c transcript.RenderCtx) []string {
	return transcript.UserPrompt(command, c.W, c.O, transcript.UserPromptStyle{Glyph: true, Bang: true})
}

// savedPreviewSize is the size of a saved output's preview, as Claude
// Code names it ("Preview (first 2KB):"; application.persistPreviewChars).
const savedPreviewSize = 2000

// shellBlock renders a finished command as Claude Code does: one output
// stream under `⎿`, in the error colour when the command failed (Claude
// Code reports the output of a failed command as stderr), untruncated
// unless collapsed; `(Bash completed with no output)` for a quiet
// success, `(No output)` for a quiet failure; no exit code and no note on
// a timeout or a cut. A saved output shows what Claude Code shows of its
// <persisted-output> block (an empty first row, `Output too large (…).
// Full output saved to: <path>`, a blank row, `Preview (first 2KB):`, the
// preview, `...`); a command moved to the background shows its report.
func shellBlock(u userShell, c transcript.RenderCtx, collapse bool) []string {
	th := c.O.Theme
	out := shellHeader(u.Command, c)
	avail := max(c.W-transcript.ResultIndent, 1)
	failed := (u.ExitCode != 0 || u.TimedOut) && u.Background == ""
	text := u.Stdout + u.Stderr // older items kept the streams apart
	if u.OutputFile != "" {
		head := "Output too large (" + formatFileSize(u.OutputSize) + "). Full output saved to: " + u.OutputFile
		if u.OutputCut > 0 {
			head = "Output exceeded the " + formatFileSize(u.OutputCut) + " persist limit; only the first " +
				formatFileSize(u.OutputCut) + " were saved to: " + u.OutputFile
		}
		text = "\n" + head + "\n\nPreview (first " + formatFileSize(savedPreviewSize) + "):\n" + u.Stdout
		if u.PreviewMore {
			text += "\n..."
		}
	}
	text = strings.TrimRight(term.Sanitize(text, term.ToolOutput), "\n")
	paint := func(s string) string {
		if failed {
			return th.Render(theme.Error, s)
		}
		return s
	}
	var rows []string
	if collapse && strings.TrimSpace(text) != "" {
		above, more := collapseOutput(text, c.W)
		for _, ln := range above {
			rows = append(rows, paint(ln))
		}
		if more > 0 {
			rows = append(rows, th.Render(theme.Subtle, c.O.Glyphs.Ellipsis+" +"+strconv.Itoa(more)+" "+plural(more, "line")))
		}
		return append(out, transcript.ResultRows(c, rows)...)
	}
	for _, ln := range strings.Split(text, "\n") {
		if strings.TrimSpace(text) == "" {
			break
		}
		for _, wl := range term.Wrap(ln, avail) {
			rows = append(rows, paint(wl))
		}
	}
	if len(rows) == 0 {
		if failed {
			rows = append(rows, th.Render(theme.Subtle, "(No output)"))
		} else {
			rows = append(rows, "(Bash completed with no output)")
		}
	}
	return append(out, transcript.ResultRows(c, rows)...)
}

// collapseOutput is Claude Code 2.1.336's collapsed command output (lka
// with its row splitter E): the text, its trailing white space trimmed,
// is cut into rows of cols-10 cells (at least 10; a longer line is split
// hard, not at words), and the first 3 rows are kept (4 when exactly 4
// rows), the kept block's trailing white space trimmed; more is the
// number of rows left out. A text longer than 3*12*(cols-10) characters
// is measured without cutting it all: more is then at least 1 and at
// least its line count, or its length over the row width, minus 3.
func collapseOutput(text string, cols int) (above []string, more int) {
	const shown, margin = 3, 10
	n := strings.TrimRightFunc(text, unicode.IsSpace)
	if n == "" {
		return nil, 0
	}
	width := max(cols-margin, 10)
	limit := shown * width * 4
	units := utf16Len(n)
	long := units > limit
	l := n
	if long {
		l = utf16Prefix(n, limit)
	}
	var rows []string
	for _, line := range strings.Split(l, "\n") {
		w := term.Width(line)
		if w <= width {
			rows = append(rows, strings.TrimRightFunc(line, unicode.IsSpace))
			continue
		}
		for x := 0; x < w; x += width {
			rows = append(rows, strings.TrimRightFunc(ansi.Cut(line, x, x+width), unicode.IsSpace))
		}
	}
	keep, rest := min(shown, len(rows)), len(rows)-shown
	if rest == 1 {
		keep, rest = len(rows), 0
	}
	above = strings.Split(strings.TrimRightFunc(strings.Join(rows[:keep], "\n"), unicode.IsSpace), "\n")
	more = max(0, rest)
	if long {
		h := max(strings.Count(n, "\n")+1, (utf16Len(term.StripANSI(n))+width-1)/width)
		more = max(1, more, h-shown)
	}
	return above, more
}

// utf16Len counts s in UTF-16 code units (JavaScript's length).
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// utf16Prefix is the first n UTF-16 code units of s (a pair is not
// split).
func utf16Prefix(s string, n int) string {
	u := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if u+w > n {
			return s[:i]
		}
		u += w
	}
	return s
}

// formatFileSize is Claude Code's size formatter: "1023 bytes",
// "106.3KB", "1.5MB".
func formatFileSize(n int64) string {
	fixed := func(v float64) string { return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") }
	below := func(v float64) bool {
		f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 1, 64), 64)
		return f < 1024
	}
	kb := float64(n) / 1024
	switch {
	case kb < 1:
		return strconv.FormatInt(n, 10) + " bytes"
	case below(kb):
		return fixed(kb) + "KB"
	case below(kb / 1024):
		return fixed(kb/1024) + "MB"
	}
	return fixed(kb/1024/1024) + "GB"
}

// runningBang is this client's running "!" command, or nil.
func (m *Model) runningBang() *shellRun {
	for _, run := range feature[shellRuns](m, "shell").runs {
		if run.result == nil {
			return run
		}
	}
	return nil
}

// bangBackgroundHint is the hint under a running "!" command, "" when
// the daemon cannot move it or this client may not ask.
func (m *Model) bangBackgroundHint() string {
	if !m.gate(string(GateShellBackground)) || !m.o.Role.CanSubmit() {
		return ""
	}
	return m.backgroundKeyHint()
}

// shellHolding reports a "!" command of this client that is running, or
// whose answering turn has not started yet: Claude Code holds typed input
// until then (afterwards the answering turn is an ordinary running turn,
// which takes queued prompts at its tool rounds).
func (m *Model) shellHolding() bool {
	st := feature[shellRuns](m, "shell")
	for _, run := range st.runs {
		if run.result == nil {
			return true
		}
	}
	for id := range st.replies {
		if t := m.s.Turn(id); t == nil || t.Status == state.TurnQueued {
			return true
		}
	}
	return false
}

// shellPending reports a "!" command of this client, or its answering
// turn, that is not over: queued commands and "!" input wait for it.
func (m *Model) shellPending() bool {
	if m.shellHolding() {
		return true
	}
	for id := range feature[shellRuns](m, "shell").replies {
		if t := m.s.Turn(id); t != nil && state.IsActiveTurn(t.Status) {
			return true
		}
	}
	return false
}

// cancelShell stops this client's running "!" command (Esc), when the
// daemon can. It reports whether there was one to stop.
func (m *Model) cancelShell() (tea.Cmd, bool) {
	if !m.gate(string(GateShellRespond)) || !m.o.Role.CanSubmit() {
		return nil, false
	}
	for _, run := range feature[shellRuns](m, "shell").runs {
		if run.result != nil {
			continue
		}
		link, ctx, sid, key := m.o.Link, m.ctx, m.s.ID(), run.key
		return m.rpc("session.shell_cancel", run.command, func() (any, error) {
			return nil, link.Call(ctx, "session.shell_cancel", map[string]any{"session_id": sid, "idempotency_key": key}, nil)
		}), true
	}
	return nil, false
}
