// Package resume is the session picker (/resume, `sxh -r` without an
// id; design §2.4.5, captures tui/29 and tui/52, requirements SESS-03,
// CMD-04, CMD-19, LAUNCH-02): a search box, the sessions of this
// workspace (or all, or worktrees) with age, branch, size and state, a
// preview of the highlighted session, and Ctrl+R to rename it. Enter
// returns an Open intent; the app attaches.
package resume

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "resume"

// Key context and actions of the picker (the search box has focus, so
// letters type; j/k do not move).
const (
	Context       keymap.Context = "resume"
	ActRename     keymap.Action  = "resume:rename"
	ActAll        keymap.Action  = "resume:all"
	ActWorktrees  keymap.Action  = "resume:worktrees"
	ActBranch     keymap.Action  = "resume:branch"
	ActPreview    keymap.Action  = "resume:preview"
	ActArchive    keymap.Action  = "resume:archive"
	ActArchived   keymap.Action  = "resume:show_archived"
	ActExpand     keymap.Action  = "resume:expand"
	ActCollapse   keymap.Action  = "resume:collapse"
	ActRenameDesc                = "Rename the highlighted session"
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
		{"ctrl+r", ActRename, ActRenameDesc},
		{"ctrl+a", ActAll, "Show sessions of every workspace"},
		{"ctrl+w", ActWorktrees, "Show worktree sessions of this repository"},
		{"ctrl+b", ActBranch, "Show only sessions on the current branch"},
		{"space", ActPreview, "Preview the highlighted session"},
		{"ctrl+e", ActArchive, "Archive the highlighted session"},
		{"ctrl+s", ActArchived, "Show or hide archived sessions"},
		{"right", ActExpand, "Expand a session's forks"},
		{"left", ActCollapse, "Collapse a session's forks"},
	} {
		if b.desc != "" {
			keymap.RegisterAction(keymap.ActionInfo{Name: b.a, Description: b.desc})
		}
		keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: b.keys, Action: b.a})
	}
}

