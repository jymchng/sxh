package mods

import (
	"encoding/json"
	"regexp"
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
	var m map[string]any
	if len(h.Matcher) == 0 || json.Unmarshal(h.Matcher, &m) != nil {
		m = nil
	}
	plugin, hasPlugin := m["plugin"]
	switch {
	case hasPlugin:
		if p, ok := plugin.(string); ok && p != "*" && p != e.Plugin {
			return false
		}
	case e.Plugin != "" && e.Plugin != h.Plugin:
		// A hook naming no plugin hears its own plugin's keys and those
		// of no plugin.
		return false
	}
	ev := map[string]any{"key": e.Key, "component": e.Component, "requestId": e.RequestID, "action": e.Action,
		"ctrl": e.Ctrl, "shift": e.Shift, "meta": e.Meta}
	for k, want := range m {
		if k == "plugin" {
			continue
		}
		got, ok := ev[k]
		if !ok {
			continue
		}
		if !valueMatch(want, got) {
			return false
		}
	}
	return true
}

func valueMatch(want, got any) bool {
	switch w := want.(type) {
	case []any:
		for _, a := range w {
			if valueMatch(a, got) {
				return true
			}
		}
		return false
	case map[string]any:
		// A RegExp as the daemon spells it: {"regexp": src, "flags": f}
		// (or {"source", "flags"}).
		src, _ := w["regexp"].(string)
		if src == "" {
			src, _ = w["source"].(string)
		}
		if src == "" {
			return true
		}
		if f, _ := w["flags"].(string); strings.Contains(f, "i") {
			src = "(?i)" + src
		}
		re, err := regexp.Compile(src)
		if err != nil {
			return true
		}
		gs, ok := got.(string)
		return ok && re.MatchString(gs)
	case bool:
		g, _ := got.(bool)
		return w == g
	case string:
		g, _ := got.(string)
		return w == g
	}
	return true
}
