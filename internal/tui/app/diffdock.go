package app

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/diffview"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The side diff panel (REND-20), as Claude Code 2.1.339: /diff shows or
// hides a dock right of the conversation (diffview.Dock draws it). The
// choice is kept in the global file (diffSidebarOpen), as is the mode
// ctrl+x b cycles (diffSidebarBaseMode): this session, uncommitted,
// branch. Under 110 columns the dock is hidden and comes back when the
// terminal widens. With no choice saved, a terminal of 144 columns or
// more opens it when the session first leaves changes in a git
// repository.

type dockState struct {
	open bool
	dock diffview.Dock
	// seq numbers the reads: a late answer of an older one is dropped.
	seq int
	// loadedAt throttles the reads that follow the session's events.
	loadedAt time.Time
	// started: the saved choice was applied; auto: the automatic open
	// was tried.
	started, auto bool
	// repo is the repository the dock shows ("": the start folder's).
	repo string
}

func dockUI(m *Model) *dockState { return feature[dockState](m, "diff_dock") }

// codeInvalidParams is JSON-RPC's code for refused params.
const codeInvalidParams = -32602

// dockRefresh is the least time between two reads that events cause.
const dockRefresh = time.Second

func init() {
	diffview.HighlightGen = transcript.HighlightGen
	diffview.HighlightHunk = func(lines []string, file string, th *theme.Theme) ([][]diffview.Segment, bool) {
		hl, ok := transcript.HighlightHunk(lines, file, th)
		if !ok {
			return nil, false
		}
		out := make([][]diffview.Segment, len(hl))
		for i, segs := range hl {
			row := make([]diffview.Segment, len(segs))
			for j, s := range segs {
				row[j] = diffview.Segment{Text: s.Text, Spec: s.Spec}
			}
			out[i] = row
		}
		return out, true
	}
	// Highlighted hunks came in: the View that follows draws them.
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(transcript.HighlightReadyMsg); ok {
			return func(*Model, tea.Msg) tea.Cmd { return nil }
		}
		return nil
	})
	RegisterActionHandler(keymap.AppCycleDiffBase, func(m *Model, _ string) tea.Cmd {
		st := dockUI(m)
		if !st.open {
			return nil
		}
		st.dock.Mode = diffview.NextMode(st.dock.Mode)
		st.dock.Loading = true
		st.dock.ListOff, st.dock.BodyOff = 0, 0
		return tea.Batch(m.setPref(prefs.DiffSidebarBaseMode, st.dock.Mode), m.loadDock(nil))
	})
	RegisterActionHandler(keymap.AppDiffFileListUp, func(m *Model, _ string) tea.Cmd {
		if st := dockUI(m); st.open {
			st.dock.ScrollList(-diffview.DockListStep)
		}
		return nil
	})
	RegisterActionHandler(keymap.AppDiffFileListDown, func(m *Model, _ string) tea.Cmd {
		if st := dockUI(m); st.open {
			st.dock.ScrollList(diffview.DockListStep)
		}
		return nil
	})
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		st := dockUI(m)
		if !m.gate(string(daemonlink.GateGit)) || m.s == nil {
			return nil
		}
		if !st.started {
			// The saved choice: an open dock returns with the session.
			st.started = true
			st.dock.Mode = dockMode(m.prefs.String(prefs.DiffSidebarBaseMode))
			if m.prefs.Bool(prefs.DiffSidebarOpen, false) {
				return m.openDock(false)
			}
		}
		if !ch.Turns && ch.NewItems == 0 {
			return nil
		}
		if st.open {
			if m.now.Sub(st.loadedAt) < dockRefresh {
				return nil
			}
			return m.loadDock(nil)
		}
		// No choice saved: a wide terminal opens the dock once the
		// session has left changes.
		if _, set := m.prefs.Raw(prefs.DiffSidebarOpen); set || st.auto || m.w < diffview.DockAutoWidth || !ch.Turns {
			return nil
		}
		if !sessionEdited(m.s) {
			if !m.s.HasOlder() {
				return nil
			}
			// An edit may be older than the loaded items (PERF-HIST-05):
			// the session's diff answers without reading them; it is the
			// one attempt only when it opens the dock.
			return m.loadDock(func(m *Model, repo bool) tea.Cmd {
				if st := dockUI(m); repo && len(st.dock.Files) > 0 {
					st.open, st.auto = true, true
				}
				return nil
			})
		}
		st.auto = true
		return m.openDockIfChanged()
	})
}

