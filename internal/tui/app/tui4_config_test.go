package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	sxh "github.com/sxh-io/sxh"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// cfgFixture is a fixture with a config directory ($HOME/.config/sxh) and
// a state directory under a temporary home. files are written into the
// config directory before the attach hooks run.
func cfgFixture(t *testing.T, files map[string]string, prep func(l *daemonlink.FakeLink), features ...string) *fixture {
	t.Helper()
	// Scheduled status line runs are recorded, never slept on.
	old := statuslineDelay
	statuslineDelay = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	t.Cleanup(func() { statuslineDelay = old })

	home := shortTempDir(t) // tests read tui.json's path off the screen
	dir := filepath.Join(home, ".config", "sxh")
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := newTUI4Fixture(t, prep, features...)
	f.m.o.ConfigDir = dir
	f.m.o.Term.Home = home
	f.m.o.HistoryPath = filepath.Join(home, ".local", "state", "sxh", "history.jsonl")
	f.m.cfg = tuiSettings{}
	f.run(f.m.runAttachHooks(), 0)
	return f
}

func plainCfg(t *testing.T) *fixture { return cfgFixture(t, nil, nil) }

// tuiJSON reads tui.json back as a map.
func tuiJSON(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(f.m.settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("tui.json does not parse: %v\n%s", err, raw)
	}
	return v
}

// ---- /config ----

func TestGoldenConfig(t *testing.T) {
	goldens(t, "config-settings", plainCfg, func(f *fixture) {
		f.command("/config")
		f.key("down")
		f.key("down")
	})
}

func TestGoldenConfigSearch(t *testing.T) {
	goldens(t, "config-search", plainCfg, func(f *fixture) {
		f.command("/settings")
		f.typeText("mo")
	})
}

func TestConfigSearchListAndKeys(t *testing.T) {
	f := plainCfg(t)
	f.command("/config")
	if f.topID() != cfgdlg.ID {
		t.Fatalf("top dialog %q", f.topID())
	}
	// The search box has focus on open; the Status and Usage tabs sit
	// beside Config.
	f.mustContain("Settings", "Status", "Config", "Usage", "Search settings…", "Theme", "Motion", "Terminal title",
		"↓ to navigate · ←/→ to switch · Esc to close", "Saved to ~/.config/sxh/tui.json")

	// Typing filters; Esc clears the query first.
	f.typeText("verb")
	f.mustContain("Verbose output", "Spinner verbs", "Esc to clear")
	if strings.Contains(f.screen(), "Motion") {
		t.Fatalf("filter kept Motion:\n%s", f.screen())
	}
	f.key("esc")
	if f.topID() != cfgdlg.ID {
		t.Fatal("Esc with a query closed the dialog")
	}
	f.mustContain("Motion")

	// Down enters the list; Space toggles a boolean.
	f.key("down") // theme
	f.key("down") // motion
	f.key("down") // verbose
	f.mustContain("❯ Verbose output", `tui.json "verbose" · detailed transcript (ctrl+o)`, "Space to change")
	f.key("space")
	if !f.m.verbose {
		t.Fatal("verbose not applied live")
	}
	if v := tuiJSON(t, f)["verbose"]; v != true {
		t.Fatalf("tui.json verbose = %v", v)
	}
	f.key("enter") // Enter toggles too
	if f.m.verbose || tuiJSON(t, f)["verbose"] != false {
		t.Fatal("Enter did not toggle verbose back")
	}

	// Left/Right adjust an enum, in both directions; Enter cycles.
	f.key("up") // motion
	f.mustContain("❯ Motion", "←/→ to adjust")
	f.key("right")
	if f.m.o.Motion != anim.MotionReduced || tuiJSON(t, f)["motion"] != "reduced" {
		t.Fatalf("motion %v / %v", f.m.o.Motion, tuiJSON(t, f)["motion"])
	}
	f.key("left")
	if f.m.o.Motion != anim.MotionFull {
		t.Fatalf("left: motion %v", f.m.o.Motion)
	}
	f.key("enter")
	f.key("enter")
	if f.m.o.Motion != anim.MotionOff {
		t.Fatalf("enter twice: motion %v", f.m.o.Motion)
	}

	// Up from the first row returns to the search box; typing in the
	// list goes to the search box too.
	f.key("up")
	f.key("up")
	f.mustContain("↓ to navigate")
	f.key("down")
	f.typeText("t")
	f.mustContain("⌕ t", "↓ to navigate")
	f.key("esc")
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc did not close: %q", f.topID())
	}
}

