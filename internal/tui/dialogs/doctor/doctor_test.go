package doctor

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func env() dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
}

func healthy() Facts {
	return Facts{
		TUIVersion: "0.1.0", DaemonVersion: "0.1.0", Socket: "/run/sxh.sock", Connection: "connected", Connected: true,
		HealthStatus: "ok", UptimeMs: 3_723_000, Protocol: "1.0", Features: 12,
		Term:         TermFacts{Colors: "truecolor", Mouse: true, KittyKeys: true},
		ConfigDir:    "/home/dev/.config/sxh",
		SettingsRead: true, SettingsFiles: 2,
		Keys:      FileFacts{Path: "~/.config/sxh/keybindings.json"},
		ThemeName: "dark", ThemesDir: "~/.config/sxh/themes",
	}
}

// ARCH-13: /doctor shows where the daemon's socket lives and the runtime
// directories it refused, with the fix.
func TestRuntimeDirectoryCheck(t *testing.T) {
	f := healthy()
	for _, s := range Build(f).Sections {
		for _, c := range s.Checks {
			if c.Name == "Runtime directory" {
				t.Fatal("a daemon that reports no runtime directory gets a check")
			}
		}
	}
	f.RuntimeDir, f.RuntimeSource = "/run/user/1000/sxh/3f9a1c2e", "XDG_RUNTIME_DIR"
	c := find(t, Build(f), "Runtime directory")
	if c.Status != OK || c.Detail != "/run/user/1000/sxh/3f9a1c2e (XDG_RUNTIME_DIR)" || c.Fix != "" {
		t.Fatalf("clean: %+v", c)
	}
	f.RuntimeDir, f.RuntimeSource = "/tmp/sxh-1000/3f9a1c2e", "tmp"
	f.RuntimeRefused = []string{"'/run/user/0' belongs to another user and cannot be used (owner 0:0, mode 0700)"}
	c = find(t, Build(f), "Runtime directory")
	if c.Status != Warn || !strings.Contains(c.Detail, "/tmp/sxh-1000/3f9a1c2e (tmp)") || !strings.Contains(c.Detail, "refused: '/run/user/0' belongs to another user") ||
		!strings.Contains(c.Fix, "SXH_RUNTIME_DIR") || !strings.Contains(c.Fix, "XDG_RUNTIME_DIR") {
		t.Fatalf("refused: %+v", c)
	}
}

func find(t *testing.T, r Report, name string) Check {
	t.Helper()
	for _, s := range r.Sections {
		for _, c := range s.Checks {
			if c.Name == name {
				return c
			}
		}
	}
	t.Fatalf("no check %q", name)
	return Check{}
}

func TestHealthyReport(t *testing.T) {
	r := Build(healthy())
	if r.Count(Fail) != 0 || r.Count(Warn) != 0 || r.Summary() != "No problems found" {
		t.Fatalf("summary %q", r.Summary())
	}
	if len(r.Sections) != 3 || r.Sections[0].Title != "Daemon" || r.Sections[1].Title != "Terminal" || r.Sections[2].Title != "Configuration" {
		t.Fatalf("sections %+v", r.Sections)
	}
	for name, want := range map[string]string{
		"Connection":       "connected · /run/sxh.sock",
		"Health":           "ok · up 1h 2m 3s",
		"Versions":         "sxh 0.1.0 · sxh-daemon 0.1.0",
		"Capabilities":     "protocol 1.0 · 12 features (see /status)",
		"Colours":          "truecolor",
		"Keyboard":         "kitty keyboard protocol",
		"Mouse":            "on",
		"Settings":         "valid · 2 settings files",
		"keybindings.json": "not present (defaults) · ~/.config/sxh/keybindings.json",
		"Theme":            "dark",
	} {
		if c := find(t, r, name); c.Detail != want || c.Fix != "" && c.Status == OK {
			t.Errorf("%s: %+v, want detail %q", name, c, want)
		}
	}
	// No status line row unless one is configured.
	for _, c := range r.Sections[2].Checks {
		if c.Name == "Status line" {
			t.Fatal("status line row without a command")
		}
	}
}

