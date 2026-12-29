// Package config is the /config (alias /settings) dialog as Claude Code
// 2.1.337 draws it (docs/cc-parity/source-notes/configuration-2.1.337.md
// §9, requirements CMD-30, CFG-01, CFG-02, CONF-125..129): a tabbed pane
// whose Config tab is a searchable list of settings. A row is a toggle
// (Space), a value cycled in place (←/→, "‹ value ›"), or a submenu
// (Enter, "value ›") that takes the whole pane.
//
// The dialog is a frame around TabViews. The app builds the tabs; other
// features add theirs (Status, Usage …) with the app's RegisterConfigTab.
// Like every dialog it does no I/O: changing a setting returns a Changed
// intent (or Open, for rows another dialog edits), and the app applies
// it, saves it where Claude Code keeps it and hands the new rows back
// with Settings.SetRows.
package config

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "config"

// Keymap context and actions of the dialog. Letters and digits are not
// bound, so they type into the search box.
const (
	Context    keymap.Context = keymap.Settings  // Claude Code's Settings context ("config" is accepted too)
	ActToggle  keymap.Action  = "config:toggle"  // space
	ActNextTab keymap.Action  = "config:nextTab" // tab
	ActPrevTab keymap.Action  = "config:prevTab" // shift+tab
	ActSearch  keymap.Action  = "config:search"  // / in the list
)

func init() {
	keymap.RegisterContext(Context, keymap.Global)
	for _, b := range []struct {
		keys string
		a    keymap.Action
		desc string
	}{
		{"up", keymap.SelectPrev, ""}, {"ctrl+p", keymap.SelectPrev, ""},
		{"down", keymap.SelectNext, ""}, {"ctrl+n", keymap.SelectNext, ""},
		{"enter", keymap.SelectAccept, ""}, {"esc", keymap.SelectCancel, ""},
		{"/", ActSearch, "Search the settings"},
		{"left", keymap.TabsPrev, ""}, {"right", keymap.TabsNext, ""},
		{"space", ActToggle, "Change the highlighted setting"},
		{"tab", ActNextTab, "Next settings tab"},
		{"shift+tab", ActPrevTab, "Previous settings tab"},
	} {
		if b.desc != "" {
			keymap.RegisterAction(keymap.ActionInfo{Name: b.a, Description: b.desc})
		}
		keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: b.keys, Action: b.a})
	}
}

// TabView is the content of one tab.
type TabView interface {
	// HandleAction gets every action first. Returning false leaves it to
	// the dialog: ←/→ and Tab switch tabs, Esc closes.
	HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd)
	// HandleKey gets keys no action matched (typed text).
	HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd)
	// Lines renders at most h rows of at most w cells.
	Lines(env dialogs.Env, w, h int) []string
	// Height is the natural number of rows at width w.
	Height(env dialogs.Env, w int) int
	// Hint is the key hint; multi says other tabs exist. narrow asks for
	// the short form.
	Hint(multi, narrow bool) string
}

// Tab is a named TabView; tabs are shown in Order, then by name.
type Tab struct {
	Name  string
	Order int
	View  TabView
}

// Dialog is the tabbed settings pane.
type Dialog struct {
	tabs []Tab
	hdr  dialogs.Tabs
	// Notice is a suggestion-coloured line shown above the tabs (Claude
	// Code's "/vim moved → Editor mode in /config").
	Notice string
}

// Activator is a tab that loads its data when it is shown (Stats).
type Activator interface{ Activate() tea.Cmd }

// Activate is the open tab's Activate (nil when it has none).
func (d *Dialog) Activate() tea.Cmd {
	if a, ok := d.view().(Activator); ok {
		return a.Activate()
	}
	return nil
}

// New builds the dialog over tabs and opens the tab named open (the
// first tab when there is none).
func New(tabs []Tab, open string) *Dialog {
	tabs = append([]Tab(nil), tabs...)
	sort.SliceStable(tabs, func(i, j int) bool {
		if tabs[i].Order != tabs[j].Order {
			return tabs[i].Order < tabs[j].Order
		}
		return tabs[i].Name < tabs[j].Name
	})
	d := &Dialog{tabs: tabs, hdr: dialogs.Tabs{Title: "Settings"}}
	for i, t := range tabs {
		d.hdr.Labels = append(d.hdr.Labels, t.Name)
		if strings.EqualFold(t.Name, open) {
			d.hdr.Index = i
		}
	}
	return d
}

// Tab returns the view of the tab called name (nil when absent).
func (d *Dialog) Tab(name string) TabView {
	for _, t := range d.tabs {
		if strings.EqualFold(t.Name, name) {
			return t.View
		}
	}
	return nil
}

// Current names the open tab.
func (d *Dialog) Current() string {
	if len(d.tabs) == 0 {
		return ""
	}
	return d.tabs[d.hdr.Index].Name
}

func (d *Dialog) view() TabView {
	if len(d.tabs) == 0 {
		return nil
	}
	return d.tabs[d.hdr.Index].View
}

