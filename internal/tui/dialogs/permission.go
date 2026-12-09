package dialogs

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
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

// DecideExIntent is a decision DecideIntent cannot express: approve and
// switch the permission mode (then_mode, PERM-09), approve an amended
// input (PERM-05), or decide an approval of another session (a child
// agent's request or one picked in /approvals; PERM-18). The app sends it
// with permission.approve / permission.deny through Link.Call.
type DecideExIntent struct {
	ApprovalID string
	SessionID  string // the approval's session when it is not the attached one
	Approve    bool
	Note       string
	Scope      string
	ThenMode   string
	Input      json.RawMessage
	// Deny names the deny option chosen (state.DenyOption.ID), sent as a
	// true parameter of permission.deny.
	Deny string
}

// Gate names (daemonlink gates; strings keep dialogs free of daemonlink).
const (
	// GateGrantScopes: "don't ask again" options and then_mode.
	GateGrantScopes = "permission_grants"
	// GatePermissionAmend: approving an edited input (PERM-05).
	GatePermissionAmend = "permission_amend"
)

// ActionEditInput edits the request's input before approving (PERM-05).
const ActionEditInput keymap.Action = "confirm:editInput"

func init() {
	keymap.RegisterAction(keymap.ActionInfo{Name: ActionEditInput, Description: "Edit the command before approving it"})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Confirm, Keys: "ctrl+e", Action: ActionEditInput})
}

// thenAcceptEditsLabel is Claude Code's approve-and-switch option (tui/13).
const thenAcceptEditsLabel = "Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)"

// noLabel is the deny option: it stops the turn so the user can say what
// to do instead (Tab turns it into a comment that lets the turn go on).
const noLabel = "No, and tell sxh what to do differently (esc)"

// PermissionOptions configure a permission prompt.
type PermissionOptions struct {
	ClientID   string // our client id: decisions by others produce a toast
	CanApprove bool   // role may decide
	Role       string // shown to observers
	// Foreign is an approval of another session (a child agent's request
	// or one picked in /approvals). The pane shows this copy and decides
	// it with DecideExIntent; the app closes the pane when the decision
	// returns.
	Foreign *state.Approval
	// Agent attributes the request to a child agent (PERM-18).
	Agent string
}

// Permission is the permission prompt pane (design §2.4.1, PERM-01..06,
// PERM-09, PERM-15, PERM-18).
type Permission struct {
	id     string
	o      PermissionOptions
	sel    *Select
	scopes []string // legacy scope list (contract sketch D2)
	sent   bool     // a decision is in flight; input is ignored
	high   bool     // high risk: an approving option needs a second press
	armed  int      // option armed by the first press of a high-risk approval
	notice string   // one-line notice under the options
	// PERM-05 amend: the input field replacing the subject.
	editing bool
	edit    string
	editPos int // caret, in runes
}

// NewPermission builds the prompt for approval a. The options are fixed at
// creation from what the daemon offers: grant options and then_modes
// appear only when the daemon advertises grants (never client-invented
// rules). A high-risk request focuses "No".
func NewPermission(env Env, a *state.Approval, o PermissionOptions) *Permission {
	p := &Permission{id: PermissionID(a.ID), o: o, armed: -1}
	if a.OutsideReadsChoice() {
		p.sel = NewSelect(outsideReadsOptions(a))
		p.sel.Inert = !o.CanApprove
		return p
	}
	opts := []Option{{Label: "Yes", Value: "yes"}}
	if a.Tool == "Workflow" {
		opts[0].Label = "Yes, run it" // Claude Code's workflow prompt
	}
	if env.HasGate(GateGrantScopes) {
		for _, m := range a.ThenModes {
			if m == "acceptEdits" {
				opts = append(opts, Option{Label: thenAcceptEditsLabel, Value: "then:" + m})
			}
		}
		if len(a.GrantOptions) > 0 {
			for _, g := range a.GrantOptions {
				if g.Scope == "" || g.Scope == "once" {
					continue
				}
				label := term.Sanitize(g.Label, term.Inline)
				if label == "" {
					label = "Yes, and don't ask again (" + g.Scope + ")"
				}
				opts = append(opts, Option{Label: label, Value: "scope:" + g.Scope})
			}
		} else {
			for _, sc := range a.Scopes {
				if sc == "" || sc == "once" {
					continue
				}
				p.scopes = append(p.scopes, sc)
				opts = append(opts, Option{Label: "Yes, and don't ask again " + scopeLabel(sc, a), Value: "scope:" + sc})
			}
		}
	}
	opts = append(opts, Option{Label: noLabel, Value: "no"})
	p.sel = NewSelect(opts)
	p.high = a.Risk == state.RiskHigh
	if p.high {
		p.sel.Cursor = len(opts) - 1
	}
	p.sel.Inert = !o.CanApprove
	return p
}

