package dialogs

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The Auto mode tab of /permissions (PERM-28), as Claude Code 2.1.337's
// (captures/permission-modes/claude-code/permissions-auto-*.txt):
//
//	Extra rules for auto mode. Rules are plain sentences; new rules are saved to your user settings.
//
//	⌕ type to search
//
//	❯ Add a new rule…
//	  Soft allow          ✔ Built-in rules · 16 · on
//	  Soft deny           ✔ Built-in rules · 72 · on
//	  Soft deny           Never touch files under /srv/prod
//	  Hard deny           ✔ Built-in rules · 1 · on
//	  Environment         Built-in default document · enter to edit
//	                      Organization: None configured
//	                      … +16 lines
//
// Enter on "Add a new rule…" asks for the kind of rule and its sentence;
// on a rule it offers Edit and Delete; on a built-in row it shows the
// built-in rules and, when the user settings decide, switches them off or
// on; on Environment it opens the document in the editor. Every change is
// a settings.update of the user scope (autoMode.<section>).

// AutoModeSection is one list of permission.rules.list's auto_mode.sections.
type AutoModeSection struct {
	Builtin   int    `json:"builtin"`
	BuiltinOn bool   `json:"builtin_on"`
	Control   string `json:"control"` // empty | user | other
	Source    string `json:"source"`
	Entries   []struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	} `json:"entries"`
	User    []string `json:"user"`
	UserSet bool     `json:"user_set"`
	// Defaults are the built-in entries.
	Defaults []string `json:"defaults"`
}

// AutoDefaultsToken stands for the built-in entries inside a configured
// list ("$defaults", as in Claude Code's autoMode settings).
const AutoDefaultsToken = "$defaults"

// The section names, in the tab's order.
const (
	autoAllow    = "allow"
	autoSoftDeny = "soft_deny"
	autoHardDeny = "hard_deny"
	autoEnv      = "environment"
)

var autoSections = []string{autoAllow, autoSoftDeny, autoHardDeny, autoEnv}

// autoLabelWidth is the width of the section column (Claude Code pads
// the labels to 20).
const autoLabelWidth = 20

// autoEnvShown is how many lines of the environment document the row
// shows before "… +N lines".
const autoEnvShown = 5

func autoLabel(section string) string {
	switch section {
	case autoAllow:
		return "Soft allow"
	case autoSoftDeny:
		return "Soft deny"
	case autoHardDeny:
		return "Hard deny"
	}
	return "Environment"
}

func autoToken(section string) theme.Token {
	switch section {
	case autoAllow:
		return theme.Success
	case autoSoftDeny:
		return theme.Warning
	case autoHardDeny:
		return theme.Error
	}
	return theme.Text
}

// autoSource names a rule's source as the tab shows it.
func autoSource(source string) string {
	switch source {
	case "config":
		return "the sxh-daemon configuration"
	case "":
		return "user settings"
	}
	return source + " settings"
}

// AutoRuleIntent asks the application to change the user's auto mode
// settings: List is the new value of autoMode.<Section> in the user
// scope (nil removes the key). Done is the line the dialog reports when
// it closes; Failed starts the line of a failure.
type AutoRuleIntent struct {
	Section string
	List    []string
	Unset   bool
	Done    string
	Bold    string // the part of Done after it, shown in bold (a rule)
	Failed  string
}

// AutoEditorIntent asks the application to open the editor: on the
// built-in rules of a section (View: a read-only copy) or on the
// environment document, whose saved lines become autoMode.environment.
type AutoEditorIntent struct {
	Section string
	View    bool
	Lines   []string // the text the editor starts from
	// Replacing: the user had no environment entries, so the saved
	// document replaces the built-in one.
	Replacing bool
}

// AutoOutcome is one line the Auto mode tab reports when /permissions
// closes: Text, then Bold in bold, then Tail.
type AutoOutcome struct{ Text, Bold, Tail string }

// AutoOutcomesIntent carries the lines of the changes made on the Auto
// mode tab when the dialog closes; the application records them under
// "/permissions", as Claude Code does.
type AutoOutcomesIntent struct{ Outcomes []AutoOutcome }

