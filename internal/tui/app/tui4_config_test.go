package app

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	sxh "github.com/sxh-io/sxh"
	"github.com/sxh-io/sxh/internal/settings/prefstest"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// cfgFixture is a fixture with the user directory ($HOME/.sxh) under a
// temporary home and a preference store over it: settings.json there is
// the user settings file (served by prefstest, through the daemon's own
// settings store), ../.sxh.json the global state file. files are written
// into the user directory before the attach hooks run.
func cfgFixture(t *testing.T, files map[string]string, prep func(l *daemonlink.FakeLink), features ...string) *fixture {
	t.Helper()
	// Scheduled status line runs are recorded, never slept on.
	old := statuslineDelay
	statuslineDelay = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	t.Cleanup(func() { statuslineDelay = old })

	home := shortTempDir(t) // tests read tui.json's path off the screen
	dir := filepath.Join(home, ".sxh")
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
	f.m.o.HistoryPath = filepath.Join(dir, "history.jsonl")
	f.prefs = withPrefStore(t, f, dir)
	f.m.cfg = tuiSettings{}
	f.run(f.m.runAttachHooks(), 0)
	return f
}

// withPrefStore gives the fixture's model a preference store whose user
// settings file is dir/settings.json.
func withPrefStore(t *testing.T, f *fixture, dir string) *prefstest.Daemon {
	t.Helper()
	d := prefstest.New(t, dir, filepath.Join(t.TempDir(), "ws"))
	s := &prefs.Store{Link: d, Workspace: d.Workspace, SessionID: f.m.sid(), Home: d.Layout()}
	v, _ := s.Load(context.Background())
	f.m.o.Prefs, f.m.prefs = s, v
	f.m.runPrefHooks()
	return d
}

func plainCfg(t *testing.T) *fixture { return cfgFixture(t, nil, nil) }

// settingsJSON reads the user settings file back as a map ({} when it
// does not exist).
func settingsJSON(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	return prefstest.ReadJSON(t, f.prefs.UserFile())
}

// globalJSON reads the global state file (~/.sxh.json) back.
func globalJSON(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	return prefstest.ReadJSON(t, f.prefs.GlobalFile())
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

// CONF-125: Claude Code's rows in its order, with its labels and values
// in a fresh directory; the search line has the focus, ↓ enters the
// list, the hints follow the row kind, Esc closes.
func TestConfigRowsAndKeysAsClaudeCode(t *testing.T) {
	f := plainCfg(t)
	f.command("/config")
	if f.topID() != cfgdlg.ID {
		t.Fatalf("top dialog %q", f.topID())
	}
	d := f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog)
	var got []string
	for _, r := range d.Tab(ConfigTabName).(*cfgdlg.Settings).Rows() {
		got = append(got, r.Label+"="+r.Shown())
	}
	want := []string{"Auto-compact=on", "Auto-compact window=auto", "Idle compaction=on", "Show tips=on", "Reduce motion=off",
		"Thinking mode=on", "Prompt suggestions=on", "Session recap=on", "Rewind code (checkpoints)=on", "Dynamic workflows=on",
		"Ultracode keyword trigger=on", "Dynamic workflow size=medium (default)", "Verbose output=off", "Terminal progress bar=on",
		"Show turn duration=on", "Time format=auto", "Default permission mode=Auto (default)", "Worktree base ref=fresh",
		"Use auto mode during plan=on", "Respect .gitignore in file picker=on", "Skip the /copy picker=off", "Copy on select=on",
		"Auto-scroll=on", "Open agents view by default=off", "← opens agents=on", "Auto-update channel=latest", "Theme=Dark mode", "Local notifications=Disabled",
		"Output style=default", "Language=Default (English)", "Editor mode=normal", "Question auto-continue timeout=never",
		"Show last response in external editor=off", "Show PR status footer=on", "Model=gpt-6-luna",
		"Auto-connect to IDE (external terminal)=off", "Dialog expiry=default", "Messages from your other sessions=default",
		"Delivery notices to and from cloud and Remote Control sessions=on",
		"Motion=full", "Spinner verbs=whimsical", "Mouse=off", "Terminal title=off", "Footer status=on"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
	f.mustContain("Settings", "Status", "Config", "Usage", "⌕ Search settings…", "Auto-compact", "auto ›",
		"↓ to navigate · ↑ to switch tabs · Esc to go back")
	f.key("down")
	f.mustContain("❯ Auto-compact", "↑/↓ to navigate · Space to toggle · / to search · Esc to close")
	f.key("down")
	f.mustContain("↑/↓ to navigate · / to search · Enter to open · Esc to close")
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc did not close: %q", f.topID())
	}
}

