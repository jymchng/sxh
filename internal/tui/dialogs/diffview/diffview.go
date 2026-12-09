// Package diffview is the /diff dialog (CMD-22; capture cc/16): the
// uncommitted changes of the workspace (git diff HEAD, untracked files as
// additions) or the changes of one turn, as a file list with +/- counts
// and badges, and a numbered diff per file with pager keys. The data comes
// from the app (workspace.git_diff, session.changes); this package only
// renders and returns intents.
package diffview

import (
	"fmt"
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
const ID = "diff"

// Key context and actions (no typing: letters are commands here).
const (
	Context    keymap.Context = "diff"
	ActSource  keymap.Action  = "diff:source"
	ActAsk     keymap.Action  = "diff:ask"
	ActBack    keymap.Action  = "diff:back"
	ActOpen    keymap.Action  = "diff:open"
	ActTop     keymap.Action  = "diff:top"
	ActBottom  keymap.Action  = "diff:bottom"
	ActPageUp  keymap.Action  = "diff:pageUp"
	ActPageDn  keymap.Action  = "diff:pageDown"
	ActPrev    keymap.Action  = "diff:prev"
	ActNext    keymap.Action  = "diff:next"
	ActClose   keymap.Action  = "diff:close"
	ActSrcPrev keymap.Action  = "diff:sourcePrev"
)

func init() {
	keymap.RegisterContext(Context, keymap.Global)
	for _, b := range []struct {
		keys string
		a    keymap.Action
		desc string
	}{
		{"up", ActPrev, ""}, {"k", ActPrev, ""}, {"down", ActNext, ""}, {"j", ActNext, ""},
		{"enter", ActOpen, ""}, {"right", ActOpen, ""}, {"left", ActBack, ""}, {"esc", ActClose, ""},
		{"pgup", ActPageUp, ""}, {"pgdown", ActPageDn, ""}, {"space", ActPageDn, ""},
		{"home", ActTop, ""}, {"g", ActTop, ""}, {"end", ActBottom, ""}, {"G", ActBottom, ""},
		{"tab", ActSource, "Next diff source (working tree, turns)"}, {"s", ActSource, ""},
		{"shift+tab", ActSrcPrev, ""},
		{"a", ActAsk, "Attach the file's diff to the next prompt"},
	} {
		if b.desc != "" {
			keymap.RegisterAction(keymap.ActionInfo{Name: b.a, Description: b.desc})
		}
		keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: b.keys, Action: b.a})
	}
}

// File is one changed file.
type File struct {
	Path      string
	Added     int
	Removed   int
	Binary    bool
	Untracked bool
	Truncated bool
	Status    string // turn sources: added|modified|deleted|unknown
	Note      string // e.g. "not restorable", "diff unavailable: …"
	Diff      string // unified diff, "" until loaded
	Loaded    bool
	Err       string
}

// Source is a diff source: the working tree or one turn.
type Source struct {
	Label   string // "Current", "T1", …
	Title   string // dialog title for the source
	Sub     string // dim subtitle: "(git diff HEAD)", `"<prompt>"`
	TurnID  string // "" for the working tree
	Prompt  string // turn prompt preview
	Files   []File
	Loaded  bool
	Reason  string // non-git workspace, unavailable source
	Trunc   bool   // file list truncated
	Err     string
	Base    string
	Changes int // turn sources: number of files (known before loading)
}

// Intents.
type (
	// LoadSource asks the app to fill Sources[Index].
	LoadSource struct{ Index int }
	// LoadFile asks the app for one file's diff.
	LoadFile struct {
		Index int
		Path  string
	}
	// Ask attaches a diff to the next prompt.
	Ask struct{ Path, Diff string }
)

