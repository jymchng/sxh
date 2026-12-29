package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// A remote MCP server that failed to connect is connected again when
// the model asks for it, as Claude Code 2.1.358 does (live, isolated
// runs with a local HTTP server that answers 503, 2026-12-29;
// docs/cc-parity/captures/cc-2.1.358/requests-round5/mcp-reconnect.txt):
//
//   - a call of one of its tools by name (mcp__<server>__<tool>) tries
//     the connection; when it comes up the call runs in the same step;
//   - a ToolSearch whose query contains the server's name tries it too,
//     and then finds the server's tools;
//   - a try that fails is followed by a wait (Claude Code: 10 s, 20 s,
//     40 s; sxh: its pool's own backoff), during which nothing is
//     tried; both cases are told to the model with Claude Code's words;
//   - a server started as a command is never tried again (its failure
//     is "for this session").
//
// Only a server the session may use is tried: one the user disabled,
// that a policy denies or that is not approved (a gate), is left alone.

// reconnectable returns the session's remote servers that are not
// connected (failed, or being tried) and pass keep, with the session's
// view.
func (m *Module) reconnectable(ctx context.Context, sessionID string, keep func(serverEntry) bool) (*snapshot, []serverEntry) {
	if sessionID == "" || m.app == nil || m.pool == nil {
		return nil, nil
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil, nil
	}
	var out []serverEntry
	for _, e := range snap.servers {
		if e.gate != "" || !e.enabled || e.cfg.Transport() == "stdio" || !keep(e) {
			continue
		}
		// Failed, or in one of the pool's own tries right now: the try
		// asked for waits for that one to end.
		if st, ok := m.pool.State(snap.key, e.cfg.Name); ok && (st.Status == mcp.StatusFailed || st.Status == mcp.StatusConnecting) {
			out = append(out, e)
		}
	}
	return snap, out
}

// waitText words a wait as Claude Code does: whole seconds, rounded up.
func waitText(d time.Duration) string {
	return fmt.Sprintf("%d s", max(int(math.Ceil(d.Seconds())), 1))
}

// reconnectWaiting and reconnectFailed are Claude Code's two sentences,
// with sxh's name.
func reconnectWaiting(server string, wait time.Duration) string {
	return fmt.Sprintf("MCP server %q did not connect when it was last tried, and is not tried again for %s.", server, waitText(wait))
}

func reconnectFailed(server string, wait time.Duration) string {
	return fmt.Sprintf("sxh tried to connect to MCP server %q again and could not. It can be tried again in %s.", server, waitText(wait))
}

// The waits after a try the model asked for that failed: Claude Code's
// 10 s, 20 s and 40 s (live); what follows 40 s was not seen, sxh stays
// at it.
var (
	reconnectFirstWait = 10 * time.Second
	reconnectMaxWait   = 40 * time.Second
)

// mcpDemand is when a failed server may be tried again on the model's
// demand, and the wait that the next failure sets.
type mcpDemand struct {
	next time.Time
	wait time.Duration
}

// reconnect tries a failed server again, within its start limit, unless
// the wait after the last such try still runs. note is what to tell the
// model when the server is not connected after that. The pool's own
// retries go on beside this and do not count.
func (m *Module) reconnect(ctx context.Context, snap *snapshot, server string) (connected bool, note string) {
	key := snap.key + "\x00" + server
	now := time.Now()
	m.mu.Lock()
	if m.mcpDemands == nil {
		m.mcpDemands = map[string]*mcpDemand{}
	}
	d := m.mcpDemands[key]
	if d == nil {
		d = &mcpDemand{wait: reconnectFirstWait}
		m.mcpDemands[key] = d
	}
	if left := d.next.Sub(now); left > 0 {
		m.mu.Unlock()
		return false, reconnectWaiting(server, left)
	}
	// Taken before the try: a second call meanwhile waits for it.
	wait := d.wait
	d.next = now.Add(wait)
	d.wait = min(wait*2, reconnectMaxWait)
	m.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, m.pool.StartupTimeoutOf(snap.key)+time.Second)
	defer cancel()
	st, err := m.pool.TryAgain(cctx, snap.key, server)
	if err == nil && st.Status == mcp.StatusConnected {
		m.mu.Lock()
		delete(m.mcpDemands, key)
		m.mu.Unlock()
		return true, ""
	}
	if st.Status != mcp.StatusFailed && st.Status != mcp.StatusConnecting {
		return false, "" // waits for a sign-in, or was removed
	}
	return false, reconnectFailed(server, wait)
}

