package term

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"
)

func TestProbeLinearReasons(t *testing.T) {
	tty := map[string]string{"TERM": "xterm-256color", "HOME": "/home/ana"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range tty {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name       string
		env        map[string]string
		isTTY      bool
		flag       bool
		wantLinear bool
		wantReason string
	}{
		{"fullscreen", tty, true, false, false, ""},
		{"flag wins over everything", with(map[string]string{"SXH_TUI_SCREEN_READER": "1", "TERM": "dumb"}), false, true, true, "flag"},
		{"screen reader env", with(map[string]string{"SXH_TUI_SCREEN_READER": "1"}), true, false, true, "env"},
		{"screen reader env yes", with(map[string]string{"SXH_TUI_SCREEN_READER": "Yes"}), true, false, true, "env"},
		{"screen reader env false is off", with(map[string]string{"SXH_TUI_SCREEN_READER": "false"}), true, false, false, ""},
		{"screen reader env 0 is off", with(map[string]string{"SXH_TUI_SCREEN_READER": "0"}), true, false, false, ""},
		{"TERM=dumb", with(map[string]string{"TERM": "dumb"}), true, false, true, "TERM=dumb"},
		{"TERM unset", map[string]string{}, true, false, true, "TERM=dumb"},
		{"TERM empty", map[string]string{"TERM": ""}, true, false, true, "TERM=dumb"},
		{"env beats TERM=dumb", map[string]string{"TERM": "dumb", "SXH_TUI_SCREEN_READER": "on"}, true, false, true, "env"},
		{"pipe", tty, false, false, true, "pipe"},
		{"TERM=dumb beats pipe", map[string]string{"TERM": "dumb"}, false, false, true, "TERM=dumb"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			caps := Probe(MapEnv(c.env), c.isTTY, c.flag)
			if caps.Linear != c.wantLinear || caps.LinearReason != c.wantReason {
				t.Errorf("Linear=%v reason=%q, want %v %q", caps.Linear, caps.LinearReason, c.wantLinear, c.wantReason)
			}
		})
	}
}

func TestProbeDefaults(t *testing.T) {
	caps := Probe(MapEnv(map[string]string{"TERM": "xterm-256color", "HOME": "/home/ana"}), true, false)
	if caps.Glyphs != Unicode {
		t.Errorf("glyphs = %s, want unicode", caps.Glyphs.Name)
	}
	if !caps.Mouse || !caps.DarkBG || caps.NoColor || caps.InTmux || caps.KittyKeys {
		t.Errorf("unexpected defaults: %+v", caps)
	}
	if caps.Home != "/home/ana" {
		t.Errorf("Home = %q", caps.Home)
	}
	if caps.Profile != colorprofile.ANSI256 {
		t.Errorf("Profile = %v, want ANSI256", caps.Profile)
	}
	tc := Probe(MapEnv(map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}), true, false)
	if tc.Profile != colorprofile.TrueColor {
		t.Errorf("COLORTERM=truecolor Profile = %v, want TrueColor", tc.Profile)
	}
}

func TestProbeASCIIGlyphs(t *testing.T) {
	for _, env := range []map[string]string{
		{"TERM": "xterm", "SXH_TUI_ASCII": "1"},
		{"TERM": "xterm", "SXH_TUI_ASCII": "true"},
		{"TERM": "xterm", "RUNEWIDTH_EASTASIAN": "1"},
	} {
		caps := Probe(MapEnv(env), true, false)
		if caps.Glyphs != ASCIIGlyphs {
			t.Errorf("%v: glyphs = %s, want ascii", env, caps.Glyphs.Name)
		}
	}
	for _, env := range []map[string]string{
		{"TERM": "xterm", "SXH_TUI_ASCII": "0"},
		{"TERM": "xterm", "RUNEWIDTH_EASTASIAN": "0"},
		{"TERM": "xterm", "SXH_TUI_ASCII": ""},
	} {
		if caps := Probe(MapEnv(env), true, false); caps.Glyphs != Unicode {
			t.Errorf("%v: glyphs = %s, want unicode", env, caps.Glyphs.Name)
		}
	}
	// The ASCII set really is ASCII and its spinner has the 6 base frames.
	a := ASCIIGlyphs
	for _, g := range []string{a.Prompt, a.Bullet, a.Gutter, a.Sep, a.Ellipsis, a.Rule, a.Pause, a.Warning,
		a.AcceptEdits, a.Check, a.Cross, a.BoxH, a.BoxV, a.RoundTL} {
		for _, r := range g {
			if r > 0x7e {
				t.Errorf("ASCII glyph %q has non-ASCII rune %U", g, r)
			}
		}
	}
	if len(a.Spinner) != 6 || len(Unicode.Spinner) != 6 {
		t.Errorf("spinner frames: ascii %d unicode %d, want 6", len(a.Spinner), len(Unicode.Spinner))
	}
	if !a.ASCII || Unicode.ASCII {
		t.Errorf("ASCII flags wrong: ascii=%v unicode=%v", a.ASCII, Unicode.ASCII)
	}
	// Unicode glyphs used in single cells are one cell wide.
	u := Unicode
	for _, g := range []string{u.Prompt, u.Bullet, u.Gutter, u.Sep, u.Ellipsis, u.Rule, u.Dashed, u.Bar,
		u.Pause, u.Warning, u.Check, u.Cross, u.Summary, u.BoxH, u.RoundTL} {
		if Width(g) != 1 {
			t.Errorf("Unicode glyph %q is %d cells, want 1", g, Width(g))
		}
	}
	for _, f := range u.Spinner {
		if Width(f) != 1 {
			t.Errorf("spinner frame %q is %d cells", f, Width(f))
		}
	}
}

