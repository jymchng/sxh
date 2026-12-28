package app

import (
	"encoding/json"
	"errors"
	skillsdlg "github.com/sxh-io/sxh/internal/tui/dialogs/skills"
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Local command records (feature local_commands). Claude Code 2.1.336
// keeps a slash command that runs in the client, and its output, in the
// conversation: the transcript shows
//
//	❯ /export notes
//	  ⎿  Conversation exported to /…/notes.txt
//
// the command on the user-message band and the output under the result
// connector, each run staying in the transcript, after a resume too, and
// the model sees them with the next request. sxh records them with
// session.record_local_command as local_command items; a daemon without
// the feature gets the old temporary notice instead.

// GateLocalCommands opens session.record_local_command.
const GateLocalCommands daemonlink.Gate = "local_commands"

// GateLocalCommandDisplay opens session.record_local_command {display}.
const GateLocalCommandDisplay daemonlink.Gate = "local_command_display"

// GateLocalCommandDisplayOnly opens session.record_local_command
// {display: "displayOnly", meta}.
const GateLocalCommandDisplayOnly daemonlink.Gate = "local_command_display_only"

// GateLocalCommandMeta is session.record_local_command {meta}.
const GateLocalCommandMeta daemonlink.Gate = "local_command_meta"

// ItemLocalCommand is the item type of a local command record.
const ItemLocalCommand = "local_command"

func init() {
	daemonlink.RegisterGate(GateLocalCommands, []string{"session.record_local_command"})
	transcript.RegisterItemRenderer(ItemLocalCommand, renderLocalCommand)
	RegisterLiveRows(func(m *Model, w int) []string { return m.localCommandLiveRows(w) })
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		m.pruneLocalCommands()
		return nil
	})
}

// localCommand is the content of a local_command item.
type localCommand struct {
	Command string  `json:"command"`
	Args    string  `json:"args"`
	Stdout  *string `json:"stdout"`
	Stderr  *string `json:"stderr"`
	Display string  `json:"display,omitempty"`
	// Retry: a retry grant of /permissions (permission.blocked.retry).
	Retry *transcript.RetryGrant `json:"retry,omitempty"`
	// Notice is shown under the command line, above the output.
	Notice string `json:"notice,omitempty"`
}

func localCommandOf(it *state.Item) localCommand {
	var c localCommand
	_ = json.Unmarshal(it.Content, &c)
	return c
}

// clearRecord reports the record of a /clear that worked. Claude Code
// 2.1.358 keeps it in the new session for the model and draws no row
// for it: the screen after /clear is the banner and nothing else (live,
// 2026-12-28, captures/cc-2.1.358/slash-dialogs/clear-after.txt; 2.1.351
// still drew "❯ /clear").
func (c localCommand) clearRecord() bool {
	if c.Command != "clear" || c.Retry != nil || c.Notice != "" || c.Stderr != nil {
		return false
	}
	return c.Stdout == nil || strings.TrimSpace(*c.Stdout) == ""
}

// line is the command as typed: "/export notes".
func (c localCommand) line() string {
	return strings.TrimSpace("/" + c.Command + " " + c.Args)
}

// localRecord is a record this client sent and has not seen land yet.
type localRecord struct {
	key    string
	cmd    localCommand
	itemID string // set once the daemon took it
}

type localRecords struct{ recs []*localRecord }

// recordLocalCommand keeps "/command args" and its output in the
// conversation. Without the feature, or when the daemon refuses the
// record, fallback reports the output the old way.
func (m *Model) recordLocalCommand(command, args, output string, isErr bool, fallback func(m *Model) tea.Cmd) tea.Cmd {
	o := recUser
	if isErr {
		o = recStderr
	}
	return m.record(command, args, output, o, fallback)
}

// recOpts says how a record is kept.
type recOpts uint8

// gateLocalCommandMeta: session.record_local_command {meta}.
const gateLocalCommandMeta = "local_command_meta"

const (
	// recUser is Claude Code's default onDone display: the caveat, the
	// command and the output as user messages.
	recUser recOpts = 0
	// recStderr: the output is <local-command-stderr> (a command that
	// failed), drawn in the error colour.
	recStderr recOpts = 1 << iota
	// recSystem is onDone({display: "system"}): system local_command
	// messages, sent to the model without the caveat (feature
	// local_command_display; an older daemon records it as recUser).
	recSystem
	// recDisplayOnly is onDone({display: "displayOnly"}) (recordDisplayOnly).
	recDisplayOnly
)

