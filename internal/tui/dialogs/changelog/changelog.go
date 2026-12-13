// Package changelog is /changelog's dialog, as Claude Code 2.1.346 draws
// it (live, docs/cc-parity/captures/cc-2.1.346/changelog):
//
//	Changelog
//
//	⌕ type to search
//
//	❯ Everything new   39 features · 210 fixes · 104 other changes
//	  2.1.346          9 features · 58 fixes · 16 other changes
//	  ──── You updated from 2.1.339 ─────────────────────────────
//	  2.1.339          15 features · 69 fixes · 39 other changes
//	  ↓ 430 more
//
//	↑/↓ to navigate · enter to view · esc to close
//
// Enter opens a version: its items under `Features`, `Other changes` and
// `Fixes`, each `● item` wrapped, with a cursor that scrolls the list
// (`↑ N more`, `↓ N more`); Esc goes back. Typing searches the items of
// every version; the matches are listed under their version. Esc clears
// the search, then closes the dialog.
package changelog

import (
	"regexp"
	"strconv"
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
const ID = "changelog"

// Version is one version's notes, newest version first in a list.
type Version struct {
	Version string
	Items   []string
}

// Kind is what an item is counted as.
type Kind int

const (
	Feature Kind = iota
	Other
	Fix
)

// sections are the kinds in the order a version shows them.
var sections = []struct {
	kind Kind
	name string
}{{Feature, "Features"}, {Other, "Other changes"}, {Fix, "Fixes"}}

var (
	featureWord = regexp.MustCompile(`(?i)^(added|adds|add|new)\b`)
	fixWord     = regexp.MustCompile(`(?i)^(fixed|fixes|fix)\b`)
	// areaPrefix is an item's area ("Windows: ", "[VSCode] Foo: "): up
	// to 48 cells before a colon, with no double quote in it.
	areaPrefix    = regexp.MustCompile(`^[^:"]{1,48}:\s*`)
	bracketPrefix = regexp.MustCompile(`^\[[^\]]+\]\s*`)
)

func leadKind(s string) (Kind, bool) {
	switch {
	case featureWord.MatchString(s):
		return Feature, true
	case fixWord.MatchString(s):
		return Fix, true
	}
	return Other, false
}

// Classify sorts an item as Claude Code 2.1.346 does (measured live with
// made-up changelogs, captures NOTES.md): by its first word (`Added`,
// `Add`, `Adds`, `New` are features; `Fixed`, `Fix`, `Fixes` are fixes;
// any case), else by the first word after its area prefix (`Windows:
// Fixed …`, `[VSCode] Added …`); everything else is an other change.
func Classify(item string) Kind {
	if k, ok := leadKind(item); ok {
		return k
	}
	if loc := areaPrefix.FindStringIndex(item); loc != nil {
		k, _ := leadKind(item[loc[1]:])
		return k
	}
	if loc := bracketPrefix.FindStringIndex(item); loc != nil {
		k, _ := leadKind(item[loc[1]:])
		return k
	}
	return Other
}

// Counts is Claude Code's count text: `9 features · 58 fixes · 16 other
// changes`, each part only when it has items; alone the last part reads
// `N changes`.
func Counts(items []string, sep string) string {
	var n [3]int
	for _, it := range items {
		n[Classify(it)]++
	}
	count := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	var parts []string
	if n[Feature] > 0 {
		parts = append(parts, count(n[Feature], "feature", "features"))
	}
	if n[Fix] > 0 {
		parts = append(parts, count(n[Fix], "fix", "fixes"))
	}
	if n[Other] > 0 {
		if len(parts) > 0 {
			parts = append(parts, count(n[Other], "other change", "other changes"))
		} else {
			parts = append(parts, count(n[Other], "change", "changes"))
		}
	}
	return strings.Join(parts, " "+sep+" ")
}

// Options build the dialog.
type Options struct {
	// Versions are the notes, newest first.
	Versions []Version
	// Previous is the version the user updated from ("" when none or
	// unknown): the list draws `──── You updated from X ────` above it.
	Previous string
	// EverythingNew adds the first row `Everything new`, the items of
	// every version newer than Previous (the session that follows an
	// update).
	EverythingNew bool
	// Less orders versions (a < b).
	Less func(a, b string) bool
}

// entry is one row group of a scrolling view: a heading or an item.
type entry struct {
	heading bool
	text    string
}

// Dialog is the /changelog dialog.
type Dialog struct {
	o      Options
	search kit.SearchBox
	// rows are the list rows: -1 is `Everything new`, else an index
	// into Versions. sep is the row the separator stands above (-1:
	// none).
	rows     []int
	sep      int
	cur, off int
	// open is the row whose items are shown (nil: the list).
	open       *int
	dcur, doff int
	// The search results: inList is false while the search field has
	// the focus.
	scur, soff int
	inList     bool
}

// New builds the dialog.
func New(o Options) *Dialog {
	d := &Dialog{o: o, sep: -1}
	newer := 0
	if o.Previous != "" && o.Less != nil {
		for _, v := range o.Versions {
			if o.Less(o.Previous, v.Version) {
				newer++
			}
		}
	}
	if o.EverythingNew && newer > 0 {
		d.rows = append(d.rows, -1)
	}
	for i := range o.Versions {
		if newer > 0 && i == newer && newer < len(o.Versions) {
			d.sep = len(d.rows)
		}
		d.rows = append(d.rows, i)
	}
	return d
}

func (d *Dialog) ID() string                   { return ID }
func (d *Dialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Dialog) Modal() bool                  { return true }
func (d *Dialog) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }

func (d *Dialog) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// newItems are the items of every version newer than Previous.
func (d *Dialog) newItems() []string {
	var out []string
	for _, v := range d.o.Versions {
		if d.o.Less != nil && d.o.Less(d.o.Previous, v.Version) {
			out = append(out, v.Items...)
		}
	}
	return out
}

func (d *Dialog) rowLabel(row int) string {
	if row < 0 {
		return "Everything new"
	}
	return d.o.Versions[row].Version
}

func (d *Dialog) rowItems(row int) []string {
	if row < 0 {
		return d.newItems()
	}
	return d.o.Versions[row].Items
}

// detailEntries are an open row's items under their section headings.
func (d *Dialog) detailEntries() []entry {
	var out []entry
	items := d.rowItems(*d.open)
	for _, sec := range sections {
		first := true
		for _, it := range items {
			if Classify(it) != sec.kind {
				continue
			}
			if first {
				out, first = append(out, entry{heading: true, text: sec.name}), false
			}
			out = append(out, entry{text: it})
		}
	}
	return out
}

// searchEntries are the items that match the search, under their
// version.
func (d *Dialog) searchEntries() []entry {
	var out []entry
	for _, v := range d.o.Versions {
		first := true
		for _, it := range v.Items {
			if !kit.Match(d.search.Query, it) {
				continue
			}
			if first {
				out, first = append(out, entry{heading: true, text: v.Version}), false
			}
			out = append(out, entry{text: it})
		}
	}
	return out
}

func countItems(es []entry) int {
	n := 0
	for _, e := range es {
		if !e.heading {
			n++
		}
	}
	return n
}

func (d *Dialog) searching() bool { return d.search.Query != "" }

func (d *Dialog) move(cur *int, n, by int) {
	*cur = min(max(*cur+by, 0), max(n-1, 0))
}

func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	// A letter or digit the Select context binds (j, k, 1…9) is text
	// for the search.
	if r := []rune(key); len(r) == 1 && d.open == nil {
		d.typed(key)
		return true, nil
	}
	by := 0
	switch a {
	case keymap.SelectPrev:
		by = -1
	case keymap.SelectNext:
		by = 1
	case keymap.SelectPageUp:
		by = -10
	case keymap.SelectPageDown:
		by = 10
	case keymap.SelectFirst:
		by = -1 << 20
	case keymap.SelectLast:
		by = 1 << 20
	}
	switch {
	case d.open != nil:
		switch {
		case by != 0:
			d.move(&d.dcur, countItems(d.detailEntries()), by)
		case a == keymap.SelectCancel || a == keymap.AppEscape:
			d.open = nil
		}
	case d.searching():
		switch {
		case by != 0:
			n := countItems(d.searchEntries())
			switch {
			case !d.inList && by > 0 && n > 0:
				// The first Down moves the focus from the field to the
				// first match.
				d.inList = true
			case d.inList && by < 0 && d.scur == 0:
				d.inList = false
			case d.inList:
				d.move(&d.scur, n, by)
			}
		case a == keymap.SelectCancel || a == keymap.AppEscape:
			d.search.Query = ""
			d.scur, d.soff, d.inList = 0, 0, false
		}
	default:
		switch {
		case by != 0:
			d.move(&d.cur, len(d.rows), by)
		case a == keymap.SelectAccept:
			if d.cur < len(d.rows) {
				row := d.rows[d.cur]
				d.open, d.dcur, d.doff = &row, 0, 0
			}
		case a == keymap.SelectCancel || a == keymap.AppEscape:
			return true, dialogs.Close(ID, "")
		}
	}
	return true, nil
}