func TestConfigSearchTakesKeysBoundElsewhere(t *testing.T) {
	f := plainCfg(t)
	f.command("/config")
	f.typeText("a?b c")
	f.key("backspace")
	f.mustContain("⌕ a?b ▏")
	if f.topID() != cfgdlg.ID {
		t.Fatalf("top %q", f.topID())
	}
	f.send(tea.PasteMsg{Content: "mouse"})
	f.mustContain("⌕ a?b mouse▏")
}

func TestConfigAppliesEverySettingLive(t *testing.T) {
	f := cfgFixture(t, map[string]string{"tui.json": `{"socket": "/run/x.sock", "futureKey": {"a": [1, 2]}}`}, nil)
	f.command("/config theme=light motion=off clock=24h spinnerVerbs=plain mouse=on title=on footerStatus=off verbose=on")
	m := f.m
	if m.th.Name != "light" || m.o.Motion != anim.MotionOff || !m.o.Clock24 || !m.o.PlainVerbs || !m.o.Term.Mouse || !m.o.Title || !m.verbose || !m.cfg.hideRight {
		t.Fatalf("not applied: theme=%s motion=%v clock24=%v plain=%v mouse=%v title=%v verbose=%v hide=%v",
			m.th.Name, m.o.Motion, m.o.Clock24, m.o.PlainVerbs, m.o.Term.Mouse, m.o.Title, m.verbose, m.cfg.hideRight)
	}
	if !strings.Contains(f.toastText(), "Set theme to light") {
		t.Fatalf("toast %q", f.toastText())
	}
	got := tuiJSON(t, f)
	want := map[string]any{"theme": "light", "motion": "off", "clock": "24h", "spinnerVerbs": "plain", "mouse": true, "title": true, "footerStatus": false, "verbose": true, "socket": "/run/x.sock"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("tui.json %s = %v, want %v", k, got[k], v)
		}
	}
	// Unknown keys survive the writes, in their place.
	raw, _ := os.ReadFile(m.settingsPath())
	if !strings.Contains(string(raw), `"futureKey": {`) || strings.Index(string(raw), "socket") > strings.Index(string(raw), "theme") {
		t.Fatalf("unknown keys or order lost:\n%s", raw)
	}
	// No temporary file is left behind.
	ents, _ := os.ReadDir(m.o.ConfigDir)
	if len(ents) != 1 {
		t.Fatalf("config dir has %d entries", len(ents))
	}
	// The composer follows the theme.
	if f.m.env().Theme.Name != "light" {
		t.Fatal("dialog env keeps the old theme")
	}
}

func TestConfigRejectsBadValues(t *testing.T) {
	f := plainCfg(t)
	for cmd, want := range map[string]string{
		"/config motion=fast":  `motion: "fast" is not one of full, reduced, off`,
		"/config mouse=maybe":  `mouse: "maybe" is not on or off`,
		"/config nope=1":       `unknown setting "nope"`,
		"/config theme":        "Usage: /config key=value",
		"/config theme=nosuch": `theme: "nosuch" is not one of`,
	} {
		f.command(cmd)
		if !strings.Contains(f.toastText(), want) {
			t.Errorf("%s: toast %q, want %q", cmd, f.toastText(), want)
		}
	}
	if _, err := os.Stat(f.m.settingsPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a rejected value wrote tui.json (%v)", err)
	}
}

func TestConfigBrokenFileIsNotOverwritten(t *testing.T) {
	f := cfgFixture(t, map[string]string{"tui.json": `{"theme": "light",`}, nil)
	f.command("/config")
	// The problem replaces the storage line: the file and what is wrong
	// with it (the line is cut at the dialog's width).
	f.mustContain(filepath.Join(f.m.o.ConfigDir, "tui.json") + ": ")
	f.key("down")
	f.key("down")
	f.key("right") // motion → reduced: applied, not saved
	if f.m.o.Motion != anim.MotionReduced {
		t.Fatal("motion not applied for the session")
	}
	if !strings.Contains(f.toastText(), "motion applied for this session, not saved") {
		t.Fatalf("toast %q", f.toastText())
	}
	raw, _ := os.ReadFile(f.m.settingsPath())
	if string(raw) != `{"theme": "light",` {
		t.Fatalf("broken tui.json was rewritten: %s", raw)
	}
}