// record keeps "/command args" and its outcome in the conversation as
// Claude Code 2.1.336 does (docs/cc-parity/local-command-records.md).
// Without the local_commands feature, or when the daemon refuses the
// record, fallback reports the outcome the old way (a toast or a notice).
func (m *Model) record(command, args, output string, o recOpts, fallback func(m *Model) tea.Cmd) tea.Cmd {
	return m.recordFull(command, args, output, "", o, nil, fallback)
}

// recordMeta is record with Claude Code's metaMessages: texts the model
// reads after the record, not shown (feature local_command_meta; an
// older daemon gets the record without them).
func (m *Model) recordMeta(command, args, output string, o recOpts, fallback func(m *Model) tea.Cmd, meta []string) tea.Cmd {
	return m.recordFull(command, args, output, "", o, meta, fallback)
}

// recordDisplayOnly is Claude Code's onDone(output, {display:
// "displayOnly", metaMessages: [meta]}) (/context): the output is shown
// only and the model reads meta (feature local_command_display_only);
// without the feature, fallback.
func (m *Model) recordDisplayOnly(command, args, output, meta string, fallback func(m *Model) tea.Cmd) tea.Cmd {
	if !m.gate(string(GateLocalCommandDisplayOnly)) {
		if fallback == nil {
			return nil
		}
		return fallback(m)
	}
	var ms []string
	if strings.TrimSpace(meta) != "" {
		ms = []string{meta}
	}
	return m.recordFull(command, args, output, "", recDisplayOnly, ms, fallback)
}

// recordWithNotice records a command whose run told the user something
// (the notice, under the command line): a forked /code-review that
// reuses the level typed last.
func (m *Model) recordWithNotice(command, args, output, notice string, fallback func(m *Model) tea.Cmd) tea.Cmd {
	return m.recordFull(command, args, output, notice, recUser, nil, fallback)
}

// midTurnResultFor is how long the outcome of a command run while a turn
// runs stays on the notifications row (Claude Code 2.1.339's notification
// timeout; measured live 2026-12-10: "Cancelled" of /effort went after
// about 8 s).
const midTurnResultFor = 8 * time.Second

// midTurnResult shows the outcome of a command run while a turn runs as
// Claude Code 2.1.339 does: a transient notice on the notifications row
// (right of the row above the prompt box, where "◐ medium · /effort"
// shows), not a record in the conversation. Its text is one row.
func (m *Model) midTurnResult(output string) {
	st := midTurnUI(m)
	if st.shown != nil {
		output, st.shown = *st.shown, nil
	}
	text := strings.Join(strings.Fields(output), " ")
	if text == "" {
		return
	}
	st.resultFor = ""
	if d := m.dlg.Top(); d != nil {
		st.resultFor = d.ID()
	}
	m.toasts.Show(text, m.now, midTurnResultFor)
}

// showMidTurn makes the notice of the next mid-turn result say text
// instead of the record ("" shows nothing). It does nothing when no turn
// runs (the record is kept as usual).
func (m *Model) showMidTurn(text string) {
	if m.busy() {
		midTurnUI(m).shown = &text
	}
}

// midTurnDismissals are Claude Code 2.1.341's onDone texts of the dialogs
// that close without a result. Its fullscreen screen drops them when no
// turn runs (no record, no notice); a dialog opened while a turn runs
// shows its text on the notifications row when dismissed (live,
// 2026-12-10). The Settings dialog's text depends on the command that
// opened it (settingsDismissed).
var midTurnDismissals = map[string]string{
	"help":        "Help dialog dismissed",
	"hooks":       "Hooks dialog dismissed",
	"permissions": "Permissions dialog dismissed",
	// /workflows (live 2.1.341: nothing when no turn runs).
	dialogs.WorkflowsID: "Dynamic workflows dialog dismissed",
	// /skills closed unchanged (live 2.1.341: nothing when no turn runs).
	skillsdlg.ID: "Skills dialog dismissed",
}

