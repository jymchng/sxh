package extmodule

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// MCP OAuth sign-in (EXT-08, EXT-09): mcp.authenticate,
// mcp.complete_auth and mcp.clear_auth. The daemon runs the flow: it
// discovers the authorization server, registers itself, listens on a
// loopback port for the browser's redirect, exchanges the code and
// stores the grant in <data_dir>/mcp-oauth.json (0600).

// signInTimeout bounds how long a sign-in waits for the browser.
const signInTimeout = 10 * time.Minute

// authFlows tracks the sign-ins in progress and the last failure of
// each server (workspace + name).
type authFlows struct {
	mu      sync.Mutex
	pending map[string]*signIn
	failed  map[string]string
}

type signIn struct {
	flow    *mcp.Flow
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
	started time.Time
}

func authKey(workspace, name string) string { return mcp.BaseKey(workspace) + "\x00" + name }

// tokenStore is the grant file in the daemon's data directory (nil
// without one: OAuth is then unavailable).
func (m *Module) tokenStore() mcp.TokenStore {
	if m.cfg == nil || m.cfg.DataDir == "" {
		return nil
	}
	return &mcp.FileTokenStore{Path: filepath.Join(m.cfg.DataDir, "mcp-oauth.json")}
}

// authInfo fills the OAuth fields of a remote server's info.
func (m *Module) authInfo(info *dto.MCPServerInfo, ws string, e serverEntry, st mcp.State, known bool) {
	if !e.cfg.IsHTTP() {
		return
	}
	k := authKey(ws, e.cfg.Name)
	m.auth.mu.Lock()
	si := m.auth.pending[k]
	info.AuthError = m.auth.failed[k]
	m.auth.mu.Unlock()
	switch {
	case si != nil:
		info.Auth, info.AuthURL = "signing_in", si.flow.AuthorizeURL
	case known && st.Status == mcp.StatusNeedsAuth:
		info.Auth = "needs_auth"
	case (known && st.Authenticated) || m.pool.HasGrant(e.cfg):
		info.Auth = "authenticated"
	default:
		info.Auth = "none"
	}
}

// remoteServer resolves a session's remote server for a sign-in action.
func (m *Module) remoteServer(ctx context.Context, sessionID, name string) (*snapshot, serverEntry, error) {
	snap, e, err := m.serverOf(ctx, sessionID, name, false)
	if err != nil {
		return nil, serverEntry{}, err
	}
	if e.gate != "" {
		return nil, serverEntry{}, conflict("MCP server %s is %s", name, e.gate)
	}
	if !e.cfg.IsHTTP() {
		return nil, serverEntry{}, invalid("MCP server %s is a local (stdio) server; only remote servers sign in", name)
	}
	if m.tokenStore() == nil {
		return nil, serverEntry{}, conflict("OAuth needs a daemon data directory to keep the grant")
	}
	m.pool.Register(snap.key, e.cfg)
	return snap, e, nil
}

// MCPAuthenticate implements mcp.authenticate. It returns at once with
// the page to open; the sign-in finishes in the background (the
// browser's redirect or mcp.complete_auth) and is reported with
// mcp.status_changed. A new call replaces a sign-in in progress.
func (m *Module) MCPAuthenticate(ctx context.Context, sessionID, name string) (dto.MCPAuthResult, error) {
	snap, e, err := m.remoteServer(ctx, sessionID, name)
	if err != nil {
		return dto.MCPAuthResult{}, err
	}
	si, _, err := m.startSignIn(ctx, snap.key, name, 0, nil)
	if err != nil {
		return dto.MCPAuthResult{}, conflict("cannot start the sign-in to %s: %v", name, err)
	}
	return dto.MCPAuthResult{Server: name, AuthorizeURL: si.flow.AuthorizeURL, RedirectURI: si.flow.RedirectURI,
		State: m.serverInfo(snap.key, e)}, nil
}