// Dialog is the /diff panel. As in Claude Code it leaves the composer
// usable: it sits above the composer and holds the keys while it has the
// focus; typing text moves the focus to the composer, and Esc there
// returns it to the panel.
type Dialog struct {
	Sources []Source
	src     int
	cur     int
	offset  int
	detail  bool
	scroll  int
	room    int
	n       int
	// blurred: the composer has the focus.
	blurred bool
}

// New builds the dialog; sources[0] is the working tree.
func New(sources []Source) *Dialog { return &Dialog{Sources: sources} }

func (d *Dialog) ID() string                   { return ID }
func (d *Dialog) Placement() dialogs.Placement { return dialogs.Panel }

// Modal reports whether the panel has the focus.
func (d *Dialog) Modal() bool { return !d.blurred }

// Focused reports whether the panel holds the keys.
func (d *Dialog) Focused() bool { return !d.blurred }

// Escape is the app's Esc while the composer has the focus: the focus
// returns to the panel (Esc there closes it).
func (d *Dialog) Escape() (bool, tea.Cmd) {
	d.blurred = false
	return true, nil
}
func (d *Dialog) Contexts() []keymap.Context { return []keymap.Context{Context} }

// Source returns the shown source index.
func (d *Dialog) Source() int { return d.src }

func (d *Dialog) files() []File {
	if d.src < len(d.Sources) {
		return d.Sources[d.src].Files
	}
	return nil
}

func (d *Dialog) file() *File {
	fs := d.files()
	if d.cur < 0 || d.cur >= len(fs) {
		return nil
	}
	return &d.Sources[d.src].Files[d.cur]
}

// SetSource replaces a source's data (from the app).
func (d *Dialog) SetSource(i int, s Source) {
	if i < 0 || i >= len(d.Sources) {
		return
	}
	s.Loaded = true
	d.Sources[i] = s
	if i == d.src {
		d.cur = min(d.cur, max(len(s.Files)-1, 0))
	}
}

// SetFile stores one file's diff.
func (d *Dialog) SetFile(i int, path, diff, errText string) {
	if i < 0 || i >= len(d.Sources) {
		return
	}
	for k := range d.Sources[i].Files {
		f := &d.Sources[i].Files[k]
		if f.Path == path {
			f.Diff, f.Err, f.Loaded = diff, errText, true
		}
	}
}

func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.detail {
		return d.detailAction(a)
	}
	switch a {
	case ActPrev, keymap.SelectPrev:
		d.cur = max(d.cur-1, 0)
	case ActNext, keymap.SelectNext:
		d.cur = min(d.cur+1, max(len(d.files())-1, 0))
	case ActOpen, keymap.SelectAccept:
		f := d.file()
		if f == nil {
			return true, nil
		}
		d.detail, d.scroll = true, 0
		if !f.Loaded {
			i, p := d.src, f.Path
			return true, func() tea.Msg { return LoadFile{Index: i, Path: p} }
		}
	case ActSource, ActSrcPrev:
		if len(d.Sources) < 2 {
			return true, nil
		}
		step := 1
		if a == ActSrcPrev {
			step = len(d.Sources) - 1
		}
		d.src = (d.src + step) % len(d.Sources)
		d.cur, d.offset = 0, 0
		if !d.Sources[d.src].Loaded {
			i := d.src
			return true, func() tea.Msg { return LoadSource{Index: i} }
		}
	case ActAsk:
		return true, d.ask()
	case ActClose, ActBack, keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "")
	}
	return true, nil
}

func (d *Dialog) ask() tea.Cmd {
	f := d.file()
	if f == nil || !f.Loaded || f.Diff == "" {
		if f != nil && !f.Loaded {
			i, p := d.src, f.Path
			return func() tea.Msg { return LoadFile{Index: i, Path: p} }
		}
		return nil
	}
	a := Ask{Path: f.Path, Diff: f.Diff}
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return a })
}

