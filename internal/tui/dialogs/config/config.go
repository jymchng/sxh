// Package config is the /config (alias /settings) dialog (design §2.4.11,
// capture tui/26, requirements CMD-30, CFG-01, CFG-02): a tabbed pane
// whose Settings tab is a searchable list of the TUI's own settings, and
// the tui.json store behind it (store.go).
//
// The dialog is a frame around TabViews. The app builds the tabs; other
// features add theirs (Status, Usage …) with the app's RegisterConfigTab.
// Like every dialog it does no I/O: changing a setting returns a Changed
// intent, and the app applies it, writes tui.json and hands the new rows
// back with Settings.SetRows.
package config

import (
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
	Context    keymap.Context = "config"
	ActToggle  keymap.Action  = "config:toggle"  // space
	ActNextTab keymap.Action  = "config:nextTab" // tab
	ActPrevTab keymap.Action  = "config:prevTab" // shift+tab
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

func (d *Dialog) ID() string                   { return ID }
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
	case keymap.TabsNext, ActNextTab:
		d.hdr.Action(keymap.TabsNext)
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "")
	default:
		// A key bound elsewhere (such as ?) is still text for the tab.
		return false, nil
	}
	return true, nil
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
	return "Esc to close"
}

func (d *Dialog) Height(env dialogs.Env, w int) int {
	n := 2
	if v := d.view(); v != nil {
		n += v.Height(env, w)
	}
	return dialogs.Frame{Hint: d.hint(w)}.Height(n)
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: d.hint(w)}
	body := []string{d.hdr.View(env.Theme, w)}
	room := h - f.Height(1)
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

// Kind is the type of a setting.
type Kind uint8

const (
	Bool Kind = iota // Value is "on" or "off"
	Enum             // Value is one of Values
)

// Setting is one row of the Settings tab.
type Setting struct {
	Key    string // tui.json key
	Label  string
	Kind   Kind
	Values []string // Enum: the values in cycle order
	Value  string
	// Note is shown dim after the value ("applies next start").
	Note string
	// Help is one line shown under the list for the highlighted row.
	Help string
	// Locked says why the row cannot be changed here ("" = it can).
	Locked string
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

// Changed asks the app to set a setting. The app applies it, saves it and
// calls Settings.SetRows with the outcome.
type Changed struct {
	Key   string
	Value string
}

// Settings is the Settings tab: a search box over the settings list.
type Settings struct {
	search kit.SearchBox
	rows   []Setting
	// Source is where the settings are stored, as shown to the user
	// (~/.config/sxh/tui.json).
	Source string
	// Problem is shown instead of the storage line (an unreadable file).
	Problem string
	inList  bool
	cur     int // index into filtered()
	offset  int
}

// NewSettings builds the tab. The search box has focus.
func NewSettings(rows []Setting, source string) *Settings {
	return &Settings{rows: rows, Source: source, search: kit.SearchBox{Placeholder: "Search settings…"}}
}

// SetRows replaces the rows (after a change), keeping the highlight on
// the same key.
func (s *Settings) SetRows(rows []Setting) {
	key := ""
	if r, ok := s.focused(); ok {
		key = r.Key
	}
	s.rows = rows
	fl := s.filtered()
	s.cur = min(s.cur, max(len(fl)-1, 0))
	for i, r := range fl {
		if r.Key == key {
			s.cur = i
		}
	}
	if len(fl) == 0 {
		s.inList = false
	}
}

// Rows returns the current rows.
func (s *Settings) Rows() []Setting { return s.rows }

// Query is the search text.
func (s *Settings) Query() string { return s.search.Query }

// InList reports whether the list (not the search box) has focus.
func (s *Settings) InList() bool { return s.inList }

func (s *Settings) filtered() []Setting {
	if strings.TrimSpace(s.search.Query) == "" {
		return s.rows
	}
	var out []Setting
	for _, r := range s.rows {
		if kit.Match(s.search.Query, r.Label+" "+r.Key+" "+r.Value) {
			out = append(out, r)
		}
	}
	return out
}

func (s *Settings) focused() (Setting, bool) {
	fl := s.filtered()
	if !s.inList || s.cur < 0 || s.cur >= len(fl) {
		return Setting{}, false
	}
	return fl[s.cur], true
}

// change moves the highlighted setting to its next (dir > 0) or previous
// value.
func (s *Settings) change(dir int) tea.Cmd {
	r, ok := s.focused()
	if !ok || r.Locked != "" {
		return nil
	}
	next := ""
	switch r.Kind {
	case Bool:
		next = OnOff(r.Value != On)
	case Enum:
		if len(r.Values) == 0 {
			return nil
		}
		i := 0
		for j, v := range r.Values {
			if v == r.Value {
				i = j
			}
		}
		next = r.Values[((i+dir)%len(r.Values)+len(r.Values))%len(r.Values)]
	}
	if next == r.Value {
		return nil
	}
	c := Changed{Key: r.Key, Value: next}
	return func() tea.Msg { return c }
}

func (s *Settings) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	n := len(s.filtered())
	switch a {
	case keymap.SelectNext:
		switch {
		case !s.inList && n > 0:
			s.inList, s.cur = true, 0
		case s.inList:
			s.cur = min(s.cur+1, n-1)
		}
		return true, nil
	case keymap.SelectPrev:
		if s.inList {
			if s.cur == 0 {
				s.inList = false
			} else {
				s.cur--
			}
		}
		return true, nil
	case ActToggle:
		if !s.inList {
			s.type_(" ")
			return true, nil
		}
		return true, s.change(1)
	case keymap.SelectAccept:
		if !s.inList {
			if n > 0 {
				s.inList, s.cur = true, 0
			}
			return true, nil
		}
		return true, s.change(1)
	case keymap.TabsPrev, keymap.TabsNext:
		// In the list, ←/→ adjust an enum; elsewhere they switch tabs.
		if r, ok := s.focused(); ok && r.Kind == Enum {
			if a == keymap.TabsPrev {
				return true, s.change(-1)
			}
			return true, s.change(1)
		}
		return false, nil
	case keymap.SelectCancel:
		if s.search.Query != "" {
			s.search.Query = ""
			s.inList, s.cur, s.offset = false, 0, 0
			return true, nil
		}
		return false, nil
	}
	return false, nil
}

