package extmodule_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// T6 (Claude Code 2.1.341, live): a skill or command higher up in a
// repository that is not trusted, the session's folder trusted on its
// own, loads without its allowed-tools and runs no shell command: each
// expansion becomes Claude Code's placeholder naming the folder.
func TestUntrustedHigherUpSkills(t *testing.T) {
	files := map[string]string{
		".git/HEAD":                       "ref: refs/heads/main\n",
		".claude/skills/up/SKILL.md":      "---\ndescription: up\nallowed-tools: Bash(echo *)\n---\nResult: !`echo shell-ran`\nDone.\n",
		".claude/commands/upcmd.md":       "---\nallowed-tools: Bash(echo *)\n---\nCmd: !`echo shell-ran`\n",
		"sub/.claude/skills/own/SKILL.md": "---\ndescription: own\nallowed-tools: Bash(echo *)\n---\nOwn.\n",
	}
	for _, repoTrusted := range []bool{false, true} {
		e := newEnv(t, envOpts{files: files})
		root := e.ws
		e.ws = filepath.Join(root, "sub")
		e.trust.trust(e.ws)
		if repoTrusted {
			e.trust.trust(root)
		}
		sid := e.session(e.c, "admin")
		for _, name := range []string{"up", "upcmd", "own"} {
			var r struct {
				Prompt         string   `json:"prompt"`
				AllowedTools   []string `json:"allowed_tools"`
				ShellExpansion bool     `json:"shell_expansion"`
			}
			if err := e.c.Do(context.Background(), "commands.render", map[string]any{"session_id": sid, "name": name, "invocation": true, "run_shell": true}, &r); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			placeholder := "[shell command not run: this file is in " + root + ", a folder this session does not trust. Tell the user this output is missing. To let it run, they can add that folder with /add-dir, or start sxh there and accept the trust dialog, which also trusts the folders below it, except separate git repositories.]"
			restricted := !repoTrusted && name != "own"
			if got := strings.Contains(r.Prompt, placeholder); got != restricted && name != "own" {
				t.Errorf("repo trusted %v, %s: placeholder %v in %q", repoTrusted, name, got, r.Prompt)
			}
			if restricted && (len(r.AllowedTools) != 0 || strings.Contains(r.Prompt, "shell-ran")) {
				t.Errorf("%s: restricted but allowed %v, prompt %q", name, r.AllowedTools, r.Prompt)
			}
			if !restricted && len(r.AllowedTools) == 0 {
				t.Errorf("repo trusted %v, %s: allowed-tools dropped", repoTrusted, name)
			}
		}
	}
}
