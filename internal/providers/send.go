package providers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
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
	// HeaderHelper, when set, supplies headers added to every request
	// SendWithKey sends (a provider's customHeadersHelper); refresh asks
	// for new ones after a 401 or 403 answer.
	HeaderHelper func(ctx context.Context, refresh bool) (http.Header, error) `json:"-"`
	// BearerHelper, when set, is the provider's apiKeyHelper: its key
	// goes in an "Authorization: Bearer" header of every request
	// SendWithKey sends, beside the key header, as Claude Code 2.1.358
	// sends it (live: with ANTHROPIC_API_KEY set too, x-api-key carries
	// the variable's key and Authorization the helper's; after a failed
	// helper the header is "Bearer" alone).
	BearerHelper func(ctx context.Context, refresh bool) (string, error) `json:"-"`
	// KeyEnv names the variable of the key given to SendWithKey as
	// static ("" when not known).
	KeyEnv string `json:"-"`
}

// EnvConfig is what a provider takes from its environment.
type EnvConfig struct {
	// BaseURL replaces the configured base URL when not empty.
	BaseURL string
	// APIKey replaces the key given at construction.
	APIKey string
	// APIKeyEnv names the variable APIKey comes from (the messages
	// about an invalid key name it).
	APIKeyEnv string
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
	o.KeyEnv = ec.APIKeyEnv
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

// Watchdogs are the first-byte and stream watchdogs of a model request
// (best guess, docs/differences-from-cc.md: the bundle names the
// variables and says "raise API_TIMEOUT_MS or
// CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS to wait longer", "A proxy or
// gateway that buffers streaming responses can cause this · set
// CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS to change the first wait").
type Watchdogs struct {
	// FirstByte bounds the wait for the response headers of an attempt
	// when it is shorter than the header timeout
	// (CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS; 0 = the header timeout
	// alone). The attempt then fails as a timeout and is retried.
	FirstByte time.Duration
	// Slow is how long an attempt waits for headers before the daemon
	// logs that the response is slow (CLAUDE_SLOW_FIRST_BYTE_MS; 0 =
	// never).
	Slow time.Duration
	// Byte: the idle timeout counts bytes, as it always did
	// (CLAUDE_ENABLE_BYTE_WATCHDOG; on unless set to 0 or false).
	Byte bool
	// Stream: a streamed response must also deliver an event other than
	// a ping within the idle timeout (CLAUDE_ENABLE_STREAM_WATCHDOG; off
	// unless set to 1 or true), so keep-alive pings alone do not hold a
	// stalled stream open.
	Stream bool
}

// Watchdog variables (envx aliases SXH_...).
const (
	EnvFirstByteTimeout = "CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS"
	EnvSlowFirstByte    = "CLAUDE_SLOW_FIRST_BYTE_MS"
	EnvStreamWatchdog   = "CLAUDE_ENABLE_STREAM_WATCHDOG"
	EnvByteWatchdog     = "CLAUDE_ENABLE_BYTE_WATCHDOG"
)

// ResolveWatchdogs reads the watchdog variables.
func ResolveWatchdogs(lookup netx.Lookup) Watchdogs {
	lookup = netx.Aliased(lookup)
	w := Watchdogs{Byte: true}
	if d, ok := netx.Millis(lookup, EnvFirstByteTimeout); ok && d > 0 {
		w.FirstByte = d
	}
	if d, ok := netx.Millis(lookup, EnvSlowFirstByte); ok && d > 0 {
		w.Slow = d
	}
	switch v, _ := lookup(EnvByteWatchdog); strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "no", "off":
		w.Byte = false
	}
	switch v, _ := lookup(EnvStreamWatchdog); strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		w.Stream = true
	}
	return w
}

// TimeoutError is a header or idle timeout of a model request. It is a
// timeout net.Error and matches context.DeadlineExceeded, so Classify
// makes it a retryable ErrTimeout.
type TimeoutError struct {
	Msg string
	// Kind says which timeout fired; Limit is its length, and
	// Configured whether a variable set it (API_TIMEOUT_MS for the
	// header timeout, CLAUDE_STREAM_IDLE_TIMEOUT_MS for the idle one).
	Kind       TimeoutKind
	Limit      time.Duration
	Configured bool
	// HeaderOff: API_TIMEOUT_MS=0 turned the header timeout off.
	HeaderOff bool
}

