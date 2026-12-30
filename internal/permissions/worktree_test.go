package permissions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.354 (live, captures cc-2.1.354/enter-worktree): a new
// or managed worktree is entered unasked; another one asks whatever the
// allow rules say, except in bypassPermissions.
func TestEnterWorktreeAsks(t *testing.T) {
	base, _ := followPath(t.TempDir())
	w, far := filepath.Join(base, "w"), filepath.Join(base, "far")
	for _, d := range []string{w + "/.git", w + "/sub", w + "/.sxh-worktrees/ok", w + "/.sxh-worktrees/other", far} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(far, w+"/.sxh-worktrees/lk"); err != nil {
		t.Fatal(err)
	}
	q := func(root, tool, input string, mode Mode) Query {
		return Query{Tool: tool, Input: []byte(input), Effects: []string{EffectClassWrite}, Mode: mode, WorkspaceRoot: root, Home: "/home/u"}
	}
	rules := func(e Effect) RuleSet {
		rs := defaultRules()
		rs.Settings = []PolicyRule{{ID: "s:0", Source: SourceSettings, ToolPattern: "EnterWorktree", Effect: e}}
		return rs
	}
	outside := "permission-root relocation to \"" + far + "\" \u2014 a model-supplied worktree outside .sxh-worktrees/"
	link := "permission-root relocation to \"" + w + "/.sxh-worktrees/lk\" (resolves to \"" + far + "\") \u2014 a model-supplied worktree outside .sxh-worktrees/"
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeAuto, ModeDontAsk, ModeBypass} {
		for _, in := range []string{`{}`, `{"name":"n"}`, `{"path":""}`, `{"path":".sxh-worktrees/ok"}`, `{"path":"` + w + `/.sxh-worktrees/ok"}`} {
			if v := Evaluate(q(w, "EnterWorktree", in, mode), defaultRules()); v.Effect != Allow {
				t.Errorf("%s %s: %+v", mode, in, v)
			}
		}
		if v := Evaluate(q(w, "ExitWorktree", `{"action":"remove"}`, mode), defaultRules()); v.Effect != Allow {
			t.Errorf("%s exit: %+v", mode, v)
		}
		want := Ask
		switch mode {
		case ModeDontAsk:
			want = Deny
		case ModeBypass:
			want = Allow
		}
		for in, why := range map[string]string{`{"path":"` + far + `"}`: outside, `{"path":".sxh-worktrees/lk"}`: link} {
			for _, rs := range []RuleSet{defaultRules(), rules(Allow)} {
				v := Evaluate(q(w, "EnterWorktree", in, mode), rs)
				if v.Effect != want || want == Ask && v.Reason != why {
					t.Errorf("%s %s: %+v", mode, in, v)
				}
			}
		}
	}
	for _, in := range []string{`{"path":"x"}`, `{"path":"."}`, `{"path":".sxh-worktrees"}`, `{"path":".sxh-worktrees/../x"}`, `{"path":".sxh-worktrees/none"}`} {
		if v := Evaluate(q(w, "EnterWorktree", in, ModeDefault), defaultRules()); v.Effect != Ask {
			t.Errorf("%s: %+v", in, v)
		}
	}
	// From a folder of the repository, and from one of its worktrees.
	for _, root := range []string{w + "/sub", w + "/.sxh-worktrees/ok"} {
		if v := Evaluate(q(root, "EnterWorktree", `{"path":"`+w+`/.sxh-worktrees/other"}`, ModeDefault), defaultRules()); v.Effect != Allow {
			t.Errorf("from %s: %+v", root, v)
		}
	}
	if v := Evaluate(q(w, "EnterWorktree", `{}`, ModeDefault), rules(Ask)); v.Effect != Ask {
		t.Errorf("an ask rule: %+v", v)
	}
	if v := Evaluate(q(w, "EnterWorktree", `{}`, ModeBypass), rules(Deny)); v.Effect != Deny {
		t.Errorf("a deny rule: %+v", v)
	}
	// Work would be lost: asked, unless a rule or the bypass mode allows it.
	loss := "Worktree has 1 uncommitted file. Removing will discard this work permanently."
	exit := func(mode Mode, rs RuleSet) Verdict {
		x := q(w, "ExitWorktree", `{"action":"remove","discard_changes":true}`, mode)
		x.WorktreeLoss = loss
		return Evaluate(x, rs)
	}
	allow := defaultRules()
	allow.Settings = []PolicyRule{{ID: "s:0", Source: SourceSettings, ToolPattern: "ExitWorktree", Effect: Allow}}
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits} {
		if v := exit(mode, defaultRules()); v.Effect != Ask || v.Reason != loss {
			t.Errorf("%s discarding: %+v", mode, v)
		}
	}
	if v := exit(ModeDontAsk, defaultRules()); v.Effect != Deny {
		t.Errorf("dontAsk discarding: %+v", v)
	}
	if v := exit(ModeBypass, defaultRules()); v.Effect != Allow {
		t.Errorf("bypass discarding: %+v", v)
	}
	if v := exit(ModeDefault, allow); v.Effect != Allow {
		t.Errorf("discarding with a rule: %+v", v)
	}
	for in, want := range map[string]bool{`{"action":"remove","discard_changes":true}`: true, `{"action":"keep","discard_changes":true}`: false, `{"action":"remove"}`: false} {
		if discardsWorktree([]byte(in)) != want {
			t.Errorf("%s discards: want %v", in, want)
		}
	}
	if o := GrantOptions(q(w, "EnterWorktree", `{"path":"`+far+`"}`, ModeDefault)); len(o) == 0 || o[0].Scope != ScopeOnce {
		t.Errorf("options: %+v", o)
	} else {
		for _, x := range o[1:] {
			if x.Rule != nil || len(x.SettingsRules) > 0 {
				t.Errorf("a rule is offered: %+v", x)
			}
		}
	}
}

