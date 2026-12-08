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
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// keybindings.json (CFG-05/06, KEY-12, design §5.9). The file reloads
// without a restart: on terminal focus (FocusMsg), when /keybindings'
// editor exits, and on the first key press after it changed on disk
// (checked at most every keysCheckEvery). Deleting the file restores the
// defaults. Problems never fail silently: they show in the warning row
// (`keybindings.json: N problems · /keybindings to fix`), as a toast on
// reload, and in /keybindings, which lists them before opening the file
// in $EDITOR (creating it from the commented template when missing).

// keysCheckEvery bounds how often a key press stats the file.
var keysCheckEvery = 2 * time.Second

type keysState struct {
	path      string
	stamp     string // size and mtime of the loaded file ("" = missing)
	diags     []keymap.Diagnostic
	lastCheck time.Time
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

// keybindingsCommand is /keybindings: list the problems first (Enter
// opens the file), else open the file straight away.
func (m *Model) keybindingsCommand() tea.Cmd {
	st := feature[keysState](m, "keys")
	if st.path == "" {
		m.toasts.Show("keybindings.json has no location (no config directory)", m.now, 5*time.Second)
		return nil
	}
	if len(st.diags) > 0 {
		return m.Push(&keysPane{path: st.path, diags: st.diags})
	}
	return m.editKeybindings()
}

// editKeybindings opens keybindings.json in the editor, creating it from
// the commented template when it does not exist.
func (m *Model) editKeybindings() tea.Cmd {
	path := feature[keysState](m, "keys").path
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			m.toasts.Show("cannot create "+path+": "+err.Error(), m.now, 6*time.Second)
			return nil
		}
		if err := os.WriteFile(path, keymap.Template(), 0o644); err != nil {
			m.toasts.Show("cannot create "+path+": "+err.Error(), m.now, 6*time.Second)
			return nil
		}
	}
	return m.openEditor(path, "keybindings", "")
}

// keysPane lists keybindings.json problems (Pane, modal).
type keysPane struct {
	path  string
	diags []keymap.Diagnostic
}

const keysPaneID = "keybindings"

var keysFrame = dialogs.Frame{RuleTok: theme.Warning, Margin: 2, Hint: "Enter to open the file in $EDITOR · Esc to close"}

func (p *keysPane) ID() string                   { return keysPaneID }
func (p *keysPane) Placement() dialogs.Placement { return dialogs.Pane }
func (p *keysPane) Modal() bool                  { return true }
func (p *keysPane) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }
func (p *keysPane) Sync(dialogs.Env, state.Change) tea.Cmd {
	return nil
}

func (p *keysPane) HandleAction(_ dialogs.Env, a keymap.Action, _ string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectAccept:
		return true, tea.Batch(dialogs.Close(keysPaneID, ""), func() tea.Msg { return openKeysMsg{} })
	case keymap.SelectCancel:
		return true, dialogs.Close(keysPaneID, "")
	}
	return false, nil
}

func (p *keysPane) HandleKey(dialogs.Env, tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }

func (p *keysPane) body(env dialogs.Env, w int) []string {
	th := env.Theme
	out := []string{"  " + th.Render(theme.TextStrong, "Keybindings"), ""}
	out = append(out, dialogs.Indent(p.path, w, 2)...)
	out = append(out, "", "  "+th.Render(theme.Warning, fmt.Sprintf("%d %s (those entries are skipped; the defaults stay):", len(p.diags), plural(len(p.diags), "problem"))))
	for _, d := range p.diags {
		out = append(out, dialogs.Indent("• "+d.String(), w, 4)...)
	}
	return out
}

func (p *keysPane) View(env dialogs.Env, w, h int) []string {
	return keysFrame.Render(env, p.body(env, w), w, h)
}

func (p *keysPane) Height(env dialogs.Env, w int) int { return keysFrame.Height(len(p.body(env, w))) }

// openKeysMsg asks the app to open keybindings.json after the pane closed.
type openKeysMsg struct{}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(openKeysMsg); !ok {
			return nil
		}
		return func(m *Model, _ tea.Msg) tea.Cmd { return m.editKeybindings() }
	})
}