type autoView int

const (
	autoList      autoView = iota
	autoKind               // "Add auto mode rule": the kind of rule
	autoInput              // the rule's sentence (add or edit)
	autoRule               // one rule: Edit, Delete, Cancel
	autoDelete             // "Delete auto mode rule?"
	autoBuiltins           // the built-in rules of a section
	autoToggle             // "Disable built-in rules?"
	autoEnvFirst           // "Replace the built-in environment?"
	autoEnvNoEdit          // a note in place of the editor
)

// autoRow is one row of the tab's list.
type autoRow struct {
	kind    string // add | builtins | entry | environment
	section string
	text    string
	source  string
	index   int // the entry's index among the user's entries of the section
}

// autoTab is the state of the Auto mode tab.
type autoTab struct {
	view    autoView
	sel     *Select
	section string
	row     autoRow
	editing bool
	text    string
	note    string
	out     []AutoOutcome
}

func (d *Permissions) autoSection(name string) AutoModeSection {
	if d.list == nil || d.list.AutoMode == nil {
		return AutoModeSection{BuiltinOn: true, Control: "empty"}
	}
	if s, ok := d.list.AutoMode.Sections[name]; ok {
		return s
	}
	// A daemon without sections: the resolved lists are all there is.
	s := AutoModeSection{BuiltinOn: true, Control: "empty"}
	if d.list.AutoMode.Custom {
		s.Control, s.Source = "other", "config"
	}
	switch name {
	case autoAllow:
		s.Builtin = len(d.list.AutoMode.Rules.Allow)
	case autoSoftDeny:
		s.Builtin = len(d.list.AutoMode.Rules.SoftDeny)
	case autoHardDeny:
		s.Builtin = len(d.list.AutoMode.Rules.HardDeny)
	default:
		s.Builtin, s.Defaults = len(d.list.AutoMode.Rules.Environment), d.list.AutoMode.Rules.Environment
	}
	return s
}

// autoEditable reports whether the tab may change the user's settings.
func (d *Permissions) autoEditable() bool {
	return d.o.CanEdit && d.list != nil && d.list.AutoMode != nil && d.list.AutoMode.Sections != nil
}

// autoRows are the rows of the list: without a search, "Add a new
// rule…", then each section's built-in row and rules, then the
// environment document; with one, the rules that match.
func (d *Permissions) autoRows() []autoRow {
	q := strings.ToLower(d.search)
	var rows []autoRow
	if q == "" {
		rows = append(rows, autoRow{kind: "add"})
	}
	for _, name := range autoSections {
		sec := d.autoSection(name)
		if name == autoEnv {
			if q == "" || d.autoEnvMatches(q) {
				rows = append(rows, autoRow{kind: "environment", section: name})
			}
			continue
		}
		if q == "" && !(sec.Control == "other" && !sec.BuiltinOn) {
			rows = append(rows, autoRow{kind: "builtins", section: name})
		}
		user := 0
		for _, e := range sec.Entries {
			r := autoRow{kind: "entry", section: name, text: e.Text, source: e.Source, index: -1}
			if e.Source == "user" {
				r.index = user
				user++
			}
			if q == "" || strings.Contains(strings.ToLower(e.Text), q) {
				rows = append(rows, r)
			}
		}
	}
	return rows
}

// autoEnvLines are the lines the environment row shows: the user's and
// other sources' entries when there are any, else the built-in document.
func (d *Permissions) autoEnvLines() (lines []string, own bool) {
	sec := d.autoSection(autoEnv)
	for _, e := range sec.Entries {
		lines = append(lines, e.Text)
	}
	if len(lines) > 0 {
		return lines, true
	}
	return sec.Defaults, false
}

func (d *Permissions) autoEnvMatches(q string) bool {
	lines, _ := d.autoEnvLines()
	for _, l := range lines {
		if strings.Contains(strings.ToLower(l), q) {
			return true
		}
	}
	return false
}

