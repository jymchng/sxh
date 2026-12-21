package application

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// Per-session environment of the daemon's own requests (NET-23).
//
// A project's settings "env" (its .sxh/settings.json and
// .sxh/settings.local.json, and the network variables of Claude Code's
// .claude/settings.json and .claude/settings.local.json) applies to that
// project's shell commands and also to the requests the daemon sends for
// its sessions: model calls, model discovery, remote MCP servers and
// their OAuth endpoints. The daemon's process environment is never
// changed (one daemon serves many workspaces): a session's environment
// is the process environment overlaid by the session's settings layers
// (settings.Snapshot.EnvLayers), carried by the request context
// (netx.WithEnv). Its network (proxy, NO_PROXY, CA, mTLS) is cached by
// the fingerprint of its settings and rebuilt when they change; the
// provider's base URL, key, custom headers, timeouts and the retry
// policy are re-read from it for every request.

type netEnvs struct {
	envs *netx.Envs
	log  *slog.Logger

	mu     sync.Mutex
	warned map[string]bool
}

func newNetEnvs(cfg *config.Config, logger *slog.Logger) *netEnvs {
	return &netEnvs{envs: netx.NewEnvs(cfg.Network.NetxConfig(), os.LookupEnv, nil), log: logger, warned: map[string]bool{}}
}

// build returns the environment of layers, logging each new warning once.
func (n *netEnvs) build(layers []netx.EnvLayer) *netx.Env {
	return n.buildKeys(layers, nil)
}

// buildKeys is build with a session's shell keys (netx.Envs.ForKeys).
func (n *netEnvs) buildKeys(layers []netx.EnvLayer, keys map[string]string) *netx.Env {
	e, warnings := n.envs.ForKeys(layers, keys)
	if len(warnings) > 0 && n.log != nil {
		n.mu.Lock()
		if len(n.warned) > 4096 {
			n.warned = map[string]bool{}
		}
		var fresh []string
		for _, w := range warnings {
			if !n.warned[w] {
				n.warned[w] = true
				fresh = append(fresh, w)
			}
		}
		n.mu.Unlock()
		for _, w := range fresh {
			n.log.Warn("network: " + w)
		}
	}
	return e
}

// SessionNetEnv returns the environment of a session's outbound requests
// (nil without the settings module: the daemon's own environment): the
// daemon's environment, then the key and base-URL variables of the
// shell that started or resumed the session (sessionkeys.go), then the
// settings layers.
func (s *Services) SessionNetEnv(ctx context.Context, sess *session.Session) *netx.Env {
	layers, ok := s.sessionLayers(ctx, sess)
	if !ok {
		return nil
	}
	base := s.netEnvs.build(layers)
	if len(s.sessionKeysOf(ctx, sess)) == 0 {
		if !s.sessKeys.anyPending() {
			return base
		}
		if root := s.keyRootID(ctx, sess); s.sessKeys.isPending(root) {
			// The daemon restarted and the session's keys are still on
			// their way: they are read when a request needs them, after
			// a bounded wait (sessionkeys.go).
			e, _ := s.netEnvs.envs.ForKeySource(layers, s.pendingKeySource(sess, root, layers, base.Lookup()), "pending:"+root)
			return e
		}
		return base
	}
	keys := s.sessionKeyLayer(ctx, sess, layers, base.Lookup())
	if len(keys) == 0 {
		return base
	}
	return s.netEnvs.buildKeys(layers, keys)
}

// sessionLayers is the settings env layers of a session (ok false
// without the settings module).
func (s *Services) sessionLayers(ctx context.Context, sess *session.Session) ([]netx.EnvLayer, bool) {
	m := s.settingsMod()
	if m == nil || sess == nil || s.netEnvs == nil {
		return nil, false
	}
	return m.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath).EnvLayers(), true
}

// sessionNetEnvNoKeys is SessionNetEnv without the launching shell's
// variables.
func (s *Services) sessionNetEnvNoKeys(ctx context.Context, sess *session.Session) *netx.Env {
	layers, ok := s.sessionLayers(ctx, sess)
	if !ok {
		return nil
	}
	return s.netEnvs.build(layers)
}

// WorkspaceNetEnv returns the environment of a workspace's outbound
// requests (its settings files, without a session's profile or inline
// settings): remote MCP servers, which are shared by the workspace's
// sessions.
func (s *Services) WorkspaceNetEnv(ctx context.Context, workspace string) *netx.Env {
	m := s.settingsMod()
	if m == nil || s.netEnvs == nil {
		return nil
	}
	return s.netEnvs.build(m.snapshot(ctx, workspace).EnvLayers())
}

// WithSessionEnv returns ctx carrying the session's environment, so the
// model and discovery requests made under it use the session's network
// and variables.
func (s *Services) WithSessionEnv(ctx context.Context, sess *session.Session) context.Context {
	return s.withConversationID(netx.WithEnv(ctx, s.SessionNetEnv(ctx, sess)), sess)
}

// withConversationID returns ctx carrying the id of the conversation a
// session belongs to (its root session's for a subagent or a teammate),
// which the model requests made under it send as the session id headers
// (providers/sessionid.go, OWN-078).
func (s *Services) withConversationID(ctx context.Context, sess *session.Session) context.Context {
	if sess == nil {
		return ctx
	}
	return providers.WithSessionID(ctx, s.rootSession(ctx, sess).ID)
}

// WorkspaceNetwork is the network of a workspace's requests (the
// daemon's own when the workspace's settings change none).
func (s *Services) WorkspaceNetwork(workspace string) *netx.Network {
	if e := s.WorkspaceNetEnv(context.Background(), workspace); e != nil {
		return e.Network()
	}
	return netx.Default()
}

// retryPolicyFor is the retry schedule of a request context: the
// session environment's variables when ctx carries one.
func (s *Services) retryPolicyFor(ctx context.Context) *providers.RetryPolicy {
	if e := netx.EnvFrom(ctx); e != nil && e.Key() != "" {
		return retryPolicyFrom(s.cfg, e.Lookup())
	}
	return s.retryPolicy
}

// providerHeaderHelper is the header source of a provider with a
// customHeadersHelper (nil without one).
func providerHeaderHelper(pc config.ProviderConfig) func(context.Context, bool) (http.Header, error) {
	if pc.CustomHeadersHelper == "" {
		return nil
	}
	return pc.HelperHeaders
}

// providerEnv re-resolves a provider's environment-derived values under
// a session's environment (providers.HTTPOptions.FromEnv).
func providerEnv(cfg *config.Config, pc config.ProviderConfig) func(netx.Lookup) (providers.EnvConfig, error) {
	return func(lookup netx.Lookup) (providers.EnvConfig, error) {
		hdr, err := pc.RequestHeadersFrom(lookup)
		if err != nil {
			return providers.EnvConfig{}, err
		}
		header, idle := providerTimeoutsFrom(cfg, pc, lookup)
		return providers.EnvConfig{
			BaseURL: strings.TrimSpace(pc.BaseURLFrom(lookup)), APIKey: pc.APIKeyFrom(lookup), APIKeyEnv: pc.APIKeyEnv, Header: hdr,
			HeaderTimeout: header, IdleTimeout: idle,
		}, nil
	}
}
