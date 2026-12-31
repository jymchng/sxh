package dialogs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/codemode"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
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

// ModeLongNames are Claude Code 2.1.339's long permission-mode names
// (bundle table Zs), drawn bold in "Yes, and switch to <name> for this
// session".
var ModeLongNames = map[string]string{
	"default":           "default (ask each time)",
	"acceptEdits":       "accept edits (auto-approve file edits and common file commands)",
	"auto":              "auto (no routine prompts; a reviewer model screens actions)",
	"dontAsk":           "don't ask (auto-deny anything that would prompt)",
	"plan":              "plan mode (research and propose changes without making them)",
	"bypassPermissions": "BYPASS PERMISSIONS (no further prompts)",
}

// switchModeLabel is Claude Code's setModeRow label.
func switchModeLabel(mode string) string {
	if n := ModeLongNames[mode]; n != "" {
		return "Yes, and switch to " + n + " for this session"
	}
	return ""
}

// thenAcceptEditsLabel is Claude Code's approve-and-switch option (tui/13).
const thenAcceptEditsLabel = "Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)"

// shiftTabSuffix ends the label of the answer Shift+Tab picks.
const shiftTabSuffix = "(shift+tab)"

// The deny option, as Claude Code 2.1.339 words it: a plain "No" that
// stops the turn. Tab turns it into a comment that lets the turn go on:
// "No, " and the dim placeholder "and tell Claude what to do
// differently" (here "sxh"); on "Yes" the placeholder is "and tell
// Claude what to do next". The WebFetch prompt has no Tab: its last
// option is the long form from the start.
const (
	noLabel           = "No"
	noLongLabel       = "No, and tell sxh what to do differently"
	amendYesHolder    = "and tell sxh what to do next"
	amendNoHolder     = "and tell sxh what to do differently"
	hintAmend         = "tab to amend · esc to cancel"
	hintConfirm       = "enter to confirm · esc to cancel"
	hintAmending      = "esc to cancel"
	hintStopAgentsFmt = "%s twice to stop background agents"
)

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
	// compact: the prompt opened on a screen of fewer than
	// compactBelowRows rows (see there).
	compact bool
}

// bashNoDescription stands for the description of a Bash call that
// gives none.
const bashNoDescription = "Run shell command"

// compactBelowRows: Claude Code 2.1.358 (live, a Bash prompt of one and
// of four command lines) leaves out the empty row under the description
// and the one above the question when the prompt opens on a screen of
// fewer than 28 rows. The choice is made when the prompt opens: a
// resize does not change it.
const compactBelowRows = 28

