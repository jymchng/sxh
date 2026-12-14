package app

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/changelog"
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
	// ART-15: the Artifacts row is shown only once the daemon can serve
	// the session's pages (page.list available), as Claude Code shows it
	// only once the feature is available.
	for _, r := range f.m.settingRows() {
		if r.Label == "Artifacts" {
			t.Fatal("Artifacts row shown while pages are unavailable")
		}
	}
	f.m.s.SetExt(extArtifactsAvailable, true)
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
		"Thinking mode=on", "Session recap=on", "Rewind code (checkpoints)=on", "Dynamic workflows=on",
		"Ultracode keyword trigger=on", "Dynamic workflow size=medium (default)", "Artifacts=on", "Verbose output=off", "Terminal progress bar=on",
		"Show turn duration=on", "Time format=auto", "Default permission mode=Auto (default)", "Worktree base ref=fresh",
		"Use auto mode during plan=on", "Respect .gitignore in file picker=on", "Skip the /copy picker=off", "Copy on select=on",
		"Auto-scroll=on", "Open agents view by default=off", "← opens agents=on", "Auto-update channel=latest", "Theme=Dark mode", "Local notifications=Disabled",
		"Output style=default", "Language=Default (English)", "Editor mode=normal", "Question auto-continue timeout=never",
		"Show last response in external editor=off", "Show PR status footer=on", "Model=gpt-6-luna",
		"Auto-connect to IDE (external terminal)=off", "Dialog expiry=default", "Messages from your other sessions=default",
		"Project instructions · cc-plugin-agents-md=claude-md-or-agents-md",
		"Motion=full", "Spinner verbs=whimsical", "Mouse=off", "Terminal title=off", "Footer status=on"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
	f.mustContain("Settings", "Status", "Config", "Usage", "⌕ Search settings…", "Auto-compact", "auto ›",
		"↓ to navigate · ↑ to switch tabs · esc to go back")
	f.key("down")
	f.mustContain("❯ Auto-compact", "↑/↓ to navigate · space to toggle · / to search · esc to close")
	f.key("down")
	f.mustContain("↑/↓ to navigate · / to search · enter to open · esc to close")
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
	// Claude Code 2.1.341 lists the delivery notices row with cloud or
	// Remote Control sessions only: alone, the messages row shows by
	// itself; with the notices written, the two make a group.
	f := plainCfg(t)
	f.command("/config")
	f.typeText("messages from")
	f.mustContain("Messages from your other sessions")
	if strings.Contains(f.screen(), "Delivery notices") {
		t.Fatal("delivery notices row shown without cloud sessions")
	}
	f.key("esc")
	f.key("esc")
	f = cfgFixture(t, map[string]string{"settings.json": `{"remoteMessageReceipts":"on"}`}, nil)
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
	f.mustContain("Messages from your other sessions", "Delivery notices", "esc to go back")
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
	for _, l := range []string{"Set Verbose output to **on**", "Set Copy on select to **off**", "Set Thinking mode to **on**", "Set Local notifications to **iTerm2 (OSC 9)**"} {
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
	f.mustContain("Time format", "❯ ✔ auto", "24-hour-utc", "↑/↓ to navigate · enter to select · esc to go back")
	if strings.Contains(f.screen(), "Search settings") {
		t.Fatalf("the submenu does not take the pane:\n%s", f.screen())
	}
	f.key("down")
	f.key("down")
	f.key("enter")
	if settingsJSON(t, f)["timeFormat"] != "24-hour" || !f.m.o.TimeFormat.H24 {
		t.Fatalf("timeFormat: %v clock24 %v", settingsJSON(t, f), f.m.o.TimeFormat)
	}
	f.mustContain("❯ Time format ", " 24-hour ›")
	f.key("/")
	for range "time format" {
		f.key("backspace")
	}
	f.typeText("language")
	f.key("down")
	f.key("enter")
	f.mustContain("Response and voice language", "> e.g., Japanese", "Leave empty for default (English)", "enter to save · esc to go back")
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
	f.command("/config verbose=yes editor=vim foo=bar tips=maybe notifChannel=x dialogExpiry=5m theme=nope timeFormat=24-hour")
	want := []string{
		"Set Verbose output to true",
		"Set Editor mode to vim",
		"foo isn't a /config setting. Run /config to see what's available.",
		`Show tips takes true or false, not "maybe".`,
		"Local notifications takes one of: auto, iterm2, terminal_bell, iterm2_with_bell, kitty, ghostty, notifications_disabled.",
		"Dialog expiry can't be enabled with key=value — open /config to change it from the panel.",
		"Theme takes one of: auto, dark, light, light-daltonized, dark-daltonized, light-ansi, dark-ansi. For custom themes, use /theme.",
		"Set Time format to 24-hour",
	}
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.out() != strings.Join(want, "\n") || p.Display != "system" {
		t.Fatalf("record %q (display %q)", p.out(), p.Display)
	}
	// Claude Code's FGo: with several pairs every token needs "=".
	f.command("/config verbose=yes tips verbose=no")
	wantRecord(t, f, "config", "verbose=yes tips verbose=no", `Expected key=value, got "verbose=yes tips verbose=no". Run /config to open settings.`, "system", false)
	f.command("/config verbose")
	wantRecord(t, f, "config", "verbose", `Expected key=value, got "verbose". Run /config to open settings.`, "system", false)
	// One pair: the value is the whole rest, spaces included.
	f.command("/config timeFormat=24 hour")
	wantRecord(t, f, "config", "timeFormat=24 hour", "Time format takes one of: auto, 12-hour, 24-hour, 24-hour-utc.", "system", false)
	// Keys match case-insensitively.
	f.command("/config VERBOSE=false")
	wantRecord(t, f, "config", "VERBOSE=false", "Set Verbose output to false", "system", false)
	// The help and list words give the key list.
	f.command("/config help")
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if !strings.HasPrefix(p.out(), "Run /config to open settings, or /config key=value to set one directly.\n  ") ||
		!strings.Contains(p.out(), "\n  verbose=true|false") || p.Display != "system" {
		t.Fatalf("help %q (display %q)", p.out(), p.Display)
	}
	f.command("/config verbose=true")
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
	f.key("down") // Motion (its name starts with the query: first)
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
func (extraTab) Hint(multi, narrow bool) string           { return "←/→ to switch · esc to close" }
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
	f.mustContain("Status", "Config", "Search settings…", "↓ to navigate · ↑ to switch tabs · esc to go back")
	f.key("up")
	f.mustContain("↓ to navigate · ←/→ to switch · esc to close")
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
	if f.toastText() != `Using custom theme "solar"` {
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

// Claude Code 2.1.337 ignores /theme's arguments: the picker opens.
func TestThemeIgnoresArguments(t *testing.T) {
	f := themeFixture(t)
	f.command("/theme light-daltonized")
	if f.topID() != "theme" || f.m.th.Name != "dark" {
		t.Fatalf("top %q theme %s", f.topID(), f.m.th.Name)
	}
	f.mustContain("Syntax theme: Monokai Extended (ctrl+t to disable)")
}

// "New custom theme…" opens Claude Code's editor: a name, then the
// colours; closing it uses the theme.
func TestThemeNewCustom(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/theme")
	f.key("up")
	f.key("up") // wraps to New custom theme…
	f.mustContain("❯   New custom theme…")
	f.key("enter")
	f.mustContain("New custom theme", "Name: ▏my-theme", "based on dark · saved to ~/.sxh/themes/theme.json")
	f.key("esc") // back to the picker
	if f.topID() != "theme" {
		t.Fatalf("top %q", f.topID())
	}
	f.key("up")
	f.key("up")
	f.key("enter")
	f.typeText("Ember")
	f.key("enter")
	path := filepath.Join(f.m.o.ConfigDir, "themes", "ember.json")
	if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), `"name": "Ember"`) || !strings.Contains(string(raw), `"base": "dark"`) {
		t.Fatalf("file %s %v", raw, err)
	}
	f.mustContain("Ember · based on dark", "editing ember.json", "Filter color tokens…")
	f.typeText("accent")
	f.key("enter")
	for range 12 {
		f.key("backspace")
	}
	f.typeText("#ff00ff")
	f.key("enter")
	f.mustContain("1 color customized · ember.json")
	f.key("esc") // clears the filter
	f.key("esc") // closes the editor
	wantRecord(t, f, "theme", "", `Using custom theme "Ember"`, "", false)
	if f.m.th.Name != "ember" || settingsJSON(t, f)["theme"] != "ember" {
		t.Fatalf("theme %s saved %v", f.m.th.Name, settingsJSON(t, f)["theme"])
	}
	// ctrl+e edits a custom theme; choosing one records its name.
	f.command("/theme")
	f.mustContain("✔ Ember (custom)", "ctrl+e to edit")
	f.key("ctrl+e")
	f.mustContain("Ember · based on dark", "1 color customized · ember.json")
	f.key("esc")
	f.command("/theme")
	f.key("2")
	wantRecord(t, f, "theme", "", "Theme set to dark", "", false)
	f.command("/theme")
	f.key("8")
	wantRecord(t, f, "theme", "", `Using custom theme "Ember"`, "", false)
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
	for _, k := range []string{`"cost"`, `"context_window"`, `"transcript_path"`} {
		if strings.Contains(string(raw), k) {
			t.Errorf("input has %s without data: %s", k, raw)
		}
	}
	// Claude Code 2.1.339's fields that are always sent, and the live
	// effort level of a model that takes one (CFG-07).
	for _, k := range []string{`"effort":{"level":"high"}`, `"added_dirs":[]`, `"output_style":{"name":"default"}`,
		`"exceeds_200k_tokens":false`, `"fast_mode":false`, `"thinking":{"enabled":true}`} {
		if !strings.Contains(string(raw), k) {
			t.Errorf("input lacks %s: %s", k, raw)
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
	// Claude Code 2.1.339's keys: the last call's usage, what is left
	// of the window, the wall time and the lines changed.
	cw := in.ContextWindow
	if cw.RemainingPercentage == nil || *cw.RemainingPercentage != 75 || cw.CurrentUsage == nil ||
		cw.CurrentUsage.InputTokens != 250000 || cw.CurrentUsage.OutputTokens != 100 {
		t.Fatalf("context_window: %s", raw)
	}
	for _, k := range []string{`"total_duration_ms":`, `"total_lines_added":`, `"total_lines_removed":`,
		`"cache_creation_input_tokens":0`, `"cache_read_input_tokens":0`} {
		if !strings.Contains(string(raw), k) {
			t.Errorf("input lacks %s: %s", k, raw)
		}
	}
	if in.Cost.TotalDurationMS <= 0 {
		t.Fatalf("total_duration_ms: %s", raw)
	}
	if !in.Exceeds200k {
		t.Fatalf("exceeds_200k_tokens with 250000 input tokens: %s", raw)
	}

	// The session's style, fast mode, thinking switch and added
	// directories follow its configuration.
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"output_style": "Concise", "fast_mode": "true",
		"thinking": "off", "effort": "low", "workspace_roots": `["/home/dev/src/lib"]`}}))
	f.send(statuslineTick{gen: f.m.cfg.sl.gen})
	raw, _ = os.ReadFile(out)
	for _, k := range []string{`"effort":{"level":"low"}`, `"added_dirs":["/home/dev/src/lib"]`, `"output_style":{"name":"Concise"}`,
		`"fast_mode":true`, `"thinking":{"enabled":false}`} {
		if !strings.Contains(string(raw), k) {
			t.Errorf("input lacks %s: %s", k, raw)
		}
	}
}

