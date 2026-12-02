package dialogs

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// DecideIntent asks the app to decide an approval (permission.approve /
// permission.deny). CancelTurn additionally cancels the turn after a
// denial (PERM-04: "No" without a comment, or Esc, stops the turn).
type DecideIntent struct {
	ApprovalID string
	TurnID     string
	Approve    bool
	Note       string
	Scope      string // "" = once
	CancelTurn bool
}

// GateGrantScopes is the feature gate name for "don't ask again" options
// (daemonlink.GateGrantScopes; duplicated as a string to keep dialogs free
// of daemonlink).
const GateGrantScopes = "permission_grants"

// PermissionOptions configure a permission prompt.
type PermissionOptions struct {
	ClientID   string // our client id: decisions by others produce a toast
	CanApprove bool   // role may decide
	Role       string // shown to observers
}

// Permission is the permission prompt pane (design §2.4.1, PERM-01..06).
type Permission struct {
	id     string
	o      PermissionOptions
	sel    *Select
	scopes []string // option index 1..len(scopes) map to these grant scopes
	sent   bool     // a decision is in flight; input is ignored
}

// NewPermission builds the prompt for approval a. The options are fixed at
// creation: grant scopes appear only when the daemon advertises grants and
// the request carries scopes (never client-invented rules).
func NewPermission(env Env, a *state.Approval, o PermissionOptions) *Permission {
	p := &Permission{id: PermissionID(a.ID), o: o}
	opts := []Option{{Label: "Yes", Value: "yes"}}
	if env.HasGate(GateGrantScopes) {
		for _, sc := range a.Scopes {
			if sc == "" || sc == "once" {
				continue
			}
			p.scopes = append(p.scopes, sc)
			opts = append(opts, Option{Label: "Yes, and don't ask again " + scopeLabel(sc, a), Value: "scope:" + sc})
		}
	}
	opts = append(opts, Option{Label: "No", Value: "no"})
	p.sel = NewSelect(opts)
	p.sel.Inert = !o.CanApprove
	return p
}

// PermissionID is the dialog id for an approval.
func PermissionID(approvalID string) string { return "permission:" + approvalID }

func scopeLabel(scope string, a *state.Approval) string {
	switch scope {
	case "session":
		return "for " + toolNoun(a.Tool) + " this session"
	case "workspace", "project":
		return "for " + toolNoun(a.Tool) + " in this workspace"
	}
	return "(" + scope + ")"
}

func toolNoun(tool string) string {
	switch tool {
	case "execute_shell":
		return "this command"
	case "edit_file", "write_file":
		return "file edits"
	}
	return tool
}

func (p *Permission) approvalID() string { return strings.TrimPrefix(p.id, "permission:") }

func (p *Permission) ID() string           { return p.id }
func (p *Permission) Placement() Placement { return Pane }
func (p *Permission) Modal() bool          { return true }
func (p *Permission) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Confirm, keymap.Select}
}

func (p *Permission) disabled(env Env) bool {
	return p.sent || env.Session == nil || env.Session.Conn().State != state.ConnConnected
}

