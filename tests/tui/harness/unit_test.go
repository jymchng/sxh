package harness

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(Main(m, PkgDemo, PkgDaemon)) }

func TestParseTmuxVersion(t *testing.T) {
	cases := []struct {
		in           string
		major, minor int
		ok           bool
	}{
		{"tmux 3.6\n", 3, 6, true},
		{"tmux 3.3a", 3, 3, true},
		{"tmux 2.9a", 2, 9, true},
		{"tmux next-3.4", 3, 4, true},
		{"tmux 3.0", 3, 0, true},
		{"tmux 1.8", 1, 8, true},
		{"tmux master", 99, 0, true},
		{"tmux openbsd-7.4", 99, 0, true},
		{"", 0, 0, false},
		{"screen 4.09", 0, 0, false},
		{"tmux", 0, 0, false},
	}
	for _, c := range cases {
		major, minor, ok := ParseTmuxVersion(c.in)
		if major != c.major || minor != c.minor || ok != c.ok {
			t.Errorf("ParseTmuxVersion(%q) = %d.%d %v, want %d.%d %v", c.in, major, minor, ok, c.major, c.minor, c.ok)
		}
	}
}

// fakeProbe simulates a machine: env, whether tmux is installed and
// which version, and whether PTYs work.
func fakeProbe(env map[string]string, tmuxVersion string, ptyErr error) Probe {
	return Probe{
		Getenv: func(k string) string { return env[k] },
		LookPath: func(name string) (string, error) {
			if name == "tmux" && tmuxVersion != "" {
				return "/usr/bin/tmux", nil
			}
			return "", fmt.Errorf("exec: %q: executable file not found in $PATH", name)
		},
		TmuxVersion: func(string) (string, error) {
			if tmuxVersion == "broken" {
				return "", errors.New("exit status 127")
			}
			return tmuxVersion, nil
		},
		OpenPTY: func() error { return ptyErr },
		GOOS:    "linux",
	}
}