// reconnectRuns is the late-tool hook: a call of a tool of a failed
// remote server connects to the server again and, when that works,
// runs.
func (m *Module) reconnectRuns(ctx context.Context, info agent.TurnInfo, name string, _ json.RawMessage) (tools.Definition, bool) {
	if !strings.HasPrefix(name, MCPToolPrefix) {
		return tools.Definition{}, false
	}
	snap, failed := m.reconnectable(ctx, info.SessionID, func(e serverEntry) bool {
		return strings.HasPrefix(name, MCPName(e.cfg.Name, ""))
	})
	if len(failed) == 0 {
		return tools.Definition{}, false
	}
	server := failed[0].cfg.Name
	connected, note := m.reconnect(ctx, snap, server)
	m.mu.Lock()
	if m.mcpReconnectNotes == nil {
		m.mcpReconnectNotes = map[string]string{}
	}
	if note != "" {
		m.mcpReconnectNotes[info.SessionID+"\x00"+name] = note
	} else {
		delete(m.mcpReconnectNotes, info.SessionID+"\x00"+name)
	}
	m.mu.Unlock()
	if !connected {
		return tools.Definition{}, false
	}
	mt, ok := m.serverToolNow(ctx, info.SessionID, name)
	if !ok {
		return tools.Definition{}, false
	}
	return mt.Definition(), true
}

// reconnectText is the error of a call that reconnectRuns could not
// make run: Claude Code's "No such tool available" with what happened
// to the connection.
func (m *Module) reconnectText(_ context.Context, info agent.TurnInfo, name string, _ json.RawMessage) string {
	m.mu.Lock()
	note := m.mcpReconnectNotes[info.SessionID+"\x00"+name]
	delete(m.mcpReconnectNotes, info.SessionID+"\x00"+name)
	m.mu.Unlock()
	if note == "" {
		return ""
	}
	return tools.ToolUseError(tools.NoSuchTool + name + ". " + note)
}

// reconnectForSearch tries the failed remote servers a ToolSearch query
// names. connected reports that one came up; notes are the sentences
// for those that did not.
func (m *Module) reconnectForSearch(ctx context.Context, sessionID, query string) (connected bool, notes []string) {
	q := strings.ToLower(query)
	snap, failed := m.reconnectable(ctx, sessionID, func(e serverEntry) bool {
		return e.cfg.Name != "" && strings.Contains(q, strings.ToLower(e.cfg.Name))
	})
	for _, e := range failed {
		ok, note := m.reconnect(ctx, snap, e.cfg.Name)
		connected = connected || ok
		if note != "" {
			notes = append(notes, note)
		}
	}
	return connected, notes
}

// failedRemoteNote is Claude Code 2.1.358's reminder after a search
// that found nothing while remote servers are failed (live: "These
// configured MCP servers failed to connect: probe (503). …"). "" when
// there is none.
func (m *Module) failedRemoteNote(ctx context.Context, sessionID string) string {
	snap, failed := m.reconnectable(ctx, sessionID, func(serverEntry) bool { return true })
	if len(failed) == 0 {
		return ""
	}
	names := make([]string, 0, len(failed))
	for _, e := range failed {
		// The name with the failure's code, as the failed-servers
		// notice has it: "probe (ECONNREFUSED)".
		st, _ := m.pool.State(snap.key, e.cfg.Name)
		if st.Status != mcp.StatusFailed {
			continue // being tried
		}
		head, _, _ := strings.Cut(failedMCPServerLine(e.cfg.Name, st.Error), ": ")
		names = append(names, head)
	}
	if len(names) == 0 {
		return ""
	}
	return "These configured MCP servers failed to connect: " + strings.Join(names, ", ") +
		". A ToolSearch query that contains a server's name connects to it again, with waits between tries, so if the server is still starting, wait and search again. Treat this as a connection failure, not a missing capability."
}

// reminders wraps each text as a system reminder, one under the other.
func reminders(texts []string) string {
	var b strings.Builder
	for i, t := range texts {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("<system-reminder>\n" + t + "\n</system-reminder>")
	}
	return b.String()
}