func TestEveryProblemHasAFix(t *testing.T) {
	f := healthy()
	f.Connected, f.Connection = false, "reconnecting"
	f.HealthErr = "dial unix /run/sxh.sock: connect: no such file"
	f.DaemonVersion = "0.0.9"
	f.Term = TermFacts{Colors: "16 colours", ASCII: true, InTmux: true}
	f.InvalidSettings = []string{`~/.sxh/settings.json › permissions.defaultMode: Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"`}
	f.Keys = FileFacts{Path: "~/.config/sxh/keybindings.json", Exists: true, Err: "invalid JSON: unexpected end"}
	f.ThemeName, f.ThemeErr = "solar", "open solar.json: no such file or directory"
	f.StatusLine, f.StatusLineErr = "~/bin/status.sh", "exit status 127"
	r := Build(f)

	want := map[string]Status{
		"Connection": Fail, "Health": Fail, "Versions": Warn, "Colours": Info, "Unicode": Info, "Keyboard": Info,
		"Clipboard": Info, "Mouse": Info, "Settings": OK, "Invalid settings": Warn, "keybindings.json": Fail, "Theme": Warn, "Status line": Warn,
	}
	for name, st := range want {
		c := find(t, r, name)
		if c.Status != st {
			t.Errorf("%s: status %d, want %d", name, c.Status, st)
		}
		if (st == Warn || st == Fail) && c.Fix == "" {
			t.Errorf("%s: a problem without a proposed fix", name)
		}
	}
	if r.Count(Fail) != 3 || r.Count(Warn) != 4 || r.Summary() != "3 problems · 4 warnings" {
		t.Fatalf("summary %q", r.Summary())
	}
	if c := find(t, r, "Status line"); c.Detail != "~/bin/status.sh: exit status 127" {
		t.Fatalf("status line detail %q", c.Detail)
	}
	if c := find(t, r, "Clipboard"); !strings.Contains(c.Fix, "set-clipboard on") {
		t.Fatalf("tmux clipboard fix %q", c.Fix)
	}

	// Each invalid key is its own line, located and wrapped to the width.
	for _, w := range []int{120, 80, 40, 24} {
		lines := Lines(env(), r, w)
		plain := ansi.Strip(strings.Join(lines, "\n"))
		for _, l := range lines {
			if ansi.StringWidth(l) > w {
				t.Fatalf("width %d: %q too wide", w, ansi.Strip(l))
			}
		}
		for _, s := range []string{"✘ Connection", "⚠ Versions", "✘ keybindings.json", "Fix: ", "3 problems · 4 warn"} {
			if !strings.Contains(plain, s) {
				t.Fatalf("width %d lacks %q:\n%s", w, s, plain)
			}
		}
		if w >= 80 && !strings.Contains(plain, "⚠ Invalid settings") {
			t.Fatalf("width %d: problems not one per line:\n%s", w, plain)
		}
	}
}

func TestSummaryWording(t *testing.T) {
	f := healthy()
	f.HealthStatus = "degraded"
	r := Build(f)
	if r.Summary() != "1 warning" || find(t, r, "Health").Detail != "sxh-daemon reports degraded" {
		t.Fatalf("summary %q", r.Summary())
	}
	f = healthy()
	f.HealthErr = "timeout"
	if s := Build(f).Summary(); s != "1 problem" {
		t.Fatalf("summary %q", s)
	}
	f = healthy()
	f.ConfigDir, f.Term.NoColor, f.Term.Colors, f.TUIVersion, f.DaemonVersion = "", true, "none", "", ""
	r = Build(f)
	if find(t, r, "Config directory").Status != Warn || find(t, r, "Colours").Detail != "off (NO_COLOR is set)" ||
		find(t, r, "Versions").Detail != "sxh unknown · sxh-daemon unknown" {
		t.Fatalf("report %+v", r)
	}
	// A status line that works is listed without a fix.
	f = healthy()
	f.StatusLine = "echo hi"
	if c := find(t, Build(f), "Status line"); c.Status != OK || c.Detail != "echo hi" || c.Fix != "" {
		t.Fatalf("%+v", c)
	}
}

func TestDialog(t *testing.T) {
	d := New(Build(healthy()))
	e := env()
	if d.ID() != ID || !d.Modal() {
		t.Fatal("dialog")
	}
	plain := ansi.Strip(strings.Join(d.View(e, 80, d.Height(e, 80)), "\n"))
	if !strings.Contains(plain, "Doctor") || !strings.Contains(plain, "No problems found") || !strings.Contains(plain, "Esc to close") {
		t.Fatalf("view:\n%s", plain)
	}
	_, cmd := d.HandleAction(e, keymap.SelectCancel, "")
	if c, ok := cmd().(dialogs.CloseMsg); !ok || c.ID != ID {
		t.Fatal("Esc does not close")
	}
}

// CONF-135: the settings files' problems are listed as Claude Code's
// "Invalid settings" lines, with its suggested fix; files of older sxh
// versions are named; the plain text carries both for the checkup turn.
func TestSettingsAndOldFilesInTheReport(t *testing.T) {
	f := healthy()
	if c := find(t, Build(f), "Settings"); c.Status != OK || c.Detail != "valid · 2 settings files" {
		t.Fatalf("valid settings: %+v", c)
	}
	f.InvalidSettings = []string{"~/.sxh/settings.json › cleanupPeriodDays: Expected number, but received string", "/w/.sxh/settings.json: Invalid or malformed JSON"}
	f.Former = []string{"~/.sxh/tui.json is not read any more"}
	r := Build(f)
	// The problems are the schema's "Invalid settings" check; the
	// Settings line points to it.
	if c := find(t, r, "Settings"); c.Status != OK || c.Detail != "2 settings files · problems below" {
		t.Fatalf("settings: %+v", c)
	}
	if c := find(t, r, "Invalid settings"); c.Status != Warn || !strings.HasPrefix(c.Detail, "~/.sxh/settings.json › cleanupPeriodDays:") {
		t.Fatalf("invalid settings: %+v", c)
	}
	if o := find(t, r, "Old files"); o.Status != Warn || o.Fix == "" {
		t.Fatalf("old files: %+v", o)
	}
	text := Text(r)
	for _, want := range []string{"- Invalid settings (warning): ~/.sxh/settings.json › cleanupPeriodDays", "  /w/.sxh/settings.json: Invalid or malformed JSON", "  Suggested fix: The values listed were skipped", "- Old files (warning): ~/.sxh/tui.json is not read any more"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text lacks %q:\n%s", want, text)
		}
	}
	f.SettingsRead = false
	f.InvalidSettings = nil
	if c := find(t, Build(f), "Settings"); c.Status != Info {
		t.Fatalf("unread settings: %+v", c)
	}
}
