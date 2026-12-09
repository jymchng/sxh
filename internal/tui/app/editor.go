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
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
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
	head := ""
	if m.prefs.Bool(prefs.ExternalEditorCtx, false) {
		head = editorContext(lastResponse(m.s))
	}
	_, werr := f.WriteString(head + draft)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(f.Name())
		m.toasts.Show("cannot open the editor: "+err.Error(), m.now, 5*time.Second)
		return nil
	}
	return m.openEditor(f.Name(), "draft", draft)
}

// The last response as comment lines above the draft (the /config row
// "Show last response in external editor", externalEditorContext), as
// Claude Code 2.1.337 writes it: a header, the response's last 50 lines
// each behind "# ", then the reply marker and a blank line. Everything
// up to the marker is removed when the editor returns.
const (
	editorContextHead   = "# ─── Claude's last response (for reference; removed on save) ───"
	editorContextMarker = "# ─── Write your reply below this line ──────────────────────────"
	editorContextLines  = 50
	editorContextMax    = 8     // messages
	editorContextBytes  = 65536 // of text
)

// lastResponse is the text of the assistant messages since the last
// prompt, joined by a blank line (Claude Code: at most 8 messages and
// 64 KiB, newest kept).
func lastResponse(s *state.Session) string {
	if s == nil {
		return ""
	}
	var parts []string
	size := 0
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Type == state.ItemUser || it.Type == state.ItemUserShell {
			break
		}
		if it.Type != state.ItemAssistant {
			continue
		}
		t := strings.TrimSpace(it.Text())
		if t == "" {
			continue
		}
		if len(parts) >= editorContextMax || (len(parts) > 0 && size+len(t) > editorContextBytes) {
			break
		}
		parts = append([]string{t}, parts...)
		size += len(t)
	}
	return strings.Join(parts, "\n\n")
}

// editorContext is the comment block for a response ("" without one).
func editorContext(resp string) string {
	if resp == "" {
		return ""
	}
	lines := strings.Split(composer.SanitizePaste(resp), "\n")
	if len(lines) > editorContextLines {
		lines = append([]string{"… (earlier output truncated)"}, lines[len(lines)-editorContextLines:]...)
	}
	var b strings.Builder
	b.WriteString(editorContextHead + "\n")
	for _, l := range lines {
		if l == "" {
			b.WriteString("#\n")
		} else {
			b.WriteString("# " + l + "\n")
		}
	}
	b.WriteString(editorContextMarker + "\n\n")
	return b.String()
}

// stripEditorContext returns the text after the reply marker (the whole
// text without one).
func stripEditorContext(text string) string {
	i := strings.Index(text, editorContextMarker)
	if i < 0 {
		return text
	}
	rest := text[i+len(editorContextMarker):]
	for n := 0; n < 2; n++ {
		rest = strings.TrimPrefix(rest, "\r")
		if !strings.HasPrefix(rest, "\n") {
			break
		}
		rest = rest[1:]
	}
	return rest
}

func (m *Model) editorDone(r editorDoneMsg) tea.Cmd {
	if r.purpose == "auto-view" || r.purpose == "auto-env" {
		return m.autoEditorDone(r)
	}
	if r.purpose == "keybindings" {
		return m.keybindingsEdited(r.err)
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
	text := strings.TrimRight(composer.SanitizePaste(stripEditorContext(string(data))), "\n")
	if text != strings.TrimRight(r.orig, "\n") {
		m.comp.SetValue(text)
	}
	return nil
}