// dockMode reads a saved mode.
func dockMode(v string) string {
	switch v {
	case diffview.ModeUncommitted, diffview.ModeBranch:
		return v
	}
	return diffview.ModeSession
}

// sessionEdited reports whether a tool of the session changed a file.
func sessionEdited(s *state.Session) bool {
	for _, it := range s.Items() {
		if it.Type == state.ItemToolCall {
			_, name, _ := it.ToolCall()
			switch name {
			case "Edit", "Write", "MultiEdit", "NotebookEdit":
				return true
			}
		}
	}
	return false
}

// dockWidth is the dock's width in a terminal of w columns (0: closed,
// or too narrow to show it).
func (m *Model) dockWidth(w int) int {
	if !dockUI(m).open {
		return 0
	}
	return diffview.DockWidth(w)
}

// toggleDock is /diff: Claude Code's toggleDiffPanel.
func (m *Model) toggleDock() tea.Cmd {
	st := dockUI(m)
	if st.open {
		return m.closeDock()
	}
	if m.w > 0 && m.w < diffview.DockMinWidth {
		return m.record("diff", "", diffNarrow, recSystem, noticeFallback(diffNarrow))
	}
	return m.openDock(true)
}

// closeDock hides the dock and keeps the choice.
func (m *Model) closeDock() tea.Cmd {
	st := dockUI(m)
	st.open, st.auto = false, true
	return tea.Batch(m.setPref(prefs.DiffSidebarOpen, false), m.record("diff", "", diffHidden, recSystem, nil))
}

// openDock reads the diff and shows the dock; told, it records the
// command's outcome and keeps the choice.
func (m *Model) openDock(told bool) tea.Cmd {
	return m.loadDock(func(m *Model, repo bool) tea.Cmd {
		st := dockUI(m)
		if !repo {
			if told {
				return m.record("diff", "", diffNoGit, recSystem, noticeFallback(diffNoGit))
			}
			return nil
		}
		st.open = true
		if !told {
			return nil
		}
		st.auto = true
		return tea.Batch(m.setPref(prefs.DiffSidebarOpen, true), m.record("diff", "", diffShown, recSystem, nil))
	})
}

// openDockIfChanged opens the dock when the repository has changes.
func (m *Model) openDockIfChanged() tea.Cmd {
	return m.loadDock(func(m *Model, repo bool) tea.Cmd {
		if st := dockUI(m); repo && len(st.dock.Files) > 0 {
			st.open = true
		}
		return nil
	})
}