// autoEnvHead is the first line of the environment row.
func (d *Permissions) autoEnvHead() string {
	sec := d.autoSection(autoEnv)
	if len(sec.Entries) == 0 {
		kept := ""
		if sec.Control == "other" {
			kept = " · kept by " + autoSource(sec.Source)
		}
		return "Built-in default document" + kept + " · enter to edit"
	}
	var from []string
	seen := map[string]bool{}
	user, others := false, false
	for _, e := range sec.Entries {
		if e.Source == "user" {
			user = true
		} else {
			others = true
		}
		if s := autoSource(e.Source); !seen[s] {
			seen[s] = true
			from = append(from, s)
		}
	}
	how := "enter to edit"
	switch {
	case others && user:
		how = "enter to edit your entries"
	case others:
		how = "enter to add your own"
	}
	verb := "Replaces"
	if sec.BuiltinOn {
		verb = "Extends"
	}
	return verb + " the built-in default · from " + strings.Join(from, " and ") + " · " + how
}

// autoModeRows is the tab's body under the tabs.
func (d *Permissions) autoModeRows(env Env, w int) (head, list []string) {
	th, g := env.Theme, env.Glyphs
	am := d.list.AutoMode
	if am == nil {
		return []string{"  " + th.Render(theme.Subtle, "Auto mode needs sxh-daemon auto_mode support.")}, nil
	}
	head = term.WrapIndent("Extra rules for auto mode. Rules are plain sentences; new rules are saved to your user settings.", w, "  ", "  ")
	if !am.Available {
		head = append(head, "  "+th.Render(theme.Warning, term.Truncate("Auto mode is turned off by "+term.Sanitize(am.DisabledBy, term.Inline), max1(w-2))))
	}
	search := th.Render(theme.Subtle, g.Search+" type to search")
	if d.typing || d.search != "" {
		search = g.Search + " " + d.search
		if d.typing {
			search += "▏"
		}
	}
	head = append(head, "", "  "+search, "")
	rows := d.autoRows()
	pad := strings.Repeat(" ", autoLabelWidth)
	// Claude Code 2.1.337: columns - 4 - 4 - (digits of the row count + 2)
	// - the label column.
	textW := max1(w - 4 - 4 - (len(strconv.Itoa(len(rows))) + 2) - autoLabelWidth)
	for i, r := range rows {
		focused := i == d.cursor && !d.typing && !d.header
		lead := "    "
		if focused {
			lead = "  " + th.Render(theme.Suggestion, g.Prompt) + " "
		} else if i == d.cursor && !d.typing {
			// The pointer is dim while the header has the focus.
			lead = "  " + th.Render(theme.Subtle, g.Prompt) + " "
		}
		label := th.Render(autoToken(r.section), term.PadRight(autoLabel(r.section), autoLabelWidth))
		switch r.kind {
		case "add":
			text := "Add a new rule" + g.Ellipsis
			if focused {
				text = th.Render(theme.Suggestion, text)
			}
			list = append(list, lead+text)
		case "builtins":
			sec := d.autoSection(r.section)
			mark, state := th.Render(theme.Success, g.Check), "on"
			if !sec.BuiltinOn {
				mark, state = th.Render(theme.Subtle, g.RadioOff), "off"
			}
			name := "Built-in rules"
			if focused {
				name = th.Render(theme.Suggestion, name)
			}
			tail := " " + g.Sep + " " + strconv.Itoa(sec.Builtin) + " " + g.Sep + " " + state
			if sec.Control == "other" {
				tail += " " + g.Sep + " from " + autoSource(sec.Source)
			}
			list = append(list, lead+label+mark+" "+name+th.Render(theme.Subtle, tail))
		case "entry":
			lines := term.Wrap(term.Sanitize(r.text, term.Inline), textW)
			more := 0
			if len(lines) > 3 {
				more, lines = len(lines)-3, lines[:3]
			}
			for li, l := range lines {
				if focused {
					l = th.Render(theme.Suggestion, l)
				}
				if li == 0 {
					list = append(list, lead+label+l)
				} else {
					list = append(list, "    "+pad+l)
				}
			}
			if more > 0 {
				list = append(list, "    "+pad+th.Render(theme.Subtle, autoMoreLines(g, more)))
			}
		case "environment":
			list = append(list, lead+label+th.Render(theme.Subtle, term.Truncate(d.autoEnvHead(), textW)))
			lines, _ := d.autoEnvLines()
			for i, l := range lines {
				if i == autoEnvShown {
					list = append(list, "    "+pad+th.Render(theme.Subtle, autoMoreLines(g, len(lines)-autoEnvShown)))
					break
				}
				l = term.Sanitize(strings.ReplaceAll(l, "**", ""), term.Inline)
				list = append(list, "    "+pad+th.Render(theme.Subtle, autoCut(l, textW, g.Ellipsis)))
			}
		}
	}
	if len(rows) == 0 {
		list = append(list, "    "+th.Render(theme.Subtle, `No rules match "`+d.search+`"`))
	}
	if am.ClassifyAllShell {
		list = append(list, "", "  "+th.Render(theme.Subtle, "Every shell command that is not read-only is reviewed (classifyAllShell)."))
	}
	return head, list
}