// Session is one session.list row with the optional facts newer daemons
// add (branch, size, attached clients); absent facts are not shown.
type Session struct {
	state.SessionInfo
	Kind            string `json:"kind,omitempty"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	Branch          string `json:"branch,omitempty"`
	GitBranch       string `json:"git_branch,omitempty"`
	SizeBytes       *int64 `json:"size_bytes,omitempty"`
	Clients         *int   `json:"attached_clients,omitempty"`
	Preview         string `json:"preview,omitempty"`
	// HasPrompt and FirstPrompt are the facts of session.list {facts}
	// (feature session_list_facts): whether the session has a user
	// message, and the first one's text. HasPrompt is nil when the
	// daemon gives no facts.
	HasPrompt   *bool  `json:"has_prompt,omitempty"`
	FirstPrompt string `json:"first_prompt,omitempty"`
}

// Background reports a session `sxh --bg` started (session metadata
// "background"): its row carries Claude Code's `bg` tag.
func (s Session) Background() bool { return s.Metadata["background"] != "" }

// unlisted reports a session Claude Code's picker leaves out (2.1.351,
// live): one nothing was asked in, and one a print run (`-p`, the SDK)
// made.
func (s Session) unlisted() bool {
	if s.HasPrompt != nil && !*s.HasPrompt {
		return true
	}
	return s.Config["entrypoint"] == "sdk-cli"
}

// BranchName returns the git branch the daemon reports for the session.
func (s Session) BranchName() string {
	switch {
	case s.Branch != "":
		return s.Branch
	case s.GitBranch != "":
		return s.GitBranch
	}
	return s.Metadata["worktree_branch"]
}

// Intents.
type (
	// Open asks the app to attach to a session.
	Open struct{ ID string }
	// Rename asks the app to rename a session (session.update).
	Rename struct{ ID, Name string }
	// Archive asks the app to archive a session (session.archive).
	Archive struct{ ID string }
	// PreviewReq asks the app for a session's conversation (SetPane).
	PreviewReq struct{ ID string }
)

// Filter is the list scope.
type Filter int

const (
	FilterWorkspace Filter = iota
	FilterAll
	FilterWorktrees
)

// Options configure the picker.
type Options struct {
	Workspace string // this workspace (default filter)
	Current   string // the attached session (marked, not openable)
	Home      string // for ~ in workspace headings
	Query     string // initial search (`-r <name>` with several matches)
	Branch    string // current branch (Ctrl+B), "" when unknown
	// Standalone pickers (sxh -r) are the whole screen: their top rule
	// is the prompt's `─`, where the pane inside a session has `▔`
	// (Claude Code 2.1.358 and 2.1.341, live). The hint is the same.
	Standalone bool
	// CanArchive offers Ctrl+E (Claude Code's canArchive).
	CanArchive bool
	// Loading: the list is on its way ("Loading sessions…"; SetSessions).
	Loading bool
}

// Pane is a session's conversation for the preview (Space): Claude
// Code 2.1.358 draws it as its detailed view does, in a pane of its
// own that scrolls (live, captures/cc-2.1.358/sessions/resume-preview*).
type Pane struct {
	// Rows draws the whole conversation at a width.
	Rows func(w int) []string
	// Messages counts the prompts and answers; Updated is when the
	// last one was written.
	Messages int
	Updated  time.Time
}

// Picker is the session picker pane.
type Picker struct {
	o        Options
	all      []Session
	search   kit.SearchBox
	filter   Filter
	branch   bool
	cur      int
	offset   int
	renaming string // session id being renamed ("" = none)
	field    string
	preview  bool
	prevID   string
	pane     *Pane
	paneW    int      // the width paneRows was drawn at
	paneRows []string // the conversation's rows at paneW
	paneTop  int      // first row shown
	paneH    int      // rows shown at the last View
	prevErr  string
	notice   string
	loading  bool
	resuming bool
	archived bool            // archived sessions shown (Ctrl+S)
	expanded map[string]bool // fork groups shown whole
}

// New builds the picker over session.list results.
func New(list []Session, o Options) *Picker {
	p := &Picker{o: o, all: list, loading: o.Loading, expanded: map[string]bool{}}
	p.search.Query = o.Query
	p.sortAll(list)
	return p
}

// SetSessions shows the list once it is loaded.
func (p *Picker) SetSessions(list []Session) {
	p.all, p.loading = list, false
	p.sortAll(list)
}

func (p *Picker) sortAll(list []Session) {
	// Claude Code 2.1.341 (live) stays on the project when it has no
	// session to resume, even when other projects have some: "No
	// sessions in this project yet", ctrl+a shows them.
	sort.SliceStable(p.all, func(i, j int) bool { return p.all[i].UpdatedAt.After(p.all[j].UpdatedAt) })
}

// branchOf is the branch a session is listed under: Claude Code
// 2.1.341 (live) names it HEAD outside a git repository.
func branchOf(name string) string {
	if name == "" {
		return "HEAD"
	}
	return name
}

// Archived marks a session archived after the daemon archived it.
func (p *Picker) Archived(id string) {
	for i := range p.all {
		if p.all[i].ID == id {
			p.all[i].Status = "ARCHIVED"
		}
	}
	p.clamp()
}

// Resuming reports that a session was chosen.
func (p *Picker) Resuming() bool { return p.resuming }

func isArchived(s Session) bool { return strings.EqualFold(s.Status, "ARCHIVED") }

// group is the fork group of a session: the session its forks come
// from (Claude Code groups a session's forks under it).
func (p *Picker) group(s Session) string {
	seen := map[string]bool{}
	for s.Kind == "fork" && s.ParentSessionID != "" && !seen[s.ID] {
		seen[s.ID] = true
		parent, ok := p.byID(s.ParentSessionID)
		if !ok {
			return s.ParentSessionID
		}
		s = parent
	}
	return s.ID
}

func (p *Picker) byID(id string) (Session, bool) {
	for _, s := range p.all {
		if s.ID == id {
			return s, true
		}
	}
	return Session{}, false
}

func sameDir(a, b string) bool {
	return a != "" && b != "" && filepath.Clean(a) == filepath.Clean(b)
}

// visible lists the rows: the filtered sessions, a fork group shown as
// its newest session unless expanded (its members follow it).
func (p *Picker) visible() []Session {
	list := p.filtered()
	order, members := []string{}, map[string][]Session{}
	for _, s := range list {
		g := p.group(s)
		if _, ok := members[g]; !ok {
			order = append(order, g)
		}
		members[g] = append(members[g], s)
	}
	var out []Session
	for _, g := range order {
		if p.expanded[g] {
			out = append(out, members[g]...)
		} else {
			out = append(out, members[g][0])
		}
	}
	return out
}

func (p *Picker) filtered() []Session { return p.filteredWith(p.archived) }

// filteredWith lists the sessions the filters keep, archived ones too
// when archived.
func (p *Picker) filteredWith(archived bool) []Session {
	var out []Session
	for _, s := range p.all {
		if (isArchived(s) && !archived) || strings.EqualFold(s.Status, "DELETED") || s.Kind == "subagent" {
			continue
		}
		if s.ID == p.o.Current && p.o.Current != "" {
			// Claude Code 2.1.341 (live) leaves the current session out.
			continue
		}
		if s.unlisted() {
			continue
		}
		switch p.filter {
		case FilterWorkspace:
			if !sameDir(s.WorkspacePath, p.o.Workspace) {
				continue
			}
		case FilterWorktrees:
			if s.Metadata["worktree_path"] == "" || (s.Metadata["worktree_repo"] != "" && !sameDir(s.Metadata["worktree_repo"], p.o.Workspace)) {
				continue
			}
		}
		if p.branch && branchOf(s.BranchName()) != branchOf(p.o.Branch) {
			continue
		}
		if q := p.search.Query; q != "" && !kit.Match(q, s.Name+" "+s.ID+" "+s.WorkspacePath+" "+s.BranchName()+" "+s.Preview) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (p *Picker) focused() (Session, bool) {
	v := p.visible()
	if p.cur < 0 || p.cur >= len(v) {
		return Session{}, false
	}
	return v[p.cur], true
}

func (p *Picker) clamp() {
	n := len(p.visible())
	p.cur = min(max(p.cur, 0), max(n-1, 0))
}

func (p *Picker) ID() string                   { return ID }
func (p *Picker) Placement() dialogs.Placement { return dialogs.Pane }

// KeepRows is the conversation rows the picker leaves above it: Claude
// Code 2.1.341's /resume leaves three, as its Ctrl+R picker does, and on
// a short screen is cut at the bottom (live, 100x12, 100x8, 100x5;
// captures cc-2.1.341/small).
func (p *Picker) KeepRows() int              { return 3 }
func (p *Picker) Modal() bool                { return true }
func (p *Picker) Contexts() []keymap.Context { return []keymap.Context{Context} }

func (p *Picker) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch {
	case p.resuming:
		return true, nil
	case p.loading:
		if a == keymap.SelectCancel || a == keymap.AppEscape {
			return true, dialogs.Close(ID, "Resume cancelled")
		}
		return true, nil
	}
	if p.preview {
		// The preview pane: Enter resumes, Esc goes back to the list,
		// the arrows and page keys scroll; other keys do nothing.
		switch a {
		case keymap.SelectAccept:
			p.closePane()
		case keymap.SelectCancel, keymap.AppEscape:
			p.closePane()
			return true, nil
		case keymap.SelectPrev:
			p.paneTop--
			return true, nil
		case keymap.SelectNext:
			p.paneTop++
			return true, nil
		default:
			p.paneKey(key)
			return true, nil
		}
	}
	if p.renaming != "" {
		switch a {
		case keymap.SelectAccept:
			id, name := p.renaming, strings.TrimSpace(p.field)
			p.renaming = ""
			if name == "" {
				return true, nil
			}
			return true, func() tea.Msg { return Rename{ID: id, Name: name} }
		case keymap.SelectCancel, keymap.AppEscape:
			p.renaming = ""
			return true, nil
		}
		return false, nil // text goes to the field
	}
	switch a {
	case keymap.SelectPrev:
		p.cur = max(p.cur-1, 0)
	case keymap.SelectNext:
		p.cur = min(p.cur+1, max(len(p.visible())-1, 0))
	case keymap.SelectAccept:
		s, ok := p.focused()
		if !ok {
			return true, nil
		}
		if s.ID == p.o.Current {
			return true, dialogs.Close(ID, "")
		}
		if p.o.Standalone {
			return true, tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return Open{ID: s.ID} })
		}
		p.resuming = true
		return true, func() tea.Msg { return Open{ID: s.ID} }
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "Resume cancelled")
	case ActAll:
		p.setFilter(FilterAll, FilterWorkspace)
	case ActWorktrees:
		p.setFilter(FilterWorktrees, FilterWorkspace)
	case ActBranch:
		p.branch = !p.branch
		p.cur, p.offset = 0, 0
	case ActRename:
		if s, ok := p.focused(); ok {
			p.renaming, p.field = s.ID, s.Name
		}
	case ActArchive:
		s, ok := p.focused()
		if !ok || !p.o.CanArchive || isArchived(s) || s.ID == p.o.Current {
			return false, nil
		}
		return true, func() tea.Msg { return Archive{ID: s.ID} }
	case ActArchived:
		if !p.hasArchived() {
			return false, nil
		}
		p.archived = !p.archived
		p.cur, p.offset = 0, 0
	case ActExpand, ActCollapse:
		on, _ := p.expandHint()
		if on == "" || (a == ActExpand) != (on == "→") {
			return false, nil
		}
		s, _ := p.focused()
		g := p.group(s)
		p.expanded[g] = a == ActExpand
		if a == ActCollapse {
			for i, v := range p.visible() {
				if p.group(v) == g {
					p.cur = i
					break
				}
			}
		}
	case ActPreview:
		s, ok := p.focused()
		if !ok {
			return true, nil
		}
		p.preview, p.prevID, p.pane, p.prevErr = true, s.ID, nil, ""
		p.paneRows, p.paneTop = nil, 0
		return true, func() tea.Msg { return PreviewReq{ID: s.ID} }
	default:
		return false, nil
	}
	return true, nil
}

func (p *Picker) setFilter(f, otherwise Filter) {
	if p.filter == f {
		p.filter = otherwise
	} else {
		p.filter = f
	}
	p.cur, p.offset = 0, 0
}

// paneKey scrolls the preview by a page or to an end.
func (p *Picker) paneKey(key string) {
	page := max(p.paneH-1, 1)
	switch key {
	case "pgup":
		p.paneTop -= page
	case "pgdown":
		p.paneTop += page
	case "home":
		p.paneTop = 0
	case "end":
		p.paneTop = 1 << 30
	}
}

// closePane leaves the preview for the list.
func (p *Picker) closePane() {
	p.preview, p.prevID, p.pane, p.paneRows, p.prevErr = false, "", nil, nil, ""
}

// Previewing reports the session whose preview pane is open ("" when
// the list shows).
func (p *Picker) Previewing() string {
	if !p.preview {
		return ""
	}
	return p.prevID
}

func (p *Picker) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if p.resuming || p.loading {
		return true, nil
	}
	if p.renaming != "" {
		switch {
		case msg.Code == tea.KeyBackspace:
			if r := []rune(p.field); len(r) > 0 {
				p.field = string(r[:len(r)-1])
			}
		case msg.Code == tea.KeySpace:
			p.field += " "
		case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
			p.field += term.Sanitize(msg.Text, term.Inline)
		}
		return true, nil
	}
	if p.preview {
		p.paneKey(msg.String())
		return true, nil
	}
	if p.search.HandleKey(msg) {
		p.cur, p.offset = 0, 0
	}
	return true, nil
}

// Paste types into the search box or the rename field.
func (p *Picker) Paste(text string) bool {
	text = term.Sanitize(strings.ReplaceAll(text, "\n", " "), term.Inline)
	if p.renaming != "" {
		p.field += text
	} else {
		p.search.Type(text)
		p.cur, p.offset = 0, 0
	}
	return true
}

func (p *Picker) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// Renamed updates a row after the daemon accepted a rename.
func (p *Picker) Renamed(id, name string) {
	for i := range p.all {
		if p.all[i].ID == id {
			p.all[i].Name = name
		}
	}
}

// SetPane gives the conversation of the session being previewed.
func (p *Picker) SetPane(id string, pane *Pane, err error) {
	if !p.preview || id != p.prevID {
		return
	}
	p.pane, p.paneRows, p.paneTop = pane, nil, 0
	if err != nil {
		p.pane, p.prevErr = nil, err.Error()
	}
}

// Notice shows a one-line message under the list (e.g. a failed rename).
func (p *Picker) Notice(text string) { p.notice = text }

func (p *Picker) heading(env dialogs.Env) string {
	switch p.filter {
	case FilterAll:
		// Claude Code 2.1.351 (live): no heading over all projects;
		// every row ends with its folder.
		return ""
	case FilterWorktrees:
		return "Worktrees of " + term.HomeRel(p.o.Workspace, p.o.Home)
	}
	// Claude Code 2.1.341 (live) names the project by its folder.
	h := filepath.Base(filepath.Clean(p.o.Workspace))
	if p.o.Workspace == "" {
		h = ""
	}
	if p.branch {
		h += " · " + branchOf(p.o.Branch)
	}
	return h
}

func (p *Picker) meta(env dialogs.Env, s Session) string {
	var parts []string
	if a := kit.Age(env.Now, s.UpdatedAt); a != "" {
		parts = append(parts, a)
	}
	if s.Background() {
		// Claude Code 2.1.351 (live): `31 seconds ago · bg · HEAD · 174.2KB`.
		parts = append(parts, "bg")
	}
	parts = append(parts, kit.Clean(branchOf(s.BranchName())))
	if s.SizeBytes != nil {
		parts = append(parts, kit.Bytes(*s.SizeBytes))
	}
	if st := statusWord(s); st != "" {
		parts = append(parts, st)
	}
	if s.Clients != nil && *s.Clients > 0 {
		if *s.Clients == 1 {
			parts = append(parts, "1 client attached")
		} else {
			parts = append(parts, strconv.Itoa(*s.Clients)+" clients attached")
		}
	}
	if s.Kind == "fork" {
		parts = append(parts, "fork")
	}
	if p.filter == FilterAll || (p.filter != FilterWorkspace && !sameDir(s.WorkspacePath, p.o.Workspace)) {
		parts = append(parts, term.HomeRel(s.WorkspacePath, p.o.Home))
	}
	return strings.Join(parts, " · ")
}

func statusWord(s Session) string {
	if s.CurrentTurnID != "" {
		return "running"
	}
	switch strings.ToUpper(s.Status) {
	case "", "ACTIVE", "IDLE", "CREATED":
		return ""
	case "PAUSED":
		return "paused"
	case "COMPLETED":
		return "completed"
	case "FAILED":
		return "failed"
	}
	return strings.ToLower(s.Status)
}

// createdName reports the name an sxh client gives a session nobody
// named: "<workspace folder>-<MMDD-HHMM>" (daemonlink.DefaultSessionName).
func createdName(name string) bool {
	n := len(name) - len("-0102-1504")
	if n < 1 {
		return false
	}
	for i, c := range name[n:] {
		if dash := i == 0 || i == 5; dash != (c == '-') || (!dash && (c < '0' || c > '9')) {
			return false
		}
	}
	return true
}

func (p *Picker) title(s Session) string {
	// Claude Code titles a session nobody named with its first prompt
	// (2.1.351, live: `hello one`). sxh-daemon's name at creation is the
	// workspace and the time, which says nothing; metadata name_source
	// is "user" for a rename or --name and "auto" for a generated name.
	if s.FirstPrompt != "" && s.Metadata["name_source"] == "" && (s.Name == "" || createdName(s.Name)) {
		return kit.Clean(kit.FirstLine(s.FirstPrompt))
	}
	if s.Name != "" {
		return kit.Clean(s.Name)
	}
	if s.Preview != "" {
		return kit.FirstLine(s.Preview)
	}
	id := s.ID
	if len(id) > 12 {
		id = id[:12]
	}
	return "(unnamed) " + id
}

func (p *Picker) hint() string {
	if p.renaming != "" {
		return "esc to cancel"
	}
	// Claude Code 2.1.341's picker hints (live): preview and resume lead
	// when a session has the focus; ctrl+w only when there are worktree
	// sessions.
	parts := []string{}
	s, ok := p.focused()
	if ok {
		parts = append(parts, "space to preview", "enter to resume")
	}
	if p.filter == FilterAll {
		parts = append(parts, "ctrl+a to only show current repo")
	} else {
		parts = append(parts, "ctrl+a to show all projects")
	}
	if p.branch {
		parts = append(parts, "ctrl+b to show all branches")
	} else {
		parts = append(parts, "ctrl+b to only show current branch")
	}
	if p.filter == FilterWorktrees {
		parts = append(parts, "ctrl+w to only show current worktree")
	} else if p.hasWorktrees() {
		parts = append(parts, "ctrl+w to show all worktrees")
	}
	if ok {
		parts = append(parts, "ctrl+r to rename")
		if p.o.CanArchive && !isArchived(s) && s.ID != p.o.Current {
			parts = append(parts, "ctrl+e to archive")
		}
	}
	if p.hasArchived() {
		if p.archived {
			parts = append(parts, "ctrl+s to hide archived")
		} else {
			parts = append(parts, "ctrl+s to show archived")
		}
	}
	if on, h := p.expandHint(); on != "" {
		parts = append(parts, on+" to "+h)
	}
	parts = append(parts, "esc to close")
	return strings.Join(parts, " · ")
}

// hasWorktrees reports a session in a worktree of this workspace.
func (p *Picker) hasWorktrees() bool {
	for _, s := range p.all {
		if s.Metadata["worktree_path"] != "" && (s.Metadata["worktree_repo"] == "" || sameDir(s.Metadata["worktree_repo"], p.o.Workspace)) {
			return true
		}
	}
	return false
}

func (p *Picker) hasArchived() bool {
	for _, s := range p.all {
		if isArchived(s) {
			return true
		}
	}
	return false
}

// expandHint is Claude Code's fork hint: "→ to expand" on a collapsed
// group's first row, "← to collapse" in an expanded one ("" outside a
// group of several sessions).
func (p *Picker) expandHint() (string, string) {
	s, ok := p.focused()
	if !ok {
		return "", ""
	}
	g, n := p.group(s), 0
	for _, v := range p.filtered() {
		if p.group(v) == g {
			n++
		}
	}
	if n < 2 {
		return "", ""
	}
	if p.expanded[g] {
		return "←", "collapse"
	}
	return "→", "expand"
}

// hintLines wraps the hint as Claude Code 2.1.351 does (live): the
// whole hint at every size, over as many rows as it takes, in the width
// less four columns (at 120 columns the first row ends `ctrl+r to`, at
// 80 `ctrl+b to`).
func (p *Picker) hintLines(w int) []string {
	return term.Wrap(p.hint(), max(w-4, 10))
}

func (p *Picker) Height(env dialogs.Env, w int) int {
	n := len(p.visible())
	if p.preview {
		// As tall as the conversation, up to the room there is.
		return 1 + len(p.paneBody(env, w))
	}
	body := 1 + 2 + 2 + max(2*n, 1)
	if n > 1 {
		body += n - 1 // a blank row between two sessions
	}
	if p.heading(env) == "" {
		body--
	}
	return dialogs.Frame{Hint: p.hint()}.Height(body) + len(p.hintLines(w)) - 1
}

func (p *Picker) View(env dialogs.Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	p.clamp()
	if p.preview {
		return p.paneView(env, w, h)
	}
	head := []string{kit.Title(env, "Resume session")}
	head = append(head, "", p.search.ViewLine(env, w, p.renaming == ""))
	if hd := p.heading(env); hd != "" {
		head = append(head, "    "+kit.Dim(env, term.Truncate(hd, max(w-4, 4))))
	}
	head = append(head, "")
	hintLines := p.hintLines(w)
	var tail []string
	if p.notice != "" {
		tail = append(tail, "  "+th.Render(theme.Warning, term.Truncate(p.notice, w-2)))
	}
	room := h - 1 - len(head) - len(tail) - 1 - len(hintLines)
	vis := p.visible()
	var body []string
	switch {
	case p.resuming:
		body = append(body, "  "+kit.Dim(env, "Resuming session"+env.Glyphs.Ellipsis))
	case p.loading:
		body = append(body, "  "+kit.Dim(env, "Loading sessions"+env.Glyphs.Ellipsis))
	case len(vis) == 0:
		// Claude Code 2.1.337's empty states.
		empty := "No sessions in this project yet"
		switch {
		case strings.TrimSpace(p.search.Query) != "":
			empty = "No sessions match " + `"` + p.search.Query + `".`
		case p.hasArchived() && !p.archived && len(p.filteredWith(true)) > 0:
			empty = "Archived sessions are hidden."
		case p.filter == FilterAll:
			empty = "No sessions yet"
		}
		body = append(body, "  "+empty)
	default:
		// Two rows a session and a blank row between two (Claude Code,
		// live).
		per := 3
		rows, more := len(vis), false
		switch {
		case len(vis)*per-1 <= room:
		case room >= 2+per:
			rows, more = (room-2+1)/per, true
		default:
			rows = max((room+1)/per, 1)
		}
		p.offset = kit.Window(len(vis), p.cur, p.offset, rows)
		if p.offset > 0 && more {
			body = append(body, kit.More(env, true, p.offset, 4))
		}
		end := min(p.offset+rows, len(vis))
		for i := p.offset; i < end; i++ {
			s := vis[i]
			if i > p.offset {
				body = append(body, "")
			}
			marker := "  "
			title := p.title(s)
			if s.ID == p.renaming {
				title = "New session name: " + p.field + "▏"
			}
			title = term.Truncate(title, max(w-4, 4))
			if i == p.cur {
				marker = th.Render(theme.Suggestion, g.Prompt) + " "
				title = th.Render(theme.Suggestion, title)
			}
			body = append(body, "  "+marker+title)
			body = append(body, "    "+kit.Dim(env, term.Truncate(p.meta(env, s), max(w-4, 4))))
		}
		if rest := len(vis) - end; rest > 0 && more {
			body = append(body, kit.More(env, false, rest, 4))
		}
	}
	all := append(head, body...)
	all = append(all, tail...)
	all = append(all, "")
	for _, l := range hintLines {
		all = append(all, "  "+kit.Dim(env, l))
	}
	out := dialogs.Frame{RuleTok: theme.Rule, Margin: 2}.Render(env, all, w, h)
	if p.o.Standalone && len(out) > 0 {
		out[0] = layout.Rule(w, env.Glyphs.Rule)
	}
	return out
}

// paneBody is the preview's content: the conversation, two columns
// in, then a rule, `<age> · N messages · <branch>` and the keys.
func (p *Picker) paneBody(env dialogs.Env, w int) []string {
	iw := max(w-4, 10)
	var out []string
	switch {
	case p.prevErr != "":
		out = append(out, "  "+env.Theme.Render(theme.Error, term.Truncate("preview failed: "+p.prevErr, iw)))
	case p.pane == nil:
		out = append(out, "  "+kit.Dim(env, "Loading"+env.Glyphs.Ellipsis))
	default:
		if p.paneRows == nil || p.paneW != iw {
			rows := p.pane.Rows(iw)
			for len(rows) > 0 && strings.TrimSpace(term.StripANSI(rows[0])) == "" {
				rows = rows[1:] // the header is the pane's first row
			}
			p.paneW, p.paneRows = iw, append([]string{}, rows...)
		}
		for _, l := range p.paneRows {
			if strings.TrimSpace(term.StripANSI(l)) == "" {
				out = append(out, "")
				continue
			}
			out = append(out, "  "+l)
		}
		var facts []string
		if a := shortAge(env.Now, p.pane.Updated); a != "" {
			facts = append(facts, a)
		}
		n := "messages"
		if p.pane.Messages == 1 {
			n = "message"
		}
		facts = append(facts, fmt.Sprintf("%d %s", p.pane.Messages, n))
		for _, s := range p.all {
			if s.ID == p.prevID {
				facts = append(facts, kit.Clean(s.BranchName()))
			}
		}
		out = append(out, "  "+theme.Spec{Faint: true}.Style().Styled(strings.Repeat(env.Glyphs.Rule, iw)),
			"    "+term.Truncate(strings.Join(facts, " \u00b7 "), iw))
	}
	return append(out, "    "+kit.Dim(env, "enter to resume \u00b7 esc to go back"))
}

// paneView draws the preview pane: the rule, then as much of the
// content as fits from paneTop, with an arrow at the right of the first
// or last row while more is above or below.
func (p *Picker) paneView(env dialogs.Env, w, h int) []string {
	body := p.paneBody(env, w)
	room := max(h-1, 1)
	p.paneH = room
	p.paneTop = min(max(p.paneTop, 0), max(len(body)-room, 0))
	end := min(p.paneTop+room, len(body))
	rows := append([]string{}, body[p.paneTop:end]...)
	mark := func(i int, arrow string) {
		rows[i] = term.PadRight(term.Truncate(rows[i], w-2), w-1) + arrow
	}
	if p.paneTop > 0 && len(rows) > 0 {
		mark(0, "\u2191")
	}
	if end < len(body) && len(rows) > 0 {
		mark(len(rows)-1, "\u2193")
	}
	out := dialogs.Frame{RuleTok: theme.Rule, Margin: 2}.Render(env, rows, w, h)
	if p.o.Standalone && len(out) > 0 {
		out[0] = layout.Rule(w, env.Glyphs.Rule)
	}
	return out
}

// shortAge is the age in the preview's last row: "30s ago", "4m ago",
// "2h ago", "3d ago".
func shortAge(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
}