func TestConfigWithoutConfigDir(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.command("/config")
	f.mustContain("this session only (no config directory)")
	f.key("down")
	f.key("down")
	f.key("right")
	if f.m.o.Motion != anim.MotionReduced || !strings.Contains(f.toastText(), "not saved: no config directory") {
		t.Fatalf("motion %v toast %q", f.m.o.Motion, f.toastText())
	}
}

func TestConfigStartupSettings(t *testing.T) {
	f := cfgFixture(t, map[string]string{"tui.json": `{"verbose": true, "footerStatus": false}`}, nil)
	if !f.m.verbose || !f.m.cfg.hideRight {
		t.Fatalf("verbose=%v hideRight=%v", f.m.verbose, f.m.cfg.hideRight)
	}
	if strings.Contains(f.footerText(), "gpt-6-luna") {
		t.Fatalf("footer status shown although footerStatus is false:\n%s", f.screen())
	}
	f.command("/config footerStatus=on")
	f.advance(7 * time.Second) // the toast expires
	// The footer's right side has no model name (Claude Code; owner
	// decision 2026-12-04); the setting only turns it back on.
	if f.m.cfg.hideRight {
		t.Fatalf("footer status still hidden after footerStatus=on:\n%s", f.screen())
	}
}

// extraTab is a second tab for the tab seam test.
type extraTab struct{}

func (extraTab) Lines(env dialogs.Env, w, h int) []string { return []string{"  extra tab body"} }
func (extraTab) Height(env dialogs.Env, w int) int        { return 1 }
func (extraTab) Hint(multi, narrow bool) string           { return "←/→ to switch · Esc to close" }
func (extraTab) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	return false, nil
}
func (extraTab) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }

func TestConfigTabSeam(t *testing.T) {
	saved := configTabs
	t.Cleanup(func() { configTabs = saved })
	configTabs = nil
	for _, c := range saved {
		if c.name == ConfigTabName {
			configTabs = append(configTabs, c)
		}
	}
	RegisterConfigTab("Status", 10, func(m *Model) cfgdlg.TabView { return extraTab{} })

	f := plainCfg(t)
	f.command("/config")
	// /config opens on its own tab even when another one sorts first.
	f.mustContain("Status", "Config", "Search settings…", "↓ to navigate · ←/→ to switch · Esc to close")
	f.key("left")
	f.mustContain("extra tab body")
	f.key("right")
	f.mustContain("Search settings…")
	f.key("tab")
	f.mustContain("extra tab body")
	f.key("shift+tab")
	f.mustContain("Search settings…")
	// In the list, ←/→ on a boolean row switch tabs; Tab always does.
	f.key("down")
	f.key("down")
	f.key("down") // verbose (boolean)
	f.mustContain("Space to change · Tab to switch")
	f.key("left")
	f.mustContain("extra tab body")
	f.key("esc")
	if f.topID() != "" {
		t.Fatal("Esc on another tab did not close")
	}
	// OpenConfig opens a named tab.
	f.run(f.m.OpenConfig("Status"), 0)
	f.mustContain("extra tab body")
}

// ---- /theme ----

const customTheme = `{"base": "light", "overrides": {"accent": "#ff00ff"}}`

func themeFixture(t *testing.T) *fixture {
	return cfgFixture(t, map[string]string{"themes/solar.json": customTheme, "themes/broken.json": `{"base": "dark", "overrides": {"nope": "#fff"}}`}, nil)
}

func TestGoldenTheme(t *testing.T) {
	goldens(t, "theme-picker", themeFixture, func(f *fixture) {
		f.command("/theme")
		f.key("down")
	})
}

