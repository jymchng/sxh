package application

// /clear and the mods. Claude Code's /clear keeps the hooks modules
// loaded: the old session's mods hear session.end with reason "clear",
// $.state is reset, and no session.start follows (docs/mods
// spec-from-docs.md, session.end). sxh's /clear makes a new session
// (session.create {cleared_from}), so the old root's host moves to it.

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// clearedDropped are the session configuration keys a /clear does not
// keep: the API key fingerprint is salted with the session id, and the
// shell's working directory goes back to the workspace. Every other key
// is Claude Code's process state, which its /clear keeps (2.1.341,
// live): the model and effort, the permission rules and mode, the
// directories /add-dir added, the launch flags, the --plugin-dir mods.
var clearedDropped = map[string]bool{ConfigAPIKeyFingerprint: true, ConfigShellCwd: true}

// ClearedConfig adds to cfg the keys of session from that a /clear keeps
// (cfg's own values win).
func (s *Services) ClearedConfig(ctx context.Context, from string, cfg map[string]string) map[string]string {
	old, err := s.SessionGet(ctx, from)
	if err != nil {
		return cfg
	}
	for k, v := range old.Config {
		if clearedDropped[k] {
			continue
		}
		if v != "" && cfg[k] == "" {
			if cfg == nil {
				cfg = map[string]string{}
			}
			cfg[k] = v
		}
	}
	return cfg
}

// ClearedMove does the rest of a /clear that replaced session from with
// session to: from's running background processes and monitors move to
// to (Claude Code keeps them: "1 shell · ↓ to manage" stays), and both
// sessions are marked (session.MetaClearedTo/At on from, MetaClearedFrom
// on to) so hubs keep one row, as Claude Code's agents view does.
func (s *Services) ClearedMove(ctx context.Context, from, to string) {
	if from == "" || to == "" || from == to {
		return
	}
	if mgr := ProcsOf(s); mgr != nil {
		mgr.MoveSession(ctx, from, to)
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := s.askActor(ctx, from, msgUpdateSession{Merge: map[string]string{session.MetaClearedTo: to, session.MetaClearedAt: at}}); err != nil {
		s.Logger().Debug("clear: mark the old session", "session", from, "err", err)
	}
	seed := from
	if old, err := s.SessionGet(ctx, from); err == nil && old.Metadata[session.MetaPeerSeed] != "" {
		seed = old.Metadata[session.MetaPeerSeed]
	}
	if _, err := s.askActor(ctx, to, msgUpdateSession{Merge: map[string]string{session.MetaClearedFrom: from, session.MetaPeerSeed: seed}}); err != nil {
		s.Logger().Debug("clear: mark the new session", "session", to, "err", err)
	}
}

// SessionCleared moves the mods of root session from to session to (a
// /clear): session.end with reason "clear" on from, $.state reset, and
// the same loaded mods serve to without a new session.start.
func (s *Services) SessionCleared(ctx context.Context, from, to string) {
	m := s.modsMod()
	if m == nil || from == to {
		return
	}
	m.mu.Lock()
	r := m.roots[from]
	if r == nil || m.closed || m.roots[to] != nil {
		m.mu.Unlock()
		return
	}
	delete(m.roots, from)
	m.roots[to] = r
	m.mu.Unlock()
	<-r.ready
	if r.h == nil {
		return
	}
	r.h.End(ctx, "clear")
	r.h.ResetState()
	info := r.h.Session()
	info.ID = to
	if sess, err := s.SessionGet(ctx, to); err == nil {
		info.Cwd = sess.WorkspacePath
	}
	old := r.curUI()
	sink := &modsSink{s: s, root: r, headless: r.headless}
	ui := s.newModsUI(to, sink)
	ui.SetAsk(func(ctx context.Context, e host.Value) (host.Value, error) { return s.modsAsk(ctx, r.sid(), e) })
	if old != nil {
		old.Close()
	}
	host.Sessions.Move(from, to, info)
	r.idMu.Lock()
	r.id, r.ui = to, ui
	r.idMu.Unlock()
	ui.Bind(r.h)
	lastState.Delete(from)
	m.changed(to)
}

// ModsClientExit ends a root session's mods when the client that ran it
// leaves for good (session.detach {reason}) and no client stays attached:
// Claude Code's mods live as long as its process and hear session.end
// with "prompt_input_exit" when the person exits, "other" when a -p run
// ends. The session itself stays; the next client that uses it loads
// the mods again and they hear session.start, as after claude --resume.
func (s *Services) ModsClientExit(ctx context.Context, sessionID, reason string) {
	m := s.modsMod()
	if m == nil {
		return
	}
	if atts, err := s.SessionAttachments(ctx, sessionID); err != nil || len(atts) > 0 {
		return
	}
	m.mu.Lock()
	r := m.roots[sessionID]
	if r != nil {
		delete(m.roots, sessionID)
	}
	m.mu.Unlock()
	if r == nil {
		return
	}
	r.close(context.WithoutCancel(ctx), reason)
}

// ModsLoad loads a root session's mods when the terminal that runs it
// opens it (session.attach {load_mods}), as Claude Code loads them when
// it starts: status rows and the band show before the first prompt, and
// session.start still runs before it (the first prompt waits for the
// load). It runs in the background, so attaching does not wait on it.
func (s *Services) ModsLoad(ctx context.Context, sessionID string) {
	if s.modsMod() == nil {
		return
	}
	if sess, err := s.SessionGet(ctx, sessionID); err != nil || sess.Kind == session.KindSubagent || sess.Status.Terminal() {
		return
	}
	go s.modRoot(context.WithoutCancel(ctx), sessionID, true)
}
