package main

import (
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/ide"
)

// ideAutoConnect is the launch half of Claude Code 2.1.337's Qrn: whether
// sxh connects to the editor at startup. CLAUDE_CODE_AUTO_CONNECT_IDE=false
// turns it off; a non-interactive run (-p) connects only with --ide;
// otherwise --ide, running in an editor's terminal, CLAUDE_CODE_SSE_PORT
// or CLAUDE_CODE_AUTO_CONNECT_IDE=true. The global autoConnectIde (/ide's
// "Yes, connect at startup", /config) is read by the TUI when it attaches.
func ideAutoConnect(flag, print bool) bool {
	env := envx.Get("CLAUDE_CODE_AUTO_CONNECT_IDE")
	if env != "" && !truthy(env) {
		return false
	}
	if print {
		return flag
	}
	if flag || env != "" || envx.Get("CLAUDE_CODE_SSE_PORT") != "" {
		return true
	}
	in, _ := ide.InTerminal()
	return in
}