func TestThemePickerPreviewSaveAndCancel(t *testing.T) {
	f := themeFixture(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/theme")
	if f.topID() != "theme" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Theme", "Auto (match terminal)", "❯ ✔ Dark mode", "Light mode (ANSI colors only)", "solar (custom)", "broken (custom)", `unknown token "nope"`, "New custom theme…", `console.log("Hello, sxh!");`)

	// Moving the highlight applies the theme live, without saving.
	f.key("down")
	if f.m.th.Name != "light" {
		t.Fatalf("highlight on Light, theme %s", f.m.th.Name)
	}
	if _, err := os.Stat(f.m.settingsPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview wrote tui.json")
	}
	f.key("up")
	f.key("up") // auto
	if f.m.th.Name != "dark" {
		t.Fatalf("auto resolved to %s", f.m.th.Name)
	}

	// Esc restores the theme in use before.
	f.key("down")
	f.key("down") // light
	f.key("esc")
	if f.m.th.Name != "dark" || f.topID() != "" {
		t.Fatalf("after Esc: theme %s top %q", f.m.th.Name, f.topID())
	}
	if !strings.Contains(f.toastText(), "Kept theme as Dark mode") {
		t.Fatalf("toast %q", f.toastText())
	}
	if _, err := os.Stat(f.m.settingsPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Esc wrote tui.json")
	}

	// Enter saves; a custom theme file is applied.
	f.command("/theme")
	for f.m.th.Name != "solar" {
		f.key("down")
	}
	f.key("enter")
	if f.m.th.Name != "solar" || tuiJSON(t, f)["theme"] != "solar" {
		t.Fatalf("theme %s, tui.json %v", f.m.th.Name, tuiJSON(t, f)["theme"])
	}
	if !strings.Contains(f.toastText(), "Theme set to solar · saved to ~/.config/sxh/tui.json") {
		t.Fatalf("toast %q", f.toastText())
	}
	// The picker reopens with the saved theme marked.
	f.command("/theme")
	f.mustContain("❯ ✔ solar (custom)")
	// A digit chooses directly.
	f.key("3")
	if f.m.th.Name != "light" || tuiJSON(t, f)["theme"] != "light" {
		t.Fatalf("digit: theme %s", f.m.th.Name)
	}
}

func TestThemeByName(t *testing.T) {
	f := themeFixture(t)
	f.command("/theme light-daltonized")
	if f.m.th.Name != "light-daltonized" || tuiJSON(t, f)["theme"] != "light-daltonized" {
		t.Fatalf("theme %s", f.m.th.Name)
	}
	f.command("/theme nosuch")
	if !strings.Contains(f.toastText(), `"nosuch" is not one of`) || f.m.th.Name != "light-daltonized" {
		t.Fatalf("toast %q theme %s", f.toastText(), f.m.th.Name)
	}
	// A theme file with problems still applies, and says what is wrong.
	f.command("/theme broken")
	if f.m.th.Name != "broken" || !strings.Contains(f.toastText(), `unknown token "nope"`) {
		t.Fatalf("theme %s toast %q", f.m.th.Name, f.toastText())
	}
}

func TestThemeNewCustom(t *testing.T) {
	f := plainCfg(t)
	f.command("/theme")
	f.key("down") // light: previewed
	f.key("up")
	f.key("up") // auto
	f.key("up") // wraps to New custom theme…
	f.mustContain("❯   New custom theme…")
	f.key("enter")
	path := filepath.Join(f.m.o.ConfigDir, "themes", "custom.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"base": "dark"`) {
		t.Fatalf("template: %s", raw)
	}
	f.mustContain("Created ~/.config/sxh/themes/custom.json", "/theme custom")
	if f.m.th.Name != "dark" {
		t.Fatalf("theme changed to %s", f.m.th.Name)
	}
	// The template is a valid theme, and a second one gets a new name.
	f.command("/theme custom")
	if f.m.th.Name != "custom" || strings.Contains(f.toastText(), "unknown") {
		t.Fatalf("theme %s toast %q", f.m.th.Name, f.toastText())
	}
	f.command("/theme")
	f.mustContain("custom (custom)")
	f.key("9")
	if _, err := os.Stat(filepath.Join(f.m.o.ConfigDir, "themes", "custom-2.json")); err != nil {
		t.Fatal(err)
	}
}

func TestThemeWithoutConfigDir(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.command("/theme")
	if strings.Contains(f.screen(), "New custom theme") {
		t.Fatal("New custom theme offered without a config directory")
	}
	f.key("down")
	f.key("enter")
	if f.m.th.Name != "light" || !strings.Contains(f.toastText(), "not saved: no config directory") {
		t.Fatalf("theme %s toast %q", f.m.th.Name, f.toastText())
	}
}

// ---- /statusline ----

func slFixture(command string) func(t *testing.T) *fixture {
	return func(t *testing.T) *fixture {
		cfg, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": command}})
		return cfgFixture(t, map[string]string{"tui.json": string(cfg)}, scriptModels, "model_switch")
	}
}

func TestGoldenStatuslineFooter(t *testing.T) {
	goldens(t, "statusline-footer", slFixture(`echo "calc ⎇ main"`), func(f *fixture) {})
}

func TestGoldenStatuslineInfo(t *testing.T) {
	goldens(t, "statusline-info", slFixture("echo hi"), func(f *fixture) {
		f.command("/statusline")
	})
}

func TestStatuslineCommandGetsSessionJSON(t *testing.T) {
	out := filepath.Join(t.TempDir(), "in.json")
	f := slFixture("cat > " + out + "; echo ready")(t)
	f.mustContain("ready")
	if strings.Contains(f.footerText(), "gpt-6-luna") {
		t.Fatalf("the built-in right side is still shown:\n%s", f.screen())
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var in statusline.Input
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if in.SessionID != "ses-1" || in.Cwd != "/home/dev/src/calc" || in.Model == nil || in.Model.ID != "gpt-6-luna" ||
		in.Workspace == nil || in.Workspace.ProjectDir != "/home/dev/src/calc" || in.Version != "0.1.0" ||
		in.Sxh == nil || in.Sxh.Connection != "connected" {
		t.Fatalf("input: %s", raw)
	}
	// Unknown data is omitted, not invented.
	for _, k := range []string{`"cost"`, `"context_window"`, `"effort"`} {
		if strings.Contains(string(raw), k) {
			t.Errorf("input has %s without data: %s", k, raw)
		}
	}

	// With usage and totals the cost and the context fill appear.
	cost := int64(1_250_000)
	f.m.s.SetExt(state.ExtUsageTotals, &state.UsageTotals{Input: 900, Output: 100, CostMicroUSD: &cost, Priced: true, APIMS: 4200, Requests: 1})
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna", "input_tokens": 250000, "output_tokens": 100}))
	f.send(statuslineTick{gen: f.m.cfg.sl.gen})
	raw, _ = os.ReadFile(out)
	in = statusline.Input{}
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	if in.ContextWindow == nil || in.ContextWindow.UsedPercentage == nil || *in.ContextWindow.UsedPercentage != 25 || in.ContextWindow.ContextWindowSize != 1000000 {
		t.Fatalf("context_window: %s", raw)
	}
	if in.Cost == nil || in.Cost.TotalAPIDurationMS == 0 {
		t.Fatalf("cost: %s", raw)
	}
}

func TestStatuslineDebounceAndRefresh(t *testing.T) {
	f := slFixture("echo n")(t)
	var delays []time.Duration
	var ticks []tea.Msg
	statuslineDelay = func(d time.Duration, msg tea.Msg) tea.Cmd {
		delays = append(delays, d)
		ticks = append(ticks, msg)
		return nil
	}
	if f.m.cfg.sl.runs != 1 {
		t.Fatalf("runs on attach = %d", f.m.cfg.sl.runs)
	}
	// Three session changes schedule three ticks 300 ms out; only the
	// last one runs the command.
	for i := 0; i < 3; i++ {
		f.emit(f.ev("session.updated", map[string]any{"name": "calc"}))
	}
	if len(ticks) != 3 || delays[0] != 300*time.Millisecond {
		t.Fatalf("ticks %d delays %v", len(ticks), delays)
	}
	for _, tk := range ticks {
		f.send(tk)
	}
	if f.m.cfg.sl.runs != 2 {
		t.Fatalf("runs after 3 debounced changes = %d, want 2", f.m.cfg.sl.runs)
	}
	// Streaming deltas alone do not schedule a run.
	n := len(ticks)
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "t1", "delta": "x"}))
	if len(ticks) != n {
		t.Fatal("a streaming delta scheduled a status line run")
	}

	// refreshInterval re-arms after each run.
	f.command("/statusline off")
	if err := cfgdlg.Set(f.m.settingsPath(), "statusLine", statusline.CommandConfig{Type: "command", Command: "echo n", RefreshInterval: 7, Padding: 2}); err != nil {
		t.Fatal(err)
	}
	delays, ticks = nil, nil
	f.run(f.m.statuslineReload(), 0)
	if len(delays) != 1 || delays[0] != 7*time.Second {
		t.Fatalf("refresh delays %v", delays)
	}
	runs := f.m.cfg.sl.runs
	f.send(ticks[0])
	if f.m.cfg.sl.runs != runs+1 || len(delays) != 2 {
		t.Fatalf("the refresh tick did not run and re-arm (runs %d, delays %v)", f.m.cfg.sl.runs, delays)
	}
	if st, _ := f.m.s.Ext(statusline.ExtCommand).(*statusline.CommandState); st == nil || st.Padding != 2 {
		t.Fatalf("padding not carried: %+v", st)
	}
}