func (d *Dialog) ID() string { return ID }

// AgainWord: with the focus in the search field ("esc to go back") or
// text in it ("esc to clear"), Claude Code 2.1.358 reads "ctrl+c again
// to close" and the second press closes Settings (live).
func (d *Dialog) AgainWord() (string, bool) {
	if v, ok := d.view().(*Settings); ok && v.sub == nil && v.focus == inSearch {
		return "close", true
	}
	return "", false
}

func (d *Dialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Dialog) Modal() bool                  { return true }
func (d *Dialog) Contexts() []keymap.Context   { return []keymap.Context{Context} }

func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if v := d.view(); v != nil {
		if ok, cmd := v.HandleAction(env, a, key); ok {
			return true, cmd
		}
	}
	switch a {
	case keymap.TabsPrev, ActPrevTab:
		d.hdr.Action(keymap.TabsPrev)
		return true, d.Activate()
	case keymap.TabsNext, ActNextTab:
		d.hdr.Action(keymap.TabsNext)
		return true, d.Activate()
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "")
	default:
		// A key bound elsewhere (such as ?) is still text for the tab.
		return false, nil
	}
}

func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if v := d.view(); v != nil {
		if ok, cmd := v.HandleKey(env, msg); ok {
			return true, cmd
		}
	}
	return true, nil
}

// Paste forwards pasted text to a tab that takes it.
func (d *Dialog) Paste(text string) bool {
	if p, ok := d.view().(interface{ Paste(string) bool }); ok {
		return p.Paste(text)
	}
	return false
}

func (d *Dialog) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (d *Dialog) hint(w int) string {
	multi, narrow := len(d.tabs) > 1, w < 60
	if v := d.view(); v != nil {
		return v.Hint(multi, narrow)
	}
	return "esc to close"
}

func (d *Dialog) Height(env dialogs.Env, w int) int {
	if d.full() {
		return dialogs.Frame{Hint: d.hint(w)}.Height(d.view().Height(env, w))
	}
	n := 2
	if d.Notice != "" {
		n++
	}
	if v := d.view(); v != nil {
		n += v.Height(env, w)
	}
	return dialogs.Frame{Hint: d.hint(w)}.Height(n)
}

// KeepRows is the conversation rows the Settings dialog leaves above it
// at any height: Claude Code 2.1.346 (live, captures
// cc-2.1.346/settings-height) starts it on screen row 3 and lets it
// reach the last row, so the Config list shows rows-10 settings (14 at
// 24 rows, 30 at 40, 4 at 14); a shorter tab keeps its natural height.
// (Its classic renderer's max(15, min(⌊rows×0.8⌋, 30)) does not apply:
// sxh always draws on the alternate screen, Claude Code's fullscreen.)
func (d *Dialog) KeepRows() int { return 2 }

// fullPane is a tab that shows a submenu in place of the whole pane.
type fullPane interface{ FullPane() bool }

func (d *Dialog) full() bool {
	f, ok := d.view().(fullPane)
	return ok && f.FullPane()
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: d.hint(w)}
	if d.full() {
		return f.Render(env, d.view().Lines(env, w, max(h-f.Height(0), 0)), w, h)
	}
	// Claude Code 2.1.341 draws the selected tab bold reverse while the
	// tab's content (the search line or the list) has the focus.
	d.hdr.Blurred = false
	if cf, ok := d.view().(contentFocus); ok {
		d.hdr.Blurred = cf.ContentFocused()
	}
	body := []string{d.hdr.View(env.Theme, w)}
	room := h - f.Height(1)
	if d.Notice != "" {
		body = append([]string{"  " + env.Theme.Render(theme.Suggestion, kit.Clean(d.Notice))}, body...)
		room--
	}
	if v := d.view(); v != nil {
		// The blank row under the tab header goes first when rows are
		// short.
		if room-1 >= v.Height(env, w) || room > 8 {
			body = append(body, "")
			room--
		}
		body = append(body, v.Lines(env, w, max(room, 0))...)
	}
	return f.Render(env, body, w, h)
}

// Kind is the type of a setting row.
type Kind uint8

const (
	// Bool is on or off; Space toggles it.
	Bool Kind = iota
	// Enum cycles through Options in place with ←/→ (and Space).
	Enum
	// Menu opens a submenu of Options with Enter ("value ›").
	Menu
	// Text opens a one-line input with Enter (Language).
	Text
	// Open asks the app to open another dialog with Enter (Theme,
	// Model): the row sends Opened.
	Open
)

// Option is one value of an Enum or Menu row.
type Option struct {
	Value string
	Label string
	// Desc is shown beside the label in a submenu (Output style).
	Desc string
}