func (d *Dialog) typed(s string) {
	d.search.Type(s)
	d.scur, d.soff, d.inList = 0, 0, false
}

func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if d.open != nil {
		return true, nil
	}
	switch {
	case msg.Code == tea.KeyBackspace:
		if d.search.Backspace() {
			d.scur, d.soff, d.inList = 0, 0, false
		}
	case msg.Code == tea.KeySpace:
		if d.searching() {
			d.typed(" ")
		}
	case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
		d.typed(msg.Text)
	}
	return true, nil
}

// Paste types pasted text into the search.
func (d *Dialog) Paste(text string) bool {
	if d.open != nil {
		return false
	}
	d.typed(kit.FirstLine(text))
	return true
}

func (d *Dialog) hint(env dialogs.Env) string {
	switch {
	case d.open != nil:
		if countItems(d.detailEntries()) <= 1 {
			return "esc to go back"
		}
		return "↑/↓ to navigate · esc to go back"
	case d.searching():
		switch {
		case countItems(d.searchEntries()) == 0:
			return "esc to clear"
		case !d.inList:
			return "↓ to navigate · esc to clear"
		}
		return "↑/↓ to navigate · esc to clear"
	}
	return "↑/↓ to navigate · enter to view · esc to close"
}

// Height is the natural height: the whole list, so the pane gives the
// dialog the rows it can (Claude Code's dialog fills the screen).
func (d *Dialog) Height(env dialogs.Env, w int) int {
	n := len(d.rows) + 1
	if d.open != nil || d.searching() {
		n = 1 << 10
	}
	return dialogs.Frame{Hint: d.hint(env)}.Height(4 + n)
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: d.hint(env)}
	body := []string{kit.Title(env, "Changelog"), ""}
	// The rows left for the list: the pane less the rule, the four
	// head rows, and the blank row and key row at the bottom.
	room := max(h-f.Height(4), 1)
	switch {
	case d.open != nil:
		body = append(body, "  "+kit.Dim(env, d.rowLabel(*d.open)), "")
		body = append(body, d.scrollView(env, d.detailEntries(), w, room, d.dcur, &d.doff, true)...)
	case d.searching():
		body = append(body, d.search.ViewLine(env, w, true), "")
		es := d.searchEntries()
		if len(es) == 0 {
			body = append(body, "  "+kit.Dim(env, "No changes match"))
		} else {
			body = append(body, d.scrollView(env, es, w, room, d.scur, &d.soff, d.inList)...)
		}
	default:
		body = append(body, d.search.ViewLine(env, w, false), "")
		body = append(body, d.listView(env, w, room)...)
	}
	return f.Render(env, body, w, h)
}

// listView draws the version rows: the label column, three cells, the
// counts in the subtle colour; the separator above the version the user
// updated from; `↓ N more` under a list longer than the room.
func (d *Dialog) listView(env dialogs.Env, w, room int) []string {
	th, g := env.Theme, env.Glyphs
	lw := 0
	for _, r := range d.rows {
		lw = max(lw, term.Width(d.rowLabel(r)))
	}
	type line struct {
		row int // index into d.rows, -1 for the separator
	}
	var lines []line
	for i := range d.rows {
		if i == d.sep {
			lines = append(lines, line{-1})
		}
		lines = append(lines, line{i})
	}
	curLine := 0
	for i, l := range lines {
		if l.row == d.cur {
			curLine = i
		}
	}
	if len(lines) > room {
		room = max(room-1, 1) // the "more" row
	}
	d.off = kit.Window(len(lines), curLine, d.off, room)
	end := min(d.off+room, len(lines))
	var out []string
	for _, l := range lines[d.off:end] {
		if l.row < 0 {
			text := strings.Repeat(g.Rule, 4) + " You updated from " + kit.Clean(d.o.Previous) + " "
			text += strings.Repeat(g.Rule, max(w-4-4-term.Width(text), 0))
			out = append(out, "    "+kit.Dim(env, term.Truncate(text, max(w-4, 1))))
			continue
		}
		r := d.rows[l.row]
		label := term.PadRight(d.rowLabel(r), lw)
		lead := "    "
		if l.row == d.cur {
			lead = "  " + th.Render(theme.Suggestion, g.Prompt) + " "
			label = th.Render(theme.Suggestion, label)
		}
		row := lead + label + "   " + kit.Dim(env, Counts(d.rowItems(r), g.Sep))
		out = append(out, term.TruncateWith(row, w, g.Ellipsis))
	}
	if below := len(lines) - end; below > 0 {
		n := 0
		for _, l := range lines[end:] {
			if l.row >= 0 {
				n++
			}
		}
		out = append(out, kit.More(env, false, n, 4))
	}
	return out
}

