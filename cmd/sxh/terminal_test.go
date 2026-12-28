package main

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func envMap(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestResolveMotion(t *testing.T) {
	cases := []struct {
		name    string
		flag    string
		reduced bool
		env     map[string]string
		config  string
		want    anim.Motion
	}{
		{"default", "", false, nil, "", anim.MotionFull},
		{"config off", "", false, nil, "off", anim.MotionOff},
		{"env off", "", false, map[string]string{"SXH_TUI_MOTION": "off"}, "full", anim.MotionOff},
		{"env OFF any case", "", false, map[string]string{"SXH_TUI_MOTION": " OFF "}, "", anim.MotionOff},
		{"env reduced switch", "", false, map[string]string{"SXH_TUI_REDUCED_MOTION": "1"}, "", anim.MotionReduced},
		{"flag reduced beats env", "", true, map[string]string{"SXH_TUI_MOTION": "off"}, "", anim.MotionReduced},
		{"--motion off beats all", "off", true, map[string]string{"SXH_TUI_MOTION": "full"}, "full", anim.MotionOff},
		{"bad env ignored", "", false, map[string]string{"SXH_TUI_MOTION": "wobbly"}, "reduced", anim.MotionReduced},
	}
	for _, c := range cases {
		got, err := resolveMotion(c.flag, c.reduced, envMap(c.env), c.config)
		if err != nil || got != c.want {
			t.Errorf("%s: got %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	if _, err := resolveMotion("wobbly", false, envMap(nil), ""); err == nil {
		t.Error("an invalid --motion is an error")
	}
}

func TestMotionFlagParses(t *testing.T) {
	o, err := parseFlags([]string{"--motion", "off"}, os.Stderr)
	if err != nil || o.motion != "off" {
		t.Fatalf("parse: %v %+v", err, o)
	}
}

func TestTerminalOptions(t *testing.T) {
	f := false
	tc := tuiConfig{TurnNotify: "bell", SyntaxHighlighting: &f, FocusView: true}
	s := terminalOptions(tc, term.Caps{Progress: true}, envMap(nil))
	if s.notify != term.NotifyBell || !s.noSyntax || !s.focusView || !s.progress || !s.copyOnSelect || s.highContrast {
		t.Fatalf("settings %+v", s)
	}
	s = terminalOptions(tuiConfig{}, term.Caps{}, envMap(map[string]string{"SXH_TUI_TURN_NOTIFY": "osc9", "SXH_TUI_HIGH_CONTRAST": "1", "SXH_TUI_SYNTAX": "off"}))
	if s.notify != term.NotifyOSC9 || !s.highContrast || !s.noSyntax || s.progress {
		t.Fatalf("env settings %+v", s)
	}
	// OWN-014 P6: Claude Code's CLAUDE_CODE_SYNTAX_HIGHLIGHT (and its
	// SXH_ twin, which wins): a falsy value turns highlighting off and is
	// what the theme picker names; any other value leaves the settings.
	for env, want := range map[string]string{
		"CLAUDE_CODE_SYNTAX_HIGHLIGHT=0":     "CLAUDE_CODE_SYNTAX_HIGHLIGHT=0",
		"CLAUDE_CODE_SYNTAX_HIGHLIGHT=false": "CLAUDE_CODE_SYNTAX_HIGHLIGHT=false",
		"SXH_SYNTAX_HIGHLIGHT=off":           "SXH_SYNTAX_HIGHLIGHT=off",
		"CLAUDE_CODE_SYNTAX_HIGHLIGHT=1":     "",
	} {
		k, v, _ := strings.Cut(env, "=")
		got := terminalOptions(tuiConfig{}, term.Caps{}, envMap(map[string]string{k: v}))
		if got.syntaxEnv != want || got.noSyntax != (want != "") {
			t.Errorf("%s: noSyntax %v, syntaxEnv %q", env, got.noSyntax, got.syntaxEnv)
		}
	}
	if got := terminalOptions(tuiConfig{}, term.Caps{}, envMap(map[string]string{"SXH_SYNTAX_HIGHLIGHT": "1", "CLAUDE_CODE_SYNTAX_HIGHLIGHT": "0"})); got.noSyntax {
		t.Error("the SXH_ name does not win")
	}
	if d := terminalOptions(tuiConfig{}, term.Caps{}, envMap(nil)); d.notify != term.NotifyNone {
		t.Fatal("notifications are off by default (D14)")
	}
}

func TestThemeLoader(t *testing.T) {
	load := themeLoader("dark", t.TempDir(), false, false, true)
	th, err := load()
	if err != nil || !th.HighContrast {
		t.Fatalf("high contrast theme: %v %v", th, err)
	}
	if _, err := themeLoader("nope", t.TempDir(), false, false, false)(); err == nil {
		t.Fatal("an unknown theme is an error")
	}
}

// The user band is drawn whatever TERM says: 256-colour terminals
// (xterm-256color, screen, tmux) keep the 237/254 band, 16-colour ones
// (TERM=xterm, PuTTY) get the palette themes' band instead of a 237
// rounded away. NO_COLOR has none (the prompt is bold).
func TestUserBandPerTERM(t *testing.T) {
	cases := []struct {
		term, theme, want string
		band              bool
	}{
		{"xterm", "dark", "ansi16", true},
		{"xterm", "light", "light-ansi", true},
		{"xterm-256color", "dark", "dark", true},
		{"xterm-256color", "light", "light", true},
		{"screen", "dark", "dark", true},
		{"screen-256color", "dark", "dark", true},
		{"tmux-256color", "dark", "dark", true},
	}
	for _, c := range cases {
		caps := term.Probe(term.MapEnv(map[string]string{"TERM": c.term}), true, false)
		th, err := themeLoader(c.theme, t.TempDir(), caps.NoColor, caps.Profile == colorprofile.ANSI, false)()
		if err != nil {
			t.Fatal(err)
		}
		if th.Name != c.want {
			t.Errorf("TERM=%s theme %s: got %s (profile %v), want %s", c.term, c.theme, th.Name, caps.Profile, c.want)
		}
		if sp := th.Spec(theme.UserMessageBg); (sp.BG != nil) != c.band {
			t.Errorf("TERM=%s theme %s: user band %+v", c.term, c.theme, sp)
		}
	}
	caps := term.Probe(term.MapEnv(map[string]string{"TERM": "xterm", "NO_COLOR": "1"}), true, false)
	th, _ := themeLoader("dark", t.TempDir(), caps.NoColor, caps.Profile == colorprofile.ANSI, false)()
	if sp := th.Spec(theme.UserMessageBg); !sp.IsZero() || !th.NoColor {
		t.Errorf("NO_COLOR: band %+v", sp)
	}
}

// On a terminal that takes 24-bit colour by Claude Code's rules the
// renderer is told so, whatever it would detect itself.
func TestColorOptions(t *testing.T) {
	if got := colorOptions(term.Caps{}); got != nil {
		t.Errorf("no truecolor: %d options", len(got))
	}
	if got := colorOptions(term.Caps{TrueColor: true}); len(got) != 1 {
		t.Errorf("truecolor: %d options, want the colour profile", len(got))
	}
	// FORCE_COLOR keeps colour against NO_COLOR, which the renderer
	// would obey by itself.
	env := func(m map[string]string) term.Env {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	kept := term.Probe(env(map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1", "FORCE_COLOR": "1"}), true, false)
	if got := colorOptions(kept); kept.NoColor || len(got) != 1 {
		t.Errorf("FORCE_COLOR with NO_COLOR: NoColor=%v, %d options", kept.NoColor, len(got))
	}
	off := term.Probe(env(map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}), true, false)
	if got := colorOptions(off); !off.NoColor || got != nil {
		t.Errorf("NO_COLOR alone: NoColor=%v, %d options", off.NoColor, len(got))
	}
}
