package term

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

// TestColorLevelAsClaudeCode replays every environment Claude Code
// 2.1.358 was measured in (testdata/cc-2.1.358-color-levels.txt).
func TestColorLevelAsClaudeCode(t *testing.T) {
	raw, err := os.ReadFile("testdata/cc-2.1.358-color-levels.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"none": LevelNone, "16": Level16, "256": Level256, "rgb": LevelTrue}
	n := 0
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		level, vars, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("bad line %q", line)
		}
		env := map[string]string{"TERM": "xterm-256color"}
		for _, kv := range strings.Fields(vars) {
			if kv == "TERM-" {
				delete(env, "TERM")
				continue
			}
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		if got := ColorLevel(MapEnv(env)); got != want[level] {
			t.Errorf("%q: level %d, Claude Code draws %s", vars, got, level)
		}
		n++
	}
	if n < 140 {
		t.Fatalf("only %d environments read", n)
	}
}

// TestProbeTrueColor: the themes' RGB tables are for the terminals
// Claude Code draws 24-bit colour on, and the renderer's profile follows.
func TestProbeTrueColor(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{"TERM": "xterm-256color"}, false},
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}, true},
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "24bit"}, false},
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor", "TMUX": "/tmp/x,1,0"}, false},
		{map[string]string{"TERM": "tmux-256color", "COLORTERM": "truecolor", "TMUX": "/tmp/x,1,0", "CLAUDE_CODE_TMUX_TRUECOLOR": "1"}, true},
		{map[string]string{"TERM": "xterm-kitty"}, true},
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor", "NO_COLOR": "1"}, false},
		{map[string]string{"TERM": "dumb", "COLORTERM": "truecolor"}, false},
	} {
		caps := Probe(MapEnv(c.env), true, false)
		if caps.TrueColor != c.want {
			t.Errorf("%v: TrueColor = %v, want %v", c.env, caps.TrueColor, c.want)
		}
		if c.want && caps.Profile != colorprofile.TrueColor {
			t.Errorf("%v: Profile = %v with TrueColor", c.env, caps.Profile)
		}
	}
	// A pipe is not a terminal: no RGB table.
	if Probe(MapEnv(map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}), false, false).TrueColor {
		t.Error("TrueColor on a pipe")
	}
}

// TestProbeForceColor: FORCE_COLOR=0 turns colour off, and a FORCE_COLOR
// that asks for colour keeps it against NO_COLOR, as in Claude Code.
func TestProbeForceColor(t *testing.T) {
	off := Probe(MapEnv(map[string]string{"TERM": "xterm-256color", "FORCE_COLOR": "0"}), true, false)
	if !off.NoColor || off.Profile != colorprofile.ASCII {
		t.Errorf("FORCE_COLOR=0: NoColor=%v Profile=%v", off.NoColor, off.Profile)
	}
	on := Probe(MapEnv(map[string]string{"TERM": "xterm-256color", "FORCE_COLOR": "1", "NO_COLOR": "1"}), true, false)
	if on.NoColor || on.Profile != colorprofile.ANSI256 {
		t.Errorf("FORCE_COLOR=1 NO_COLOR=1: NoColor=%v Profile=%v", on.NoColor, on.Profile)
	}
}