// Setting is one row of the Config tab.
type Setting struct {
	// Key identifies the row in Changed and Opened (the settings key it
	// writes, such as "autoCompactEnabled").
	Key   string
	Label string
	Kind  Kind
	// Value is the current value: On or Off for Bool, an Option value
	// for Enum and Menu, the text for Text.
	Value   string
	Options []Option
	// Display is the text shown for the value when set ("medium
	// (default)" while the key is unset); else the label of the
	// current option, or the value.
	Display string
	// Title and Desc head a submenu (Title defaults to Label).
	Title, Desc string
	// Placeholder and Footnote are a Text row's input hint and the line
	// under it.
	Placeholder, Footnote string
	// Locked says why the row cannot be changed here ("" = it can).
	Locked string
	// Note is a dim line under the row that says why its value is fixed
	// (Claude Code 2.1.341: "Thinking can't be turned off for Opus 5.5"
	// under Thinking mode, whose value is then dim); the row cannot be
	// changed and the note cannot be selected.
	Note string
	// Group gathers rows under one list row, as Claude Code's
	// "Messaging  2 settings ›": with two or more rows in a group the
	// list shows the group row, which opens them (a search shows them
	// in place).
	Group string
	// SearchText is more text a search matches (Claude Code's
	// searchText: "autocompact context size" for Auto-compact window).
	SearchText string
	// Consent marks a row a search never moves up for its label
	// (Claude Code's consentGated rows and plugin options stay in list
	// order after the rows whose label starts with the query).
	Consent bool
	// Confirm draws a Menu row's submenu as Claude Code's confirmation
	// dialog (Switch to stable channel): Desc paragraphs (split at
	// blank lines) in the text colour, numbered options without a
	// check mark, "enter to confirm · esc to cancel".
	Confirm bool
}

// On and Off are the values of a Bool setting.
const (
	On  = "on"
	Off = "off"
)

// OnOff converts a boolean to On/Off.
func OnOff(b bool) string {
	if b {
		return On
	}
	return Off
}

// Shown is the value as the row shows it.
func (r Setting) Shown() string {
	if r.Display != "" {
		return r.Display
	}
	for _, o := range r.Options {
		if o.Value == r.Value {
			return o.Label
		}
	}
	return r.Value
}

// Changed asks the app to set a setting. The app applies it, saves it and
// calls Settings.SetRows with the outcome.
type Changed struct {
	Key   string
	Value string
}

// Opened asks the app to open the dialog of an Open row.
type Opened struct{ Key string }

// focus is the part of the Config tab that has the keyboard.
type focus uint8

const (
	inSearch focus = iota
	inList
	inTabs
)

// contentFocus is a tab whose content can hold the focus instead of the
// tab header.
type contentFocus interface{ ContentFocused() bool }

// ContentFocused reports the search line or the list holding the focus.
func (s *Settings) ContentFocused() bool { return s.focus != inTabs }

// Settings is the Config tab: a search line over the settings list. It
// opens with the search line focused, as Claude Code's.
type Settings struct {
	search kit.SearchBox
	rows   []Setting
	focus  focus
	cur    int // index into filtered()
	offset int
	// sub is the open submenu (nil: the list).
	sub *submenu
	// OnChange, when set, applies a changed value synchronously (see
	// change); the app sets it.
	OnChange func(Changed) tea.Cmd
	// group is the open group ("" = the whole list).
	group string
	// groupCur is the list position the group row had.
	groupCur int
	// only is the key of the single row shown while the search field is
	// empty (Only).
	only string
}

// Only shows the row called key alone, under the empty search field,
// which has the focus: how Claude Code 2.1.358 opens Settings from the
// /notifications panel ("s": the Local notifications row; live,
// captures/cc-2.1.358/flags/notifications.txt). A query searches every
// row again.
func (s *Settings) Only(key string) {
	s.only, s.focus, s.cur, s.offset = key, inSearch, 0, 0
}

// groupPrefix marks the Key of a group row.
const groupPrefix = "group:"

// GroupLabel is a group's title (its list row and heading).
func GroupLabel(g string) string {
	if g == "" {
		return ""
	}
	return strings.ToUpper(g[:1]) + g[1:]
}

// collapse replaces the rows of each group of two or more by one group
// row, at the place of the first.
func collapse(rows []Setting) []Setting {
	count := map[string]int{}
	for _, r := range rows {
		if r.Group != "" {
			count[r.Group]++
		}
	}
	var out []Setting
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Group == "" || count[r.Group] < 2 {
			out = append(out, r)
			continue
		}
		if seen[r.Group] {
			continue
		}
		seen[r.Group] = true
		out = append(out, Setting{Key: groupPrefix + r.Group, Label: GroupLabel(r.Group), Kind: Open,
			Display: fmt.Sprintf("%d settings", count[r.Group])})
	}
	return out
}

// Group names the open group ("" = none).
func (s *Settings) Group() string { return s.group }

// submenu is a Menu or Text row opened over the whole pane.
type submenu struct {
	row  Setting
	cur  int
	text []rune // Text rows
}

// NewSettings builds the tab.
func NewSettings(rows []Setting) *Settings {
	return &Settings{rows: rows, search: kit.SearchBox{Placeholder: "Search settings…"}}
}