func (d *Dialog) detailAction(a keymap.Action) (bool, tea.Cmd) {
	page := max(d.room-1, 1)
	switch a {
	case ActPrev, keymap.SelectPrev:
		d.scroll = max(d.scroll-1, 0)
	case ActNext, keymap.SelectNext:
		d.scroll++
	case ActPageUp:
		d.scroll = max(d.scroll-page, 0)
	case ActPageDn:
		d.scroll += page
	case ActTop:
		d.scroll = 0
	case ActBottom:
		d.scroll = d.n
	case ActAsk:
		return true, d.ask()
	case ActBack, ActClose, keymap.SelectCancel, keymap.AppEscape:
		d.detail = false
	}
	return true, nil
}

// HandleKey takes the keys the panel does not bind: text moves the focus
// to the composer, which receives the key (the app passes a key a
// non-modal dialog did not handle on); every other key is swallowed.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if msg.Text != "" {
		d.blurred = true
		return false, nil
	}
	return true, nil
}

func (d *Dialog) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// hint is Claude Code 2.1.337's footer.
func (d *Dialog) hint(bool) string {
	if d.blurred {
		return "Esc to return to the diff · /diff to close"
	}
	if d.detail {
		return "↑/↓ to scroll · Esc to back"
	}
	return "↑/↓ to select · Enter to view · Esc to close"
}

func (d *Dialog) Height(env dialogs.Env, w int) int {
	if d.detail {
		return 1000 // a diff wants the whole pane
	}
	return dialogs.Frame{Hint: "x"}.Height(4 + max(len(d.files()), 1) + 2)
}

func badge(env dialogs.Env, f File) string {
	var b []string
	if f.Status != "" && f.Status != "modified" {
		b = append(b, f.Status)
	}
	// Claude Code's row note: "untracked" or "Binary file".
	if f.Untracked {
		b = append(b, "untracked")
	} else if f.Binary {
		b = append(b, "Binary file")
	}
	if f.Truncated {
		b = append(b, "truncated")
	}
	if f.Note != "" {
		b = append(b, f.Note)
	}
	if len(b) == 0 {
		return ""
	}
	return " " + env.Theme.Render(theme.Subtle, strings.Join(b, " · "))
}

func counts(env dialogs.Env, f File) string {
	if f.Binary || (f.Added == 0 && f.Removed == 0) {
		return ""
	}
	return env.Theme.Render(theme.DiffAddedMarker, fmt.Sprintf("+%d", f.Added)) + " " +
		env.Theme.Render(theme.DiffRemovedMarker, fmt.Sprintf("-%d", f.Removed))
}