// itemRows wraps an item at the dialog's text width: `● text`, the
// following rows under the text. A `code` span is drawn in the
// suggestion colour without its backticks; other Markdown is shown raw.
func itemRows(env dialogs.Env, text string, w int) []string {
	type word struct {
		text string
		code bool
	}
	var words []word
	for i, seg := range strings.Split(kit.Clean(text), "`") {
		for _, f := range strings.Fields(seg) {
			words = append(words, word{f, i%2 == 1})
		}
	}
	room := max(w-10, 10)
	var out []string
	line, used := "", 0
	flush := func() {
		out = append(out, line)
		line, used = "", 0
	}
	for _, wd := range words {
		ww := term.Width(wd.text)
		if used > 0 && used+1+ww > room {
			flush()
		}
		if used > 0 {
			line += " "
			used++
		}
		if wd.code {
			line += env.Theme.Render(theme.Suggestion, wd.text)
		} else {
			line += wd.text
		}
		used += ww
	}
	if used > 0 || len(out) == 0 {
		flush()
	}
	for i := range out {
		if i == 0 {
			out[i] = env.Glyphs.Bullet + " " + out[i]
		} else {
			out[i] = "  " + out[i]
		}
	}
	return out
}

// scrollView draws headings and items in room rows, keeping the cursor's
// item in view: whole items only, `↑ N more` in place of what is above
// (N items), and a blank row and `↓ N more` under the rows when items
// are left. A blank row stands above every heading but the first row.
func (d *Dialog) scrollView(env dialogs.Env, es []entry, w, room, cur int, off *int, focused bool) []string {
	th, g := env.Theme, env.Glyphs
	var items []int // entry index of each item
	for i, e := range es {
		if !e.heading {
			items = append(items, i)
		}
	}
	if len(items) == 0 {
		return nil
	}
	cur = min(max(cur, 0), len(items)-1)
	// The "↓ N more" row and the blank row above it.
	room = max(room-2, 3)
	build := func(first int) (rows []string, last int) {
		if first > 0 {
			rows = append(rows, kit.More(env, true, first, 4))
		}
		last = first - 1
		for n := first; n < len(items); n++ {
			var add []string
			ei := items[n]
			// The heading right above an item starts its group.
			if ei > 0 && es[ei-1].heading {
				if len(rows) > 0 {
					add = append(add, "")
				}
				add = append(add, "    "+dialogs.TitleSpec.Render(kit.Clean(es[ei-1].text)))
			}
			for i, l := range itemRows(env, es[ei].text, w) {
				lead := "    "
				if i == 0 && n == cur {
					tok := theme.Suggestion
					if !focused {
						tok = theme.Subtle
					}
					lead = "  " + th.Render(tok, g.Prompt) + " "
				}
				add = append(add, lead+l)
			}
			if len(rows)+len(add) > room && n > first {
				break
			}
			rows = append(rows, add...)
			last = n
		}
		return rows, last
	}
	*off = min(max(*off, 0), cur)
	rows, last := build(*off)
	for last < cur && *off < cur {
		*off++
		rows, last = build(*off)
	}
	if below := len(items) - 1 - last; below > 0 {
		for len(rows) < room {
			rows = append(rows, "")
		}
		rows = append(rows, "", kit.More(env, false, below, 4))
	}
	return rows
}
