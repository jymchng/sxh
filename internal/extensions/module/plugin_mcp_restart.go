package extmodule

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
)

// restartFailedPluginServers starts again, now, the plugins' local
// (stdio) MCP servers of a session that had failed to start: Claude
// Code 2.1.352 (D352-44) does so at /reload-plugins. Without it a
// failed server waits for its backoff, or, once the pool has given up
// retrying on its own, for its next use.
func (m *Module) restartFailedPluginServers(ctx context.Context, snap *snapshot) {
	if snap == nil || snap.off {
		return
	}
	for _, st := range m.pool.States(snap.key) {
		if st.Plugin == "" || st.Status != mcp.StatusFailed || st.Transport != "stdio" {
			continue
		}
		key, name := snap.key, st.Name
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.pool.StartupTimeout()+5*time.Second)
		go func() {
			defer cancel()
			_, _ = m.pool.Restart(rctx, key, name)
		}()
	}
}