func autoMoreLines(g *term.GlyphSet, n int) string {
	if n == 1 {
		return g.Ellipsis + " +1 line"
	}
	return g.Ellipsis + " +" + strconv.Itoa(n) + " lines"
}

// autoCut cuts s to w cells, the last one the ellipsis.
func autoCut(s string, w int, ellipsis string) string {
	if term.Width(s) <= w {
		return s
	}
	return term.TruncateWith(s, w, ellipsis)
}

// autoHint is the key line of the tab's list.
func (d *Permissions) autoHint() string {
	if d.typing {
		return "↓ to navigate · esc to clear"
	}
	return "↑/↓ to navigate · ←/→ to switch · / to search · enter to select · esc to close"
}

// autoActivate handles Enter on a row of the list.
func (d *Permissions) autoActivate() tea.Cmd {
	rows := d.autoRows()
	if d.cursor < 0 || d.cursor >= len(rows) {
		return nil
	}
	r := rows[d.cursor]
	if r.kind != "builtins" && !d.autoEditable() && r.kind != "entry" {
		d.notice = "Changing auto mode rules needs the approver role (attached as " + nonEmptyStr(d.o.Role, "observer") + ")"
		if d.o.CanEdit {
			d.notice = "Changing auto mode rules needs a newer sxh-daemon"
		}
		return nil
	}
	a := &d.auto
	a.row, a.section, a.note = r, r.section, ""
	switch r.kind {
	case "add":
		a.view = autoKind
		a.sel = NewSelect([]Option{
			{Label: "Soft allow", Value: autoAllow, Detail: "Actions auto mode lets run without blocking"},
			{Label: "Soft deny", Value: autoSoftDeny, Detail: "Actions auto mode blocks, unless a soft allow rule or your explicit direction applies"},
			{Label: "Hard deny", Value: autoHardDeny, Detail: "Actions auto mode always blocks — soft allow rules cannot override"},
			{Label: "Environment", Value: autoEnv, Detail: "Facts about this machine or project auto mode should take into account"},
		})
		a.sel.DetailColumn = true
	case "entry":
		a.view = autoRule
		opts := []Option{{Label: "Edit", Value: "edit"}, {Label: "Delete", Value: "delete"}, {Label: "Cancel", Value: "cancel"}}
		if r.source != "user" || !d.autoEditable() {
			opts = opts[2:]
		}
		a.sel = NewSelect(opts)
		a.sel.HideIndexes = true
	case "builtins":
		d.autoOpenBuiltins()
	case "environment":
		return d.autoEditEnvironment()
	}
	return nil
}

func (d *Permissions) autoOpenBuiltins() {
	a := &d.auto
	a.view = autoBuiltins
	sec := d.autoSection(a.section)
	var opts []Option
	if sec.Control == "user" && d.autoEditable() {
		label := "Disable built-in rules for this section"
		if !sec.BuiltinOn {
			label = "Enable built-in rules for this section"
		}
		opts = append(opts, Option{Label: label, Value: "toggle"})
	}
	view := "View in editor"
	if d.o.Editor != "" {
		view += " (" + d.o.Editor + ")"
	}
	opts = append(opts, Option{Label: view, Value: "view"}, Option{Label: "Cancel", Value: "cancel"})
	a.sel = NewSelect(opts)
	a.sel.HideIndexes = true
}

