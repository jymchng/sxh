package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/cli"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/version"
)

// tuiConfig is what the terminal client reads from its preferences at
// start. They live where Claude Code keeps its own (internal/tui/prefs):
// the user settings file (~/.sxh/settings.json, under Claude Code's key
// names; the sxh-only ones in the "sxhTui" object), read through the
// daemon, and the global state file (~/.sxh.json). Flags and the
// environment override them. tui.json is no longer read.
type tuiConfig struct {
	Theme        string
	Motion       string // full | reduced | off
	Clock24      bool
	Clock        anim.TimeFormat
	SpinnerVerbs string // whimsical | plain
	ScreenReader bool
	Mouse        *bool
	Title        *bool
	// EditorMode is "vim" or "normal" (/vim and /config write it).
	EditorMode string
	// VimInsertModeRemaps maps two-key INSERT sequences to keys, for
	// example {"jj": "esc"} (Claude Code writes the target as "<Esc>").
	VimInsertModeRemaps map[string]string
	// ApprovalNotify alerts when a request waits for a decision: off
	// (default, D14), bell, osc9 or osc777. ApprovalTitleBadge prefixes
	// the window title with the number of waiting requests.
	ApprovalNotify     string
	ApprovalTitleBadge bool

	// Terminal integration (TUI-6).
	TurnNotify         string // preferredNotifChannel, as a term.NotifyChannel name
	Progress           *bool  // terminalProgressBarEnabled (default on where supported)
	CopyOnSelect       *bool  // copyOnSelect of ~/.sxh.json (default on)
	SyntaxHighlighting *bool  // not syntaxHighlightingDisabled (default on)
	FocusView          bool   // /focus, persisted
	HighContrast       bool   // stronger dim text and rules
	// SkipDangerousModePermissionPrompt: the bypassPermissions warning
	// was accepted (Claude Code's user settings key of the same name).
	SkipDangerousModePermissionPrompt bool
}

// configFrom builds the start-up configuration from a preference
// snapshot.
func configFrom(v *prefs.Values, getenv func(string) string) tuiConfig {
	c := tuiConfig{
		Theme:              strings.TrimSpace(v.String(prefs.Theme)),
		Motion:             v.String(prefs.Motion),
		Clock24:            app.Clock24(v.String(prefs.TimeFormat), getenv),
		Clock:              app.ClockOf(v.String(prefs.TimeFormat), v.String(prefs.TimeZone), getenv),
		SpinnerVerbs:       v.String(prefs.SpinnerVerbs),
		ScreenReader:       v.Bool(prefs.ScreenReader, false),
		EditorMode:         v.String(prefs.EditorMode),
		ApprovalNotify:     v.String(prefs.ApprovalNotify),
		ApprovalTitleBadge: v.Bool(prefs.ApprovalTitleBadge, false),
		TurnNotify:         string(app.NotifyChannelOf(v.String(prefs.NotifChannel))),
		FocusView:          v.Bool(prefs.FocusView, false),
		HighContrast:       v.Bool(prefs.HighContrast, false),

		SkipDangerousModePermissionPrompt: v.Bool(prefs.SkipDangerous, false),
	}
	// Claude Code's axScreenReader selects the linear layout, from the
	// managed, flag, user and daemon (system) settings only: a project
	// cannot turn it on.
	for _, scope := range []string{"managed", "flag", "user", "system"} {
		if raw, ok := v.In(prefs.AXScreenReader, scope); ok {
			c.ScreenReader = c.ScreenReader || string(raw) == "true"
			break
		}
	}
	// Unset, prefersReducedMotion follows the system's Reduce Motion
	// (macOS, Claude Code 2.1.353, D353-104).
	if c.Motion == "" && v.ReducedMotionOn() {
		c.Motion = "reduced"
	}
	opt := func(p prefs.Pref) *bool {
		if !v.IsSet(p) {
			return nil
		}
		b := v.Bool(p, false)
		return &b
	}
	c.Mouse, c.Title = opt(prefs.Mouse), opt(prefs.Title)
	c.Progress, c.CopyOnSelect = opt(prefs.ProgressBar), opt(prefs.CopyOnSelect)
	if v.IsSet(prefs.SyntaxOff) {
		on := !v.Bool(prefs.SyntaxOff, false)
		c.SyntaxHighlighting = &on
	}
	if raw, ok := v.Raw(prefs.VimRemaps); ok {
		c.VimInsertModeRemaps = app.VimRemaps(raw)
	}
	return c
}