// The answers of auto mode's choice about reads outside the working
// directories, in Claude Code 2.1.337's order and words (the daemon's
// labels when it sends them).
const (
	outsideReadsKeep  = "Yes, and keep allowing any reads outside the working directories"
	outsideReadsBlock = "No, and block reads outside the working directories from now on"
	outsideReadsAgain = "No, and ask again next time"
	outsideReadsOnce  = "Yes, but ask again next time"
	// outsideReadsBlockID is the deny option of "block from now on".
	outsideReadsBlockID = "block_outside_reads"
)

func outsideReadsOptions(a *state.Approval) []Option {
	keep, block, again, once := outsideReadsKeep, outsideReadsBlock, outsideReadsAgain, outsideReadsOnce
	label := func(dst *string, s string) {
		if s = term.Sanitize(s, term.Inline); s != "" {
			*dst = s
		}
	}
	for _, g := range a.GrantOptions {
		switch g.Scope {
		case state.ScopeOutsideReads:
			label(&keep, g.Label)
		case "once":
			label(&once, g.Label)
		}
	}
	for _, d := range a.DenyOptions {
		switch d.ID {
		case outsideReadsBlockID:
			label(&block, d.Label)
		case "":
			label(&again, d.Label)
		}
	}
	return []Option{
		{Label: keep, Value: "scope:" + state.ScopeOutsideReads},
		{Label: block, Value: "deny:" + outsideReadsBlockID},
		{Label: again, Value: "no"},
		{Label: once, Value: "yes"},
	}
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
	case "Bash":
		return "this command"
	case "Edit", "Write":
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

// Foreign reports whether the pane decides another session's approval.
func (p *Permission) Foreign() bool { return p.o.Foreign != nil }

func (p *Permission) disabled(env Env) bool {
	return p.sent || env.Session == nil || env.Session.Conn().State != state.ConnConnected
}

// thenOption returns the index of the approve-and-switch option (-1).
func (p *Permission) thenOption() int {
	for i, o := range p.sel.Options {
		if strings.HasPrefix(o.Value, "then:") {
			return i
		}
	}
	return -1
}

// HandleAction implements Dialog.
func (p *Permission) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	ap := p.approval(env)
	if ap == nil {
		return true, Close(p.id, "")
	}
	if p.editing {
		return p.editAction(env, ap, a)
	}
	switch a {
	case keymap.ConfirmAmend:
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
	case keymap.AppCycleMode:
		// Shift+Tab picks "Yes, and switch to accept edits" (PERM-09).
		i := p.thenOption()
		if i < 0 || p.sel.Inert || p.disabled(env) || p.sel.Editing >= 0 {
			return true, nil
		}
		p.sel.Cursor = i
		return true, p.choose(ap)
	case ActionEditInput:
		if p.sel.Inert || p.disabled(env) {
			return true, nil
		}
		return true, p.startEdit(env, ap)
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
		p.armed, p.notice = -1, ""
		return true, nil
	case SelectCancel:
		if p.sel.Inert || p.disabled(env) {
			// Observers just dismiss the pane; the request stays pending.
			return true, Close(p.id, "")
		}
		p.sent = true
		// A child's request: Esc denies that one call without stopping
		// the child (PERM-18).
		return true, p.emit(ap, DecideIntent{ApprovalID: ap.ID, TurnID: ap.TurnID, Note: "cancelled by user", CancelTurn: !p.Foreign()}, "", nil)
	case SelectChosen:
		return true, p.choose(ap)
	}
	return false, nil
}

