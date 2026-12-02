package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/term"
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
	if d := terminalOptions(tuiConfig{}, term.Caps{}, envMap(nil)); d.notify != term.NotifyNone {
		t.Fatal("notifications are off by default (D14)")
	}
}

func TestSaveFocusViewKeepsOtherFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sxh", "tui.json")
	save := saveFocusView(path)
	if err := save(true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"theme":"light","custom":{"x":1},"focusView":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := save(false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["theme"] != "light" || doc["focusView"] != false || doc["custom"] == nil {
		t.Fatalf("tui.json = %s", raw)
	}
	tc, err := loadTUIConfig(path)
	if err != nil || tc.FocusView || tc.Theme != "light" {
		t.Fatalf("reload: %+v %v", tc, err)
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
