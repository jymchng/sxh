package daemonlink

import (
	"context"
	"fmt"
)

// GlobalFeed is implemented by links that open sxhd's global lifecycle
// feed (events.subscribe_all, GateGlobalEvents). The feed is a change
// signal, not state: a reader re-reads session.overview when it fires
// (docs/protocol/agents.md §3.6).
type GlobalFeed interface {
	// SubscribeAll opens the feed. The channel carries the session id of
	// each lifecycle event (dropping some when the reader is slow: the
	// next read of the overview covers them) and is closed when the feed
	// ends: overflow, a lost connection or ctx done.
	SubscribeAll(ctx context.Context) (<-chan string, error)
}

var _ GlobalFeed = (*Client)(nil)

// SubscribeAll implements GlobalFeed over the SDK's GlobalStream.
func (l *Client) SubscribeAll(ctx context.Context) (<-chan string, error) {
	c, err := l.await(ctx, l.conn)
	if err != nil {
		return nil, err
	}
	rctx, cancel := context.WithTimeout(ctx, l.opts.RPCTimeout)
	g, err := c.SubscribeAll(rctx, nil, 0)
	cancel()
	if err != nil {
		return nil, translate("events.subscribe_all", err)
	}
	out := make(chan string, 64)
	go func() {
		defer close(out)
		for {
			env, ok := g.Next(ctx)
			if !ok {
				if ctx.Err() != nil {
					g.Close() // events.unsubscribe_all
				}
				return
			}
			select {
			case out <- env.SessionID:
			default: // a refresh is already pending
			}
		}
	}()
	return out, nil
}

// SubscribeAll implements GlobalFeed for tests: it returns Global, or an
// error when Global is nil.
func (f *FakeLink) SubscribeAll(ctx context.Context) (<-chan string, error) {
	if err := f.record("events.subscribe_all"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	ch := f.Global
	f.mu.Unlock()
	if ch == nil {
		return nil, fmt.Errorf("events.subscribe_all: no feed in this test")
	}
	return ch, nil
}