// autoEditEnvironment opens the environment document: the user's own
// entries, or, the first time, the built-in document after a
// confirmation (the saved text replaces it).
func (d *Permissions) autoEditEnvironment() tea.Cmd {
	sec := d.autoSection(autoEnv)
	var own []string
	for _, e := range sec.User {
		if e != AutoDefaultsToken {
			own = append(own, e)
		}
	}
	a := &d.auto
	if len(own) == 0 && sec.BuiltinOn {
		a.view = autoEnvFirst
		a.sel = NewSelect([]Option{{Label: "Yes, replace", Value: "yes"}, {Label: "No, cancel", Value: "no"}})
		a.sel.HideIndexes = true
		a.sel.Cursor = 1
		return nil
	}
	a.view = autoList
	return intent(AutoEditorIntent{Section: autoEnv, Lines: own})
}

// autoUserList is the user's list of a section with one change applied.
// The first rule of a section keeps the built-in ones ("$defaults"),
// unless another source already sets the list.
func (d *Permissions) autoUserList(section string, change func(own []string) []string) (list []string, unset bool) {
	sec := d.autoSection(section)
	defaults := false
	var own []string
	for _, e := range sec.User {
		if e == AutoDefaultsToken {
			defaults = true
		} else {
			own = append(own, e)
		}
	}
	if !sec.UserSet {
		defaults = sec.Control == "empty"
	}
	own = change(own)
	if len(own) == 0 {
		// The user's last rule: the list goes, and with it the
		// switch on the built-in rules.
		return nil, true
	}
	if defaults {
		return append([]string{AutoDefaultsToken}, own...), false
	}
	return own, false
}

// autoSubmit saves the sentence of the input view.
func (d *Permissions) autoSubmit() tea.Cmd {
	a := &d.auto
	text := strings.TrimRight(a.text, "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if text == AutoDefaultsToken {
		a.note = `"$defaults" stands for the built-in rules and cannot be a rule.`
		return nil
	}
	what := strings.ToLower(autoLabel(a.section))
	in := AutoRuleIntent{Section: a.section, Bold: autoFirstLine(text)}
	if a.editing {
		if text == a.row.text {
			a.view = autoList
			return nil
		}
		idx := a.row.index
		in.List, in.Unset = d.autoUserList(a.section, func(own []string) []string {
			if idx >= 0 && idx < len(own) {
				own[idx] = text
			}
			return own
		})
		in.Done, in.Failed = "Updated auto mode "+what+" rule ", "Could not update "
	} else {
		in.List, in.Unset = d.autoUserList(a.section, func(own []string) []string { return append(own, text) })
		in.Done, in.Failed = "Added auto mode "+what+" rule ", "Could not add "
	}
	a.view, d.sent = autoList, true
	return intent(in)
}

func autoFirstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// autoAction handles an action while a view other than the list shows.
func (d *Permissions) autoAction(a keymap.Action, key string) (bool, tea.Cmd) {
	st := &d.auto
	if st.view == autoInput {
		switch a {
		case keymap.SelectCancel:
			st.note = ""
			if st.editing {
				st.view = autoRule
			} else {
				st.view = autoList
			}
			return true, nil
		case keymap.SelectAccept:
			if key == "enter" {
				return true, d.autoSubmit()
			}
		}
		return false, nil // text
	}
	if st.view == autoEnvNoEdit {
		st.view = autoList
		return true, nil
	}
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' && st.sel.HideIndexes {
		return true, nil
	}
	switch st.sel.Action(a, key) {
	case SelectCancel:
		switch st.view {
		case autoToggle:
			st.view = autoBuiltins
			d.autoOpenBuiltins()
		default:
			st.view = autoList
		}
		return true, nil
	case SelectChosen:
		o, _ := st.sel.Current()
		return true, d.autoChosen(o.Value)
	}
	return true, nil
}

