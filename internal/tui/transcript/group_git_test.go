package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// REND-24: what a shell command did with git, read from the command and
// its output (Claude Code 2.1.337 tan; outputs as git and gh print them).
func TestParseGitOps(t *testing.T) {
	type want struct {
		commit, kind, push, ref, action, pr string
	}
	for _, c := range []struct {
		name, cmd, out string
		want           want
	}{
		{"commit", `git add a.txt && git commit -m 'probe commit'`, "[master 1abb2b9] probe commit\n 1 file changed, 1 insertion(+)\n", want{commit: "1abb2b9", kind: "committed"}},
		{"root commit", `git commit -m init`, "[main (root-commit) 0a1b2c3] init\n", want{commit: "0a1b2c3", kind: "committed"}},
		{"detached", `git -C /w commit -m x`, "[detached HEAD 9f8e7d6] x\n", want{commit: "9f8e7d6", kind: "committed"}},
		{"amend", `git commit --amend --no-edit`, "[feat/x 1234abc] subject\n Date: now\n", want{commit: "1234abc", kind: "amended"}},
		{"cherry-pick", `git cherry-pick abc1234`, "[main 77aa88b] picked\n", want{commit: "77aa88b", kind: "cherry-picked"}},
		{"commit failed", `git commit -m x`, "nothing to commit, working tree clean\n", want{}},
		{"not a commit", `echo '[main 1234abc] x'`, "[main 1234abc] x\n", want{}},
		{"push", `git push origin main`, "To github.com:o/r.git\n   1abb2b9..46655a5  main -> main\n", want{push: "main"}},
		{"push new branch", `git push -u origin feat`, "remote: hint\nTo github.com:o/r.git\n * [new branch]      feat -> feat\nbranch 'feat' set up to track 'origin/feat'.\n", want{push: "feat"}},
		{"push dry run", `git push --dry-run origin main`, "To github.com:o/r.git\n   1abb2b9..46655a5  main -> main\n", want{}},
		{"push up to date", `git push`, "Everything up-to-date\n", want{}},
		{"fetch is no push", `git push || git fetch`, " * [new branch]      main -> origin/main\n", want{}},
		{"commit and push", `git commit -qm x; git push`, "[main abcd123] x\nTo h:o/r\n   a1b2c3d..abcd123  main -> main\n", want{commit: "abcd123", kind: "committed", push: "main"}},
		{"merge", `git checkout -q - && git merge --no-ff side -m merged`, "Merge made by the 'ort' strategy.\n", want{ref: "side", action: "merged"}},
		{"merge ff", `git merge origin/main`, "Updating a..b\nFast-forward\n", want{ref: "origin/main", action: "merged"}},
		{"merge message first", `git merge -m "the message" feature`, "Merge made by the 'ort' strategy.\n", want{ref: "feature", action: "merged"}},
		{"merge-base", `git merge-base a b`, "Fast-forward", want{}},
		{"merge up to date", `git merge side`, "Already up to date.\n", want{}},
		{"rebase", `git rebase main`, "Successfully rebased and updated refs/heads/feat.\n", want{ref: "main", action: "rebased"}},
		{"rebase --onto value", `git rebase -s ours main`, "Successfully rebased and updated refs/heads/feat.\n", want{ref: "main", action: "rebased"}},
		{"pr create", `gh pr create --title t --body b`, "https://github.com/o/r/pull/12\n", want{pr: "created PR #12 https://github.com/o/r/pull/12"}},
		{"pr merge", `gh pr merge 12 --squash`, "✓ Squashed and merged pull request o/r#12 (title)\n", want{pr: "merged PR #12 "}},
		{"pr merge auto", `gh pr merge 12 --auto`, "✓ Pull request o/r#12 will be automatically merged when all requirements are met\n", want{pr: "enabled auto-merge on PR #12 "}},
		{"pr already merged", `gh pr merge 12`, "! Pull request o/r#12 was already merged\n", want{}},
		{"pr close failed", `gh pr close 12`, "X Pull request o/r#12 could not be closed\n", want{}},
		{"pr ready undo", `gh pr ready 7 --undo`, "✓ Pull request o/r#7 is converted to \"draft\"\n", want{pr: "marked draft PR #7 "}},
		{"pr comment", `gh pr comment 3 -b hi`, "https://github.com/o/r/pull/3#issuecomment-1\n", want{pr: "commented on PR #3 https://github.com/o/r/pull/3"}},
		{"mr create", `glab mr create -t x`, "https://gitlab.com/g/p/-/merge_requests/5\n", want{pr: "created MR !5 https://gitlab.com/g/p/-/merge_requests/5"}},
		{"gh api create", `gh api repos/o/r/pulls -f title=x -f head=b -f base=main`, "{\"html_url\": \"https://github.com/o/r/pull/44\", \"number\": 44}\n", want{pr: "created PR #44 https://github.com/o/r/pull/44"}},
		{"gh api error", `gh api repos/o/r/pulls -f title=x`, "gh: Validation Failed (HTTP 422)\n{\"documentation_url\": \"x\"}", want{}},
		{"plain", `ls -la`, "a.txt\n", want{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := parseGitOps(c.cmd, c.out)
			var got want
			if o.commit != nil {
				got.commit, got.kind = o.commit.sha, o.commit.kind
			}
			got.push = o.push
			if o.branch != nil {
				got.ref, got.action = o.branch.ref, o.branch.action
			}
			if o.pr != nil {
				got.pr = prVerbs[o.pr.action] + " " + o.pr.label() + " " + o.pr.url
			}
			if got != c.want {
				t.Fatalf("parseGitOps(%q)\n got %+v\nwant %+v", c.cmd, got, c.want)
			}
		})
	}
}

