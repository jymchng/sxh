package mods

import (
	"strings"
	"time"
)

// KeyBound is how long the TUI waits for the ui.key hooks of one key
// press (Claude Code: all hooks for one key share 50 ms); past it the
// key goes on as if unhooked.
const KeyBound = 50 * time.Millisecond

// KeyEvent is a key press as ui.key hears it (UiKeyInput).
type KeyEvent struct {
	Key       string `json:"key"`
	Ctrl      bool   `json:"ctrl,omitempty"`
	Shift     bool   `json:"shift,omitempty"`
	Meta      bool   `json:"meta,omitempty"`
	Component string `json:"component"`
	RequestID string `json:"requestId"`
	Plugin    string `json:"plugin,omitempty"`
	Action    string `json:"action,omitempty"`
}

// KeyName maps a bubbletea key string ("ctrl+a", "enter", "x") to the
// ClientKeyEvent spelling: a special key's name or the character, with
// modifiers apart.
func KeyName(s string) (key string, ctrl, shift, meta bool) {
	parts := strings.Split(s, "+")
	key = parts[len(parts)-1]
	if s == "+" || strings.HasSuffix(s, "++") {
		key = "+"
	}
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl":
			ctrl = true
		case "shift":
			shift = true
		case "alt", "meta", "super":
			meta = true
		}
	}
	switch key {
	case "enter":
		key = "return"
	case "esc":
		key = "escape"
	case "pgup":
		key = "pageup"
	case "pgdown":
		key = "pagedown"
	case "space":
		key = " "
	}
	return key, ctrl, shift, meta
}

// KeyHooked reports whether any ui.key hook can hear e; matchers the TUI
// cannot read count as heard (the daemon decides).
func (s *Store) KeyHooked(e KeyEvent) bool {
	for _, h := range s.Keys {
		if keyMatch(h, e) {
			return true
		}
	}
	return false
}

func keyMatch(h KeyHook, e KeyEvent) bool {
	if e.Plugin != "" && h.Plugin != "" && h.Plugin != "*" && h.Plugin != e.Plugin {
		return false
	}
	name := e.Name()
	for _, k := range h.Keys {
		if k == "*" || k == name || k == e.Key {
			return true
		}
		// A chord hook ("ctrl+x c") hears its first stroke.
		if first, _, ok := strings.Cut(k, " "); ok && first == name {
			return true
		}
	}
	return false
}

// Name is the key as a keybinding names it: modifiers, then the key
// ("ctrl+shift+a", "escape").
func (e KeyEvent) Name() string {
	n := ""
	if e.Ctrl {
		n += "ctrl+"
	}
	if e.Meta {
		n += "meta+"
	}
	if e.Shift {
		n += "shift+"
	}
	return n + e.Key
}
