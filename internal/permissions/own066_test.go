package permissions

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-066: protected paths as Claude Code 2.1.346 has them
// (docs/cc-parity/protected-paths-2.1.346.md, tables §4 and plan §6).

func editQ(mode Mode, root, abs string) Query {
	return Query{Tool: "Edit", Resource: abs, Effects: writeFx, Mode: mode, WorkspaceRoot: root, Home: "/home/u",
		WorkingDirs: []string{root}, Path: &tools.PathInfo{Given: abs, Abs: abs, Real: abs, Write: true, Outside: !inWorkingDirs([]string{root}, abs)}}
}

// R1, R6: Claude Code's names (Uyi, Xu, ocs), case-insensitive, every
// component of the absolute path; .ssh is not protected. Every mode as
// the table: default and acceptEdits ask, bypass writes, dontAsk
// refuses, auto hands it to the classifier.
func TestProtectedNamesAsClaudeCode(t *testing.T) {
	root := "/work/proj"
	rs := RuleSet{Default: Ask}
	for _, rel := range []string{
		".git/hooks/x", ".vscode/x", ".idea/x", ".husky/x", ".cargo/config.toml", ".devcontainer/x", ".yarn/x",
		".mvn/x", ".lefthook/x", ".config/git/config", ".docker/config.json", ".docker/contexts/x", ".docker/cli-plugins/x",
		".gitmodules", ".gitconfig", ".mcp.json", ".envrc", ".npmrc", ".ripgreprc", "sub/.bashrc", ".bash_aliases",
		".zlogout", "sub/.sxh.json", ".yarnrc.yml", "bunfig.toml", ".bunfig.toml", ".pre-commit-config.yaml",
		"lefthook.yml", ".lefthook.yaml", "gradle/wrapper/gradle-wrapper.properties", "maven-wrapper.properties",
		".devcontainer.json", "pyrightconfig.json", ".pnp.cjs", ".pnpmfile.cjs", ".bazelrc", ".bazelversion",
		".bazeliskrc", ".GIT/config", "Sub/.BashRC", ".sxh/other.txt",
	} {
		abs := root + "/" + rel
		for m, want := range map[Mode]Effect{ModeDefault: Ask, ModeAcceptEdits: Ask, ModeBypass: Allow, ModeDontAsk: Deny, ModeAuto: Ask} {
			v := Evaluate(editQ(m, root, abs), rs)
			if v.Effect != want {
				t.Errorf("%s in %s: %+v", rel, m, v)
			}
			if m == ModeAuto && !v.Classify {
				t.Errorf("%s in auto mode: not for the classifier: %+v", rel, v)
			}
			if m == ModeDefault && (v.Source != SourceProtected || v.Reason != sensitiveText(abs) || v.Risk == RiskHigh) {
				t.Errorf("%s: %+v", rel, v)
			}
		}
	}
	// Ordinary files: acceptEdits writes them (Claude Code: CLAUDE.md,
	// AGENTS.md, .gitignore, .env, CI files, .githooks, .ssh).
	for _, rel := range []string{"CLAUDE.md", "AGENTS.md", ".gitignore", ".gitattributes", ".env", ".env.local",
		".github/workflows/ci.yml", ".githooks/pre-commit", ".circleci/config.yml", "Jenkinsfile", "node_modules/.bin/x",
		".ssh/config", ".sxh-worktrees/w/a.go", ".claude/settings.json"} {
		if v := Evaluate(editQ(ModeAcceptEdits, root, root+"/"+rel), rs); v.Effect != Allow || v.Floor != "" {
			t.Errorf("%s: %+v", rel, v)
		}
	}
	// Every component counts: a workspace below a .sxh folder makes each
	// write in it protected (Claude Code: below ~/.claude/jobs/<id>/tmp).
	if v := Evaluate(editQ(ModeAcceptEdits, "/home/u/.sxh/jobs/1/tmp", "/home/u/.sxh/jobs/1/tmp/b.txt"), rs); v.Effect != Ask || v.Source != SourceProtected {
		t.Errorf("workspace below .sxh: %+v", v)
	}
}