// SetRows replaces the rows (after a change), keeping the highlight on
// the same key.
func (s *Settings) SetRows(rows []Setting) {
	key := ""
	if fl := s.filtered(); s.cur < len(fl) {
		key = fl[s.cur].Key
	}
	s.rows = rows
	fl := s.filtered()
	s.cur = min(s.cur, max(len(fl)-1, 0))
	for i, r := range fl {
		if r.Key == key {
			s.cur = i
		}
	}
	if len(fl) == 0 && s.focus == inList {
		s.focus = inSearch
	}
}

// Rows returns the current rows.
func (s *Settings) Rows() []Setting { return s.rows }

// Query is the search text.
func (s *Settings) Query() string { return s.search.Query }

// InList reports whether the list (not the search line) has focus.
func (s *Settings) InList() bool { return s.focus == inList }

// FullPane reports whether a submenu takes the pane.
func (s *Settings) FullPane() bool { return s.sub != nil }

// Submenu names the open submenu's row ("" = none).
func (s *Settings) Submenu() string {
	if s.sub == nil {
		return ""
	}
	return s.sub.row.Key
}

// filtered is the rows whose label matches the query.
func (s *Settings) filtered() []Setting {
	if s.group != "" {
		var out []Setting
		for _, r := range s.rows {
			if r.Group == s.group {
				out = append(out, r)
			}
		}
		return out
	}
	if s.search.Query == "" {
		if s.only != "" {
			for _, r := range s.rows {
				if r.Key == s.only {
					return []Setting{r}
				}
			}
		}
		return collapse(s.rows)
	}
	return Search(s.rows, s.search.Query)
}

// Search is Claude Code 2.1.346's settings search: a row matches when
// the query, lower-cased, is in its id, its label, its search text or
// one of its option values, or starts its group's name; the rows whose
// label starts with the query come first (Consent rows excepted), each
// part in list order (live: "auto" lists Auto-compact, Auto-compact
// window, Auto-scroll, Auto-update channel, Auto-connect to IDE, then
// Continue automatically …, Time format, Default permission mode …).
func Search(rows []Setting, query string) []Setting {
	q := strings.ToLower(query)
	var first, rest []Setting
	for _, r := range rows {
		if !matches(r, q) {
			continue
		}
		if !r.Consent && strings.HasPrefix(strings.ToLower(r.Label), q) {
			first = append(first, r)
		} else {
			rest = append(rest, r)
		}
	}
	return append(first, rest...)
}

func matches(r Setting, q string) bool {
	if strings.Contains(strings.ToLower(r.Key), q) || (r.Group != "" && strings.HasPrefix(r.Group, q)) {
		return true
	}
	if strings.Contains(strings.ToLower(r.Label), q) || (r.SearchText != "" && strings.Contains(strings.ToLower(r.SearchText), q)) {
		return true
	}
	if r.Kind == Enum || r.Kind == Menu {
		for _, o := range r.Options {
			if strings.Contains(strings.ToLower(o.Value), q) {
				return true
			}
		}
	}
	return false
}

func (s *Settings) focused() (Setting, bool) {
	fl := s.filtered()
	if s.focus != inList || s.cur < 0 || s.cur >= len(fl) {
		return Setting{}, false
	}
	return fl[s.cur], true
}

func change(key, value string) tea.Cmd {
	c := Changed{Key: key, Value: value}
	return func() tea.Msg { return c }
}

// change applies a value through OnChange when the app set it: at once,
// inside the key's update, so a key typed right after (Esc closing the
// panel) cannot overtake the change. Without OnChange the change is a
// Changed message.
func (s *Settings) change(key, value string) tea.Cmd {
	if s.OnChange != nil {
		return s.OnChange(Changed{Key: key, Value: value})
	}
	return change(key, value)
}

// fixed reports a row that cannot be changed here.
func (r Setting) fixed() bool { return r.Locked != "" || r.Note != "" }

// step moves an Enum or Bool row to its next (dir > 0) or previous value.
func (s *Settings) step(r Setting, dir int) tea.Cmd {
	if r.fixed() {
		return nil
	}
	switch r.Kind {
	case Bool:
		return s.change(r.Key, OnOff(r.Value != On))
	case Enum:
		if len(r.Options) == 0 {
			return nil
		}
		i := -1
		for j, o := range r.Options {
			if o.Value == r.Value {
				i = j
			}
		}
		if i < 0 && dir < 0 {
			i = 0
		}
		next := r.Options[((i+dir)%len(r.Options)+len(r.Options))%len(r.Options)]
		return s.change(r.Key, next.Value)
	}
	return nil
}