// type_ edits the query and returns focus to the search box.
func (s *Settings) type_(text string) {
	s.search.Type(text)
	s.inList, s.cur, s.offset = false, 0, 0
}

func (s *Settings) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if s.search.HandleKey(msg) {
		s.inList, s.cur, s.offset = false, 0, 0
	}
	return true, nil
}

// Paste types pasted text into the search box.
func (s *Settings) Paste(text string) bool {
	s.type_(strings.ReplaceAll(text, "\n", " "))
	return true
}

func (s *Settings) Hint(multi, narrow bool) string {
	var parts []string
	if s.inList {
		if r, ok := s.focused(); ok && r.Kind == Enum {
			parts = append(parts, "←/→ to adjust")
		} else {
			parts = append(parts, "Space to change")
		}
		if multi && !narrow {
			parts = append(parts, "Tab to switch")
		}
	} else {
		parts = append(parts, "↓ to navigate")
		if multi {
			parts = append(parts, "←/→ to switch")
		}
	}
	esc := "Esc to close"
	if s.search.Query != "" {
		esc = "Esc to clear"
	}
	return strings.Join(append(parts, esc), " · ")
}

func (s *Settings) Height(env dialogs.Env, w int) int {
	return 3 + max(len(s.filtered()), 1) + 2
}

func (s *Settings) row(env dialogs.Env, r Setting, focused bool, labelW, w int) string {
	th := env.Theme
	marker := "  "
	if focused {
		marker = th.Render(theme.Suggestion, env.Glyphs.Prompt) + " "
	}
	label := term.PadRight(term.Truncate(r.Label, labelW), labelW)
	value := r.Value
	switch {
	case r.Locked != "":
		label, value = th.Render(theme.Subtle, label), th.Render(theme.Subtle, value)
	case focused:
		label = th.Render(theme.Suggestion, label)
	}
	row := "  " + marker + label + value
	note := r.Note
	if r.Locked != "" {
		note = r.Locked
	}
	if note != "" {
		if n := "  " + note; term.Width(row)+term.Width(n) <= w {
			row += th.Render(theme.Subtle, n)
		}
	}
	return term.Truncate(row, w)
}

func (s *Settings) detail(env dialogs.Env, w int) string {
	text := "Saved to " + s.Source
	if s.Problem != "" {
		return "  " + env.Theme.Render(theme.Warning, term.Truncate(kit.Clean(s.Problem), max(w-2, 1)))
	}
	if r, ok := s.focused(); ok {
		// The highlighted row names its key; the path is on the line
		// shown while the search box has focus.
		text = FileName + " " + `"` + r.Key + `"`
		if r.Help != "" {
			text += " · " + r.Help
		}
	}
	return "  " + kit.Dim(env, term.Truncate(text, max(w-2, 1)))
}

func (s *Settings) Lines(env dialogs.Env, w, h int) []string {
	out := s.search.View(env, w, !s.inList)
	fl := s.filtered()
	room := h - len(out)
	if room <= 0 {
		return out[:max(min(h, len(out)), 0)]
	}
	// The storage line needs two rows; it goes when the list is short of
	// room.
	withDetail := room-2 >= min(max(len(fl), 1), 3)
	if withDetail {
		room -= 2
	}
	if len(fl) == 0 {
		msg := "No settings match “" + s.search.Query + "”"
		if len(s.rows) == 0 {
			msg = "No settings"
		}
		out = append(out, "    "+kit.Dim(env, term.Truncate(msg, max(w-4, 1))))
	} else {
		labelW := 0
		for _, r := range s.rows {
			labelW = max(labelW, term.Width(r.Label))
		}
		labelW = min(labelW+3, max(w/2, 12))
		cur := s.cur
		if !s.inList {
			cur = 0
		}
		n, rows, both := len(fl), room, false
		if n > room {
			// Roomy lists keep a row above and below for "N more";
			// short ones share one row under the list.
			both = room >= 5
			rows = max(room-1, 1)
			if both {
				rows = room - 2
			}
		}
		s.offset = kit.Window(n, cur, s.offset, rows)
		start, end := s.offset, min(s.offset+rows, n)
		if both {
			if start > 0 {
				out = append(out, kit.More(env, true, start, 4))
			} else {
				out = append(out, "")
			}
		}
		for i := start; i < end; i++ {
			out = append(out, s.row(env, fl[i], s.inList && i == s.cur, labelW, w))
		}
		switch rest := n - end; {
		case room < 2:
			// No row to spare for "N more".
		case rest > 0:
			out = append(out, kit.More(env, false, rest, 4))
		case start > 0 && !both:
			out = append(out, kit.More(env, true, start, 4))
		}
	}
	if withDetail {
		out = append(out, "", s.detail(env, w))
	}
	return out
}