// autoChosen handles the option chosen in a view.
func (d *Permissions) autoChosen(value string) tea.Cmd {
	st := &d.auto
	what := strings.ToLower(autoLabel(st.section))
	switch st.view {
	case autoKind:
		st.section, st.view, st.editing, st.text, st.note = value, autoInput, false, "", ""
	case autoRule:
		switch value {
		case "edit":
			st.view, st.editing, st.text, st.note = autoInput, true, st.row.text, ""
		case "delete":
			st.view = autoDelete
			st.sel = NewSelect([]Option{{Label: "Yes, delete", Value: "yes"}, {Label: "No, cancel", Value: "no"}})
			st.sel.HideIndexes = true
			st.sel.Cursor = 1
		default:
			st.view = autoList
		}
	case autoDelete:
		st.view = autoList
		if value != "yes" {
			return nil
		}
		idx := st.row.index
		in := AutoRuleIntent{Section: st.section, Bold: autoFirstLine(st.row.text),
			Done: "Deleted auto mode " + what + " rule ", Failed: "Could not delete "}
		in.List, in.Unset = d.autoUserList(st.section, func(own []string) []string {
			if idx >= 0 && idx < len(own) {
				own = append(own[:idx:idx], own[idx+1:]...)
			}
			return own
		})
		d.sent = true
		return intent(in)
	case autoBuiltins:
		switch value {
		case "toggle":
			sec := d.autoSection(st.section)
			yes := "Yes, disable"
			if !sec.BuiltinOn {
				yes = "Yes, enable"
			}
			st.view = autoToggle
			st.sel = NewSelect([]Option{{Label: yes, Value: "yes"}, {Label: "No, cancel", Value: "no"}})
			st.sel.HideIndexes = true
			st.sel.Cursor = 1
		case "view":
			return intent(AutoEditorIntent{Section: st.section, View: true, Lines: d.autoSection(st.section).Defaults})
		default:
			st.view = autoList
		}
	case autoToggle:
		st.view = autoList
		if value != "yes" {
			return nil
		}
		sec := d.autoSection(st.section)
		on := !sec.BuiltinOn
		var list []string
		if on {
			list = append(list, AutoDefaultsToken)
		}
		for _, e := range sec.User {
			if e != AutoDefaultsToken {
				list = append(list, e)
			}
		}
		if list == nil {
			list = []string{}
		}
		in := AutoRuleIntent{Section: st.section, List: list,
			Done: "Disabled the built-in auto mode " + what + " rules", Failed: "Could not disable the built-in " + what + " rules"}
		if on {
			in.Done, in.Failed = "Enabled the built-in auto mode "+what+" rules", "Could not enable the built-in "+what+" rules"
		}
		d.sent = true
		return intent(in)
	case autoEnvFirst:
		st.view = autoList
		if value != "yes" {
			return nil
		}
		return intent(AutoEditorIntent{Section: autoEnv, Lines: d.autoSection(autoEnv).Defaults, Replacing: true})
	}
	return nil
}

// AutoNote shows a note in the open auto mode view (the editor's
// outcome).
func (d *Permissions) AutoNote(note string) {
	if d.auto.view == autoList {
		d.auto.view, d.auto.sel = autoEnvNoEdit, nil
	}
	d.auto.note = note
}

// AutoDone records the outcome of a change; the lines are reported when
// the dialog closes, as Claude Code does.
func (d *Permissions) AutoDone(o AutoOutcome) {
	d.sent = false
	d.auto.out = append(d.auto.out, o)
}

// AutoOutcomes returns the lines of the changes made on the tab.
func (d *Permissions) AutoOutcomes() []AutoOutcome { return d.auto.out }

// autoKey handles text for the input view.
func (d *Permissions) autoKey(msg tea.KeyPressMsg) bool {
	st := &d.auto
	if st.view != autoInput {
		return st.view != autoList
	}
	switch msg.String() {
	case "backspace":
		if r := []rune(st.text); len(r) > 0 {
			st.text = string(r[:len(r)-1])
		}
	case "ctrl+j", "shift+enter":
		st.text += "\n"
	case "space":
		st.text += " "
	default:
		if msg.Text == "" {
			return true
		}
		st.text += term.Sanitize(msg.Text, term.Inline)
	}
	st.note = ""
	return true
}