// transcript_path comes from storage.status, asked once per session.
func TestStatuslineTranscriptPath(t *testing.T) {
	out := filepath.Join(t.TempDir(), "in.json")
	cfg, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": "cat > " + out + "; echo ready"}})
	f := cfgFixture(t, map[string]string{"settings.json": string(cfg)}, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Caps.Methods["storage.status"] = true
		l.Respond("storage.status", map[string]any{"session": map[string]any{"transcript_path": "/home/dev/.sxh/projects/calc/ses-1.jsonl"}})
	}, "model_switch")
	f.mustContain("ready")
	raw, _ := os.ReadFile(out)
	if !strings.Contains(string(raw), `"transcript_path":"/home/dev/.sxh/projects/calc/ses-1.jsonl"`) {
		t.Fatalf("input: %s", raw)
	}
	f.send(statuslineTick{gen: f.m.cfg.sl.gen})
	if n := len(f.link.CallsTo("storage.status")); n != 1 {
		t.Fatalf("storage.status asked %d times, want 1", n)
	}
	raw, _ = os.ReadFile(out)
	if !strings.Contains(string(raw), `"transcript_path":"/home/dev/.sxh/projects/calc/ses-1.jsonl"`) {
		t.Fatalf("second input: %s", raw)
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

// CFG-07: one run at a time, and a newer update cancels the running
// script (Claude Code): its output is dropped and the command starts
// over with the new input.
func TestStatuslineNewerUpdateCancelsTheRun(t *testing.T) {
	dir := t.TempDir()
	slow, mark := filepath.Join(dir, "slow"), filepath.Join(dir, "started")
	// The run that finds "slow" waits; the runs after it answer at once.
	f := slFixture("if [ -e " + slow + " ]; then rm " + slow + "; touch " + mark + "; sleep 30; echo stale; " +
		"elif [ -e " + mark + " ]; then echo fresh; else echo first; fi")(t)
	f.mustContain("first")
	if err := os.WriteFile(slow, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var ticks []tea.Msg
	statuslineDelay = func(d time.Duration, msg tea.Msg) tea.Cmd { ticks = append(ticks, msg); return nil }
	runs := f.m.cfg.sl.runs
	cmd := f.m.statuslineExec() // started, not finished
	if cmd == nil || !f.m.cfg.sl.running {
		t.Fatal("run did not start")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	for i := 0; i < 500; i++ {
		if _, err := os.Stat(mark); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if again := f.m.statuslineExec(); again != nil || !f.m.cfg.sl.dirty {
		t.Fatal("a second run started while one was running")
	}
	var msg tea.Msg
	select {
	case msg = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the running script was not cancelled")
	}
	f.send(msg)
	if f.m.cfg.sl.running || f.m.cfg.sl.dirty || f.m.cfg.sl.runs != runs+2 {
		t.Fatalf("after the cancelled run: running=%v dirty=%v runs=%d (want %d)", f.m.cfg.sl.running, f.m.cfg.sl.dirty, f.m.cfg.sl.runs, runs+2)
	}
	st, _ := f.m.s.Ext(statusline.ExtCommand).(*statusline.CommandState)
	if st == nil || st.Text != "fresh" || st.Err != "" {
		t.Fatalf("status line after the cancel: %+v", st)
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

// ---- /changelog (alias /release-notes) ----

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

## 0.0.3

- Added the ` + "`zebra`" + ` setting
- Windows: Fixed a crash at start
- Fixed the zebra crossing
- Improved start-up time

## 0.0.2

- Second.

## 0.0.1

- Added first.
`

// withChangelog replaces the notes and what ~/.sxh.json says about
// them for one test.
func withChangelog(t *testing.T, text, previous string, updated bool) {
	t.Helper()
	oldNotes, oldSeen, oldUpdated := releaseNotes, changelogSeen, changelogUpdated
	releaseNotes, changelogUpdated = text, false
	changelogSeen = func() (string, bool) { return previous, updated }
	t.Cleanup(func() { releaseNotes, changelogSeen, changelogUpdated = oldNotes, oldSeen, oldUpdated })
}

func TestGoldenChangelog(t *testing.T) {
	withChangelog(t, sampleChangelog, "0.0.2", true)
	goldens(t, "changelog", plainCfg, func(f *fixture) { f.command("/changelog") })
}

// TestChangelog (D345-34): Claude Code 2.1.346's dialog (live,
// captures/cc-2.1.346/changelog): the search field, a row per version
// with its counts, the versions' items by kind, the search over every
// version. /release-notes is the old name.
func TestChangelog(t *testing.T) {
	withChangelog(t, sampleChangelog, "", false)
	f := plainCfg(t)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 40})
	if c, ok := commands.Lookup("release-notes"); !ok || c.Name != "changelog" {
		t.Fatal("/release-notes is not an alias of /changelog")
	}
	f.command("/release-notes")
	// "Unreleased" and "0.1.0" (no "- " items) are not versions with notes.
	f.mustContain("Changelog", "⌕ type to search",
		"❯ 0.0.3   1 feature · 2 fixes · 1 other change", "  0.0.2   1 change", "  0.0.1   1 feature",
		"↑/↓ to navigate · enter to view · esc to close")
	f.lacks("Unreleased")
	f.lacks("  0.1.0 ")
	f.lacks("You updated from")
	f.lacks("Everything new")
	// Enter: the version's items under Features, Other changes, Fixes.
	n := len(f.m.s.Items())
	f.key("enter")
	f.mustContain("  0.0.3\n\n    Features\n  ❯ ● Added the zebra setting\n\n    Other changes\n    ● Improved start-up time\n\n    Fixes\n    ● Windows: Fixed a crash at start\n    ● Fixed the zebra crossing",
		"↑/↓ to navigate · esc to go back")
	f.key("down")
	f.mustContain("  ❯ ● Improved start-up time")
	f.key("esc") // back to the list
	f.mustContain("❯ 0.0.3   1 feature")
	// One item: nothing to navigate.
	f.key("down")
	f.key("enter")
	f.mustContain("  0.0.2\n\n    Other changes\n  ❯ ● Second.", "esc to go back")
	f.lacks("to navigate")
	f.key("esc")
	// Typing searches the items of every version.
	f.typeText("zebra")
	f.mustContain("⌕ zebra", "    0.0.3\n  ❯ ● Added the zebra setting\n    ● Fixed the zebra crossing", "↓ to navigate · esc to clear")
	f.lacks("Improved start-up")
	f.key("down") // the focus moves to the matches
	f.mustContain("↑/↓ to navigate · esc to clear")
	f.typeText("x")
	f.mustContain("No changes match", "esc to clear")
	f.key("esc") // clears the search
	f.mustContain("⌕ type to search", "  0.0.1   1 feature")
	if f.topID() != changelog.ID {
		t.Fatal("Esc on a search closed the dialog")
	}
	f.key("esc")
	if f.topID() != "" || len(f.m.s.Items()) != n {
		t.Fatal("Esc left the dialog open or added a notice")
	}
	// No notes: the changelog link.
	releaseNotes = "# Changelog\n"
	f.command("/changelog")
	f.mustContain("∷ See the full changelog at:", "https://github.com/jymchng/sxh/blob/main/CHANGELOG.md")
}

// After an update: `Everything new` first, and the separator above the
// version the user updated from. A later start keeps the separator and
// drops `Everything new`.
func TestChangelogAfterUpdate(t *testing.T) {
	withChangelog(t, sampleChangelog, "0.0.1", true)
	f := plainCfg(t)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 40})
	f.command("/changelog")
	f.mustContain("❯ Everything new   1 feature · 2 fixes · 2 other changes", "  0.0.3            1 feature · 2 fixes · 1 other change",
		"  0.0.2            1 change\n    ──── You updated from 0.0.1 ──", "  0.0.1            1 feature")
	f.key("enter")
	f.mustContain("  Everything new\n\n    Features\n  ❯ ● Added the zebra setting\n\n    Other changes\n    ● Improved start-up time\n    ● Second.\n\n    Fixes")
	f.key("esc")
	f.key("esc")
	changelogSeen = func() (string, bool) { return "0.0.1", false }
	changelogUpdated = false
	f.command("/changelog")
	f.mustContain("❯ 0.0.3   1 feature", "──── You updated from 0.0.1 ──")
	f.lacks("Everything new")
}

// A long list is windowed to the pane, "↓ N more" under it, and follows
// the cursor; so do a version's items ("↑ N more").
func TestChangelogLongListScrolls(t *testing.T) {
	var b strings.Builder
	for i := 60; i > 0; i-- {
		fmt.Fprintf(&b, "## 0.1.%d\n\n- item of 0.1.%d\n\n", i, i)
	}
	b.WriteString("## 0.0.9\n\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "- Fixed thing %d\n", i)
	}
	withChangelog(t, b.String(), "", false)
	f := plainCfg(t)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 30})
	f.command("/changelog")
	f.mustContain("❯ 0.1.60   1 change", " more", "↑/↓ to navigate · enter to view · esc to close")
	if strings.Contains(f.screen(), "0.0.9 ") {
		t.Fatalf("the whole list is shown:\n%s", f.screen())
	}
	for i := 0; i < 60; i++ {
		f.key("down")
	}
	f.mustContain("❯ 0.0.9    40 fixes")
	f.key("enter")
	f.mustContain("  ❯ ● Fixed thing 0", "↓ ", " more")
	for i := 0; i < 39; i++ {
		f.key("down")
	}
	f.mustContain("  ❯ ● Fixed thing 39", "↑ ")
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
	f.mustContain("Submit feedback / bug report", "Describe the issue", "enter to continue · esc to cancel")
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
	for _, name := range []string{"config", "theme", "statusline", "changelog", "feedback"} {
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
