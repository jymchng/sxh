// Package memory is the /memory dialog (requirements CMD-35, MEM-11) as
// Claude Code 2.1.337 draws it: "Memory", the Auto-memory toggle, then
// the instruction files ("Project instructions  Checked in at
// ./AGENTS.md", "User instructions  Saved in ~/.sxh/AGENTS.md", other
// files by path, imports as "L <file>  @-imported"), "Open auto-memory
// folder", and a Learn more link. Enter opens the file in the editor and
// closes the dialog; Space toggles Auto-memory.
//
// The dialog never calls the daemon and never touches the filesystem: it
// returns the intents Open, SetAutoMemory and Refresh. Data:
// instructions.list and memory.list (docs/protocol/workspace.md,
// docs/protocol/memory.md).
package memory

import (
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/ccdlg"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "memory"

// Docs is where "Learn more" points.
const Docs = "https://github.com/jymchng/sxh/blob/main/docs/protocol/memory.md"

// File is one entry of instructions.list.
type File struct {
	Path       string   `json:"path"`
	Scope      string   `json:"scope"`
	Bytes      int64    `json:"bytes"`
	Loaded     bool     `json:"loaded"`
	ImportedBy string   `json:"imported_by"`
	Globs      []string `json:"globs"`
	OnDemand   bool     `json:"on_demand"`
	Truncated  bool     `json:"truncated"`
}

// Diagnostic is an instruction file sxh-daemon skipped or cut.
type Diagnostic struct {
	Path       string `json:"path"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	ImportedBy string `json:"imported_by"`
}

// Instructions is the instructions.list result.
type Instructions struct {
	Files       []File       `json:"files"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	TotalBytes  int64        `json:"total_bytes"`
	// BudgetBytes is the cap on TotalBytes (0 = an older sxhd).
	BudgetBytes  int64  `json:"budget_bytes"`
	BudgetSource string `json:"budget_source"`
}

// Entry is one memory file of memory.list.
type Entry struct {
	Scope      string    `json:"scope"`
	Path       string    `json:"path"`
	Bytes      int64     `json:"bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// List is the memory.list result.
type List struct {
	Entries   []Entry           `json:"entries"`
	Roots     map[string]string `json:"roots"`
	IndexFile string            `json:"index_file"`
}

// AbsPath is the daemon-host path of a memory file ("" when sxh-daemon did
// not report the scope's root).
func (l *List) AbsPath(scope, p string) string {
	root := l.Roots[scope]
	if root == "" {
		return ""
	}
	return strings.TrimRight(root, "/") + "/" + p
}

// Data is what the dialog shows.
type Data struct {
	Instructions *Instructions
	Memory       *List
	// Workspace and Home shorten displayed paths; Git says the workspace
	// is a git repository ("Checked in at").
	Workspace, Home string
	Git             bool
	// AutoMemory is the autoMemoryEnabled setting; AutoMemoryOff, when
	// set, says why the toggle cannot change (memory disabled in
	// sxh-daemon, no settings support).
	AutoMemory    bool
	AutoMemoryOff string
	// Background marks a background session: Auto-memory cannot be
	// turned on there (Claude Code 2.1.346, live: captures
	// cc-2.1.346/memory-bg); turning it off still works.
	Background bool
	// Loading draws "Loading memory files…" until the lists arrive.
	Loading bool
	// LastPath is the file opened last from /memory in this session:
	// the file list starts on it (Claude Code's memorySelectorLastPath).
	LastPath string
}

// Refresh asks the app to read the lists again.
type Refresh struct{}

// Open asks the app to open a file (or folder) in the editor and close
// the dialog; Shown is the path as the record says it.
type Open struct {
	Path, Shown string
	Dir         bool // a folder (the auto-memory folder)
}

// SetAutoMemory asks the app to save autoMemoryEnabled.
type SetAutoMemory struct{ On bool }

const autoKey = "toggle:auto-memory"

// Row is one file row.
type Row struct {
	Path, Label, Description string
	Dir                      bool
}

// UserFile and ProjectFile are where the user's and the project's main
// instruction files live (Claude Code's ~/.claude/CLAUDE.md and
// ./CLAUDE.md; sxh's /init writes AGENTS.md).
func UserFile(home string) string { return filepath.Join(home, ".sxh", "AGENTS.md") }

// ProjectFile is the project's main instruction file.
func ProjectFile(ws string) string { return filepath.Join(ws, "AGENTS.md") }

// Dialog is the /memory pane, drawn as Claude Code 2.1.341 draws it
// (live capture 2026-12-11): the bold title, the toggle list, the file
// list, the dim Learn more link and the key hints. The two lists keep
// their own selection: the focused one marks it with the pointer and
// the label in the suggestion colour, the other with a dim pointer.
// Focus starts on the file list, at the file opened last in this
// session (Data.LastPath) or the first; Up from the first file goes to
// the toggles, Down from the last toggle back to the files, and the
// file list wraps.
type Dialog struct {
	data      Data
	toggles   bool // the toggle list has focus
	tog, file int  // each list's selection
	flash     string
	flashTok  theme.Token
	placed    bool
}

// New builds the dialog.
func New(data Data) *Dialog {
	d := &Dialog{data: data}
	d.place()
	return d
}

// place puts the file selection on the remembered file.
func (d *Dialog) place() {
	if d.placed || d.data.Loading {
		return
	}
	d.placed = true
	for i, r := range d.Files() {
		if r.Path == d.data.LastPath {
			d.file = i
		}
	}
}

func (d *Dialog) ID() string                   { return ID }
func (d *Dialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Dialog) Modal() bool                  { return true }
func (d *Dialog) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }

// Sync does nothing: the app refreshes the data on memory.updated.
func (d *Dialog) Sync(dialogs.Env, state.Change) tea.Cmd { return nil }

// Flash shows a line above the hints until the next key (a failed save).
func (d *Dialog) Flash(text string, tok theme.Token) { d.flash, d.flashTok = text, tok }

// Current returns the focused row's key: autoKey or "f:<path>".
func (d *Dialog) Current(dialogs.Env) string {
	if d.data.Loading {
		return ""
	}
	if d.toggles {
		return autoKey
	}
	files := d.Files()
	if d.file < 0 || d.file >= len(files) {
		return ""
	}
	return "f:" + files[d.file].Path
}

// Set replaces the data.
func (d *Dialog) Set(data Data) {
	d.data = data
	if n := len(d.Files()); d.file >= n {
		d.file = max(n-1, 0)
	}
	d.place()
}

// AutoMemory updates the toggle after a save.
func (d *Dialog) AutoMemory(on bool) { d.data.AutoMemory = on }

// show is a path as Claude Code shows it: "./x" inside the workspace,
// "~/x" under home, else absolute.
func (d *Dialog) show(p string) string {
	if ws := d.data.Workspace; ws != "" {
		if rel, err := filepath.Rel(ws, p); err == nil && !strings.HasPrefix(rel, "..") {
			return "./" + filepath.ToSlash(rel)
		}
	}
	return term.HomeRel(p, d.data.Home)
}

// Show is the shown form of a path.
func (d *Dialog) Show(p string) string { return d.show(p) }

// Files lists the file rows in Claude Code's order: the loaded files
// (imports under their parent), then the user and project files when
// they do not exist yet, then the auto-memory folder.
func (d *Dialog) Files() []Row {
	user, project := UserFile(d.data.Home), ProjectFile(d.data.Workspace)
	var files []File
	if d.data.Instructions != nil {
		for _, f := range d.data.Instructions.Files {
			if f.Loaded || f.ImportedBy != "" {
				files = append(files, f)
			}
		}
	}
	hasUser, hasProject := false, false
	for _, f := range files {
		hasUser = hasUser || f.Path == user
		hasProject = hasProject || f.Path == project
	}
	if !hasUser && d.data.Home != "" {
		files = append(files, File{Path: user, Scope: "user"})
	}
	if !hasProject && d.data.Workspace != "" {
		files = append(files, File{Path: project, Scope: "project"})
	}
	depth := map[string]int{}
	var out []Row
	for _, f := range files {
		dep := 0
		if f.ImportedBy != "" {
			dep = depth[f.ImportedBy] + 1
		}
		depth[f.Path] = dep
		r := Row{Path: f.Path}
		switch {
		case f.Path == user && f.Scope == "user":
			r.Label = "User instructions"
		case f.Path == project && dep == 0:
			r.Label = "Project instructions"
		case dep > 0:
			r.Label = strings.Repeat("· ", dep-1) + "L " + d.show(f.Path)
		default:
			r.Label = d.show(f.Path)
		}
		switch {
		case f.Scope == "user" || f.Scope == "user_rule":
			r.Description = "Saved in " + term.HomeRel(user, d.data.Home)
			if f.Path != user {
				r.Description = "Saved in " + term.HomeRel(f.Path, d.data.Home)
			}
		case r.Label == "Project instructions":
			if d.data.Git {
				r.Description = "Checked in at ./AGENTS.md"
			} else {
				r.Description = "Saved in ./AGENTS.md"
			}
		case f.ImportedBy != "":
			r.Description = "@-imported"
		}
		out = append(out, r)
	}
	if d.data.Memory != nil {
		if root := d.data.Memory.Roots["project"]; root != "" {
			out = append(out, Row{Path: root, Label: "Open auto-memory folder", Dir: true})
		}
	}
	return out
}

// toggleState is the Auto-memory row's value and its dim note.
func (d *Dialog) toggleState() (string, string) {
	state := "off"
	if d.data.AutoMemory {
		state = "on"
	}
	return state, d.data.AutoMemoryOff
}

// metaMax is the longest description Claude Code puts beside a file
// (gn); a longer one goes on its own line under the label.
const metaMax = 30

// LockedNote is the line under the Auto-memory row of a background
// session while the setting is off (Claude Code's, with sxh for Claude
// Code).
const LockedNote = "off · can't be turned on here; use a session started outside sxh"

// locked reports the Auto-memory row of a background session with the
// setting off: it cannot be turned on there.
func (d *Dialog) locked() bool {
	return d.data.Background && !d.data.AutoMemory && d.data.AutoMemoryOff == ""
}

func (d *Dialog) hint() string {
	switch {
	case d.data.Loading:
		return "esc to close"
	case d.toggles && d.locked():
		return "↑/↓ to navigate · esc to close"
	case d.toggles:
		return "↑/↓ to navigate · space to toggle · esc to close"
	}
	return "↑/↓ to navigate · enter to select · esc to close"
}

// choose acts on the focused row.
func (d *Dialog) choose(toggle bool) tea.Cmd {
	if d.data.Loading {
		return nil
	}
	if d.toggles {
		if d.data.AutoMemoryOff != "" || d.locked() {
			return nil
		}
		on := !d.data.AutoMemory
		return func() tea.Msg { return SetAutoMemory{On: on} }
	}
	files := d.Files()
	if toggle || d.file >= len(files) {
		return nil
	}
	r := files[d.file]
	o := Open{Path: r.Path, Shown: d.show(r.Path), Dir: r.Dir}
	return func() tea.Msg { return o }
}

// HandleAction: ↑/↓ move between and within the lists; Enter selects
// (opens a file, toggles Auto-memory); Esc closes ("Closed memory").
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	d.flash = ""
	n := len(d.Files())
	switch a {
	case keymap.SelectAccept:
		return true, d.choose(false)
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "")
	case keymap.SelectPrev:
		switch {
		case d.data.Loading || d.toggles:
		case d.file == 0:
			d.toggles = true
		default:
			d.file--
		}
		return true, nil
	case keymap.SelectNext:
		switch {
		case d.data.Loading:
		case d.toggles:
			d.toggles = false
		case n > 0:
			d.file = (d.file + 1) % n
		}
		return true, nil
	}
	return true, nil
}

// HandleKey: Space toggles Auto-memory.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	d.flash = ""
	if msg.String() == "space" {
		return true, d.choose(true)
	}
	return true, nil
}

func (d *Dialog) body(env dialogs.Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	out := []string{kit.Title(env, "Memory"), ""}
	if d.data.Loading {
		out = append(out, "  "+th.Render(theme.TextStrong, g.Spinner[4])+" Loading memory files"+g.Ellipsis, "")
	} else {
		state, note := d.toggleState()
		ptr, label, val := "  ", "Auto-memory", state
		switch {
		case d.toggles:
			ptr = th.Render(theme.Suggestion, g.Prompt) + " "
			label, val = th.Render(theme.Suggestion, label), th.Render(theme.Suggestion, val)
		default:
			ptr = th.Render(theme.Subtle, g.Prompt) + " "
		}
		if note != "" {
			val = th.Render(theme.Subtle, state)
		}
		row := "  " + ptr + label + "  " + val
		if note != "" {
			row += th.Render(theme.Subtle, " · "+kit.Clean(note))
		}
		out = append(out, term.Truncate(row, w))
		if d.locked() {
			out = append(out, "    "+th.Render(theme.Subtle, term.Truncate(LockedNote, max(w-4, 1))))
		}
		out = append(out, "")
		var items []ccdlg.Item
		for _, r := range d.Files() {
			it := ccdlg.Item{Label: r.Label}
			if desc := kit.Clean(r.Description); desc != "" {
				if term.Width(desc) <= metaMax {
					it.Meta = []string{desc}
				} else {
					it.Description = desc
				}
			}
			items = append(items, it)
		}
		out = append(out, ccdlg.List(env, items, ccdlg.ListCursor{Index: d.file, Focused: !d.toggles}, w, 2)...)
		out = append(out, "")
	}
	// Claude Code 2.1.351 (live, 30 and 40 columns): the link wraps at
	// the cell within the margins ("Learn more: https://code.c" /
	// "laude.com/docs/en/memory"), where 2.1.341 cut it.
	for _, part := range term.WrapHard("Learn more: "+Docs, max(w-4, 8)) {
		if env.Hyperlinks {
			if before, url, ok := strings.Cut(part, "Learn more: "); ok && before == "" {
				part = "Learn more: " + ansi.SetHyperlink(Docs) + url + ansi.ResetHyperlink()
			} else {
				part = ansi.SetHyperlink(Docs) + part + ansi.ResetHyperlink()
			}
		}
		out = append(out, "  "+th.Render(theme.Subtle, part))
	}
	if d.flash != "" {
		out = append(out, "", "  "+th.Render(d.flashTok, term.Truncate(kit.Clean(d.flash), max(w-2, 4))))
	}
	return out
}

// View draws the pane with its hints.
func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: d.hint()}
	return f.Render(env, d.body(env, w), w, h)
}

// Height is the natural height at width w.
func (d *Dialog) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: d.hint()}.Height(len(d.body(env, w)))
}