// open starts the submenu of r (Enter).
func (s *Settings) open(r Setting) tea.Cmd {
	if r.fixed() {
		return nil
	}
	switch r.Kind {
	case Menu:
		s.sub = &submenu{row: r}
		for i, o := range r.Options {
			if o.Value == r.Value {
				s.sub.cur = i
			}
		}
	case Text:
		s.sub = &submenu{row: r, text: []rune(r.Value)}
	case Open:
		if g, ok := strings.CutPrefix(r.Key, groupPrefix); ok {
			s.group, s.groupCur, s.cur, s.offset = g, s.cur, 0, 0
			return nil
		}
		k := r.Key
		return func() tea.Msg { return Opened{Key: k} }
	default:
		return s.step(r, 1)
	}
	return nil
}

func (s *Settings) subAction(a keymap.Action) (bool, tea.Cmd) {
	sub := s.sub
	n := len(sub.row.Options)
	switch a {
	case keymap.SelectPrev:
		if sub.row.Kind == Menu && n > 0 {
			sub.cur = (sub.cur - 1 + n) % n
		}
	case keymap.SelectNext:
		if sub.row.Kind == Menu && n > 0 {
			sub.cur = (sub.cur + 1) % n
		}
	case keymap.SelectAccept:
		s.sub = nil
		if sub.row.Kind == Text {
			return true, s.change(sub.row.Key, strings.TrimSpace(string(sub.text)))
		}
		// The value picked is set even when it is the current one: Claude
		// Code 2.1.346 (live) records "Set Time format to 24-hour" then.
		if sub.cur < n {
			return true, s.change(sub.row.Key, sub.row.Options[sub.cur].Value)
		}
	case keymap.SelectCancel, keymap.AppEscape:
		s.sub = nil
	case ActSearch:
		if sub.row.Kind == Text {
			sub.text = append(sub.text, '/')
		}
	}
	return true, nil
}

func (s *Settings) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if s.sub != nil {
		return s.subAction(a)
	}
	n := len(s.filtered())
	switch s.focus {
	case inTabs:
		switch a {
		case keymap.SelectNext:
			s.focus = inSearch
			return true, nil
		case keymap.SelectPrev:
			return true, nil
		}
		// ←/→ switch tabs, Esc closes: the dialog's.
		return false, nil
	case inSearch:
		switch a {
		case keymap.SelectNext, keymap.SelectAccept:
			if n > 0 {
				s.focus, s.cur = inList, 0
			}
			return true, nil
		case keymap.SelectPrev:
			s.focus = inTabs
			return true, nil
		case ActToggle:
			s.type_(" ")
			return true, nil
		case ActSearch:
			s.type_("/")
			return true, nil
		case keymap.SelectCancel:
			if s.search.Query != "" {
				s.search.Query = ""
				s.cur, s.offset = 0, 0
				return true, nil
			}
			// Claude Code 2.1.346 (live): Esc on the empty search line
			// goes back to the list ("esc to go back"); Esc there closes.
			if n > 0 {
				s.focus, s.cur = inList, min(s.cur, n-1)
				return true, nil
			}
			return false, nil
		case keymap.TabsPrev, keymap.TabsNext, ActNextTab, ActPrevTab:
			// Tab switches tabs only from the tab row (live).
			return true, nil
		}
		return false, nil
	}
	r, _ := s.focused()
	switch a {
	case keymap.SelectNext:
		// The list wraps from the last row to the first.
		if n > 0 {
			s.cur = (s.cur + 1) % n
		}
	case keymap.SelectPrev:
		if s.cur == 0 {
			s.focus = inSearch
		} else {
			s.cur--
		}
	case ActToggle:
		if r.Kind == Bool || r.Kind == Enum {
			return true, s.step(r, 1)
		}
	case keymap.SelectAccept:
		return true, s.open(r)
	case keymap.TabsPrev, keymap.TabsNext:
		if r.Kind == Enum {
			if a == keymap.TabsPrev {
				return true, s.step(r, -1)
			}
			return true, s.step(r, 1)
		}
	case ActSearch:
		s.focus = inSearch
	case ActNextTab, ActPrevTab:
		// Tab does nothing in the list (Claude Code 2.1.346, live).
	case keymap.SelectCancel:
		if s.group != "" {
			// Esc goes back from a group to the list.
			s.group, s.cur, s.offset = "", s.groupCur, 0
			return true, nil
		}
		return false, nil
	default:
		return false, nil
	}
	return true, nil
}

// type_ edits the query and returns focus to the search line.
func (s *Settings) type_(text string) {
	s.search.Type(text)
	s.focus, s.cur, s.offset = inSearch, 0, 0
}

func (s *Settings) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if s.sub != nil {
		if s.sub.row.Kind == Text {
			switch {
			case msg.Code == tea.KeyBackspace:
				if n := len(s.sub.text); n > 0 {
					s.sub.text = s.sub.text[:n-1]
				}
			case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
				s.sub.text = append(s.sub.text, []rune(term.Sanitize(msg.Text, term.Inline))...)
			}
		}
		return true, nil
	}
	if s.focus == inTabs {
		return true, nil
	}
	if s.search.HandleKey(msg) {
		s.focus, s.cur, s.offset = inSearch, 0, 0
	}
	return true, nil
}