func TestProbeNoColor(t *testing.T) {
	caps := Probe(MapEnv(map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor", "NO_COLOR": "1"}), true, false)
	if !caps.NoColor {
		t.Error("NO_COLOR=1: NoColor = false")
	}
	if caps.Profile != colorprofile.ASCII {
		t.Errorf("NO_COLOR=1: Profile = %v, want ASCII", caps.Profile)
	}
	if caps.Linear {
		t.Error("NO_COLOR must not force linear mode")
	}
	// An empty NO_COLOR is "unset" per no-color.org.
	caps = Probe(MapEnv(map[string]string{"TERM": "xterm-256color", "NO_COLOR": ""}), true, false)
	if caps.NoColor {
		t.Error("NO_COLOR=\"\": NoColor = true")
	}
}

func TestProbeMouseAndTmux(t *testing.T) {
	caps := Probe(MapEnv(map[string]string{"TERM": "screen-256color", "SXH_TUI_DISABLE_MOUSE": "1", "TMUX": "/tmp/tmux-1000/default,1,0"}), true, false)
	if caps.Mouse {
		t.Error("SXH_TUI_DISABLE_MOUSE=1: Mouse = true")
	}
	if !caps.InTmux {
		t.Error("TMUX set: InTmux = false")
	}
	if caps := Probe(MapEnv(map[string]string{"TERM": "xterm", "SXH_TUI_DISABLE_MOUSE": "no"}), true, false); !caps.Mouse {
		t.Error("SXH_TUI_DISABLE_MOUSE=no: Mouse = false")
	}
}

func TestMapEnv(t *testing.T) {
	env := MapEnv(map[string]string{"A": "1", "EMPTY": ""})
	if v, ok := env("A"); !ok || v != "1" {
		t.Errorf("A = %q %v", v, ok)
	}
	if v, ok := env("EMPTY"); !ok || v != "" {
		t.Errorf("EMPTY = %q %v", v, ok)
	}
	if _, ok := env("MISSING"); ok {
		t.Error("MISSING reported present")
	}
}

func TestSanitizeTitle(t *testing.T) {
	if got := SanitizeTitle("fix the\nbuild\x1b]0;evil\x07"); got != "fix the build" {
		t.Errorf("SanitizeTitle = %q", got)
	}
	long := strings.Repeat("abcdefghij", 10)
	got := SanitizeTitle(long)
	if Width(got) != 60 || !strings.HasSuffix(got, "…") {
		t.Errorf("SanitizeTitle(100 cells) = %q (%d cells), want 60 ending in …", got, Width(got))
	}
	cjk := strings.Repeat("漢", 40) // 80 cells
	if got := SanitizeTitle(cjk); Width(got) > 60 {
		t.Errorf("SanitizeTitle(CJK) = %d cells", Width(got))
	}
	if got := SanitizeTitle("tab\there" + rlo); got != "tab here" {
		t.Errorf("SanitizeTitle tab/bidi = %q", got)
	}
}

func TestOSC52(t *testing.T) {
	for _, s := range []string{"", "hello", "漢字 " + family, "line1\nline2\x1b"} {
		seq := OSC52(s)
		const pre = "\x1b]52;c;"
		if !strings.HasPrefix(seq, pre) {
			t.Fatalf("OSC52(%q) = %q: bad prefix", s, seq)
		}
		body := strings.TrimPrefix(seq, pre)
		switch {
		case strings.HasSuffix(body, "\x07"):
			body = strings.TrimSuffix(body, "\x07")
		case strings.HasSuffix(body, "\x1b\\"):
			body = strings.TrimSuffix(body, "\x1b\\")
		default:
			t.Fatalf("OSC52(%q) = %q: not terminated", s, seq)
		}
		dec, err := base64.StdEncoding.DecodeString(body)
		if err != nil {
			t.Fatalf("OSC52(%q): payload %q is not base64: %v", s, body, err)
		}
		if string(dec) != s {
			t.Errorf("OSC52 round-trip = %q, want %q", dec, s)
		}
		// The payload must not carry raw control bytes into the terminal.
		if strings.ContainsAny(body, "\x1b\x07\n") {
			t.Errorf("OSC52(%q) payload has control bytes: %q", s, body)
		}
	}
}

func TestGoRecoversPanic(t *testing.T) {
	got := make(chan PanicMsg, 1)
	Go(func(p PanicMsg) { got <- p }, func() { panic("boom") })
	select {
	case p := <-got:
		if p.Value != "boom" {
			t.Errorf("Value = %v", p.Value)
		}
		if p.Error() != "panic: boom" {
			t.Errorf("Error() = %q", p.Error())
		}
		if len(p.Stack) == 0 || !strings.Contains(string(p.Stack), "TestGoRecoversPanic") {
			t.Errorf("stack does not name the panicking function:\n%s", p.Stack)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("panic not reported")
	}

	// No panic: fn runs, report is never called.
	ran := make(chan struct{})
	reported := make(chan PanicMsg, 1)
	Go(func(p PanicMsg) { reported <- p }, func() { close(ran) })
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("fn did not run")
	}
	select {
	case p := <-reported:
		t.Errorf("unexpected report %v", p)
	case <-time.After(20 * time.Millisecond):
	}

	// A nil reporter swallows the panic instead of crashing the process.
	done := make(chan struct{})
	Go(nil, func() { defer close(done); panic(errBoom{}) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("nil reporter: fn did not finish")
	}
}

type errBoom struct{}

func (errBoom) Error() string { return "boom" }

func TestPanicMsgError(t *testing.T) {
	if got := (PanicMsg{Value: errBoom{}}).Error(); got != "panic: boom" {
		t.Errorf("Error() = %q", got)
	}
}

func TestRecoveryHint(t *testing.T) {
	for _, want := range []string{"1049l", "?25h", "2004l", "stty sane"} {
		if !strings.Contains(RecoveryHint, want) {
			t.Errorf("RecoveryHint lacks %q", want)
		}
	}
}

func TestCopyNativeNoTools(t *testing.T) {
	// Over SSH without tmux no native tool is tried.
	err := CopyNative(MapEnv(map[string]string{"SSH_TTY": "/dev/pts/3"}), "x")
	if err != ErrNoClipboardTool {
		t.Errorf("CopyNative over SSH = %v, want ErrNoClipboardTool", err)
	}
}

// A11Y-03: CLAUDE_AX_SCREEN_READER, when set, stands in place of the
// axScreenReader setting (Claude Code 2.1.339's isEnabled: flag, then
// the variable, then the settings).
func TestScreenReaderEnv(t *testing.T) {
	for _, tc := range []struct {
		env     map[string]string
		on, set bool
	}{
		{nil, false, false},
		{map[string]string{"CLAUDE_AX_SCREEN_READER": ""}, false, false},
		{map[string]string{"CLAUDE_AX_SCREEN_READER": "1"}, true, true},
		{map[string]string{"CLAUDE_AX_SCREEN_READER": "0"}, false, true},
		{map[string]string{"SXH_AX_SCREEN_READER": "false"}, false, true},
		{map[string]string{"SXH_AX_SCREEN_READER": "true", "CLAUDE_AX_SCREEN_READER": "0"}, true, true},
		{map[string]string{"SXH_TUI_SCREEN_READER": "yes"}, true, true},
	} {
		if on, set := ScreenReaderEnv(MapEnv(tc.env)); on != tc.on || set != tc.set {
			t.Errorf("ScreenReaderEnv(%v) = %v, %v; want %v, %v", tc.env, on, set, tc.on, tc.set)
		}
	}
}