func TestStatuslineRunsOneAtATime(t *testing.T) {
	f := slFixture("echo n")(t)
	var ticks []tea.Msg
	statuslineDelay = func(d time.Duration, msg tea.Msg) tea.Cmd { ticks = append(ticks, msg); return nil }
	cmd := f.m.statuslineExec() // started, not finished
	if cmd == nil || !f.m.cfg.sl.running {
		t.Fatal("run did not start")
	}
	if again := f.m.statuslineExec(); again != nil || !f.m.cfg.sl.dirty {
		t.Fatal("a second run started while one was running")
	}
	f.run(cmd, 0)
	if f.m.cfg.sl.running || f.m.cfg.sl.dirty || len(ticks) != 1 {
		t.Fatalf("after the run: running=%v dirty=%v ticks=%d", f.m.cfg.sl.running, f.m.cfg.sl.dirty, len(ticks))
	}
}

func TestStatuslineFailureIsShownDim(t *testing.T) {
	f := slFixture("echo boom >&2; exit 3")(t)
	f.mustContain("statusline: exit status 3: boom")
	f.command("/statusline")
	f.mustContain("Last run", "failed: exit status 3: boom")
	f.key("esc")

	// A timeout is an error too, and the TUI keeps running.
	old := statuslineTimeout
	statuslineTimeout = 150 * time.Millisecond
	t.Cleanup(func() { statuslineTimeout = old })
	f.command("/statusline sleep 5")
	f.advance(7 * time.Second)
	f.mustContain("statusline: timed out after 150ms")
}