// Claude Code 2.1.358 (live, 2026-12-30): from a session in a linked
// worktree, the worktrees kept in the repository's main folder are
// entered unasked too, a folder there that is none of them asks in its
// own words, and so does a path that is not there. Nobody to ask: the
// question is the refusal.
func TestEnterWorktreeFromAWorktree(t *testing.T) {
	base, _ := followPath(t.TempDir())
	w, far := filepath.Join(base, "w"), filepath.Join(base, "far")
	kept := filepath.Join(w, ".sxh-worktrees")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", w, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(w, 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "x")
	git("worktree", "add", "-q", "-b", "a", kept+"/a")
	git("worktree", "add", "-q", "-b", "far", far)
	if err := os.MkdirAll(kept+"/plain", 0o755); err != nil {
		t.Fatal(err)
	}
	// Links from outside: where they lead counts (OWN-132).
	for name, to := range map[string]string{"la": kept + "/a", "lplain": kept + "/plain", "lkept": kept, "lfar": far} {
		if err := os.Symlink(to, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(root, path string) (Query, Verdict) {
		q := Query{Tool: "EnterWorktree", Input: []byte(`{"path":"` + path + `"}`), Effects: []string{EffectClassWrite}, Mode: ModeDefault, WorkspaceRoot: root, Home: "/home/u"}
		return q, Evaluate(q, defaultRules())
	}
	const outside, own = "outside .sxh-worktrees/", "under .sxh-worktrees/ that this session can't confirm as its own"
	for _, c := range []struct{ root, path, why string }{
		{w, kept + "/a", ""}, {w, kept + "/plain", ""}, {w, kept + "/none", outside}, {w, far, outside},
		{far, kept + "/a", ""}, {far, kept + "/plain", own}, {far, kept + "/none", outside}, {far, w, outside}, {far, kept, outside},
		{w, base + "/la", ""}, {far, base + "/la", ""}, {w, base + "/lkept/a", ""}, {w, base + "/lplain", ""},
		{far, base + "/lplain", own}, {w, base + "/lfar", outside}, {w, base + "/lkept", outside},
	} {
		q, v := ask(c.root, c.path)
		if c.why == "" {
			if v.Effect != Allow {
				t.Errorf("%s from %s: %+v", c.path, c.root, v)
			}
			continue
		}
		leads := ""
		if real, _ := followPath(c.path); real != c.path && pathThere(real) {
			leads = ` (resolves to "` + real + `")`
		}
		if want := `permission-root relocation to "` + c.path + `"` + leads + " \u2014 a model-supplied worktree " + c.why; v.Effect != Ask || v.Reason != want {
			t.Errorf("%s from %s: %+v, want %q", c.path, c.root, v, want)
		}
		if got, want := askMessage(q, v), `Enter the worktree at "`+c.path+`"`+leads+`? This moves the session's working directory and write access there, and loads project configuration (CLAUDE.md, settings) from that location.`; got != want {
			t.Errorf("refusal %q, want %q", got, want)
		}
	}
	// A repository nobody trusted is named first; the decision is the same.
	q, _ := ask(w, far)
	q.UntrustedRepo = far
	v := Evaluate(q, defaultRules())
	lead := "You haven't trusted the repository at \u201c" + far + "\u201d. Using a worktree of it lets its settings, hooks, and git config run commands. "
	if v.Effect != Ask || v.Reason != lead+`This is a permission-root relocation to "`+far+"\" \u2014 a model-supplied worktree "+outside {
		t.Errorf("untrusted: %+v", v)
	}
	if got := askMessage(q, v); !strings.HasPrefix(got, lead+`Enter the worktree at "`+far+`"? This moves`) {
		t.Errorf("untrusted refusal: %q", got)
	}
}
