package agents_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/autofixpr"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// The watcher process of /autofix-pr is this test binary run as
// `<binary> autofix-watch …`, as the daemon runs itself.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == autofixpr.Command {
		os.Exit(autofixpr.Main(os.Args[2:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// CMD-75: /autofix-pr starts a background agent of the session on the
// branch's PR (Claude Code's prompt), whose watcher wakes it when CI
// fails; a second start names the running agent; agent.cancel stops the
// waiting agent and its watcher.
func TestAutofixPRWatchesAndStops(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	h := start(t)
	bin := t.TempDir()
	stateFile := filepath.Join(bin, "pr.json")
	write := func(s string) {
		if err := os.WriteFile(stateFile+".tmp", []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(stateFile+".tmp", stateFile); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"state":"OPEN","headRefOid":"aaaaaaa1","mergeable":"MERGEABLE","statusCheckRollup":[{"name":"test","status":"IN_PROGRESS","conclusion":""}],"reviews":[],"comments":[]}`)
	gh := `#!/bin/sh
case "$1 $2" in
"pr view")
  if [ "$3" = "--json" ]; then
    echo '{"number":7,"state":"OPEN","url":"https://github.com/o/r/pull/7","headRefName":"feature","labels":[]}'
  else
    cat '` + stateFile + `' | tee -a '` + stateFile + `.served'
    echo x >> '` + stateFile + `.reads'
  fi ;;
"api user") echo me ;;
"api "*) echo '[]' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := exec.Command("git", "init", "-q", "-b", "feature", h.ws).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	old := application.AutofixWatchInterval
	application.AutofixWatchInterval = 200 * time.Millisecond
	t.Cleanup(func() { application.AutofixWatchInterval = old })

	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "start", Match: "^You're monitoring PR #7 in o/r\\.", Steps: []fake.ScriptStep{text("checked the PR")}},
		{Name: "ci", Match: "CI failed on aaaaaaa: test\\.", Steps: []fake.ScriptStep{text("pushed a fix")}},
		{Name: "notice", Match: "(?s).", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	res, err := h.d.App.AutofixPRStart(h.ctx, sid, "")
	if err != nil || res.Kind != "ok" || res.PR != "o/r#7" || res.ChildSessionID == "" {
		t.Fatalf("start: %+v %v", res, err)
	}
	if !strings.HasPrefix(res.Message, "Started autofix agent on feature (PR #7)\n  → https://github.com/o/r/pull/7") {
		t.Fatalf("message %q", res.Message)
	}
	child := res.ChildSessionID
	h.req("start", 0)
	// The first poll only records the state; CI then fails.
	h.eventually("waiting on the watcher", func() bool {
		root, err := h.c.SessionTree(h.ctx, sid)
		return err == nil && len(root.Children) == 1 && root.Children[0].Waiting != nil
	})
	// The watcher's first poll records the starting state; CI must fail
	// only after it, or the failure becomes the baseline. The fake gh
	// counts a read once it has printed the state: counted before, the
	// test could change the state between the count and the read (the
	// failure then became the baseline and never reached the agent).
	h.eventually("the watcher's first poll", func() bool {
		b, _ := os.ReadFile(stateFile + ".reads")
		return len(b) > 0
	})
	if served, _ := os.ReadFile(stateFile + ".served"); !strings.HasPrefix(string(served), `{"state":"OPEN","headRefOid":"aaaaaaa1","mergeable":"MERGEABLE","statusCheckRollup":[{"name":"test","status":"IN_PROGRESS"`) {
		t.Fatalf("the watcher's first poll did not read the starting state: %.300s", served)
	}
	write(`{"state":"OPEN","headRefOid":"aaaaaaa1","mergeable":"MERGEABLE","statusCheckRollup":[{"name":"test","status":"COMPLETED","conclusion":"FAILURE"}],"reviews":[],"comments":[]}`)
	h.req("ci", 0)

	again, err := h.d.App.AutofixPRStart(h.ctx, sid, "")
	if err != nil || !again.Already || again.ChildSessionID != child ||
		!strings.HasPrefix(again.Message, "An autofix agent is already running on o/r#7.") {
		t.Fatalf("second start: %+v %v", again, err)
	}
	h.eventually("waiting again", func() bool {
		root, err := h.c.SessionTree(h.ctx, sid)
		return err == nil && len(root.Children) == 1 && root.Children[0].Waiting != nil
	})
	cancelled, _, err := h.d.App.Agents().Cancel(h.ctx, child)
	if err != nil || !cancelled {
		t.Fatalf("cancel: %v %v", cancelled, err)
	}
	h.eventually("the run ends", func() bool { return len(h.events(sid, "subagent.completed")) == 1 })
	procs, err := application.ProcsOf(h.d.App).List(h.ctx, child)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range procs {
		if p.Status == "running" {
			t.Fatalf("watcher still runs: %+v", p)
		}
	}
}

// CMD-75: Claude Code's refusals: a merged PR, and no PR for the branch.
func TestAutofixPRRefusals(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	h := start(t)
	bin := t.TempDir()
	gh := "#!/bin/sh\nif [ -f " + filepath.Join(bin, "none") + " ]; then echo 'no pull requests found for branch \"feature\"' >&2; exit 1; fi\necho '{\"number\":7,\"state\":\"MERGED\",\"url\":\"https://github.com/o/r/pull/7\",\"headRefName\":\"feature\",\"labels\":[]}'\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := exec.Command("git", "init", "-q", "-b", "feature", h.ws).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	sid := h.session("p", "controller")
	res, err := h.d.App.AutofixPRStart(h.ctx, sid, "")
	if err != nil || res.Kind != "error" || res.Message != "Couldn't start autofix: PR #7 is merged. Autofix requires an open PR." {
		t.Fatalf("merged: %+v %v", res, err)
	}
	if err := os.WriteFile(filepath.Join(bin, "none"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = h.d.App.AutofixPRStart(h.ctx, sid, "")
	if err != nil || res.Message != `Couldn't start autofix: no open PR found for branch "feature". Create a PR first, then retry.` {
		t.Fatalf("no PR: %+v %v", res, err)
	}
}