// startSignIn starts a sign-in to a remote server of the workspace ws;
// the sign-in finishes in the background. A sign-in in progress that
// started less than reuse ago is returned as is (reused); otherwise it
// is replaced. confirm, when set, is asked once the browser step ended
// and before the code is exchanged (mcp.Flow.Confirm: the question that
// confirms a sign-in the authenticate tool started, mcp_authtool.go).
func (m *Module) startSignIn(ctx context.Context, ws, name string, reuse time.Duration, confirm func(context.Context) error) (*signIn, bool, error) {
	k := authKey(ws, name)
	if reuse > 0 {
		m.auth.mu.Lock()
		old := m.auth.pending[k]
		m.auth.mu.Unlock()
		if old != nil && time.Since(old.started) < reuse {
			return old, true, nil
		}
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	flow, err := m.pool.Authenticate(sctx, ws, name)
	cancel()
	if err != nil {
		return nil, false, err
	}
	flow.Confirm = confirm
	wctx, wcancel := context.WithTimeout(context.Background(), signInTimeout)
	si := &signIn{flow: flow, cancel: wcancel, done: make(chan struct{}), started: time.Now()}
	m.auth.mu.Lock()
	if m.auth.pending == nil {
		m.auth.pending, m.auth.failed = map[string]*signIn{}, map[string]string{}
	}
	if old := m.auth.pending[k]; old != nil {
		old.cancel()
	}
	m.auth.pending[k] = si
	delete(m.auth.failed, k)
	m.auth.mu.Unlock()

	go func() {
		defer close(si.done)
		defer wcancel()
		tok, err := flow.Wait(wctx) // asks flow.Confirm before the exchange
		if err == nil {
			_, err = m.pool.SaveGrant(wctx, ws, name, tok)
			if mcp.IsAuthRequired(err) {
				err = nil // stored; the server's own refusal shows in its state
			}
		}
		si.err = err
		m.auth.mu.Lock()
		if m.auth.pending[k] == si {
			delete(m.auth.pending, k)
			if err != nil {
				m.auth.failed[k] = err.Error()
			}
		}
		m.auth.mu.Unlock()
		if st, ok := m.pool.State(ws, name); ok {
			m.onMCPChange(st)
		}
	}()
	if st, ok := m.pool.State(ws, name); ok {
		m.onMCPChange(st)
	}
	return si, false, nil
}

// MCPCompleteAuth implements mcp.complete_auth: the URL the browser was
// sent to (http://localhost:<port>/callback?code=…&state=…) finishes the
// sign-in in progress. It waits for the grant and the reconnection.
func (m *Module) MCPCompleteAuth(ctx context.Context, sessionID, name, callbackURL string) (dto.MCPServerInfo, error) {
	if callbackURL == "" {
		return dto.MCPServerInfo{}, invalid("callback_url is required")
	}
	snap, e, err := m.remoteServer(ctx, sessionID, name)
	if err != nil {
		return dto.MCPServerInfo{}, err
	}
	m.auth.mu.Lock()
	si := m.auth.pending[authKey(snap.key, name)]
	m.auth.mu.Unlock()
	if si == nil {
		return dto.MCPServerInfo{}, conflict("no sign-in to %s is in progress; start one with mcp.authenticate", name)
	}
	if err := si.flow.Complete(callbackURL); err != nil {
		return dto.MCPServerInfo{}, invalid("%v", err)
	}
	select {
	case <-si.done:
	case <-ctx.Done():
		return dto.MCPServerInfo{}, ctx.Err()
	}
	if si.err != nil {
		return dto.MCPServerInfo{}, conflict("sign-in to %s failed: %v", name, si.err)
	}
	return m.serverInfo(snap.key, e), nil
}

// MCPClearAuth implements mcp.clear_auth.
func (m *Module) MCPClearAuth(ctx context.Context, sessionID, name string) (dto.MCPServerInfo, error) {
	snap, e, err := m.remoteServer(ctx, sessionID, name)
	if err != nil {
		return dto.MCPServerInfo{}, err
	}
	k := authKey(snap.key, name)
	m.auth.mu.Lock()
	if si := m.auth.pending[k]; si != nil {
		si.cancel()
		delete(m.auth.pending, k)
	}
	delete(m.auth.failed, k)
	m.auth.mu.Unlock()
	if _, err := m.pool.ClearAuth(ctx, snap.key, name); err != nil {
		return dto.MCPServerInfo{}, err
	}
	return m.serverInfo(snap.key, e), nil
}
