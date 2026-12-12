package hooks

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestScriptPaths(t *testing.T) {
	const root, proj, home = "/plug in", "/proj", "/home/u"
	cases := []struct {
		name    string
		command string
		args    []string
		want    []ScriptPath
	}{
		{"quoted plugin script", `python3 "${CLAUDE_PLUGIN_ROOT}/hooks/check.py" --fast`, nil, []ScriptPath{{Path: "/plug in/hooks/check.py"}}},
		{"unquoted variable with a space in its value", `python3 $CLAUDE_PLUGIN_ROOT/hooks/check.py`, nil,
			[]ScriptPath{{Path: "/plug in/hooks/check.py"}, {Path: "/plug", CutFrom: "/plug in/hooks/check.py"}}},
		{"project and home", `bash $CLAUDE_PROJECT_DIR/a.sh && sh ~/b.sh ; perl ${HOME}/c.pl`, nil,
			[]ScriptPath{{Path: "/proj/a.sh"}, {Path: "/home/u/b.sh"}, {Path: "/home/u/c.pl"}}},
		{"relative, globbed and redirection targets are left out", `sh ./x.sh /a/*.sh /b.sh > /tmp/out.log 2>/tmp/err.log`, nil, []ScriptPath{{Path: "/b.sh"}}},
		{"exec form replaces only the braces form", "/usr/bin/python3", []string{"${CLAUDE_PROJECT_DIR}/a.py", "$HOME/b.py"}, []ScriptPath{{Path: "/proj/a.py"}}},
		{"no script", `echo hello`, nil, nil},
	}
	for _, c := range cases {
		if got := ScriptPaths(c.command, c.args, root, proj, home); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestBrokenScript(t *testing.T) {
	paths := []ScriptPath{{Path: "/plug/hooks/check.py"}, {Path: "/plug", CutFrom: "/plug in/hooks/check.py"}}
	gone := func(string) bool { return false }
	there := func(string) bool { return true }
	stderr := "python3: can't open file '/plug/hooks/check.py': [Errno 2] No such file or directory\n"
	if p, out, ok := BrokenScript("", stderr, paths, gone); !ok || p.Path != "/plug/hooks/check.py" || out != stderr {
		t.Fatalf("python: %+v %q %v", p, out, ok)
	}
	if p, _, ok := BrokenScript("", "bash: /plug: No such file or directory\n", paths, gone); ok {
		t.Fatalf("a line that is not a can't-open line counts: %+v", p)
	}
	if p, _, ok := BrokenScript("", "sh: 0: Can't open /plug\n", paths, gone); ok {
		t.Fatalf("dash needs the colon form: %+v", p) // "Can't open /plug" has no trailing ": "
	}
	if p, _, ok := BrokenScript("", "sh: 0: cannot open /plug: No such file\n", paths, gone); !ok || p.CutFrom == "" {
		t.Fatalf("dash: %+v %v", p, ok)
	}
	for name, c := range map[string]struct {
		stdout, stderr string
		paths          []ScriptPath
		readable       func(string) bool
	}{
		"the script opens":        {"", stderr, paths, there},
		"another file":            {"", "python3: can't open file '/other.py': [Errno 2]\n", paths, gone},
		"a line of real feedback": {"", stderr + "the build broke\n", paths, gone},
		"both streams":            {"x", stderr, paths, gone},
		"no script path":          {"", stderr, nil, gone},
		"no output":               {"", "", paths, gone},
	} {
		if p, _, ok := BrokenScript(c.stdout, c.stderr, c.paths, c.readable); ok {
			t.Errorf("%s: read as a broken installation (%+v)", name, p)
		}
	}
	prefix, summary := BrokenScriptTexts("Stop", "Stop", paths[0])
	if summary != "Stop hook could not open check.py" || !strings.HasPrefix(prefix, "Stop hook could not run: /plug/hooks/check.py cannot be opened, so its command exited with code 2 without doing any work. This is a broken hook installation, not feedback on your work;") {
		t.Fatalf("texts: %q / %q", prefix, summary)
	}
	prefix, summary = BrokenScriptTexts("Stop", "Stop", paths[1])
	if summary != "Stop hook needs quotes around a path with a space (check.py)" ||
		!strings.Contains(prefix, "/plug cannot be opened (the hook's command passes /plug in/hooks/check.py without quotes, so the shell split it at the space), so its command") {
		t.Fatalf("cut texts: %q / %q", prefix, summary)
	}
}

func TestRepeatGuard(t *testing.T) {
	var g RepeatGuard
	if g.Repeat("k", "out", true) {
		t.Fatal("the first report is a repeat")
	}
	if !g.Repeat("k", "out", true) {
		t.Fatal("the identical report is not a repeat")
	}
	if g.Repeat("k", "other", true) {
		t.Fatal("another output is a repeat")
	}
	if g.Repeat("k", "", false) || g.Repeat("k", "other", true) {
		t.Fatal("an exit that is not a broken installation did not forget the hook")
	}
}

func TestWakeLimiter(t *testing.T) {
	var w WakeLimiter
	fast, slow, long := 100*time.Millisecond, 3*time.Second, time.Minute
	for i := 1; i <= 2; i++ {
		if wake, _ := w.Allow(Stop, "cmd", fast, 2); !wake {
			t.Fatalf("wake %d held under the limit", i)
		}
	}
	if wake, announce := w.Allow(Stop, "cmd", fast, 2); wake || !announce {
		t.Fatalf("third wake: wake=%v announce=%v", wake, announce)
	}
	if wake, announce := w.Allow(Stop, "cmd", fast, 2); wake || announce {
		t.Fatalf("fourth wake: wake=%v announce=%v (announced once)", wake, announce)
	}
	if wake, _ := w.Allow(Stop, "other", long, 2); !wake {
		t.Fatal("a hook that ran for a minute is held")
	}
	if wake, _ := w.Allow(PostToolUse, "cmd", fast, 2); !wake {
		t.Fatal("a PostToolUse hook is counted")
	}
	if wake, _ := w.Allow(Stop, "cmd", fast, 0); !wake {
		t.Fatal("no limit, yet held")
	}
	// A slow run resets its hook's count.
	if wake, _ := w.Allow(Stop, "cmd", slow, 2); !wake {
		t.Fatal("a slow run did not reset the count")
	}
	w.Reset()
	if wake, _ := w.Allow(Stop, "cmd", fast, 2); !wake {
		t.Fatal("held after Reset")
	}
}

func TestOutputRewakeSummary(t *testing.T) {
	if got := OutputRewakeSummary("log line\n{\"rewakeSummary\": \"  Lint   found\\n3 problems \"}\n"); got != "Lint found 3 problems" {
		t.Fatalf("summary %q", got)
	}
	if got := OutputRewakeSummary("{\"async\": true}\n{\"decision\":\"block\"}\n{\"rewakeSummary\":\"late\"}"); got != "" {
		t.Fatalf("only the first answer counts: %q", got)
	}
	if !OfficialMarketplace("Claude-Plugins-Official") || OfficialMarketplace("my-market") || OfficialMarketplace("") {
		t.Fatal("OfficialMarketplace")
	}
}
