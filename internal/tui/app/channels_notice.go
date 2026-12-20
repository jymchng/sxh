package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
)

// The start-up notice of a launch with channels (Header.Channels,
// Claude Code 2.1.351 signed in, captures/cc-2.1.351/signedin 27) ends
// with one warning row per "server:<name>" entry that names no
// configured MCP server:
//
//	▎ server:chan · no MCP server configured with that name
//
// The session's servers are read once the session is attached
// (mcp.list).
func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if m.o.Header.Channels == "" || m.sid() == "" {
			return nil
		}
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
			if err != nil {
				return nil
			}
			known := map[string]bool{}
			for _, s := range l.Servers {
				known[s.Name] = true
			}
			var missing []string
			for _, e := range strings.Split(m.o.Header.Channels, ", ") {
				if name, ok := strings.CutPrefix(e, "server:"); ok && !known[name] {
					missing = append(missing, e)
				}
			}
			m.o.Header.ChannelsMissing = strings.Join(missing, "\n")
			return nil
		})
	})
}
