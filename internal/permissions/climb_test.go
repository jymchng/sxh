package permissions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OWN-134 (Claude Code 2.1.358, live 2026-12-30): rm and rmdir on a path
// that climbs out of the shell's directory ask only when it leads to a
// critical path, or when where it leads cannot be told.
func TestRemovalThatClimbs(t *testing.T) {
	const root, home = "/srv/work/proj", "/srv/people/u"
	for _, c := range []struct{ cwd, cmd, kind string }{
		// As Claude Code.
		{"", "rm -rf ../zz", ""},
		{"", "rm -rf ../zz/", ""},
		{"", "rm -rf '../a b'", ""},
		{"", "rm -rf ./../zz", ""},
		{"", "rm -rf sub/../../zz", ""},
		{"", "rm -rf ../../other/build", ""},
		{"", "rm -rf ../zz*", ""},
		{"", "rm -rf $PWD/../zz", ""},
		{"", "sudo rm -rf ../zz", ""},
		{"", "cd sub && rm -rf ../zz", ""},
		{"", "cd sub && rm -rf ../../zz", ""},
		{root + "/sub", "rm -rf ../nope", ""},
		{root + "/sub", "rm -rf ../../zz", ""},
		{"", "rm -rf ..", removalWorkDir},
		{"", "rm -rf ../", removalWorkDir},
		{"", "rm -rf ../..", removalWorkDir},
		{"", "rm -rf ../../../../..", removalWorkDir},
		{"", "rm -rf sub/../..", removalWorkDir},
		{"", "rm -rf ../proj", removalWorkDir},
		{"", "rm -rf ../proj/", removalWorkDir},
		{"", "rm -rf ../../work", removalWorkDir},
		{"", "rm -rf sub/../../proj", removalWorkDir},
		{"", "rm -rf $PWD/../proj", removalWorkDir},
		{"", "rm -rf ../*", removalWorkDir},
		{"", "rm -rf ../zz/*", removalWorkDir},
		{"", "rm -rf ../zz/.*", removalWorkDir},
		{"", "rm -rf ../../people/u", removalHome},
		{"", "rm -rf ../../../usr", removalDrive},
		{"", "rm -rf ../../../../../../tmp", removalDrive},
		{"", "rm -rf ../zz ../proj", removalWorkDir},
		{root + "/sub", "rm -rf ../../proj", removalWorkDir},
		{root + "/sub", "rm -rf ../sub", removalWorkDir},
		{"", "cd sub && rm -rf ..", removalWorkDir},
		// Stricter: Claude Code runs these.
		{"", "cd sub && rm -rf ../../proj", removalWorkDir},
		{"", "cd sub; rm -rf ../../proj", removalWorkDir},
		{"", "cd sub/deep && rm -rf ../../../../people/u", removalHome},
		{"", "cd sub && cd deep && rm -rf ../../../proj", removalWorkDir},
		{"", "cd && rm -rf ../u", removalHome},
		{"", "cd ~/x && rm -rf ../../u", removalHome},
		{"", "cd /opt/x && rm -rf ../../usr", removalDrive},
		{"", "rm -rf ../pro?", removalWorkDir},
		{"", "rm -rf ../p*", removalWorkDir},
		{"", "rm -rf ../../w*", removalWorkDir},
		{"", "rm -rf ../../people/?", removalHome},
		{"", "rm -rf ../../../us?", removalDrive},
		{"", "rm -rf ../*/../zz", removalWorkDir},
		{"", "rm -rf ../pro[j]", removalWorkDir},
		{"", "rm -rf ../{proj,zz}", removalWorkDir},
		{"", "rm -rf ../$NOPE", removalWorkDir},
		{"", "rm -rf ../$NOPE/zz", removalWorkDir},
		// Where the shell is cannot be told.
		{"", `cd "$(pwd)" && rm -rf ../zz`, removalWorkDir},
		{"", "cd $X && rm -rf ../zz", removalWorkDir},
		{"", "cd - && rm -rf ../zz", removalWorkDir},
		{"", "(cd sub; rm -rf ../zz)", removalWorkDir},
		{"", "pushd sub && rm -rf ../../zz", removalWorkDir},
		{"", "command cd sub && rm -rf ../../zz", removalWorkDir},
		{"", "if true; then cd sub; rm -rf ../../zz; fi", removalWorkDir},
		{"", "f() { cd sub; }; f; rm -rf ../../zz", removalWorkDir},
		{"", "eval 'cd sub'; rm -rf ../../zz", removalWorkDir},
		{"", ". ./env.sh; rm -rf ../../zz", removalWorkDir},
		{"", "cd {a,b}; rm -rf ../zz", removalWorkDir},
	} {
		if _, kind := criticalRemoval(c.cmd, root, c.cwd, home); kind != c.kind {
			t.Errorf("%q in %q: %q, want %q", c.cmd, c.cwd, kind, c.kind)
		}
	}
	// Without a known directory nothing can be told.
	if CriticalRemoval("rm -rf ../zz", "", home) == "" {
		t.Error("no working directory: want critical")
	}
	// Too many directories to follow.
	if CriticalRemoval(strings.Repeat("cd a; ", maxBases+1)+"rm -rf ../zz", root, home) == "" {
		t.Error("too many cd: want critical")
	}
}

// The kernel takes ".." from the folder a link leads to.
func TestRemovalThatClimbsThroughLinks(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, home := filepath.Join(tmp, "a", "proj"), filepath.Join(tmp, "b", "u")
	for _, d := range []string{filepath.Join(root, "sub"), filepath.Join(home, "x"), filepath.Join(tmp, "a", "zz")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{
		filepath.Join(root, "far"):    filepath.Join(home, "x"),
		filepath.Join(tmp, "a", "lk"): home,
	} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ cwd, cmd, kind string }{
		{"", "rm -rf ../zz", ""},
		{"", "rm -rf ../lk", ""}, // the link alone
		{"", "rm -rf ../lk/", removalHome},
		{"", "rm -rf ../lk/x", ""},
		{"", "cd far && rm -rf ../../u", removalHome},
		{filepath.Join(root, "far"), "rm -rf ../../u", removalHome},
		{"", "rm -rf sub/../../lk/x/..", removalHome},
	} {
		if _, kind := criticalRemoval(c.cmd, root, c.cwd, home); kind != c.kind {
			t.Errorf("%q in %q: %q, want %q", c.cmd, c.cwd, kind, c.kind)
		}
	}
}

// In bypass mode a sibling folder is removed without asking; the project
// still asks.
func TestBypassRemovesASibling(t *testing.T) {
	for cmd, want := range map[string]Effect{"rm -rf ../some-folder": Allow, "rm -rf ../proj": Ask, "rm -rf ..": Ask} {
		if v := Evaluate(q(ModeBypass, "Bash", shellFx, cmd), RuleSet{}); v.Effect != want {
			t.Errorf("%q: %v, want %v", cmd, v.Effect, want)
		}
	}
}
