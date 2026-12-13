package extmodule_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// OWN-033: commit, pr, explain-usage, setup-claude and eval-builder
// ship off, as in Claude Code, and each comes on with its switch (the
// settings' env): SXH_ENABLE_GIT_SKILLS (Claude Code's flag
// tengu_cinder_relay), CLAUDE_CODE_ENTRYPOINT=remote_cowork, and
// SXH_ENABLE_EVAL_BUILDER (flag tengu_melodic_tide).
func TestGatedBundledSkillsOffByDefault(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	cl, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	m := commandMap(cl)
	for _, name := range []string{"commit", "pr", "explain-usage", "setup-claude", "setup-cowork", "eval-builder"} {
		if _, ok := m[name]; ok {
			t.Errorf("/%s is listed without its switch", name)
		}
		if _, err := e.c.CommandsRender(ctx, sid, name, ""); err == nil {
			t.Errorf("/%s renders without its switch", name)
		}
	}
	if _, ok := m["simplify"]; !ok {
		t.Fatal("the other bundled skills went too")
	}
}

func TestGatedBundledSkillsSwitches(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/settings.json": `{"env": {"SXH_ENABLE_GIT_SKILLS": "1", "CLAUDE_CODE_ENTRYPOINT": "remote_cowork", "SXH_ENABLE_EVAL_BUILDER": "1"}}`,
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = e.ws
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "trunk")
	if err := os.WriteFile(filepath.Join(e.ws, "a.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	git("commit", "-q", "-m", "FIRST-COMMIT-MARKER")
	if err := os.WriteFile(filepath.Join(e.ws, "a.txt"), []byte("one\nCHANGED-LINE-MARKER\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A project skill cannot take the name of eval-builder while it is on.
	e.write(".sxh/skills/eval-builder/SKILL.md", "---\ndescription: mine\n---\nPROJECT-EVAL-MARKER\n")
	e.write(".sxh/skills/commit/SKILL.md", "---\ndescription: mine\n---\nPROJECT-COMMIT-MARKER\n")

	sid := e.session(e.c, "admin")
	cl, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	m := commandMap(cl)
	for name, desc := range map[string]string{
		"pr":            "Create a pull request",
		"explain-usage": "See where this session’s tokens went, in plain words",
		"setup-claude":  "Guided setup — pick a role, install a plugin, try a skill, connect tools",
		"eval-builder":  "Test code review on this repo's past bugs, and tune REVIEW.md",
	} {
		c, ok := m[name]
		if !ok {
			t.Errorf("/%s is not listed with its switch on", name)
			continue
		}
		if c.Description != desc {
			t.Errorf("/%s: description %q, want %q", name, c.Description, desc)
		}
	}
	// The project's own /commit wins, as over any other bundled skill.
	r, err := e.c.CommandsRender(ctx, sid, "commit", "")
	if err != nil || !strings.Contains(r.Prompt, "PROJECT-COMMIT-MARKER") {
		t.Fatalf("project commit = %+v %v", r, err)
	}
	r, err = e.c.CommandsRender(ctx, sid, "eval-builder", "is it good?")
	if err != nil || strings.Contains(r.Prompt, "PROJECT-EVAL-MARKER") || !strings.Contains(r.Prompt, "# Code review eval") || !strings.HasSuffix(r.Prompt, "## User Request\n\nis it good?") {
		t.Fatalf("eval-builder = %.200q %v", r.Prompt, err)
	}
	r, err = e.c.CommandsRender(ctx, sid, "setup-cowork", "")
	if err != nil || !strings.Contains(r.Prompt, "# Guided setup") {
		t.Fatalf("setup-cowork = %.200q %v", r.Prompt, err)
	}

	// /pr: without run_shell the git lines stay; with it they ran.
	r, err = e.c.CommandsRender(ctx, sid, "pr", "")
	if err != nil || !r.ShellExpansion || !strings.Contains(r.Prompt, "- Current branch: !`git branch --show-current`") {
		t.Fatalf("pr without run_shell = %.300q %v", r.Prompt, err)
	}
	if err := os.RemoveAll(filepath.Join(e.ws, ".sxh", "skills", "commit")); err != nil {
		t.Fatal(err)
	}
	sid2 := e.session(e.c, "admin")
	r, err = e.c.CommandsRenderWith(ctx, sid2, "commit", "say why", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"- Current branch: trunk\n", "FIRST-COMMIT-MARKER", "+CHANGED-LINE-MARKER", "\nUser guidance for this commit: say why\n", "## Your task"} {
		if !strings.Contains(r.Prompt, w) {
			t.Errorf("commit prompt lacks %q:\n%.600s", w, r.Prompt)
		}
	}
	if len(r.ShellRan) != 4 || r.ShellExpansion {
		t.Errorf("shell ran = %+v, left = %v", r.ShellRan, r.ShellExpansion)
	}
	if got := strings.Join(r.AllowedTools, "|"); !strings.Contains(got, "Bash(git commit -m *)") {
		t.Errorf("allowed tools = %s", got)
	}
}