func TestSelectBackend(t *testing.T) {
	noPTY := errors.New("open /dev/ptmx: no such file or directory")
	cases := []struct {
		name        string
		env         map[string]string
		tmux        string // `tmux -V` output; "" = not installed
		ptyErr      error
		short       bool
		goos        string
		wantBackend string
		wantSkip    string // substring; "" = no skip
		wantFail    string
	}{
		{name: "default is pty, tmux not needed", wantBackend: BackendPTY},
		{name: "default is pty even when tmux exists", tmux: "tmux 3.6", wantBackend: BackendPTY},
		{name: "tmux selected", env: map[string]string{EnvTmux: "1"}, tmux: "tmux 3.6", wantBackend: BackendTmux},
		{name: "tmux 3.0 is enough", env: map[string]string{EnvTmux: "1"}, tmux: "tmux 3.0", wantBackend: BackendTmux},
		{name: "tmux missing skips", env: map[string]string{EnvTmux: "1"}, wantBackend: BackendTmux,
			wantSkip: "tmux not found in PATH; run `make tui-e2e` (pty backend) or install tmux >= 3.0"},
		{name: "tmux too old skips", env: map[string]string{EnvTmux: "1"}, tmux: "tmux 2.9a", wantBackend: BackendTmux,
			wantSkip: "tmux 2.9 at /usr/bin/tmux is too old"},
		{name: "tmux broken skips", env: map[string]string{EnvTmux: "1"}, tmux: "broken", wantBackend: BackendTmux,
			wantSkip: "does not run"},
		{name: "tmux unparsable skips", env: map[string]string{EnvTmux: "1"}, tmux: "garbage", wantBackend: BackendTmux,
			wantSkip: "cannot parse tmux version"},
		{name: "require tmux, missing fails", env: map[string]string{EnvTmux: "1", EnvRequireTmux: "1"}, wantBackend: BackendTmux,
			wantFail: "tmux not found in PATH"},
		{name: "require alone implies tmux, missing fails", env: map[string]string{EnvRequireTmux: "1"}, wantBackend: BackendTmux,
			wantFail: "tmux not found in PATH"},
		{name: "require tmux, too old fails", env: map[string]string{EnvRequireTmux: "1"}, tmux: "tmux 2.6", wantBackend: BackendTmux,
			wantFail: "too old"},
		{name: "require tmux, present", env: map[string]string{EnvRequireTmux: "1"}, tmux: "tmux 3.4", wantBackend: BackendTmux},
		{name: "no pty skips pty backend", ptyErr: noPTY, wantBackend: BackendPTY, wantSkip: "no pseudo terminal available (/dev/ptmx)"},
		{name: "no pty skips tmux backend", env: map[string]string{EnvTmux: "1"}, tmux: "tmux 3.6", ptyErr: noPTY, wantBackend: BackendTmux,
			wantSkip: "no pseudo terminal available"},
		{name: "short skips", short: true, wantBackend: BackendPTY, wantSkip: "-short"},
		{name: "short skips before require-tmux fails", short: true, env: map[string]string{EnvRequireTmux: "1"}, wantBackend: BackendTmux, wantSkip: "-short"},
		{name: "disabled by env", env: map[string]string{EnvE2E: "0"}, wantBackend: BackendPTY, wantSkip: "SXH_TUI_E2E=0"},
		{name: "windows skips", goos: "windows", wantBackend: BackendPTY, wantSkip: "linux and darwin only"},
		{name: "SXH_E2E_TMUX=0 is pty", env: map[string]string{EnvTmux: "0"}, wantBackend: BackendPTY},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := fakeProbe(c.env, c.tmux, c.ptyErr)
			p.Short = c.short
			if c.goos != "" {
				p.GOOS = c.goos
			}
			sel := p.Select()
			if sel.Backend != c.wantBackend {
				t.Errorf("backend = %q, want %q", sel.Backend, c.wantBackend)
			}
			check := func(what, got, want string) {
				if (want == "") != (got == "") || !strings.Contains(got, want) {
					t.Errorf("%s = %q, want containing %q", what, got, want)
				}
			}
			check("skip", sel.Skip, c.wantSkip)
			check("fail", sel.Fail, c.wantFail)
			if sel.OK() != (c.wantSkip == "" && c.wantFail == "") {
				t.Errorf("OK() = %v", sel.OK())
			}
			if sel.OK() && sel.Backend == BackendTmux && sel.TmuxPath == "" {
				t.Error("usable tmux selection without a tmux path")
			}
			if sel.OK() && sel.New().Backend() != c.wantBackend {
				t.Errorf("New() built a %s terminal", sel.New().Backend())
			}
		})
	}
}

// recorder captures what Selection.Apply does to a test.
type recorder struct {
	testing.TB
	skipped, failed string
}

func (r *recorder) Helper()                   {}
func (r *recorder) Skip(args ...any)          { r.skipped = fmt.Sprint(args...) }
func (r *recorder) Skipf(f string, a ...any)  { r.skipped = fmt.Sprintf(f, a...) }
func (r *recorder) Fatalf(f string, a ...any) { r.failed = fmt.Sprintf(f, a...) }

func TestSelectionApply(t *testing.T) {
	r := &recorder{TB: t}
	fakeProbe(map[string]string{EnvTmux: "1"}, "", nil).Select().Apply(r)
	if !strings.Contains(r.skipped, "tmux not found in PATH") || r.failed != "" {
		t.Errorf("missing tmux: skipped=%q failed=%q, want a skip", r.skipped, r.failed)
	}
	r = &recorder{TB: t}
	fakeProbe(map[string]string{EnvRequireTmux: "1"}, "", nil).Select().Apply(r)
	if !strings.Contains(r.failed, "tmux not found in PATH") || !strings.Contains(r.failed, EnvRequireTmux) || r.skipped != "" {
		t.Errorf("required tmux missing: skipped=%q failed=%q, want a failure", r.skipped, r.failed)
	}
	r = &recorder{TB: t}
	fakeProbe(nil, "", nil).Select().Apply(r)
	if r.skipped != "" || r.failed != "" {
		t.Errorf("pty without tmux: skipped=%q failed=%q, want neither", r.skipped, r.failed)
	}
}