// autoView draws the view that replaces the tabs (ok is false for the
// list).
func (d *Permissions) autoViewRows(env Env, w, h int) ([]string, bool) {
	st := &d.auto
	if st.view == autoList || d.tab() != tabAuto {
		return nil, false
	}
	th, g := env.Theme, env.Glyphs
	title := func(s string) string { return "  " + theme.Spec{Bold: true}.Render(s) }
	options := func() []string {
		var out []string
		for _, l := range st.sel.View(th, g, max1(w-1)) {
			out = append(out, " "+l)
		}
		return out
	}
	what := strings.ToLower(autoLabel(st.section))
	entry := func() []string {
		out := term.WrapIndent(theme.Spec{Bold: true}.Render(term.Sanitize(st.row.text, term.Prose)), w, "    ", "    ")
		kind := " rule for auto mode " + g.Sep + " From " + autoSource(st.row.source)
		return append(out, "    "+th.Render(autoToken(st.section), autoLabel(st.section))+th.Render(theme.Subtle, kind))
	}
	var body []string
	hint := "↑/↓ to navigate · enter to select · esc to go back"
	switch st.view {
	case autoKind:
		body = []string{title("Add auto mode rule"), "", "  What kind of rule is this?"}
		for _, l := range st.sel.View(th, g, max1(w-1)) {
			body = append(body, " "+l)
		}
		hint = "↑/↓ to navigate · enter to select · esc to cancel"
	case autoInput:
		verb := "Add"
		if st.editing {
			verb = "Edit"
		}
		example := "Database Writes: UPDATE statements against the local dev database."
		if st.section == autoEnv {
			example = "Deploys from this computer only reach the staging cluster."
		}
		body = []string{title(verb + " " + what + " rule"), "",
			"  Write the rule as a plain sentence. A short label up front helps, e.g.,",
			"  " + theme.Spec{Bold: true}.Render(example), "", "  Rule"}
		lines := strings.Split(st.text+"▏", "\n")
		for i, l := range lines {
			lead := "    "
			if i == 0 {
				lead = "  > "
			}
			body = append(body, term.WrapIndent(l, w, lead, "    ")...)
		}
		body = append(body, "  "+th.Render(theme.Subtle, "Saved to your user settings file"))
		if st.note != "" {
			body = append(body, "  "+th.Render(theme.Warning, term.Truncate(st.note, max1(w-2))))
		}
		hint = "enter to save · ctrl+j to add a line · esc to cancel"
	case autoRule:
		body = append([]string{title("Auto mode rule"), ""}, entry()...)
		switch {
		case st.row.source != "user":
			body = append(body, "")
			body = append(body, Indent("It is delivered by "+autoSource(st.row.source)+" and cannot be modified here.", w, 2)...)
		case st.section == autoEnv:
			body = append(body, "")
			body = append(body, Indent("Environment entries describe this machine and project for auto mode.", w, 2)...)
		}
		body = append(body, "")
		body = append(body, options()...)
	case autoDelete:
		body = append([]string{title("Delete auto mode rule?"), ""}, entry()...)
		text := "Auto mode stops applying this rule on your next request."
		if n := d.autoOwnCount(st.section); n == 1 {
			text += " This is your last " + what + " rule — without it, only the built-in rules apply for this section."
		}
		body = append(body, "")
		body = append(body, Indent(text, w, 2)...)
		body = append(body, "")
		body = append(body, options()...)
		hint = "enter to confirm · esc to cancel"
	case autoToggle:
		sec := d.autoSection(st.section)
		head, verb := "Disable built-in rules?", "stops"
		if !sec.BuiltinOn {
			head, verb = "Enable built-in rules?", "starts"
		}
		body = []string{title(head), ""}
		body = append(body, Indent("Auto mode "+verb+" applying its built-in "+what+" rules on your next request. Your own rules still apply.", w, 2)...)
		body = append(body, "")
		body = append(body, options()...)
		hint = "enter to confirm · esc to cancel"
	case autoEnvFirst:
		body = []string{title("Replace the built-in environment?"), ""}
		body = append(body, Indent("Writing your own environment replaces the built-in default document — the auto mode context that defines trusted hosts, sensitive targets, and repository scope. The editor starts from the full default text so you can edit rather than rewrite; deleting all your environment entries later restores the default.", w, 2)...)
		body = append(body, "")
		body = append(body, options()...)
		hint = "enter to confirm · esc to cancel"
	case autoEnvNoEdit:
		body = []string{title("Edit environment"), ""}
		body = append(body, Indent(st.note, w, 2)...)
		hint = "esc to go back"
	case autoBuiltins:
		sec := d.autoSection(st.section)
		state := "in effect"
		if !sec.BuiltinOn {
			state = "switched off"
		}
		noun := "rules"
		if len(sec.Defaults) == 1 {
			noun = "rule"
		}
		body = []string{title("Built-in rules"), "",
			"  " + th.Render(autoToken(st.section), autoLabel(st.section)) +
				th.Render(theme.Subtle, " "+g.Sep+" "+strconv.Itoa(len(sec.Defaults))+" built-in "+noun+" "+g.Sep+" "+state), ""}
		var tail []string
		switch sec.Control {
		case "empty":
			tail = append(tail, Indent("This section has no configured rules, so the built-ins apply. Add a rule to customize it.", w, 2)...)
		case "other":
			note := "Replaced by rules from " + autoSource(sec.Source) + ". This control follows that configuration; add your own rules to customize the section."
			if sec.BuiltinOn {
				note = "Kept on by " + autoSource(sec.Source) + " — it cannot be switched off here."
			}
			tail = append(tail, Indent(note, w, 2)...)
		}
		if len(tail) > 0 {
			tail = append(tail, "")
		}
		tail = append(tail, options()...)
		if st.note != "" {
			tail = append(tail, "", "  "+th.Render(theme.Subtle, term.Truncate(st.note, max1(w-2))))
		}
		// The rules, as many as fit: Claude Code shows about 3200
		// characters of them, then how many are left.
		room := 1 << 20
		f := Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}
		if h > 0 {
			room = h - f.Height(len(body)+len(tail)) - 2
		}
		budget, shown := autoBuiltinChars, 0
		var rules []string
		for i, r := range sec.Defaults {
			if i > 0 && (budget < len(r) || len(rules) >= room) {
				break
			}
			budget -= len(r)
			tok := theme.Subtle
			lines := term.WrapIndent("- "+term.Sanitize(r, term.Inline), w, "    ", "    ")
			for _, l := range lines {
				sp := th.Spec(tok)
				sp.Strikeout = !sec.BuiltinOn
				l = sp.Render(l)
				rules = append(rules, l)
			}
			rules = append(rules, "")
			shown++
		}
		if room > 0 && len(rules) > room {
			rules = append(rules[:max(room-1, 0):max(room-1, 0)], "")
		}
		if left := len(sec.Defaults) - shown; left > 0 {
			n := "rules"
			if left == 1 {
				n = "rule"
			}
			rules = append(rules, term.WrapIndent(th.Render(theme.Subtle, g.Ellipsis+" +"+strconv.Itoa(left)+" more "+n+" — run `sxh auto-mode defaults` to print the full set."), w, "    ", "    ")...)
			rules = append(rules, "")
		}
		body = append(append(body, rules...), tail...)
	}
	f := Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}
	return f.Render(env, body, w, h), true
}

// autoBuiltinChars is how much of a section's built-in rules its view
// shows (Claude Code 2.1.337: 3200 characters).
const autoBuiltinChars = 3200

// autoOwnCount is the number of the user's own rules of a section.
func (d *Permissions) autoOwnCount(section string) int {
	n := 0
	for _, e := range d.autoSection(section).User {
		if e != AutoDefaultsToken {
			n++
		}
	}
	return n
}
