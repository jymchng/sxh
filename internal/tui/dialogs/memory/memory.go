// Package memory is the /memory dialog (requirements CMD-35, MEM-11 and
// the TUI viewer part of MEM-17; capture tui/memory/11): one tab with the
// instruction files sxh-daemon resolved for the session (scope, size, loaded or
// why not, import markers, on-demand globs, diagnostics) and one with the
// memory files, grouped by scope, whose content is read on demand.
//
// The dialog never calls the daemon and never touches the filesystem: it
// returns the intents Refresh, Get, Delete and Edit, and the app passes
// in which paths exist on this machine. Data: instructions.list,
// memory.list, memory.get, memory.delete (docs/protocol/workspace.md,
// docs/protocol/memory.md).
package memory

import (
	"path"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "memory"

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

// Content is the memory.get result. Scope and Path are filled in by the
// app from the request when the daemon leaves them out.
type Content struct {
	Scope      string    `json:"scope"`
	Path       string    `json:"path"`
	Content    string    `json:"content"`
	Bytes      int64     `json:"bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// Data is what the dialog shows. A nil Instructions or Memory leaves that
// tab out; the matching note says why (gate closed, memory disabled, the
// daemon's error).
type Data struct {
	Instructions     *Instructions
	InstructionsNote string
	Memory           *List
	MemoryNote       string
	// Workspace and Home shorten displayed paths.
	Workspace, Home string
	// Local holds the absolute paths that exist on this machine (the app
	// checks; views stay pure). Only those can be opened in $EDITOR.
	Local map[string]bool
}

// Refresh asks the app to read both lists again.
type Refresh struct{}

// Get asks the app for the content of a memory file (memory.get).
type Get struct{ Scope, Path string }

// Delete asks the app to delete a memory file (memory.delete); the user
// confirmed it.
type Delete struct{ Scope, Path string }

// Edit asks the app to open a file of this machine in $EDITOR.
type Edit struct{ Path string }

// Row key prefixes.
const (
	instrKey   = "i:"
	memKey     = "m:"
	confirmKey = "d:"
	diagKey    = "diag"
)

// Action values of the detail views.
const (
	actEdit    = "edit"
	actDelete  = "delete"
	actConfirm = "confirm"
	actKeep    = "keep"
)

const (
	tabInstructions = "Instructions"
	tabMemories     = "Memories"
)

// Dialog is the /memory pane.
type Dialog struct {
	*kit.Browser
	data    Data
	content map[string]Content // by memory row key
}

// New builds the dialog.
func New(data Data) *Dialog {
	d := &Dialog{content: map[string]Content{}}
	d.Browser = &kit.Browser{
		PaneID:  ID,
		Tabs:    &dialogs.Tabs{Title: "Memory"},
		Summary: d.summary,
		Rows:    d.rows,
		Notes:   d.notes,
		Detail:  d.detail,
		Choose:  d.choose,
		Hint:    d.hint,
	}
	d.Set(data)
	return d
}

// Set replaces the data, keeping the selected tab when it still exists.
func (d *Dialog) Set(data Data) {
	old := d.tab()
	d.data = data
	var labels []string
	if data.Instructions != nil {
		labels = append(labels, tabInstructions)
	}
	if data.Memory != nil {
		labels = append(labels, tabMemories)
	}
	d.Tabs.Labels = labels
	d.Tabs.Index = 0
	for i, l := range labels {
		if l == old {
			d.Tabs.Index = i
		}
	}
}

// Show opens the detail view of a memory file with its content.
func (d *Dialog) Show(c Content) {
	k := memRowKey(c.Scope, c.Path)
	d.content[k] = c
	if d.Opened() != k {
		d.Open(k)
	}
}

// OpenedMemory reports the memory file whose detail view is open.
func (d *Dialog) OpenedMemory() (scope, path string, ok bool) {
	k := d.Opened()
	if !strings.HasPrefix(k, memKey) {
		return "", "", false
	}
	scope, path, ok = strings.Cut(strings.TrimPrefix(k, memKey), "\x00")
	return scope, path, ok
}

// Back returns to the list.
func (d *Dialog) Back() { d.Open("") }

func (d *Dialog) tab() string {
	if d.Tabs.Index < 0 || d.Tabs.Index >= len(d.Tabs.Labels) {
		return ""
	}
	return d.Tabs.Labels[d.Tabs.Index]
}

func memRowKey(scope, path string) string { return memKey + scope + "\x00" + path }

func (d *Dialog) file(key string) (File, bool) {
	if d.data.Instructions == nil || !strings.HasPrefix(key, instrKey) {
		return File{}, false
	}
	p := strings.TrimPrefix(key, instrKey)
	for _, f := range d.data.Instructions.Files {
		if f.Path == p {
			return f, true
		}
	}
	return File{}, false
}

func (d *Dialog) entry(key string) (Entry, bool) {
	if d.data.Memory == nil {
		return Entry{}, false
	}
	for _, e := range d.data.Memory.Entries {
		if memRowKey(e.Scope, e.Path) == key {
			return e, true
		}
	}
	return Entry{}, false
}

// AbsPath is the daemon-host path of a memory file ("" when sxh-daemon did not
// report the scope's root).
func (l *List) AbsPath(scope, p string) string {
	root := l.Roots[scope]
	if root == "" {
		return ""
	}
	return strings.TrimRight(root, "/") + "/" + p
}

// target is the absolute path behind a row or detail key.
func (d *Dialog) target(key string) string {
	if f, ok := d.file(key); ok {
		return f.Path
	}
	if e, ok := d.entry(key); ok {
		return d.data.Memory.AbsPath(e.Scope, e.Path)
	}
	return ""
}

// show shortens a path for display: relative to the workspace when it is
// inside it, else with ~ for the home directory.
func (d *Dialog) show(p string) string {
	p = kit.Clean(p)
	if ws := strings.TrimRight(d.data.Workspace, "/"); ws != "" && strings.HasPrefix(p, ws+"/") {
		return p[len(ws)+1:]
	}
	return term.HomeRel(p, d.data.Home)
}

func scopeTitle(scope string) string {
	switch scope {
	case "managed":
		return "Managed instructions"
	case "user":
		return "User instructions"
	case "user_rule":
		return "User rules"
	case "project":
		return "Project instructions"
	case "ancestor":
		return "Parent directory instructions"
	case "local":
		return "Local instructions"
	case "rule":
		return "Rules"
	case "nested":
		return "Subdirectory instructions"
	case "":
		return "Other instructions"
	}
	return kit.Clean(scope) + " instructions"
}

// status words whether a file is in the prompt and, if not, why.
func status(f File) string {
	globs := kit.Clean(strings.Join(f.Globs, ", "))
	switch {
	case f.Loaded && f.OnDemand && globs != "":
		return "loaded (on demand: " + globs + ")"
	case f.Loaded && f.OnDemand:
		return "loaded (on demand)"
	case f.Loaded:
		return "loaded"
	case f.OnDemand && globs != "":
		return "not loaded: on demand for " + globs
	case f.OnDemand:
		return "not loaded: on demand for its directory"
	}
	return "not loaded"
}

// depth counts the import chain above f (0 = not imported).
func (d *Dialog) depth(f File) int {
	n := 0
	for by := f.ImportedBy; by != "" && n < 8; n++ {
		next := ""
		for _, g := range d.data.Instructions.Files {
			if g.Path == by {
				next = g.ImportedBy
				break
			}
		}
		by = next
	}
	return n
}

func (d *Dialog) summary(env dialogs.Env, w int) []string {
	text := ""
	switch d.tab() {
	case tabInstructions:
		in := d.data.Instructions
		loaded, waiting := 0, 0
		for _, f := range in.Files {
			if f.Loaded {
				loaded++
			} else {
				waiting++
			}
		}
		text = kit.Plural(loaded, "file") + " loaded · " + kit.Bytes(in.TotalBytes) + " in the prompt"
		if in.BudgetBytes > 0 {
			text += " (budget " + kit.Bytes(in.BudgetBytes)
			if in.BudgetSource == "context_window" {
				text += ", 20% of the context window"
			}
			text += ")"
		}
		if waiting > 0 {
			text += " · " + kit.Plural(waiting, "file") + " not loaded"
		}
	case tabMemories:
		n := len(d.data.Memory.Entries)
		text = kit.Plural(n, "memory file")
		if idx := d.data.Memory.IndexFile; idx != "" && n > 0 {
			text += " · index " + kit.Clean(idx)
		}
	default:
		return nil
	}
	return []string{"  " + kit.Dim(env, term.Truncate(text, max(w-2, 4)))}
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	switch d.tab() {
	case tabInstructions:
		return d.instructionRows(env)
	case tabMemories:
		return d.memoryRows(env)
	}
	return nil
}

func (d *Dialog) instructionRows(env dialogs.Env) []kit.Row {
	in := d.data.Instructions
	var out []kit.Row
	seen := map[string]bool{}
	for _, g := range in.Files {
		if seen[g.Scope] {
			continue
		}
		seen[g.Scope] = true
		out = append(out, kit.Row{Text: scopeTitle(g.Scope)})
		for _, f := range in.Files {
			if f.Scope != g.Scope {
				continue
			}
			text := d.show(f.Path)
			if n := d.depth(f); n > 0 {
				text = strings.Repeat("· ", n-1) + "L " + text
			}
			imported := ""
			if f.ImportedBy != "" {
				imported = "imported by " + path.Base(d.show(f.ImportedBy))
			}
			cut := ""
			if f.Truncated {
				cut = "truncated"
			}
			out = append(out, kit.Row{Key: instrKey + f.Path, Text: text,
				Detail: kit.Join(kit.Bytes(f.Bytes), status(f), imported, cut)})
		}
	}
	if n := len(in.Diagnostics); n > 0 {
		out = append(out, kit.Row{Text: "Diagnostics"}, kit.Row{Key: diagKey, Glyph: env.Glyphs.Warning, Tok: theme.Warning,
			Text: kit.Plural(n, "diagnostic"), Detail: "files sxh-daemon skipped or cut"})
	}
	return out
}

func scopeName(scope string) string {
	if scope == "" {
		return "Other"
	}
	s := kit.Clean(scope)
	return strings.ToUpper(s[:1]) + s[1:]
}

func (d *Dialog) memoryRows(env dialogs.Env) []kit.Row {
	mem := d.data.Memory
	var out []kit.Row
	seen := map[string]bool{}
	for _, g := range mem.Entries {
		if seen[g.Scope] {
			continue
		}
		seen[g.Scope] = true
		head := kit.Row{Text: scopeName(g.Scope) + " memory"}
		if root := mem.Roots[g.Scope]; root != "" {
			head.Detail = "(" + term.HomeRel(kit.Clean(root), d.data.Home) + ")"
		}
		out = append(out, head)
		for _, e := range mem.Entries {
			if e.Scope != g.Scope {
				continue
			}
			index := ""
			if e.Path == mem.IndexFile {
				index = "index"
			}
			out = append(out, kit.Row{Key: memRowKey(e.Scope, e.Path), Text: kit.Clean(e.Path),
				Detail: kit.Join(kit.Bytes(e.Bytes), kit.Age(env.Now, e.ModifiedAt), index)})
		}
	}
	return out
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	var out []string
	add := func(tok theme.Token, text string) {
		if text == "" {
			return
		}
		for _, l := range term.Wrap(kit.Clean(text), max(w-4, 10)) {
			out = append(out, "  "+env.Theme.Render(tok, l))
		}
	}
	switch d.tab() {
	case tabInstructions:
		if len(d.data.Instructions.Files) == 0 {
			add(theme.Subtle, "No instruction files. /init asks the model to write AGENTS.md.")
		}
	case tabMemories:
		if len(d.data.Memory.Entries) == 0 {
			add(theme.Subtle, "No memory files yet. /remember <text> saves a note; the model writes memories as files with Write and Edit.")
		}
	}
	// Why a tab is missing.
	if d.data.Instructions == nil {
		add(theme.Warning, d.data.InstructionsNote)
	}
	if d.data.Memory == nil {
		add(theme.Warning, d.data.MemoryNote)
	}
	return out
}

func (d *Dialog) hint(w int, detail bool) string {
	if detail {
		return ""
	}
	tabs := len(d.Tabs.Labels) > 1
	switch {
	case tabs && w < 50:
		return "←/→ tabs · Enter · e edit · Esc"
	case tabs && w < 70:
		return "←/→ tabs · Enter details · e edit · Esc close"
	case tabs:
		return "←/→ to switch · Enter for details · e to edit · Esc to close"
	case w < 50:
		return "Enter details · e edit · Esc close"
	}
	return "Enter for details · e to edit · Esc to close"
}

// editAction is the "Open in $EDITOR" action of a file at abs; it is
// disabled (and the head says why) when the file is not on this machine.
func (d *Dialog) editAction(abs string) dialogs.Option {
	return dialogs.Option{Label: "Open in $EDITOR", Value: actEdit, Disabled: abs == "" || !d.data.Local[abs]}
}

func (d *Dialog) remote(env dialogs.Env, w int, abs string) []string {
	if abs != "" && d.data.Local[abs] {
		return nil
	}
	return append([]string{""}, kit.Para(env, "This file is not on this machine: it lives on the sxh-daemon host and cannot be opened in $EDITOR from here.", w, 2, theme.Subtle)...)
}

func (d *Dialog) detail(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	back := kit.Back("Back to the list")
	elide := func(p string) string { return term.ElidePath(term.HomeRel(kit.Clean(p), d.data.Home), max(w-18, 10)) }
	switch {
	case key == diagKey:
		if d.data.Instructions == nil || len(d.data.Instructions.Diagnostics) == 0 {
			return kit.Doc{}, false
		}
		var head []string
		for _, x := range d.data.Instructions.Diagnostics {
			head = append(head, "  "+term.Truncate(d.show(x.Path), max(w-2, 4)))
			msg := kit.Clean(x.Code)
			if m := kit.FirstLine(x.Message); m != "" {
				msg = kit.Join(msg, m)
			}
			if x.ImportedBy != "" {
				msg += " (imported by " + d.show(x.ImportedBy) + ")"
			}
			head = append(head, kit.Para(env, msg, w, 4, theme.Warning)...)
		}
		return kit.Doc{Title: kit.Plural(len(d.data.Instructions.Diagnostics), "diagnostic"), Head: head,
			Actions: []dialogs.Option{back}, Top: true}, true

	case strings.HasPrefix(key, instrKey):
		f, ok := d.file(key)
		if !ok {
			return kit.Doc{}, false
		}
		size := kit.Bytes(f.Bytes)
		if f.Truncated {
			size += " (truncated: over the per-file limit)"
		}
		rows := [][2]string{
			{"Path", elide(f.Path)},
			{"Scope", kit.Clean(f.Scope)},
			{"Size", size},
			{"Status", status(f)},
		}
		if f.ImportedBy != "" {
			rows = append(rows, [2]string{"Imported by", elide(f.ImportedBy)})
		}
		head := kit.Columns(env, rows, w, 2)
		head = append(head, d.remote(env, w, f.Path)...)
		edit := d.editAction(f.Path)
		def := 0
		if edit.Disabled {
			def = 1
		}
		return kit.Doc{Title: d.show(f.Path), Head: head, Actions: []dialogs.Option{edit, back}, Default: def}, true

	case strings.HasPrefix(key, confirmKey):
		e, ok := d.entry(memKey + strings.TrimPrefix(key, confirmKey))
		if !ok {
			return kit.Doc{}, false
		}
		head := kit.Para(env, "This deletes the "+kit.Clean(e.Scope)+" memory file "+kit.Clean(e.Path)+" on the sxh-daemon host. It cannot be restored from here.", w, 2, theme.Text)
		return kit.Doc{Title: "Delete memory " + kit.Clean(e.Path) + "?", Head: head, Actions: []dialogs.Option{
			{Label: "No, keep it", Value: actKeep},
			{Label: "Yes, delete it", Value: actConfirm},
		}}, true

	case strings.HasPrefix(key, memKey):
		e, ok := d.entry(key)
		c, have := d.content[key]
		if !ok || !have {
			return kit.Doc{}, false
		}
		abs := d.data.Memory.AbsPath(e.Scope, e.Path)
		rows := [][2]string{{"Scope", kit.Clean(e.Scope)}}
		if abs != "" {
			rows = append(rows, [2]string{"File", elide(abs)})
		}
		rows = append(rows, [2]string{"Size", kit.Bytes(c.Bytes)})
		if age := kit.Age(env.Now, c.ModifiedAt); age != "" {
			rows = append(rows, [2]string{"Modified", age})
		}
		head := kit.Columns(env, rows, w, 2)
		head = append(head, d.remote(env, w, abs)...)
		edit := d.editAction(abs)
		def := 0
		if edit.Disabled {
			def = 2
		}
		var tail []string
		text := strings.TrimRight(c.Content, "\n")
		if strings.TrimSpace(text) == "" {
			tail = append(tail, "  "+kit.Dim(env, "(empty file)"))
		}
		for _, l := range strings.Split(text, "\n") {
			if strings.TrimSpace(text) == "" {
				break
			}
			l = strings.ReplaceAll(l, "\t", "    ")
			wrapped := term.WrapIndent(kit.Clean(l), w, "  ", "  ")
			if len(wrapped) == 0 {
				wrapped = []string{""}
			}
			tail = append(tail, wrapped...)
		}
		return kit.Doc{Title: kit.Clean(e.Path), Head: head, Actions: []dialogs.Option{
			edit, {Label: "Delete this memory file", Value: actDelete}, back,
		}, Default: def, Top: true, Tail: tail}, true
	}
	return kit.Doc{}, false
}

func (d *Dialog) choose(key string, o dialogs.Option) tea.Cmd {
	switch o.Value {
	case actEdit:
		if p := d.target(key); p != "" {
			return func() tea.Msg { return Edit{Path: p} }
		}
	case actDelete:
		d.Open(confirmKey + strings.TrimPrefix(key, memKey))
	case actKeep:
		d.Open(memKey + strings.TrimPrefix(key, confirmKey))
	case actConfirm:
		if e, ok := d.entry(memKey + strings.TrimPrefix(key, confirmKey)); ok {
			return func() tea.Msg { return Delete{Scope: e.Scope, Path: e.Path} }
		}
	}
	return nil
}

// HandleAction reads a memory file before its detail view opens; the
// rest is the Browser's.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.SelectAccept && d.Opened() == "" {
		if e, ok := d.entry(d.Current(env)); ok {
			d.Flash("", theme.Text)
			return true, func() tea.Msg { return Get{Scope: e.Scope, Path: e.Path} }
		}
	}
	return d.Browser.HandleAction(env, a, key)
}

// HandleKey: e opens the focused (or shown) file in $EDITOR.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if msg.Text != "e" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
		return true, nil
	}
	key := d.Opened()
	if key == "" {
		key = d.Current(env)
	}
	if strings.HasPrefix(key, confirmKey) || key == diagKey || key == "" {
		return true, nil
	}
	p := d.target(key)
	switch {
	case p == "":
		d.Flash("sxh-daemon did not report where this file is stored", theme.Warning)
	case !d.data.Local[p]:
		d.Flash(term.HomeRel(p, d.data.Home)+" is not on this machine: it lives on the sxh-daemon host", theme.Warning)
	default:
		return true, func() tea.Msg { return Edit{Path: p} }
	}
	return true, nil
}