// HandleAction implements Dialog.
func (p *Permission) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	ap := p.approval(env)
	if ap == nil {
		return true, Close(p.id, "")
	}
	if a == keymap.ConfirmAmend {
		if p.sel.Inert || p.disabled(env) {
			return true, nil
		}
		if p.sel.Editing >= 0 {
			p.sel.Editing, p.sel.Field = -1, ""
			return true, nil
		}
		if o, ok := p.sel.Current(); ok && (o.Value == "yes" || o.Value == "no") {
			p.sel.Editing = p.sel.Cursor
			if o.Value == "yes" {
				p.sel.FieldLabel = "Yes, "
			} else {
				p.sel.FieldLabel = "No, "
			}
		}
		return true, nil
	}
	if a == keymap.SelectCancel && p.sel.Editing >= 0 {
		p.sel.Editing, p.sel.Field = -1, ""
		return true, nil
	}
	if p.disabled(env) && a != keymap.SelectCancel {
		return a == keymap.SelectAccept || a == keymap.SelectChoose || a == keymap.SelectPrev || a == keymap.SelectNext, nil
	}
	switch p.sel.Action(a, key) {
	case SelectNone:
		return false, nil
	case SelectMoved:
		return true, nil
	case SelectCancel:
		if p.sel.Inert || p.disabled(env) {
			// Observers just dismiss the pane; the request stays pending.
			return true, Close(p.id, "")
		}
		p.sent = true
		return true, intent(DecideIntent{ApprovalID: ap.ID, TurnID: ap.TurnID, Approve: false, Note: "cancelled by user", CancelTurn: true})
	case SelectChosen:
		o, _ := p.sel.Current()
		note := ""
		if p.sel.Editing == p.sel.Cursor {
			note = strings.TrimSpace(p.sel.Field)
		}
		d := DecideIntent{ApprovalID: ap.ID, TurnID: ap.TurnID, Note: note}
		switch {
		case o.Value == "yes":
			d.Approve = true
		case strings.HasPrefix(o.Value, "scope:"):
			d.Approve, d.Scope = true, strings.TrimPrefix(o.Value, "scope:")
		default:
			d.CancelTurn = note == ""
		}
		p.sent = true
		return true, intent(d)
	}
	return false, nil
}

func intent(m tea.Msg) tea.Cmd { return func() tea.Msg { return m } }

// HandleKey implements Dialog: text input for the amend field.
func (p *Permission) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if p.sel.Editing < 0 {
		return false, nil
	}
	switch msg.String() {
	case "backspace":
		return p.sel.Type("", true), nil
	case "space":
		return p.sel.Type(" ", false), nil
	}
	if msg.Text != "" {
		return p.sel.Type(msg.Text, false), nil
	}
	return false, nil
}

// Paste adds pasted text to the amend field.
func (p *Permission) Paste(text string) bool { return p.sel.Type(text, false) }

// Failed re-enables input after a failed decision RPC.
func (p *Permission) Failed() { p.sent = false }

func (p *Permission) approval(env Env) *state.Approval {
	if env.Session == nil {
		return nil
	}
	return env.Session.Approval(p.approvalID())
}

// Sync closes the pane when the request is no longer pending, with a toast
// when someone else decided it or it expired (PERM-06).
func (p *Permission) Sync(env Env, ch state.Change) tea.Cmd {
	a := p.approval(env)
	if a == nil {
		return Close(p.id, "")
	}
	if a.Pending() {
		return nil
	}
	toast := ""
	switch {
	case a.State == state.ApprovalExpired:
		toast = "Approval expired"
	case a.ResolvedBy != "" && a.ResolvedBy != p.o.ClientID:
		verb := "Approved"
		if a.State != state.ApprovalApproved {
			verb = "Denied"
		}
		toast = fmt.Sprintf("%s by %s", verb, a.ResolvedBy)
		if a.ResolvedAt != nil {
			toast += " at " + anim.FormatClock(a.ResolvedAt.Local(), false)
		}
	}
	return Close(p.id, toast)
}

// Height implements Dialog.
func (p *Permission) Height(env Env, w int) int { return len(p.View(env, w, 1<<20)) }

