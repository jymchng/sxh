package main

import (
	"context"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// debugCategory is the debug-log category of a daemon event, after
// Claude Code's (api, hooks, mcp, tools, permissions, session): the
// session's activity in sxh-daemon reaches the launcher's debug file
// under the names `--debug=api,hooks` filters on.
func debugCategory(eventType string) string {
	prefix, _, _ := strings.Cut(eventType, ".")
	switch prefix {
	case "provider", "model", "usage", "compaction":
		return "api"
	case "hook":
		return "hooks"
	case "mcp":
		return "mcp"
	case "tool", "shell", "process":
		return "tools"
	case "permission", "approval":
		return "permissions"
	case "turn", "session", "instructions":
		return "session"
	case "agent", "subagent":
		return "agents"
	}
	return "events"
}

// debugQuiet are the streaming events left out of the debug log: one
// line per token would drown the rest.
var debugQuiet = map[string]bool{"message.delta": true, "reasoning.delta": true, "side_query.delta": true, "tool.output": true}

// debugEventLine is the text of one daemon event in the debug log:
// `<type> #<seq> <payload>`, the payload cut at 2000 bytes.
func debugEventLine(e state.Event) string {
	p := strings.TrimSpace(string(e.Payload))
	if len(p) > 2000 {
		p = p[:2000] + "…"
	}
	return e.Type + " #" + strconv.FormatInt(e.Sequence, 10) + " " + p
}

// logDebugEvents writes one batch of the session's events to the debug
// log (backfilled history is skipped: the log covers this run).
func (d *debugLog) logDebugEvents(m tea.Msg) {
	em, ok := m.(daemonlink.EventsMsg)
	if !ok || em.Replay {
		return
	}
	for _, e := range em.Events {
		if debugQuiet[e.Type] {
			continue
		}
		d.logf(debugCategory(e.Type), "%s", debugEventLine(e))
	}
}

// followSessionDebug streams the session's daemon events into the debug
// log until ctx ends (sxh -d with a session; its own subscription on the
// launcher's link).
func followSessionDebug(ctx context.Context, link daemonlink.Link, sid string, d *debugLog) {
	if d == nil || link == nil || sid == "" {
		return
	}
	d.logf("session", "following the events of session %s", sid)
	go func() {
		_ = link.Stream(ctx, sid, 0, daemonlink.SenderFunc(d.logDebugEvents))
	}()
}