func (d *Dialog) head(env dialogs.Env, w int) []string {
	s := d.Sources[d.src]
	title := kit.Title(env, s.Title)
	if s.Sub != "" {
		title += " " + kit.Dim(env, s.Sub)
	}
	out := []string{term.Truncate(title, max(w-2, 4))}
	var sum string
	switch {
	case s.Err != "" || s.Reason != "":
	case !s.Loaded:
		sum = kit.Dim(env, "Loading diff"+env.Glyphs.Ellipsis)
	case len(s.Files) > 0:
		a, r := 0, 0
		for _, f := range s.Files {
			a, r = a+f.Added, r+f.Removed
		}
		sum = kit.Dim(env, kit.Plural(len(s.Files), "file")+" changed") + " " + counts(env, File{Added: a, Removed: r})
		if s.Trunc {
			sum += kit.Dim(env, " · list truncated")
		}
	}
	src := "source: " + s.Label
	if len(d.Sources) > 1 {
		src += " ▾"
	}
	out = append(out, "  "+kit.RightAlign(sum, kit.Dim(env, src), max(w-4, 10)))
	if s.Prompt != "" {
		out = append(out, "  "+kit.Dim(env, term.Truncate("❯ "+s.Prompt, max(w-4, 4))))
	}
	return append(out, "")
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	narrow := w < 80
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: d.hint(narrow)}
	if d.detail {
		return f.Render(env, d.detailBody(env, w, h, f), w, h)
	}
	body := d.head(env, w)
	room := h - f.Height(len(body))
	fs := d.files()
	if len(fs) == 0 {
		// Claude Code 2.1.337's empty states.
		s := d.Sources[d.src]
		switch {
		case s.Err != "":
			body = append(body, "  Diff unavailable", "  "+kit.Dim(env, "Couldn't read the git diff — it will retry on the next change"))
		case s.Reason != "":
			body = append(body, kit.Para(env, s.Reason, w, 2, theme.Subtle)...)
		case !s.Loaded:
		case s.TurnID != "":
			body = append(body, "  No file changes in this turn")
		default:
			body = append(body, "  No uncommitted changes")
		}
		return f.Render(env, body, w, h)
	}
	rows, more := len(fs), false
	if rows > room {
		more = room >= 3
		rows = max(room, 1)
		if more {
			rows = room - 2
		}
	}
	d.offset = kit.Window(len(fs), d.cur, d.offset, rows)
	if more && d.offset > 0 {
		body = append(body, moreFiles(env, true, d.offset))
	}
	end := min(d.offset+rows, len(fs))
	for i := d.offset; i < end; i++ {
		file := fs[i]
		marker := "  "
		path := kit.Clean(file.Path)
		right := counts(env, file)
		pathW := max(w-6-term.Width(right)-1-term.Width(badge(env, file)), 8)
		path = truncLeft(path, pathW)
		if i == d.cur {
			marker = env.Theme.Render(theme.Suggestion, env.Glyphs.Prompt) + " "
			path = env.Theme.Render(theme.Suggestion, path)
		}
		body = append(body, "  "+kit.RightAlign(marker+path+badge(env, file), right, max(w-4, 10)))
	}
	if more && end < len(fs) {
		body = append(body, moreFiles(env, false, len(fs)-end))
	}
	return f.Render(env, body, w, h)
}

func (d *Dialog) detailBody(env dialogs.Env, w, h int, f dialogs.Frame) []string {
	file := d.file()
	head := []string{kit.Title(env, truncLeft(kit.Clean(file.Path), max(w-4, 4)))}
	sub := counts(env, *file) + badge(env, *file)
	if strings.TrimSpace(sub) != "" {
		head = append(head, "  "+strings.TrimSpace(sub))
	}
	head = append(head, "")
	var lines []string
	switch {
	case file.Err != "":
		lines = []string{"  " + env.Theme.Render(theme.Error, kit.Clean(file.Err))}
	case !file.Loaded:
		lines = []string{"  " + kit.Dim(env, "Loading diff"+env.Glyphs.Ellipsis)}
	case file.Untracked && strings.TrimSpace(file.Diff) == "":
		// Claude Code 2.1.337's detail texts.
		lines = []string{"  New file not yet staged.", "  " + kit.Dim(env, "Run `git add :/"+kit.Clean(file.Path)+"` to see line counts.")}
	case file.Binary:
		lines = []string{"  Binary file - cannot display diff"}
	case strings.TrimSpace(file.Diff) == "":
		lines = []string{"  No diff content"}
	default:
		lines = Render(env, file.Diff, w-2)
		if file.Truncated {
			lines = append(lines, "  "+kit.Dim(env, "… diff truncated"))
		}
	}
	// Above the composer the panel can get very few rows.
	room := max(h-f.Height(len(head)), 0)
	d.room, d.n = room, len(lines)
	d.scroll = min(d.scroll, max(len(lines)-room, 0))
	end := max(min(d.scroll+room, len(lines)), d.scroll)
	body := append(head, lines[d.scroll:end]...)
	if end < len(lines) && room > 2 {
		body[len(body)-1] = kit.More(env, false, len(lines)-end+1, 2)
	}
	return body
}