// Paste types pasted text into the search line (or a Text submenu).
func (s *Settings) Paste(text string) bool {
	text = strings.ReplaceAll(text, "\n", " ")
	if s.sub != nil {
		if s.sub.row.Kind == Text {
			s.sub.text = append(s.sub.text, []rune(term.Sanitize(text, term.Inline))...)
		}
		return true
	}
	s.type_(text)
	return true
}

// Hint is Claude Code's key hint for the focused part and row kind.
func (s *Settings) Hint(multi, narrow bool) string {
	if s.sub != nil {
		if s.sub.row.Kind == Text {
			return "enter to save · esc to go back"
		}
		if s.sub.row.Confirm {
			return "enter to confirm · esc to cancel"
		}
		return "↑/↓ to navigate · enter to select · esc to go back"
	}
	switch s.focus {
	case inTabs:
		if multi {
			return "↓ to navigate · ←/→ to switch · esc to close"
		}
		return "↓ to navigate · esc to close"
	case inSearch:
		esc := "esc to go back"
		if s.search.Query != "" {
			esc = "esc to clear"
		}
		if multi {
			return "↓ to navigate · ↑ to switch tabs · " + esc
		}
		return "↓ to navigate · " + esc
	}
	nav := "↑/↓ to navigate"
	if len(s.filtered()) == 1 {
		nav = "↑ to navigate"
	}
	r, _ := s.focused()
	esc := "esc to close"
	if s.group != "" {
		esc = "esc to go back"
	}
	switch {
	case r.fixed():
		return nav + " · / to search · " + esc
	case r.Kind == Bool:
		return nav + " · space to toggle · / to search · " + esc
	case r.Kind == Enum:
		return nav + " · ←/→ to adjust · / to search · " + esc
	}
	return nav + " · / to search · enter to open · " + esc
}

func (s *Settings) Height(env dialogs.Env, w int) int {
	if s.sub != nil {
		return len(s.subLines(env, w))
	}
	h := 2
	if s.group != "" {
		h++ // the group's heading
	}
	fl := s.filtered()
	if len(fl) == 0 {
		return h + 1
	}
	nw := fieldW(fl, w)
	for i, r := range fl {
		h += len(s.rowLines(env, r, i == s.cur, s.focus == inList, w, nw))
	}
	if s.focusNote() != "" {
		h += 2
	}
	return h
}

// searchLine is "⌕ Search settings…" with the cursor while focused.
func (s *Settings) searchLine(env dialogs.Env, w int) string {
	th, g := env.Theme, env.Glyphs
	focused := s.focus == inSearch
	ph := s.search.Placeholder
	var text string
	switch {
	case !focused && s.search.Query == "":
		text = th.Render(theme.Subtle, g.Search+" "+ph)
	case !focused:
		text = th.Render(theme.Subtle, g.Search+" ") + kit.Clean(s.search.Query)
	case s.search.Query == "":
		first, rest := string([]rune(ph)[:1]), string([]rune(ph)[1:])
		text = th.Render(theme.Suggestion, g.Search) + " " + inverse(first) + th.Render(theme.Subtle, rest)
	default:
		text = th.Render(theme.Suggestion, g.Search) + " " + kit.Clean(s.search.Query) + inverse(" ")
	}
	return term.Truncate("  "+text, w)
}

// Claude Code 2.1.346 lays the Config list out by the width of its
// modal, columns-4 (live, captures cc-2.1.346/config-narrow): from 50
// cells (54 columns) two columns, the name field modal-34 cells between
// 34 and 44; narrower, each setting's name and value on their own
// lines.
const (
	nameMin, nameMax = 34, 44
	stackBelow       = 50
)

// modalW is the width Claude Code's fullscreen modal gives the list.
func modalW(w int) int { return max(w-4, 8) }

// nameW is the widest name field of the two-column layout.
func nameW(w int) int { return min(max(modalW(w)-nameMin, nameMin), nameMax) }

// fieldW is the name field of the rows listed: two cells more than
// their longest name, at most nameW (Claude Code 2.1.346, live: 44 with
// "Project instructions · cc-plugin-agents-md", 39 for a search that
// lists "Show last response in external editor", 35 in the Messaging
// group).
func fieldW(rows []Setting, w int) int {
	long := 0
	for _, r := range rows {
		long = max(long, term.Width(kit.Clean(r.Label)))
	}
	return min(long+2, nameW(w))
}