// TestSystemProbeWithoutTmux runs the real detection with a PATH that
// has no tmux in it: the tmux backend must skip (or fail when required)
// and the pty backend must stay usable.
func TestSystemProbeWithoutTmux(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv(EnvE2E, "")
	t.Setenv(EnvRequireTmux, "")

	t.Setenv(EnvTmux, "1")
	p := SystemProbe()
	p.Short = false
	if sel := p.Select(); sel.Backend != BackendTmux || !strings.Contains(sel.Skip, "tmux not found in PATH") || sel.Fail != "" {
		t.Errorf("SXH_E2E_TMUX=1 without tmux: %+v, want a skip", sel)
	}
	t.Setenv(EnvRequireTmux, "1")
	if sel := p.Select(); !strings.Contains(sel.Fail, "tmux not found in PATH") || sel.Skip != "" {
		t.Errorf("SXH_E2E_REQUIRE_TMUX=1 without tmux: %+v, want a failure", sel)
	}
	t.Setenv(EnvTmux, "")
	t.Setenv(EnvRequireTmux, "")
	sel := p.Select()
	if sel.Backend != BackendPTY || sel.Fail != "" {
		t.Errorf("default without tmux: %+v, want the pty backend", sel)
	}
	if sel.Skip != "" && !strings.Contains(sel.Skip, "pseudo terminal") {
		t.Errorf("pty backend skipped for a reason other than a missing PTY: %q", sel.Skip)
	}
	// Starting the tmux backend directly must report the problem, not hang.
	if err := NewTmux("").Start(Command{Path: "/bin/true"}, 80, 24); err == nil || !strings.Contains(err.Error(), "tmux not found in PATH") {
		t.Errorf("NewTmux.Start without tmux: err = %v", err)
	}
}

