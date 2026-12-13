package extmodule

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// DefaultBranch is the repository's default branch for the pr skill
// (bundledskills.GitFacts): the branch origin/HEAD points to, else the
// first of main and master that origin has, else "" (the skill then
// says "main", as Claude Code does).
func (f *facts) DefaultBranch() string {
	if f.workspace == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = f.workspace
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	if sym, err := git("symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if b := strings.TrimPrefix(sym, "origin/"); b != sym && b != "" {
			return b
		}
	}
	for _, b := range []string{"main", "master"} {
		if _, err := git("show-ref", "--verify", "--quiet", "refs/remotes/origin/"+b); err == nil {
			return b
		}
	}
	return ""
}