// rowLines draws one setting: in two columns a name longer than its
// field wraps inside it (the continuation indented 2 more) and the
// value stays on the first line, cut with … at the modal's edge; in a
// narrow window the name is on its own lines and the value under it,
// indented 6, nothing cut. A fixed setting's note is not drawn here
// (see focusNote).
func (s *Settings) rowLines(env dialogs.Env, r Setting, cursor, focused bool, w, nw int) []string {
	th, g := env.Theme, env.Glyphs
	marker := "  "
	switch {
	case cursor && focused:
		marker = th.Render(theme.Suggestion, g.Prompt) + " "
	case cursor:
		marker = th.Render(theme.Subtle, g.Prompt) + " "
	}
	tok := theme.Text
	switch {
	case r.Locked != "" || r.Note != "":
		tok = theme.Subtle
	case cursor && focused:
		tok = theme.Suggestion
	}
	paint := func(t string) string {
		if tok == theme.Text {
			return t
		}
		return th.Render(tok, t)
	}
	mw := modalW(w)
	// value draws the value in at most room cells, always in the
	// secondary grey: Claude Code 2.1.358 (live, captures
	// cc-2.1.358/colours cmd-config and terminal-4) draws every value
	// so, under the cursor too (`‹ Auto (default) ›` and `auto (400k
	// tokens) ›` whole), and only the name in the suggestion colour.
	value := func(room int) string {
		v := kit.Clean(r.Shown())
		switch {
		case r.Note != "":
		case r.Kind == Enum && cursor && focused && r.Locked == "":
			v = "‹ " + term.Truncate(v, max(room-4, 1)) + " ›"
		case r.Kind == Menu || r.Kind == Text || r.Kind == Open:
			if term.Width(v)+2 <= room {
				v += " ›"
			}
		}
		return th.Render(theme.Subtle, term.Truncate(v, room))
	}
	label := kit.Clean(r.Label)
	var out []string
	if mw < stackBelow {
		for i, l := range term.WrapWords(label, max(mw-4, 4)) {
			if i == 0 {
				out = append(out, "  "+marker+paint(l))
			} else {
				out = append(out, "    "+paint(l))
			}
		}
		out = append(out, "      "+value(max(w-6, 1)))
		if r.Locked != "" {
			out = append(out, "      "+th.Render(theme.Subtle, term.Truncate(r.Locked, max(w-6, 1))))
		}
	} else {
		// The field keeps two cells between the name and the value.
		names := term.WrapWords(label, nw-2)
		if len(names) > 1 {
			names = append(names[:1], term.WrapWords(strings.Join(names[1:], " "), nw-4)...)
		}
		first := "  " + marker + paint(term.PadRight(names[0], nw)) + value(max(mw-4-nw, 1))
		if r.Locked != "" && r.Note == "" {
			if n := "  " + r.Locked; term.Width(first)+term.Width(n) <= w {
				first += th.Render(theme.Subtle, n)
			}
		}
		out = append(out, first)
		for _, l := range names[1:] {
			out = append(out, "      "+paint(l))
		}
	}
	return out
}

// focusNote is the note of the focused setting, "" when it has none or
// the list has no focus. Claude Code 2.1.358 (live, OWN-122, Opus 5.6):
// `Thinking can't be turned off for Opus 5.6` is not a row under
// Thinking mode: it stands above the key row, an empty row before and
// after it, only while that setting is focused; the setting's name and
// value are dim. sxh drew it under the setting all the time.
func (s *Settings) focusNote() string {
	if s.sub != nil || s.focus != inList {
		return ""
	}
	r, ok := s.focused()
	if !ok {
		return ""
	}
	return kit.Clean(r.Note)
}