// settingsDismissed is the Settings dialog's dismissal text by the
// command that opened it: /status and /usage (/cost) "Settings dialog
// dismissed", /stats "Stats dialog dismissed", /config "Config dialog
// dismissed" (live 2.1.341).
func settingsDismissed(command string) string {
	switch command {
	case "stats":
		return "Stats dialog dismissed"
	case "config", "settings":
		return "Config dialog dismissed"
	case "status", "usage", "cost":
		return "Settings dialog dismissed"
	}
	return ""
}

// midTurnDismissed shows the dismissal text of dialog id when it closes
// while a turn runs, unless a result of its command already showed while
// it was open.
func (m *Model) midTurnDismissed(id, text string) {
	st := midTurnUI(m)
	if st.resultFor == id {
		st.resultFor = ""
		return
	}
	if text == "" || !m.busy() {
		return
	}
	m.toasts.Show(text, m.now, midTurnResultFor)
}

func (m *Model) recordFull(command, args, output, notice string, o recOpts, meta []string, fallback func(m *Model) tea.Cmd) tea.Cmd {
	// A command run while a turn runs (an immediate command) leaves no
	// record: its outcome is a transient notice (Claude Code 2.1.339).
	// Idle, it stays in the transcript.
	if m.busy() {
		m.midTurnResult(output)
		return nil
	}
	// The daemon refuses a blank meta message.
	meta = slices.DeleteFunc(slices.Clone(meta), func(s string) bool { return strings.TrimSpace(s) == "" })
	if !m.gate(string(GateLocalCommands)) {
		if fallback == nil {
			return nil
		}
		return fallback(m)
	}
	if fallback == nil {
		fallback = func(*Model) tea.Cmd { return nil }
	}
	c := localCommand{Command: command, Args: strings.TrimSpace(args), Notice: notice}
	stream := "stdout"
	if o&recStderr != 0 {
		c.Stderr, stream = &output, "stderr"
	} else {
		c.Stdout = &output
	}
	rec := &localRecord{key: newIdemKey(), cmd: c}
	st := feature[localRecords](m, "local_command")
	st.recs = append(st.recs, rec)
	link, ctx := m.o.Link, m.ctx
	params := map[string]any{"session_id": m.sid(), "command": command, "args": c.Args, stream: output, "idempotency_key": rec.key}
	switch {
	case o&recDisplayOnly != 0 && m.gate(string(GateLocalCommandDisplayOnly)):
		// Shown only; the model reads meta, if any (/context), or nothing
		// (/help <command>).
		params["display"] = "displayOnly"
		if len(meta) > 0 {
			params["meta"] = meta
		}
		rec.cmd.Display = "displayOnly"
	case o&(recSystem|recDisplayOnly) != 0 && m.gate(string(GateLocalCommandDisplay)):
		params["display"] = "system"
	}
	if o&recDisplayOnly == 0 && len(meta) > 0 && m.gate(gateLocalCommandMeta) {
		params["meta"] = meta
	}
	if notice != "" {
		params["notice"] = notice
	}
	return func() tea.Msg {
		var res struct {
			ItemID   string `json:"item_id"`
			Deferred bool   `json:"deferred"`
		}
		err := link.Call(ctx, "session.record_local_command", params, &res)
		return later(func(m *Model) tea.Cmd {
			st := feature[localRecords](m, "local_command")
			for i, r := range st.recs {
				if r != rec {
					continue
				}
				if err != nil || res.ItemID == "" {
					st.recs = append(st.recs[:i], st.recs[i+1:]...)
					return fallback(m)
				}
				r.itemID = res.ItemID
			}
			m.pruneLocalCommands()
			return nil
		})
	}
}

// noticeFallback is the temporary notice a daemon without the feature
// gets.
func noticeFallback(text string) func(m *Model) tea.Cmd {
	return func(m *Model) tea.Cmd { return m.Push(kit.NewNotice("notice", theme.Text, text)) }
}

// noticeLines is a notice of several lines in tok, for a daemon without
// the feature.
func noticeLines(tok theme.Token, lines ...string) func(m *Model) tea.Cmd {
	return func(m *Model) tea.Cmd { return m.Push(kit.NewNotice("notice", tok, lines...)) }
}

// toastFallback is the toast a daemon without the feature gets.
func toastFallback(text string, d time.Duration) func(m *Model) tea.Cmd {
	return func(m *Model) tea.Cmd {
		m.toast(text, d)
		return nil
	}
}

