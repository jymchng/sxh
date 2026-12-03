package server

// Per-principal client preferences (HUB-18): client.prefs.get and
// client.prefs.set, plus the client.prefs.changed notification to the
// principal's other connections. Contract: docs/protocol.md ("Client
// preferences").

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// PrincipalLocal is the principal of every connection that presented no
// configured auth token: on a local daemon all clients belong to the user
// who owns the socket.
const PrincipalLocal = "local"

func init() {
	RegisterRoutes("prefs", prefsRoutes)
	RegisterFeatures("client_prefs")
}

// setPrincipalToken keys the connection's per-principal state on a
// configured auth token (a digest, never the token itself). An empty
// token leaves the principal unchanged.
func (ci *ConnInfo) setPrincipalToken(token string) {
	if token == "" {
		return
	}
	sum := sha256.Sum256([]byte(token))
	ci.mu.Lock()
	ci.principal = "token:" + hex.EncodeToString(sum[:8])
	ci.mu.Unlock()
}

// Principal returns the identity per-principal state is kept under.
func (ci *ConnInfo) Principal() string {
	ci.mu.Lock()
	defer ci.mu.Unlock()
	if ci.principal == "" {
		return PrincipalLocal
	}
	return ci.principal
}

// eachConn calls fn for every live connection.
func (h *Hub) eachConn(fn func(*ConnInfo)) {
	h.mu.RLock()
	list := make([]*ConnInfo, 0, len(h.conns))
	for _, m := range h.conns {
		for ci := range m {
			list = append(list, ci)
		}
	}
	h.mu.RUnlock()
	for _, ci := range list {
		fn(ci)
	}
}

func principalOf(ctx context.Context) string {
	if ci := connFrom(ctx); ci != nil {
		return ci.Principal()
	}
	return PrincipalLocal
}

func prefsRoutes(s *Server) []RouteSpec {
	app := s.App()
	return []RouteSpec{
		{Method: methods.ClientPrefsGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Key string `json:"key"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			out, err := app.PrefsGet(ctx, principalOf(ctx), p.Key)
			if err != nil {
				return nil, agentsErr(err)
			}
			return out, nil
		}},
		{Method: methods.ClientPrefsSet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Key              string          `json:"key"`
				Value            json.RawMessage `json:"value"`
				ExpectedRevision *int64          `json:"expected_revision"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			expected := int64(-1)
			if p.ExpectedRevision != nil {
				if *p.ExpectedRevision < 0 || *p.ExpectedRevision == math.MaxInt64 {
					return nil, jsonrpc.InvalidParams("expected_revision must be 0 or more")
				}
				expected = *p.ExpectedRevision
			}
			principal := principalOf(ctx)
			out, err := app.PrefsSet(ctx, principal, p.Key, p.Value, expected, clientOf(ctx))
			if err != nil {
				return nil, agentsErr(err)
			}
			if !out.Unchanged {
				s.notifyPrefsChanged(connFrom(ctx), principal, out)
			}
			return out, nil
		}},
	}
}

// notifyPrefsChanged tells the principal's other connections that a
// document changed (client.prefs.changed {key, revision, updated_by});
// they re-read it with client.prefs.get. The frame is droppable: a client
// also re-reads when it opens the view the document belongs to.
func (s *Server) notifyPrefsChanged(from *ConnInfo, principal string, p *application.Prefs) {
	raw, err := jsonrpc.NewNotification(methods.NotifyClientPrefsChanged, map[string]any{
		"key": p.Key, "revision": p.Revision, "updated_by": p.UpdatedBy,
	})
	if err != nil {
		return
	}
	s.hub.eachConn(func(ci *ConnInfo) {
		if ci != from && ci.Principal() == principal {
			ci.Send(raw, events.KindEphemeral)
		}
	})
}