// Render draws a unified diff with line numbers: removed lines carry the
// old number, added and context lines the new one. File headers are
// dropped; hunk headers become a dim separator.
func Render(env dialogs.Env, diff string, w int) []string {
	th := env.Theme
	type row struct {
		n    int
		kind byte
		text string
	}
	var rows []row
	oldN, newN, maxN := 0, 0, 0
	for _, l := range strings.Split(strings.TrimRight(diff, "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			o, n := hunkStarts(l)
			oldN, newN = o, n
			rows = append(rows, row{kind: '@', text: l})
		case strings.HasPrefix(l, "diff --git"), strings.HasPrefix(l, "index "), strings.HasPrefix(l, "--- "),
			strings.HasPrefix(l, "+++ "), strings.HasPrefix(l, "new file mode"), strings.HasPrefix(l, "deleted file mode"),
			strings.HasPrefix(l, "similarity index"), strings.HasPrefix(l, "old mode"), strings.HasPrefix(l, "new mode"):
		case strings.HasPrefix(l, "+"):
			rows = append(rows, row{newN, '+', l[1:]})
			newN++
		case strings.HasPrefix(l, "-"):
			rows = append(rows, row{oldN, '-', l[1:]})
			oldN++
		case strings.HasPrefix(l, `\`):
			rows = append(rows, row{kind: '\\', text: l})
		default:
			t := l
			if strings.HasPrefix(t, " ") {
				t = t[1:]
			}
			rows = append(rows, row{newN, ' ', t})
			oldN++
			newN++
		}
		maxN = max(maxN, oldN, newN)
	}
	digits := len(strconv.Itoa(max(maxN, 1)))
	var out []string
	for _, r := range rows {
		switch r.kind {
		case '@':
			out = append(out, "  "+th.Render(theme.Subtle, term.Truncate(kit.Clean(r.text), max(w-2, 4))))
			continue
		case '\\':
			out = append(out, "  "+th.Render(theme.Subtle, kit.Clean(r.text)))
			continue
		}
		num := fmt.Sprintf("%*d", digits, r.n)
		text := term.Sanitize(strings.ReplaceAll(r.text, "\t", "    "), term.Inline)
		lead := num + " " + string(r.kind) + " "
		line := term.Truncate(lead+text, max(w-2, 4))
		switch r.kind {
		case '+':
			line = th.Render(theme.DiffAddedBg, line+strings.Repeat(" ", max(w-2-term.Width(line), 0)))
		case '-':
			line = th.Render(theme.DiffRemovedBg, line+strings.Repeat(" ", max(w-2-term.Width(line), 0)))
		default:
			line = th.Render(theme.DiffContext, line)
		}
		out = append(out, "  "+line)
	}
	return out
}

// hunkStarts parses "@@ -a,b +c,d @@".
func hunkStarts(h string) (int, int) {
	var o, n int
	f := strings.Fields(h)
	for _, p := range f {
		switch {
		case strings.HasPrefix(p, "-") && o == 0:
			o, _ = strconv.Atoi(strings.SplitN(p[1:], ",", 2)[0])
		case strings.HasPrefix(p, "+") && n == 0:
			n, _ = strconv.Atoi(strings.SplitN(p[1:], ",", 2)[0])
		}
	}
	return o, n
}

// moreFiles is Claude Code's scroll row: " ↑ N more files".
func moreFiles(env dialogs.Env, up bool, n int) string {
	g := env.Glyphs.Down
	if up {
		g = env.Glyphs.Up
	}
	return "   " + kit.Dim(env, g+" "+strings.Replace(kit.Plural(n, "file"), " ", " more ", 1))
}

// truncLeft keeps the end of a path: "…/pkg/file.go".
func truncLeft(s string, w int) string {
	if term.Width(s) <= w || w < 2 {
		return s
	}
	r := []rune(s)
	for i := range r {
		if t := "…" + string(r[i:]); term.Width(t) <= w {
			return t
		}
	}
	return "…"
}

// Count counts the added and removed lines of a unified diff.
func Count(diff string) (added, removed int) {
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			removed++
		}
	}
	return
}