func TestStatuslineOutputIsSanitised(t *testing.T) {
	f := slFixture(`printf '\033[31mred\033[0m \033]0;title\007\033[2Jok\nsecond line\n'`)(t)
	st, _ := f.m.s.Ext(statusline.ExtCommand).(*statusline.CommandState)
	if st == nil || st.Text != "\x1b[31mred\x1b[0m ok\x1b[m" {
		t.Fatalf("state %+v", st)
	}
	f.mustContain("red ok")
	if strings.Contains(f.screen(), "second line") || strings.Contains(f.screen(), "title") {
		t.Fatalf("unsanitised output:\n%s", f.screen())
	}
	f.checkFrame()
}

func TestStatuslineSetShowAndRemove(t *testing.T) {
	f := cfgFixture(t, map[string]string{"tui.json": `{"theme": "dark"}`}, nil)
	f.command("/statusline")
	f.mustContain("Status line", "Command:", "none (the footer shows the model and context)", `~/.config/sxh/tui.json "statusLine"`, "/statusline <command>", `"session_id": "ses-1"`)
	f.key("esc")

	f.command("/statusline echo from-cmd")
	if !strings.Contains(f.toastText(), "Status line command saved to ~/.config/sxh/tui.json") {
		t.Fatalf("toast %q", f.toastText())
	}
	sl, _ := tuiJSON(t, f)["statusLine"].(map[string]any)
	if sl["type"] != "command" || sl["command"] != "echo from-cmd" || tuiJSON(t, f)["theme"] != "dark" {
		t.Fatalf("tui.json %v", tuiJSON(t, f))
	}
	f.advance(7 * time.Second)
	f.mustContain("from-cmd")
	f.command("/statusline")
	f.mustContain("echo from-cmd", "on session changes (300 ms debounce)", "Last output:", "from-cmd")
	f.key("esc")

	f.command("/statusline off")
	if _, ok := tuiJSON(t, f)["statusLine"]; ok {
		t.Fatal("statusLine not removed")
	}
	f.advance(7 * time.Second)
	f.mustContain("gpt-6-luna") // the built-in right side is back
}