// R3: the texts. A settings file and the project's .sxh/skills, agents
// and commands get the plain text, the rest the sensitive one; ~/.sxh
// paths are protected like the project's (~/.sxh.json and file-history
// ask, they are no longer refused: R8).
func TestProtectedTextsAsClaudeCode(t *testing.T) {
	root := "/work/proj"
	rs := RuleSet{Default: Allow}
	for abs, want := range map[string]string{
		root + "/.sxh/settings.json":           configText(root + "/.sxh/settings.json"),
		root + "/.sxh/settings.local.json":     configText(root + "/.sxh/settings.local.json"),
		root + "/.sxh/skills/demo/new.md":      configText(root + "/.sxh/skills/demo/new.md"),
		root + "/.sxh/agents/a.md":             configText(root + "/.sxh/agents/a.md"),
		root + "/.sxh/commands/c.md":           configText(root + "/.sxh/commands/c.md"),
		root + "/.sxh/other.txt":               sensitiveText(root + "/.sxh/other.txt"),
		"/home/u/.sxh/settings.json":           configText("/home/u/.sxh/settings.json"),
		"/home/u/.sxh/skills/usk/new.md":       sensitiveText("/home/u/.sxh/skills/usk/new.md"),
		"/home/u/.sxh/file-history/s/x":        sensitiveText("/home/u/.sxh/file-history/s/x"),
		"/home/u/.sxh/sessions/x.json":         sensitiveText("/home/u/.sxh/sessions/x.json"),
		"/home/u/.sxh.json":                    sensitiveText("/home/u/.sxh.json"),
		"/home/u/.bash_profile":                sensitiveText("/home/u/.bash_profile"),
		"/home/u/.sxh/plans/other-plan.md":     sensitiveText("/home/u/.sxh/plans/other-plan.md"),
		"/home/u/.sxh/projects/p/memory/x.txt": sensitiveText("/home/u/.sxh/projects/p/memory/x.txt"),
	} {
		v := Evaluate(editQ(ModeDefault, root, abs), rs)
		if v.Effect != Ask || v.Reason != want {
			t.Errorf("%s: %+v", abs, v)
		}
	}
	// Shell writes: the same check on redirections and file commands,
	// absolute.
	for cmd, want := range map[string]string{
		"echo x > ~/.sxh/foo3.txt":           sensitiveText("/home/u/.sxh/foo3.txt"),
		"echo x > .sxh/x.txt":                sensitiveText(root + "/.sxh/x.txt"),
		"touch .git/hooks/x":                 sensitiveText(root + "/.git/hooks/x"),
		"echo x > .sxh/skills/demo/y.md":     configText(root + "/.sxh/skills/demo/y.md"),
		"echo x > $HOME/.sxh/settings.json":  configText("/home/u/.sxh/settings.json"),
		"cp a.md ~/.sxh/projects/p/memory/y": sensitiveText("/home/u/.sxh/projects/p/memory/y"),
	} {
		v := Evaluate(Query{Tool: "Bash", Resource: cmd, Effects: shellFx, Mode: ModeDefault, WorkspaceRoot: root, Home: "/home/u", WorkingDirs: []string{root}}, rs)
		if v.Effect != Ask || v.Reason != want {
			t.Errorf("%q: %+v", cmd, v)
		}
	}
}

// R4: the session's plan file is read and written without asking in
// every mode; memory files in plan mode too.
func TestPlanAndMemoryFilesEveryMode(t *testing.T) {
	root, plan, mem := "/work/proj", "/home/u/.sxh/plans/p.md", "/home/u/.sxh/projects/p/memory/m.md"
	rs := RuleSet{Default: Ask}
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeAuto, ModeDontAsk} {
		for _, tool := range []string{"Read", "Write", "Edit"} {
			for _, p := range []string{plan, mem} {
				qq := editQ(m, root, p)
				qq.Tool, qq.PlanFile, qq.MemoryDirs = tool, plan, []string{"/home/u/.sxh/projects/p/memory"}
				if tool == "Read" {
					qq.Effects, qq.Path.Write = readFx, false
				}
				if v := Evaluate(qq, rs); v.Effect != Allow {
					t.Errorf("%s %s in %s: %+v", tool, p, m, v)
				}
			}
		}
	}
}

// R5: while reads outside the working directories are blocked, the user
// memory file and the files of the user's skills, plugins, rules, agents
// and commands stay readable (Claude Code `lHe`); other ~/.sxh files are
// refused.
func TestUserConfigReadableWhileReadsBlocked(t *testing.T) {
	root := "/work/proj"
	read := func(abs string) Query {
		qq := editQ(ModeDefault, root, abs)
		qq.Tool, qq.Effects, qq.Path.Write, qq.BlockOutsideReads = "Read", readFx, false, true
		return qq
	}
	rs := RuleSet{Default: Allow}
	for _, p := range []string{"/home/u/.sxh/AGENTS.md", "/home/u/.sxh/skills/s/SKILL.md", "/home/u/.sxh/plugins/x/p.json",
		"/home/u/.sxh/rules/r.md", "/home/u/.sxh/agents/a.md", "/home/u/.sxh/commands/c.md"} {
		if v := Evaluate(read(p), rs); v.Effect == Deny {
			t.Errorf("%s: %+v", p, v)
		}
	}
	for _, p := range []string{"/home/u/.sxh/settings.json", "/home/u/.sxh/plans/x.md", "/home/u/other.txt", "/home/u/.sxh/skills"} {
		if v := Evaluate(read(p), rs); v.Effect != Deny {
			t.Errorf("%s: %+v", p, v)
		}
	}
}
