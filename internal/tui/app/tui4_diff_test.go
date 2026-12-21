package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/diffview"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

const calcDiff = `diff --git a/calc.go b/calc.go
index 1111111..2222222 100644
--- a/calc.go
+++ b/calc.go
@@ -1,4 +1,5 @@
 package calc

-func Add(a, b int) int { return a - b }
+// Add returns a+b.
+func Add(a, b int) int { return a + b }
`

func scriptDiff(l *daemonlink.FakeLink) {
	l.Handle("workspace.git_diff", func(p any) (any, error) {
		var q struct {
			Base string `json:"base"`
		}
		_ = daemonlink.Params(daemonlink.FakeCall{Args: []any{p}}, &q)
		base := "HEAD"
		if q.Base == "branch" {
			base = "origin/main"
		}
		return map[string]any{"is_repo": true, "base": base, "diff": calcDiff, "files": []map[string]any{
			{"path": "calc.go", "added": 2, "removed": 1},
			{"path": "notes/todo.md", "added": 3, "removed": 0, "untracked": true},
			{"path": "logo.png", "binary": true},
		}}, nil
	})
}

func diffFixture(t *testing.T) *fixture {
	f := newTUI4Fixture(t, withRecords(scriptDiff), append([]string{"workspace_git", "workspace_git_base"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	return f
}

// The side diff panel (REND-20): at 120 columns the dock stands right
// of the conversation; the narrower sizes hide it (Claude Code shows it
// from 110 columns).
func TestGoldenDiffDock(t *testing.T) {
	goldens(t, "diff-dock", diffFixture, func(f *fixture) {
		f.send(later(func(m *Model) tea.Cmd { return m.openDock(false) }))
	})
}

// dockLines are the dock's rows of the screen, without the divider.
func dockLines(t *testing.T, f *fixture) []string {
	t.Helper()
	lines, _ := f.m.Render(f.m.w, f.m.h)
	l := f.m.ti.lay
	if l.dockW == 0 {
		t.Fatalf("no dock:\n%s", f.screen())
	}
	var out []string
	for _, r := range lines[:l.dockH] {
		plain := []rune(term.StripANSI(r))
		if len(plain) < l.dockX+l.dockW || string(plain[l.dockX]) != "│" {
			t.Fatalf("row %q has no divider at %d", string(plain), l.dockX)
		}
		out = append(out, strings.TrimRight(string(plain[l.dockX+1:]), " "))
	}
	return out
}

func TestDiffDockShowsBesideTheConversation(t *testing.T) {
	f := diffFixture(t)
	f.send(tea.WindowSizeMsg{Width: 150, Height: 45})
	f.command("/diff")
	wantRecord(t, f, "diff", "", "Diff panel shown", "system", false)
	// Claude Code's widths: 45% of the terminal, at most 90, the
	// conversation keeps 70.
	for w, want := range map[int]int{100: 0, 109: 0, 110: 40, 120: 50, 130: 58, 144: 64, 150: 67, 160: 72, 180: 81, 199: 89, 200: 90, 240: 90} {
		if got := diffview.DockWidth(w); got != want {
			t.Errorf("DockWidth(%d) = %d, want %d", w, got, want)
		}
	}
	if l := f.m.ti.lay; func() bool { f.m.Render(150, 45); l = f.m.ti.lay; return l.dockW != 67 || l.dockX != 83 }() {
		t.Fatalf("dock at %d, %d wide", l.dockX, l.dockW)
	}
	rows := dockLines(t, f)
	want := []string{
		strings.Repeat(" ", 64) + "✕",
		"3 files changed +2 -1" + strings.Repeat(" ", 28) + "/diff to close",
		"",
		"calc.go" + strings.Repeat(" ", 53) + "+2 -1",
		"notes/todo.md",
		"logo.png",
		"",
		strings.Repeat("─", 65),
		"calc.go" + strings.Repeat(" ", 51) + "[ ask ]",
		strings.Repeat("─", 65),
		"  1  package calc",
		"  2",
		"  3 -func Add(a, b int) int { return a - b }",
		"  3 +// Add returns a+b.",
		"  4 +func Add(a, b int) int { return a + b }",
		"",
		strings.Repeat("─", 65),
		"notes/todo.md (untracked)" + strings.Repeat(" ", 33) + "[ ask ]",
		strings.Repeat("─", 65),
		"New file not yet staged.",
		"Run `git add :/notes/todo.md` to see line counts.",
		"",
		strings.Repeat("─", 65),
		"logo.png" + strings.Repeat(" ", 50) + "[ ask ]",
		strings.Repeat("─", 65),
		"Binary file - cannot display diff",
	}
	for i, w := range want {
		if rows[i] != w {
			t.Errorf("dock row %d = %q, want %q", i, rows[i], w)
		}
	}
	// The composer and the footer keep the terminal's width, and the
	// composer takes the keys.
	s := strings.Split(f.screen(), "\n")
	full := 0
	for _, r := range s {
		if strings.HasPrefix(r, "───") && term.Width(r) == 150 && !strings.Contains(r, "│") {
			full++
		}
	}
	if full != 2 {
		t.Errorf("the composer's rules do not span the terminal:\n%s", f.screen())
	}
	f.typeText("fix it")
	if f.m.comp.Value() != "fix it" {
		t.Fatalf("composer %q", f.m.comp.Value())
	}
	// The choice is kept (Claude Code's diffSidebarOpen).
	if !f.m.prefs.Bool(prefs.DiffSidebarOpen, false) {
		t.Fatal("diffSidebarOpen not saved")
	}
	// /diff again hides it.
	f.m.comp.SetValue("")
	f.command("/diff")
	wantRecord(t, f, "diff", "", "Diff panel hidden", "system", false)
	if f.m.Render(150, 45); f.m.ti.lay.dockW != 0 || f.m.prefs.Bool(prefs.DiffSidebarOpen, true) {
		t.Fatal("not hidden")
	}
	// Under 110 columns the panel is refused.
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/diff")
	wantRecord(t, f, "diff", "", "Resize your terminal to at least 110 columns to show the diff panel", "system", false)
}

// An open dock hides under 110 columns and returns when the terminal
// widens again.
func TestDiffDockHidesWhenNarrow(t *testing.T) {
	f := diffFixture(t)
	f.command("/diff")
	if f.m.Render(120, 40); f.m.ti.lay.dockW != 50 {
		t.Fatalf("dock %d", f.m.ti.lay.dockW)
	}
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	if f.m.Render(100, 40); f.m.ti.lay.dockW != 0 || strings.Contains(f.screen(), "/diff to close") {
		t.Fatalf("dock under 110 columns:\n%s", f.screen())
	}
	f.send(tea.WindowSizeMsg{Width: 130, Height: 40})
	if f.m.Render(130, 40); f.m.ti.lay.dockW != 58 {
		t.Fatalf("dock after widening: %d", f.m.ti.lay.dockW)
	}
}

// ctrl+x b walks the modes (app:cycleDiffBase): this session,
// uncommitted, branch; the mode is kept (diffSidebarBaseMode).
func TestDiffDockCyclesBase(t *testing.T) {
	f := diffFixture(t)
	f.command("/diff")
	f.mustNotContain("uncommitted (vs HEAD)", "branch vs")
	f.key("ctrl+x")
	f.key("b")
	f.mustContain("uncommitted (vs HEAD)")
	f.key("ctrl+x")
	f.key("b")
	f.mustContain("branch vs origin/main")
	var p struct {
		Base string `json:"base"`
	}
	lastParams(t, f.link, "workspace.git_diff", &p)
	if p.Base != "branch" || f.m.prefs.String(prefs.DiffSidebarBaseMode) != diffview.ModeBranch {
		t.Fatalf("base %q, saved %q", p.Base, f.m.prefs.String(prefs.DiffSidebarBaseMode))
	}
	// Without a base branch the daemon answers with HEAD.
	f.link.Handle("workspace.git_diff", func(any) (any, error) {
		return map[string]any{"is_repo": true, "base": "HEAD", "files": []map[string]any{}}, nil
	})
	f.key("ctrl+x")
	f.key("b")
	f.mustContain("No changes this session")
	f.key("ctrl+x")
	f.key("b")
	f.mustContain("uncommitted (vs HEAD)", "No uncommitted changes")
	f.key("ctrl+x")
	f.key("b")
	f.mustContain("vs HEAD (no base branch)")
	// The chord is Claude Code's, in its DiffPanel context.
	if ks := f.m.keys.KeysFor(keymap.DiffPanel, keymap.AppCycleDiffBase); len(ks) != 1 || ks[0] != "ctrl+x b" {
		t.Fatalf("keys %v", ks)
	}
}

// ctrl+↑/↓ scroll the file list when it has more than eight files; a
// click on ✕ closes the dock and one on [ ask ] puts the file's diff in
// the prompt.
func TestDiffDockFileListAndMouse(t *testing.T) {
	f := diffFixture(t)
	f.link.Handle("workspace.git_diff", func(any) (any, error) {
		var files []map[string]any
		for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"} {
			files = append(files, map[string]any{"path": n + ".txt", "added": 1})
		}
		files = append(files, map[string]any{"path": "calc.go", "added": 2, "removed": 1})
		return map[string]any{"is_repo": true, "base": "HEAD", "diff": calcDiff, "files": files}, nil
	})
	f.command("/diff")
	f.mustContain("12 files changed +13 -1", "h.txt", "↓ 4 more below (ctrl+↓ to scroll)")
	f.key("ctrl+down")
	f.mustContain("↑ 3 more above", "k.txt", "↓ 1 more below")
	f.key("ctrl+down")
	f.mustContain("↑ 4 more above", "calc.go")
	f.mustNotContain("more below")
	f.key("ctrl+up")
	f.key("ctrl+up")
	f.mustNotContain("more above")
	if !f.m.o.Term.MouseClicks {
		return
	}
	f.m.Render(120, 40)
	l := f.m.ti.lay
	f.send(tea.MouseClickMsg{X: l.dockX + l.dockW - 2, Y: 0, Button: tea.MouseLeft})
	wantRecord(t, f, "diff", "", "Diff panel hidden", "system", false)
}

func TestDiffNotARepoAndGates(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("workspace.git_diff", map[string]any{"is_repo": false, "reason": "no .git directory"})
	}), append([]string{"workspace_git"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/diff")
	wantRecord(t, f, "diff", "", "The diff panel shows git changes — the current directory isn't in a git repository", "system", false)
	if f.m.Render(120, 40); f.m.ti.lay.dockW != 0 {
		t.Fatal("opened outside git")
	}
	g := newTUI4Fixture(t, nil)
	g.command("/diff")
	if !strings.Contains(g.toastText(), "workspace_git") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
}

// scriptRepos answers workspace.git_diff for a session of repositories:
// each has its own file; start reports whether the start folder is in
// one.
func scriptRepos(start bool, names ...string) func(l *daemonlink.FakeLink) {
	return func(l *daemonlink.FakeLink) {
		l.Handle("workspace.git_diff", func(p any) (any, error) {
			var q struct {
				Repo  string `json:"repo"`
				Repos bool   `json:"repos"`
			}
			_ = daemonlink.Params(daemonlink.FakeCall{Args: []any{p}}, &q)
			var repos []map[string]any
			known := q.Repo == ""
			for _, n := range names {
				repos = append(repos, map[string]any{"path": "/w/" + n, "root": "/w/" + n, "name": n})
				known = known || q.Repo == "/w/"+n
			}
			if !known {
				return nil, &daemonlink.RPCError{Code: -32602, Message: "repo is not a git repository of this session"}
			}
			out := map[string]any{"is_repo": true, "base": "HEAD", "files": []map[string]any{}}
			if q.Repos {
				out["repos"] = repos
			}
			switch {
			case q.Repo == "" && !start:
				out = map[string]any{"is_repo": false, "reason": "the workspace is not a git repository", "repos": repos}
			case q.Repo != "" && q.Repo != "/w/"+names[0]:
				out["repo"] = q.Repo
				out["files"] = []map[string]any{{"path": strings.TrimPrefix(q.Repo, "/w/") + ".go", "added": 1}}
			}
			return out, nil
		})
	}
}

// D352-04, Claude Code 2.1.352 (live, captures cc-2.1.353/diff-tabs
// 01, 05, 06): with more than one repository in the session the dock's
// second row holds a tab for each, the shown one bold in reverse video;
// an empty repository reads "No changes this session" and "Pick another
// repository"; a click on a tab shows that repository; one repository
// has no tabs.
func TestDiffDockRepositoryTabs(t *testing.T) {
	feats := append([]string{"workspace_git", "workspace_git_base", "workspace_git_repos"}, recFeatures...)
	f := newTUI4Fixture(t, withRecords(scriptRepos(true, "main", "other")), feats...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/diff")
	wantRecord(t, f, "diff", "", "Diff panel shown", "system", false)
	rows := dockLines(t, f)
	if strings.TrimRight(rows[1], " ") != " main   other" || strings.TrimSpace(rows[2]) != "/diff to close" {
		t.Fatalf("tab row:\n%s", strings.Join(rows[:4], "\n"))
	}
	f.mustContain("No changes this session", "Pick another repository")
	var p struct {
		Repo  string `json:"repo"`
		Repos bool   `json:"repos"`
	}
	lastParams(t, f.link, "workspace.git_diff", &p)
	if p.Repo != "" || !p.Repos {
		t.Fatalf("first read: %+v", p)
	}
	raw, _ := f.m.Render(120, 40)
	if !strings.Contains(strings.Join(raw, "\n"), "\x1b[1;7") && !strings.Contains(strings.Join(raw, "\n"), "\x1b[7;1") {
		t.Fatalf("the shown tab is not bold in reverse video")
	}
	if !f.m.o.Term.MouseClicks {
		t.Skip("no mouse in this fixture")
	}
	l := f.m.ti.lay
	// " main " takes columns 1-6 of the dock, " other " columns 8-14.
	f.send(tea.MouseClickMsg{X: l.dockX + 9, Y: 1, Button: tea.MouseLeft})
	lastParams(t, f.link, "workspace.git_diff", &p)
	if p.Repo != "/w/other" {
		t.Fatalf("click on the second tab read %q", p.Repo)
	}
	f.mustContain("1 file changed +1", "other.go")
	f.mustNotContain("Pick another repository")
	if st := dockUI(f.m); st.dock.Repo != 1 || st.repo != "/w/other" {
		t.Fatalf("shown repository %d %q", st.dock.Repo, st.repo)
	}
	// A click beside the tabs, and one on the shown tab, change nothing.
	n := len(f.link.CallsTo("workspace.git_diff"))
	f.send(tea.MouseClickMsg{X: l.dockX + 30, Y: 1, Button: tea.MouseLeft})
	f.send(tea.MouseClickMsg{X: l.dockX + 9, Y: 1, Button: tea.MouseLeft})
	if len(f.link.CallsTo("workspace.git_diff")) != n {
		t.Fatal("a click that picks no other tab read the diff")
	}
	f.send(tea.MouseClickMsg{X: l.dockX + 2, Y: 1, Button: tea.MouseLeft})
	f.mustContain("No changes this session", "Pick another repository")

	// One repository: no tab row, no "Pick another repository".
	one := newTUI4Fixture(t, withRecords(scriptRepos(true, "main")), feats...)
	one.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	one.command("/diff")
	if rows := dockLines(t, one); strings.TrimSpace(rows[1]) != "/diff to close" {
		t.Fatalf("one repository:\n%s", strings.Join(rows[:3], "\n"))
	}
	one.mustNotContain("Pick another repository")
}

// D352-04 (captures cc-2.1.353/diff-tabs 03): in a start folder that is
// not in a repository but holds some, /diff opens with a tab for each
// and shows the first; 2.1.351 refused.
func TestDiffDockFolderOfRepositories(t *testing.T) {
	feats := append([]string{"workspace_git", "workspace_git_repos"}, recFeatures...)
	f := newTUI4Fixture(t, withRecords(scriptRepos(false, "r1", "r2")), feats...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/diff")
	wantRecord(t, f, "diff", "", "Diff panel shown", "system", false)
	if rows := dockLines(t, f); strings.TrimRight(rows[1], " ") != " r1   r2" {
		t.Fatalf("tab row:\n%s", strings.Join(rows[:4], "\n"))
	}
	if st := dockUI(f.m); st.repo != "/w/r1" || st.dock.Repo != 0 {
		t.Fatalf("shown repository %q", st.repo)
	}
	// None inside either: the refusal stays.
	g := newTUI4Fixture(t, withRecords(scriptRepos(false)), feats...)
	g.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	g.command("/diff")
	wantRecord(t, g, "diff", "", "The diff panel shows git changes — the current directory isn't in a git repository", "system", false)
}

// Claude Code 2.1.353 (live at 120 columns, captures cc-2.1.353/diff-tabs
// 07): tabs that do not fit in a row go on the next one, and a name
// wider than the row is cut at its end; 2.1.352 kept one row and cut
// the names' starts.
func TestDiffDockLongRepositoryNames(t *testing.T) {
	feats := append([]string{"workspace_git", "workspace_git_repos"}, recFeatures...)
	f := newTUI4Fixture(t, withRecords(scriptRepos(false, "a-very-long-repository-name-number-one",
		"a-very-long-repository-name-number-three-and-more", "a-very-long-repository-name-number-two", "short")), feats...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/diff")
	rows := dockLines(t, f)
	for i, want := range []string{" a-very-long-repository-name-number-one", " a-very-long-repository-name-number-three-and-…",
		" a-very-long-repository-name-number-two   short", "                                /diff to close"} {
		if got := strings.TrimRight(rows[1+i], " "); got != want {
			t.Fatalf("row %d: %q, want %q\n%s", 1+i, got, want, strings.Join(rows[:6], "\n"))
		}
	}
	if !f.m.o.Term.MouseClicks {
		return
	}
	l := f.m.ti.lay
	f.send(tea.MouseClickMsg{X: l.dockX + 45, Y: 3, Button: tea.MouseLeft}) // "short", on the third tab row
	if st := dockUI(f.m); st.repo != "/w/short" || st.dock.Repo != 3 {
		t.Fatalf("click on a wrapped tab: %q %d", st.repo, st.dock.Repo)
	}
}

// The panel with a tab for each repository of the session (D352-04).
func TestGoldenDiffDockTabs(t *testing.T) {
	mk := func(t *testing.T) *fixture {
		f := newTUI4Fixture(t, withRecords(scriptRepos(true, "main", "other")),
			append([]string{"workspace_git", "workspace_git_base", "workspace_git_repos"}, recFeatures...)...)
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		return f
	}
	goldens(t, "diff-dock-tabs", mk, func(f *fixture) {
		f.send(later(func(m *Model) tea.Cmd { return m.openDock(false) }))
	})
}