func TestKeyEncodings(t *testing.T) {
	legacy := Modes{}
	kitty := Modes{KittyKeyboard: true}
	xterm := Modes{ModifyOtherKeys: true}
	cases := []struct {
		key   Key
		modes Modes
		want  string
		tmux  string
	}{
		{KeyEnter, legacy, "\r", "Enter"},
		{KeyEnter, kitty, "\r", "Enter"},
		{KeyShiftEnter, legacy, "\r", "S-Enter"},
		{KeyShiftEnter, kitty, "\x1b[13;2u", "S-Enter"},
		{KeyShiftEnter, xterm, "\x1b[27;2;13~", "S-Enter"},
		{KeyShiftEnterCSIu, legacy, "\x1b[13;2u", ""},
		{KeyShiftEnterKitty, legacy, "\x1b[13;2:1u", ""},
		{KeyShiftEnterXterm, kitty, "\x1b[27;2;13~", ""},
		{KeyAltEnter, legacy, "\x1b\r", "M-Enter"},
		{KeyTab, legacy, "\t", "Tab"},
		{KeyShiftTab, legacy, "\x1b[Z", "BTab"},
		{KeyShiftTab, kitty, "\x1b[9;2u", "BTab"},
		{KeyEsc, legacy, "\x1b", "Escape"},
		{KeyEsc, kitty, "\x1b[27u", "Escape"},
		{KeyBackspace, legacy, "\x7f", "BSpace"},
		{KeyCtrlC, legacy, "\x03", "C-c"},
		{KeyCtrlC, kitty, "\x1b[99;5u", "C-c"},
		{Ctrl('R'), legacy, "\x12", "C-r"},
		{Ctrl('o'), legacy, "\x0f", "C-o"},
		{Alt('b'), legacy, "\x1bb", "M-b"},
		{Alt('v'), kitty, "\x1b[118;3u", "M-v"},
		{KeyUp, legacy, "\x1b[A", "Up"},
		{KeyDown, legacy, "\x1b[B", "Down"},
		{KeyRight, legacy, "\x1b[C", "Right"},
		{KeyLeft, legacy, "\x1b[D", "Left"},
		{KeyPgUp, legacy, "\x1b[5~", "PPage"},
		{KeyPgDn, legacy, "\x1b[6~", "NPage"},
		{KeyHome, legacy, "\x1b[H", "Home"},
		{KeyEnd, legacy, "\x1b[F", "End"},
		{KeyCtrlHome, legacy, "\x1b[1;5H", "C-Home"},
		{KeyCtrlEnd, legacy, "\x1b[1;5F", "C-End"},
		{KeyF1, legacy, "\x1bOP", "F1"},
		{F(5), legacy, "\x1b[15~", "F5"},
		{MouseWheelUp(3, 4), legacy, "\x1b[<64;4;5M", ""},
		{MouseWheelDown(0, 0), legacy, "\x1b[<65;1;1M", ""},
		{MouseClick(9, 2), legacy, "\x1b[<0;10;3M\x1b[<0;10;3m", ""},
		{MouseRightClick(1, 1), legacy, "\x1b[<2;2;2M\x1b[<2;2;2m", ""},
		{MouseDrag(5, 6), legacy, "\x1b[<32;6;7M", ""},
	}
	for _, c := range cases {
		if got := c.key.Bytes(c.modes); got != c.want {
			t.Errorf("%s in %s: %q, want %q", c.key, c.modes, got, c.want)
		}
		if got := c.key.TmuxName(); got != c.tmux {
			t.Errorf("%s: tmux name %q, want %q", c.key, got, c.tmux)
		}
	}
	if got := pasteBytes("a\nb\r\nc", true); got != "\x1b[200~a\rb\rc\x1b[201~" {
		t.Errorf("bracketed paste = %q", got)
	}
	if got := pasteBytes("a\nb", false); got != "a\rb" {
		t.Errorf("plain paste = %q", got)
	}
	if got := tmuxArg("echo hi;"); got != `echo hi\;` {
		t.Errorf("tmuxArg = %q", got)
	}
}

func TestModeTracker(t *testing.T) {
	enter := "\x1b[?1049h\x1b[?25l\x1b[?2004h\x1b[?1002h\x1b[?1006h\x1b[>1u\x1b[>4;2m"
	leave := "\x1b[?1002l\x1b[?1006l\x1b[?2004l\x1b[<u\x1b[>4m\x1b[?25h\x1b[?1049l"
	on := Modes{AltScreen: true, BracketedPaste: true, Mouse: true, MouseSGR: true, KittyKeyboard: true, ModifyOtherKeys: true}
	off := Modes{CursorVisible: true}

	// Whole, and split at every byte boundary (sequences cut in half).
	for split := 0; split <= len(enter); split++ {
		m := newModeTracker()
		m.Feed([]byte(enter[:split]))
		m.Feed([]byte(enter[split:] + "text after"))
		if got := m.modes(); got != on {
			t.Fatalf("split %d: after enter %s, want %s", split, got, on)
		}
		m.Feed([]byte(leave))
		if got := m.modes(); got != off {
			t.Fatalf("split %d: after leave %s, want %s", split, got, off)
		}
	}

	m := newModeTracker()
	m.Feed([]byte("\x1b[>1u\x1b[>3u"))
	if m.kittyFlags() != 3 {
		t.Errorf("kitty flags after two pushes = %d", m.kittyFlags())
	}
	m.Feed([]byte("\x1b[<1u"))
	if m.kittyFlags() != 1 || !m.modes().KittyKeyboard {
		t.Errorf("kitty flags after one pop = %d", m.kittyFlags())
	}
	m.Feed([]byte("\x1b[=5;1u\x1b[=2;2u\x1b[=4;3u"))
	if m.kittyFlags() != 3 {
		t.Errorf("kitty flags after set/or/and-not = %d, want 3", m.kittyFlags())
	}
	m.Feed([]byte("\x1b[<9u"))
	if m.modes().KittyKeyboard {
		t.Error("kitty keyboard still on after popping everything")
	}
	m.Feed([]byte("\x1b[?1049h\x1b[?1000h\x1bc"))
	if got := m.modes(); got != off {
		t.Errorf("after RIS: %s", got)
	}
	if off.Restored() || !(Modes{CursorVisible: true, Cooked: true}).Restored() {
		t.Error("Restored must hold exactly for a visible cursor in cooked mode with every mode off")
	}
}

