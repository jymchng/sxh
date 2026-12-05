package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

// The question pane's ctrl+g (PLAN-06, as Claude Code's
// chat:externalEditor on the "Type something." row): the typed answer is
// written to a temporary file, $VISUAL/$EDITOR (vi) runs on it with the
// terminal released, and the saved text comes back into the field.

// questionEditedMsg reports that the editor exited.
type questionEditedMsg struct {
	d    dialogs.QuestionEditIntent
	path string
	err  error
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.QuestionEditIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.editQuestion(msg.(dialogs.QuestionEditIntent)) }
		case questionEditedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.questionEdited(msg.(questionEditedMsg)) }
		}
		return nil
	})
}

func (m *Model) editQuestion(d dialogs.QuestionEditIntent) tea.Cmd {
	f, err := os.CreateTemp("", "sxh-answer-*.md")
	if err != nil {
		m.toasts.Show("cannot open the editor: "+err.Error(), m.now, 5*time.Second)
		return nil
	}
	_, werr := f.WriteString(d.Text)
	if err := errors.Join(werr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		m.toasts.Show("cannot open the editor: "+err.Error(), m.now, 5*time.Second)
		return nil
	}
	path := f.Name()
	c := exec.Command("sh", "-c", editorCommand()+` "$1"`, "sh", path)
	return execProcess(c, func(err error) tea.Msg { return questionEditedMsg{d: d, path: path, err: err} })
}

func (m *Model) questionEdited(r questionEditedMsg) tea.Cmd {
	defer os.Remove(r.path)
	if r.err != nil {
		m.toasts.Show("editor exited with an error; the answer is unchanged: "+r.err.Error(), m.now, 6*time.Second)
		return nil
	}
	data, err := os.ReadFile(r.path)
	if err != nil {
		m.toasts.Show("cannot read the edited answer: "+err.Error(), m.now, 5*time.Second)
		return nil
	}
	if q, ok := m.dlg.Get(dialogs.QuestionID(r.d.InteractionID)).(*dialogs.QuestionPane); ok {
		q.SetOther(r.d.Question, strings.TrimRight(string(data), "\n"))
	}
	return nil
}

// editorDisplayNames are Claude Code's names for well-known editors in
// "ctrl+g to edit in <editor>" (2.1.336, bundle table rP).
var editorDisplayNames = map[string]string{
	"code": "VS Code", "cursor": "Cursor", "windsurf": "Devin Desktop", "antigravity": "Antigravity",
	"vi": "Vim", "vim": "Vim", "nano": "nano", "notepad": "Notepad", "emacs": "Emacs",
	"subl": "Sublime Text", "atom": "Atom",
}

// editorDisplayName names the editor of argv as Claude Code does: a known
// editor by its name ("Vim" for vi), else the program's base name with a
// capital first letter.
func editorDisplayName(argv []string) string {
	if len(argv) == 0 || argv[0] == "" {
		return "IDE"
	}
	if n, ok := editorDisplayNames[strings.ToLower(strings.Join(argv, " "))]; ok {
		return n
	}
	base := strings.ToLower(filepath.Base(argv[0]))
	if n, ok := editorDisplayNames[base]; ok {
		return n
	}
	return strings.ToUpper(base[:1]) + base[1:]
}
