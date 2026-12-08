package providers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// HTTPOptions is the transport side of an HTTP adapter.
type HTTPOptions struct {
	// Client sends the requests (netx.Client(0) when nil).
	Client *http.Client
	// HeaderTimeout bounds the wait for the response headers of one
	// attempt (Claude Code's API_TIMEOUT_MS); it does not limit how
	// long a response streams after them. 0 = no limit.
	HeaderTimeout time.Duration
	// IdleTimeout aborts a response body that delivers no bytes for
	// this long (Claude Code's body idle timeout). 0 = never.
	IdleTimeout time.Duration
	// FromEnv, when set, re-resolves the environment-derived values of
	// the provider for a request whose context carries a session
	// environment (netx.WithEnv): a project's settings "env" can change
	// the base URL, key, headers and timeouts of that project's
	// requests. Without a session environment the values given at
	// construction apply.
	FromEnv func(netx.Lookup) (EnvConfig, error) `json:"-"`
}

// EnvConfig is what a provider takes from its environment.
type EnvConfig struct {
	// BaseURL replaces the configured base URL when not empty.
	BaseURL string
	// APIKey replaces the key given at construction.
	APIKey string
	// Header replaces the custom headers given at construction.
	Header http.Header
	// HeaderTimeout and IdleTimeout replace the timeouts.
	HeaderTimeout, IdleTimeout time.Duration
}

// ForContext resolves the options of one request: with a session
// environment in ctx and FromEnv set, the environment's values (env is
// then not nil); otherwise o unchanged. The client is chosen by Send.
func (o HTTPOptions) ForContext(ctx context.Context) (HTTPOptions, *EnvConfig, error) {
	e := netx.EnvFrom(ctx)
	if e == nil || o.FromEnv == nil {
		return o, nil, nil
	}
	ec, err := o.FromEnv(e.Lookup())
	if err != nil {
		return o, nil, err
	}
	o.HeaderTimeout, o.IdleTimeout = ec.HeaderTimeout, ec.IdleTimeout
	return o, &ec, nil
}

// Defaults of the model-request timeouts (Claude Code 2.1.336).
const (
	DefaultHeaderTimeout = 10 * time.Minute
	DefaultIdleTimeout   = 5 * time.Minute
	MinStreamIdle        = 5 * time.Minute
	MaxStreamIdle        = 30 * time.Minute
)

// ResolveTimeouts picks the header and idle timeouts of a provider:
//
//   - header: SXH_API_TIMEOUT or API_TIMEOUT_MS, else the provider's
//     timeout, else network.api_timeout, else 10 minutes (0 = none);
//   - idle: API_FORCE_IDLE_TIMEOUT=0 turns it off; else
//     SXH_STREAM_IDLE_TIMEOUT (a duration, taken as is), else
//     SXH_STREAM_IDLE_TIMEOUT_MS or CLAUDE_STREAM_IDLE_TIMEOUT_MS (raised
//     to 5 minutes, never capped: Claude Code 2.1.337's
//     Math.max(env, 300000)), else network.stream_idle_timeout (capped at
//     30 minutes, as Claude Code caps only the server-provided
//     stream_idle_timeout_ms), else 5 minutes (0 = off).
//
// provider, apiTimeout and idle are nil when not configured.
func ResolveTimeouts(lookup netx.Lookup, provider, apiTimeout, idle *time.Duration) (header, idleOut time.Duration) {
	lookup = netx.Aliased(lookup)
	if d, ok := netx.Duration(lookup, "SXH_API_TIMEOUT"); ok {
		header = d
	} else if d, ok := netx.Millis(lookup, "API_TIMEOUT_MS"); ok {
		header = d
	} else if provider != nil && *provider > 0 {
		header = *provider
	} else if apiTimeout != nil {
		header = *apiTimeout
	} else {
		header = DefaultHeaderTimeout
	}

	idleOut = DefaultIdleTimeout
	if v, ok := lookup("API_FORCE_IDLE_TIMEOUT"); ok && strings.TrimSpace(v) == "0" {
		return header, 0
	}
	if d, ok := netx.Duration(lookup, "SXH_STREAM_IDLE_TIMEOUT"); ok {
		return header, d
	}
	if d, ok := netx.Millis(lookup, "CLAUDE_STREAM_IDLE_TIMEOUT_MS"); ok {
		return header, max(d, MinStreamIdle)
	}
	if idle != nil {
		return header, min(*idle, MaxStreamIdle)
	}
	return header, idleOut
}

// TimeoutError is a header or idle timeout of a model request. It is a
// timeout net.Error and matches context.DeadlineExceeded, so Classify
// makes it a retryable ErrTimeout.
type TimeoutError struct{ Msg string }

func (e *TimeoutError) Error() string   { return e.Msg }
func (e *TimeoutError) Timeout() bool   { return true }
func (e *TimeoutError) Temporary() bool { return true }
func (e *TimeoutError) Is(target error) bool {
	return target == context.DeadlineExceeded
}

// Send performs one model request: it adds a fresh X-Client-Request-Id
// (Claude Code's x-client-request-id, which it logs for server-side
// lookups), bounds the wait for the headers and watches the body for
// idleness. Closing the returned body releases everything.
func (o HTTPOptions) Send(req *http.Request) (*http.Response, error) {
	client := o.Client
	if client == nil {
		// The session's network when the request carries one.
		client = netx.ClientFor(req.Context(), 0)
	}
	if req.Header.Get("X-Client-Request-Id") == "" {
		req.Header.Set("X-Client-Request-Id", newRequestID())
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	req = req.WithContext(ctx)
	var headerTimer *time.Timer
	if o.HeaderTimeout > 0 {
		d := o.HeaderTimeout
		headerTimer = time.AfterFunc(d, func() {
			cancel(&TimeoutError{Msg: fmt.Sprintf("no response headers within %s (raise API_TIMEOUT_MS or the provider's timeout)", d)})
		})
	}
	resp, err := client.Do(req)
	if headerTimer != nil {
		headerTimer.Stop()
	}
	if err != nil {
		cause := context.Cause(ctx)
		cancel(nil)
		var te *TimeoutError
		if errors.As(cause, &te) {
			return nil, te
		}
		return nil, err
	}
	resp.Body = newIdleBody(resp.Body, ctx, cancel, o.IdleTimeout)
	return resp, nil
}

// ClientRequestID returns the X-Client-Request-Id Send set on req.
func ClientRequestID(req *http.Request) string { return req.Header.Get("X-Client-Request-Id") }

func newRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// idleBody cancels the request when no byte arrives for idle.
type idleBody struct {
	rc     io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	idle   time.Duration
	once   sync.Once
	timer  *time.Timer
}

func newIdleBody(rc io.ReadCloser, ctx context.Context, cancel context.CancelCauseFunc, idle time.Duration) *idleBody {
	b := &idleBody{rc: rc, ctx: ctx, cancel: cancel, idle: idle}
	if idle > 0 {
		b.timer = time.AfterFunc(idle, func() {
			cancel(&TimeoutError{Msg: fmt.Sprintf("the response stream sent nothing for %s (stream idle timeout)", idle)})
		})
	}
	return b
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if n > 0 && b.timer != nil {
		b.timer.Reset(b.idle)
	}
	if err != nil && err != io.EOF {
		var te *TimeoutError
		if errors.As(context.Cause(b.ctx), &te) {
			return n, te
		}
	}
	return n, err
}

func (b *idleBody) Close() error {
	var err error
	b.once.Do(func() {
		if b.timer != nil {
			b.timer.Stop()
		}
		err = b.rc.Close()
		b.cancel(nil)
	})
	return err
}
