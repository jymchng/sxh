package permissions

import (
	"os"
	"path/filepath"
	"testing"
)

// OWN-134 (Claude Code 2.1.358, live 2026-12-30): rm and rmdir on a path
// that climbs out of the shell's directory ask only when it leads to a
// critical path, worked out as Claude Code does.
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
		{"", "rm -rf ../..", removalDrive},
		{"", "rm -rf ../../../../..", removalDrive},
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
		{"", "cd sub && rm -rf ../..", removalDrive},
		{"", "cd sub && rm -rf ../../zz/*", removalWorkDir},
		{"", "cd sub && rm -rf ../../../../../../tmp", removalDrive},
		{"", `cd "$(pwd)" && rm -rf ../proj`, removalWorkDir},
		{"", "cd $NOPE . && rm -rf ../proj", removalWorkDir},
		{"", "cd . && rm -rf ../proj", removalWorkDir},
		{"", "rm -rf ../w*/../proj", removalWorkDir},
		{"", "rm -rf ..//proj", removalWorkDir},
		{"", "rm -rf -- ../proj", removalWorkDir},
		{"", "rm -rf ../proj && cd /opt/x/y", removalWorkDir},
		// An absolute cd is followed.
		{"", "cd " + root + "/sub && rm -rf ../../proj", removalWorkDir},
		{"", "cd " + root + "/sub && rm -rf ../nope", ""},
		{"", "cd ~/x && rm -rf ../../u", removalHome},
		{"", "cd /opt/x && rm -rf ../../usr", removalDrive},
		// Around the command.
		{"", "(rm -rf ../proj)", removalWorkDir},
		{"", "(rm -rf ../zz)", ""},
		{"", "(cd sub; rm -rf ..)", removalWorkDir},
		{"", "{ rm -rf ../proj; }", removalWorkDir},
		{"", "if true; then rm -rf ../proj; fi", removalWorkDir},
		{"", "for i in 1; do rm -rf ~; done", removalHome},
		{"", "bash -c 'rm -rf ../proj'", removalWorkDir},
		{"", "sh -ec 'cd /opt; rm -rf /usr'", removalDrive},
		{"", "bash -c 'rm -rf ../zz'", ""},
		{"", "env rm -rf ../proj", removalWorkDir},
		{"", "env A=1 rm -rf /", removalDrive},
		{"", "A=1 rm -rf ~", removalHome},
		{"", "sudo env rm -rf ~", removalHome},
		{"", "env -i rm -rf ~", removalHome},
		{"", "env -u A B=1 rm -rf ~", removalHome},
		{"", "/bin/rm -rf ~", removalHome},
		{"", "sudo /bin/rm -rf ~", removalHome},
		{"", "/usr/bin/env rmdir ~", removalHome},
		{"", "rm -rf ${HOME}/", removalHome},
		{"", "rm -rf ${HOME}/x", ""},
		{"", "echo $(rm -rf ~)", removalHome},
		{"", "echo `rm -rf ~`", removalHome},
		{"", "cat <(rm -rf ~)", removalHome},
		{"", "echo $(rm -rf ../zz)", ""},
		{"", "echo '$(rm -rf ~)'", ""},
		{"", "echo $(date) rm -rf ~", ""},
		// Not looked for, as in Claude Code (OWN-137).
		{"", "cd sub && rm -rf ../../proj", ""},
		{"", "cd sub; rm -rf ../../proj", ""},
		{"", "(cd sub; rm -rf ../../proj)", ""},
		{"", "pushd sub && rm -rf ../../proj", ""},
		{"", "if true; then cd sub; rm -rf ../../proj; fi", ""},
		{"", "rm -rf ../pro?", ""},
		{"", "rm -rf ../p*/", ""},
		{"", "rm -rf ../../w*", ""},
		{"", "rm -rf ../pro[j]", ""},
		{"", "rm -rf ../{proj,zz}", ""},
		{"", "rm -rf ../{proj,zz}/*", ""},
		{"", "rm -rf ../$NOPE", ""},
		{"", "rm -rf ../$NOPE/proj", ""},
		{"", "rm -rf ../proj$NOPE", ""},
	} {
		if _, kind := criticalRemoval(c.cmd, root, c.cwd, home); kind != c.kind {
			t.Errorf("%q in %q: %q, want %q", c.cmd, c.cwd, kind, c.kind)
		}
	}
	// Without a known directory nothing can be told.
	if CriticalRemoval("rm -rf ../zz", "", home) == "" {
		t.Error("no working directory: want critical")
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