// CONF-126, CONF-127: each row writes where Claude Code writes it: user
// settings (booleans as true/false; Thinking mode on removes the key),
// the global state file, the local settings; the change shows at once;
// closing records one line per row, in the order first changed, with
// the final value.
// CONF-138: the messaging rows sit behind one "Messaging  2 settings ›"
// row as Claude Code's; Enter opens them under a "Messaging" heading,
// Esc goes back, a search shows them in place; the writes go to the
// user settings (the default value removes the key).
func TestConfigMessagingGroup(t *testing.T) {
	f := plainCfg(t)
	f.command("/config")
	if strings.Contains(f.screen(), "Messages from your other sessions") {
		t.Fatal("the group rows show in the list")
	}
	f.key("down")
	for i := 0; i < 60 && !strings.Contains(f.screen(), "❯ Messaging"); i++ {
		f.key("down")
	}
	f.mustContain("❯ Messaging")
	f.key("enter")
	f.mustContain("Messages from your other sessions", "Delivery notices", "Esc to go back")
	if strings.Contains(f.screen(), "Auto-compact") {
		t.Fatal("the group shows other rows")
	}
	f.key("down")
	f.key("enter")
	f.mustContain("always", "two sessions can keep waking each other")
	f.key("down")
	f.key("enter")
	if got := settingsJSON(t, f)["remoteMessageReceipts"]; got != "always" {
		t.Fatalf("remoteMessageReceipts = %v", got)
	}
	f.key("esc")
	f.mustContain("❯ Messaging", "2 settings ›")
	f.key("esc")
	f.command("/config")
	f.typeText("messages from")
	f.mustContain("Messages from your other sessions")
}

func TestConfigWritesWhereClaudeCodeWrites(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/config")
	f.typeText("verbose")
	f.key("down")
	f.key("space")
	if !f.m.verbose || settingsJSON(t, f)["verbose"] != true {
		t.Fatalf("verbose %v / %v", f.m.verbose, settingsJSON(t, f))
	}
	f.key("/")
	for range "verbose" {
		f.key("backspace")
	}
	f.typeText("copy on")
	f.key("down")
	f.key("space")
	if globalJSON(t, f)["copyOnSelect"] != false || f.m.o.CopyOnSelect {
		t.Fatalf("copyOnSelect: %v", globalJSON(t, f))
	}
	f.key("/")
	for range "copy on" {
		f.key("backspace")
	}
	f.typeText("thinking")
	f.key("down")
	f.key("space")
	if settingsJSON(t, f)["alwaysThinkingEnabled"] != false {
		t.Fatalf("thinking off: %v", settingsJSON(t, f))
	}
	f.key("space")
	if _, set := settingsJSON(t, f)["alwaysThinkingEnabled"]; set {
		t.Fatalf("thinking on keeps the key: %v", settingsJSON(t, f))
	}
	f.key("/")
	for range "thinking" {
		f.key("backspace")
	}
	f.typeText("notif")
	f.key("down")
	f.mustContain("‹ Disabled ›", "←/→ to adjust")
	f.key("right")
	if settingsJSON(t, f)["preferredNotifChannel"] != "auto" {
		t.Fatalf("notif: %v", settingsJSON(t, f))
	}
	f.key("right")
	f.mustContain("‹ iTerm2 (OSC 9) ›")
	f.key("esc")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	rec := p.out()
	for _, l := range []string{"Set Verbose output to on", "Set Copy on select to off", "Set Thinking mode to on", "Set Local notifications to iTerm2 (OSC 9)"} {
		if !strings.Contains(rec, l) {
			t.Fatalf("record lacks %q:\n%s", l, rec)
		}
	}
	if strings.Index(rec, "Set Verbose output") > strings.Index(rec, "Set Local notifications") {
		t.Fatalf("record order:\n%s", rec)
	}
}

