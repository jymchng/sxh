package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// /diff (CMD-22, REND-20): the side diff panel over workspace.git_diff.

func init() {
	commands.Register(&commands.Command{
		Name: "diff", Description: "Toggle the diff panel showing uncommitted changes",
		Gate: string(daemonlink.GateGit),
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if !m.builtinOn(builtinDiff) {
				text := builtinMissing("diff", "Diff")
				return m.record("diff", "", text, recUser, toastFallback(text, 5*time.Second))
			}
			return m.toggleDock()
		},
	})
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
	// Repo and Repos: feature workspace_git_repos (the panel's tabs).
	Repo  string `json:"repo"`
	Repos []struct {
		Path string `json:"path"`
		Name string `json:"name"`
	} `json:"repos"`
}

// Claude Code's fullscreen /diff texts (sxh is fullscreen only, owner
// decision): the command toggles the side diff panel (diffdock.go) and
// keeps the outcome as a system record. Claude Code 2.1.352: the panel
// has a tab for each repository of the session (the start folder's,
// each added directory's and, in a start folder that is not in a
// repository, each one directly inside it), so diffNoGit is for a
// session without any.
const (
	diffShown  = "Diff panel shown"
	diffHidden = "Diff panel hidden"
	diffNoGit  = "The diff panel shows git changes — the current directory isn't in a git repository"
	diffNarrow = "Resize your terminal to at least 110 columns to show the diff panel"
)