// recordFailed records a failed daemon call of a command as its stderr
// output ("<what> failed: <error>"), or toasts it (m.failed) without the
// feature.
func (m *Model) recordFailed(command, args, what string, err error) tea.Cmd {
	return m.record(command, args, what+" failed: "+err.Error(), recStderr, func(m *Model) tea.Cmd { return m.failed(what, err) })
}

// closeRecorders turn the closing of a dialog into its command's record
// (Claude Code's onDone when its panel closes); toast is the dialog's
// close toast. Without one, a close shows its toast as before.
var closeRecorders = map[string]func(m *Model, toast string) tea.Cmd{}

// onDialogClose records a closed dialog's outcome; it reports whether a
// recorder took the close (update.go then shows no toast).
func (m *Model) onDialogClose(id, toast string) (tea.Cmd, bool) {
	f, ok := closeRecorders[id]
	if !ok {
		return nil, false
	}
	return f(m, toast), true
}

// dialogOpener is the slash command that opened a dialog: its outcome,
// when the dialog closes, is kept as that command's record.
type dialogOpener struct {
	command, args string
	// changes are the outcomes gathered while the dialog was open (the
	// settings /config changed), kept together when it closes; keys
	// name them (one line per /config row).
	changes []string
	keys    []string
}

type dialogOpeners struct{ by map[string]*dialogOpener }

// openedBy notes that the dialog id is (about to be) opened by
// "/command args".
func (m *Model) openedBy(id, command, args string) {
	st := feature[dialogOpeners](m, "dialog_openers")
	if st.by == nil {
		st.by = map[string]*dialogOpener{}
	}
	st.by[id] = &dialogOpener{command: command, args: strings.TrimSpace(args)}
}

// opener is the command that opened the dialog id (nil when it was opened
// another way).
func (m *Model) opener(id string) *dialogOpener {
	return feature[dialogOpeners](m, "dialog_openers").by[id]
}

// takeOpener is opener, forgotten.
func (m *Model) takeOpener(id string) *dialogOpener {
	st := feature[dialogOpeners](m, "dialog_openers")
	o := st.by[id]
	delete(st.by, id)
	return o
}

// recordOnClose makes the closing of dialog id a record of the command
// that opened it: out gives the output and how it is kept (keep false:
// nothing is kept). A dialog opened another way shows its close toast.
func recordOnClose(id string, out func(m *Model, o *dialogOpener, toast string) (text string, opts recOpts, keep bool)) {
	closeRecorders[id] = func(m *Model, toast string) tea.Cmd {
		o := m.takeOpener(id)
		if o == nil {
			if toast != "" {
				m.toast(toast, 4*time.Second)
			}
			return nil
		}
		text, opts, keep := out(m, o, toast)
		if !keep {
			if toast != "" && !m.gate(string(GateLocalCommands)) {
				m.toast(toast, 4*time.Second)
			}
			return nil
		}
		fb := func(*Model) tea.Cmd { return nil }
		if toast != "" {
			fb = toastFallback(toast, 4*time.Second)
		}
		return m.record(o.command, o.args, text, opts, fb)
	}
}

// errText is the daemon's reason for refusing a call (its message, not
// the RPC wrapper). A generic message ("invalid params") with a text
// detail gives the detail ("Path x was not found.").
func errText(err error) string {
	var re *daemonlink.RPCError
	if errors.As(err, &re) {
		if d, ok := re.Data.(string); ok && strings.TrimSpace(d) != "" && (re.Message == "" || re.Message == "invalid params") {
			return d
		}
		if re.Message != "" {
			return re.Message
		}
	}
	return err.Error()
}

// pruneLocalCommands drops the records whose item is in the mirror.
func (m *Model) pruneLocalCommands() {
	st := feature[localRecords](m, "local_command")
	if len(st.recs) == 0 {
		return
	}
	keep := st.recs[:0]
	for _, r := range st.recs {
		if r.itemID != "" && m.s.Item(r.itemID) != nil {
			continue
		}
		keep = append(keep, r)
	}
	st.recs = keep
}

