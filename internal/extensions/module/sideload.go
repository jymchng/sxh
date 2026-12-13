package extmodule

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/plugins/market"
)

// The managed setting disableSideloadFlags (Claude Code 2.1.337 `PN`,
// `Y4t`): the command-line ways of loading plugins, custom agents and
// MCP servers that no settings file approved are refused. Claude Code
// checks the flags when it starts and exits with the message; in sxh
// the flags reach the daemon as session configuration, so the daemon
// refuses the session.configure call with the same text, which the CLI
// prints before it exits.

// sideloadKeys are the configuration keys of the gated flags, in the
// order Claude Code names them. --plugin-url reaches the daemon as a
// plugin directory, so it is named --plugin-dir.
var sideloadKeys = []struct{ key, flag string }{
	{ConfigPluginDirs, "--plugin-dir"},
	{ConfigPluginDirsNoMCP, "--plugin-dir-no-mcp"},
	{application.ConfigAgents, "--agents"},
}

// registerSideloadGate adds the gate to the keys' validators.
func (m *Module) registerSideloadGate(s *application.Services) {
	for _, k := range sideloadKeys {
		s.RegisterConfigValidator(k.key, func(_ context.Context, c application.ConfigCheck) error {
			if strings.TrimSpace(c.Value) == "" || !market.SideloadFlagsDisabled() {
				return nil
			}
			// One message names every gated flag of the call.
			var flags []string
			for _, o := range sideloadKeys {
				if strings.TrimSpace(c.Pending[o.key]) != "" {
					flags = append(flags, o.flag)
				}
			}
			return application.NewCodedError(-32602, "invalid params", market.SideloadFlagsMessage(flags...))
		})
	}
	// --mcp-config: refused when it brings a server, except in a remote
	// session (CLAUDE_CODE_REMOTE). Claude Code lets a configuration of
	// SDK servers only through; sxh has no such server type.
	s.RegisterConfigValidator(ConfigMCPConfig, func(_ context.Context, c application.ConfigCheck) error {
		if strings.TrimSpace(c.Value) == "" || envx.Get("CLAUDE_CODE_REMOTE") != "" || !market.SideloadFlagsDisabled() {
			return nil
		}
		if defs, _ := mcp.ParseConfigDocument([]byte(c.Value), mcp.ScopeDynamic, "command line"); len(defs) == 0 {
			return nil
		}
		return application.NewCodedError(-32602, "invalid params", market.SideloadFlagsMessage("--mcp-config"))
	})
}
