package app

import (
	"encoding/json"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Notify modes for a request that waits for a human (D14, PERM-15).
const (
	NotifyOff    = "off"
	NotifyBell   = "bell"
	NotifyOSC9   = "osc9"   // iTerm2, WezTerm, kitty, Ghostty desktop notification
	NotifyOSC777 = "osc777" // rxvt-unicode, foot, VTE "notify" extension
)

// NotifyOptions configure the alert when an approval, a question or a
// plan starts waiting. Off by default (D14): the alert is opt-in.
type NotifyOptions struct {
	// Mode is off (""), bell, osc9 or osc777.
	Mode string
	// TitleBadge prefixes the window title with the number of waiting
	// requests ("(2) sxh · name"); only when the title is managed.
	TitleBadge bool
}

// ParseNotifyMode validates a notify mode string ("" is off).
func ParseNotifyMode(s string) (string, error) {
	switch s = strings.ToLower(strings.TrimSpace(s)); s {
	case "", "off", "none", "false":
		return "", nil
	case NotifyBell, NotifyOSC9, NotifyOSC777:
		return s, nil
	}
	return "", fmt.Errorf("unknown notify mode %q (want off, bell, osc9 or osc777)", s)
}

// waitingKeys lists every request in the mirror that waits for a human:
// approvals, questions and plans, child sessions' requests and project
// MCP servers. Keys are stable across updates.
func waitingKeys(s *state.Session) []string {
	var keys []string
	for _, a := range s.PendingApprovals() {
		keys = append(keys, "approval:"+a.ID)
	}
	for _, in := range state.PendingInteractions(s) {
		keys = append(keys, "interaction:"+in.ID)
	}
	for _, at := range state.PendingAttention(s) {
		keys = append(keys, "attention:"+at.Key())
	}
	for _, r := range state.PendingMCP(s) {
		keys = append(keys, "mcp:"+r.Name)
	}
	return keys
}

// notifySequence is the escape sequence for one alert ("" for off).
func notifySequence(mode, text string) string {
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == ';' && mode == NotifyOSC777 {
			return ' '
		}
		return r
	}, term.Sanitize(text, term.Inline))
	switch mode {
	case NotifyBell:
		return "\a"
	case NotifyOSC9:
		return "\x1b]9;" + text + "\x07"
	case NotifyOSC777:
		return "\x1b]777;notify;sxh;" + text + "\x07"
	}
	return ""
}

const extNotified = "ui.notified"

// notifyHook alerts once per newly waiting request. Requests present at
// attach (or after a session swap) are not announced: only new ones.
func notifyHook(m *Model, _ tea.Msg) tea.Cmd {
	keys := waitingKeys(m.s)
	seen, ok := m.s.Ext(extNotified).(map[string]bool)
	if !ok {
		seen = map[string]bool{}
		for _, k := range keys {
			seen[k] = true
		}
		m.s.SetExt(extNotified, seen)
		return nil
	}
	fresh := 0
	elicit := ""
	for _, k := range keys {
		if !seen[k] {
			seen[k] = true
			fresh++
			if id, ok := strings.CutPrefix(k, "interaction:"); ok {
				for _, in := range state.PendingInteractions(m.s) {
					if in.ID == id && in.Kind == state.KindElicitation {
						var p struct {
							Server string `json:"server"`
						}
						_ = json.Unmarshal(in.Payload, &p)
						// Claude Code's status of an MCP input request.
						elicit = "MCP input: " + p.Server
					}
				}
			}
		}
	}
	if fresh == 0 || m.o.Notify.Mode == "" || m.o.Notify.Mode == NotifyOff {
		return nil
	}
	name := m.s.Info().Name
	if name == "" {
		name = "sxh"
	}
	text := name + ": waiting for your approval"
	if elicit != "" && fresh == 1 {
		text = name + ": " + elicit
	}
	seq := notifySequence(m.o.Notify.Mode, text)
	if seq == "" {
		return nil
	}
	return tea.Raw(seq)
}

func init() {
	RegisterUpdateHook(notifyHook)
	RegisterTitleDecorator(func(m *Model, title string) string {
		if !m.o.Notify.TitleBadge {
			return title
		}
		if n := len(waitingKeys(m.s)); n > 0 {
			return fmt.Sprintf("(%d) %s", n, title)
		}
		return title
	})
}