func (s *Settings) subLines(env dialogs.Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	sub := s.sub
	title := sub.row.Title
	if title == "" {
		title = sub.row.Label
	}
	out := []string{kit.Title(env, kit.Clean(title))}
	switch {
	case sub.row.Kind == Text:
		// Claude Code 2.1.346 (live, Language): the title, a blank row,
		// the description in the text colour, the input line ("> " dim,
		// the placeholder faint) and the footnote right under it.
		out = append(out, "")
		if sub.row.Desc != "" {
			out = append(out, kit.Para(env, sub.row.Desc, w, 2, theme.Text)...)
		}
		line := "  " + th.Render(theme.Subtle, ">") + " "
		if len(sub.text) == 0 {
			ph := []rune(sub.row.Placeholder)
			if len(ph) > 0 {
				line += inverse(string(ph[:1])) + theme.Spec{Faint: true}.Render(string(ph[1:]))
			} else {
				line += inverse(" ")
			}
		} else {
			line += kit.Clean(string(sub.text)) + inverse(" ")
		}
		out = append(out, term.Truncate(line, w))
		if sub.row.Footnote != "" {
			out = append(out, "  "+kit.Dim(env, term.Truncate(sub.row.Footnote, max(w-2, 1))))
		}
		return out
	case sub.row.Confirm:
		// Claude Code 2.1.346 (live, Switch to stable channel): each
		// paragraph in the text colour after a blank row, then numbered
		// options without a check mark.
		for _, p := range strings.Split(sub.row.Desc, "\n\n") {
			out = append(out, "")
			out = append(out, kit.Para(env, p, w, 2, theme.Text)...)
		}
		out = append(out, "")
		for i, o := range sub.row.Options {
			marker := "  "
			label := kit.Clean(o.Label)
			if i == sub.cur {
				marker = th.Render(theme.Suggestion, g.Prompt) + " "
				label = th.Render(theme.Suggestion, label)
			}
			out = append(out, term.Truncate("  "+marker+th.Render(theme.Subtle, fmt.Sprintf("%d. ", i+1))+label, w))
		}
		return out
	}
	if sub.row.Desc != "" {
		out = append(out, kit.Para(env, sub.row.Desc, w, 2, theme.Subtle)...)
	}
	out = append(out, "")
	labelW := 0
	for _, o := range sub.row.Options {
		labelW = max(labelW, term.Width(kit.Clean(o.Label)))
	}
	for i, o := range sub.row.Options {
		marker := "  "
		if i == sub.cur {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		check := "  "
		if o.Value == sub.row.Value {
			check = th.Render(theme.Success, g.Check) + " "
		}
		label := kit.Clean(o.Label)
		if o.Desc != "" {
			label = term.PadRight(label, labelW+3)
		}
		if i == sub.cur {
			label = th.Render(theme.Suggestion, label)
		}
		line := "  " + marker + check + label
		if o.Desc != "" {
			// The description is dim (Claude Code 2.1.346, Output style).
			line += th.Render(theme.Subtle, kit.Clean(o.Desc))
		}
		out = append(out, term.Truncate(line, w))
	}
	return out
}

func (s *Settings) Lines(env dialogs.Env, w, h int) []string {
	if s.sub != nil {
		out := s.subLines(env, w)
		if len(out) > h {
			out = out[:max(h, 0)]
		}
		return out
	}
	out := []string{s.searchLine(env, w), ""}
	if s.group != "" {
		out = append(out, "  "+env.Theme.Render(theme.TextStrong, GroupLabel(s.group)))
	}
	fl := s.filtered()
	room := h - len(out)
	if room <= 0 {
		return out[:max(min(h, len(out)), 0)]
	}
	if note := s.focusNote(); note != "" && room > 3 {
		// Two rows of the list go to the focused setting's note.
		list := s.listLines(env, fl, w, room-2)
		return append(append(out, list...), "", "  "+kit.Dim(env, term.Truncate(note, max(w-2, 1))))
	}
	return append(out, s.listLines(env, fl, w, room)...)
}

// listLines are the settings in room rows.
func (s *Settings) listLines(env dialogs.Env, fl []Setting, w, room int) []string {
	var out []string
	if len(fl) == 0 {
		// Claude Code 2.1.346 (live): `No settings match "acw"` at the
		// list's margin, the query cut with … to the width less 7.
		msg := `No settings match "` + term.Truncate(kit.Clean(s.search.Query), max(w-7, 1)) + `"`
		if len(s.rows) == 0 {
			msg = "No settings"
		}
		return append(out, "  "+kit.Dim(env, term.Truncate(msg, max(w-2, 1))))
	}
	// The list is a window of whole settings around the focused one
	// (a setting may take several lines); `↑ N more` and `↓ N more`
	// take a line each, and the lines a setting too tall for the rest
	// would have taken stay blank above `↓ N more`, as in Claude Code.
	n := len(fl)
	items := make([][]string, n)
	total := 0
	nw := fieldW(fl, w)
	for i, r := range fl {
		items[i] = s.rowLines(env, r, i == s.cur, s.focus == inList, w, nw)
		total += len(items[i])
	}
	cur := min(max(s.cur, 0), n-1)
	fit := func(off int) (end, avail, used int) {
		avail = room
		if off > 0 && room >= 2 {
			avail--
		}
		for pass := 0; pass < 2; pass++ {
			end, used = off, 0
			for end < n && used+len(items[end]) <= avail {
				used += len(items[end])
				end++
			}
			if end == n || pass == 1 || room < 2 {
				break
			}
			avail-- // `↓ N more`
		}
		return end, avail, used
	}
	off := 0
	if total > room {
		off = min(max(s.offset, 0), cur)
		for off < cur {
			if end, _, _ := fit(off); end > cur {
				break
			}
			off++
		}
		// No blank rows at the end while settings wait above.
		for off > 0 {
			if end, _, _ := fit(off - 1); end < n {
				break
			}
			off--
		}
	}
	s.offset = off
	end, avail, used := fit(off)
	if end <= cur {
		// The focused setting alone is taller than the list: its top.
		end = cur + 1
		items[cur] = items[cur][:min(len(items[cur]), max(avail, 1))]
		used = len(items[cur])
	}
	if off > 0 && room >= 2 {
		out = append(out, kit.More(env, true, off, 4))
	}
	for i := off; i < end; i++ {
		out = append(out, items[i]...)
	}
	if rest := n - end; rest > 0 && room >= 2 {
		for ; used < avail; used++ {
			out = append(out, "")
		}
		out = append(out, kit.More(env, false, rest, 4))
	}
	return out
}

// inverse draws the text cursor: the cell in reverse video.
func inverse(s string) string { return theme.Spec{Reverse: true}.Render(s) }