// screenReaderNotice is Claude Code's notice when only a project file
// asks for the screen reader mode (2.1.339): "Screen reader mode is off:
// project settings can't turn it on. To turn it on, start Claude Code
// with --ax-screen-reader, or add "axScreenReader": true to your own
// settings file at <path>". "" when nothing is to be said.
func screenReaderNotice(v *prefs.Values, on bool, userFile string) string {
	if on {
		return ""
	}
	asked := false
	for _, scope := range []string{"project", "local"} {
		if raw, ok := v.In(prefs.AXScreenReader, scope); ok && string(raw) == "true" {
			asked = true
		}
	}
	if !asked {
		return ""
	}
	msg := "Screen reader mode is off: project settings can't turn it on. To turn it on, start sxh with --ax-screen-reader"
	if userFile != "" {
		return msg + `, or add "axScreenReader": true to your own settings file at ` + userFile
	}
	return msg + "."
}

// editorMode is the configured composer editing mode ("vim" or "").
func (c tuiConfig) editorMode() string {
	if strings.EqualFold(strings.TrimSpace(c.EditorMode), "vim") {
		return "vim"
	}
	return ""
}

// notify is the D14 alert configuration (an unknown mode is off).
func (c tuiConfig) notify() app.NotifyOptions {
	mode, err := app.ParseNotifyMode(c.ApprovalNotify)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh: warning: settings.json sxhTui.approvalNotify:", err)
	}
	return app.NotifyOptions{Mode: mode, TitleBadge: c.ApprovalTitleBadge}
}

// sxhConfigDir is sxh's user directory: ~/.sxh, or $SXH_CONFIG_DIR. It
// holds what the terminal client keeps (settings.json, keybindings.json,
// themes/, history.jsonl, paste-cache/, tui/, debug/) beside the
// daemon's files; see internal/sxhhome.
func sxhConfigDir() string { return sxhhome.Dir() }

// formerFileNotes are the notes about files of older sxh versions still
// in place: a tui.json of sxh up to 0.1.28 in the user directory, and
// the daemon's config.json (config.FormerConfigNote). Neither is read
// nor converted; the notes say where the settings live now, as Claude
// Code warns about files it no longer reads.
func formerFileNotes(cfgDir, home string) []string {
	var out []string
	if cfgDir != "" {
		p := filepath.Join(cfgDir, sxhhome.TUIFile)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			settings := term.HomeRel(filepath.Join(cfgDir, sxhhome.SettingsFile), home)
			out = append(out, term.HomeRel(p, home)+" is not read any more: preferences are in "+settings+
				` (theme, editorMode, verbose, ...; the sxh-only ones under "`+settingsKeyTUI+`") and `+
				term.HomeRel(sxhhome.GlobalFile(), home)+" (copyOnSelect, copyFullResponse, ...). Set them again with /config, then delete the file.")
		}
	}
	if note := config.FormerConfigNote(); note != "" {
		out = append(out, note)
	}
	return out
}

// The commands of internal/cli that start sxh-daemon when none answers
// (`sxh auto-mode`, `sxh purge`) follow the same preference as sxh.
func init() { cli.AutostartAllowed = func() bool { return autostartPref(sxhConfigDir()) } }

// autostartPref reads sxhTui.autostart from the user settings file. It
// is the one preference needed before a daemon answers (it says whether
// sxh may start one), so the file is read here, not through the daemon.
// A missing or broken file means the default: true.
func autostartPref(cfgDir string) bool {
	if cfgDir == "" {
		return true
	}
	raw, err := os.ReadFile(filepath.Join(cfgDir, sxhhome.SettingsFile))
	if err != nil {
		return true
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return true
	}
	var tui struct {
		Autostart *bool `json:"autostart"`
	}
	if json.Unmarshal(doc[settingsKeyTUI], &tui) != nil || tui.Autostart == nil {
		return true
	}
	return *tui.Autostart
}

