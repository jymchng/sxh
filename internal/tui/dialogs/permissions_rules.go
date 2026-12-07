package dialogs

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Rule is one permission rule (permission.rules.list).
type Rule struct {
	ID              string `json:"id"`
	Source          string `json:"source"` // session | workspace | config
	ToolPattern     string `json:"tool_pattern"`
	ResourcePattern string `json:"resource_pattern,omitempty"`
	Effect          string `json:"effect"` // allow | ask | deny
	Removable       bool   `json:"removable"`
	CreatedBy       string `json:"created_by,omitempty"`
	WorkspacePath   string `json:"workspace_path,omitempty"`
	// ToolEffects selects tools by effect (configuration rules such as
	// {"tool_pattern": "*", "tool_effects": ["write"]}).
	ToolEffects []string `json:"tool_effects,omitempty"`
	// AutoOff: an allow rule that answers for nothing in auto mode.
	AutoOff bool `json:"auto_off,omitempty"`
}

// RulesList is the permission.rules.list result.
type RulesList struct {
	SessionID     string   `json:"session_id"`
	Mode          string   `json:"mode"`
	ModeSource    string   `json:"mode_source"`
	Modes         []string `json:"modes"`
	BypassAllowed bool     `json:"bypass_allowed"`
	DefaultEffect string   `json:"default_effect"`
	Rules         []Rule   `json:"rules"`
	Protected     struct {
		Dirs  []string `json:"dirs"`
		Files []string `json:"files"`
	} `json:"protected"`
	// AutoMode is the auto mode state (feature auto_mode; nil otherwise).
	AutoMode *AutoModeInfo `json:"auto_mode"`
}

// AutoModeInfo is permission.rules.list's auto_mode object.
type AutoModeInfo struct {
	Available        bool   `json:"available"`
	DisabledBy       string `json:"disabled_by"`
	ClassifyAllShell bool   `json:"classify_all_shell"`
	Custom           bool   `json:"custom"`
	Model            string `json:"model"`
	Rules            struct {
		Allow       []string `json:"allow"`
		SoftDeny    []string `json:"soft_deny"`
		HardDeny    []string `json:"hard_deny"`
		Environment []string `json:"environment"`
	} `json:"rules"`
}

