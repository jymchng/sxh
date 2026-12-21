package extmodule

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/plugins/market"
)

// The managed setting pluginRedirects (Claude Code 2.1.352, D352-03;
// internal/plugins/market/redirects.go) is applied at a workspace's
// first session and at every full plugin load (/reload-plugins): the
// new id is fetched and the user's entries move. A load whose fetch
// fails serves neither id until the next pass.

// redirectTimeout bounds one pass (a fetch is a git clone).
const redirectTimeout = 2 * time.Minute

// redirectState is a workspace's last pass.
type redirectState struct {
	// unloaded are both ids of the redirects whose fetch failed.
	unloaded map[string]bool
}

// applyRedirects runs a pass for a workspace now and reports whether
// it changed what loads.
func (m *Module) applyRedirects(ctx context.Context, workspace string, trusted bool) bool {
	mk := m.marketFor(workspace, trusted)
	if mk == nil {
		return false
	}
	// The pass itself reads the settings as they are: an id held back
	// by the last pass is tried again.
	mk.Unloaded = nil
	red := mk.Redirects()
	m.mu.Lock()
	had := m.redirects[workspace]
	m.mu.Unlock()
	if len(red) == 0 && (had == nil || len(had.unloaded) == 0) {
		return m.removeDelisted(mk)
	}
	ctx, cancel := context.WithTimeout(ctx, redirectTimeout)
	defer cancel()
	res := mk.ApplyRedirects(ctx)
	st := &redirectState{unloaded: map[string]bool{}}
	for old := range res.Failed {
		st.unloaded[old], st.unloaded[red[old]] = true, true
	}
	m.mu.Lock()
	if m.redirects == nil {
		m.redirects = map[string]*redirectState{}
	}
	m.redirects[workspace] = st
	m.mu.Unlock()
	changed := len(res.Moved) > 0 || len(st.unloaded) > 0 || (had != nil && len(had.unloaded) > 0)
	// Forced removal of delisted plugins comes after the redirects, so a
	// redirected plugin's settings move before anything is deleted
	// (Claude Code 2.1.353, D353-12).
	if m.removeDelisted(mk) {
		changed = true
	}
	if changed {
		// Every workspace may load the moved plugins (user installs).
		m.invalidate("")
	}
	return changed
}

// applyRedirectsOnce starts the pass of a workspace's first session in
// the background (it may fetch); the plugins it moves load from the
// next snapshot on.
func (m *Module) applyRedirectsOnce(ctx context.Context, workspace string) {
	if m.userDir == "" {
		return
	}
	m.mu.Lock()
	if m.redirects == nil {
		m.redirects = map[string]*redirectState{}
	}
	if _, seen := m.redirects[workspace]; seen || m.closed {
		m.mu.Unlock()
		return
	}
	m.redirects[workspace] = &redirectState{}
	m.mu.Unlock()
	trusted := m.trusted(ctx, workspace)
	mk := m.marketFor(workspace, trusted)
	if mk == nil {
		return
	}
	if len(mk.Redirects()) == 0 {
		// Only the delisted plugins: local files, no fetch.
		m.removeDelisted(mk)
		return
	}
	bg := context.WithoutCancel(ctx)
	go m.applyRedirects(bg, workspace, trusted)
}

// redirectUnloaded are the ids the workspace's last pass holds back.
func (m *Module) redirectUnloaded(workspace string) map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st := m.redirects[workspace]; st != nil && len(st.unloaded) > 0 {
		return st.unloaded
	}
	return nil
}

// removeDelisted uninstalls the plugins that a marketplace with
// forceRemoveDeletedPlugins no longer lists (market.RemoveDelisted) and
// reports whether any went.
func (m *Module) removeDelisted(mk *market.Market) bool {
	if len(mk.RemoveDelisted().Removed) == 0 {
		return false
	}
	m.invalidate("")
	return true
}
