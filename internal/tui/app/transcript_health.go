package app

import (
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The warning above the mode line while the session's transcript file
// cannot be written (daemon event session.transcript_health; Claude Code
// 2.1.354, D354-32, captures cc-2.1.354/transcript-unsaved). Claude Code
// says that messages may be missing on resume; sxh keeps the conversation
// in its database, so only the file misses them.

const transcriptHealthKey = "session.transcript_health"

type transcriptHealth struct {
	State  string `json:"state"`
	Dir    string `json:"dir"`
	Reason string `json:"reason"`
	Code   string `json:"code"`
}

func init() {
	state.Register(transcriptHealthKey, func(s *state.Session, e state.Event) state.Change {
		var h transcriptHealth
		if e.Decode(&h) != nil {
			return state.Change{}
		}
		if h.State == "ok" {
			s.SetExt(transcriptHealthKey, nil)
		} else {
			s.SetExt(transcriptHealthKey, h)
		}
		return state.Change{Session: true}
	})
}

// text is the warning, without its icon.
func (h transcriptHealth) text() string {
	if h.State == "blocked" {
		return "Can't save this conversation's transcript \u00b7 check for a file or broken link blocking any part of " + h.Dir
	}
	why := h.Reason
	if h.Code != "" {
		why += " \u2014 " + h.Code
	}
	return "Transcript writes are failing (" + why + ") \u00b7 recent messages may be missing from the transcript file"
}

func (m *Model) transcriptHealthRows(w int) []string {
	h, ok := m.s.Ext(transcriptHealthKey).(transcriptHealth)
	if !ok {
		return nil
	}
	var out []string
	for _, l := range term.Wrap(m.g.Warning+" "+term.Sanitize(h.text(), term.Inline), max(w-4, 10)) {
		out = append(out, "  "+m.th.Render(theme.Warning, l))
	}
	return out
}