// View implements Dialog.
func (p *Permission) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	a := p.approval(env)
	if a == nil {
		return nil
	}
	var call *state.Item
	if env.Session != nil && a.CallID != "" {
		call = env.Session.ToolCallItem(a.CallID)
	}
	var args json.RawMessage
	if call != nil {
		_, _, args = call.ToolCall()
	} else if len(a.Input) > 0 {
		args = a.Input
	}
	sp := describe(a, args)

	var head, subj, body []string
	title := sp.title
	head = append(head, " "+th.RenderMerged(term.Truncate(title, w-2), theme.Suggestion, theme.TextStrong))
	if a.Summary != "" {
		head = append(head, Indent(term.Sanitize(a.Summary, term.Prose), w, 1)...)
	}
	head = append(head, Dashed(env, w))
	hidden := term.HiddenChars(sp.subject)
	subject := term.Sanitize(sp.subject, term.Subject)
	switch sp.kind {
	case "diff":
		subj = sp.render(th, w)
	default:
		lines := strings.Split(subject, "\n")
		gutter := ""
		wrapped := false
		for _, l := range lines {
			if term.Width(l) > w-2 {
				wrapped = true
			}
		}
		if wrapped || len(lines) > 1 {
			gutter = th.Render(theme.Subtle, "│") + " "
		}
		const maxLines = 12
		for i, l := range lines {
			if i == maxLines {
				subj = append(subj, " "+th.Render(theme.Subtle, fmt.Sprintf("… +%d lines", len(lines)-maxLines)))
				break
			}
			for _, wl := range term.Wrap(l, max1(w-1-term.Width(gutter))) {
				subj = append(subj, " "+gutter+highlightEscapes(th, wl))
			}
		}
	}
	body = append(body, Dashed(env, w))
	if len(hidden) > 0 {
		var names []string
		for _, r := range hidden {
			names = append(names, fmt.Sprintf("U+%04X", r))
		}
		noun := "a hidden character"
		if len(hidden) > 1 {
			noun = "hidden characters"
		}
		body = append(body, " "+th.Render(theme.Warning, g.Warning+" This "+sp.noun+" contains "+noun+" ("+strings.Join(names, ", ")+")"))
	}
	reason := sp.reason
	if left := a.ExpiresAt.Sub(env.Now); !a.ExpiresAt.IsZero() && left < 5*time.Minute {
		if left < 0 {
			left = 0
		}
		exp := "expires in " + anim.FormatElapsed(left.Truncate(time.Second))
		if reason == "" {
			reason = exp
		} else {
			reason += " · " + exp
		}
	}
	var extra []string // dropped first when the pane does not fit
	if reason != "" {
		extra = append(extra, Indent(reason, w, 1)...)
	}
	extra = append(extra, "")
	var ask []string
	ask = append(ask, Indent(sp.question, w, 1)...)
	ask = append(ask, p.sel.View(th, g, w)...)

	hint := "Esc to cancel · Tab to amend"
	switch {
	case !p.o.CanApprove:
		role := p.o.Role
		if role == "" {
			role = "observer"
		}
		hint = "Waiting for an approver · you are attached as " + role
	case env.Session != nil && env.Session.Conn().State != state.ConnConnected:
		hint = "Decisions are disabled while disconnected from sxhd"
	case p.sent:
		hint = "Sending decision…"
	case p.sel.Editing >= 0:
		hint = "Enter to send · Esc to go back"
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: hint}
	// When the pane does not fit, the subject shrinks first, then the
	// reason and spacing go, so the question and the options stay visible.
	fixed := f.Height(0) + len(head) + len(body) + len(ask)
	if h > 0 && fixed+len(extra)+len(subj) > h {
		if fixed+len(extra)+min(len(subj), 2) > h {
			extra = nil
		}
		if room := h - fixed - len(extra); len(subj) > room {
			if room <= 1 {
				subj = subj[:1]
			} else {
				keep := room - 1
				subj = append(subj[:keep:keep], " "+th.Render(theme.Subtle, fmt.Sprintf("… +%d lines", len(subj)-keep)))
			}
		}
	}
	var all []string
	for _, part := range [][]string{head, subj, body, extra, ask} {
		all = append(all, part...)
	}
	return f.Render(env, all, w, h)
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

// highlightEscapes colours visible escapes (`\u{202E}`, `\e`, `\x07`) that
// term.Sanitize(Subject) produced, in the Error colour (design §6.4).
func highlightEscapes(th *theme.Theme, s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		j := strings.IndexByte(s[i:], '\\')
		if j < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i : i+j])
		i += j
		n := escapeLen(s[i:])
		if n == 0 {
			b.WriteByte('\\')
			i++
			continue
		}
		b.WriteString(th.Render(theme.Error, s[i:i+n]))
		i += n
	}
	return b.String()
}

