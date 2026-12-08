package app

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/diffview"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
)

// /diff (CMD-22): uncommitted changes from workspace.git_diff (untracked
// files as additions; stat_only for the list, one path for the detail),
// and per-turn sources from session.changes when sxh-daemon records them.

func init() {
	commands.Register(&commands.Command{
		Name: "diff", Description: "Toggle the diff panel showing uncommitted changes",
		Gate: string(daemonlink.GateGit),
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.toggleDiff()
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case diffview.LoadSource, diffview.LoadFile, diffview.Ask:
			return handleDiffMsg
		}
		return nil
	})
}

func handleDiffMsg(m *Model, msg tea.Msg) tea.Cmd {
	d, _ := m.dlg.Get(diffview.ID).(*diffview.Dialog)
	switch r := msg.(type) {
	case diffview.Ask:
		m.comp.HandlePaste(fmt.Sprintf("About this change to %s:\n```diff\n%s\n```\n", r.Path, r.Diff))
		return nil
	case diffview.LoadSource:
		if d == nil {
			return nil
		}
		return m.loadTurnSource(r.Index, d.Sources[r.Index])
	case diffview.LoadFile:
		if d == nil {
			return nil
		}
		if r.Index == 0 {
			return m.loadWorkingFile(r.Path)
		}
		// Turn files arrive with their diffs (session.changes diff:true).
		d.SetFile(r.Index, r.Path, "", "diff not available")
	}
	return nil
}

// gitDiff is the workspace.git_diff result.
type gitDiff struct {
	IsRepo bool   `json:"is_repo"`
	Reason string `json:"reason"`
	Base   string `json:"base"`
	Diff   string `json:"diff"`
	Files  []struct {
		Path      string `json:"path"`
		Added     int    `json:"added"`
		Removed   int    `json:"removed"`
		Binary    bool   `json:"binary"`
		Untracked bool   `json:"untracked"`
		Truncated bool   `json:"truncated"`
	} `json:"files"`
	Truncated bool `json:"truncated"`
}

// turnChanges is the session.changes result.
type turnChanges struct {
	Turns []struct {
		TurnID string `json:"turn_id"`
		Files  []struct {
			Path            string `json:"path"`
			Status          string `json:"status"`
			Restorable      bool   `json:"restorable"`
			Rewound         bool   `json:"rewound"`
			Diff            string `json:"diff"`
			DiffUnavailable string `json:"diff_unavailable"`
		} `json:"files"`
	} `json:"turns"`
}

// Claude Code 2.1.337's fullscreen /diff texts (sxh is fullscreen only,
// owner decision): the command toggles the diff panel and keeps the
// outcome as a system record.
const (
	diffShown    = "Diff panel shown"
	diffHidden   = "Diff panel hidden"
	diffNoGit    = "The diff panel shows git changes — the current directory isn't in a git repository"
	diffNarrow   = "Resize your terminal to at least 110 columns to show the diff panel"
	diffMinWidth = 110
)

// toggleDiff is Claude Code's toggleDiffPanel: an open panel is hidden;
// a terminal under 110 columns or a directory outside git refuses.
func (m *Model) toggleDiff() tea.Cmd {
	if m.dlg.Get(diffview.ID) != nil {
		m.dlg.Remove(diffview.ID)
		return m.record("diff", "", diffHidden, recSystem, nil)
	}
	if m.w > 0 && m.w < diffMinWidth {
		return m.record("diff", "", diffNarrow, recSystem, noticeFallback(diffNarrow))
	}
	return m.openDiff()
}

func (m *Model) openDiff() tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "stat_only": true}
	return call(m, "workspace.git_diff", p, func(m *Model, r gitDiff, err error) tea.Cmd {
		cur := diffview.Source{Label: "Current", Title: "Uncommitted changes", Sub: "(git diff HEAD)", Loaded: true}
		switch {
		case err != nil:
			cur.Err = "git diff failed: " + err.Error()
		case !r.IsRepo:
			return m.record("diff", "", diffNoGit, recSystem, noticeFallback(diffNoGit))
		default:
			if r.Base != "" && r.Base != "HEAD" {
				cur.Sub = "(git diff " + kit.Clean(r.Base) + ")"
			}
			cur.Trunc = r.Truncated
			for _, f := range r.Files {
				cur.Files = append(cur.Files, diffview.File{Path: f.Path, Added: f.Added, Removed: f.Removed,
					Binary: f.Binary, Untracked: f.Untracked, Truncated: f.Truncated})
			}
		}
		sources := []diffview.Source{cur}
		show := func(m *Model) tea.Cmd {
			return tea.Batch(m.Push(diffview.New(sources)), m.record("diff", "", diffShown, recSystem, nil))
		}
		if !m.o.Caps.Gate(daemonlink.GateChanges) {
			return show(m)
		}
		return call(m, "session.changes", map[string]any{"session_id": m.sid()}, func(m *Model, c turnChanges, err error) tea.Cmd {
			if err == nil {
				for i, t := range c.Turns {
					if len(t.Files) == 0 {
						continue
					}
					label := fmt.Sprintf("T%d", i+1)
					prompt := ""
					if tr := m.s.Turn(t.TurnID); tr != nil {
						prompt = kit.FirstLine(tr.Input)
					}
					// Claude Code's turn title: Turn N "<preview>".
					sub := ""
					if prompt != "" {
						sub = `"` + prompt + `"`
					}
					sources = append(sources, diffview.Source{Label: label, TurnID: t.TurnID,
						Title: fmt.Sprintf("Turn %d", i+1), Sub: sub, Changes: len(t.Files)})
				}
			}
			return show(m)
		})
	})
}

// loadWorkingFile fetches one file's working-tree diff.
func (m *Model) loadWorkingFile(path string) tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "path": path}
	return call(m, "workspace.git_diff", p, func(m *Model, r gitDiff, err error) tea.Cmd {
		d, _ := m.dlg.Get(diffview.ID).(*diffview.Dialog)
		if d == nil {
			return nil
		}
		if err != nil {
			d.SetFile(0, path, "", "git diff failed: "+err.Error())
			return nil
		}
		d.SetFile(0, path, r.Diff, "")
		return nil
	})
}

// loadTurnSource fetches one turn's changes with their diffs.
func (m *Model) loadTurnSource(i int, s diffview.Source) tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "turn_id": s.TurnID, "diff": true}
	return call(m, "session.changes", p, func(m *Model, c turnChanges, err error) tea.Cmd {
		d, _ := m.dlg.Get(diffview.ID).(*diffview.Dialog)
		if d == nil {
			return nil
		}
		if err != nil {
			s.Err = "session.changes failed: " + err.Error()
			d.SetSource(i, s)
			return nil
		}
		s.Files = nil
		for _, t := range c.Turns {
			if t.TurnID != s.TurnID {
				continue
			}
			for _, f := range t.Files {
				a, r := diffview.Count(f.Diff)
				file := diffview.File{Path: f.Path, Status: f.Status, Added: a, Removed: r, Diff: f.Diff, Loaded: true}
				switch {
				case f.Rewound:
					file.Note = "rewound"
				case !f.Restorable:
					file.Note = "not restorable"
				}
				if f.Diff == "" && f.DiffUnavailable != "" {
					file.Err = "Diff unavailable: " + f.DiffUnavailable
				}
				s.Files = append(s.Files, file)
			}
		}
		d.SetSource(i, s)
		return nil
	})
}
