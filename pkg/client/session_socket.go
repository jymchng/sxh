package client

import (
	"context"
	"fmt"
)

// SessionSocket is the socket of one session (feature session_sockets):
// session.attach returns it while the daemon serves session sockets.
type SessionSocket struct {
	Path  string `json:"socket_path"`
	Token string `json:"socket_token"`
}

// SessionSocketFrom reads the session socket from a session.attach
// result; ok is false when the daemon did not offer one (an older
// daemon, or session sockets turned off).
func SessionSocketFrom(attach map[string]any) (SessionSocket, bool) {
	p, _ := attach["socket_path"].(string)
	t, _ := attach["socket_token"].(string)
	return SessionSocket{Path: p, Token: t}, p != "" && t != ""
}

// DialSession connects to a session socket and authenticates with its
// token: the first line a session socket reads must be runtime.auth, or
// it closes the connection. The connection serves that session only
// (docs/protocol/transport.md "Session sockets").
func DialSession(ctx context.Context, s SessionSocket, opts Options) (*Client, error) {
	opts.Token = "" // the session's own token goes first
	c, err := DialUnix(ctx, s.Path, opts)
	if err != nil {
		return nil, err
	}
	if err := c.Do(ctx, "runtime.auth", map[string]any{"token": s.Token}, nil); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("client: session socket %s: %w", s.Path, err)
	}
	return c, nil
}

// SessionSocketDialer dials a session socket and authenticates with its
// token. With OpenSessionStream (Reconnect) a stream follows its session
// on the session's own socket across daemon restarts: the daemon keeps
// the socket's path and token when it restarts (docs/protocol/transport.md
// "Session sockets across restarts"), so the stream reconnects there,
// re-attaches and resumes from its last sequence.
func SessionSocketDialer(s SessionSocket, opts Options) Dialer {
	return func(ctx context.Context) (*Client, error) { return DialSession(ctx, s, opts) }
}
