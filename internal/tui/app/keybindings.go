package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// keybindings.json (CFG-05/06, KEY-12, design §5.9). The file reloads
// without a restart: on terminal focus (FocusMsg), when /keybindings'
// editor exits, and on the first key press after it changed on disk
// (checked at most every keysCheckEvery). Deleting the file restores the
// defaults. Problems never fail silently: they show in the warning row
// (`keybindings.json: N problems · /keybindings to fix`) and as a toast on
// reload. /keybindings opens the file in $EDITOR (creating it from
// Claude Code's template when missing).

// keysCheckEvery bounds how often a key press stats the file.
var keysCheckEvery = 2 * time.Second

type keysState struct {
	path      string
	stamp     string // size and mtime of the loaded file ("" = missing)
	diags     []keymap.Diagnostic
	lastCheck time.Time
	created   bool // /keybindings created the file it opened
}

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		st := feature[keysState](m, "keys")
		st.path, st.diags = m.o.KeysPath, m.o.KeyDiagnostics
		st.stamp = fileStamp(st.path)
		return nil
	})
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		st := feature[keysState](m, "keys")
		if st.path == "" {
			return nil
		}
		switch msg.(type) {
		case tea.FocusMsg:
			m.reloadKeysIfChanged()
		case tea.KeyPressMsg:
			if m.now.Sub(st.lastCheck) >= keysCheckEvery {
				m.reloadKeysIfChanged()
			}
		}
		return nil
	})
	RegisterStatusValue("keybindings.problems", func(m *Model) string {
		if n := len(feature[keysState](m, "keys").diags); n > 0 {
			return strconv.Itoa(n)
		}
		return ""
	})
	statusline.RegisterWarning(statusline.Warning{Name: "keybindings", Priority: 30, Render: func(c statusline.Ctx) string {
		n, _ := strconv.Atoi(c.Val("keybindings.problems"))
		if n == 0 {
			return ""
		}
		return fmt.Sprintf("keybindings.json: %d %s · /keybindings to fix", n, plural(n, "problem"))
	}})
	commands.Register(&commands.Command{
		Name:        "keybindings",
		Description: "Open your keyboard shortcuts file",
		Run: func(h commands.Host, _ string) tea.Cmd {
			return h.(host).m.keybindingsCommand()
		},
	})
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// fileStamp identifies a file version ("" when it does not exist).
func fileStamp(path string) string {
	if path == "" {
		return ""
	}
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", fi.Size(), fi.ModTime().UnixNano())
}

func (m *Model) reloadKeysIfChanged() {
	st := feature[keysState](m, "keys")
	st.lastCheck = m.now
	if fileStamp(st.path) != st.stamp {
		m.reloadKeys(true)
	}
}

// reloadKeys loads the file again and swaps the keymap.
func (m *Model) reloadKeys(announce bool) {
	st := feature[keysState](m, "keys")
	if st.path == "" {
		return
	}
	st.lastCheck = m.now
	st.stamp = fileStamp(st.path)
	if m.safeMode() {
		return // safe mode keeps the default keys
	}
	k, diags := keymap.LoadFile(st.path)
	m.keys = k
	st.diags = diags
	if !announce {
		return
	}
	if len(diags) > 0 {
		m.toasts.Show(fmt.Sprintf("keybindings.json: %d %s · /keybindings to see them", len(diags), plural(len(diags), "problem")), m.now, 6*time.Second)
		return
	}
	m.toasts.Show("keybindings reloaded", m.now, 3*time.Second)
}

// keybindingsCommand is /keybindings as Claude Code 2.1.337's: create
// keybindings.json from the template when it does not exist, open it in
// the editor and record what happened ("Created <path> with template.
// Opened in your editor." / "Opened <path> in your editor.", or the
// editor's error after "Created <path>." / "Your keybindings are in
// <path>."). Problems in the file are not listed here (the warning row
// shows them).
func (m *Model) keybindingsCommand() tea.Cmd {
	st := feature[keysState](m, "keys")
	if st.path == "" {
		const text = "Custom keybindings are turned off in this environment."
		return m.record("keybindings", "", text, recUser, toastFallback(text, 5*time.Second))
	}
	created := false
	if _, err := os.Stat(st.path); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
			return m.recordLocalCommand("keybindings", "", err.Error(), true, toastFallback(err.Error(), 6*time.Second))
		}
		f, err := os.OpenFile(st.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		switch {
		case err == nil:
			_, werr := f.Write(keymap.Template())
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				return m.recordLocalCommand("keybindings", "", werr.Error(), true, toastFallback(werr.Error(), 6*time.Second))
			}
			created = true
		case !errors.Is(err, fs.ErrExist):
			return m.recordLocalCommand("keybindings", "", err.Error(), true, toastFallback(err.Error(), 6*time.Second))
		}
	}
	st.created = created
	return m.openEditor(st.path, "keybindings", "")
}

// keybindingsEdited records /keybindings once the editor exits and
// reloads the file.
func (m *Model) keybindingsEdited(err error) tea.Cmd {
	st := feature[keysState](m, "keys")
	path, created := st.path, st.created
	m.reloadKeys(true)
	var text string
	switch {
	case err != nil && created:
		text = "Created " + path + ". " + err.Error()
	case err != nil:
		text = "Your keybindings are in " + path + ". " + err.Error()
	case created:
		text = "Created " + path + " with template. Opened in your editor."
	default:
		text = "Opened " + path + " in your editor."
	}
	if m.safeMode() {
		// Claude Code's note: the file is not read in safe mode.
		text += " (Safe mode: custom keybindings are disabled this session — changes take effect after you " + m.safeModeExit() + ".)"
	}
	if m.safeMode() {
		// Claude Code's note: the file is not read in safe mode.
		text += " (Safe mode: custom keybindings are disabled this session — changes take effect after you " + m.safeModeExit() + ".)"
	}
	return m.record("keybindings", "", text, recUser, toastFallback(text, 5*time.Second))
}

// keybindingFix is the suggestion of a keybindings.json problem in the
// /status diagnostics.
var keybindingFix = map[keymap.DiagKind]string{
	keymap.DiagFile:           "fix the JSON of keybindings.json (/keybindings opens it)",
	keymap.DiagVersion:        `set "version": 1`,
	keymap.DiagUnknownContext: "use a context /keybindings lists",
	keymap.DiagUnknownAction:  `use an action /keybindings lists, or "command:<name>"`,
	keymap.DiagMalformed:      "write the key as ctrl+k, shift+tab or a chord such as ctrl+x ctrl+e",
	keymap.DiagReserved:       "choose another key",
	keymap.DiagFixed:          "this action keeps its key; remove the binding",
	keymap.DiagConflict:       "keep one binding for the key",
	keymap.DiagChordPrefix:    "bind the key alone or as a chord prefix, not both",
	keymap.DiagChordPrinting:  "start the chord with a modifier key",
	keymap.DiagNotBound:       "remove the null entry",
}

// keybindingDiagnostics are the keybindings.json problems as Claude
// Code's /status lists them: `Keybindings: <message> · <suggestion>`.
func (m *Model) keybindingDiagnostics() []string {
	st := feature[keysState](m, "keys")
	out := make([]string, 0, len(st.diags))
	for _, d := range st.diags {
		line := "Keybindings: " + d.String()
		if fix := keybindingFix[d.Kind]; fix != "" {
			line += " · " + fix
		}
		out = append(out, line)
	}
	return out
}
