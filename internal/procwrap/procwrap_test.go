package procwrap

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// launcher writes an executable file and returns its path.
func launcher(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// OWN-040: the value is Claude Code 2.1.337's argv list: words, double
// quotes with \" and \\, or a JSON array of strings; never a shell
// command.
func TestSplit(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
		err  string
	}{
		{in: "", want: nil},
		{in: "  /opt/l  --tag  x ", want: []string{"/opt/l", "--tag", "x"}},
		{in: `/opt/l "two words" a"b c"d "q\"x\\y" "back\slash"`, want: []string{"/opt/l", "two words", "ab cd", `q"x\y`, `back\slash`}},
		{in: `["/opt/my launcher", "--x=1"]`, want: []string{"/opt/my launcher", "--x=1"}},
		{in: `[]`, want: nil},
		{in: `["", ""]`, want: nil},
		{in: `""`, want: nil},
		{in: `[1]`, err: "JSON form must be an array of strings"},
		{in: `["/l", ""]`, err: "the JSON array contains an empty element — remove it, or fill in the value it was a placeholder for"},
		{in: `[oops`, err: "value starts with `[` but is not valid JSON"},
		{in: `/l "" x`, err: "the value contains an empty `\"\"` token — remove it, or fill in the value it was a placeholder for"},
		{in: `/l "open`, err: "unterminated double quote"},
		{in: `/l; rm -rf x`, err: "the value contains an unquoted shell metacharacter (one of ; | & $ ( ) ` < >) — it is an argv list, not a shell command"},
		{in: `/l $HOME`, err: "the value contains an unquoted shell metacharacter (one of ; | & $ ( ) ` < >) — it is an argv list, not a shell command"},
		{in: `/l "a;b|c"`, want: []string{"/l", "a;b|c"}},
	} {
		got, err := Split(c.in)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("Split(%q) error = %v, want %q", c.in, err, c.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("Split(%q) = %q, %v, want %q", c.in, got, err, c.want)
		}
	}
}