// CONF-126: a submenu row (Time format) takes the pane, ✔ on the value
// in use; Enter selects and writes it; the Language row takes text and
// an empty value removes the key; Dynamic workflow size goes to the
// global state file.
func TestConfigSubmenusAndText(t *testing.T) {
	f := plainCfg(t)
	f.command("/config")
	f.typeText("time format")
	f.key("down")
	f.key("enter")
	f.mustContain("Time format", "❯ ✔ auto", "24-hour-utc", "↑/↓ to navigate · Enter to select · Esc to go back")
	if strings.Contains(f.screen(), "Search settings") {
		t.Fatalf("the submenu does not take the pane:\n%s", f.screen())
	}
	f.key("down")
	f.key("down")
	f.key("enter")
	if settingsJSON(t, f)["timeFormat"] != "24-hour" || !f.m.o.TimeFormat.H24 {
		t.Fatalf("timeFormat: %v clock24 %v", settingsJSON(t, f), f.m.o.TimeFormat)
	}
	f.mustContain("Time format  24-hour ›")
	f.key("/")
	for range "time format" {
		f.key("backspace")
	}
	f.typeText("language")
	f.key("down")
	f.key("enter")
	f.mustContain("Response and voice language", "> e.g., Japanese", "Leave empty for default (English)", "Enter to save · Esc to go back")
	f.typeText("French")
	f.key("enter")
	if settingsJSON(t, f)["language"] != "French" {
		t.Fatalf("language: %v", settingsJSON(t, f))
	}
	f.key("enter")
	for range "French" {
		f.key("backspace")
	}
	f.key("enter")
	if _, set := settingsJSON(t, f)["language"]; set {
		t.Fatalf("an empty language keeps the key: %v", settingsJSON(t, f))
	}
	f.key("/")
	for range "language" {
		f.key("backspace")
	}
	f.typeText("workflow size")
	f.key("down")
	f.key("left")
	if globalJSON(t, f)["workflowSizeGuideline"] != "small" {
		t.Fatalf("workflow size: %v", globalJSON(t, f))
	}
}

// CONF-128: /config key=value takes Claude Code's row ids and answers
// with its words, one line per pair.
func TestConfigKeyValueAsClaudeCode(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/config verbose=yes editor=vim foo=bar tips=maybe notifChannel=x dialogExpiry=5m theme=nope verbose timeFormat=24-hour")
	want := []string{
		"Set Verbose output to true",
		"Set Editor mode to vim",
		"foo isn't a /config setting. Run /config to see what's available.",
		`Show tips takes true or false, not "maybe".`,
		"Local notifications takes one of: auto, iterm2, terminal_bell, iterm2_with_bell, kitty, ghostty, notifications_disabled.",
		"Dialog expiry can't be enabled with key=value — open /config to change it from the panel.",
		"Theme takes one of: auto, dark, light, light-daltonized, dark-daltonized, light-ansi, dark-ansi. For custom themes, use /theme.",
		`Expected key=value, got "verbose". Run /config to open settings.`,
		"Set Time format to 24-hour",
	}
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.out() != strings.Join(want, "\n") || p.Display != "" {
		t.Fatalf("record %q (display %q)", p.out(), p.Display)
	}
	// Refusals alone are a system line.
	f.command("/config nope=1")
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Display != "system" {
		t.Fatalf("refusal display %q", p.Display)
	}
	got := settingsJSON(t, f)
	if got["verbose"] != true || got["editorMode"] != "vim" || got["timeFormat"] != "24-hour" || !f.m.comp.VimEnabled() {
		t.Fatalf("settings %v vim %v", got, f.m.comp.VimEnabled())
	}
	if _, set := got["spinnerTipsEnabled"]; set {
		t.Fatal("a refused value was written")
	}
}

func TestConfigSearchTakesKeysBoundElsewhere(t *testing.T) {
	f := plainCfg(t)
	f.command("/config")
	f.typeText("a?b c")
	f.key("backspace")
	f.mustContain("⌕ a?b")
	if f.topID() != cfgdlg.ID {
		t.Fatalf("top %q", f.topID())
	}
	f.send(tea.PasteMsg{Content: "mouse"})
	f.mustContain("⌕ a?b mouse")
	q := f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog).Tab(ConfigTabName).(*cfgdlg.Settings).Query()
	if q != "a?b mouse" {
		t.Fatalf("query %q", q)
	}
}