func escapeLen(s string) int {
	switch {
	case strings.HasPrefix(s, `\u{`):
		if k := strings.IndexByte(s, '}'); k > 0 {
			return k + 1
		}
	case strings.HasPrefix(s, `\e`):
		return 2
	case strings.HasPrefix(s, `\x`) && len(s) >= 4:
		return 4
	}
	return 0
}

// spec is the tool-specific text of a prompt.
type spec struct {
	title, subject, reason, question, noun string
	kind                                   string // "" | "diff"
	path, old, new                         string
	create                                 bool
}

func describe(a *state.Approval, args json.RawMessage) spec {
	var in struct {
		Command   string `json:"command"`
		Path      string `json:"path"`
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
		Content   string `json:"content"`
	}
	_ = json.Unmarshal(args, &in)
	path := in.Path
	if path == "" {
		path = a.Resource
	}
	base := filepath.Base(path)
	switch a.Tool {
	case "execute_shell":
		return spec{title: "Bash command", subject: in.Command, reason: "This command requires approval",
			question: "Do you want to proceed?", noun: "command"}
	case "edit_file":
		return spec{title: "Edit file", kind: "diff", subject: in.OldString + "\n" + in.NewString, path: path,
			old: in.OldString, new: in.NewString, question: "Do you want to make this edit to " + base + "?", noun: "edit"}
	case "write_file":
		return spec{title: "Create file", kind: "diff", subject: in.Content, path: path, new: in.Content, create: true,
			question: "Do you want to create " + base + "?", noun: "file"}
	}
	subj := a.Tool
	if len(args) > 0 && string(args) != "null" {
		subj += "(" + compactJSON(args) + ")"
	} else if a.Resource != "" {
		subj += "(" + a.Resource + ")"
	}
	return spec{title: "Tool use", subject: subj, question: "Do you want to proceed?", noun: "request",
		reason: "This tool requires approval"}
}

func compactJSON(raw json.RawMessage) string {
	var v map[string]any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	var parts []string
	for _, k := range sortedKeys(v) {
		b, _ := json.Marshal(v[k])
		parts = append(parts, k+": "+string(b))
	}
	return strings.Join(parts, ", ")
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// render draws the file subject: the path (Subtle) then numbered lines
// (`-` removed, `+` added) with diff backgrounds. Line numbers are relative
// to the snippet: the daemon does not report file offsets yet.
func (sp spec) render(th *theme.Theme, w int) []string {
	out := []string{" " + th.Render(theme.Subtle, term.Truncate(term.Sanitize(sp.path, term.Inline), w-2))}
	var rows []diffRow
	if !sp.create {
		for i, l := range splitKeep(sp.old) {
			rows = append(rows, diffRow{n: i + 1, mark: '-', text: l})
		}
	}
	for i, l := range splitKeep(sp.new) {
		rows = append(rows, diffRow{n: i + 1, mark: '+', text: l})
	}
	digits := len(fmt.Sprint(len(rows)))
	const maxRows = 16
	for i, r := range rows {
		if i == maxRows {
			out = append(out, " "+th.Render(theme.Subtle, fmt.Sprintf("… +%d lines", len(rows)-maxRows)))
			break
		}
		num := fmt.Sprintf(" %*d ", digits, r.n)
		mark := string(r.mark)
		if sp.create {
			mark = " "
		}
		text := term.Sanitize(r.text, term.ToolOutput)
		avail := max1(w - term.Width(num) - 1)
		lines := term.Wrap(text, avail)
		if len(lines) == 0 {
			lines = []string{""}
		}
		for li, l := range lines {
			prefix := num + mark
			if li > 0 {
				prefix = strings.Repeat(" ", term.Width(num)+1)
			}
			row := term.PadRight(prefix+l, w)
			switch {
			case sp.create:
				out = append(out, row)
			case r.mark == '-':
				out = append(out, th.RenderMerged(row, theme.DiffRemovedBg))
			default:
				out = append(out, th.RenderMerged(row, theme.DiffAddedBg))
			}
		}
	}
	return out
}

type diffRow struct {
	n    int
	mark byte
	text string
}

func splitKeep(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
