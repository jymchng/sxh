package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/version"
)

// tuiConfig is ~/.sxh/tui.json (D21). Every field is
// optional; flags override it. The app reads three more keys from the
// same file itself (app.Options.ConfigDir): "verbose", "footerStatus" and
// "statusLine" {type, command, padding, refreshInterval}; /config, /theme
// and /statusline write the file, keeping keys they do not know.
type tuiConfig struct {
	Theme        string `json:"theme"`
	Motion       string `json:"motion"`       // full | reduced | off
	Clock        string `json:"clock"`        // 12h | 24h
	SpinnerVerbs string `json:"spinnerVerbs"` // whimsical | plain
	ScreenReader bool   `json:"screenReader"`
	Autostart    *bool  `json:"autostart"`
	Mouse        *bool  `json:"mouse"`
	Title        *bool  `json:"title"`
	Socket       string `json:"socket"`
	// EditorMode is "vim" or "normal" (/vim writes it); editor_mode is
	// accepted too.
	EditorMode      string `json:"editorMode"`
	EditorModeSnake string `json:"editor_mode"`
	// VimInsertModeRemaps maps two-key INSERT sequences to keys, for
	// example {"jj": "esc"}.
	VimInsertModeRemaps map[string]string `json:"vimInsertModeRemaps"`
	// ApprovalNotify alerts when a request waits for a decision: off
	// (default, D14), bell, osc9 or osc777. ApprovalTitleBadge prefixes
	// the window title with the number of waiting requests.
	ApprovalNotify     string `json:"approvalNotify"`
	ApprovalTitleBadge bool   `json:"approvalTitleBadge"`

	// Terminal integration (TUI-6).
	TurnNotify         string `json:"turnNotify"`         // turn finished while unfocused: none (default) | bell | osc9 | osc777 | auto (D14)
	Progress           *bool  `json:"progress"`           // OSC 9;4 while a turn runs (default on where supported)
	CopyOnSelect       *bool  `json:"copyOnSelect"`       // copy a mouse selection on release (default on)
	SyntaxHighlighting *bool  `json:"syntaxHighlighting"` // code highlighting (default on)
	FocusView          bool   `json:"focusView"`          // /focus, persisted
	HighContrast       bool   `json:"highContrast"`       // stronger dim text and rules
}

// editorMode is the configured composer editing mode ("vim" or "").
func (c tuiConfig) editorMode() string {
	m := c.EditorMode
	if m == "" {
		m = c.EditorModeSnake
	}
	if strings.EqualFold(strings.TrimSpace(m), "vim") {
		return "vim"
	}
	return ""
}

// notify is the D14 alert configuration (an unknown mode is off).
func (c tuiConfig) notify() app.NotifyOptions {
	mode, err := app.ParseNotifyMode(c.ApprovalNotify)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh: warning: tui.json:", err)
	}
	return app.NotifyOptions{Mode: mode, TitleBadge: c.ApprovalTitleBadge}
}

// sxhConfigDir is sxh's user directory: ~/.sxh, or $SXH_CONFIG_DIR. It
// holds what the terminal client keeps (tui.json, keybindings.json,
// themes/, history.jsonl, paste-cache/, tui/, debug/) beside the
// daemon's files; see internal/sxhhome.
func sxhConfigDir() string { return sxhhome.Dir() }

// migrateHome moves the directories earlier versions used
// ($XDG_CONFIG_HOME/sxh, $XDG_STATE_HOME/sxh) into ~/.sxh, once, and
// says so. The daemon's data directory moves when the daemon starts.
//
// It reports false when the program must stop: a source build found
// such directories and does not move them on its own (sxhhome.Build).
func migrateHome(w io.Writer) bool {
	rep, err := sxhhome.AutoMigrateUser()
	if !rep.Empty() {
		fmt.Fprintf(w, "sxh: moved the files of earlier versions into %s (%d moved, %d kept in place)\n",
			sxhhome.Dir(), len(rep.Moved), len(rep.Kept))
		for _, k := range rep.Kept {
			fmt.Fprintf(w, "sxh: kept %s: %s has its own\n", k, sxhhome.Dir())
		}
	}
	var held *sxhhome.ErrSourceBuild
	if errors.As(err, &held) {
		fmt.Fprintln(w, "sxh:", err)
		return false
	}
	if err != nil {
		fmt.Fprintln(w, "sxh: warning: moving the files of earlier versions:", err)
	}
	return true
}

// loadTUIConfig reads tui.json; a missing file is not an error. A broken
// file is reported as a warning and ignored.
func loadTUIConfig(path string) (tuiConfig, error) {
	var c tuiConfig
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return tuiConfig{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// daemonPaths resolves the socket and data dir the way sxh and sxh-daemon do:
// defaults, then the daemon config file (--config, SXH_CONFIG or the
// default file: config.ResolvePath), then SXH_* environment, then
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
