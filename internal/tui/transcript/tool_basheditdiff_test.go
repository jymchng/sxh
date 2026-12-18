package transcript

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// bashWithDiff adds a finished Bash call whose result carries diff.
func bashWithDiff(f *fx, turn, callID, command, output string, diff map[string]any) {
	f.call(turn, callID, "Bash", map[string]any{"command": command})
	f.toolStarted(turn, callID, "Bash")
	content := map[string]any{"call_id": callID, "output": map[string]any{"output": output, "is_error": false}, "cwd": "/home/dev/src/calc"}
	if diff != nil {
		content["bashEditDiff"] = diff
	}
	f.item(turn, state.ItemToolResult, content)
	f.toolEnded(turn, callID, "Bash", false)
}

func diffFile(path string, created, deleted bool, oldStart, newStart int, lines ...string) map[string]any {
	return map[string]any{"filePath": path, "created": created, "deleted": deleted,
		"hunks": []map[string]any{{"oldStart": oldStart, "oldLines": 0, "newStart": newStart, "newLines": 0, "lines": lines}}}
}

// OWN-014 P10: the files a Bash call changed are drawn under its output
// as Claude Code 2.1.341 draws them (capture
// cc-2.1.341/bash-edit-diff/edit.txt): one `⎿` block per file, the first
// view of the session explained, and the call not folded into a group.
func TestBashEditDiffRows(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "cap-bashedit go")
	bashWithDiff(f, "T1", "c1", "printf x > tracked.txt && echo new > created.txt && rm gone.txt && echo done", "done\n", map[string]any{
		"files": []map[string]any{
			diffFile("/home/dev/src/calc/created.txt", true, false, 0, 1, "+new"),
			diffFile("/home/dev/src/calc/gone.txt", false, true, 1, 0, "-bye"),
			diffFile("/home/dev/src/calc/tracked.txt", false, false, 1, 1, " line one", "-line two", "+line 2 changed", " line three", " line four"),
		},
		"moreFiles": 0,
	})
	f.assistant("T1", "Files changed.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	o.Now = f.at
	scr := screenText(m, f.s, 100, 30, o)
	want := `● Bash(printf x > tracked.txt && echo new > created.txt && rm gone.txt && echo done)
  ⎿  done
  ⎿  Created created.txt +1
      1 +new
  ⎿  Deleted gone.txt -1
      1 -bye
  ⎿  Updated tracked.txt +1 -1
      1  line one
      2 -line two
      2 +line 2 changed
      3  line three
      4  line four
  ⎿  (files that changed while this command ran, by the command or by another process; a
     convenience view, not a review or audit of the command)`
	if !strings.Contains(trimRows(scr), want) {
		t.Fatalf("file-change view:\n%s\nwant:\n%s", scr, want)
	}
	if strings.Contains(scr, "Ran 1 shell command") {
		t.Fatalf("the call was folded:\n%s", scr)
	}
	// Styles: the path bold, the counts in the diff colours, the note dim.
	raw := strings.Join(m.View(f.s, 100, 30, o), "\n")
	th := o.Theme
	for _, part := range []string{"Updated \x1b[1mtracked.txt\x1b[m " + th.Render(theme.DiffAddedMarker, "+1") + " " + th.Render(theme.DiffRemovedMarker, "-1"),
		th.Render(theme.Subtle, "convenience view, not a review or audit of the command)")} {
		if !strings.Contains(raw, part) {
			t.Fatalf("missing %q in:\n%q", part, raw)
		}
	}
	// The detailed view names the files by their full paths.
	o.Detailed = true
	if scr = screenText(m, f.s, 100, 40, o); !strings.Contains(scr, "⎿ \u00a0Updated /home/dev/src/calc/tracked.txt +1 -1") {
		t.Fatalf("detailed view:\n%s", scr)
	}
}