// NewPermission builds the prompt for approval a. The options are fixed at
// creation from what the daemon offers: grant options and then_modes
// appear only when the daemon advertises grants (never client-invented
// rules). A high-risk request focuses "No".
func NewPermission(env Env, a *state.Approval, o PermissionOptions) *Permission {
	p := &Permission{id: PermissionID(a.ID), o: o, armed: -1, compact: env.Rows > 0 && env.Rows < compactBelowRows}
	if a.OutsideReadsChoice() {
		p.sel = NewSelect(outsideReadsOptions(a))
		p.sel.Inert = !o.CanApprove
		return p
	}
	if a.Tool == worktreeTrustTool {
		p.sel = NewSelect([]Option{{Label: "No, don't use it", Value: "no"}, {Label: "Yes, trust this repository", Value: "yes"}})
		p.sel.HideIndexes = true
		p.sel.Inert = !o.CanApprove
		return p
	}
	if mcpSkillOf(a) != nil {
		p.sel = NewSelect(mcpSkillOptions(a))
		p.sel.Inert = !o.CanApprove
		return p
	}
	if defaultNo(a) {
		p.sel = NewSelect([]Option{{Label: noLabel, Value: "no"}, {Label: "Yes", Value: "yes"}})
		p.sel.HideIndexes = true
		p.sel.Inert = !o.CanApprove
		return p
	}
	opts := []Option{{Label: "Yes", Value: "yes"}}
	if a.Tool == "Workflow" {
		opts[0].Label = "Yes, run it" // Claude Code's workflow prompt
	}
	if env.HasGate(GateGrantScopes) {
		// A daemon that words Claude Code 2.1.339's answers sends the
		// mode switches among its grant options, in the order to show
		// them ("Yes, and switch to auto mode" comes after the rule
		// answer); an older one lists them in then_modes only.
		carried := false
		for _, g := range a.GrantOptions {
			carried = carried || g.ThenMode != ""
		}
		if !carried {
			for _, m := range a.ThenModes {
				if m == "acceptEdits" {
					opts = append(opts, Option{Label: thenAcceptEditsLabel, Value: "then:" + m, Bold: ModeLongNames[m], Bolds: labelBolds(thenAcceptEditsLabel)})
				}
			}
		}
		if len(a.GrantOptions) > 0 {
			for _, g := range a.GrantOptions {
				once := g.Scope == "" || g.Scope == "once"
				if once && g.ThenMode == "" {
					continue
				}
				label := term.Sanitize(g.Label, term.Inline)
				if label == "" && once {
					label = switchModeLabel(g.ThenMode)
				}
				if label == "" {
					label = "Yes, and don't ask again (" + g.Scope + ")"
				}
				o := Option{Label: label, Value: "scope:" + g.Scope, Detail: term.Sanitize(g.Hint, term.Inline), Bolds: labelBolds(label)}
				if once {
					o.Value = "then:" + g.ThenMode
					o.Bold = ModeLongNames[g.ThenMode]
				}
				opts = append(opts, o)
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
	no := noLabel
	if a.Tool == "WebFetch" {
		no = noLongLabel
	}
	if a.Tool == sandboxNetworkTool {
		// Claude Code's sandbox prompt: "No, and tell Claude what to do
		// differently (esc)".
		no = noLongLabel + " (esc)"
	}
	opts = append(opts, Option{Label: no, Value: "no"})
	p.sel = NewSelect(opts)
	p.high = a.Risk == state.RiskHigh
	if p.high {
		p.sel.Cursor = len(opts) - 1
	}
	p.sel.Inert = !o.CanApprove
	return p
}

// defaultNo reports a request whose prompt offers No first, selected
// (ToolAbout.DefaultNo).
func defaultNo(a *state.Approval) bool { return a.About != nil && a.About.DefaultNo }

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

// FillsShortScreen: on a short screen Claude Code 2.1.341's permission
// prompt takes every row (the pickers leave the conversation two).
func (p *Permission) FillsShortScreen() {}
func (p *Permission) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Confirm, keymap.Select}
}

// Foreign reports whether the pane decides another session's approval.
func (p *Permission) Foreign() bool { return p.o.Foreign != nil }

func (p *Permission) disabled(env Env) bool {
	return p.sent || env.Session == nil || env.Session.Conn().State != state.ConnConnected
}

// thenOption returns the index of the answer Shift+Tab picks (-1): the
// one whose label says so ("… for this session (shift+tab)"), else the
// switch to acceptEdits.
func (p *Permission) thenOption() int {
	for i, o := range p.sel.Options {
		if strings.HasSuffix(o.Label, shiftTabSuffix) {
			return i
		}
	}
	for i, o := range p.sel.Options {
		if o.Value == "then:acceptEdits" {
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
		if ap.Tool == sandboxNetworkTool || ap.Tool == worktreeTrustTool || ap.Tool == "WebFetch" {
			// Claude Code's fetch (2.1.358, live), sandbox and worktree trust prompts take no
			// comment.
			return true, nil
		}
		if o, ok := p.sel.Current(); ok && (o.Value == "yes" || o.Value == "no") {
			p.sel.Editing = p.sel.Cursor
			if o.Value == "yes" {
				p.sel.FieldLabel, p.sel.FieldPlaceholder = "Yes, ", amendYesHolder
			} else {
				p.sel.FieldLabel, p.sel.FieldPlaceholder = "No, ", amendNoHolder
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
		if p.sel.Editing >= 0 {
			return false, nil // Ctrl+E goes to the end of the comment
		}
		if p.sel.Inert || p.disabled(env) {
			return true, nil
		}
		return true, p.startEdit(env, ap)
	}
	if (a == keymap.SelectPrev || a == keymap.SelectNext) && (key == "up" || key == "down") && p.sel.Editing >= 0 && !p.disabled(env) {
		// Moving away drops the comment, as Claude Code does; Esc
		// cancels the prompt whether a comment is being typed or not.
		p.sel.Editing, p.sel.Field = -1, ""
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
		// the child (PERM-18). The sandbox's question about a host only
		// refuses the connection: the command and the turn go on (Claude
		// Code resolves the host's requests and interrupts nothing).
		// Esc refuses without words, as "No" does: a note would reach
		// the model as "the user said: …" (Claude Code 2.1.358, live:
		// the refusal's text, then "[Request interrupted by user for
		// tool use]").
		return true, p.emit(ap, DecideIntent{ApprovalID: ap.ID, TurnID: ap.TurnID,
			CancelTurn: !p.Foreign() && ap.Tool != sandboxNetworkTool}, "", nil)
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
		d.CancelTurn = note == "" && !p.Foreign() && ap.Tool != sandboxNetworkTool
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

// InTextField reports whether the edit (ctrl+e) or comment (Tab) field
// is open: keys are its text, never type-ahead for the composer.
func (p *Permission) InTextField() bool { return p.editing || p.sel.Editing >= 0 }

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
	if p.sel.FieldKey(msg.String()) {
		return true, nil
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
	if a.Tool == worktreeTrustTool {
		return p.viewWorktreeTrust(env, a, w, h)
	}
	if mcpSkillOf(a) != nil {
		return p.viewMCPSkill(env, a, w, h)
	}
	sp := describe(a, p.args(env, a))
	if a.OutsideReadsChoice() {
		sp = describeOutsideRead(a, p.args(env, a))
	}
	if sp.create && len(previewHunks(env, a)) > 0 {
		sp.question = strings.Replace(sp.question, "Do you want to create ", "Do you want to overwrite ", 1)
	}
	if sp.path != "" && sp.intent == sp.path && env.Session != nil {
		sp.intent = fileIntent(sp.path, env.Session.Cwd())
	}
	// The change is shown in the connected editor (permission_ide.go).
	inIDE := ""
	if sp.kind == "diff" && !p.editing {
		if inIDE = ideDiffOf(env, a); inIDE != "" {
			sp.title, sp.ownTitle, sp.noBox = ideDiffTitle(inIDE), true, true
		}
	}

	var head, subj, body []string
	title := sp.title
	if a.Title != "" && sp.title != "Monitor" && a.Tool != "Workflow" && !sp.ownTitle { // an older daemon titles a monitor "Bash command"
		title = term.Sanitize(a.Title, term.Inline)
	}
	if p.o.Agent != "" {
		title += " · from the " + term.Sanitize(p.o.Agent, term.Inline) + " agent"
	}
	// The title in the dialog's colour, bold (Claude Code 2.1.358, live).
	head = append(head, " "+th.Spec(theme.Suggestion).Merge(theme.Spec{Bold: true}).Render(term.Truncate(title, w-2)))
	switch {
	case sp.intent != "" && sp.barIntent:
		// What the tool does, behind a dim bar ("│ Launch a new agent").
		for _, wl := range term.Wrap(term.Sanitize(sp.intent, term.Inline), max1(w-3)) {
			head = append(head, " "+theme.Spec{Faint: true}.Render(g.Bar)+" "+wl)
		}
	case sp.intent != "" && sp.intentTail != "":
		// "<server> — <tool> Tool:" in bold, " (MCP)" dim.
		head = append(head, " "+theme.Spec{Bold: true}.Render(term.Truncate(term.Sanitize(sp.intent, term.Inline), max1(w-2-term.Width(sp.intentTail))))+
			th.Render(theme.Subtle, sp.intentTail))
	case sp.intent != "":
		// The file path (edits) or the host a fetch reads.
		// Grey, under the title.
		head = append(head, " "+th.Render(theme.Subtle, term.Truncate(term.Sanitize(sp.intent, term.Inline), w-2)))
		if sp.kind == "diff" && sp.path != "" && !sp.noBox && !p.compact {
			// An empty row under the file's path (Claude Code 2.1.358,
			// live: Write and Edit prompts on 28 rows or more).
			head = append(head, "")
		}
		if sp.plainLines && !p.compact {
			// And under the host a fetch reads (2.1.358, live: the
			// row is there at 120x40 and 200x50, not at 80x24 or
			// 60x20).
			head = append(head, "")
		}
	}
	if sp.desc != "" {
		for _, wl := range barred(sp.desc, w) {
			if rest, ok := strings.CutPrefix(wl, barMark); ok {
				head = append(head, " "+theme.Spec{Faint: true}.Render(g.Bar)+" "+th.Render(theme.Subtle, rest))
			} else {
				head = append(head, " "+th.Render(theme.Subtle, wl))
			}
		}
		if !sp.hostLine && !p.compact {
			head = append(head, "") // Claude Code 2.1.339: a blank row before the command box
		}
	} else if s := strings.TrimSpace(a.Summary); sp.intent == "" && s != "" && s != strings.TrimSpace(sp.subject) && !sp.ownReason && !sp.noSummary {
		head = append(head, Indent(term.Sanitize(s, term.Prose), w, 1)...)
	}
	if !sp.hostLine && !sp.noBox {
		head = append(head, Dashed(env, w))
	}
	switch {
	case sp.noBox && inIDE != "":
		subj = ideDiffBody(th)
	case sp.noBox:
		subj = append(subj, "")
	case sp.hostLine:
		subj = append(subj, " "+th.Render(theme.Subtle, "Host:")+" "+term.Truncate(term.Sanitize(sp.subject, term.Inline), max1(w-8)))
	case p.editing:
		r := []rune(p.edit)
		at := min(max(p.editPos, 0), len(r))
		for _, wl := range caretRows(r, at, max1(w-3), func(s string) string { return s }) {
			subj = append(subj, " "+th.Render(theme.Suggestion, "│")+" "+wl)
		}
	case sp.args != nil:
		subj = argLines(th, g, sp.args, w)
	case sp.plainLines:
		// "url: …" and "prompt: …", each behind a bar of its own when it
		// takes several rows (Claude Code 2.1.358, live).
		for _, l := range sp.parts {
			for _, wl := range barred(l, w) {
				if rest, ok := strings.CutPrefix(wl, barMark); ok {
					subj = append(subj, " "+th.Render(theme.Subtle, g.Bar)+" "+highlightEscapes(th, rest))
				} else {
					subj = append(subj, " "+highlightEscapes(th, wl))
				}
			}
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
		if sp.shellBox {
			wrapped = shellGutter(lines)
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
			wls := term.Wrap(l, max1(w-1-term.Width(gutter)))
			if sp.shellBox {
				wls = shellWrap(l, max1(w-2-term.Width(gutter)))
			}
			for _, wl := range wls {
				subj = append(subj, " "+gutter+highlightEscapes(th, wl))
			}
		}
	}
	if !sp.hostLine && !sp.noBox {
		body = append(body, Dashed(env, w))
	}
	if p.high {
		body = append(body, Indent(th.Render(theme.Warning, g.Warning+" High risk: this "+sp.noun+" can destroy data or change protected files"), w, 1)...)
	}
	// Claude Code shows a reason line only when there is something to
	// say (an ask rule, a hook, auto mode, a variable in the command):
	// a reason that only names the rule or default that asks is left out.
	reason := sp.reason
	if strings.HasPrefix(a.Reason, autoConfirmPrefix) {
		// Why auto mode asks is shown in every prompt, the workflow's
		// included (Claude Code 2.1.353, D353-35).
		sp.ownReason = false
	}
	if !genericReason(a.Reason) && !sp.ownReason {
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
	// No "expires in" line: Claude Code's prompts show no expiry (only
	// the unattended-session countdown above).
	var extra []string // dropped first when the pane does not fit
	if lines := reasonLines(a.Reason); len(lines) > 1 && lines[0] == unsandboxedReason && !sp.ownReason {
		// A call that leaves the sandbox (Claude Code 2.1.351's "Bash
		// command · unsandboxed"): why the command needs approval, behind
		// a dim bar, in the text colour. Its lines are shorter than the
		// pane: at 120 columns Claude Code breaks a line that would be
		// 119 wide and keeps one of 114 (live), so the text has at most
		// w-5 columns here.
		bar := " " + theme.Spec{Faint: true}.Render(g.Bar) + " "
		extra = append(extra, "") // a blank row under the command
		for _, l := range lines[1:] {
			for _, wl := range term.Wrap(l, max1(w-5)) {
				extra = append(extra, bar+wl)
			}
		}
		extra = append(extra, "")
	} else if len(lines) > 1 && !sp.ownReason {
		// An auto mode reason keeps its lines, as Claude Code's ("Rule …
		// overrides auto mode." / "/permissions to let auto mode decide").
		// The denial-limit notice stands behind a dim bar, in the error
		// colour ("│ Auto mode needs your confirmation for this command.").
		barred := strings.HasPrefix(lines[0], autoConfirmPrefix)
		bar := " " + theme.Spec{Faint: true}.Render(g.Bar)
		for _, l := range lines {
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
		// A blank row above and below, a reason of several rows or of
		// more than 80 cells behind the dim bar (Claude Code 2.1.358,
		// live: gen-oddscreen.py scrperm2 to scrperm5).
		if !sp.noBox {
			extra = append(extra, "")
		}
		if reason != "" && a.OutsideReadsChoice() {
			extra = append(extra, Indent(reason, w, 1)...) // no bar here
		} else if reason != "" {
			for _, wl := range barred(reason, w) {
				if rest, ok := strings.CutPrefix(wl, barMark); ok {
					extra = append(extra, " "+theme.Spec{Faint: true}.Render(g.Bar)+" "+rest)
				} else {
					extra = append(extra, " "+wl)
				}
			}
		}
		if autoBlock != "" {
			extra = append(extra, Indent(th.Render(theme.Warning, autoBlock), w, 1)...)
			extra = append(extra, "")
		}
		extra = append(extra, "")
	}
	if sp.about != "" && sp.aboutText != "" {
		// Claude Code's About block of an MCP tool: "About the <server>
		// — <tool> Tool:" in italics with the name in bold, then the
		// server's description behind a dim bar.
		it := theme.Spec{Italic: true}
		extra = append(extra, " "+it.Render("About the ")+theme.Spec{Italic: true, Bold: true}.Render(term.Truncate(sp.about, max1(w-18)))+it.Render(" Tool:"))
		bar := " " + theme.Spec{Faint: true}.Render(g.Bar) + " "
		for i, wl := range term.Wrap(term.Sanitize(sp.aboutText, term.Inline), max1(w-3)) {
			if i == aboutMaxLines {
				extra = append(extra, bar+th.Render(theme.Subtle, g.Ellipsis))
				break
			}
			extra = append(extra, bar+th.Spec(theme.Subtle).Merge(theme.Spec{Italic: true}).Render(wl))
		}
		extra = append(extra, "")
		if sp.aboutMore != "" {
			for _, wl := range term.Wrap(term.Sanitize(sp.aboutMore, term.Inline), max1(w-3)) {
				extra = append(extra, bar+th.Spec(theme.Subtle).Merge(theme.Spec{Italic: true}).Render(wl))
			}
			extra = append(extra, "")
		}
	}
	narrow := narrowThisTool(sp, p.sel.Options, w)
	if narrow >= 0 {
		extra = append(extra, " "+theme.Spec{Faint: true}.Render(g.Bar)+" "+term.Truncate("This tool: "+sp.thisTool, max1(w-3)))
	}
	if len(extra) == 0 && !sp.tight && !p.compact {
		// Claude Code leaves a blank row before the question.
		extra = []string{""}
	}
	if sp.shellBox && env.Session != nil && env.Session.Cwd() != "" && rmRunsIn(sp.subject) {
		// Claude Code 2.1.353: a blank row and " Runs in <cwd>" (the
		// path bold) between the command and what follows it.
		runs := Indent("Runs in "+term.Sanitize(env.Session.Cwd(), term.Inline), w, 1)
		for i, l := range runs {
			if i == 0 {
				l = " Runs in " + TitleSpec.Render(strings.TrimPrefix(l, " Runs in "))
			} else {
				l = " " + TitleSpec.Render(strings.TrimPrefix(l, " "))
			}
			runs[i] = l
		}
		if len(extra) == 0 || extra[0] != "" {
			extra = append([]string{""}, extra...)
		}
		extra = append(append([]string{""}, runs...), extra...)
	}
	var ask []string
	ask = append(ask, Indent(sp.question, w, 1)...)
	if narrow >= 0 {
		long := p.sel.Options[narrow].Label
		p.sel.Options[narrow].Label = thisToolLabel
		ask = append(ask, p.sel.View(th, g, w)...)
		p.sel.Options[narrow].Label = long
	} else {
		ask = append(ask, p.sel.View(th, g, w)...)
	}
	if p.notice != "" {
		ask = append(ask, Indent(th.Render(theme.Warning, p.notice), w, 1)...)
	}

	// Claude Code 2.1.339's key row: "tab to amend · esc to cancel"
	// ("enter to confirm · esc to cancel" for a fetch, "esc to cancel"
	// while a comment is typed), and "ctrl+x ctrl+k twice to stop
	// background agents" while one runs.
	hint := hintAmend
	if a.Tool == "WebFetch" || a.Tool == sandboxNetworkTool {
		hint = hintConfirm
	}
	// Ctrl+E (amend the command, PERM-05) is not on the key row: Claude
	// Code's prompt shows no such hint. The key works and is listed in
	// the shortcuts help.
	if env.Session != nil && p.o.Foreign == nil && env.Session.Agents().Running() > 0 {
		hint += " · " + fmt.Sprintf(hintStopAgentsFmt, stopAllKeys(env))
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
		hint = "enter to approve the edited command · esc to go back"
	case p.sel.Editing >= 0:
		hint = hintAmending
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: hint}
	var all []string
	for _, part := range [][]string{head, subj, body, extra, ask} {
		all = append(all, part...)
	}
	if natural := f.Render(env, all, w, 1<<20); h <= 0 || len(natural) <= h {
		return natural
	}
	return p.shortView(env, f, append(append([]string{}, head...), append(append(append(subj, body...), extra...), Indent(sp.question, w, 1)...)...), w, h)
}

// shortView is Claude Code 2.1.341's permission prompt on a screen too
// short for it (live, captures cc-2.1.341/small): the options shrink to
// the rows left past eight (one at least), "↑"/"↓" marking options
// beyond them; the rest scrolls to its end with "↑ N more lines" for what
// the top edge hides, above the key row. On two rows the key row comes
// first.
func (p *Permission) shortView(env Env, f Frame, upper []string, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	s := *p.sel
	s.Room, s.ArrowMarks = min(max(h-8, 1), len(s.Options)), true
	opts := s.View(th, g, w)
	p.sel.Offset = s.Offset
	content := append(append([]string{f.rule(env, w)}, upper...), opts...)
	if p.notice != "" {
		content = append(content, Indent(th.Render(theme.Warning, p.notice), w, 1)...)
	}
	hint := f.hintRows(env, w)
	more := func(n int) string {
		noun := "lines"
		if n == 1 {
			noun = "line"
		}
		return " " + th.Render(theme.Subtle, fmt.Sprintf("%s %d more %s", g.Up, n, noun))
	}
	var out []string
	switch region := h - 1 - len(hint); {
	case region < 1 && h >= 2:
		out = append(hint[:min(len(hint), h-1):min(len(hint), h-1)], more(len(content)+1))
	case region < 1:
		out = hint[:1]
	case len(content) <= region:
		out = append(append(content, ""), hint...)
	default:
		out = append(append(content[len(content)-region:], more(len(content)-region)), hint...)
	}
	return layout.Fit(out, w, -1)
}

// boldName is a file's name in a question, bold ("Do you want to create
// **new.txt**?").
func boldName(name string) string {
	return theme.Spec{Bold: true}.Render(term.Sanitize(name, term.Inline))
}

// The parts of an answer's label Claude Code 2.1.358 draws bold (live):
// the commands and the folder of "Yes, and don't ask again for <A> and
// <B> commands in <folder>", the host of "… don't ask again for <host>",
// the folder of "… always allow access to <folder> from this project"
// and of "Yes, allow reading from <folder> during this session", and
// "(shift+tab)".
var (
	labelCommandsRE = regexp.MustCompile(`^Yes, and don't ask again for (.+) commands in (.+)$`)
	labelFolderRE   = regexp.MustCompile(`^Yes, (?:and always allow access to|allow reading from|allow all edits in) (.+?)(?: from this project| for this session| during this session)`)
	labelForRE      = regexp.MustCompile(`^Yes, and don't ask again for (\S+)$`)
	// "Yes, and allow access to <dir> and <A> commands" and "Yes, and
	// allow <dir> and <dir> access and <A> and <B> commands": the
	// answers of a compound command that reads or writes a folder.
	labelDirCommandRE   = regexp.MustCompile(`^Yes, and allow access to (.+?) and (.+) commands$`)
	labelDirsCommandsRE = regexp.MustCompile(`^Yes, and allow (.+) access and (.+) commands$`)
)

// labelList splits "A", "A and B" or "A, B, and C".
func labelList(s string) []string {
	var out []string
	for _, part := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, ", and ", " and "), ", ", " and "), " and ") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func labelBolds(label string) []string {
	var out []string
	rest := strings.TrimSuffix(label, " "+shiftTabSuffix)
	if rest != label {
		out = append(out, shiftTabSuffix)
	}
	switch {
	case labelCommandsRE.MatchString(rest):
		m := labelCommandsRE.FindStringSubmatch(rest)
		out = append(out, labelList(m[1])...)
		out = append(out, m[2])
	case labelDirCommandRE.MatchString(rest):
		m := labelDirCommandRE.FindStringSubmatch(rest)
		out = append(out, m[1], m[2])
	case labelDirsCommandsRE.MatchString(rest):
		m := labelDirsCommandsRE.FindStringSubmatch(rest)
		out = append(out, labelList(m[1])...)
		out = append(out, labelList(m[2])...)
	case labelFolderRE.MatchString(rest):
		out = append(out, labelList(labelFolderRE.FindStringSubmatch(rest)[1])...)
	case labelForRE.MatchString(rest):
		if m := labelForRE.FindStringSubmatch(rest)[1]; m != "this" {
			out = append(out, m)
		}
	}
	return out
}

// viewWorktreeTrust is Claude Code 2.1.341's question before EnterWorktree
// uses a worktree of a repository that is not trusted (capture
// docs/cc-parity/captures/cc-2.1.341/trust/enterwt-ask), with sxh's name.
func (p *Permission) viewWorktreeTrust(env Env, a *state.Approval, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	var in struct {
		Path       string `json:"path"`
		Repository string `json:"repository"`
	}
	_ = json.Unmarshal(p.args(env, a), &in)
	if in.Repository == "" {
		in.Repository = a.Resource
	}
	if in.Path == "" {
		in.Path = in.Repository
	}
	bold := func(tok theme.Token, s string) string {
		sp := th.Spec(tok)
		sp.Bold = true
		return sp.Render(s)
	}
	path, repo := term.Sanitize(in.Path, term.Inline), term.Sanitize(in.Repository, term.Inline)
	out := []string{" " + bold(theme.Warning, "sxh wants to use a worktree of:"), ""}
	for _, l := range Indent(path, w, 1) {
		out = append(out, " "+bold(theme.Text, strings.TrimPrefix(l, " ")))
	}
	out = append(out, "")
	if repo != path {
		text := "This directory is part of the repository at " + repo + ". Trusting it trusts that whole repository, including its other worktrees and subdirectories."
		for _, l := range Indent(text, w, 1) {
			out = append(out, strings.Replace(l, repo, bold(theme.Text, repo), 1))
		}
		out = append(out, "")
	}
	out = append(out, Indent("You haven't trusted this repository. Is this a directory you created or one you trust?", w, 1)...)
	out = append(out, Indent("sxh'll be able to read, edit, and execute files here. Its settings, hooks, and git config can run commands. A Yes is saved for later sessions.", w, 1)...)
	out = append(out, "", " "+SecurityGuide(env, w), "")
	out = append(out, p.sel.View(th, g, w)...)
	hint := hintConfirm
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
	}
	f := Frame{RuleTok: theme.Warning, Margin: 1, Hint: hint}
	if h > 0 && f.Height(len(out)) > h {
		// Short screen: the heading, the path and the answers.
		short := []string{out[0], " " + term.Truncate(path, max1(w-1))}
		out = append(short, p.sel.View(th, g, w)...)
	}
	return f.Render(env, out, w, h)
}

// genericReason reports whether the daemon's reason only names the rule
// or default that asks ("matched config rule …", "default policy").
func genericReason(reason string) bool {
	// "sxh requested permissions to edit <p> which is a sensitive file."
	// and "… to write to <p>, but you haven't granted it yet." are what
	// the model is told (Claude Code's `vn` texts): Claude Code 2.1.346's
	// file prompts show no reason line for them (live, OWN-066).
	// "Run outside of the sandbox" is the decision reason of a call
	// that sets dangerouslyDisableSandbox: Claude Code 2.1.351's prompt
	// says it in the title ("Bash command · unsandboxed"), not in a
	// reason line (live).
	if reason == unsandboxedReason {
		return true
	}
	return reason == "" || reason == "default policy" || strings.HasPrefix(reason, "matched ") ||
		strings.HasPrefix(reason, "sxh requested permissions to ")
}

// fileIntent is the path line of a file prompt: Claude Code 2.1.346
// shows the file relative to the session's working directory
// (`.git/hooks/pre-commit`, `../.claude/skills/usk/new.md`,
// `../other.txt`; captures cc-2.1.346/protected-paths/prompt-*.txt),
// whatever spelling the model gave.
func fileIntent(path, cwd string) string {
	if !filepath.IsAbs(path) || !filepath.IsAbs(cwd) {
		return path
	}
	if rel, err := filepath.Rel(cwd, path); err == nil {
		return rel
	}
	return path
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

// barMark starts a row of barred that stands behind the bar.
const barMark = "\x00"

// barred lays out one text of a prompt (a description, a fetch's
// prompt, a reason) as Claude Code 2.1.358 does (live): on one row as it
// is; behind a bar, marked barMark, when it has several lines, needs
// several rows or is longer than 80 cells.
func barred(text string, w int) []string {
	lines := strings.Split(strings.TrimRight(term.Sanitize(text, term.Subject), "\n"), "\n")
	if len(lines) == 1 && term.Width(lines[0]) <= min(80, max1(w-2)) {
		return lines
	}
	var out []string
	for _, l := range lines {
		// Between words a cell earlier than inside a long one.
		rows := term.WrapWords(l, max1(w-5))
		for _, word := range strings.Fields(l) {
			if term.Width(word) > w-5 {
				rows = shellWrap(l, max1(w-4))
				break
			}
		}
		for _, wl := range rows {
			out = append(out, barMark+strings.TrimRight(wl, " "))
		}
	}
	return out
}

// highlightEscapes colours visible escapes (`<U+202E>`, `\e`, `\x07`) that
// term.Sanitize(Subject) produced, in the Error colour (design §6.4).
func highlightEscapes(th *theme.Theme, s string) string {
	s = codePointRE.ReplaceAllStringFunc(s, func(m string) string { return th.Render(theme.Error, m) })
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

var codePointRE = regexp.MustCompile(`<U\+[0-9A-F]{4,6}>`)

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
	kind                                   string // "" | "diff"
	path, old, new                         string
	create                                 bool
	// ownReason: reason replaces the daemon's rule text (Claude Code's
	// WebFetch/WebSearch description line).
	ownReason bool
	// noSummary: no line under the title (the choice about reads outside
	// the working directories names the read once, as `Read(<path>)`).
	noSummary bool
	// barIntent: the intent line stands behind a dim bar ("│ Launch a
	// new agent"); intentTail is dim text after a bold intent (" (MCP)").
	barIntent  bool
	intentTail string
	// ownTitle: the title is the dialog's, whatever the daemon sends
	// (WebSearch is "Tool use" in Claude Code).
	ownTitle bool
	// parts are the texts of a plainLines subject.
	parts []string
	// plainLines: a subject of several lines has no gutter ("url: …" /
	// "prompt: …").
	plainLines bool
	// about, aboutText: the About block of an MCP tool.
	about, aboutText string
	// aboutMore: a second paragraph of the About block.
	aboutMore string
	// args: the arguments, each name on a line and its value below it
	// behind a bar, in place of subject.
	args json.RawMessage
	// hostLine: the subject is a host, shown as a dim "Host:" and the
	// host, without the dashed rules (the sandbox's network prompt).
	hostLine bool
	// desc: the call's description, a dim line under the title.
	desc string
	// shellBox: the subject is a Bash command, laid out as Claude Code
	// 2.1.346's (shellSubjectLines).
	shellBox bool
	// noBox: no subject between dashed rules (Code Mode's REPL prompt
	// shows no code).
	noBox bool
	// thisTool names the tool for Claude Code 2.1.347's narrow form of
	// the "don't ask again for <tool> commands in <dir>" option
	// (D347-42): see narrowThisTool.
	thisTool string
	// tight: no blank row before the question when there is no reason
	// line (Claude Code 2.1.351's WebSearch prompt, live).
	tight bool
}

// thisToolLabel is Claude Code 2.1.347's narrow form of the option that
// allows a tool in the project (D347-42).
const thisToolLabel = "Yes, and don't ask again for this tool in this project"

// thisToolRoom is how many columns Claude Code 2.1.351 keeps beside the
// long option before it switches to thisToolLabel (live: a 72-column
// label is kept at 86 columns and replaced at 85; an 88-column one at
// 102 and 101).
const thisToolRoom = 14

// narrowThisTool returns the index of the option to show as
// thisToolLabel at width w (-1: none): the "Yes, and don't ask again
// for <tool> commands in <dir>" option, when it does not fit with
// thisToolRoom columns to spare. Claude Code then names the tool in a
// "│ This tool: <tool>" line above the question.
func narrowThisTool(sp spec, opts []Option, w int) int {
	if sp.thisTool == "" {
		return -1
	}
	prefix := "Yes, and don't ask again for " + sp.thisTool + " commands in "
	for i, o := range opts {
		if strings.HasPrefix(o.Label, prefix) && term.Width(o.Label)+thisToolRoom > w {
			return i
		}
	}
	return -1
}

// The sandbox proxy's question about a host (the daemon's
// permissions.SandboxNetworkTool and its title).
const (
	sandboxNetworkTool  = state.SandboxNetworkTool
	worktreeTrustTool   = state.WorktreeTrustTool
	sandboxNetworkTitle = "Network request outside of sandbox"
)

// parseErrorReason is the daemon's reason for a shell command that
// cannot be parsed (internal/permissions ParseErrorText).
const parseErrorReason = "Parse error"

// findActionReason reports the daemon's reason for a find that runs
// commands or deletes (internal/permissions findActionText). Claude
// Code 2.1.358 draws it behind the dim bar, a blank row above and
// below (live, prompt screen of `find . -name '*.nosuch' -delete`).
func findActionReason(reason string) bool {
	return strings.HasPrefix(reason, "find with '") &&
		strings.HasSuffix(reason, " so a general rule for find doesn't cover it")
}

// gitTopUntrustedPrefix starts the daemon's reason for a git command
// below a repository top that is not trusted (internal/permissions
// GitTopUntrustedNote).
const gitTopUntrustedPrefix = "The git repository this project is in isn't trusted."

// unsandboxedReason is the daemon's decision reason of a Bash call that
// sets dangerouslyDisableSandbox (permissions.sandboxEscapeReason).
const unsandboxedReason = "Run outside of the sandbox"

// aboutMaxLines bounds the description of the About block.
const aboutMaxLines = 6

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
			return spec{title: "Monitor", intent: desc, subject: cmd,
				question: "Do you want to proceed?", noun: "command"}
		}
		// Claude Code 2.1.339: the call's description, dim, under the
		// title ("Bash command" / "Create the marker file").
		// A call with no description reads "Run shell command" there
		// (2.1.358, live, OWN-122).
		desc := strings.TrimSpace(in.Description)
		if desc == "" {
			desc = bashNoDescription
		}
		return spec{title: "Bash command", subject: cmd, desc: desc,
			question: "Do you want to proceed?", noun: "command", shellBox: true}
	case "Edit":
		return spec{title: "Edit file", kind: "diff", subject: in.OldString + "\n" + in.NewString, path: path, intent: path,
			old: in.OldString, new: in.NewString, question: "Do you want to make this edit to " + boldName(base) + "?", noun: "edit"}
	case "Write":
		return spec{title: "Create file", kind: "diff", subject: in.Content, path: path, intent: path, new: in.Content, create: true,
			question: "Do you want to create " + boldName(base) + "?", noun: "file"}
	}
	if a.Tool == codemode.ToolName {
		// Code Mode (CODEMODE-09): the script's description is the line
		// at the top, the code is not shown (ctrl+o's Code row has it);
		// the daemon's reason is Claude Code's help text.
		title := strings.TrimSpace(in.Description)
		if title == "" {
			title = "Run code"
		}
		return spec{title: title, ownTitle: true, noSummary: true, noBox: true, question: "Do you want to proceed?", noun: "code"}
	}
	if a.Tool == "Workflow" {
		return describeWorkflow(args)
	}
	if a.About != nil && a.About.Skill != "" {
		// Claude Code 2.1.354 (live, zskt).
		return spec{title: `Use skill "` + term.Sanitize(a.About.Skill, term.Inline) + `"?`, ownTitle: true, noSummary: true, ownReason: true,
			intent: "sxh may use instructions, code, or files from this Skill.", subject: strings.TrimSpace(a.About.Description),
			question: "Do you want to proceed?", noun: "skill"}
	}
	if a.Tool == sandboxNetworkTool {
		// Claude Code 2.1.337's question about a host off the sandbox's
		// allow list: the title, "Host: <host>", the question; no rules
		// around the host.
		var net struct {
			Host string `json:"host"`
		}
		_ = json.Unmarshal(args, &net)
		if net.Host == "" {
			net.Host = a.Resource
		}
		return spec{title: sandboxNetworkTitle, subject: net.Host, hostLine: true, noSummary: true, ownReason: true,
			question: "Do you want to allow this connection?", noun: "connection"}
	}
	if sp, ok := describeWeb(a, args); ok {
		return sp
	}
	sp := spec{title: "Tool use", question: "Do you want to proceed?", noun: "request"}
	if a.Tool == "Agent" {
		// Claude Code: "Tool use" / "│ Launch a new agent" /
		// "Agent(<description>)".
		var ag struct {
			Description string `json:"description"`
		}
		_ = json.Unmarshal(args, &ag)
		sp.intent, sp.barIntent = "Launch a new agent", true
		if ag.Description != "" {
			sp.subject = "Agent(" + ag.Description + ")"
			return sp
		}
	}
	if server, tool, ok := mcpTool(a.Tool); ok {
		// Claude Code 2.1.339: "<server> — <Tool title> Tool: (MCP)",
		// the arguments, then the About block with the description.
		name := term.Sanitize(server, term.Inline) + " — " + term.Sanitize(tool, term.Inline)
		if a.About != nil && a.About.Name != "" {
			name = term.Sanitize(a.About.Name, term.Inline)
			sp.about, sp.aboutText = name, a.About.Description
			sp.thisTool = name
		}
		if defaultNo(a) {
			// Claude Code 2.1.354's approval of a pasted sign-in URL
			// (live): the warning stands under the description, and the
			// URL on a line of its own.
			sp.ownReason, sp.aboutMore = true, a.Reason
		}
		sp.intent, sp.intentTail = name+" Tool:", " (MCP)"
		if len(args) > 0 && string(args) != "null" {
			sp.subject = compactJSON(args)
		} else {
			sp.subject = "(no arguments)"
		}
		if defaultNo(a) {
			sp.args = args
		}
		if sp.aboutText != "" && string(bytes.TrimSpace(args)) == "{}" {
			// A call without arguments has no box (Claude Code 2.1.354,
			// live: captures cc-2.1.354/mcp-signin/screens-browser.txt).
			sp.noBox = true
		}
		return sp
	}
	if a.Tool == "Read" {
		// Claude Code 2.1.358 (live): "Read file", "Read(/etc/hostname)"
		// between the rules, no line for the path above them.
		var rd struct {
			FilePath string `json:"file_path"`
			Path     string `json:"path"`
		}
		_ = json.Unmarshal(args, &rd)
		if rd.FilePath == "" {
			rd.FilePath = rd.Path
		}
		if rd.FilePath == "" {
			rd.FilePath = a.Resource
		}
		if rd.FilePath != "" {
			sp.subject, sp.noSummary = "Read("+rd.FilePath+")", true
			return sp
		}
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
		URL    string `json:"url"`
		Prompt string `json:"prompt"`
		Query  string `json:"query"`
	}
	_ = json.Unmarshal(args, &in)
	switch a.Tool {
	case "WebFetch":
		if in.URL == "" {
			in.URL = a.Resource
		}
		// Claude Code 2.1.339: "Fetch" / "Claude wants to fetch content
		// from <host>" / "url: …" and "prompt: …" between the rules.
		what := "sxh wants to fetch content from this URL"
		if u, err := url.Parse(in.URL); err == nil && u.Hostname() != "" {
			what = "sxh wants to fetch content from " + u.Hostname()
		}
		parts := []string{"url: " + in.URL}
		if in.Prompt != "" {
			parts = append(parts, "prompt: "+in.Prompt)
		}
		return spec{title: "Fetch", subject: strings.Join(parts, "\n"), parts: parts, intent: what, plainLines: true,
			question: "Do you want to allow sxh to fetch this content?", noun: "request"}, true
	case "WebSearch":
		if in.Query == "" {
			in.Query = a.Resource
		}
		// Claude Code 2.1.339: "Tool use" / "│ Claude wants to search the
		// web for: <query>" / `Web Search("<query>")`.
		// 2.1.351 (live): no blank row before the question, and on a
		// narrow screen the shorter "don't ask again" option (thisTool).
		return spec{title: "Tool use", ownTitle: true, subject: "Web Search(" + strconv.Quote(in.Query) + ")",
			intent: "sxh wants to search the web for: " + in.Query, barIntent: true,
			question: "Do you want to proceed?", noun: "request", thisTool: "Web Search", tight: true}, true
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
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false) // a URL's & as itself
		_ = enc.Encode(v[k])
		parts = append(parts, k+": "+strings.TrimSuffix(b.String(), "\n"))
	}
	return strings.Join(parts, ", ")
}

// argLines lays the arguments out as "name:" and, below it, the value
// behind a bar.
func argLines(th *theme.Theme, g *term.GlyphSet, raw json.RawMessage, w int) []string {
	var v map[string]any
	if json.Unmarshal(raw, &v) != nil {
		v = map[string]any{"input": string(raw)}
	}
	var out []string
	for _, k := range sortedKeys(v) {
		val, ok := v[k].(string)
		if !ok {
			b, _ := json.Marshal(v[k])
			val = string(b)
		}
		out = append(out, " "+term.Truncate(term.Sanitize(k, term.Inline)+":", max1(w-2)))
		for _, wl := range term.Wrap(term.Sanitize(val, term.Subject), max1(w-6)) {
			out = append(out, "   "+theme.Spec{Faint: true}.Render(g.Bar)+" "+highlightEscapes(th, wl))
		}
	}
	return out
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

// shellGutter reports whether a Bash prompt's command stands behind the
// "│" gutter. Claude Code 2.1.346 (live, 2026-12-15, OWN-066): a
// command of several lines, or one longer than 80 columns, whatever the
// terminal's width; a shorter one that only wraps on a narrow terminal
// has none.
func shellGutter(lines []string) bool {
	if len(lines) > 1 {
		return true
	}
	for _, l := range lines {
		if term.Width(l) > 80 {
			return true
		}
	}
	return false
}

// shellWrap wraps one line of a Bash prompt's command as Claude Code
// 2.1.346 does (live, 2026-12-15): at w columns (the pane less two, and
// less the gutter), between words, the spaces of a break starting the
// next row; a word longer than a row is cut, starting on the current row
// when that does not take more rows.
func shellWrap(s string, w int) []string {
	rows := []string{""}
	rowW := 0
	for len(s) > 0 {
		// The next unit: the spaces before a word, and the word.
		i := 0
		for i < len(s) && s[i] == ' ' {
			i++
		}
		j := i
		for j < len(s) && s[j] != ' ' {
			j++
		}
		spaces, word := s[:i], s[i:j]
		s = s[j:]
		uw, ww := term.Width(spaces)+term.Width(word), term.Width(word)
		switch {
		case rowW+uw <= w:
			rows[len(rows)-1] += spaces + word
			rowW += uw
			continue
		case ww > w:
			// A word longer than a row: start it on this row unless that
			// takes an extra row.
			left := w - rowW - term.Width(spaces)
			if left < 0 || 1+(ww-left-1)/w > (ww-1)/w {
				rows = append(rows, "")
				rowW = 0
				spaces = ""
			} else {
				rows[len(rows)-1] += spaces
				rowW += term.Width(spaces)
			}
			for _, r := range word {
				cw := term.Width(string(r))
				if rowW+cw > w && rowW > 0 {
					rows = append(rows, "")
					rowW = 0
				}
				rows[len(rows)-1] += string(r)
				rowW += cw
			}
			continue
		}
		if rowW > 0 {
			rows = append(rows, "")
			rowW = 0
		}
		if uw > w {
			spaces = "" // spaces that do not fit with the word
			uw = ww
		}
		rows[len(rows)-1] += spaces + word
		rowW = uw
	}
	return rows
}
