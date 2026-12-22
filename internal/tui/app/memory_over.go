package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// The warning that auto memory's MEMORY.md is over a load limit (Claude
// Code 2.1.354, D354-21; captures cc-2.1.354/memory-over-limit): one row
// under the header at the start of a session, and a line in /status that
// is read again each time.
//
//	⚠ Auto-memory’s MEMORY.md is over 200 lines · the end won’t load · ask Claude to move detail to topic files

type memoryOverUI struct {
	session string // asked for this session
	start   string // the limit its index was over at the start
}

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.memoryOverAtStart() })
}

// memoryOverAtStart asks once per session.
func (m *Model) memoryOverAtStart() tea.Cmd {
	st := feature[memoryOverUI](m, "memory_over")
	if m.sid() == "" || st.session == m.sid() || !m.o.Caps.Gate(daemonlink.GateMemoryIndexOver) || m.o.Header.IsZero() {
		return nil
	}
	st.session, st.start = m.sid(), ""
	return call(m, "memory.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
		Over map[string]string `json:"index_over"`
	}, err error) tea.Cmd {
		if err == nil { // syncHeader draws it
			st.start = memoryOver(r.Over)
		}
		return nil
	})
}

// memoryOver picks the limit to name from memory.list's index_over: the
// project's index first, then sxh's index of every project.
func memoryOver(over map[string]string) string {
	if o := over["project"]; o != "" {
		return o
	}
	return over["user"]
}

// memoryLimit words a limit of memory.list ("" = not over one).
func memoryLimit(over string) string {
	switch over {
	case "lines":
		return "200 lines"
	case "size":
		return "its size limit"
	}
	return ""
}
