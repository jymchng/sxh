package linear

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// /diff in linear mode (D345-29, OWN-034: Claude Code's screen-reader
// mode says what is selected in /diff). The uncommitted changes
// (workspace.git_diff) are a numbered list of files; a number reads that
// file's changes aloud, after saying which file was chosen:
//
//	diff: 2 files changed, +5 -1
//	  1. a.go (+3 -1)
//	  2. new.txt (new file, +2)
//	Type a number and Enter to read a file's changes. Enter alone closes the list.
//	Selected: a.go, file 1 of 2, 3 added, 1 removed
//	  @@ -1,3 +1,5 @@
//	  + added line
//	  - removed line

// DiffFile is one changed file of workspace.git_diff.
type DiffFile struct {
	Path      string `json:"path"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Binary    bool   `json:"binary"`
	Untracked bool   `json:"untracked"`
	Truncated bool   `json:"truncated"`
}

// Diff is the workspace.git_diff result.
type Diff struct {
	IsRepo    bool       `json:"is_repo"`
	Reason    string     `json:"reason"`
	Base      string     `json:"base"`
	Diff      string     `json:"diff"`
	Files     []DiffFile `json:"files"`
	Truncated bool       `json:"truncated"`
	// Repo and Repos (feature workspace_git_repos): the repository
	// read ("": the start folder's) and the session's repositories.
	Repo  string     `json:"repo"`
	Repos []DiffRepo `json:"repos"`
}

// DiffRepo is one repository of the session (Claude Code 2.1.352's
// /diff tabs).
type DiffRepo struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// shown is the index of the repository d was read from.
func (d Diff) shown() int {
	for i, r := range d.Repos {
		if r.Path == d.Repo {
			return i
		}
	}
	return 0
}

// diffMaxLines caps the lines read for one file; a screen reader reads
// every line, so a long file is cut with a count of what is left.
const diffMaxLines = 200

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func (f DiffFile) summary() string {
	path := term.Sanitize(f.Path, term.Inline)
	var notes []string
	if f.Untracked {
		notes = append(notes, "new file")
	}
	switch {
	case f.Binary:
		notes = append(notes, "binary")
	default:
		c := "+" + strconv.Itoa(f.Added)
		if f.Removed > 0 || !f.Untracked {
			c += " -" + strconv.Itoa(f.Removed)
		}
		notes = append(notes, c)
	}
	return path + " (" + strings.Join(notes, ", ") + ")"
}

// ShowDiff prints the changed files and opens the list: the next typed
// numbers choose a file.
func (p *Printer) ShowDiff(d Diff) {
	p.diff = nil
	// Claude Code 2.1.352 has a tab for each repository of the session:
	// here the repositories are a numbered line, and "r" with a number
	// reads another one.
	repos := func() {
		if len(d.Repos) < 2 {
			return
		}
		var names []string
		for i, r := range d.Repos {
			names = append(names, fmt.Sprintf("r%d %s", i+1, term.Sanitize(r.Name, term.Inline)))
		}
		k := d.shown()
		p.line("", fmt.Sprintf("Repository %d of %d, %s. Type r and a number, then Enter, for another: %s.",
			k+1, len(d.Repos), term.Sanitize(d.Repos[k].Name, term.Inline), strings.Join(names, ", ")))
		p.diff = &d
	}
	switch {
	case !d.IsRepo:
		p.line("diff:", "the current directory isn't in a git repository")
		return
	case len(d.Files) == 0:
		p.line("diff:", "no uncommitted changes")
		repos()
		return
	}
	add, rem := 0, 0
	for _, f := range d.Files {
		add, rem = add+f.Added, rem+f.Removed
	}
	head := fmt.Sprintf("%s changed, +%d -%d", plural(len(d.Files), "file", "files"), add, rem)
	if d.Truncated {
		head += " (the list is cut short)"
	}
	p.line("diff:", head)
	for i, f := range d.Files {
		p.line("", fmt.Sprintf("  %d. %s", i+1, f.summary()))
	}
	p.line("", "Type a number and Enter to read a file's changes. Enter alone closes the list.")
	repos()
	p.diff = &d
}

// DiffOpen reports whether the /diff list is taking typed numbers.
func (p *Printer) DiffOpen() bool { return p.diff != nil }

// fileHunks returns the hunk lines of path in a unified diff.
func fileHunks(diff, path string) []string {
	var out []string
	in, body := false, false
	for _, l := range strings.Split(diff, "\n") {
		if strings.HasPrefix(l, "diff --git ") {
			in = strings.HasSuffix(l, " b/"+path) || strings.HasSuffix(l, " b/"+path+`"`)
			body = false
			continue
		}
		if !in {
			continue
		}
		if strings.HasPrefix(l, "@@") {
			body = true
		}
		if body {
			out = append(out, l)
		}
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// inputDiff takes one typed line while the /diff list is open; it
// reports whether the line was for the list.
func (p *Printer) inputDiff(line string) bool {
	d := p.diff
	if line == "" {
		p.diff = nil
		p.line("diff:", "closed")
		return true
	}
	if len(d.Repos) > 1 && len(line) > 1 && (line[0] == 'r' || line[0] == 'R') && isNumeric(line[1:]) {
		k, err := strconv.Atoi(line[1:])
		if err != nil || k < 1 || k > len(d.Repos) {
			p.invalid(len(d.Repos))
			return true
		}
		p.line("Selected:", fmt.Sprintf("%s, repository %d of %d", term.Sanitize(d.Repos[k-1].Name, term.Inline), k, len(d.Repos)))
		if p.DiffRepo != nil {
			p.DiffRepo(d.Repos[k-1].Path)
		}
		return true
	}
	if !isNumeric(line) || len(d.Files) == 0 {
		p.diff = nil // a prompt or a command: the list is done
		return false
	}
	k, err := strconv.Atoi(line)
	if err != nil || k < 1 || k > len(d.Files) {
		p.invalid(len(d.Files))
		return true
	}
	f := d.Files[k-1]
	what := fmt.Sprintf("%s, file %d of %d", term.Sanitize(f.Path, term.Inline), k, len(d.Files))
	switch {
	case f.Binary:
		what += ", binary file"
	default:
		if f.Untracked {
			what += ", new file"
		}
		what += fmt.Sprintf(", %d added, %d removed", f.Added, f.Removed)
	}
	p.line("Selected:", what)
	lines := fileHunks(d.Diff, f.Path)
	if len(lines) == 0 && !f.Binary {
		p.line("", "  (no lines to show)")
	}
	for i, l := range lines {
		if i == diffMaxLines {
			p.line("", fmt.Sprintf("  … %s more", plural(len(lines)-i, "line", "lines")))
			break
		}
		l = term.Sanitize(l, term.Inline)
		switch {
		case strings.HasPrefix(l, "+"), strings.HasPrefix(l, "-"):
			l = l[:1] + " " + l[1:]
		case strings.HasPrefix(l, " "):
			l = " " + l
		}
		p.line("", "  "+l)
	}
	if f.Truncated {
		p.line("", "  (this file's changes are cut short)")
	}
	return true
}