// choose decides with the focused option.
func (p *Permission) choose(ap *state.Approval) tea.Cmd {
	o, _ := p.sel.Current()
	note := ""
	if p.sel.Editing == p.sel.Cursor {
		note = strings.TrimSpace(p.sel.Field)
	}
	d := DecideIntent{ApprovalID: ap.ID, TurnID: ap.TurnID, Note: note}
	thenMode := ""
	if ap.OutsideReadsChoice() {
		// Neither "No" of the choice stops the turn: the model is told
		// and goes on (Claude Code).
		p.sent = true
		switch {
		case o.Value == "yes":
			d.Approve = true
		case strings.HasPrefix(o.Value, "scope:"):
			d.Approve, d.Scope = true, strings.TrimPrefix(o.Value, "scope:")
		case strings.HasPrefix(o.Value, "deny:"):
			x := DecideExIntent{ApprovalID: ap.ID, Note: note, Deny: strings.TrimPrefix(o.Value, "deny:")}
			if p.Foreign() {
				x.SessionID = ap.SessionID
			}
			return intent(x)
		}
		return p.emit(ap, d, "", nil)
	}
	switch {
	case o.Value == "yes":
		d.Approve = true
	case strings.HasPrefix(o.Value, "scope:"):
		d.Approve, d.Scope = true, strings.TrimPrefix(o.Value, "scope:")
	case strings.HasPrefix(o.Value, "then:"):
		d.Approve, thenMode = true, strings.TrimPrefix(o.Value, "then:")
	default:
		d.CancelTurn = note == "" && !p.Foreign()
	}
	if d.Approve && p.high && p.armed != p.sel.Cursor {
		// PERM-15: a high-risk approval needs a second confirmation.
		p.armed = p.sel.Cursor
		p.notice = "High-risk request · press Enter again to approve"
		return nil
	}
	p.sent = true
	return p.emit(ap, d, thenMode, nil)
}

// emit turns a decision into the intent the app sends.
func (p *Permission) emit(ap *state.Approval, d DecideIntent, thenMode string, input json.RawMessage) tea.Cmd {
	if !p.Foreign() && thenMode == "" && len(input) == 0 {
		return intent(d)
	}
	x := DecideExIntent{ApprovalID: d.ApprovalID, Approve: d.Approve, Note: d.Note, Scope: d.Scope,
		ThenMode: thenMode, Input: input}
	if p.Foreign() {
		x.SessionID = ap.SessionID
	}
	return intent(x)
}

// startEdit opens the input field (PERM-05) when the daemon accepts an
// amended input; otherwise it names what is missing.
func (p *Permission) startEdit(env Env, ap *state.Approval) tea.Cmd {
	if !env.HasGate(GatePermissionAmend) {
		p.notice = "Editing the command before approving needs daemon " + GatePermissionAmend + " support"
		return nil
	}
	cmd, ok := shellCommand(ap, p.args(env, ap))
	if !ok {
		p.notice = "Only shell commands can be edited before approving"
		return nil
	}
	p.editing, p.edit, p.notice = true, cmd, ""
	p.editPos = len([]rune(cmd))
	return nil
}

func (p *Permission) editAction(env Env, ap *state.Approval, a keymap.Action) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectCancel, ActionEditInput:
		p.editing, p.edit = false, ""
		return true, nil
	case keymap.SelectAccept:
		if p.disabled(env) || strings.TrimSpace(p.edit) == "" {
			return true, nil
		}
		// The other fields of the input (description, timeout, …) stay.
		in := map[string]json.RawMessage{}
		_ = json.Unmarshal(p.args(env, ap), &in)
		in["command"], _ = json.Marshal(p.edit)
		raw, _ := json.Marshal(in)
		p.sent = true
		return true, p.emit(ap, DecideIntent{ApprovalID: ap.ID, TurnID: ap.TurnID, Approve: true}, "", raw)
	}
	return false, nil
}

func intent(m tea.Msg) tea.Cmd { return func() tea.Msg { return m } }

// HandleKey implements Dialog: text input for the comment and edit fields.
func (p *Permission) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if p.editing {
		r := []rune(p.edit)
		p.editPos = min(max(p.editPos, 0), len(r))
		switch msg.String() {
		case "backspace", "ctrl+h":
			if p.editPos > 0 {
				p.edit = string(append(r[:p.editPos-1:p.editPos-1], r[p.editPos:]...))
				p.editPos--
			}
		case "delete", "ctrl+d":
			if p.editPos < len(r) {
				p.edit = string(append(r[:p.editPos:p.editPos], r[p.editPos+1:]...))
			}
		case "left", "ctrl+b":
			p.editPos = max(p.editPos-1, 0)
		case "right", "ctrl+f":
			p.editPos = min(p.editPos+1, len(r))
		case "home", "ctrl+a":
			p.editPos = 0
		case "end":
			p.editPos = len(r)
		case "ctrl+k":
			p.edit = string(r[:p.editPos])
		case "ctrl+u":
			p.edit, p.editPos = string(r[p.editPos:]), 0
		case "space":
			p.insertEdit(" ")
		default:
			if msg.Text != "" {
				p.insertEdit(term.Sanitize(msg.Text, term.Inline))
			}
		}
		return true, nil
	}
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