// The label of Claude Code 2.1.346 (live, captures
// cc-2.1.346/tool-groups/done.txt): `Committed 1abb2b9, merged side,
// read 1 file, listed 1 directory`. A git command is not a "shell
// command", the hooks' rows do not split the group, and the detailed
// view counts PostToolUse hooks only.
func TestGroupGitParts(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "cap-git go")
	f.assistant("T1", "Working on it.")
	hook := func(event, call string) {
		f.item("T1", state.ItemSystem, map[string]any{"subtype": "hook_success", "hook_name": event + ":Bash", "hook_event": event, "tool_use_id": call, "command": "echo ok", "duration_ms": 12})
	}
	run := func(id, name string, args map[string]any, out string) {
		hook("PreToolUse", id)
		f.runTool("T1", id, name, args, out, false)
		hook("PostToolUse", id)
		hook("PostToolUse", id)
	}
	run("c1", "Bash", map[string]any{"command": "echo hi > a.txt && git add a.txt && git commit -m 'probe commit'"}, "[master 1abb2b9] probe commit\n 1 file changed, 1 insertion(+)\n create mode 100644 a.txt\n")
	run("c2", "Bash", map[string]any{"command": "ls"}, "a.txt\n")
	run("c3", "Read", map[string]any{"file_path": "/home/dev/src/calc/a.txt"}, "hi\n")
	run("c4", "Bash", map[string]any{"command": "git checkout -q -b side && git commit -q --allow-empty -m side && git checkout -q - && git merge --no-ff side -m merged"}, "Merge made by the 'ort' strategy.\n")
	run("c5", "Bash", map[string]any{"command": "git push origin master && go build ./..."}, "To github.com:o/r.git\n   0000000..1abb2b9  master -> master\n")
	run("c6", "Bash", map[string]any{"command": "gh pr create --fill"}, "https://github.com/o/r/pull/12\n")
	run("c7", "Bash", map[string]any{"command": "go test ./..."}, "ok\n")
	f.assistant("T1", "All done.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	scr := screenText(m, f.s, 120, 30, o)
	const want = "  Committed 1abb2b9, pushed to master, merged side, created PR #12, read 1 file, listed 1 directory, ran 1 shell command\n"
	if !strings.Contains(scr, want) || strings.Contains(scr, "hook") {
		t.Fatalf("group label, want %q:\n%s", want, scr)
	}
	// The commit, the branches and the PR are bold; the PR is a link
	// when links are on.
	o.Hyperlinks = true
	raw := strings.Join(m.View(f.s, 120, 30, o), "\n")
	for _, b := range []string{"1abb2b9", "master", "side", "PR #12"} {
		if !strings.Contains(raw, "\x1b[1") || !strings.Contains(raw, b) {
			t.Fatalf("bold %q missing:\n%q", b, raw)
		}
	}
	if !strings.Contains(raw, "\x1b]8;;https://github.com/o/r/pull/12") {
		t.Fatalf("the PR is a hyperlink:\n%q", raw)
	}
	o.Hyperlinks = false
	o.Detailed = true
	scr = screenText(m, f.s, 120, 60, o)
	if n := strings.Count(scr, "  ⎿ \u00a02 PostToolUse hooks ran\n"); n != 7 {
		t.Fatalf("%d PostToolUse rows, want 7:\n%s", n, scr)
	}
	if strings.Contains(scr, "PreToolUse") {
		t.Fatalf("PreToolUse hooks have no row:\n%s", scr)
	}
	if !strings.Contains(scr, "create mode 100644 a.txt\n  ⎿ \u00a02 PostToolUse hooks ran\n\n● Bash(ls)") {
		t.Fatalf("the hook row hangs under its call:\n%s", scr)
	}
}

// While the group runs the git verbs stay in the past, as Claude Code's.
func TestGroupGitPartsRunning(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "go")
	f.runTool("T1", "c1", "Bash", map[string]any{"command": "git commit -m x"}, "[main abc1234] x\n", false)
	f.call("T1", "c2", "Read", map[string]any{"file_path": "/w/a.txt"})
	g := m
	scr := screenText(g, f.s, 100, 20, opts())
	if !strings.Contains(scr, "Committed abc1234, reading 1 file") {
		t.Fatalf("running label:\n%s", scr)
	}
}

// 14:43 (Claude Code 2.1.339, goal-deferral.md W10): while its
// permission prompt is open, a Bash call is a live member of its group,
// titled with the description in its running form over the command.
func TestGroupLiveWhileAwaitingApproval(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "go")
	f.call("T1", "c1", "Bash", map[string]any{"command": "touch marker.txt", "description": "Create the marker file"})
	f.permission("permission.requested", "a1", "T1", "Bash", "c1", "")
	scr := screenText(m, f.s, 80, 12, opts())
	if !strings.Contains(scr, "● Creating the marker file\n  ⎿ \u00a0$ touch marker.txt") {
		t.Fatalf("live group while the prompt is open:\n%s", scr)
	}
	if strings.Contains(scr, "Waiting for approval") || strings.Contains(scr, "Bash(") {
		t.Fatalf("no own row and no waiting row:\n%s", scr)
	}
	// Approved and done: the group settles.
	f.permission("permission.approved", "a1", "T1", "Bash", "c1", "")
	f.toolStarted("T1", "c1", "Bash")
	f.result("T1", "c1", "", false)
	f.toolEnded("T1", "c1", "Bash", false)
	f.finish("T1", state.TurnCompleted, "")
	if scr := screenText(m, f.s, 80, 12, opts()); !strings.Contains(scr, "  Ran 1 shell command") {
		t.Fatalf("settled group:\n%s", scr)
	}
}
