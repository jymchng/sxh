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
	// Settings rules (source "settings"): the rule as written, its
	// settings scope (user|project|local|managed) and file.
	Rule  string `json:"rule,omitempty"`
	Scope string `json:"scope,omitempty"`
	File  string `json:"file,omitempty"`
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
	// Sections are the lists as configured (nil from an older daemon:
	// the tab is then read-only).
	Sections map[string]AutoModeSection `json:"sections"`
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
	// A hook's denial (source "hook"): the event and the hook.
	HookEvent string `json:"hook_event,omitempty"`
	Command   string `json:"command,omitempty"`
}

// BlockedRetryIntent approves calls auto mode blocked for a retry
// (permission.blocked.retry): Approve is told to the model with the next
// request, Retry starts it now. No rule is added.
type BlockedRetryIntent struct {
	Approve, Retry []int64
}

// RulesRefreshIntent asks the app to (re)load the rule list.
type RulesRefreshIntent struct{}

// RuleAddIntent adds a rule: to a settings file (Scope local, project
// or user; settings.update on permissions.<effect>) as Claude Code's
// "Where should this rule be saved?" does, or as a grant (session,
// workspace; permission.rules.add).
type RuleAddIntent struct {
	Scope           string
	ToolPattern     string
	ResourcePattern string
	Effect          string // allow | ask | deny
	Rule            string // as written: tool or tool(pattern)
}

// RuleRemoveIntent removes a rule: a grant (permission.rules.remove) or,
// with Scope set, a rule of that settings file (settings.update).
type RuleRemoveIntent struct {
	RuleID, Scope, Rule, Effect string
}

// DirAddIntent asks the app for the "Add directory to workspace" dialog.
type DirAddIntent struct{}

// DirRemoveIntent removes an additional working directory
// (session.remove_dir); the user confirmed it.
type DirRemoveIntent struct{ Path string }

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
	// Editor names the user's editor, for "View in editor (vi)".
	Editor string
	// Home shortens paths ("~/…").
	Home string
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
	// header: the tab header has the focus (Claude Code 2.1.341 opens
	// a rule tab with it, the list pointer dim); ↓ moves it to the
	// list, ↑ on the first row back.
	header bool
	// add form: the rule field, then "Where should this rule be saved?"
	adding   bool
	addText  string
	addScope string
	addRule  string // the rule being placed (the picker is open)
	pick     *Select
	// remove confirmation
	confirm string // rule id awaiting confirmation
	// the Workspace tab: the directory the session started in, the
	// additional working directories, the one awaiting removal
	primary    string
	dirs       []string
	dirConfirm string
	notice     string
	sent       bool
	// Recently blocked marks, by sequence (BlockedRetry).
	approved, retry map[int64]bool
	movedTab        bool
	// the Auto mode tab
	auto autoTab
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
	return &Permissions{header: true, o: o, addScope: "local", primary: o.Workspace, tabs: Tabs{Title: "Permissions", Labels: labels, Index: tabAllow}}
}

// SetDirs installs the working directories (workspace.roots).
func (d *Permissions) SetDirs(primary string, roots []string) {
	if primary != "" {
		d.primary = primary
	}
	d.dirs = append([]string(nil), roots...)
	d.clamp()
}

// Changed adds a line to the record kept when the dialog closes
// ("Added allow rule X", "Removed directory X from workspace").
func (d *Permissions) Changed(line string) { d.AutoDone(AutoOutcome{Text: line}) }