// prefStore is the preference store of this client: the daemon for the
// settings files, ~/.sxh.json for the global ones. Under "go test" only
// an explicit SXH_CONFIG_DIR is used, never the developer's own file.
func prefStore(link prefs.Caller, workspace string) *prefs.Store {
	s := &prefs.Store{Link: link, Workspace: workspace}
	if !testing.Testing() || sxhhome.Overridden() {
		s.Home = sxhhome.Default()
	}
	return s
}

// daemonPaths resolves the socket and data dir the way sxh and sxh-daemon do:
// defaults, then the settings files (the user file, --daemon-settings or
// SXH_DAEMON_SETTINGS, managed: config.RuntimeSources), then SXH_* environment, then
// --socket. Without a configured socket path it is the one
// internal/runtimedir decides for the data dir (sxh passes it as -socket
// when it autostarts the daemon).
func daemonPaths(cfgPath, socketFlag string) (socket, dataDir string, err error) {
	cfgPath = config.ResolvePath(cfgPath)
	cfg, lerr := config.LoadRuntime(cfgPath, nil)
	if lerr != nil {
		// The daemon's config may be invalid for unrelated reasons; the TUI
		// only needs paths, so fall back to defaults plus environment.
		fallback := config.Default()
		cfg = &fallback
		if v := os.Getenv("SXH_DATA_DIR"); v != "" {
			cfg.DataDir = v
		}
		cfg.SocketDefault = true
		if v := os.Getenv("SXH_SOCKET_PATH"); v != "" {
			cfg.Socket.Path, cfg.SocketDefault = v, false
		}
		if cfgPath != "" {
			err = lerr
		}
	}
	if socketFlag != "" {
		return socketFlag, cfg.DataDir, err
	}
	// Without a configured path: the socket in the runtime directory, or
	// the one a daemon of an older version still serves in the data dir.
	runtimedir.ForClient(cfg)
	return cfg.Socket.Path, cfg.DataDir, err
}

// settingsKeyTUI is the object of sxh-only client preferences.
const settingsKeyTUI = "sxhTui"

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// recordStartup counts this start of the terminal client in ~/.sxh.json
// (numStartups, firstStartTime, lastVersion, hasCompletedOnboarding), as
// Claude Code does in ~/.claude.json. Best effort: a file that cannot be
// written never stops the client. Under "go test" only an explicit
// SXH_CONFIG_DIR is written, never the developer's own file.
func recordStartup(onboarded bool) {
	if testing.Testing() && !sxhhome.Overridden() {
		return
	}
	if l := sxhhome.Default(); l.Valid() {
		_, _ = l.RecordStartup(version.String(), time.Now(), onboarded)
	}
}

// recordPrintStartup is recordStartup for a -p run. Claude Code 2.1.358
// does not count such a run and does not mark the first-run steps as
// done (live: numStartups stays, a fresh ~/.claude.json gets
// firstStartTime, firstStartVersion and migrationVersion but no
// numStartups and no hasCompletedOnboarding), so the first interactive
// start after it still shows them. The file is written only when one of
// those three is missing.
func recordPrintStartup() {
	if testing.Testing() && !sxhhome.Overridden() {
		return
	}
	l := sxhhome.Default()
	if !l.Valid() {
		return
	}
	if g, err := l.ReadGlobal(); err == nil && g.FirstStartTime != "" && g.MigrationVersion != 0 {
		return
	}
	_ = l.UpdateGlobal(func(g *sxhhome.Global) error {
		if g.FirstStartTime == "" {
			g.FirstStartTime = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
			g.FirstStartVersion = version.String()
		}
		if g.MigrationVersion == 0 {
			g.MigrationVersion = sxhhome.CurrentMigrationVersion
		}
		return nil
	})
}
