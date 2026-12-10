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

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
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

// Dialog is the /memory pane.
type Dialog struct {
	*kit.Browser
	data Data
	env  dialogs.Env
}

// New builds the dialog.
func New(data Data) *Dialog {
	d := &Dialog{data: data}
	d.Browser = &kit.Browser{
		PaneID:  ID,
		Heading: func() string { return "Memory" },
		Rows:    d.rows,
		Notes:   func(env dialogs.Env, w int) []string { return []string{"  Learn more: " + Docs} },
		Detail:  func(dialogs.Env, int, string) (kit.Doc, bool) { return kit.Doc{}, false },
		Hint:    d.hint,
	}
	return d
}

// Set replaces the data.
func (d *Dialog) Set(data Data) { d.data = data }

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
			r.Label = strings.Repeat("  ", dep-1) + "L " + d.show(f.Path)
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

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	d.env = env
	state := "off"
	if d.data.AutoMemory {
		state = "on"
	}
	if d.data.AutoMemoryOff != "" {
		state += " · " + d.data.AutoMemoryOff
	}
	out := []kit.Row{{Key: autoKey, Text: "Auto-memory", Detail: state}, {Text: ""}}
	for _, r := range d.Files() {
		out = append(out, kit.Row{Key: "f:" + r.Path, Text: kit.Clean(r.Label), Detail: kit.Clean(r.Description)})
	}
	return out
}

func (d *Dialog) hint(w int, detail bool) string {
	if d.Current(d.env) == autoKey {
		return "↑/↓ to navigate · space to toggle · esc to close"
	}
	return "↑/↓ to navigate · enter to select · esc to close"
}

// choose acts on the focused row.
func (d *Dialog) choose(env dialogs.Env, toggle bool) tea.Cmd {
	key := d.Current(env)
	switch {
	case key == autoKey:
		if d.data.AutoMemoryOff != "" {
			return nil
		}
		on := !d.data.AutoMemory
		return func() tea.Msg { return SetAutoMemory{On: on} }
	case strings.HasPrefix(key, "f:") && !toggle:
		p := strings.TrimPrefix(key, "f:")
		o := Open{Path: p, Shown: d.show(p)}
		for _, r := range d.Files() {
			if r.Path == p {
				o.Dir = r.Dir
			}
		}
		return func() tea.Msg { return o }
	}
	return nil
}

// HandleAction: Enter selects (opens a file, toggles Auto-memory); Esc
// closes ("Closed memory").
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	d.env = env
	switch a {
	case keymap.SelectAccept:
		return true, d.choose(env, false)
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "")
	}
	return d.Browser.HandleAction(env, a, key)
}

// HandleKey: Space toggles Auto-memory.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	d.env = env
	if msg.String() == "space" {
		return true, d.choose(env, true)
	}
	return true, nil
}

// View remembers the env (the hint depends on the focused row).
func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	d.env = env
	return d.Browser.View(env, w, h)
}