func TestStatuslineInvalidConfigAndNoConfigDir(t *testing.T) {
	f := cfgFixture(t, map[string]string{"tui.json": `{"statusLine": {"type": "http", "command": "x"}}`}, nil)
	f.mustContain(`statusline: statusLine.type: "http" is not`)
	if f.m.cfg.sl.runs != 0 {
		t.Fatal("an invalid statusLine ran a command")
	}

	g := newTUI4Fixture(t, nil)
	g.command("/statusline echo x")
	if !strings.Contains(g.toastText(), "No config directory") {
		t.Fatalf("toast %q", g.toastText())
	}
}

// ---- /doctor ----

func TestGoldenDoctor(t *testing.T) {
	goldens(t, "doctor-ok", plainCfg, func(f *fixture) { f.command("/doctor") })
}

func TestGoldenDoctorProblems(t *testing.T) {
	goldens(t, "doctor-problems", func(t *testing.T) *fixture {
		return cfgFixture(t, map[string]string{
			"tui.json":         `{"motion": "fast", "colour": "red", "theme": "nosuch"}`,
			"keybindings.json": `{"version": 1, "bindings": [{"context": "nowhere", "bindings": {"x": "app:exit"}}]}`,
		}, nil)
	}, func(f *fixture) {
		f.link.SetError(daemonlink.ErrFakeOutage)
		f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnReconnecting})
		f.command("/doctor")
	})
}

func TestDoctorReportsProblemsWithFixes(t *testing.T) {
	f := cfgFixture(t, map[string]string{
		"tui.json":         `{"motion": "fast", "colour": "red", "theme": "nosuch", "statusLine": {"command": ""}}`,
		"keybindings.json": `{not json`,
	}, nil)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 60})
	f.command("/doctor")
	if f.topID() != "doctor" {
		t.Fatalf("top %q", f.topID())
	}
	if len(f.link.CallsTo("runtime.health")) != 1 {
		t.Fatalf("runtime.health calls: %v", methodNames(f.link))
	}
	f.mustContain(
		"Daemon", "✔ Connection", "connected · /tmp/sxh.sock", "✔ Health", "sxh 0.1.0 · sxh-daemon 0.1.0",
		"Terminal", "Unicode glyphs", "kitty keyboard protocol not reported",
		"Configuration",
		`key "motion": "fast" is not one of full, reduced, off`,
		`key "colour": unknown key (ignored)`,
		"statusLine.command: empty",
		"⚠ Theme", "nosuch:", "Run /theme to pick a theme",
		"✘ keybindings.json", "delete the file to use the default keys",
		"1 problem · 3 warnings",
	)
	f.key("esc")
	if f.topID() != "" {
		t.Fatal("Esc did not close /doctor")
	}

	// A daemon that does not answer is a problem with a fix, not a crash.
	f.link.SetError(daemonlink.ErrFakeOutage)
	f.command("/doctor")
	f.mustContain("✘ Health", "runtime.health failed: fake outage", "Start sxh-daemon")
}

func TestDoctorVersionMismatch(t *testing.T) {
	f := plainCfg(t)
	f.m.o.Version = "0.2.0"
	f.send(tea.WindowSizeMsg{Width: 100, Height: 50})
	f.command("/doctor")
	f.mustContain("⚠ Versions", "sxh 0.2.0 · sxh-daemon 0.1.0", "restart sxh-daemon", "1 warning")
}

// ---- /release-notes ----

const sampleChangelog = `# Changelog

## Unreleased

### Added
- The terminal client sxh: sessions, model picker, settings and
  themes.
- ` + "`/doctor`" + ` checks the daemon connection.

### Fixed
- Restart cancels orphaned approvals.

## 0.1.0

First release.

## 0.0.2

- Second.

## 0.0.1

- First.
`

func TestGoldenReleaseNotes(t *testing.T) {
	old := releaseNotes
	releaseNotes = sampleChangelog
	t.Cleanup(func() { releaseNotes = old })
	goldens(t, "release-notes", plainCfg, func(f *fixture) { f.command("/release-notes") })
}

func TestReleaseNotes(t *testing.T) {
	old := releaseNotes
	releaseNotes = sampleChangelog
	t.Cleanup(func() { releaseNotes = old })
	f := plainCfg(t)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 40})
	f.command("/release-notes")
	f.mustContain("Release notes", "Unreleased", "Added",
		"- The terminal client sxh: sessions, model picker, settings and themes.",
		"0.1.0", "First release.", "0.0.2", "1 earlier section in CHANGELOG.md")
	if strings.Contains(f.screen(), "0.0.1") {
		t.Fatal("more than the recent sections are shown")
	}
	// It scrolls on a short screen.
	f.key("esc")
	f.send(tea.WindowSizeMsg{Width: 80, Height: 14})
	f.command("/release-notes")
	f.mustContain("more")
	before := f.screen()
	f.key("down")
	f.key("down")
	if f.screen() == before {
		t.Fatal("Down did not scroll")
	}
	f.key("esc")
	if f.topID() != "" {
		t.Fatal("Esc did not close")
	}
}