// Paste adds pasted text to the active field.
func (p *Permission) Paste(text string) bool {
	if p.editing {
		p.insertEdit(term.Sanitize(text, term.Inline))
		return true
	}
	return p.sel.Type(text, false)
}

// insertEdit puts text at the caret of the edit field.
func (p *Permission) insertEdit(text string) {
	r := []rune(p.edit)
	p.editPos = min(max(p.editPos, 0), len(r))
	p.edit = string(r[:p.editPos]) + text + string(r[p.editPos:])
	p.editPos += len([]rune(text))
}

// Failed re-enables input after a failed decision RPC.
func (p *Permission) Failed() { p.sent = false }

func (p *Permission) approval(env Env) *state.Approval {
	if p.o.Foreign != nil {
		return p.o.Foreign
	}
	if env.Session == nil {
		return nil
	}
	return env.Session.Approval(p.approvalID())
}

// Sync closes the pane when the request is no longer pending, with a toast
// when someone else decided it or it expired (PERM-06).
func (p *Permission) Sync(env Env, ch state.Change) tea.Cmd {
	if p.o.Foreign != nil {
		return nil // the app closes it when the decision returns
	}
	a := p.approval(env)
	if a == nil {
		return Close(p.id, "")
	}
	if a.Pending() {
		return nil
	}
	return Close(p.id, decidedToast(a, p.o.ClientID, env.Clock))
}

// decidedToast describes a decision made elsewhere ("" for our own).
func decidedToast(a *state.Approval, self string, clock anim.TimeFormat) string {
	switch {
	case a.State == state.ApprovalExpired:
		return "Approval expired"
	case a.State == state.ApprovalCancelled:
		// The requesting execution went away (turn cancelled, restart).
		if note := strings.TrimSpace(a.ResolutionNote); note != "" {
			return "Approval cancelled · " + term.Sanitize(note, term.Inline)
		}
		return "Approval cancelled"
	case a.ResolvedBy != "" && a.ResolvedBy != self:
		verb := "Approved"
		if a.State != state.ApprovalApproved {
			verb = "Denied"
		}
		t := fmt.Sprintf("%s by %s", verb, term.Sanitize(a.ResolvedBy, term.Inline))
		if a.ResolvedAt != nil {
			t += " at " + anim.FormatClock(*a.ResolvedAt, clock)
		}
		return t
	}
	return ""
}

// Height implements Dialog.
func (p *Permission) Height(env Env, w int) int { return len(p.View(env, w, 1<<20)) }

// args returns the tool input: the tool_call item's arguments when the
// mirror has it, else the approval's input.
func (p *Permission) args(env Env, a *state.Approval) json.RawMessage {
	if env.Session != nil && a.CallID != "" && p.o.Foreign == nil {
		if call := env.Session.ToolCallItem(a.CallID); call != nil {
			_, _, args := call.ToolCall()
			if len(args) > 0 {
				return args
			}
		}
	}
	return a.Input
}