// The launcher must be an absolute path to an executable regular file
// and not sxh itself; the errors are Claude Code's, under the
// variable's name.
func TestParse(t *testing.T) {
	l := launcher(t, "corp launch")
	plain := filepath.Join(filepath.Dir(l), "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := ownPaths
	ownPaths = func() []string { return []string{"/usr/bin/sxh-daemon", "/usr/bin/sxh"} }
	t.Cleanup(func() { ownPaths = old })

	st := Parse(`"` + l + `" --zone "a b"`)
	if st.Err != "" || !reflect.DeepEqual(st.Argv, []string{l, "--zone", "a b"}) {
		t.Fatalf("Parse = %+v", st)
	}
	if want := `"` + l + `" --zone "a b"`; st.Record != want {
		t.Fatalf("record = %q, want %q", st.Record, want)
	}
	if Parse("").Err != "" || len(Parse("").Argv) != 0 {
		t.Fatal("an unset value is no launcher and no error")
	}
	for in, want := range map[string]string{
		`  `:              "CLAUDE_CODE_PROCESS_WRAPPER: the value is set but contains no launcher — unset the variable to run without one, or set it to the absolute path of your launcher",
		`launch --x`:      "CLAUDE_CODE_PROCESS_WRAPPER: the launcher must be an absolute path, not a bare name resolved via PATH",
		`/usr/bin/sxh`:    "CLAUDE_CODE_PROCESS_WRAPPER: launcher `/usr/bin/sxh` is sxh's own launch path — point CLAUDE_CODE_PROCESS_WRAPPER at your launcher, not at sxh",
		`/no/such/launch`: "CLAUDE_CODE_PROCESS_WRAPPER: launcher `/no/such/launch` does not exist or is not readable",
		plain:             "CLAUDE_CODE_PROCESS_WRAPPER: launcher `" + plain + "` is not an executable regular file",
		filepath.Dir(l):   "CLAUDE_CODE_PROCESS_WRAPPER: launcher `" + filepath.Dir(l) + "` is not an executable regular file",
		`/l | tee /tmp/x`: "CLAUDE_CODE_PROCESS_WRAPPER: the value contains an unquoted shell metacharacter (one of ; | & $ ( ) ` < >) — it is an argv list, not a shell command",
	} {
		if got := Parse(in); got.Err != want || len(got.Argv) != 0 {
			t.Errorf("Parse(%q).Err = %q, want %q", in, got.Err, want)
		}
	}
	if w := Parse("launch").Warning(); !strings.HasPrefix(w, "CLAUDE_CODE_PROCESS_WRAPPER is set but can't be used — self-spawns that require it will refuse to start rather than run unwrapped: CLAUDE_CODE_PROCESS_WRAPPER: ") {
		t.Errorf("warning = %q", w)
	}

	goos = "windows"
	t.Cleanup(func() { goos = "linux" })
	win := Parse(l)
	if !win.PlatformIgnored || len(win.Argv) != 0 || win.Err != "" || !strings.Contains(win.Warning(), "ignored on Windows") {
		t.Fatalf("windows = %+v", win)
	}
	if got, err := win.Wrap([]string{"sxh-daemon"}, ForBackground); err != nil || len(got) != 1 {
		t.Fatalf("windows wrap = %q, %v", got, err)
	}
}

// Wrap prefixes sxh's own command lines; a value that cannot be used
// refuses the start instead of running unwrapped; either variable name
// is read and SXH_ wins; the setting counts only when the environment
// names no launcher.
func TestWrapAndMaterialize(t *testing.T) {
	l := launcher(t, "launch")
	other := launcher(t, "other")
	t.Setenv("SXH_PROCESS_WRAPPER", "")
	t.Setenv(Env, "")
	self := []string{"/usr/bin/sxh-daemon", "-socket", "/s"}
	if got, err := Wrap(self, ForBackground); err != nil || !reflect.DeepEqual(got, self) {
		t.Fatalf("no launcher: %q, %v", got, err)
	}

	Materialize(l + " --tag bg")
	if os.Getenv(Env) != l+" --tag bg" || os.Getenv("SXH_PROCESS_WRAPPER") != l+" --tag bg" {
		t.Fatalf("the setting was not put in the environment: %q", os.Getenv(Env))
	}
	Materialize(other) // the variable is set now: it wins
	got, err := Wrap(self, ForBackground)
	if want := append([]string{l, "--tag", "bg"}, self...); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("wrapped = %q, %v, want %q", got, err, want)
	}
	// A command that already is the launcher is not prefixed again.
	if got, _ := Wrap([]string{l, "x"}, ForBackground); !reflect.DeepEqual(got, []string{l, "x"}) {
		t.Fatalf("double wrap: %q", got)
	}

	// The launcher disappears after it was parsed.
	if err := os.Remove(l); err != nil {
		t.Fatal(err)
	}
	for suffix, tail := range map[string]string{
		ForBackground: "launcher `" + l + "` was deleted or is not executable — restore it (or fix the setting); background sessions are not started unwrapped",
		ForRestart:    "launcher `" + l + "` was deleted or is not executable — restore it (or fix the setting), then retry; this session was left running",
	} {
		// Each case needs a parsed, usable state first.
		if err := os.WriteFile(l, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if st := Current(); st.Err != "" {
			t.Fatalf("restored launcher: %+v", st)
		}
		st := Current()
		if err := os.Remove(l); err != nil {
			t.Fatal(err)
		}
		_, err := st.Wrap(self, suffix)
		if err == nil || err.Error() != Env+": "+tail {
			t.Errorf("deleted launcher (%q): %v", suffix, err)
		}
	}

	// A misconfigured value: reported as it is, except for a teammate.
	t.Setenv("SXH_PROCESS_WRAPPER", "relative-launcher")
	const misconfigured = "CLAUDE_CODE_PROCESS_WRAPPER: the launcher must be an absolute path, not a bare name resolved via PATH"
	if _, err := Wrap(self, ForBackground); err == nil || err.Error() != misconfigured {
		t.Errorf("misconfigured: %v", err)
	}
	if _, err := Wrap(self, ForTeammate); err == nil || err.Error() != misconfigured+" — the teammate is not started unwrapped; fix the launcher setting, then retry" {
		t.Errorf("misconfigured teammate: %v", err)
	}
	// SXH_ wins over CLAUDE_CODE_ when both are set.
	t.Setenv(Env, other)
	if _, err := Wrap(self, ForBackground); err == nil {
		t.Error("SXH_PROCESS_WRAPPER did not win")
	}
	t.Setenv("SXH_PROCESS_WRAPPER", "")
	if got, err := Wrap(self, ForBackground); err != nil || got[0] != other {
		t.Errorf("CLAUDE_CODE_PROCESS_WRAPPER alone: %q, %v", got, err)
	}
}