// TimeoutKind names the timeout that fired.
type TimeoutKind string

// Timeouts of a model request.
const (
	TimeoutHeader    TimeoutKind = "header"     // API_TIMEOUT_MS
	TimeoutFirstByte TimeoutKind = "first_byte" // CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS
	TimeoutIdle      TimeoutKind = "idle"       // the stream's idle timeout or watchdog
)

func (e *TimeoutError) Error() string   { return e.Msg }
func (e *TimeoutError) Timeout() bool   { return true }
func (e *TimeoutError) Temporary() bool { return true }
func (e *TimeoutError) Is(target error) bool {
	return target == context.DeadlineExceeded
}

// Send performs one model request: it adds a fresh X-Client-Request-Id
// (Claude Code's x-client-request-id, which it logs for server-side
// lookups) and the session id headers (sessionid.go), bounds the wait
// for the headers and watches the body for idleness. Closing the
// returned body releases everything.
func (o HTTPOptions) Send(req *http.Request) (*http.Response, error) {
	client := o.Client
	if client == nil {
		// The session's network when the request carries one.
		client = netx.ClientFor(req.Context(), 0)
	}
	if req.Header.Get("X-Client-Request-Id") == "" {
		req.Header.Set("X-Client-Request-Id", newRequestID())
	}
	setSessionHeaders(req)
	lookup := netx.Aliased(netx.LookupFor(req.Context()))
	w := ResolveWatchdogs(lookup)
	_, headerSet := netx.Millis(lookup, "API_TIMEOUT_MS")
	if !headerSet {
		_, headerSet = netx.Duration(lookup, "SXH_API_TIMEOUT")
	}
	_, idleSet := netx.Millis(lookup, "CLAUDE_STREAM_IDLE_TIMEOUT_MS")
	headerOff := false
	if v, ok := lookup("API_TIMEOUT_MS"); ok && strings.TrimSpace(v) == "0" {
		headerOff = true
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	req = req.WithContext(ctx)
	var headerTimer, slowTimer *time.Timer
	headerWait, waitIsIdle := FirstResponseWait(o, req.URL, headerSet)
	if d := headerWait; w.FirstByte > 0 && (d == 0 || w.FirstByte < d) {
		d := w.FirstByte
		headerTimer = time.AfterFunc(d, func() {
			cancel(&TimeoutError{Msg: fmt.Sprintf("no response headers within %s (CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS). A proxy or gateway that buffers streaming responses can cause this · raise API_TIMEOUT_MS or CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS to wait longer", d),
				Kind: TimeoutFirstByte, Limit: d, Configured: true})
		})
	} else if d > 0 && waitIsIdle {
		headerTimer = time.AfterFunc(d, func() {
			cancel(&TimeoutError{Msg: fmt.Sprintf("no response headers within %s (raise CLAUDE_STREAM_IDLE_TIMEOUT_MS to wait longer)", d),
				Kind: TimeoutHeader, Limit: d, Configured: idleSet})
		})
	} else if d > 0 {
		headerTimer = time.AfterFunc(d, func() {
			cancel(&TimeoutError{Msg: fmt.Sprintf("no response headers within %s (raise API_TIMEOUT_MS or the provider's timeout)", d),
				Kind: TimeoutHeader, Limit: d, Configured: headerSet})
		})
	}
	if w.Slow > 0 {
		host := req.URL.Host
		slowTimer = time.AfterFunc(w.Slow, func() {
			slog.Warn("Waiting for API response: no response headers yet (CLAUDE_SLOW_FIRST_BYTE_MS)", "after", w.Slow, "host", host)
		})
	}
	resp, err := client.Do(req)
	if headerTimer != nil {
		headerTimer.Stop()
	}
	if slowTimer != nil {
		slowTimer.Stop()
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
	idle, stream := o.IdleTimeout, time.Duration(0)
	if w.Stream && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		stream = idle
	}
	if !w.Byte {
		idle = 0
	}
	ib := newIdleBody(resp.Body, ctx, cancel, idle)
	ib.configured, ib.headerOff = idleSet, headerOff
	ib.arm()
	resp.Body = ib
	if stream > 0 {
		resp.Body = newStreamWatch(ib, stream)
	}
	return resp, nil
}

// FirstResponseWait is how long an attempt waits for its response
// headers. On a custom base URL (any host but api.anthropic.com: a
// gateway, a proxy or another provider) the wait ends with the stream
// idle timeout, 5 minutes unless CLAUDE_STREAM_IDLE_TIMEOUT_MS raises it,
// when no timeout of its own was configured (Claude Code 2.1.347:
// "Changed the wait for a first response on custom base URLs, gateways,
// Bedrock, Vertex and Foundry to end at 5 minutes instead of 5 to 6. To
// wait longer, raise CLAUDE_STREAM_IDLE_TIMEOUT_MS"). An explicit
// API_TIMEOUT_MS, provider timeout or network.api_timeout keeps its
// value, as does the first-party API. idle reports that the wait is the
// idle timeout. headerSet: API_TIMEOUT_MS or SXH_API_TIMEOUT is set.
func FirstResponseWait(o HTTPOptions, u *url.URL, headerSet bool) (wait time.Duration, idle bool) {
	wait = o.HeaderTimeout
	if headerSet || wait != DefaultHeaderTimeout || o.IdleTimeout <= 0 || u == nil {
		return wait, false
	}
	if strings.EqualFold(u.Hostname(), "api.anthropic.com") {
		return wait, false
	}
	return o.IdleTimeout, true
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
	// configured: CLAUDE_STREAM_IDLE_TIMEOUT_MS set the idle time;
	// headerOff: API_TIMEOUT_MS=0 (both word the timeout's message).
	configured, headerOff bool
}

func newIdleBody(rc io.ReadCloser, ctx context.Context, cancel context.CancelCauseFunc, idle time.Duration) *idleBody {
	return &idleBody{rc: rc, ctx: ctx, cancel: cancel, idle: idle}
}

// arm starts the idle timer.
func (b *idleBody) arm() {
	if b.idle > 0 {
		idle := b.idle
		b.timer = time.AfterFunc(idle, func() {
			b.cancel(b.timeout(fmt.Sprintf("the response stream sent nothing for %s (stream idle timeout)", idle), idle))
		})
	}
}

// timeout is the error of an idle stream.
func (b *idleBody) timeout(msg string, limit time.Duration) *TimeoutError {
	return &TimeoutError{Msg: msg, Kind: TimeoutIdle, Limit: limit, Configured: b.configured, HeaderOff: b.headerOff}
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

// streamWatch cancels a streamed response that delivers no event other
// than a ping for the idle time (CLAUDE_ENABLE_STREAM_WATCHDOG). It
// looks at the start of each "data:" line.
type streamWatch struct {
	*idleBody
	idle  time.Duration
	timer *time.Timer
	line  []byte // start of the current line (at most 64 bytes)
}

func newStreamWatch(b *idleBody, idle time.Duration) *streamWatch {
	w := &streamWatch{idleBody: b, idle: idle}
	w.timer = time.AfterFunc(idle, func() {
		b.cancel(b.timeout(fmt.Sprintf("the response stream sent no event for %s (stream watchdog)", idle), idle))
	})
	return w
}

func (w *streamWatch) Read(p []byte) (int, error) {
	n, err := w.idleBody.Read(p)
	for _, c := range p[:n] {
		if c == '\n' {
			w.endLine()
			continue
		}
		if len(w.line) < 64 {
			w.line = append(w.line, c)
		}
	}
	return n, err
}

func (w *streamWatch) endLine() {
	l := strings.TrimSpace(string(w.line))
	w.line = w.line[:0]
	if !strings.HasPrefix(l, "data:") {
		return
	}
	if d := strings.ReplaceAll(strings.TrimPrefix(l, "data:"), " ", ""); strings.Contains(d, `"type":"ping"`) {
		return
	}
	w.timer.Reset(w.idle)
}

func (w *streamWatch) Close() error {
	w.timer.Stop()
	return w.idleBody.Close()
}
