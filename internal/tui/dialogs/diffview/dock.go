package diffview

import (
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Segment is a piece of a highlighted line.
type Segment struct {
	Text string
	Spec theme.Spec
}

// HighlightHunk colours the lines of one hunk of the file named file,
// or reports false while they are being highlighted off the render path
// (the rows are then drawn plain). The app sets it to the transcript's
// highlighter (feature packages do not import each other); the default
// leaves the lines plain.
var HighlightHunk = func(lines []string, file string, th *theme.Theme) ([][]Segment, bool) {
	return nil, false
}

// HighlightGen counts the hunks highlighted so far: a file drawn while
// its hunks waited is drawn again once it changes.
var HighlightGen = func() uint64 { return 0 }

// The side diff panel (REND-20), as Claude Code 2.1.339 draws /diff: a
// dock right of the conversation, a `│` divider between them, as tall
// as everything above the composer's rule. The composer and the footer
// keep the terminal's width.
//
//	│                                                                ✕
//	│3 files changed +3 -4                            /diff to close
//	│uncommitted (vs HEAD)
//	│
//	│main.go                                                     +3 -1
//	│new.txt
//	│util.go                                                        -3
//	│
//	│─────────────────────────────────────────────────────────────────
//	│main.go                                                   [ ask ]
//	│─────────────────────────────────────────────────────────────────
//	│  5  // Keep returns the name.
//	│  7 -  if name == "" {
//
// The dock stands on its own background (235 on the dark theme) with
// one blank column at its right edge.

// Claude Code's sizes of the dock.
const (
	// DockMinWidth is the narrowest terminal that shows the dock.
	DockMinWidth = 110
	// DockAutoWidth is the narrowest terminal that opens the dock by
	// itself when the session first changes a file.
	DockAutoWidth = 144
	dockMaxWidth  = 90
	dockMinChat   = 70
	// dockListRows is the window of the file list.
	dockListRows = 8
	// dockFileRows caps the rows of one file's diff.
	dockFileRows = 400
	// dockMaxFiles caps the files drawn with their diff; DockFileCap is
	// the count above which no per-file diff is shown at all.
	dockMaxFiles = 50
	DockFileCap  = 500
	// DockListStep is how far ctrl+↑/↓ move the file list.
	DockListStep = 3
)

// DockWidth is the dock's width with its divider in a terminal of w
// columns: 45% of it, at most 90, leaving the conversation 70 (0 under
// 110 columns, where the dock is hidden).
func DockWidth(w int) int {
	if w < DockMinWidth {
		return 0
	}
	return max(min(dockMaxWidth, w*45/100, w-dockMinChat), 0)
}

// Dock modes, in the order app:cycleDiffBase (ctrl+x b) walks them.
const (
	ModeSession     = "session"
	ModeUncommitted = "uncommitted"
	ModeBranch      = "branch"
)

// NextMode is the mode after m.
func NextMode(m string) string {
	switch m {
	case ModeSession:
		return ModeUncommitted
	case ModeUncommitted:
		return ModeBranch
	}
	return ModeSession
}

// Dock is the side panel's content.
type Dock struct {
	Mode string
	// Loading: the mode's diff is on its way (the mode line reads
	// "branch diff…").
	Loading bool
	// Base is the branch a branch diff compares with ("" = none).
	Base string
	// Err is why the diff could not be read.
	Err string
	// NoCommits: the repository has no commit yet.
	NoCommits bool
	Files     []File
	// ListOff is the first row of the file list's window; BodyOff the
	// first row of the files' diffs.
	ListOff, BodyOff int
	// Asked is the path whose [ ask ] was pressed last.
	Asked string
	// Repos are the session's repositories and Repo the one shown:
	// with more than one, a row of tabs stands under the first row
	// (Claude Code 2.1.352).
	Repos []Repo
	Repo  int

	// tabs are the tab labels of the last view (mouse).
	tabs []tabBox

	// asks are the [ ask ] buttons of the last view: row and path.
	asks map[int]string
	// closeRow and bodyRows describe the last view (mouse).
	bodyRows, bodyH int
	// rowsCache keeps each file's drawn diff: a frame does not draw
	// 2,000 diff lines again. A file drawn before its colours came is
	// drawn again when HighlightGen moves.
	rowsCache map[string]fileRowsEntry
}

// Repo is one repository of the session: where its diff is read and the
// name of its folder, the tab's label.
type Repo struct {
	Path string
	Name string
}

// tabBox is where a tab was drawn: its row and its columns in the dock.
type tabBox struct{ row, from, to, repo int }

// tabRows are the rows of tabs, one tab per repository (none with a
// single repository). Claude Code 2.1.353 (live at 120 columns,
// captures cc-2.1.353/diff-tabs): each tab is its name between two
// spaces, the shown one bold in reverse video; one space separates two
// tabs; a tab that does not fit in what is left of the row starts the
// next row, and a name wider than a row is cut at its end with "…"
// (2.1.352 kept one row and cut the names' starts, so that long names
// with the same end looked the same).
func (d *Dock) tabRows(first, cw int) [][]dockSeg {
	d.tabs = nil
	if len(d.Repos) < 2 {
		return nil
	}
	var rows [][]dockSeg
	var row []dockSeg
	used := 0
	for i, r := range d.Repos {
		label := " " + term.Truncate(kit.Clean(r.Name), max(cw-2, 1)) + " "
		lw := term.Width(label)
		if len(row) > 0 && used+1+lw > cw {
			rows, row, used = append(rows, row), nil, 0
		}
		if len(row) > 0 {
			row = append(row, dockSeg{text: " "})
			used++
		}
		sp := theme.Spec{}
		if i == d.Repo {
			sp = theme.Spec{Bold: true, Reverse: true}
		}
		d.tabs = append(d.tabs, tabBox{row: first + len(rows), from: used, to: used + lw, repo: i})
		row = append(row, dockSeg{label, sp})
		used += lw
	}
	return append(rows, row)
}

// TabAt returns the repository whose tab is at column x (from the
// dock's divider) of row y of the last view.
func (d *Dock) TabAt(x, y int) (int, bool) {
	for _, t := range d.tabs {
		if t.row == y && x-1 >= t.from && x-1 < t.to {
			return t.repo, true
		}
	}
	return 0, false
}

// fileRowsEntry is a file's drawn diff and what it was drawn from.
type fileRowsEntry struct {
	diff     string
	cw       int
	th       *theme.Theme
	gen      uint64
	noSyntax bool
	ready    bool
	hlGen    uint64
	rows     [][]dockSeg
}

// dockSeg is a piece of a dock row.
type dockSeg struct {
	text string
	sp   theme.Spec
}

// dockRow renders segs over the dock's background, padded to w.
func dockRow(th *theme.Theme, segs []dockSeg, w int) string {
	bg := th.Spec(theme.DiffPanelBg)
	var b strings.Builder
	used := 0
	for _, s := range segs {
		if used >= w {
			break
		}
		t := s.text
		if tw := term.Width(t); used+tw > w {
			t = term.Truncate(t, w-used)
		}
		if t == "" {
			continue
		}
		used += term.Width(t)
		sp := s.sp
		if sp.BG == nil {
			sp.BG = bg.BG
		}
		b.WriteString(sp.Render(t))
	}
	if used < w {
		b.WriteString(bg.Render(strings.Repeat(" ", w-used)))
	}
	return b.String()
}

// spread puts left at the row's start and right at its end.
func spread(left, right []dockSeg, w int) []dockSeg {
	lw, rw := 0, 0
	for _, s := range left {
		lw += term.Width(s.text)
	}
	for _, s := range right {
		rw += term.Width(s.text)
	}
	gap := w - lw - rw
	if gap < 1 {
		// The left part gives way.
		var out []dockSeg
		room := max(w-rw-1, 0)
		for _, s := range left {
			if room <= 0 {
				break
			}
			t := term.Truncate(s.text, room)
			room -= term.Width(t)
			out = append(out, dockSeg{t, s.sp})
		}
		lw = 0
		for _, s := range out {
			lw += term.Width(s.text)
		}
		left, gap = out, max(w-lw-rw, 0)
	}
	out := append(append([]dockSeg{}, left...), dockSeg{text: strings.Repeat(" ", gap)})
	return append(out, right...)
}

// totals sums the files' line counts.
func (d *Dock) totals() (added, removed int) {
	for _, f := range d.Files {
		added += f.Added
		removed += f.Removed
	}
	return
}

// countSegs is "+3 -1" in the added and removed colours (a zero part is
// left out).
func countSegs(th *theme.Theme, added, removed int) []dockSeg {
	var out []dockSeg
	if added > 0 {
		out = append(out, dockSeg{"+" + strconv.Itoa(added), th.Spec(theme.DiffAddedMarker)})
	}
	if removed > 0 {
		if len(out) > 0 {
			out = append(out, dockSeg{text: " "})
		}
		out = append(out, dockSeg{"-" + strconv.Itoa(removed), th.Spec(theme.DiffRemovedMarker)})
	}
	return out
}

// modeLine is the dim line under the header ("" for this session's
// changes, the default).
func (d *Dock) modeLine(env dialogs.Env) string {
	e := env.Glyphs.Ellipsis
	switch d.Mode {
	case ModeUncommitted:
		if d.Loading {
			return "uncommitted diff" + e
		}
		return "uncommitted (vs HEAD)"
	case ModeBranch:
		switch {
		case d.Loading:
			return "branch diff" + e
		case d.Base == "":
			return "vs HEAD (no base branch)"
		}
		return "branch vs " + kit.Clean(d.Base)
	}
	if d.Loading {
		return "this session" + e
	}
	return ""
}

// empty is the centred text of a dock without files (title, detail).
func (d *Dock) empty() (string, string) {
	switch {
	case d.Err != "":
		return "Diff unavailable", "Couldn't read the git diff (" + kit.Clean(d.Err) + ") — it will retry on the next change"
	case d.NoCommits && len(d.Files) == 0:
		return "No commits yet", "Nothing to diff against until the repo's first commit"
	case len(d.Files) > DockFileCap:
		return "Too many changed files to show diff", "Per-file diff is skipped above " + strconv.Itoa(DockFileCap) + " files"
	case len(d.Files) > 0:
		return "", ""
	case d.Mode == ModeUncommitted:
		return "No uncommitted changes", ""
	case d.Mode == ModeBranch && d.Base != "":
		return "No changes vs " + kit.Clean(d.Base), ""
	case d.Mode == ModeBranch:
		return "No uncommitted changes", ""
	}
	if len(d.Repos) > 1 {
		// Claude Code 2.1.352, under the title when there are tabs.
		return "No changes this session", "Pick another repository"
	}
	return "No changes this session", ""
}

// ScrollList moves the file list's window by delta rows.
func (d *Dock) ScrollList(delta int) {
	d.ListOff = min(max(d.ListOff+delta, 0), max(len(d.Files)-dockListRows, 0))
}

// ScrollBody moves the diffs by delta rows.
func (d *Dock) ScrollBody(delta int) {
	d.BodyOff = min(max(d.BodyOff+delta, 0), max(d.bodyRows-d.bodyH, 0))
}

// AskAt returns the file whose [ ask ] button is on row y of the last
// view, at column x of the dock (w is the dock's width).
func (d *Dock) AskAt(x, y, w int) (File, bool) {
	path, ok := d.asks[y]
	if !ok || x < w-1-len("[ ask ]")-1 {
		return File{}, false
	}
	for _, f := range d.Files {
		if f.Path == path {
			return f, true
		}
	}
	return File{}, false
}

// CloseAt reports a click on the ✕ of the first row.
func (d *Dock) CloseAt(x, y, w int) bool { return y == 0 && x >= w-3 }

// View draws the dock w columns wide (divider included) and h rows tall.
func (d *Dock) View(env dialogs.Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	cw := max(w-2, 1) // the divider and the blank column at the edge
	sub := th.Spec(theme.Subtle)
	bold := theme.Spec{Bold: true}
	d.asks = map[int]string{}
	var rows [][]dockSeg

	rows = append(rows, spread(nil, []dockSeg{{g.Close, sub}}, cw))
	rows = append(rows, d.tabRows(len(rows), cw)...)
	title, detail := d.empty()
	if title != "" && !d.Loading {
		rows = append(rows, spread(nil, []dockSeg{{"/diff to close", sub}, {text: "  "}}, cw))
		if ml := d.modeLine(env); ml != "" {
			rows = append(rows, []dockSeg{{ml, sub}})
		}
		// The message stands in the middle of the dock.
		var msg [][]dockSeg
		centre := func(text string, sp theme.Spec) {
			for _, l := range term.Wrap(text, max(cw-4, 10)) {
				pad := max((cw-term.Width(l))/2, 0)
				msg = append(msg, []dockSeg{{text: strings.Repeat(" ", pad)}, {l, sp}})
			}
		}
		centre(title, bold)
		if detail != "" {
			centre(detail, sub)
		}
		for len(rows) < (h-len(msg))/2 {
			rows = append(rows, nil)
		}
		rows = append(rows, msg...)
		return d.finish(th, g, rows, w, h)
	}

	noun := "files"
	if len(d.Files) == 1 {
		noun = "file"
	}
	head := []dockSeg{{strconv.Itoa(len(d.Files)) + " " + noun, bold}, {text: " changed"}}
	if a, r := d.totals(); a+r > 0 {
		head = append(head, dockSeg{text: " "})
		head = append(head, countSegs(th, a, r)...)
	}
	rows = append(rows, spread(head, []dockSeg{{"/diff to close", sub}, {text: "  "}}, cw))
	if ml := d.modeLine(env); ml != "" {
		rows = append(rows, []dockSeg{{ml, sub}})
	}
	rows = append(rows, nil)

	// The file list: a window of eight rows.
	d.ListOff = min(max(d.ListOff, 0), max(len(d.Files)-dockListRows, 0))
	if d.ListOff > 0 {
		rows = append(rows, []dockSeg{{g.Up + " " + strconv.Itoa(d.ListOff) + " more above", sub}})
	}
	end := min(d.ListOff+dockListRows, len(d.Files))
	for _, f := range d.Files[d.ListOff:end] {
		rows = append(rows, spread([]dockSeg{{kit.Clean(f.Path), sub}}, countSegs(th, f.Added, f.Removed), cw))
	}
	if rest := len(d.Files) - end; rest > 0 {
		keys := ""
		if env.Keys != nil {
			if ks := env.Keys.KeysFor(keymap.Global, keymap.AppDiffFileListDown); len(ks) > 0 {
				keys = " (" + strings.NewReplacer("down", g.Down, "up", g.Up).Replace(keymap.FormatKeys(ks[0])) + " to scroll)"
			}
		}
		rows = append(rows, []dockSeg{{g.Down + " " + strconv.Itoa(rest) + " more below" + keys, sub}})
	}
	rows = append(rows, nil)
	fixed := len(rows)

	// The files, each under its heading.
	var body [][]dockSeg
	askRows := map[int]string{}
	rule := []dockSeg{{strings.Repeat(g.Rule, cw), sub}}
	for i, f := range d.Files {
		if i >= dockMaxFiles {
			body = append(body, []dockSeg{{strconv.Itoa(len(d.Files)-i) + " not shown", sub}})
			break
		}
		name := []dockSeg{{kit.Clean(f.Path), bold}}
		switch {
		case f.Untracked:
			name = append(name, dockSeg{" (untracked)", sub})
		case f.Truncated:
			name = append(name, dockSeg{" (truncated)", sub})
		}
		btn := "[ ask ]"
		if d.Asked == f.Path {
			btn = "asked " + g.Check
		}
		body = append(body, rule)
		askRows[len(body)] = f.Path
		body = append(body, spread(name, []dockSeg{{btn, bold}}, cw), rule)
		body = append(body, d.fileRows(env, f, cw)...)
		body = append(body, nil)
	}
	d.bodyRows, d.bodyH = len(body), max(h-fixed, 0)
	d.BodyOff = min(max(d.BodyOff, 0), max(d.bodyRows-d.bodyH, 0))
	for i, r := range body {
		if i < d.BodyOff {
			continue
		}
		if path, ok := askRows[i]; ok {
			d.asks[fixed+i-d.BodyOff] = path
		}
		rows = append(rows, r)
	}
	return d.finish(th, g, rows, w, h)
}

// finish pads the rows to h and puts the divider before each.
func (d *Dock) finish(th *theme.Theme, g *term.GlyphSet, rows [][]dockSeg, w, h int) []string {
	cw := max(w-2, 1)
	bg := th.Spec(theme.DiffPanelBg)
	div := th.Spec(theme.Rule)
	div.BG = bg.BG
	out := make([]string, 0, h)
	for i := 0; i < h; i++ {
		var r []dockSeg
		if i < len(rows) {
			r = rows[i]
		}
		out = append(out, div.Render(g.Bar)+dockRow(th, r, cw)+bg.Render(" "))
	}
	return out
}

// fileRows are one file's rows under its heading: its hunks, or the
// note that stands for them.
func (d *Dock) fileRows(env dialogs.Env, f File, cw int) [][]dockSeg {
	th, g := env.Theme, env.Glyphs
	note := theme.Spec{Italic: true}.Merge(th.Spec(theme.Subtle))
	one := func(lines ...string) [][]dockSeg {
		var out [][]dockSeg
		for _, l := range lines {
			for _, wl := range term.Wrap(l, cw) {
				out = append(out, []dockSeg{{wl, note}})
			}
		}
		return out
	}
	switch {
	case f.Untracked:
		return one("New file not yet staged.", "Run `git add :/"+kit.Clean(f.Path)+"` to see line counts.")
	case f.Binary:
		return one("Binary file - cannot display diff")
	case f.Err != "":
		return one("Diff unavailable")
	case !f.Loaded:
		return one("Loading diff" + g.Ellipsis)
	case f.Truncated && f.Diff == "":
		return one("Large file - diff exceeds 1 MB limit")
	case strings.TrimSpace(f.Diff) == "":
		return one("No diff content")
	}
	hlGen := HighlightGen()
	if e, ok := d.rowsCache[f.Path]; ok && e.diff == f.Diff && e.cw == cw && e.th == th && e.gen == th.Gen() && e.noSyntax == env.NoSyntax && (e.ready || e.hlGen == hlGen) {
		return e.rows
	}
	out, ready := hunkRows(th, f.Diff, f.Path, cw, env.NoSyntax)
	if len(out) > dockFileRows {
		out = append(out[:dockFileRows:dockFileRows], one(g.Ellipsis+" diff truncated (exceeded "+strconv.Itoa(dockFileRows)+" line limit)")...)
	}
	if d.rowsCache == nil || len(d.rowsCache) > 2*dockMaxFiles {
		d.rowsCache = map[string]fileRowsEntry{}
	}
	d.rowsCache[f.Path] = fileRowsEntry{f.Diff, cw, th, th.Gen(), env.NoSyntax, ready, hlGen, out}
	return out
}

// hunkRows draws a unified diff as the dock's numbered rows: the number
// in three cells, a blank, the mark, then the code. Context and added
// lines are syntax-highlighted by the file's language; an added line
// stands on the added band and a removed line, plain, on the removed
// band, both as wide as the dock. A blank row parts two hunks. ready is
// false while a hunk waits for its colours.
func hunkRows(th *theme.Theme, diff, file string, cw int, noSyntax bool) (out [][]dockSeg, ready bool) {
	ready = true
	addBand, addMark := th.Spec(theme.DiffAddedBg), th.Spec(theme.DiffAddedMarker)
	delBand, delMark := th.Spec(theme.DiffRemovedBg), th.Spec(theme.DiffRemovedMarker)
	strong := th.Spec(theme.TextStrong)
	type line struct {
		kind byte
		text string
	}
	var hunks [][]line
	var starts [][2]int
	for _, l := range strings.Split(strings.TrimRight(diff, "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			o, n := hunkStarts(l)
			hunks, starts = append(hunks, nil), append(starts, [2]int{o, n})
			continue
		case len(hunks) == 0, strings.HasPrefix(l, `\`):
			continue // the file header, "\ No newline at end of file"
		}
		kind, t := byte(' '), l
		if l != "" {
			kind, t = l[0], l[1:]
		}
		t = term.Sanitize(strings.ReplaceAll(t, "\t", "  "), term.Inline)
		hunks[len(hunks)-1] = append(hunks[len(hunks)-1], line{kind, t})
	}
	for hi, h := range hunks {
		if hi > 0 {
			out = append(out, nil)
		}
		oldN, newN := starts[hi][0], starts[hi][1]
		// The added and context lines are highlighted as one hunk, off
		// the render path; plain until ready.
		var code []string
		for _, l := range h {
			if l.kind != '-' {
				code = append(code, l.text)
			}
		}
		var hl [][]Segment
		if !noSyntax && file != "" && len(code) > 0 {
			var ok bool
			if hl, ok = HighlightHunk(code, file, th); !ok {
				ready = false
			}
		}
		ci := 0
		segsOf := func(t string) []Segment {
			defer func() { ci++ }()
			if ci < len(hl) {
				return hl[ci]
			}
			return []Segment{{Text: t}}
		}
		for _, l := range h {
			switch l.kind {
			case '+':
				row := []dockSeg{{term.PadLeft(strconv.Itoa(newN), 3) + " +", addMark.Merge(addBand)}}
				for _, s := range segsOf(l.text) {
					row = append(row, dockSeg{s.Text, s.Spec.Merge(addBand)})
				}
				out = append(out, band(row, addBand, cw))
				newN++
			case '-':
				row := []dockSeg{{term.PadLeft(strconv.Itoa(oldN), 3) + " -", delMark.Merge(delBand)}, {l.text, strong.Merge(delBand)}}
				out = append(out, band(row, delBand, cw))
				oldN++
			default:
				row := []dockSeg{{term.PadLeft(strconv.Itoa(newN), 3) + " ", strong}, {text: " "}}
				for _, s := range segsOf(l.text) {
					row = append(row, dockSeg{s.Text, s.Spec})
				}
				out = append(out, row)
				oldN++
				newN++
			}
		}
	}
	return out, ready
}

// band pads a row to cw on its band.
func band(row []dockSeg, sp theme.Spec, cw int) []dockSeg {
	used := 0
	for _, s := range row {
		used += term.Width(s.text)
	}
	if used < cw {
		row = append(row, dockSeg{strings.Repeat(" ", cw-used), theme.Spec{BG: sp.BG}})
	}
	return row
}

// SplitFiles cuts a multi-file unified diff into its files' patches by
// their new path ("diff --git a/x b/y" names y).
func SplitFiles(diff string) map[string]string {
	out := map[string]string{}
	var path string
	var cur []string
	flush := func() {
		if path != "" {
			out[path] = strings.Join(cur, "\n") + "\n"
		}
		path, cur = "", nil
	}
	for _, l := range strings.Split(diff, "\n") {
		if strings.HasPrefix(l, "diff --git ") {
			flush()
			if i := strings.LastIndex(l, " b/"); i >= 0 {
				path = l[i+3:]
			}
		}
		if path != "" {
			cur = append(cur, l)
		}
	}
	flush()
	return out
}