// loadDock reads the mode's diff into the dock; then (optional) runs
// with whether the directory is in a git repository.
func (m *Model) loadDock(then func(m *Model, repo bool) tea.Cmd) tea.Cmd {
	st := dockUI(m)
	st.seq++
	seq := st.seq
	st.loadedAt = m.now
	if st.dock.Mode == "" {
		st.dock.Mode = diffview.ModeSession
	}
	mode := st.dock.Mode
	p := map[string]any{"session_id": m.sid()}
	if mode == diffview.ModeBranch {
		p["base"] = "branch"
	}
	// The session's repositories are the dock's tabs (Claude Code
	// 2.1.352): the list comes with every read, and the shown one is
	// named unless it is the start folder's.
	tabs := m.gate(string(daemonlink.GateGitRepos))
	if tabs {
		p["repos"] = true
		if st.repo != "" {
			p["repo"] = st.repo
		}
	}
	asked := st.repo
	return call(m, "workspace.git_diff", p, func(m *Model, r gitDiff, err error) tea.Cmd {
		st := dockUI(m)
		if seq != st.seq {
			return nil
		}
		d := &st.dock
		if err != nil && asked != "" && daemonlink.IsCode(err, codeInvalidParams) {
			// The shown repository left the session (its directory
			// was removed): back to the start folder's.
			st.repo, d.Repo = "", 0
			return m.loadDock(then)
		}
		d.Loading, d.Err, d.Base, d.NoCommits, d.Files = false, "", "", false, nil
		if err == nil && tabs {
			d.Repos, d.Repo = d.Repos[:0], 0
			for i, x := range r.Repos {
				d.Repos = append(d.Repos, diffview.Repo{Path: x.Path, Name: x.Name})
				if x.Path == asked {
					d.Repo = i
				}
			}
			if !r.IsRepo && asked == "" && len(r.Repos) > 0 {
				// A start folder that is not in a repository but
				// holds some: the first one is shown.
				st.repo = r.Repos[0].Path
				return m.loadDock(then)
			}
		}
		switch {
		case err != nil:
			d.Err = err.Error()
		case !r.IsRepo:
			if then != nil {
				return then(m, false)
			}
			st.open = false
			return nil
		default:
			d.NoCommits = r.Base == "empty tree"
			if mode == diffview.ModeBranch && r.Base != "HEAD" && !d.NoCommits {
				d.Base = r.Base
			}
			patches := diffview.SplitFiles(r.Diff)
			for _, f := range r.Files {
				file := diffview.File{Path: f.Path, Added: f.Added, Removed: f.Removed, Binary: f.Binary,
					Untracked: f.Untracked, Truncated: f.Truncated, Diff: patches[f.Path], Loaded: true}
				if f.Untracked {
					// Claude Code counts no lines of a file git does
					// not track yet.
					file.Added, file.Removed = 0, 0
				}
				d.Files = append(d.Files, file)
			}
		}
		if then != nil {
			return then(m, true)
		}
		return nil
	})
}

// joinDock puts the dock right of the rows above the composer: each
// row is cut and padded to cw columns, then the dock's row follows.
func (m *Model) joinDock(upper []string, cw, side int) []string {
	if m.modsJoin(upper, cw, side) { // mods: a docked pane
		return upper
	}
	rows := dockUI(m).dock.View(m.dockEnv(), side, len(upper))
	for i := range upper {
		upper[i] = term.PadRight(term.Truncate(upper[i], cw), cw) + rows[i]
	}
	return upper
}

func (m *Model) dockEnv() dialogs.Env {
	env := m.env()
	env.NoSyntax = m.o.NoSyntax
	return env
}

// dockMouse handles a click at column x (from the dock's divider) and
// row y of the dock; false leaves the click alone.
func (m *Model) dockClick(x, y int) (bool, tea.Cmd) {
	st := dockUI(m)
	side := m.ti.lay.dockW
	if st.dock.CloseAt(x, y, side) {
		return true, m.closeDock()
	}
	if i, ok := st.dock.TabAt(x, y); ok {
		// A click on a tab shows that repository (Claude Code 2.1.352;
		// no key switches tabs).
		if i == st.dock.Repo || i >= len(st.dock.Repos) {
			return true, nil
		}
		st.repo = st.dock.Repos[i].Path
		st.dock.Repo, st.dock.Loading = i, true
		st.dock.ListOff, st.dock.BodyOff, st.dock.Asked = 0, 0, ""
		return true, m.loadDock(nil)
	}
	if f, ok := st.dock.AskAt(x, y, side); ok {
		st.dock.Asked = f.Path
		m.comp.HandlePaste(fmt.Sprintf("About this change to %s:\n```diff\n%s\n```\n", f.Path, f.Diff))
		return true, nil
	}
	return true, nil
}