func trimRows(s string) string {
	ls := strings.Split(s, "\n")
	for i, l := range ls {
		ls[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(ls, "\n")
}

// Files beyond the shown ones, a git step that can move the tree, and
// the explanation only under the session's first view (captures
// bash-edit-diff/many.txt, git.txt).
func TestBashEditDiffMoreFilesAndGitStep(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "go")
	seq := make([]string, 45)
	for i := range seq {
		seq[i] = "+" + itoa(i+1)
	}
	changed := []string{"/home/dev/src/calc/many1.txt"}
	for i := 6; i <= 10; i++ {
		changed = append(changed, "/home/dev/src/calc/many"+itoa(i)+".txt")
	}
	bashWithDiff(f, "T1", "c1", "for i in 1 2; do seq 1 45 > many$i.txt; done", "", map[string]any{
		"files":        []map[string]any{diffFile("/home/dev/src/calc/many1.txt", true, false, 0, 1, seq...)},
		"moreFiles":    5,
		"changedFiles": changed,
		"deletedFiles": []string{"/home/dev/src/calc/many7.txt"},
	})
	bashWithDiff(f, "T1", "c2", "echo more >> tracked.txt && git checkout -q -b other && echo ok", "ok\n", map[string]any{
		"files":     []map[string]any{diffFile("/home/dev/src/calc/tracked.txt", false, false, 2, 2, " line two", " line three", " line four", "+more")},
		"moreFiles": 0,
	})
	bashWithDiff(f, "T1", "c3", "git stash", "", map[string]any{"files": []map[string]any{}, "moreFiles": 0, "skipped": true})
	bashWithDiff(f, "T1", "c4", "make", "", map[string]any{"files": []map[string]any{}, "moreFiles": 2, "unavailable": true})
	bashWithDiff(f, "T1", "c5", "make", "", map[string]any{"files": []map[string]any{}, "moreFiles": 1})
	f.assistant("T1", "Done.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	o.Now = f.at
	scr := trimRows(screenText(m, f.s, 100, 90, o))
	for _, want := range []string{
		// No `(No output)` above the files; 40 lines of a file, then the rest behind ctrl+o.
		"● Bash(for i in 1 2; do seq 1 45 > many$i.txt; done)\n  ⎿ \u00a0Created many1.txt +45\n       1 +1\n",
		"      40 +40\n     … +5 lines (ctrl+o to expand)\n  ⎿ \u00a0… +5 files changed\n     many6.txt\n     many7.txt (deleted)\n     many8.txt\n     +2 more\n  ⎿ \u00a0(files that changed while this command ran,",
		// A git step: the header alone, the note, and no second explanation.
		"  ⎿ \u00a0ok\n  ⎿ \u00a0Updated tracked.txt +1\n  ⎿ \u00a0(a git step in this command can move the working tree, so these may be its changes, not\n     edits)\n\n",
		"● Bash(git stash)\n  ⎿ \u00a0(file diff skipped for this git command)\n",
		"  ⎿ \u00a0(file diff unavailable for this command; 2 files changed)\n",
		"  ⎿ \u00a01 file changed (binary, mode only, too large, or hidden by a Read rule)\n",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q in:\n%s", want, scr)
		}
	}
	if n := strings.Count(scr, "convenience view"); n != 1 {
		t.Fatalf("the view is explained %d times:\n%s", n, scr)
	}
	// ctrl+o: every line, every path, the hunks of the git step and the
	// explanation under each view.
	o.Detailed = true
	scr = trimRows(screenText(m, f.s, 100, 200, o))
	for _, want := range []string{"      45 +45\n  ⎿ \u00a0… +5 files changed\n", "/home/dev/src/calc/many10.txt\n  ⎿ \u00a0(files that changed",
		"  ⎿ \u00a0Updated /home/dev/src/calc/tracked.txt +1\n      2  line two\n      3  line three\n      4  line four\n      5 +more\n  ⎿ \u00a0(a git step"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("detailed: missing %q in:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "+2 more") || strings.Count(scr, "convenience view") != 3 {
		t.Fatalf("detailed view:\n%s", scr)
	}
}

// OWN-022: the bashEditDiff values the daemon sets for a skipped git
// command and for commands that shared the repository (the texts
// internal/application's TestEditDiffSkippedAndShared checks byte for
// byte) reach the transcript with those fields and draw Claude Code's
// notes.
func TestBashEditDiffDaemonSharedSkipped(t *testing.T) {
	const (
		skipped     = `{"files":[],"moreFiles":0,"skipped":true}`
		sharedEmpty = `{"files":[],"moreFiles":0,"shared":true}`
		sharedDiff  = `{"files":[{"filePath":"/home/dev/src/calc/b.txt","hunks":[{"oldStart":0,"oldLines":0,"newStart":1,"newLines":1,"lines":["+new"]}],"created":true}],"moreFiles":0,"changedFiles":["/home/dev/src/calc/b.txt"],"changedLines":[{"added":1,"removed":0}],"createdFiles":["/home/dev/src/calc/b.txt"],"shared":true}`
	)
	for _, raw := range []string{skipped, sharedEmpty, sharedDiff} {
		var d shellData
		if err := json.Unmarshal([]byte(`{"bashEditDiff":`+raw+`}`), &d); err != nil || d.EditDiff == nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		if d.EditDiff.Skipped != strings.Contains(raw, `"skipped":true`) || d.EditDiff.Shared != strings.Contains(raw, `"shared":true`) {
			t.Fatalf("decoded %+v from %s", d.EditDiff, raw)
		}
	}
	asMap := func(raw string) map[string]any {
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "go")
	bashWithDiff(f, "T1", "c1", "git checkout .", "Updated 1 path from the index\n", asMap(skipped))
	bashWithDiff(f, "T1", "c2", "sleep 1", "", asMap(sharedEmpty))
	bashWithDiff(f, "T1", "c3", "echo new > b.txt", "", asMap(sharedDiff))
	f.assistant("T1", "Done.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	o.Now = f.at
	scr := trimRows(screenText(m, f.s, 100, 60, o))
	const note = "  ⎿ \u00a0(another command ran in this repository at the same time; a change made by either may\n     show under either result)\n"
	for _, want := range []string{
		"● Bash(git checkout .)\n  ⎿ \u00a0Updated 1 path from the index\n  ⎿ \u00a0(file diff skipped for this git command)\n",
		"● Bash(sleep 1)\n" + note,
		"● Bash(echo new > b.txt)\n  ⎿ \u00a0Created b.txt +1\n      1 +new\n" + note,
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q in:\n%s", want, scr)
		}
	}
}

func TestGitMovesTree(t *testing.T) {
	for cmd, want := range map[string]bool{
		"git checkout main":                 true,
		"echo x && git -C sub switch -c b":  true,
		"sudo git reset --hard":             true,
		"cd a; git stash pop | cat":         true,
		"GIT_PAGER=cat git cherry-pick abc": true,
		"git status":                        false,
		"git log --grep checkout":           false,
		"echo git checkout":                 false,
		"git commit -m 'merge things'":      false,
		"ls":                                false,
	} {
		if got := gitMovesTree(cmd); got != want {
			t.Errorf("gitMovesTree(%q) = %v", cmd, got)
		}
	}
}
