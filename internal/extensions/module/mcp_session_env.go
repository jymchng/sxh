package extmodule

import (
	"context"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/netx"
)

// Claude Code reads MCP_TIMEOUT, MCP_TOOL_TIMEOUT and ENABLE_TOOL_SEARCH
// from the environment of each `claude`. sxh-daemon serves many runs, so
// it reads them from its own environment when it starts
// (config.applyMCPEnv) and, for a session, from the launch environment
// the client sent from its shell (shellenv's allow-list names the
// three). A settings file's "env" is not a launch environment: a project
// cannot set them.

// sessionMCPEnv is the session's launch environment, nil when it has
// none (the daemon's own values then apply).
func (m *Module) sessionMCPEnv(ctx context.Context, sessionID string) map[string]string {
	if sessionID == "" || m.app == nil {
		return nil
	}
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return nil
	}
	return m.app.LaunchEnv(ctx, sess)
}

// sessionMCPLimits are the session's own bounds of a connection attempt
// (MCP_TIMEOUT) and of a call (MCP_TOOL_TIMEOUT, at least a second), 0
// where its shell set none.
func sessionMCPLimits(env map[string]string) (startup, call time.Duration) {
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if d, ok := netx.Millis(lookup, "MCP_TIMEOUT"); ok && d > 0 {
		startup = d
	}
	if d, ok := netx.Millis(lookup, "MCP_TOOL_TIMEOUT"); ok && d > 0 {
		call = max(d, time.Second)
	}
	return startup, call
}

// applySessionMCPEnv gives the servers of the session's pool key the
// session's bounds. key is the session's own key (mcp.SessionKey).
func (m *Module) applySessionMCPEnv(ctx context.Context, sessionID, key string) {
	if m.pool == nil {
		return
	}
	startup, call := sessionMCPLimits(m.sessionMCPEnv(ctx, sessionID))
	m.pool.SetLimits(key, startup, call)
}

// mcpConfigOf is the MCP configuration with the session's
// ENABLE_TOOL_SEARCH in place of the daemon's.
func (m *Module) mcpConfigOf(ctx context.Context, sessionID string) config.MCP {
	c := m.cfg.MCP
	if v, ok := m.sessionMCPEnv(ctx, sessionID)["ENABLE_TOOL_SEARCH"]; ok && strings.TrimSpace(v) != "" {
		c.ToolSearchEnv = v
	}
	return c
}