// BlockedEntry is one recently blocked call (permission.blocked.list,
// PERM-14): a call denied without asking by a deny rule, plan mode or
// dontAsk.
type BlockedEntry struct {
	Sequence int64  `json:"sequence"`
	Tool     string `json:"tool"`
	Resource string `json:"resource"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Reason   string `json:"reason"`
	Mode     string `json:"mode"`
	Source   string `json:"source"`
}

// BlockedRetryIntent approves calls auto mode blocked for a retry
// (permission.blocked.retry): Approve is told to the model with the next
// request, Retry starts it now. No rule is added.
type BlockedRetryIntent struct {
	Approve, Retry []int64
}

// RulesRefreshIntent asks the app to (re)load the rule list.
type RulesRefreshIntent struct{}

// RuleAddIntent adds a rule (permission.rules.add).
type RuleAddIntent struct {
	Scope           string // session | workspace
	ToolPattern     string
	ResourcePattern string
	Effect          string // allow | ask | deny
}

// RuleRemoveIntent removes a grant (permission.rules.remove).
type RuleRemoveIntent struct{ RuleID string }

// GatePermissionBlocked is the recently-blocked list gate.
const GatePermissionBlocked = "permission_blocked"

// ActionRulesSearch focuses the search box of /permissions.
const ActionRulesSearch keymap.Action = "permissions:search"

// ContextPermissions is the /permissions key context.
const ContextPermissions keymap.Context = "permissions"

func init() {
	keymap.RegisterContext(ContextPermissions, keymap.Tabs)
	keymap.RegisterAction(keymap.ActionInfo{Name: ActionRulesSearch, Description: "Search permission rules"})
	keymap.RegisterBinding(keymap.Binding{Context: ContextPermissions, Keys: "/", Action: ActionRulesSearch})
}

// PermissionsOptions configure /permissions.
type PermissionsOptions struct {
	CanEdit   bool   // approver role: may add and remove rules
	Role      string // shown when it may not
	Workspace string // the session's workspace path
	// AutoMode adds the Auto mode tab (sxh-daemon feature auto_mode).
	AutoMode bool
	// BlockedRetry makes Recently blocked Claude Code 2.1.337's list of
	// the commands auto mode blocked: Enter approves, r retries (feature
	// permission_blocked_retry).
	BlockedRetry bool
	// MidTurn: a turn runs, so a retry is told at the next prompt.
	MidTurn func() bool
}

// Permissions is the /permissions dialog (capture tui/27, PERM-13): tabs
// Recently blocked, Allow, Ask, Deny and Workspace, a search box, "Add a
// new rule…" and each rule with its source. Edits go through the daemon.
type Permissions struct {
	o       PermissionsOptions
	tabs    Tabs
	list    *RulesList
	blocked []BlockedEntry
	err     string
	rev     int64 // grants revision the list was loaded at
	brev    int64 // blocked revision the blocked list was loaded at
	cursor  int
	search  string
	typing  bool // the search box has the focus
	// add form
	adding   bool
	addText  string
	addScope string
	// remove confirmation
	confirm string // rule id awaiting confirmation
	notice  string
	sent    bool
	// Recently blocked marks, by sequence (BlockedRetry).
	approved, retry map[int64]bool
	movedTab        bool
}

const (
	tabBlocked = iota
	tabAllow
	tabAsk
	tabDeny
	tabAuto // shown only with PermissionsOptions.AutoMode
	tabWorkspace
)

// tab is the current tab's kind: without the Auto mode tab the fifth
// label is Workspace.
func (d *Permissions) tab() int {
	if !d.o.AutoMode && d.tabs.Index == tabAuto {
		return tabWorkspace
	}
	return d.tabs.Index
}

// NewPermissions opens on the Allow tab, loading.
func NewPermissions(o PermissionsOptions) *Permissions {
	labels := []string{"Recently blocked", "Allow", "Ask", "Deny", "Workspace"}
	if o.AutoMode {
		// Claude Code 2.1.337's tabs with auto mode.
		labels = []string{"Recently blocked", "Allow", "Ask", "Deny", "Auto mode", "Workspace"}
	}
	return &Permissions{o: o, addScope: "session", tabs: Tabs{Title: "Permissions", Labels: labels, Index: tabAllow}}
}

// SetRules installs a loaded rule list (rev is the grant revision it was
// requested at).
func (d *Permissions) SetRules(l RulesList, rev int64) {
	d.list, d.err, d.rev, d.sent = &l, "", rev, false
	d.clamp()
}

// SetBlocked installs the recently blocked list.
// With BlockedRetry the dialog opens on the list when auto mode blocked
// something (Claude Code: the "recent" tab comes first then).
func (d *Permissions) SetBlocked(b []BlockedEntry) {
	first := d.blocked == nil
	d.blocked = b
	if d.blocked == nil {
		d.blocked = []BlockedEntry{}
	}
	if first && d.o.BlockedRetry && !d.movedTab && !d.adding && d.confirm == "" && d.autoBlocks() > 0 {
		d.tabs.Index, d.cursor = tabBlocked, 0
	}
	for q := range d.approved {
		if !d.hasBlock(q) {
			delete(d.approved, q)
			delete(d.retry, q)
		}
	}
	d.clamp()
}

func (d *Permissions) hasBlock(seq int64) bool {
	for _, b := range d.blocked {
		if b.Sequence == seq {
			return true
		}
	}
	return false
}

// autoBlocks counts the calls the auto mode classifier blocked.
func (d *Permissions) autoBlocks() int {
	n := 0
	for _, b := range d.blocked {
		if b.Source == "classifier" {
			n++
		}
	}
	return n
}

// marks returns the sequences marked for approval and for a retry, in
// list order. A retry mark wins, as in Claude Code.
func (d *Permissions) marks() (approve, retry []int64) {
	for i := len(d.blocked) - 1; i >= 0; i-- { // oldest first
		q := d.blocked[i].Sequence
		switch {
		case d.retry[q]:
			retry = append(retry, q)
		case d.approved[q]:
			approve = append(approve, q)
		}
	}
	return approve, retry
}

// closeBlocked closes the dialog, sending the marks.
func (d *Permissions) closeBlocked() tea.Cmd {
	approve, retry := d.marks()
	if len(approve)+len(retry) == 0 {
		return Close(d.ID(), "")
	}
	if len(retry) > 0 {
		// Claude Code sends the retried commands only.
		approve = nil
	}
	return tea.Batch(intent(BlockedRetryIntent{Approve: approve, Retry: retry}), Close(d.ID(), ""))
}

// mark toggles the focused block's approval (retry: its retry mark).
func (d *Permissions) mark(retry bool) {
	if d.cursor >= len(d.blocked) {
		return
	}
	b := d.blocked[d.cursor]
	switch {
	case !d.o.CanEdit:
		d.notice = "Approving needs the approver role (attached as " + nonEmptyStr(d.o.Role, "observer") + ")"
		return
	case b.Source != "classifier":
		d.notice = "This row can't be approved here: auto mode did not block it"
		return
	}
	if d.approved == nil {
		d.approved, d.retry = map[int64]bool{}, map[int64]bool{}
	}
	q := b.Sequence
	d.notice = ""
	if retry {
		if d.retry[q] {
			delete(d.retry, q)
		} else {
			d.retry[q], d.approved[q] = true, true
		}
		return
	}
	if d.approved[q] {
		delete(d.approved, q)
	} else {
		d.approved[q] = true
	}
	delete(d.retry, q)
}

// SetError shows a failed load or edit.
func (d *Permissions) SetError(err string) { d.err, d.sent = err, false }

// Mode returns the effective mode the daemon reported ("" before load).
func (d *Permissions) Mode() string {
	if d.list == nil {
		return ""
	}
	return d.list.Mode
}

func (d *Permissions) ID() string           { return "permissions" }
func (d *Permissions) Placement() Placement { return Pane }
func (d *Permissions) Modal() bool          { return true }
func (d *Permissions) Contexts() []keymap.Context {
	return []keymap.Context{ContextPermissions, keymap.Tabs, keymap.Select}
}

func (d *Permissions) effect() string {
	switch d.tab() {
	case tabAllow:
		return "allow"
	case tabAsk:
		return "ask"
	case tabDeny:
		return "deny"
	}
	return ""
}

// rows returns the rules shown on the current tab (filtered).
func (d *Permissions) rows() []Rule {
	if d.list == nil {
		return nil
	}
	q := strings.ToLower(d.search)
	var out []Rule
	for _, r := range d.list.Rules {
		switch d.tab() {
		case tabWorkspace:
			if r.Source != "workspace" {
				continue
			}
		case tabAllow, tabAsk, tabDeny:
			if r.Effect != d.effect() {
				continue
			}
			if r.AutoOff && d.list.Mode == "auto" {
				continue // "Rules off in auto mode aren't listed."
			}
		default:
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(ruleText(r)+" "+r.Source), q) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// hasAdd reports whether the tab starts with "Add a new rule…".
func (d *Permissions) hasAdd() bool {
	return d.tab() == tabAllow || d.tab() == tabAsk || d.tab() == tabDeny
}

func (d *Permissions) count() int {
	if d.tab() == tabBlocked {
		return len(d.blocked)
	}
	n := len(d.rows())
	if d.hasAdd() {
		n++
	}
	return n
}

func (d *Permissions) clamp() {
	n := d.count()
	if d.cursor >= n {
		d.cursor = max(n-1, 0)
	}
}

// ruleText is `tool(resource)` or `tool`.
func ruleText(r Rule) string {
	t := r.ToolPattern
	if len(r.ToolEffects) > 0 {
		t += " [" + strings.Join(r.ToolEffects, ", ") + " tools]"
	}
	if r.ResourcePattern != "" {
		return t + "(" + r.ResourcePattern + ")"
	}
	return t
}

// blockedRule is the allow rule a blocked call suggests: tool(resource).
func blockedRule(b BlockedEntry) string {
	if b.Resource != "" {
		return b.Tool + "(" + b.Resource + ")"
	}
	return b.Tool
}

// parseRule reads `tool(resource)` or `tool`.
func parseRule(s string) (tool, resource string, ok bool) {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '('); i > 0 && strings.HasSuffix(s, ")") {
		return strings.TrimSpace(s[:i]), s[i+1 : len(s)-1], true
	}
	if s == "" || strings.ContainsAny(s, "()") {
		return "", "", false
	}
	return s, "", true
}

// HandleAction implements Dialog.
func (d *Permissions) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.adding {
		return d.addAction(a)
	}
	if d.confirm != "" {
		switch a {
		case keymap.SelectAccept:
			id := d.confirm
			d.confirm, d.sent = "", true
			return true, intent(RuleRemoveIntent{RuleID: id})
		case keymap.SelectCancel:
			d.confirm = ""
		}
		return true, nil
	}
	if d.typing {
		switch a {
		case keymap.SelectCancel:
			d.typing, d.search = false, ""
			d.clamp()
			return true, nil
		case keymap.SelectAccept, keymap.SelectNext:
			if key == "enter" || key == "down" {
				d.typing = false
				return true, nil
			}
		}
		return false, nil // text
	}
	switch a {
	case keymap.SelectCancel:
		if d.o.BlockedRetry {
			return true, d.closeBlocked()
		}
		return true, Close(d.ID(), "")
	case ActionRulesSearch:
		if d.tab() != tabBlocked {
			d.typing = true
		}
		return true, nil
	case keymap.TabsPrev, keymap.TabsNext:
		d.tabs.Action(a)
		d.cursor, d.notice, d.movedTab = 0, "", true
		return true, nil
	case keymap.SelectPrev:
		if n := d.count(); n > 0 {
			d.cursor = (d.cursor - 1 + n) % n
		}
		d.notice = ""
		return true, nil
	case keymap.SelectNext:
		if n := d.count(); n > 0 {
			d.cursor = (d.cursor + 1) % n
		}
		d.notice = ""
		return true, nil
	case keymap.SelectAccept:
		return true, d.activate(env)
	}
	return true, nil
}

// activate handles Enter on the focused row.
func (d *Permissions) activate(env Env) tea.Cmd {
	if d.tab() == tabBlocked && d.o.BlockedRetry && d.cursor < len(d.blocked) && d.blocked[d.cursor].Source == "classifier" {
		d.mark(false)
		return nil
	}
	if d.tab() == tabBlocked {
		// Offer an allow rule for the blocked call (the retry is the
		// model's next attempt once the rule exists).
		if d.cursor >= len(d.blocked) || d.list == nil || d.sent {
			return nil
		}
		if !d.o.CanEdit {
			d.notice = "Adding rules needs the approver role (attached as " + nonEmptyStr(d.o.Role, "observer") + ")"
			return nil
		}
		d.adding, d.addText = true, blockedRule(d.blocked[d.cursor])
		d.tabs.Index, d.cursor = tabAllow, 0
		return nil
	}
	if d.list == nil || d.sent {
		return nil
	}
	i := d.cursor
	if d.hasAdd() {
		if i == 0 {
			if !d.o.CanEdit {
				d.notice = "Adding rules needs the approver role (attached as " + nonEmptyStr(d.o.Role, "observer") + ")"
				return nil
			}
			d.adding, d.addText = true, ""
			return nil
		}
		i--
	}
	rows := d.rows()
	if i < 0 || i >= len(rows) {
		return nil
	}
	r := rows[i]
	switch {
	case !r.Removable:
		d.notice = "Rules from the sxh-daemon configuration cannot be removed here"
	case !d.o.CanEdit:
		d.notice = "Removing rules needs the approver role (attached as " + nonEmptyStr(d.o.Role, "observer") + ")"
	default:
		d.confirm = r.ID
	}
	return nil
}

func (d *Permissions) addAction(a keymap.Action) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectCancel:
		d.adding, d.notice = false, ""
		return true, nil
	case keymap.TabsPrev, keymap.TabsNext:
		if d.addScope == "session" {
			d.addScope = "workspace"
		} else {
			d.addScope = "session"
		}
		return true, nil
	case keymap.SelectAccept:
		tool, res, ok := parseRule(d.addText)
		if !ok {
			d.notice = "Write the rule as tool or tool(pattern), for example execute_shell(npm test *)"
			return true, nil
		}
		d.adding, d.sent, d.notice = false, true, ""
		return true, intent(RuleAddIntent{Scope: d.addScope, ToolPattern: tool, ResourcePattern: res, Effect: d.effect()})
	}
	return false, nil // text input
}

// HandleKey implements Dialog: text for the search box and the add form.
func (d *Permissions) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	var field *string
	switch {
	case d.adding:
		field = &d.addText
	case d.typing:
		field = &d.search
	case d.tab() == tabBlocked && d.o.BlockedRetry && d.confirm == "":
		if msg.String() == "r" {
			d.mark(true)
			return true, nil
		}
		return false, nil
	default:
		return false, nil
	}
	switch msg.String() {
	case "backspace":
		if r := []rune(*field); len(r) > 0 {
			*field = string(r[:len(r)-1])
		}
	case "space":
		*field += " "
	default:
		if msg.Text == "" {
			return false, nil
		}
		*field += term.Sanitize(msg.Text, term.Inline)
	}
	if d.typing {
		d.cursor = 0
		d.clamp()
	}
	return true, nil
}

// Paste adds text to the active field.
func (d *Permissions) Paste(text string) bool {
	switch {
	case d.adding:
		d.addText += term.Sanitize(text, term.Inline)
	case d.typing:
		d.search += term.Sanitize(text, term.Inline)
	default:
		return false
	}
	return true
}

// Sync asks for a reload when grants changed.
func (d *Permissions) Sync(env Env, ch state.Change) tea.Cmd {
	if env.Session == nil || d.list == nil {
		return nil
	}
	rev, brev := state.RulesRev(env.Session), state.BlockedRev(env.Session)
	if rev != d.rev || brev != d.brev {
		d.rev, d.brev = rev, brev
		return intent(RulesRefreshIntent{})
	}
	return nil
}

func (d *Permissions) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

var tabIntro = map[int]string{
	tabAllow:     "sxh won't ask before using allowed tools.",
	tabAsk:       "sxh will always ask before using these tools.",
	tabDeny:      "sxh will never use denied tools.",
	tabWorkspace: "Rules saved for this workspace apply to every session in it and survive restarts.",
}

// View implements Dialog.
func (d *Permissions) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{d.tabs.View(th, w), ""}
	var list []string // the rows (cut first when short)
	mode := ""
	if d.list != nil {
		mode = d.list.Mode
		if mode == "" {
			mode = "default"
		}
	} else if env.Session != nil {
		mode = env.Session.PermissionMode()
	}
	switch {
	case d.tab() == tabBlocked:
		if !env.HasGate(GatePermissionBlocked) {
			body = append(body, "  "+th.Render(theme.Subtle, "Recently blocked calls need sxh-daemon "+GatePermissionBlocked+" support."))
		} else if len(d.blocked) == 0 {
			body = append(body, "  No recent blocks. Calls the rules or the mode deny will appear here.")
		} else if d.o.BlockedRetry && d.autoBlocks() > 0 {
			body = append(body, "  Commands auto mode recently blocked. Approving adds no rule.", "")
			list = d.blockedRows(env, w)
		} else {
			body = append(body, "  Calls denied without asking (deny rules, plan mode, dontAsk, auto mode), newest first.", "")
			for i, b := range d.blocked {
				line := term.Sanitize(blockedRule(b), term.Inline)
				why := b.Reason
				if b.Source == "classifier" && why != "" {
					why = "Auto mode: " + why // as Claude Code's list reads
				}
				if why == "" && b.Mode != "" {
					why = b.Mode + " mode"
				}
				if why != "" {
					line += th.Render(theme.Subtle, " · "+term.Sanitize(why, term.Inline))
				}
				list = append(list, d.row(env, i, line, w))
			}
		}
	case d.list == nil && d.err == "":
		body = append(body, "  "+th.Render(theme.Subtle, "Loading rules…"))
	case d.tab() == tabAuto:
		body = append(body, d.autoModeRows(env, w)...)
	default:
		intro := tabIntro[d.tab()]
		if d.tab() == tabAllow && mode == "auto" {
			// Claude Code 2.1.337's Allow tab in auto mode.
			intro = "sxh won't ask for these. Rules off in auto mode aren't listed."
		}
		body = append(body, "  "+intro)
		if mode != "" {
			m := "  " + th.Render(theme.Subtle, "Mode: "+mode)
			if d.list != nil && d.list.ModeSource == "parent" {
				m += th.Render(theme.Subtle, " (inherited from the parent session)")
			}
			body = append(body, m)
		}
		if d.tab() == tabWorkspace && d.o.Workspace != "" {
			body = append(body, "  "+th.Render(theme.Subtle, "Workspace: "+term.Sanitize(d.o.Workspace, term.Inline)))
		}
		body = append(body, "")
		body = append(body, d.searchBox(env, w)...)
		if d.hasAdd() {
			label := "Add a new rule…"
			if d.adding {
				label = "Add " + d.effect() + " rule: " + d.addText + "▏" + th.Render(theme.Subtle, "  ("+d.addScope+" · ←/→ to change)")
			}
			list = append(list, d.row(env, 0, label, w))
		}
		off := 0
		if d.hasAdd() {
			off = 1
		}
		rows := d.rows()
		for i, r := range rows {
			label := term.Sanitize(ruleText(r), term.Inline) + th.Render(theme.Subtle, " · "+r.Source)
			if d.confirm == r.ID {
				label += th.Render(theme.Warning, "  remove? Enter to confirm · Esc to keep")
			}
			list = append(list, d.row(env, i+off, label, w))
		}
		if len(rows) == 0 && d.search != "" {
			list = append(list, "    "+th.Render(theme.Subtle, "No rules match"))
		}
		if d.tab() == tabWorkspace && d.list != nil && len(d.list.Protected.Dirs)+len(d.list.Protected.Files) > 0 {
			prot := append(append([]string{}, d.list.Protected.Dirs...), d.list.Protected.Files...)
			list = append(list, "")
			list = append(list, term.WrapIndent(th.Render(theme.Subtle, "Protected paths always ask: "+strings.Join(prot, ", ")), w, "  ", "  ")...)
		}
	}
	if d.err != "" {
		list = append(list, "  "+th.Render(theme.Error, term.Truncate(term.Sanitize(d.err, term.Inline), max1(w-2))))
	}
	if d.notice != "" {
		list = append(list, "  "+th.Render(theme.Warning, term.Truncate(d.notice, max1(w-2))))
	}
	hint := "↓ to navigate · ←/→ to switch · / to search · Esc to close"
	switch {
	case d.tab() == tabBlocked && d.o.BlockedRetry && d.autoBlocks() > 0:
		hint = "↑/↓ to navigate · r to retry · Enter to approve · Esc to " + d.escLabel()
	case d.tab() == tabBlocked:
		hint = "Enter to allow · ←/→ to switch · Esc to close"
	case d.adding:
		hint = "Enter to add · ←/→ to change scope · Esc to cancel"
	case d.typing:
		hint = "Type to filter · Enter to keep · Esc to clear"
	case d.sent:
		hint = "Saving…"
	}
	f := Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}
	if h > 0 {
		if room := h - f.Height(len(body)); len(list) > room {
			// Keep the focused row in view.
			start := 0
			if room > 1 {
				start = min(max(d.cursor-room+2, 0), len(list)-room+1)
				list = append(list[start:start+room-1:start+room-1], "  "+th.Render(theme.Subtle, fmt.Sprintf("%s %d more", g.Down, len(list)-room+1)))
			} else {
				list = list[:max(room, 0)]
			}
		}
	}
	return f.Render(env, append(body, list...), w, h)
}

func (d *Permissions) row(env Env, i int, label string, w int) string {
	th, g := env.Theme, env.Glyphs
	if i == d.cursor && !d.typing {
		return "  " + th.Render(theme.Suggestion, g.Prompt) + " " + term.Truncate(label, max1(w-4))
	}
	return "    " + term.Truncate(label, max1(w-4))
}

// escLabel says what Esc does on the Recently blocked tab (Claude Code
// 2.1.337: "close", "approve N blocked", "retry N blocked", or "tell
// Claude next prompt" for a retry marked while a turn runs).
func (d *Permissions) escLabel() string {
	approve, retry := d.marks()
	switch {
	case len(retry) > 0 && d.o.MidTurn != nil && d.o.MidTurn():
		return "tell sxh next prompt"
	case len(retry) > 0:
		return "retry " + strconv.Itoa(len(retry)) + " blocked"
	case len(approve) > 0:
		return "approve " + strconv.Itoa(len(approve)) + " blocked"
	}
	return "close"
}

// blockedReasonMax is where Claude Code cuts a block's reason in the
// list (200 characters).
const blockedReasonMax = 200

// blockedLabel is what a blocked call is called in the list: the
// command's description when the call gave one, else the call.
func blockedLabel(b BlockedEntry) string {
	for _, s := range []string{b.Summary, b.Resource, b.Title, b.Tool} {
		if s = strings.TrimSpace(term.Sanitize(s, term.Inline)); s != "" {
			return s
		}
	}
	return "call"
}

// blockedRows draws the Recently blocked list as Claude Code 2.1.337
// (captures/permission-modes/claude-code/permissions-auto-1.txt):
//
//	❯ 1. ✘ Force push  Auto mode: [Git Destructive] Block `git push …
//	                   (the reason, dim, wrapped under itself)
//
//	╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//	 git push --force origin master
//	╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//
// An approved row shows ✔, a row marked for a retry adds "(retry)".
func (d *Permissions) blockedRows(env Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	var out []string
	for i, b := range d.blocked {
		lead := "    "
		if i == d.cursor {
			lead = "  " + th.Render(theme.Suggestion, g.Prompt) + " "
		}
		num := strconv.Itoa(i+1) + ". "
		mark := th.Render(theme.Error, g.Cross)
		if d.approved[b.Sequence] {
			mark = th.Render(theme.Success, g.Check)
		}
		label := blockedLabel(b)
		if d.retry[b.Sequence] {
			label += th.Render(theme.Subtle, " (retry)")
		}
		why := strings.Join(strings.Fields(term.Sanitize(b.Reason, term.Inline)), " ")
		if b.Source == "classifier" {
			why = "Auto mode: " + truncateRunes(nonEmptyStr(why, "No reason provided"), blockedReasonMax, g.Ellipsis)
		} else if why == "" && b.Mode != "" {
			why = b.Mode + " mode"
		}
		head := lead + num + mark + " " + label
		indent := 4 + len(num) + 2 + term.Width(label) + 2
		avail := w - indent
		if why == "" || avail < 20 {
			out = append(out, term.Truncate(head, max1(w)))
			if why != "" {
				for _, ln := range term.Wrap(why, max1(w-9)) {
					out = append(out, strings.Repeat(" ", 9)+th.Render(theme.Subtle, ln))
				}
			}
			continue
		}
		for j, ln := range term.Wrap(why, avail) {
			if j == 0 {
				out = append(out, head+"  "+th.Render(theme.Subtle, ln))
			} else {
				out = append(out, strings.Repeat(" ", indent)+th.Render(theme.Subtle, ln))
			}
		}
	}
	if d.cursor < len(d.blocked) {
		b := d.blocked[d.cursor]
		cmd := nonEmptyStr(strings.TrimSpace(term.Sanitize(b.Resource, term.ToolOutput)), b.Tool)
		rule := "  " + th.Render(theme.Subtle, strings.Repeat(g.Dashed, max1(w-4)))
		out = append(out, "", rule)
		for _, ln := range strings.Split(cmd, "\n") {
			for _, wl := range term.Wrap(ln, max1(w-5)) {
				out = append(out, "   "+wl)
			}
		}
		out = append(out, rule)
	}
	return out
}

// truncateRunes cuts s to n runes, the ellipsis included.
func truncateRunes(s string, n int, ellipsis string) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + ellipsis
}

