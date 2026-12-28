package app

import (
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// editorHintFor is how long "ctrl+g to edit in Vim" stays on the
// notifications row (Claude Code 2.1.358, live: gone 5.0 to 5.2 s after
// the draft's second line began).
const editorHintFor = 5 * time.Second

// draftMultiline reports a draft of more than one line.
func (m *Model) draftMultiline() bool { return strings.Contains(m.comp.Value(), "\n") }

// draftEditorHint is Claude Code 2.1.358's notice for a draft that got its
// second line (live: a newline typed with Alt+Enter or `\` Enter, a
// paste of two lines): "ctrl+g to edit in <editor>" at the right of the
// notifications row for five seconds, every time a one-line draft
// becomes a longer one, not for a third line. It goes when the draft is
// one line again (cleared with Ctrl+C). was is draftMultiline before
// the key or the paste.
func (m *Model) draftEditorHint(was bool) {
	now := m.draftMultiline()
	st := feature[editorHintState](m, "editor_hint")
	switch {
	case !was && now:
		keys := m.keys.KeysFor(keymap.Composer, keymap.ComposerExternalEditor)
		argv := m.editorArgv()
		if len(keys) == 0 || len(argv) == 0 {
			return
		}
		st.text = keymap.FormatKeys(keys[0]) + " to edit in " + editorDisplayName(argv)
		m.toast(st.text, editorHintFor)
	case was && !now:
		if st.text != "" && m.toasts.Current(m.now) == st.text {
			m.toasts.Clear()
		}
		st.text = ""
	}
}

type editorHintState struct{ text string }
