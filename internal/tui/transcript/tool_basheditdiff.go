package transcript

import (
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The files a Bash call changed ("bashEditDiff" in its result,
// docs/protocol/shell.md), drawn under the call's output as Claude Code
// 2.1.341 draws them (its Bash result renderer, read in the 2.1.337
// bundle; live captures cc-2.1.341/bash-edit-diff):
//
//	⎿  done
//	⎿  Created created.txt +1
//	    1 +new
//	⎿  Updated tracked.txt +1 -1
//	    1  line one
//	    2 -line two
//	    2 +line 2 changed
//	⎿  … +3 files changed
//	   many6.txt
//	   many7.txt (deleted)
//	   +1 more
//	⎿  (a git step in this command can move the working tree, so these may be its changes, not edits)
//	⎿  (files that changed while this command ran, …)

// bashEditDiff is the "bashEditDiff" value of a Bash result.
type bashEditDiff struct {
	Files []struct {
		FilePath string `json:"filePath"`
		Hunks    []struct {
			OldStart int      `json:"oldStart"`
			NewStart int      `json:"newStart"`
			Lines    []string `json:"lines"`
		} `json:"hunks"`
		Created bool `json:"created"`
		Deleted bool `json:"deleted"`
	} `json:"files"`
	MoreFiles    int      `json:"moreFiles"`
	ChangedFiles []string `json:"changedFiles"`
	DeletedFiles []string `json:"deletedFiles"`
	Unavailable  bool     `json:"unavailable"`
	// Shared: another command ran in the repository at the same time.
	Shared bool `json:"shared"`
	// Skipped: no diff was taken for this git command.
	Skipped bool `json:"skipped"`
}

// Claude Code's texts and limits.
const (
	// bashDiffFileLines is how many diff lines of one file show before
	// ctrl+o.
	bashDiffFileLines = 40
	// bashDiffMorePaths is how many of the files without a diff are
	// named before ctrl+o.
	bashDiffMorePaths = 3
	// bashDiffMargin is the columns the view leaves free (the gutter
	// and Claude Code's right margin).
	bashDiffMargin = 12

	bashDiffShared    = "(another command ran in this repository at the same time; a change made by either may show under either result)"
	bashDiffTreeMoved = "(a git step in this command can move the working tree, so these may be its changes, not edits)"
	bashDiffExplain   = "(files that changed while this command ran, by the command or by another process; a convenience view, not a review or audit of the command)"
	bashDiffSkipped   = "(file diff skipped for this git command)"
)

// editDiffOf is the file-change view of a Bash call (nil: none).
func (v toolView) editDiffOf() *bashEditDiff {
	if v.name != "Bash" || v.result == nil {
		return nil
	}
	return resultOf(v.result).shell.EditDiff
}

// hasBashEditDiff reports whether a call's result carries a file-change
// view: such a call keeps its own row (Claude Code does not fold it into
// "Ran N shell commands").
func hasBashEditDiff(s *state.Session, callID string) bool {
	if s == nil || callID == "" {
		return false
	}
	res := s.ToolResult(callID)
	return res != nil && resultOf(res).shell.EditDiff != nil
}

// treeMovingGit are the git subcommands that can move the working tree.
var treeMovingGit = map[string]bool{
	"checkout": true, "switch": true, "stash": true, "pull": true, "merge": true, "rebase": true,
	"reset": true, "restore": true, "clean": true, "cherry-pick": true, "revert": true,
}

var shellCommandSep = regexp.MustCompile(`&&|\|\||[;|&\n()]`)

// gitMovesTree reports whether a step of the command is a git
// subcommand that can move the working tree (Claude Code's test: the
// file changes may then be git's, not edits).
func gitMovesTree(command string) bool {
	for _, step := range shellCommandSep.Split(command, -1) {
		f := strings.Fields(step)
		for len(f) > 0 && strings.Contains(f[0], "=") && !strings.HasPrefix(f[0], "-") {
			f = f[1:] // VAR=value before the program
		}
		if len(f) > 0 && f[0] == "sudo" {
			f = f[1:]
		}
		if len(f) < 2 || f[0] != "git" {
			continue
		}
		for i := 1; i < len(f); i++ {
			switch {
			case f[i] == "-C" || f[i] == "-c" || f[i] == "--git-dir" || f[i] == "--work-tree" || f[i] == "--namespace":
				i++ // an option with a value
				continue
			case strings.HasPrefix(f[i], "-"):
				continue
			}
			if treeMovingGit[f[i]] {
				return true
			}
			break
		}
	}
	return false
}

// firstBashEditDiff reports whether result is the first one of the
// session that carries a file-change view (it explains the view).
func firstBashEditDiff(s *state.Session, result *state.Item) bool {
	for _, it := range s.Items() {
		if it.Type != state.ItemToolResult {
			continue
		}
		if resultOf(it).shell.EditDiff != nil {
			return it.ID == result.ID
		}
	}
	return false
}

func filesWord(n int) string {
	if n == 1 {
		return "1 file"
	}
	return itoa(n) + " files"
}

// bashEditDiffRows are the rows of the file-change view of a finished
// Bash call (nil: it has none).
func bashEditDiffRows(v toolView, c RenderCtx) []sline {
	d := v.editDiffOf()
	if d == nil {
		return nil
	}
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	// Claude Code lays the view out in columns-12 cells beside the
	// gutter (2.1.337 code; live at 100 columns the notes wrap at 88,
	// and in the 2.1.336 session transcript a path breaks at 75 of 82
	// columns and a diff line at 73).
	avail := max(c.W-bashDiffMargin, 1)
	dc := c
	dc.W = max(c.W-bashDiffMargin+3, 1)
	var out []sline
	note := func(text string) {
		out = append(out, resultBlock(wrapSpans([]span{{text: text, sp: sub}}, avail, avail), c)...)
	}
	if d.Skipped || len(d.Files) == 0 && (d.Unavailable || d.Shared && d.MoreFiles == 0) {
		switch {
		case d.Skipped:
			note(bashDiffSkipped)
		case d.Unavailable && d.MoreFiles > 0 && d.Shared:
			note("(file diff unavailable for this command; " + filesWord(d.MoreFiles) + " changed in this repository while it ran, by it or by other commands)")
		case d.Unavailable && d.MoreFiles > 0:
			note("(file diff unavailable for this command; " + filesWord(d.MoreFiles) + " changed)")
		case d.Unavailable:
			note("(file diff unavailable for this command)")
		default:
			note(bashDiffShared)
		}
		return out
	}
	ws := c.S.Info().WorkspacePath
	show := func(p string) string {
		if !c.O.Detailed {
			p = relToWorkspace(p, ws)
		}
		return term.Sanitize(p, term.Inline)
	}
	treeMoved := gitMovesTree(argString(v.args, "command"))
	shown := map[string]bool{}
	for _, f := range d.Files {
		shown[f.FilePath] = true
		var groups []diffGroup
		added, removed := 0, 0
		for _, h := range f.Hunks {
			grp := diffGroup{oldStart: h.OldStart, newStart: h.NewStart}
			oldN, newN := 0, 0
			for _, l := range h.Lines {
				if l == "" {
					l = " "
				}
				op := diffOp{kind: l[0], text: term.Sanitize(l[1:], term.ToolOutput), oldN: oldN, newN: newN}
				switch l[0] {
				case '+':
					added++
					newN++
				case '-':
					removed++
					oldN++
				case ' ':
					oldN++
					newN++
				default:
					continue // "\ No newline at end of file"
				}
				grp.ops = append(grp.ops, op)
			}
			markWords(grp.ops)
			groups = append(groups, grp)
		}
		verb := "Updated"
		switch {
		case f.Created:
			verb = "Created"
		case f.Deleted:
			verb = "Deleted"
		}
		head := []span{plainSpan(verb + " "), {text: show(f.FilePath), sp: theme.Spec{Bold: true}}}
		if added > 0 {
			head = append(head, plainSpan(" "), span{text: "+" + itoa(added), sp: th.Spec(theme.DiffAddedMarker)})
		}
		if removed > 0 {
			head = append(head, plainSpan(" "), span{text: "-" + itoa(removed), sp: th.Spec(theme.DiffRemovedMarker)})
		}
		out = append(out, resultBlock(hardBreakWrap(head, avail), c)...)
		if treeMoved && !c.O.Detailed {
			continue // the header alone: the hunks may be git's
		}
		lang := f.FilePath
		if c.O.NoSyntax {
			lang = ""
		}
		for _, row := range diffGroupRowsLimit(groups, lang, bashDiffFileLines, dc) {
			out = append(out, sline{{text: row, raw: true}})
		}
	}
	if d.MoreFiles > 0 {
		text := filesWord(d.MoreFiles) + " changed (binary, mode only, too large, or hidden by a Read rule)"
		if len(d.Files) > 0 {
			text = g.Ellipsis + " +" + filesWord(d.MoreFiles) + " changed"
		}
		if d.Unavailable {
			text += " (part of the diff is unavailable)"
		}
		rows := wrapSpans([]span{{text: text, sp: sub}}, avail, avail)
		deleted := map[string]bool{}
		for _, p := range d.DeletedFiles {
			deleted[p] = true
		}
		named := 0
		for _, p := range d.ChangedFiles {
			if shown[p] {
				continue
			}
			if !c.O.Detailed && named == bashDiffMorePaths {
				break
			}
			named++
			row := []span{plainSpan(show(p))}
			if deleted[p] {
				row = append(row, span{text: " (deleted)", sp: sub})
			}
			rows = append(rows, hardBreakWrap(row, avail)...)
		}
		if rest := d.MoreFiles - named; named > 0 && rest > 0 {
			rows = append(rows, sline{{text: "+" + itoa(rest) + " more", sp: sub}})
		}
		out = append(out, resultBlock(rows, c)...)
	}
	if treeMoved {
		note(bashDiffTreeMoved)
	}
	if d.Shared {
		note(bashDiffShared)
	}
	if c.O.Detailed || firstBashEditDiff(c.S, v.result) {
		note(bashDiffExplain)
	}
	return out
}