// CONF-120: a setting the store cannot write is applied for the session
// and the toast says it was not saved.
func TestConfigWithoutStore(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.command("/config")
	f.typeText("motion")
	f.key("down")
	f.key("down") // Motion (Reduce motion is first)
	f.key("right")
	if f.m.o.Motion != anim.MotionReduced || !strings.Contains(f.toastText(), "not saved: no settings store") {
		t.Fatalf("motion %v toast %q", f.m.o.Motion, f.toastText())
	}
}

// CONF-120: verbose and the footer status are read from the settings at
// start.
func TestConfigStartupSettings(t *testing.T) {
	f := cfgFixture(t, map[string]string{"settings.json": `{"verbose": true, "sxhTui": {"footerStatus": false}}`}, nil)
	if !f.m.verbose || !f.m.cfg.hideRight {
		t.Fatalf("verbose=%v hideRight=%v", f.m.verbose, f.m.cfg.hideRight)
	}
	f.command("/config footerStatus=on")
	f.advance(7 * time.Second) // the toast expires
	if f.m.cfg.hideRight {
		t.Fatalf("footer status still hidden after footerStatus=on:\n%s", f.screen())
	}
	if v := settingsJSON(t, f)["sxhTui"].(map[string]any)["footerStatus"]; v != true {
		t.Fatalf("sxhTui.footerStatus = %v", v)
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
	// /config opens on its own tab even when another one sorts first;
	// ↑ from the search line reaches the tab bar, where ←/→ switch.
	f.mustContain("Status", "Config", "Search settings…", "↓ to navigate · ↑ to switch tabs · Esc to go back")
	f.key("up")
	f.mustContain("↓ to navigate · ←/→ to switch · Esc to close")
	f.key("left")
	f.mustContain("extra tab body")
	f.key("right")
	f.mustContain("Search settings…")
	f.key("tab")
	f.mustContain("extra tab body")
	f.key("shift+tab")
	f.mustContain("Search settings…")
	f.key("esc")
	if f.topID() != "" {
		t.Fatal("Esc did not close")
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
	if _, set := settingsJSON(t, f)["theme"]; set {
		t.Fatal("preview wrote the theme")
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
	if _, set := settingsJSON(t, f)["theme"]; set {
		t.Fatal("Esc wrote the theme")
	}

	// Enter saves; a custom theme file is applied.
	f.command("/theme")
	for f.m.th.Name != "solar" {
		f.key("down")
	}
	f.key("enter")
	if f.m.th.Name != "solar" || settingsJSON(t, f)["theme"] != "solar" {
		t.Fatalf("theme %s, tui.json %v", f.m.th.Name, settingsJSON(t, f)["theme"])
	}
	if !strings.Contains(f.toastText(), "Theme set to solar · saved to ~/.sxh/settings.json") {
		t.Fatalf("toast %q", f.toastText())
	}
	// The picker reopens with the saved theme marked.
	f.command("/theme")
	f.mustContain("❯ ✔ solar (custom)")
	// A digit chooses directly.
	f.key("3")
	if f.m.th.Name != "light" || settingsJSON(t, f)["theme"] != "light" {
		t.Fatalf("digit: theme %s", f.m.th.Name)
	}
}

func TestThemeByName(t *testing.T) {
	f := themeFixture(t)
	f.command("/theme light-daltonized")
	if f.m.th.Name != "light-daltonized" || settingsJSON(t, f)["theme"] != "light-daltonized" {
		t.Fatalf("theme %s", f.m.th.Name)
	}
	f.command("/theme nosuch")
	if !strings.Contains(f.toastText(), "Unknown theme nosuch") || f.m.th.Name != "light-daltonized" {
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
	f.mustContain("Created ~/.sxh/themes/custom.json", "/theme custom")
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
	if f.m.th.Name != "light" || !strings.Contains(f.toastText(), "not saved: no settings store") {
		t.Fatalf("theme %s toast %q", f.m.th.Name, f.toastText())
	}
}

// ---- /statusline ----

func slFixture(command string) func(t *testing.T) *fixture {
	return func(t *testing.T) *fixture {
		cfg, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": command}})
		return cfgFixture(t, map[string]string{"settings.json": string(cfg)}, scriptModels, "model_switch")
	}
}

func TestGoldenStatuslineFooter(t *testing.T) {
	goldens(t, "statusline-footer", slFixture(`echo "calc ⎇ main"`), func(f *fixture) {})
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
	v, err := f.m.o.Prefs.Set(context.Background(), prefs.StatusLine, statusline.CommandConfig{Type: "command", Command: "echo n", RefreshInterval: 7, Padding: 2})
	if err != nil {
		t.Fatal(err)
	}
	f.m.prefs = v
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

	// A timeout is an error too, and the TUI keeps running.
	old := statuslineTimeout
	statuslineTimeout = 150 * time.Millisecond
	t.Cleanup(func() { statuslineTimeout = old })
	v, err := f.m.o.Prefs.Set(context.Background(), prefs.StatusLine, statusline.CommandConfig{Type: "command", Command: "sleep 5"})
	if err != nil {
		t.Fatal(err)
	}
	f.m.prefs = v
	f.run(f.m.statuslineReload(), 0)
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

func TestStatuslineInvalidConfigAndNoConfigDir(t *testing.T) {
	// The daemon refuses an invalid statusLine with the whole file (its
	// diagnostic is /doctor's): no command runs.
	f := cfgFixture(t, map[string]string{"settings.json": `{"statusLine": {"type": "http", "command": "x"}}`}, nil)
	if f.m.cfg.sl.runs != 0 {
		t.Fatal("an invalid statusLine ran a command")
	}
}

// ---- /doctor ----

// doctorPane is a fixture whose client may not submit: /doctor shows
// its local report as a pane.
func doctorPane(t *testing.T, files map[string]string, errs ...obj) *fixture {
	f := cfgFixture(t, files, scriptSettingsErrors(errs), "settings")
	if f.topID() == settingsErrorsID {
		f.key("3") // continue past the start dialog
	}
	f.m.o.Role = daemonlink.RoleObserver
	return f
}

// defaultModeError is the daemon's validation error of an invalid
// permissions.defaultMode.
var defaultModeError = obj{"file": "/home/dev/.sxh/settings.json", "path": "permissions.defaultMode", "severity": "warning",
	"message": `Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"`}

func TestGoldenDoctor(t *testing.T) {
	goldens(t, "doctor-ok", func(t *testing.T) *fixture { return doctorPane(t, nil) }, func(f *fixture) { f.command("/doctor") })
}

func TestGoldenDoctorProblems(t *testing.T) {
	goldens(t, "doctor-problems", func(t *testing.T) *fixture {
		return doctorPane(t, map[string]string{
			"settings.json":    `{"theme": "nosuch"}`,
			"keybindings.json": `{"version": 1, "bindings": [{"context": "nowhere", "bindings": {"x": "app:exit"}}]}`,
		}, defaultModeError)
	}, func(f *fixture) {
		f.link.SetError(daemonlink.ErrFakeOutage)
		f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnReconnecting})
		f.command("/doctor")
	})
}

// CONF-135: the local report lists the settings files' problems as
// Claude Code's "Invalid settings" lines, and the old files still in
// place.
func TestDoctorReportsProblemsWithFixes(t *testing.T) {
	f := doctorPane(t, map[string]string{
		"keybindings.json": `{not json`,
		"themes/x.json":    `{}`,
	}, defaultModeError)
	f.m.o.FormerFiles = []string{"~/.sxh/tui.json is not read any more"}
	f.send(tea.WindowSizeMsg{Width: 140, Height: 60})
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
		"Configuration", "✔ Settings", "problems below", "⚠ Invalid settings", "settings.json › permissions.defaultMode",
		"The values listed were skipped",
		"⚠ Old files", "~/.sxh/tui.json is not read any more",
		"✘ keybindings.json", "delete the file to use the default keys",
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

// CONF-136: /doctor is a checkup turn, as Claude Code's: the notice
// line first, then the turn, whose prompt carries the local report.
func TestDoctorIsACheckupTurn(t *testing.T) {
	f := cfgFixture(t, nil, scriptSettingsErrors([]obj{defaultModeError}), "settings")
	if f.topID() == settingsErrorsID {
		f.key("1") // Continue
	}
	f.command("/doctor hooks")
	if f.topID() == "doctor" {
		t.Fatal("a client that may submit got the pane")
	}
	f.mustContain("/status checks your setup if the model can't be reached")
	var prompt string
	for _, c := range f.link.Calls() {
		raw, _ := json.Marshal(c.Args)
		if strings.Contains(string(raw), "Health-check the user's sxh setup") {
			prompt = string(raw)
		}
	}
	for _, want := range []string{"Invalid settings", "permissions.defaultMode", "focus on: hooks", "Daemon"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the turn lacks %q: %s (calls %v)", want, prompt, methodNames(f.link))
		}
	}
}

func TestDoctorVersionMismatch(t *testing.T) {
	f := doctorPane(t, nil)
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

// TestReleaseNotes: Claude Code 2.1.337's picker and notices.
func TestReleaseNotes(t *testing.T) {
	old := releaseNotes
	releaseNotes = sampleChangelog
	t.Cleanup(func() { releaseNotes = old })
	f := plainCfg(t)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 40})
	f.command("/release-notes")
	// "Unreleased" and "0.1.0" (no "- " items) are not versions with notes.
	f.mustContain("Release notes", "All versions", "2 versions", "Version 0.0.2", "1 item", "Version 0.0.1", "Enter to view · Esc to close")
	f.lacks("Unreleased")
	f.lacks("Version 0.1.0")
	f.key("down") // Version 0.0.2
	f.key("enter")
	if f.topID() != "" {
		t.Fatal("the picker stayed open")
	}
	f.mustContain("Version 0.0.2:", "· Second.")
	f.command("/release-notes")
	f.key("enter") // All versions, oldest first
	scr := f.screen()
	if i, j := strings.LastIndex(scr, "Version 0.0.1:"), strings.LastIndex(scr, "Version 0.0.2:"); i < 0 || j < i {
		t.Fatalf("All versions:\n%s", scr)
	}
	// Esc adds nothing.
	n := len(f.m.s.Items())
	f.command("/release-notes")
	f.key("esc")
	if f.topID() != "" || len(f.m.s.Items()) != n {
		t.Fatal("Esc added a notice or left the picker open")
	}
	// No notes: the changelog link.
	releaseNotes = "# Changelog\n"
	f.command("/release-notes")
	f.mustContain("See the full changelog at:", "https://github.com/jymchng/sxh/blob/main/CHANGELOG.md")
}

func TestReleaseNotesParseTheRepositoryChangelog(t *testing.T) {
	notes := parseReleaseNotes(sxh.Changelog)
	if len(notes) < 3 || !versionLike(notes[0].version) || !versionLess(notes[1].version, notes[0].version) {
		t.Fatalf("embedded changelog: %+v", notes[:min(len(notes), 3)])
	}
	got := parseReleaseNotes("## v1.2.0 — 2026-01-01 — x\n\n### Added\n- **A** first\n  wrapped.\n- B\n\n## v1.10.0 — y\n- C\n")
	if len(got) != 2 || got[0].version != "1.10.0" || strings.Join(got[1].items, "|") != "**A** first wrapped.|B" {
		t.Fatalf("parse: %+v", got)
	}
	if releaseVersionText(got[1]) != "Version 1.2.0:\n· **A** first wrapped.\n· B" {
		t.Fatalf("text %q", releaseVersionText(got[1]))
	}
}

// ---- /feedback ----

func TestGoldenFeedback(t *testing.T) {
	goldens(t, "feedback-menu", plainCfg, func(f *fixture) { f.command("/feedback") })
}

func TestFeedbackWritesALocalBundle(t *testing.T) {
	prev := gitRun
	gitRun = func(dir string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "rev-parse --abbrev-ref HEAD":
			return "main", nil
		case "rev-parse HEAD":
			return "0123456789abcdef", nil
		case "remote get-url origin":
			return "https://user:hunter2@example.com/calc.git", nil
		case "status --porcelain":
			return " M calc.go", nil
		}
		return "", nil
	}
	t.Cleanup(func() { gitRun = prev })
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("conversation.list", map[string]any{"items": []map[string]any{
			{"id": "i1", "seq": 1, "type": "user_message", "content": map[string]any{"text": "my key is sk-ant-abcdefghijklmnop1234 ok"}},
			{"id": "i2", "seq": 2, "type": "assistant_message", "content": map[string]any{"text": "noted", "api_key": "plain"}},
		}})
	}), recFeatures...)
	f.command("/bug")
	if f.topID() != "feedback" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Submit feedback / bug report", "Describe the issue", "Enter to continue · Esc to cancel")
	f.key("enter")
	f.mustContain("Describe the issue first.")
	f.typeText("the parser hangs")
	f.key("enter")
	f.mustContain("How much session history should we include?", "1. This session only", "2. This session + the last 24 hours", "3. This session + the last 7 days")
	f.key("enter")
	f.mustContain("An archive will be saved to disk containing:", "- Your feedback / bug description: the parser hangs",
		"- Environment info: "+runtime.GOOS+",", ", v0.1.0",
		"- Git repo metadata: main, 0123456 @", "https://[REDACTED]@example.com/calc.git, not synced, has local changes",
		"- Session transcript: this session only",
		"- Recent error messages: up to the last 100 since you launched sxh (may", "include file paths)",
		"Nothing leaves this machine until you send the bundle file.", "No, edit the report", "Yes, save it", "← to go back")
	f.key("down")
	f.key("enter")
	f.mustContain("Feedback bundle saved", "Bundle: ", "Reference ID: sxh-20261202-120000-", "Attach this file to your issue at "+issuesURL+".")
	dir := filepath.Join(filepath.Dir(f.m.o.HistoryPath), "feedback-bundles")
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 1 || !strings.HasSuffix(ents[0].Name(), ".zip") {
		t.Fatalf("bundles %v %v", ents, err)
	}
	path := filepath.Join(dir, ents[0].Name())
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("bundle mode %v", st.Mode().Perm())
	}
	zr, err := zip.OpenReader(path)
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "feedback.json" {
		t.Fatalf("zip %v", err)
	}
	rc, _ := zr.File[0].Open()
	raw, _ := io.ReadAll(rc)
	rc.Close()
	zr.Close()
	var doc struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"description":"the parser hangs"`, `"scope":"session"`, `my key is [REDACTED] ok`, `"api_key":"[REDACTED]"`, `"text":"noted"`} {
		if !strings.Contains(doc.Content, want) {
			t.Fatalf("bundle lacks %s: %s", want, doc.Content)
		}
	}
	if strings.Contains(doc.Content, "sk-ant-") || strings.Contains(doc.Content, "hunter2") {
		t.Fatalf("the bundle leaks a secret: %s", doc.Content)
	}
	f.key("esc")
	wantRecord(t, f, "bug", "", "Feedback bundle saved to `"+path+"`", "system", false)
}

func TestFeedbackCancelAndEdit(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/feedback slow startup")
	f.mustContain("slow startup")
	f.key("enter")
	f.key("enter")
	f.key("left") // back to the scope
	f.mustContain("How much session history should we include?")
	f.key("enter")
	f.key("enter") // "No, edit the report"
	f.mustContain("Describe the issue")
	f.key("esc")
	wantRecord(t, f, "feedback", "slow startup", "Feedback cancelled", "system", false)
	ents, _ := os.ReadDir(filepath.Join(filepath.Dir(f.m.o.HistoryPath), "feedback-bundles"))
	if len(ents) != 0 {
		t.Fatalf("cancel wrote %d files", len(ents))
	}
	// /share is /bug's alias.
	f.command("/share")
	if f.topID() != "feedback" {
		t.Fatalf("top %q", f.topID())
	}
}

func TestRedactSecrets(t *testing.T) {
	for in, want := range map[string]string{
		"token ghp_abcdefghijklmnopqrstuvwxyz":   "token [REDACTED]",
		"export OPENAI_API_KEY=abcdef123456":     "export OPENAI_API_KEY=[REDACTED]",
		"Authorization: Bearer abc.def.ghi-1234": "Authorization: [REDACTED]",
		"AKIAABCDEFGHIJKLMNOP here":              "[REDACTED] here",
		"plain text":                             "plain text",
	} {
		if got := redactSecrets(in); got != want {
			t.Errorf("redactSecrets(%q) = %q, want %q", in, got, want)
		}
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

// CONF-139: /config never overwrites a settings file it cannot read: the
// daemon refuses the write (Claude Code keeps the last valid settings
// and reports the file under Settings Error); the file stays as it was
// and the reason is shown.
func TestConfigBrokenSettingsFileIsNotOverwritten(t *testing.T) {
	const broken = "{\"verbose\": true,,}"
	f := cfgFixture(t, map[string]string{"settings.json": broken}, withRecords(nil), recFeatures...)
	f.command("/config verbose=false")
	body, err := os.ReadFile(f.prefs.UserFile())
	if err != nil || string(body) != broken {
		t.Fatalf("the broken file changed: %q %v", body, err)
	}
	if got := f.toastText(); !strings.Contains(got, "not saved") || !strings.Contains(got, "syntax errors") {
		t.Fatalf("toast %q", got)
	}
	// The panel refuses the same way.
	f.command("/config")
	f.key("down")
	f.key("space")
	if body, _ := os.ReadFile(f.prefs.UserFile()); string(body) != broken {
		t.Fatalf("the panel overwrote the broken file: %q", body)
	}
}

// CONF-139: the Auto-update channel row as Claude Code's: latest asks
// "Switch to stable channel" (take stable even if older, or stay on this
// version until stable catches up: minimumVersion); on stable, Enter
// goes back to latest and removes both keys. sxh update follows them.
func TestConfigAutoUpdateChannel(t *testing.T) {
	f := plainCfg(t)
	f.m.o.Version = "0.1.40"
	f.command("/config")
	f.typeText("auto-update")
	f.key("down")
	f.mustContain("❯ Auto-update channel", "latest ›")
	f.key("enter")
	f.mustContain("Switch to stable channel", "The stable channel may be older than the version you're running (0.1.40).",
		"Use the stable version, even if older", "Stay on 0.1.40 until stable catches up")
	f.key("down")
	f.key("enter")
	got := settingsJSON(t, f)
	if got["autoUpdatesChannel"] != "stable" || got["minimumVersion"] != "0.1.40" {
		t.Fatalf("stay: %v", got)
	}
	f.mustContain("❯ Auto-update channel", "stable")
	f.key("enter")
	got = settingsJSON(t, f)
	if _, set := got["autoUpdatesChannel"]; set {
		t.Fatalf("latest kept the key: %v", got)
	}
	if _, set := got["minimumVersion"]; set {
		t.Fatalf("latest kept minimumVersion: %v", got)
	}
	f.key("enter")
	f.key("enter") // Use the stable version, even if older
	if got = settingsJSON(t, f); got["autoUpdatesChannel"] != "stable" || got["minimumVersion"] != nil {
		t.Fatalf("downgrade: %v", got)
	}
}

// CONF-161: the status line under the hook policy, as Claude Code: with
// disableAllHooks in the managed settings no command runs; with
// disableAllHooks elsewhere, or allowManagedHooksOnly in the managed
// settings, only the managed statusLine runs. A value that reaches the
// client after start-up (settings.changed, the session's flag or
// profile settings) is read again.
func TestStatuslineUnderTheHookPolicy(t *testing.T) {
	cmd := func(s string) string {
		return `"statusLine": {"type": "command", "command": "echo ` + s + `"}`
	}
	for _, c := range []struct {
		name, user, managed, want string
	}{
		{"no policy", cmd("user"), `{}`, "echo user"},
		{"managed disableAllHooks", cmd("user"), `{"disableAllHooks": true, ` + cmd("managed") + `}`, ""},
		{"user disableAllHooks", `"disableAllHooks": true, ` + cmd("user"), `{` + cmd("managed") + `}`, "echo managed"},
		{"user disableAllHooks, no managed line", `"disableAllHooks": true, ` + cmd("user"), `{}`, ""},
		{"allowManagedHooksOnly", cmd("user"), `{"allowManagedHooksOnly": true}`, ""},
		{"allowManagedHooksOnly, managed line", cmd("user"), `{"allowManagedHooksOnly": true, ` + cmd("managed") + `}`, "echo managed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := cfgFixture(t, map[string]string{"settings.json": `{"theme": "dark"}`}, nil)
			f.prefs.SetManaged(t, c.managed)
			if err := os.WriteFile(f.prefs.UserFile(), []byte(`{`+c.user+`}`), 0o644); err != nil {
				t.Fatal(err)
			}
			// The file changed after start-up: settings.changed.
			f.emit(f.ev("settings.changed", map[string]any{"scope": "user"}))
			if got := f.m.cfg.sl.cfg.Command; got != c.want {
				t.Fatalf("status line command %q, want %q", got, c.want)
			}
		})
	}
}
