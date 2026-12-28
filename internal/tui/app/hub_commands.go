package app

import (
	"context"
	"encoding/json"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Slash commands replied to a session from the agents view (feature
// hub_commands). Claude Code 2.1.358 types such a reply into the
// background session, which runs the command in its own hidden
// terminal: `/effort low` answers at once, `/model` opens its panel and
// the session then waits ("dialog open", under Needs input) until
// someone opens it (live, 2026-12-28). sxh's commands run in a client,
// so the reply is kept in the session's metadata (hub_commands), the
// session needs input meanwhile, and the client that opens it runs the
// commands in order, as if typed there.

const (
	gateHubCommands = "hub_commands"
	metaHubCommands = "hub_commands"
)

// hubCommandsOf decodes the metadata value.
func hubCommandsOf(meta map[string]string) []string {
	var out []string
	if raw := meta[metaHubCommands]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// queueHubCommand adds line to the commands waiting in session id.
func queueHubCommand(ctx context.Context, link daemonlink.Link, id, line string) error {
	var cur struct {
		Metadata map[string]string `json:"metadata"`
	}
	if err := link.Call(ctx, "session.get", map[string]any{"session_id": id}, &cur); err != nil {
		return err
	}
	b, _ := json.Marshal(append(hubCommandsOf(cur.Metadata), line))
	return link.Call(ctx, "session.update", map[string]any{"session_id": id, "metadata": map[string]string{metaHubCommands: string(b)}}, nil)
}

func init() {
	// The client that opens the session takes the commands and runs
	// them through its queue, one after the other.
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if m.s == nil || !m.o.Role.CanSubmit() || !m.gate(gateHubCommands) {
			return nil
		}
		cmds := hubCommandsOf(m.s.Info().Metadata)
		if len(cmds) == 0 {
			return nil
		}
		id, link, ctx := m.s.ID(), m.o.Link, m.ctx
		return async(func() func(*Model) tea.Cmd {
			err := link.Call(ctx, "session.update", map[string]any{"session_id": id, "metadata": map[string]string{metaHubCommands: ""}}, nil)
			return func(m *Model) tea.Cmd {
				if err != nil || m.s.ID() != id {
					return nil // still kept: the next attach runs them
				}
				for _, line := range cmds {
					if line = strings.TrimSpace(line); line != "" {
						m.queue = append(m.queue, localInput{text: line, kind: inputCommand})
					}
				}
				return m.drainQueue()
			}
		})
	})
}
