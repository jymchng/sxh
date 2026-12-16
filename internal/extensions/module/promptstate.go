package extmodule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// The extensions module's part of a session's request preview key
// (application.RegisterPromptInput, PERF-DMN-10). A session's view is
// the workspace snapshot (read again from disk every snapshotTTL, as
// every view does) plus what the module holds in memory for the session
// (held skill, command, agent and style folders, nested skill folders,
// skill frontmatter hooks, plugin agents, the deferred tools of its last
// request) and the MCP pool's servers. The snapshot is summed up by a
// fingerprint of its content, taken once per load, so a reload that
// finds the same files keeps the key; the module's in-memory state is
// counted by the services' prompt generation (promptChanged), and the
// pool by its own generation.

// promptInput is the module's PromptInput.
func (m *Module) promptInput(ctx context.Context, sess *session.Session) (string, bool) {
	if m.extensionsOff(sess.Config) {
		return "off", true
	}
	workspace := m.app.ConfigRoot(ctx, sess.ID, sess.WorkspacePath)
	// Folders read at every view (not watched) have no counter.
	if !m.skillWatched(workspace) {
		return "", false
	}
	sel := m.selection(ctx, sess.ID, sess.Config)
	sel.configRoot = workspace != sess.WorkspacePath
	snap := m.snapshotFor(ctx, workspace, sel, false)
	if snap == nil {
		return "", false
	}
	fp := snap.fp
	if fp == "" {
		fp = snap.fingerprint()
	}
	return fmt.Sprintf("%s/%d", fp, m.pool.Generation()), true
}

// fingerprint sums up a snapshot's content (taken when it is loaded: a
// snapshot is not changed after its load; views copy it).
func (s *snapshot) fingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %t %t %q %t %q %t %d %d %t\n", s.workspace, s.key, s.off, s.trusted, s.reduced, s.noSlash,
		s.hooksOff, s.hooksManagedOnly, s.hooksConfigured, s.pluginErrors, s.noShell)
	fmt.Fprintf(h, "%+v\n%+v\n%+v\n%+v\n%+v\n%+v\n%+v\n%+v\n", s.commands, s.skills, s.hooks, s.heldHooks, s.heldPost, s.servers, s.plugins, s.problems)
	if s.held != nil {
		fmt.Fprintf(h, "%+v\n", *s.held)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// promptChanged records a change of what a session's view or tool list
// reads from the module's memory.
func (m *Module) promptChanged() {
	if m.app != nil {
		m.app.BumpPromptState()
	}
}