// View implements Dialog.
func (p *Permission) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	a := p.approval(env)
	if a == nil {
		return nil
	}
	sp := describe(a, p.args(env, a))
	sp.mcpAbout(env.Session, a.Tool)
	if a.OutsideReadsChoice() {
		sp = describeOutsideRead(a, p.args(env, a))
	}

	var head, subj, body []string
	title := sp.title
	if a.Title != "" && sp.title != "Monitor" && a.Tool != "Workflow" { // an older daemon titles a monitor "Bash command"
		title = term.Sanitize(a.Title, term.Inline)
	}
	if p.o.Agent != "" {
		title += " · from the " + term.Sanitize(p.o.Agent, term.Inline) + " agent"
	}
	head = append(head, " "+th.RenderMerged(term.Truncate(title, w-2), theme.Suggestion, theme.TextStrong))
	if sp.intent != "" {
		// The file path (edits) or "<server> — <tool>: (MCP)".
		head = append(head, " "+term.Truncate(term.Sanitize(sp.intent, term.Inline), w-2))
	} else if s := strings.TrimSpace(a.Summary); s != "" && s != strings.TrimSpace(sp.subject) && !sp.ownReason && !sp.noSummary {
		head = append(head, Indent(term.Sanitize(s, term.Prose), w, 1)...)
	}
	head = append(head, Dashed(env, w))
	hidden := term.HiddenChars(sp.subject)
	switch {
	case p.editing:
		r := []rune(p.edit)
		at := min(max(p.editPos, 0), len(r))
		field := string(r[:at]) + "▏" + string(r[at:])
		for _, wl := range term.Wrap(term.Sanitize(field, term.Subject), max1(w-3)) {
			subj = append(subj, " "+th.Render(theme.Suggestion, "│")+" "+wl)
		}
	case sp.kind == "diff":
		subj = sp.render(th, w, previewHunks(env, a))
	default:
		subject := term.Sanitize(sp.subject, term.Subject)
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
	if sp.about != "" && sp.aboutText != "" {
		italic := th.Spec(theme.Text)
		italic.Italic = true
		body = append(body, " "+italic.Render(term.Truncate("About the "+sp.about+" Tool:", w-2)))
		for i, l := range term.Wrap(term.Sanitize(sp.aboutText, term.Prose), max1(w-4)) {
			if i == 6 {
				body = append(body, " "+th.Render(theme.Subtle, "│ …"))
				break
			}
			body = append(body, " "+th.Render(theme.Subtle, "│")+" "+l)
		}
	}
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
	if p.high {
		body = append(body, Indent(th.Render(theme.Warning, g.Warning+" High risk: this "+sp.noun+" can destroy data or change protected files"), w, 1)...)
	}
	reason := sp.reason
	if a.Reason != "" && !sp.ownReason {
		reason = term.Sanitize(a.Reason, term.Inline)
	}
	// A prompt the daemon answers by itself counts down, as Claude Code
	// 2.1.337's: "⚠ Claude Code will automatically block this request in
	// 1:54, to avoid holding up an unattended session".
	autoBlock := ""
	if a.AutoBlock && !a.ExpiresAt.IsZero() {
		left := max(a.ExpiresAt.Sub(env.Now), 0)
		autoBlock = fmt.Sprintf("%s sxh will automatically block this request in %d:%02d, to avoid holding up an unattended session",
			g.Warning, int(left/time.Minute), int(left%time.Minute/time.Second))
	}
	if left := a.ExpiresAt.Sub(env.Now); autoBlock == "" && !a.ExpiresAt.IsZero() && left < 5*time.Minute {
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
	if lines := reasonLines(a.Reason); len(lines) > 1 && !sp.ownReason {
		// An auto mode reason keeps its lines, as Claude Code's ("Rule …
		// overrides auto mode." / "/permissions to let auto mode decide").
		// The denial-limit notice stands behind a dim bar, in the error
		// colour ("│ Auto mode needs your confirmation for this command.").
		barred := strings.HasPrefix(lines[0], autoConfirmPrefix)
		bar := " " + theme.Spec{Faint: true}.Render(g.Bar)
		for i, l := range lines {
			if i == len(lines)-1 && strings.Contains(reason, " · expires in ") {
				l += reason[strings.LastIndex(reason, " · expires in "):]
			}
			switch {
			case barred && l == "":
				extra = append(extra, bar)
			case barred:
				for _, wl := range term.Wrap(l, max1(w-3)) {
					extra = append(extra, bar+" "+th.Render(theme.Error, wl))
				}
			case l == "":
				extra = append(extra, "")
			default:
				extra = append(extra, Indent(ruleReasonLine(th, l), w, 1)...)
			}
		}
		if autoBlock != "" {
			extra = append(extra, Indent(th.Render(theme.Warning, autoBlock), w, 1)...)
			extra = append(extra, "")
		}
		extra = append(extra, "")
	} else if reason != "" || autoBlock != "" {
		if reason != "" {
			extra = append(extra, Indent(reason, w, 1)...)
		}
		if autoBlock != "" {
			extra = append(extra, Indent(th.Render(theme.Warning, autoBlock), w, 1)...)
			extra = append(extra, "")
		}
		extra = append(extra, "")
	}
	var ask []string
	ask = append(ask, Indent(sp.question, w, 1)...)
	ask = append(ask, p.sel.View(th, g, w)...)
	if p.notice != "" {
		ask = append(ask, Indent(th.Render(theme.Warning, p.notice), w, 1)...)
	}
	var warn []string // the one-line warnings, kept in the compact layout
	for _, l := range body[1:] {
		warn = append(warn, term.Truncate(l, w))
	}

	hint := "Esc to cancel · Tab to amend"
	if env.HasGate(GatePermissionAmend) {
		hint += " · ctrl+e to edit"
	}
	switch {
	case !p.o.CanApprove:
		role := p.o.Role
		if role == "" {
			role = "observer"
		}
		hint = "Waiting for an approver · you are attached as " + role
	case env.Session != nil && env.Session.Conn().State != state.ConnConnected:
		hint = "Decisions are disabled while disconnected from sxh-daemon"
	case p.sent:
		hint = "Sending decision…"
	case p.editing:
		hint = "Enter to approve the edited command · Esc to go back"
	case p.sel.Editing >= 0:
		hint = "Enter to send · Esc to go back"
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: hint}
	// When the pane does not fit, the subject shrinks first, then the
	// reason and spacing go, so the question and the options stay visible.
	fixed := f.Height(0) + len(head) + len(body) + len(ask)
	if h > 0 && fixed+1 > h {
		// Short screen (40x12): every option on one line, no dashed
		// rules, the title alone, so that all choices stay reachable.
		head, body, extra = head[:1], warn, nil
		q := Indent(sp.question, w, 1)
		var opts []string
		for _, r := range p.sel.View(th, g, 1<<14) { // one row per option
			opts = append(opts, term.Truncate(r, w))
		}
		if p.notice != "" {
			opts = append(opts, " "+term.Truncate(th.Render(theme.Warning, p.notice), w-1))
		}
		if f.Height(0)+len(head)+len(body)+len(q)+len(opts)+1 > h {
			q = []string{" " + term.Truncate(sp.question, w-1)}
		}
		ask = append(q, opts...)
		fixed = f.Height(0) + len(head) + len(body) + len(ask)
	}
	if h > 0 && fixed+len(extra)+len(subj) > h {
		if fixed+len(extra)+min(len(subj), 2) > h {
			extra = nil
		}
		if room := h - fixed - len(extra); len(subj) > room {
			if room <= 1 {
				subj = subj[:min(1, len(subj))]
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
	intent                                 string // line under the title (MCP: "<server> — <Tool> Tool: (MCP)")
	// about is the MCP tool's "<server> — <Tool>" and aboutText its
	// description: Claude Code's "About the <name> Tool:" block.
	about, aboutText string
	kind             string // "" | "diff"
	path, old, new   string
	create           bool
	// ownReason: reason replaces the daemon's rule text (Claude Code's
	// WebFetch/WebSearch description line).
	ownReason bool
	// noSummary: no line under the title (the choice about reads outside
	// the working directories names the read once, as `Read(<path>)`).
	noSummary bool
}

// shellCommand returns the command of a shell request.
func shellCommand(a *state.Approval, args json.RawMessage) (string, bool) {
	if a.Tool != "Bash" {
		return "", false
	}
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(args, &in)
	if in.Command == "" {
		in.Command = a.Resource
	}
	return in.Command, in.Command != ""
}

func describe(a *state.Approval, args json.RawMessage) spec {
	var in struct {
		Command   string `json:"command"`
		Path      string `json:"path"`
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
		Content   string `json:"content"`
		// Description: the monitor tool's description (BG-15).
		Description string `json:"description"`
	}
	_ = json.Unmarshal(args, &in)
	path := in.Path
	if path == "" {
		path = a.Resource
	}
	base := filepath.Base(path)
	switch a.Tool {
	case "Bash":
		cmd := in.Command
		if cmd == "" {
			cmd = a.Resource
		}
		if a.Operation == "monitor" {
			// Claude Code's Monitor prompt: "Monitor", the description,
			// the command between dashed rules, the shell options.
			desc := in.Description
			if desc == "" {
				desc, _, _ = strings.Cut(strings.TrimPrefix(a.Summary, "Monitor: "), "\n")
			}
			return spec{title: "Monitor", intent: desc, subject: cmd, reason: "This command requires approval",
				question: "Do you want to proceed?", noun: "command"}
		}
		return spec{title: "Bash command", subject: cmd, reason: "This command requires approval",
			question: "Do you want to proceed?", noun: "command"}
	case "Edit":
		return spec{title: "Edit file", kind: "diff", subject: in.OldString + "\n" + in.NewString, path: path, intent: path,
			old: in.OldString, new: in.NewString, question: "Do you want to make this edit to " + base + "?", noun: "edit"}
	case "Write":
		return spec{title: "Create file", kind: "diff", subject: in.Content, path: path, intent: path, new: in.Content, create: true,
			question: "Do you want to create " + base + "?", noun: "file"}
	}
	if a.Tool == "Workflow" {
		return describeWorkflow(args)
	}
	if sp, ok := describeWeb(a, args); ok {
		return sp
	}
	sp := spec{title: "Tool use", question: "Do you want to proceed?", noun: "request",
		reason: "This tool requires approval"}
	if server, tool, ok := mcpTool(a.Tool); ok {
		// Claude Code 2.1.339 (captured): "<server> — <Tool> Tool: (MCP)",
		// the arguments, then "About the <server> — <Tool> Tool:" over
		// the tool's description. <Tool> is the tool's title, or its
		// name with a capital.
		_ = server
		_ = tool
		sp.mcpAbout(nil, a.Tool)
		if len(args) > 0 && string(args) != "null" {
			sp.subject = compactJSON(args)
		} else {
			sp.subject = "(no arguments)"
		}
		return sp
	}
	subj := a.Tool
	if len(args) > 0 && string(args) != "null" {
		subj += "(" + compactJSON(args) + ")"
	} else if a.Resource != "" {
		subj += "(" + a.Resource + ")"
	}
	sp.subject = subj
	return sp
}

// describeOutsideRead is auto mode's choice about reads outside the
// working directories (Claude Code 2.1.337): "Read(/etc/hostname)", the
// daemon's explanation, "Allow this read outside the working
// directories?".
func describeOutsideRead(a *state.Approval, args json.RawMessage) spec {
	var in struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(args, &in)
	if in.Path == "" {
		in.Path = a.Resource
	}
	name := map[string]string{"Read": "Read", "list_directory": "List", "Glob": "Search", "Grep": "Grep"}[a.Tool]
	if name == "" {
		name = a.Tool
	}
	return spec{title: "Read outside the working directories", subject: name + "(" + in.Path + ")",
		question: "Allow this read outside the working directories?", noun: "read", noSummary: true}
}

// describeWeb is Claude Code's WebFetch and WebSearch prompt: the URL
// (or query), "sxh wants to fetch content from <host>", "Do you want to
// allow sxh to fetch this content?".
func describeWeb(a *state.Approval, args json.RawMessage) (spec, bool) {
	var in struct {
		URL   string `json:"url"`
		Query string `json:"query"`
	}
	_ = json.Unmarshal(args, &in)
	switch a.Tool {
	case "WebFetch":
		if in.URL == "" {
			in.URL = a.Resource
		}
		reason := "sxh wants to fetch content from this URL"
		if u, err := url.Parse(in.URL); err == nil && u.Hostname() != "" {
			reason = "sxh wants to fetch content from " + u.Hostname()
		}
		return spec{title: "Fetch", subject: in.URL, reason: reason, ownReason: true,
			question: "Do you want to allow sxh to fetch this content?", noun: "request"}, true
	case "WebSearch":
		if in.Query == "" {
			in.Query = a.Resource
		}
		return spec{title: "Web Search", subject: in.Query, reason: "sxh wants to search the web for: " + in.Query, ownReason: true,
			question: "Do you want to proceed?", noun: "request"}, true
	}
	return spec{}, false
}

// mcpTool splits "mcp__<server>__<tool>".
func mcpTool(name string) (server, tool string, ok bool) {
	rest, found := strings.CutPrefix(name, "mcp__")
	if !found {
		return "", "", false
	}
	server, tool, ok = strings.Cut(rest, "__")
	return server, tool, ok && server != "" && tool != ""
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

// autoConfirmPrefix starts the reason of a prompt the auto mode raises
// after too many blocks (permissions.AutoConfirmPrefix).
const autoConfirmPrefix = "Auto mode needs your confirmation for this "

// reasonLines splits an approval reason into its sanitised lines.
// ruleReasonLine styles a line of an ask rule's reason as Claude Code
// 2.1.337 does: the rule in bold ("Rule **Bash(git status:*)** from user
// settings says to ask."), the hint below it dim ("/permissions to
// update rules").
func ruleReasonLine(th *theme.Theme, l string) string {
	if strings.HasPrefix(l, "/permissions to ") || strings.HasSuffix(l, " to update hooks") {
		return th.Render(theme.Subtle, l)
	}
	if rest, ok := strings.CutPrefix(l, "Hook "); ok {
		// A PreToolUse hook's ask: the hook's name in bold.
		if i := strings.Index(rest, " requires confirmation for this "); i > 0 {
			return "Hook " + theme.Spec{Bold: true}.Render(rest[:i]) + rest[i:]
		}
	}
	rest, ok := strings.CutPrefix(l, "Rule ")
	if !ok || !(strings.HasSuffix(l, " says to ask.") || strings.HasSuffix(l, " overrides auto mode.")) {
		return l
	}
	i := strings.LastIndex(rest, " from ")
	if i <= 0 {
		return l
	}
	return "Rule " + theme.Spec{Bold: true}.Render(rest[:i]) + rest[i:]
}

func reasonLines(reason string) []string {
	if !strings.Contains(reason, "\n") {
		return nil
	}
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(reason), "\n") {
		out = append(out, strings.TrimSpace(term.Sanitize(l, term.Inline)))
	}
	return out
}

// describeWorkflow is Claude Code's "Run a dynamic workflow?" prompt:
// the workflow's description, its phases, the script.
func describeWorkflow(args json.RawMessage) spec {
	var in struct {
		Script     string `json:"script"`
		ScriptPath string `json:"scriptPath"`
		Name       string `json:"name"`
	}
	_ = json.Unmarshal(args, &in)
	sp := spec{title: "Run a dynamic workflow?", question: "", noun: "workflow", noSummary: true, ownReason: true}
	desc, phases := workflowMeta(in.Script)
	sp.intent = desc
	if sp.intent == "" {
		switch {
		case in.Name != "":
			sp.intent = "dynamic workflow: " + in.Name
		case in.ScriptPath != "":
			sp.intent = filepath.Base(in.ScriptPath)
		}
	}
	var b strings.Builder
	if len(phases) > 0 {
		b.WriteString("This dynamic workflow will spin up multiple subagents across the following phases:\n")
		for i, p := range phases {
			b.WriteString(strconv.Itoa(i+1) + ". " + p + "\n")
		}
	}
	if in.Script != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(in.Script)
	}
	sp.subject = strings.TrimRight(b.String(), "\n")
	return sp
}

// workflowMeta reads a script's meta description and phase titles
// without a JS parser (the daemon validates the script).
func workflowMeta(script string) (desc string, phases []string) {
	str := func(s string) (string, string) {
		s = strings.TrimLeft(s, " \t\r\n")
		if s == "" || (s[0] != '\'' && s[0] != '"' && s[0] != '`') {
			return "", s
		}
		q := s[0]
		var b strings.Builder
		for k := 1; k < len(s); k++ {
			switch c := s[k]; {
			case c == '\\' && k+1 < len(s):
				k++
				b.WriteByte(s[k])
			case c == q:
				return b.String(), s[k+1:]
			default:
				b.WriteByte(c)
			}
		}
		return "", ""
	}
	i := strings.Index(script, "meta")
	if i < 0 {
		return "", nil
	}
	m := script[i:]
	if j := strings.Index(m, "description:"); j >= 0 {
		desc, _ = str(m[j+len("description:"):])
	}
	if j := strings.Index(m, "phases:"); j >= 0 {
		rest := m[j:]
		end := strings.Index(rest, "]")
		if end > 0 {
			rest = rest[:end]
		}
		for {
			k := strings.Index(rest, "title:")
			if k < 0 {
				break
			}
			var t string
			t, rest = str(rest[k+len("title:"):])
			if t != "" {
				phases = append(phases, t)
			}
		}
	}
	return desc, phases
}

// mcpAbout sets the MCP lines of a prompt from what the session knows of
// the tool (nothing: the tool's name).
func (sp *spec) mcpAbout(s *state.Session, name string) {
	server, tool, ok := mcpTool(name)
	if !ok {
		return
	}
	title, desc := MCPAboutOf(s, name)
	if title == "" {
		title = tool
	}
	if r := []rune(title); len(r) > 0 {
		title = strings.ToUpper(string(r[:1])) + string(r[1:])
	}
	sp.about = term.Sanitize(server, term.Inline) + " — " + term.Sanitize(title, term.Inline)
	sp.aboutText = strings.TrimSpace(desc)
	sp.intent = sp.about + " Tool: (MCP)"
}

// MCPAboutKey is the session Ext value holding what is known of the MCP
// tools: map[string]MCPAbout by tool name ("mcp__server__tool").
const MCPAboutKey = "mcp.tool_about"

// MCPAbout is an MCP tool's title and description (mcp.list).
type MCPAbout struct{ Title, Description string }

// MCPAboutOf returns a tool's title and description when known.
func MCPAboutOf(s *state.Session, tool string) (title, description string) {
	if s == nil {
		return "", ""
	}
	m, _ := s.Ext(MCPAboutKey).(map[string]MCPAbout)
	return m[tool].Title, m[tool].Description
}