func TestScreenHelpers(t *testing.T) {
	s := Screen{Cols: 20, Rows: 6, Lines: padLines([]string{"● The quick brown  ", "  fox jumps over", "", "❯\u00a0hi", "  ? for shortcuts"}, 6)}
	if len(s.Lines) != 6 || s.Lines[0] != "● The quick brown" || s.Lines[3] != "❯ hi" {
		t.Fatalf("padLines (a no-break space reads as a space): %q", s.Lines)
	}
	if !s.Contains("fox jumps") || s.Contains("brown fox") {
		t.Error("Contains must match within a row only")
	}
	if !s.ContainsFlat("quick brown fox jumps") {
		t.Error("ContainsFlat must ignore wrapping")
	}
	if s.Row("❯") != 3 || s.Row("nope") != -1 || s.LastRow("o") != 4 || s.Count("o") != 5 {
		t.Errorf("Row/LastRow/Count: %d %d %d %d", s.Row("❯"), s.Row("nope"), s.LastRow("o"), s.Count("o"))
	}
	if strings.HasSuffix(s.String(), "\n") || strings.Count(s.String(), "\n") != 4 {
		t.Errorf("String: %q", s.String())
	}
	if !strings.Contains(s.Framed(), "│❯ hi") {
		t.Errorf("Framed: %s", s.Framed())
	}
	for _, c := range []struct {
		cond any
		want bool
	}{
		{"fox", true},
		{"cat", false},
		{regexp.MustCompile(`quick\s+brown`), true},
		{Flat("brown fox"), true},
		{Not("cat"), true},
		{All("fox", Not("cat")), true},
		{All("fox", "cat"), false},
		{Any("cat", "fox"), true},
		{func(s Screen) bool { return s.Rows == 6 }, true},
	} {
		m, err := matcher(c.cond)
		if err != nil {
			t.Fatal(err)
		}
		if m(s) != c.want {
			t.Errorf("condition %v = %v, want %v", c.cond, !c.want, c.want)
		}
	}
	if _, err := matcher(42); err == nil {
		t.Error("matcher must reject unsupported condition types")
	}
}

func TestMergeEnv(t *testing.T) {
	got := MergeEnv([]string{"A=1", "B=2", "C=3"}, []string{"B=two", "C="}, []string{"D=4"})
	if strings.Join(got, ",") != "A=1,B=two,D=4" {
		t.Errorf("MergeEnv = %v", got)
	}
	env := HermeticEnv("/home/x", "SXH_SOCKET_PATH=/tmp/s.sock", "TERM=dumb")
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, want := range []string{"\nHOME=/home/x\n", "\nTERM=dumb\n", "\nSXH_SOCKET_PATH=/tmp/s.sock\n", "\nXDG_CONFIG_HOME=/home/x/.config\n"} {
		if !strings.Contains(joined, want) {
			t.Errorf("HermeticEnv lacks %q:\n%s", strings.TrimSpace(want), joined)
		}
	}
	for _, banned := range []string{"\nCOLORTERM=", "\nNO_COLOR=", "\nTMUX=", "\nANTHROPIC", "\nOPENAI", "\nSXH_AUTH_TOKEN="} {
		if strings.Contains(joined, banned) {
			t.Errorf("HermeticEnv leaks %q", strings.TrimSpace(banned))
		}
	}
}
