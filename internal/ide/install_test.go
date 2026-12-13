package ide

import (
	"context"
	"strings"
	"testing"
)

// OWN-037 (knowledge 01:103): the running editors are found as Claude
// Code's process scan finds them.
func TestRunningEditors(t *testing.T) {
	names := func(rs []Running) string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Key)
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		goos  string
		procs []string
		want  string
	}{
		{"linux", []string{"/usr/share/code/code --type=renderer", "bash"}, "vscode"},
		{"linux", []string{"/opt/Cursor/cursor --type=zygote", "/usr/share/code/code"}, "cursor"},
		{"linux", []string{"/opt/pycharm/bin/pycharm.sh", "/opt/GoLand/bin/goland"}, "pycharm,goland"},
		{"linux", []string{"grep code", "vim"}, ""},
		{"darwin", []string{"/Applications/Visual Studio Code.app/Contents/MacOS/Electron", "/Applications/GoLand.app/Contents/MacOS/goland"}, "vscode,goland"},
		{"darwin", []string{"/usr/bin/code-server"}, ""},
	} {
		if got := names(runningIn(c.goos, c.procs)); got != c.want {
			t.Errorf("%s %v: got %q, want %q", c.goos, c.procs, got, c.want)
		}
	}
}

// OWN-037: the install runs the editor's command line as Claude Code
// does, with the command stubbed.
func TestInstallExtension(t *testing.T) {
	oldRun, oldLook, oldPause := RunCommand, LookPath, installPause
	defer func() { RunCommand, LookPath, installPause = oldRun, oldLook, oldPause }()
	installPause = 0
	LookPath = func(name string) (string, error) { return "/bin/" + name, nil }
	var calls []string
	listed := false
	fail := CommandResult{}
	RunCommand = func(_ context.Context, name string, args ...string) CommandResult {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if args[0] == "--list-extensions" {
			if listed {
				return CommandResult{Stdout: "ms-python.python@1.0.0\nAnthropic.claude-code@2.1.346\n"}
			}
			return CommandResult{Stdout: "ms-python.python@1.0.0\n"}
		}
		if fail.Code != 0 {
			return fail
		}
		listed = true
		return CommandResult{}
	}
	res, err := Install(context.Background(), "vscode")
	want := "code --list-extensions --show-versions|code --force --install-extension anthropic.claude-code|code --list-extensions --show-versions"
	if err != nil || !res.Installed || res.PreviouslyInstalled || res.Version != "2.1.346" || strings.Join(calls, "|") != want {
		t.Fatalf("install: %+v %v\n%s", res, err, strings.Join(calls, "|"))
	}
	calls = nil
	res, err = Install(context.Background(), "cursor")
	if err != nil || !res.Installed || !res.PreviouslyInstalled || strings.Join(calls, "|") != "cursor --list-extensions --show-versions" {
		t.Fatalf("already installed: %+v %v %v", res, err, calls)
	}
	listed = false
	fail = CommandResult{Code: 3, Stderr: " no network \n"}
	if _, err = Install(context.Background(), "windsurf"); err == nil || err.Error() != "The windsurf command exited with status 3\nno network" {
		t.Fatalf("failure: %v", err)
	}
	fail = CommandResult{Code: -1}
	if _, err = Install(context.Background(), "vscode"); err == nil || err.Error() != "The code command couldn't be run or didn't finish" {
		t.Fatalf("not run: %v", err)
	}
	if res, err = Install(context.Background(), "goland"); err != nil || res.Installed {
		t.Fatalf("jetbrains: %+v %v", res, err)
	}
	LookPath = func(name string) (string, error) {
		if name == "codium" {
			return "/bin/codium", nil
		}
		return "", context.Canceled
	}
	if got := InstallCommand("vscode"); got != "codium" {
		t.Errorf("command: %q", got)
	}
	t.Setenv(SkipInstallEnv, "1")
	if got := SkipReason(true); got != "CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL is set" {
		t.Errorf("skip: %q", got)
	}
	t.Setenv(SkipInstallEnv, "")
	if got := SkipReason(false); got != "the autoInstallIdeExtension setting is off" || SkipReason(true) != "" {
		t.Errorf("skip: %q", got)
	}
}