// Done ends a pending edit (the app reloads the lists).
func (d *Permissions) Done() { d.sent = false }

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
	// Claude Code's onDone gets the approval, not "Permissions dialog
	// dismissed" (2.1.337 source; live 2.1.341: no notice mid-turn).
	return tea.Batch(intent(BlockedRetryIntent{Approve: approve, Retry: retry}), CloseDone(d.ID()))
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
		case tabAllow, tabAsk, tabDeny:
			if r.Effect != d.effect() {
				continue
			}
			if r.AutoOff && d.list.Mode == "auto" {
				continue // "Rules off in auto mode are hidden."
			}
			if shippedDefault(r) {
				continue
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
// hasAdd: the rule tabs lead with "Add a new rule…", hidden while a
// search filters the list (Claude Code 2.1.341).
func (d *Permissions) hasAdd() bool {
	return d.ruleTab() && d.search == ""
}

func (d *Permissions) count() int {
	if d.tab() == tabBlocked {
		return len(d.blocked)
	}
	if d.tab() == tabAuto {
		return len(d.autoRows())
	}
	if d.tab() == tabWorkspace {
		return 1 + len(d.dirs)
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

// ruleText is `tool(resource)` or `tool` (a settings rule as written).
func ruleText(r Rule) string {
	if r.Rule != "" {
		return r.Rule
	}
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
	if d.tab() == tabAuto && d.auto.view != autoList {
		return d.autoAction(a, key)
	}
	if d.adding {
		return d.addAction(a)
	}
	if d.pick != nil {
		return d.pickAction(a, key)
	}
	if d.typing {
		switch a {
		case keymap.SelectCancel:
			d.typing, d.search = false, ""
			d.clamp()
			return true, nil
		case keymap.SelectAccept, keymap.SelectNext:
			if key == "enter" || key == "down" {
				d.typing, d.header, d.cursor = false, false, 0
				return true, nil
			}
		}
		return false, nil // text
	}
	switch a {
	case keymap.SelectCancel:
		var report tea.Cmd
		if out := d.auto.out; len(out) > 0 {
			d.auto.out = nil
			report = intent(AutoOutcomesIntent{Outcomes: out})
		}
		if d.o.BlockedRetry {
			return true, tea.Batch(d.closeBlocked(), report)
		}
		return true, tea.Batch(Close(d.ID(), ""), report)
	case ActionRulesSearch:
		if d.tab() != tabBlocked {
			d.typing = true
		}
		return true, nil
	case keymap.TabsPrev, keymap.TabsNext:
		d.tabs.Action(a)
		// The focus stays where it was, on the header or in the list
		// (Claude Code 2.1.358, live, OWN-122: ↓ then → shows the next
		// tab with the list's hint).
		d.cursor, d.notice, d.movedTab = 0, "", true
		if d.count() == 0 {
			// A tab with nothing to select (Recently blocked with no
			// block) gives the focus back to the header.
			d.header = true
		}
		return true, nil
	case keymap.SelectPrev:
		d.notice = ""
		if d.headTab() {
			// Claude Code 2.1.341: ↑ on the first row goes back to the
			// tab header; the list does not wrap.
			if d.header {
				return true, nil
			}
			if d.cursor == 0 {
				d.header = true
				return true, nil
			}
			d.cursor--
			return true, nil
		}
		if n := d.count(); n > 0 {
			d.cursor = (d.cursor - 1 + n) % n
		}
		return true, nil
	case keymap.SelectNext:
		d.notice = ""
		if d.headTab() && d.header {
			d.header, d.cursor = false, 0
			return true, nil
		}
		// ↓ on the last row of Auto mode and Workspace goes to the first
		// (2.1.358, live); the rule tabs stop there.
		if d.ruleTab() {
			if n := d.count(); d.cursor < n-1 {
				d.cursor++
			}
			return true, nil
		}
		if n := d.count(); n > 0 {
			d.cursor = (d.cursor + 1) % n
		}
		return true, nil
	case keymap.SelectAccept:
		if d.headTab() && d.header {
			return true, nil
		}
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
		if d.blocked[d.cursor].Source == "hook" {
			// A hook's denial: no rule lifts it, so nothing is prefilled.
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
	if d.tab() == tabAuto {
		return d.autoActivate()
	}
	if d.tab() == tabWorkspace {
		if !d.o.CanEdit {
			d.notice = "Changing the working directories needs the approver role (attached as " + nonEmptyStr(d.o.Role, "observer") + ")"
			return nil
		}
		if d.cursor == 0 {
			return intent(DirAddIntent{})
		}
		if i := d.cursor - 1; i < len(d.dirs) {
			d.dirConfirm = d.dirs[i]
			d.pick = NewSelect([]Option{{Label: "Yes, remove", Value: "yes"}, {Label: "No", Value: "no"}})
		}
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
	settings := r.Source == "settings" && r.Scope != "managed" && r.Scope != ""
	switch {
	case !r.Removable && !settings:
		d.notice = "Rules from the sxh-daemon configuration cannot be removed here"
		if r.Source == "settings" {
			d.notice = "This rule is set by your organization's managed settings and can't be modified here."
		}
	case !d.o.CanEdit:
		d.notice = "Removing rules needs the approver role (attached as " + nonEmptyStr(d.o.Role, "observer") + ")"
	default:
		d.confirm = r.ID
		d.pick = NewSelect([]Option{{Label: "Yes, delete", Value: "yes"}, {Label: "No", Value: "no"}})
	}
	return nil
}

// ruleByID finds a listed rule.
func (d *Permissions) ruleByID(id string) (Rule, bool) {
	if d.list != nil {
		for _, r := range d.list.Rules {
			if r.ID == id {
				return r, true
			}
		}
	}
	return Rule{}, false
}

// pickAction drives the open choice: where a new rule is saved, or a
// delete or remove confirmation.
func (d *Permissions) pickAction(a keymap.Action, key string) (bool, tea.Cmd) {
	switch d.pick.Action(a, key) {
	case SelectCancel:
		d.pick, d.confirm, d.dirConfirm, d.addRule = nil, "", "", ""
		return true, nil
	case SelectChosen:
	default:
		return true, nil
	}
	o, _ := d.pick.Current()
	d.pick = nil
	switch {
	case d.addRule != "":
		rule := d.addRule
		d.addRule = ""
		tool, res, _ := parseRule(rule)
		d.sent = true
		return true, intent(RuleAddIntent{Scope: o.Value, ToolPattern: tool, ResourcePattern: res, Effect: d.effect(), Rule: rule})
	case d.confirm != "":
		id := d.confirm
		d.confirm = ""
		if o.Value != "yes" {
			return true, nil
		}
		r, _ := d.ruleByID(id)
		in := RuleRemoveIntent{RuleID: id, Effect: r.Effect, Rule: ruleText(r)}
		if r.Source == "settings" {
			in.Scope = r.Scope
		}
		d.sent = true
		return true, intent(in)
	case d.dirConfirm != "":
		p := d.dirConfirm
		d.dirConfirm = ""
		if o.Value != "yes" {
			return true, nil
		}
		d.sent = true
		return true, intent(DirRemoveIntent{Path: p})
	}
	return true, nil
}

// saveTargets are Claude Code's "Where should this rule be saved?"
// choices, "~/.claude" and ".claude/" read "~/.sxh" and ".sxh/".
func saveTargets() []Option {
	return []Option{
		{Label: "Project settings (local)", Value: "local", Description: "Saved in .sxh/settings.local.json"},
		{Label: "Project settings", Value: "project", Description: "Checked in at .sxh/settings.json"},
		{Label: "User settings", Value: "user", Description: "Saved in ~/.sxh/settings.json"},
	}
}

func (d *Permissions) addAction(a keymap.Action) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectCancel:
		d.adding, d.notice = false, ""
		return true, nil
	case keymap.SelectAccept:
		tool, res, ok := parseRule(d.addText)
		if !ok {
			d.notice = "Write the rule as tool or tool(pattern), for example Bash(npm test *)"
			return true, nil
		}
		rule := tool
		if res != "" {
			rule += "(" + res + ")"
		}
		d.adding, d.notice, d.addRule = false, "", rule
		d.pick = NewSelect(saveTargets())
		return true, nil
	}
	return false, nil // text input
}

// HandleKey implements Dialog: text for the search box and the add form.
func (d *Permissions) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if d.tab() == tabAuto && d.auto.view != autoList {
		return d.autoKey(msg), nil
	}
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
	case d.ruleTab() && msg.Text != "" && msg.String() != "space" && d.pick == nil && d.confirm == "":
		// Claude Code 2.1.341: typing on a rule tab goes to its search
		// field.
		d.typing, d.search = true, ""
		field = &d.search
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
	case d.tab() == tabAuto && d.auto.view == autoInput:
		d.auto.text += strings.ReplaceAll(term.Sanitize(text, term.Prose), "\r", "")
	case d.tab() == tabAuto && d.auto.view != autoList:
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
	tabAllow: "sxh won't ask before using allowed tools.",
	tabAsk:   "sxh will always ask for confirmation before using these tools.",
	tabDeny:  "sxh will always reject requests to use denied tools.",
}

// View implements Dialog.
func (d *Permissions) View(env Env, w, h int) []string {
	if rows, ok := d.autoViewRows(env, w, h); ok {
		return rows
	}
	if rows, ok := d.overlayView(env, w, h); ok {
		return rows
	}
	th, g := env.Theme, env.Glyphs
	d.tabs.Blurred = !(d.headTab() && d.header && !d.typing && !d.adding && d.pick == nil)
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
			body = append(body, "  No recent blocks. Commands auto mode blocks will appear here.")
		} else if d.o.BlockedRetry && d.autoBlocks() > 0 {
			body = append(body, "  Commands auto mode recently blocked. Approving adds no rule.", "")
			list = d.blockedRows(env, w)
		} else {
			body = append(body, "  Calls denied without asking (deny rules, plan mode, dontAsk, auto mode, hooks), newest first.", "")
			for i, b := range d.blocked {
				line := term.Sanitize(blockedRule(b), term.Inline)
				why := b.Reason
				if b.Source == "classifier" && why != "" {
					why = "Auto mode: " + why // as Claude Code's list reads
				}
				if b.Source == "hook" {
					why = nonEmptyStr(b.HookEvent, "PreToolUse") + " hook"
					if b.Command != "" {
						why += " [" + b.Command + "]"
					}
					if b.Reason != "" {
						why += ": " + b.Reason
					}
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
	case d.tab() == tabWorkspace:
		// Claude Code 2.1.358 (live, OWN-122): the tab's sentence, then
		// "Started in:" and two spaces; no line for an empty list.
		for _, l := range term.Wrap("sxh can read files in the workspace, and make edits when auto-accept edits is on.", max1(w-4)) {
			body = append(body, "  "+l)
		}
		body = append(body, "",
			"  "+th.Render(theme.Subtle, "Started in:  ")+term.Sanitize(d.showPath(d.primary), term.Inline), "")
		list = append(list, d.row(env, 0, "Add directory"+g.Ellipsis, w))
		for i, p := range d.dirs {
			list = append(list, d.row(env, i+1, term.Sanitize(d.showPath(p), term.Inline), w))
		}
	case d.list == nil && d.err == "":
		body = append(body, "  "+th.Render(theme.Subtle, "Loading rules…"))
	case d.tab() == tabAuto:
		var head []string
		head, list = d.autoModeRows(env, w)
		body = append(body, head...)
	default:
		intro := tabIntro[d.tab()]
		if d.tab() == tabAllow && (mode == "auto" || d.o.AutoMode) {
			// Claude Code 2.1.341 (live) says so in every mode once auto
			// mode is available (the Auto mode tab is there); the words
			// are 2.1.352's (2.1.351: "…won't ask for these. Rules off
			// in auto mode aren't listed.").
			intro = "sxh won't ask to use these tools. Rules off in auto mode are hidden."
		}
		body = append(body, "  "+intro, "")
		body = append(body, d.searchBox(env, w)...)
		body = append(body, "")
		if d.hasAdd() {
			list = append(list, d.row(env, 0, "Add a new rule"+g.Ellipsis, w))
		}
		off := 0
		if d.hasAdd() {
			off = 1
		}
		rows := d.rows()
		for i, r := range rows {
			label := term.Sanitize(ruleText(r), term.Inline) + th.Render(theme.Subtle, " · "+ruleSource(r))
			list = append(list, d.row(env, i+off, label, w))
		}
		if len(rows) == 0 && d.search != "" {
			list = append(list, "  "+th.Render(theme.Subtle, `No rules match "`+term.Sanitize(d.search, term.Inline)+`"`))
		}
	}
	if d.err != "" {
		list = append(list, "  "+th.Render(theme.Error, term.Truncate(term.Sanitize(d.err, term.Inline), max1(w-2))))
	}
	if d.notice != "" {
		list = append(list, "  "+th.Render(theme.Warning, term.Truncate(d.notice, max1(w-2))))
	}
	hint := "↓ to navigate · ←/→ to switch · / to search · esc to close"
	switch {
	case d.tab() == tabBlocked && d.o.BlockedRetry && d.autoBlocks() > 0:
		hint = "↑/↓ to navigate · r to retry · enter to approve · esc to " + d.escLabel()
		if a, r := d.marks(); len(a)+len(r) > 0 {
			// Claude Code 2.1.341 (live, captures/cc-2.1.341/retry-notice)
			// drops the navigation hint once a row is marked.
			hint = "r to retry · enter to approve · esc to " + d.escLabel()
		}
	case d.tab() == tabBlocked && len(d.blocked) == 0:
		hint = "←/→ to switch · esc to close"
	case d.tab() == tabBlocked:
		hint = "enter to allow · ←/→ to switch · esc to close"
	case d.tab() == tabAuto && !d.sent && d.list != nil && (!d.header || d.typing):
		hint = d.autoHint()
	case d.tab() == tabAuto:
	case d.tab() == tabWorkspace && d.header:
		hint = "↓ to navigate · ←/→ to switch · esc to close"
	case d.tab() == tabWorkspace && len(d.dirs) == 0:
		// One row: nothing to navigate (2.1.358, live).
		hint = "←/→ to switch · enter to select · esc to close"
	case d.tab() == tabWorkspace:
		hint = "↑/↓ to navigate · ←/→ to switch · enter to select · esc to close"
	case d.typing:
		hint = "esc to clear"
	case d.ruleTab() && !d.header:
		hint = "←/→ to switch · / to search · enter to select · esc to close"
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
	if i == d.cursor && d.headTab() && (d.header || d.typing) {
		// The list keeps a dim pointer while the header or the search
		// field has the focus (Claude Code 2.1.341).
		return "  " + th.Render(theme.Subtle, g.Prompt) + " " + term.Truncate(label, max1(w-4))
	}
	if i == d.cursor && !d.typing {
		if d.ruleTab() {
			return "  " + th.Render(theme.Suggestion, g.Prompt) + " " + th.Render(theme.Suggestion, term.Truncate(label, max1(w-4)))
		}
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

// escLine is the dim row under the Recently blocked list once a row is
// marked, as Claude Code 2.1.341 (live, captures/cc-2.1.341/retry-notice):
// "esc to approve 2 blocked calls", "esc to retry 2 blocked calls", or
// "esc to tell Claude about 2 blocked calls at your next prompt" for a
// retry marked while a turn runs (sxh names itself). Empty otherwise.
func (d *Permissions) escLine(env Env, w int) string {
	approve, retry := d.marks()
	n, what := len(approve), "approve"
	switch {
	case len(retry) > 0 && d.o.MidTurn != nil && d.o.MidTurn():
		n, what = len(retry), "tell sxh about"
	case len(retry) > 0:
		n, what = len(retry), "retry"
	}
	if n == 0 {
		return ""
	}
	noun := "call"
	if n != 1 {
		noun = "calls"
	}
	line := "esc to " + what + " " + strconv.Itoa(n) + " blocked " + noun
	if what == "tell sxh about" {
		line += " at your next prompt"
	}
	return "     " + env.Theme.Render(theme.Subtle, term.Truncate(line, max1(w-5)))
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
		// The row between the list and the box says what Esc sends
		// once a row is marked (Claude Code 2.1.341, live).
		out = append(out, d.escLine(env, w), rule)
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

// searchBox is Claude Code 2.1.341's search line: "⌕ type to search"
// dim when empty; while typing, the glyph in the suggestion colour, the
// text and a reverse-video caret; the kept text dim once the focus
// leaves it.
func (d *Permissions) searchBox(env Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	switch {
	case d.typing:
		return []string{"  " + term.Truncate(th.Render(theme.Suggestion, g.Search)+" "+d.search+theme.Spec{Reverse: true}.Render(" "), max1(w-2))}
	case d.search == "":
		return []string{"  " + th.Render(theme.Subtle, term.Truncate(g.Search+" type to search", max1(w-2)))}
	}
	return []string{"  " + th.Render(theme.Subtle, term.Truncate(g.Search+" "+d.search, max1(w-2)))}
}

// ruleSource names where a rule comes from.
func ruleSource(r Rule) string {
	if r.Source == "settings" {
		switch r.Scope {
		case "local":
			return "Project settings (local)"
		case "project":
			return "Project settings"
		case "user":
			return "User settings"
		case "managed":
			return "Managed settings"
		}
	}
	return r.Source
}

func (d *Permissions) showPath(p string) string { return term.HomeRel(p, d.o.Home) }

// overlayView draws the add-rule field, "Where should this rule be
// saved?" and the delete and remove confirmations (Claude Code 2.1.337).
func (d *Permissions) overlayView(env Env, w, h int) ([]string, bool) {
	th, g := env.Theme, env.Glyphs
	title := func(t string) string { return "  " + th.Render(theme.Suggestion, t) }
	var body []string
	hint := "enter to confirm · esc to cancel"
	switch {
	case d.adding:
		body = []string{title("Add " + d.effect() + " permission rule"), ""}
		body = append(body, "  Permission rule:", "  "+g.Prompt+" "+d.addText+"▏")
		body = append(body, "  "+th.Render(theme.Subtle, "e.g., WebFetch or Bash(ls:*)"))
		if d.notice != "" {
			body = append(body, "", "  "+th.Render(theme.Error, term.Truncate(d.notice, max1(w-2))))
		}
		hint = "enter to submit · esc to cancel"
	case d.pick != nil && d.addRule != "":
		body = []string{title("Add " + d.effect() + " permission rule"), "",
			"  " + th.Render(theme.TextStrong, term.Sanitize(d.addRule, term.Inline)), "", "  Where should this rule be saved?"}
	case d.pick != nil && d.confirm != "":
		r, _ := d.ruleByID(d.confirm)
		body = []string{title("Delete " + r.Effect + " rule?"), "",
			"  " + th.Render(theme.TextStrong, term.Sanitize(ruleText(r), term.Inline)), "", "  sxh stops applying this rule."}
	case d.pick != nil && d.dirConfirm != "":
		body = []string{title("Remove directory from workspace?"), "",
			"  " + th.Render(theme.TextStrong, term.Sanitize(d.showPath(d.dirConfirm), term.Inline)), "",
			"  sxh will no longer have access to files in this directory."}
	default:
		return nil, false
	}
	if d.pick != nil {
		body = append(body, "")
		for _, l := range d.pick.View(th, g, max1(w-1)) {
			body = append(body, " "+l)
		}
	}
	return Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}.Render(env, body, w, h), true
}

// ruleTab reports the Allow, Ask and Deny tabs (a rule list with its
// search field).
// headTab: the tab's header takes the focus (the rule tabs, Auto mode
// and Workspace; Claude Code 2.1.358, live).
func (d *Permissions) headTab() bool {
	return d.ruleTab() || d.tab() == tabAuto || d.tab() == tabWorkspace
}

func (d *Permissions) ruleTab() bool {
	t := d.tab()
	return t == tabAllow || t == tabAsk || t == tabDeny
}

// shippedDefault reports sxh-daemon's three shipped rules (Bash, tools
// that write, tools that reach the network: ask). They are how sxh
// asks where Claude Code asks without a rule, so the Ask tab does not
// list them (Claude Code 2.1.358, live, OWN-122: its Ask tab is empty
// in a new project).
func shippedDefault(r Rule) bool {
	if r.Source != "config" || r.Effect != "ask" || r.ResourcePattern != "" {
		return false
	}
	switch {
	case r.ToolPattern == "Bash" && len(r.ToolEffects) == 0:
		return true
	case r.ToolPattern == "*" && len(r.ToolEffects) == 1:
		return r.ToolEffects[0] == "write" || r.ToolEffects[0] == "network"
	}
	return false
}