// searchBox is the rounded search field (tui/27).
func (d *Permissions) searchBox(env Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	inner := max1(w - 6)
	text := g.Search + " "
	if d.search == "" && !d.typing {
		text += th.Render(theme.Subtle, "Search…")
	} else {
		text += d.search
		if d.typing {
			text += "▏"
		}
	}
	return []string{
		"  " + g.RoundTL + strings.Repeat(g.BoxH, inner+2) + g.RoundTR,
		"  " + g.BoxV + " " + term.PadRight(term.Truncate(text, inner), inner) + " " + g.BoxV,
		"  " + g.RoundBL + strings.Repeat(g.BoxH, inner+2) + g.RoundBR,
	}
}

// autoModeRows is the Auto mode tab (PERM-28; Claude Code 2.1.337:
// "Soft allow / Soft deny / Hard deny / Environment" with the built-in
// rule counts). sxh shows the classifier's rule lists; they are set in
// the settings files (autoMode) or the daemon configuration (auto_mode).
func (d *Permissions) autoModeRows(env Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	am := d.list.AutoMode
	if am == nil {
		return []string{"  " + th.Render(theme.Subtle, "Auto mode needs sxh-daemon auto_mode support.")}
	}
	out := term.WrapIndent("Rules of the auto mode classifier, as plain sentences. Set them with autoMode in your user settings or auto_mode in the sxh-daemon configuration.", w, "  ", "  ")
	if !am.Available {
		out = append(out, "  "+th.Render(theme.Warning, term.Truncate("Auto mode is turned off by "+term.Sanitize(am.DisabledBy, term.Inline), max1(w-2))))
	}
	out = append(out, "")
	kind := "Built-in rules"
	if am.Custom {
		kind = "Configured rules"
	}
	row := func(label string, n int) string {
		return "    " + label + strings.Repeat(" ", max(20-len(label), 1)) + th.Render(theme.Success, g.Check) + " " + kind + " " + g.Sep + " " + strconv.Itoa(n) + " " + g.Sep + " on"
	}
	out = append(out, row("Soft allow", len(am.Rules.Allow)), row("Soft deny", len(am.Rules.SoftDeny)), row("Hard deny", len(am.Rules.HardDeny)))
	const shown = 5
	pad := strings.Repeat(" ", 24)
	for i, e := range am.Rules.Environment {
		lead := pad
		if i == 0 {
			lead = "    Environment" + strings.Repeat(" ", 9)
		}
		if i == shown {
			out = append(out, pad+th.Render(theme.Subtle, g.Ellipsis+" +"+strconv.Itoa(len(am.Rules.Environment)-shown)+" lines"))
			break
		}
		out = append(out, lead+term.Truncate(term.Sanitize(strings.ReplaceAll(e, "**", ""), term.Inline), max1(w-len(pad))))
	}
	if am.ClassifyAllShell {
		out = append(out, "", "  "+th.Render(theme.Subtle, "Every shell command that is not read-only is reviewed (classifyAllShell)."))
	}
	return out
}
