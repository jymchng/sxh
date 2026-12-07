package app

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// External editor (COMP-23): Ctrl+G or Ctrl+X Ctrl+E writes the draft to a
// temporary file and runs $VISUAL, else $EDITOR, else vi on it through
// tea.ExecProcess (the terminal is restored while it runs). The saved
// text replaces the draft. /keybindings uses the same runner on
// keybindings.json.

// execProcess runs an interactive command with the terminal released
// (tests replace it with a synchronous runner).
var execProcess = tea.ExecProcess

// editorDoneMsg reports that the editor exited.
type editorDoneMsg struct {
	path    string
	purpose string // "draft" or "keybindings"
	orig    string // the draft written to the file
	err     error
}

func init() {
	RegisterActionHandler(keymap.ComposerExternalEditor, func(m *Model, _ string) tea.Cmd { return m.editDraft() })
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(editorDoneMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.editorDone(msg.(editorDoneMsg)) }
	})
}

// editorCommand is the user's editor: $VISUAL, $EDITOR, else vi.
func editorCommand() string {
	for _, k := range []string{"VISUAL", "EDITOR"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return "vi"
}

// openEditor runs the editor on path. The editor value may carry
// arguments ("code --wait"), so it runs through sh with the path as $1.
func (m *Model) openEditor(path, purpose, orig string) tea.Cmd {
	c := exec.Command("sh", "-c", editorCommand()+` "$1"`, "sh", path)
	return execProcess(c, func(err error) tea.Msg {
		return editorDoneMsg{path: path, purpose: purpose, orig: orig, err: err}
	})
}

// editDraft opens the draft (paste placeholders expanded) in the editor.
func (m *Model) editDraft() tea.Cmd {
	if m.comp.Disabled() != "" {
		return nil
	}
	f, err := os.CreateTemp("", "sxh-prompt-*.md")
	if err != nil {
		m.toasts.Show("cannot open the editor: "+err.Error(), m.now, 5*time.Second)
		return nil
	}
	draft := m.comp.Expanded()
	_, werr := f.WriteString(draft)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(f.Name())
		m.toasts.Show("cannot open the editor: "+err.Error(), m.now, 5*time.Second)
		return nil
	}
	return m.openEditor(f.Name(), "draft", draft)
}

func (m *Model) editorDone(r editorDoneMsg) tea.Cmd {
	if r.purpose == "auto-view" || r.purpose == "auto-env" {
		return m.autoEditorDone(r)
	}
	if r.purpose == "keybindings" {
		if r.err != nil {
			m.toasts.Show("editor: "+r.err.Error(), m.now, 5*time.Second)
		}
		m.reloadKeys(true)
		return nil
	}
	defer os.Remove(r.path)
	if r.err != nil {
		m.toasts.Show("editor exited with an error; the draft is unchanged: "+r.err.Error(), m.now, 6*time.Second)
		return nil
	}
	data, err := os.ReadFile(r.path)
	if err != nil {
		m.toasts.Show("cannot read the edited draft: "+err.Error(), m.now, 5*time.Second)
		return nil
	}
	text := strings.TrimRight(composer.SanitizePaste(string(data)), "\n")
	if text != strings.TrimRight(r.orig, "\n") {
		m.comp.SetValue(text)
	}
	return nil
}
