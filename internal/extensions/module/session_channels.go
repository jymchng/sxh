package extmodule

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/plugins"
)

// Session channels (Claude Code's --channels and
// --dangerously-load-development-channels): session config mcp_channels
// lists, one per line, the MCP servers whose channel messages
// (notifications/claude/channel) the session receives, besides the
// daemon-wide mcp.channels: "server:<name>" (or a bare name) for a
// server, "plugin:<plugin>[@<marketplace>]" for every server of a
// plugin. Feature "session_channels".
const ConfigMCPChannels = "mcp_channels"

// channelEntries reads an mcp_channels value.
func channelEntries(v string) []string {
	var out []string
	for _, l := range strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == ',' }) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func validateChannels(_ context.Context, c application.ConfigCheck) error {
	for _, e := range channelEntries(c.Value) {
		kind, name, ok := strings.Cut(e, ":")
		if !ok {
			kind, name = "server", e
		}
		if (kind != "server" && kind != "plugin") || strings.TrimSpace(name) == "" {
			return application.NewCodedError(-32602, "invalid params", fmt.Sprintf("mcp_channels: %q: want server:<name> or plugin:<name>[@<marketplace>]", e))
		}
	}
	return nil
}

// channelMatches reports whether an mcp_channels entry names a pooled
// server.
func channelMatches(entry, server string) bool {
	kind, name, ok := strings.Cut(entry, ":")
	if !ok {
		kind, name = "server", entry
	}
	switch kind {
	case "server":
		return name == server
	case "plugin":
		plugin, _, _ := strings.Cut(name, "@")
		return strings.HasPrefix(server, plugins.MCPServerName(plugin, ""))
	}
	return false
}

// sessionChannel reports whether a session (or its nearest ancestor
// with the key) asked for the channel messages of server.
func (m *Module) sessionChannel(sessionID, server string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id := sessionID
	for depth := 0; id != "" && depth < 16; depth++ {
		sess, err := m.app.SessionGet(ctx, id)
		if err != nil {
			return false
		}
		if v := sess.Config[ConfigMCPChannels]; v != "" {
			for _, e := range channelEntries(v) {
				if channelMatches(e, server) {
					return true
				}
			}
			return false
		}
		id = sess.ParentSessionID
	}
	return false
}
