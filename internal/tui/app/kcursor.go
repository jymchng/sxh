package app

import (
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The keyboard cursor of Claude Code 2.1.348's fullscreen view (live
// 2.1.351, captures docs/cc-parity/captures/cc-2.1.351/tui/sel-*):
//
//   - Shift+Left at an empty prompt puts a cursor (reverse video) on the
//     last character of the last transcript row in view, and the row
//     above the prompt reads "↑/↓ to move · shift+← to select ·
//     backspace to cancel · ctrl+] to open links".
//   - Arrows move the cursor; Shift+arrows (and Shift+Home/End) select
//     from it, the row then reading "ctrl+c to copy · backspace to
//     cancel"; Ctrl+C copies the selection and leaves.
//   - Ctrl+] opens the http(s) link under the cursor and leaves (also when
//     there is none). When the browser does not open, the conversation
//     gets "∷ Couldn't open your browser. Open <url> yourself."
//   - Backspace or Esc leaves; any other key leaves and acts (typed text
//     goes into the prompt).

// kcursorStartKey starts the cursor (a fixed key, as in Claude Code).
const kcursorStartKey = "shift+left"

var kcursorExtend = map[keymap.Action]transcript.SelMove{
	keymap.SelectionExtendLeft: transcript.SelLeft, keymap.SelectionExtendRight: transcript.SelRight,
	keymap.SelectionExtendUp: transcript.SelUp, keymap.SelectionExtendDown: transcript.SelDown,
	keymap.SelectionExtendLineStart: transcript.SelHome, keymap.SelectionExtendLineEnd: transcript.SelEnd,
}

var kcursorMoves = map[string]transcript.SelMove{
	"up": transcript.SelUp, "down": transcript.SelDown, "left": transcript.SelLeft, "right": transcript.SelRight,
}

// openLink opens an http(s) address in the browser and reports whether
// the system opener failed (a missing opener, or one that exits with an
// error within two seconds); tests replace it.
var openLink = func(target string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, target)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		return nil // still running: the browser took it
	}
}

// linkOpenedMsg reports a Ctrl+] open.
type linkOpenedMsg struct {
	url string
	err error
}

func init() {
	RegisterKeyHook(kcursorKey)
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(linkOpenedMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd {
				o := msg.(linkOpenedMsg)
				if o.err != nil {
					m.addGlyphNotice("Couldn't open your browser. Open " + o.url + " yourself.")
					m.toasts.Show("that link's address is in the main conversation", m.now, 3*time.Second)
				}
				return nil
			}
		}
		return nil
	})
}

// kcursorOn reports the keyboard cursor (only outside transcript mode).
func (m *Model) kcursorOn() bool { return m.tr.KeyCursorOn() && !m.inTranscriptMode() }

// kcursorStop leaves the keyboard cursor.
func (m *Model) kcursorStop() {
	m.tr.StopKeyCursor()
	m.toasts.Clear()
}

// kcursorHint shows the row above the prompt for the cursor's state,
// until the next key; the keys come from the keymap.
func (m *Model) kcursorHint() {
	key := func(a keymap.Action, def string) string {
		if ks := m.keys.KeysFor(keymap.Selection, a); len(ks) > 0 {
			return arrowGlyphs.Replace(keymap.FormatKeys(ks[0]))
		}
		return def
	}
	cancel := key(keymap.SelectionClear, "backspace") + " to cancel"
	if m.tr.KeySelecting() {
		m.toasts.Show("ctrl+c to copy · "+cancel, m.now, 0)
		return
	}
	m.toasts.Show("↑/↓ to move · "+key(keymap.SelectionExtendLeft, "shift+←")+" to select · "+cancel+" · "+
		key(keymap.SelectionOpenLink, "ctrl+]")+" to open links", m.now, 0)
}

// arrowGlyphs writes arrow keys as Claude Code's hints do ("shift+←").
var arrowGlyphs = strings.NewReplacer("+left", "+←", "+right", "+→", "+up", "+↑", "+down", "+↓")

func kcursorKey(m *Model, msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
	if m.inTranscriptMode() {
		return nil, false
	}
	if d := m.dlg.Top(); d != nil && d.Modal() {
		return nil, false
	}
	if !m.tr.KeyCursorOn() {
		if msg.String() != kcursorStartKey || !m.comp.Empty() {
			return nil, false
		}
		if !m.tr.StartKeyCursor() {
			return nil, false
		}
		m.kcursorHint()
		return nil, true
	}
	if d, ok := kcursorExtend[a]; ok {
		m.tr.ExtendKeyCursor(d)
		m.kcursorHint()
		return nil, true
	}
	switch a {
	case keymap.SelectionClear:
		m.kcursorStop()
		return nil, true
	case keymap.SelectionOpenLink:
		line, col, _ := m.tr.KeyCursorText()
		m.kcursorStop()
		target := linkAt(line, col)
		if target == "" {
			return nil, true
		}
		return func() tea.Msg { return linkOpenedMsg{url: target, err: openLink(target)} }, true
	case keymap.SelectionCopy:
		return m.kcursorCopy(), true
	}
	if d, ok := kcursorMoves[msg.String()]; ok {
		m.tr.MoveKeyCursor(d)
		m.kcursorHint()
		return nil, true
	}
	// Any other key leaves the cursor and does what it does.
	m.kcursorStop()
	return nil, false
}

// kcursorCopy is Ctrl+C with the keyboard cursor: the selection is
// copied (the copy notice as for a mouse selection) and the cursor goes.
func (m *Model) kcursorCopy() tea.Cmd {
	var cmd tea.Cmd
	if m.tr.KeySelecting() {
		cmd = m.copySelection()
	}
	m.kcursorStop()
	return cmd
}

// linkAt is the http(s) address under column col of a transcript row
// ("" when the cell holds none). A URL that ends with a port stops at
// the port when text that is not ASCII follows it (portURL); the cells
// of that text hold no link.
func linkAt(line string, col int) string {
	word, at := wordAt(line, col)
	tok := strings.Trim(word, tokenTrim)
	if i := strings.Index(tok, "http"); i > 0 {
		tok = tok[i:] // "(https://…" and similar
	}
	if cut, ok := portURL(tok); ok {
		start := strings.Index(word, cut)
		before := len([]rune(word[:max(start, 0)]))
		if start < 0 || at < before || at >= before+len([]rune(cut)) {
			return ""
		}
		tok = cut
	}
	u, err := url.Parse(tok)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

// portURLRe is an http(s) address up to its port, with the character
// that follows the port.
var portURLRe = regexp.MustCompile(`^(?i)(https?://(?:\[[0-9a-fA-F:.]+\]|[^/?#\s:@]+):[0-9]+)([^\x00-\x7f])`)

// portURL cuts tok at its port when a character that is not ASCII
// follows the port directly: `http://localhost:3000で起動します。` is the
// link `http://localhost:3000` (Claude Code 2.1.353, D353-73,
// captures/cc-2.1.353/links-cjk; 2.1.352 took the text into the link).
// After a path or a query the text stays part of the link
// (`https://example.com/docsです`, `https://example.com/a?b=c。次`), as
// in Claude Code.
func portURL(tok string) (string, bool) {
	m := portURLRe.FindStringSubmatch(tok)
	if m == nil {
		return tok, false
	}
	return m[1], true
}