// localCommandLiveRows shows the records not in the transcript yet (sent,
// or deferred until the running turn ends), as they will look there.
func (m *Model) localCommandLiveRows(w int) []string {
	st := feature[localRecords](m, "local_command")
	if len(st.recs) == 0 {
		return nil
	}
	c := transcript.RenderCtx{S: m.s, W: w, O: m.trOptions()}
	var out []string
	for _, r := range st.recs {
		rows := localCommandBlock(r.cmd, c)
		if len(rows) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, rows...)
	}
	return out
}

func renderLocalCommand(it *state.Item, c transcript.RenderCtx) []string {
	return localCommandBlock(localCommandOf(it), c)
}

// dimRecords says which outputs of a command Claude Code draws dim
// (its Fe.dim output; the record keeps the plain text).
var dimRecords = map[string]func(text string) bool{}

// styleRecords style parts of a command's output as Claude Code does
// (its Fe.bold paths, a dim suffix); the record keeps the plain text.
// The function gets one output line and returns it styled.
var styleRecords = map[string]func(th *theme.Theme, line string) string{}

// styleMatches styles the submatches of re in line with bold.
func styleMatches(th *theme.Theme, re *regexp.Regexp, line string) string {
	m := re.FindStringSubmatchIndex(line)
	if m == nil {
		return line
	}
	bold := th.Spec(theme.Text).Merge(theme.Spec{Bold: true})
	var b strings.Builder
	at := 0
	for i := 2; i+1 < len(m); i += 2 {
		if m[i] < 0 || m[i] < at {
			continue
		}
		b.WriteString(line[at:m[i]])
		b.WriteString(bold.Render(line[m[i]:m[i+1]]))
		at = m[i+1]
	}
	b.WriteString(line[at:])
	return b.String()
}

// localCommandBlock renders a record as Claude Code 2.1.336 does: the
// command on the user-message band ("❯ /export notes"), then the output
// under "⎿" in the text colour (stderr in the error colour), wrapped.
func localCommandBlock(lc localCommand, c transcript.RenderCtx) []string {
	if lc.clearRecord() {
		return nil
	}
	if lc.Retry != nil {
		switch {
		case lc.Retry.Hidden:
			return nil // the grant held for the next prompt
		case !lc.Retry.Record:
			return transcript.RetryNotice(*lc.Retry, c)
		}
		// The /permissions record after the notice: a command record.
	}
	if lc.Command == "clear" && lc.Stderr == nil && (lc.Stdout == nil || *lc.Stdout == "") {
		// Claude Code 2.1.358 draws no row for the /clear that opened
		// the conversation (live, captures cc-2.1.358/clear; 2.1.341
		// drew `❯ /clear`). The record is still the model's to read.
		return nil
	}
	th := c.O.Theme
	out := transcript.UserPrompt(lc.line(), c.W, c.O, transcript.UserPromptStyle{Glyph: true, Plain: true})
	if lc.Notice != "" {
		out = append(out, transcript.NoticeRow(lc.Notice, c)...)
	}
	text, failed := "", false
	switch {
	case lc.Stdout != nil:
		text = *lc.Stdout
	case lc.Stderr != nil:
		text, failed = *lc.Stderr, true
	}
	if lc.Display == "displayOnly" {
		// A display-only record (/context) keeps its colours.
		text = strings.TrimRight(sanitizeKeepSGR(text), "\n")
	} else {
		text = strings.TrimRight(term.Sanitize(text, term.ToolOutput), "\n")
	}
	if strings.TrimSpace(text) == "" {
		return out
	}
	avail := max(c.W-transcript.ResultIndent, 1)
	dim := !failed && dimRecords[lc.Command] != nil && dimRecords[lc.Command](text)
	style := styleRecords[lc.Command]
	if !failed && !dim && style == nil && lc.Display != "displayOnly" {
		// Claude Code renders the output with its Markdown component:
		// inline code, bold and italics styled, the lines as written.
		return append(out, transcript.ResultRows(c, transcript.CommandOutputLines(text, avail, c.O))...)
	}
	var rows []string
	for _, ln := range strings.Split(text, "\n") {
		if style != nil && !failed && !dim {
			ln = style(th, ln)
		}
		for _, wl := range term.WrapWords(ln, avail) {
			if failed {
				wl = th.Render(theme.Error, wl)
			} else if dim {
				wl = th.Render(theme.Subtle, wl)
			}
			rows = append(rows, wl)
		}
	}
	return append(out, transcript.ResultRows(c, rows)...)
}