func TestReleaseNotesEmbedTheRepositoryChangelog(t *testing.T) {
	if !strings.Contains(sxh.Changelog, "# Changelog") {
		t.Fatal("CHANGELOG.md is not embedded")
	}
	f := plainCfg(t)
	lines := releaseNoteLines(f.m.env(), sxh.Changelog, 80)
	if len(lines) < 3 {
		t.Fatalf("embedded changelog renders %d lines", len(lines))
	}
	if got := releaseNoteLines(f.m.env(), "", 80); len(got) != 1 || !strings.Contains(got[0], "no release notes") {
		t.Fatalf("empty changelog: %q", got)
	}
}

// ---- /feedback ----

func TestGoldenFeedback(t *testing.T) {
	goldens(t, "feedback-menu", plainCfg, func(f *fixture) { f.command("/feedback") })
}

func TestFeedbackWritesALocalBundle(t *testing.T) {
	f := cfgFixture(t, nil, func(l *daemonlink.FakeLink) {
		l.Respond("events.replay", map[string]any{"cursor": 2, "events": []map[string]any{
			{"sequence": 1, "type": "turn.started", "payload": map[string]any{"input": "SECRET PROMPT"}},
			{"sequence": 2, "type": "message.completed", "payload": map[string]any{"text": "SECRET REPLY"}},
		}})
	})
	f.command("/bug")
	if f.topID() != "feedback" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Feedback", "sxh has no feedback service", issuesURL, "No prompts", "❯ 1. Write a diagnostics bundle", "2. Close")
	f.key("enter")
	path := filepath.Join(filepath.Dir(f.m.o.HistoryPath), "feedback-20261202-120000.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f.mustContain("Wrote ~/.local/state/sxh/feedback-20261202-120000.json", "Attach it to an issue at "+issuesURL)
	var b feedbackBundle
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	if b.TUIVersion != "0.1.0" || b.Daemon["version"] != "0.1.0" || b.Session["id"] != "ses-1" || len(b.RecentEvents) != 2 || b.RecentEvents[1].Type != "message.completed" {
		t.Fatalf("bundle: %s", raw)
	}
	if strings.Contains(string(raw), "SECRET") {
		t.Fatalf("the bundle leaks event payloads: %s", raw)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("bundle mode %v", st.Mode().Perm())
	}
}

func TestFeedbackCloseAndReplayError(t *testing.T) {
	f := plainCfg(t)
	f.command("/feedback")
	f.key("2")
	if f.topID() != "" {
		t.Fatal("Close did not close")
	}
	f.command("/feedback")
	f.key("esc")
	if f.topID() != "" {
		t.Fatal("Esc did not close")
	}
	ents, _ := os.ReadDir(filepath.Dir(f.m.o.HistoryPath))
	if len(ents) != 0 {
		t.Fatalf("closing wrote %d files", len(ents))
	}
	// Without events.replay the bundle says so instead of inventing
	// events.
	f.command("/feedback")
	f.key("1")
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(f.m.o.HistoryPath), "feedback-20261202-120000.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"recent_events_error": "`) || !strings.Contains(string(raw), `"recent_events": []`) {
		t.Fatalf("bundle: %s", raw)
	}
	// A second bundle in the same second is refused, not overwritten.
	f.command("/feedback")
	f.key("1")
	if !strings.Contains(f.toastText(), "Diagnostics bundle not written") {
		t.Fatalf("toast %q", f.toastText())
	}
}

// ---- registry ----

func TestSettingsCommandsAreListed(t *testing.T) {
	f := plainCfg(t)
	have := map[string]bool{}
	for _, it := range f.m.menuItems() {
		if it.Unavailable == "" {
			have[it.Name] = true
		}
	}
	for _, name := range []string{"config", "theme", "statusline", "doctor", "release-notes", "feedback"} {
		if !have[name] {
			t.Errorf("/%s is not available", name)
		}
	}
}
