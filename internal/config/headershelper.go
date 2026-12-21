package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
)

// A provider's customHeadersHelper: a shell command that prints a JSON
// object of HTTP headers to add to the provider's model requests, as
// Claude Code 2.1.341's customHeadersHelper setting. Its headers replace
// the provider's custom headers of the same name (Claude Code: they
// override ANTHROPIC_CUSTOM_HEADERS). The command runs when the headers
// are first needed and again in the background after
// CLAUDE_CODE_CUSTOM_HEADERS_HELPER_TTL_MS (SXH_ name too), default 5
// minutes; a failed background run keeps the previous headers, and after
// any other failed run requests are sent without them. A 401 or 403
// answer runs it again at once. It may not set Authorization, Host,
// x-api-key, If-* or anthropic-* headers. The helper only adds headers to
// the requests of a provider that is configured anyway: it never makes
// sxh talk to Anthropic by itself (the top-level apiKeyHelper can make
// Anthropic the default provider; this setting cannot).

const (
	defaultHeadersHelperTTL = 5 * time.Minute
	// EnvHeadersHelperTTL is Claude Code's variable for the time to
	// live, in milliseconds.
	EnvHeadersHelperTTL = "CLAUDE_CODE_CUSTOM_HEADERS_HELPER_TTL_MS"
	// HeadersHelperFailed starts the error of a run whose output cannot
	// be used.
	HeadersHelperFailed = "customHeadersHelper failed: "
	// HeadersHelperNoRedirect is the error of a redirect answer to a
	// request that carries the helper's headers.
	HeadersHelperNoRedirect = "Redirects are not followed with customHeadersHelper set"
)

type helperHeaders struct {
	mu         sync.Mutex
	header     http.Header
	ok         bool
	at         time.Time
	refreshing bool
	epoch      uint64 // ResetHelperCaches
}

var (
	headersMu      sync.Mutex
	headersHelpers = map[string]*helperHeaders{}
	// headersRun is replaced in tests.
	headersRun = runHeadersHelper
)

// headerForbidden reports a header the helper may not set.
func headerForbidden(name string) bool {
	l := strings.ToLower(name)
	return l == "authorization" || l == "host" || l == "x-api-key" || strings.HasPrefix(l, "if-") || strings.HasPrefix(l, "anthropic-")
}

// ParseHelperHeaders reads the helper's output: a JSON object of string
// values, each a valid header name and value the helper may set.
func ParseHelperHeaders(out []byte) (http.Header, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(out), &raw); err != nil || raw == nil {
		return nil, errors.New(HeadersHelperFailed + "it did not return a JSON object with string key-value pairs")
	}
	h := http.Header{}
	for k, v := range raw {
		var s string
		if json.Unmarshal(v, &s) != nil {
			return nil, fmt.Errorf("%sit returned a non-string value for key %q", HeadersHelperFailed, k)
		}
		if headerForbidden(k) {
			return nil, errors.New(HeadersHelperFailed + "it can't set Authorization, Host, x-api-key, If-* or anthropic-* headers")
		}
		if checkHeaderName(k) != nil || checkHeaderValue(k, s) != nil {
			return nil, errors.New(HeadersHelperFailed + "it printed an invalid HTTP header name or value")
		}
		h.Set(k, s)
	}
	return h, nil
}

func runHeadersHelper(ctx context.Context, command string) (http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, keyHelperTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New(HeadersHelperFailed + "timed out")
		}
		// Standard output may hold a credential: only standard error is
		// reported.
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 500 {
			msg = msg[:500]
		}
		code := -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		return nil, fmt.Errorf("%sexited %d: %s", HeadersHelperFailed, code, msg)
	}
	return ParseHelperHeaders(out.Bytes())
}

// headersHelperTTL is the time the helper's headers are kept.
func headersHelperTTL() time.Duration {
	if v := envx.Get(EnvHeadersHelperTTL); v != "" {
		if ms, err := strconv.ParseFloat(v, 64); err == nil && ms >= 0 {
			return time.Duration(ms * float64(time.Millisecond))
		}
	}
	return defaultHeadersHelperTTL
}

// HelperHeaders returns the headers printed by the provider's
// customHeadersHelper (nil, nil without one). refresh runs the command
// now (the endpoint answered 401 or 403). An error means the request
// goes without the helper's headers.
func (p ProviderConfig) HelperHeaders(ctx context.Context, refresh bool) (http.Header, error) {
	if p.CustomHeadersHelper == "" {
		return nil, nil
	}
	headersMu.Lock()
	h := headersHelpers[p.CustomHeadersHelper]
	if h == nil {
		h = &helperHeaders{}
		headersHelpers[p.CustomHeadersHelper] = h
	}
	headersMu.Unlock()
	h.mu.Lock()
	now := helperClock()
	if !refresh && h.ok {
		if now.Sub(h.at) >= headersHelperTTL() && !h.refreshing {
			// Stale: serve them and run the command in the background; a
			// failed background run keeps them.
			h.refreshing = true
			command, epoch := p.CustomHeadersHelper, h.epoch
			go func() {
				hdr, err := headersRun(context.WithoutCancel(ctx), command)
				h.mu.Lock()
				if h.epoch == epoch {
					if err == nil {
						h.header = hdr
					}
					h.at, h.refreshing = helperClock(), false
				}
				h.mu.Unlock()
			}()
		}
		out := h.header.Clone()
		h.mu.Unlock()
		return out, nil
	}
	defer h.mu.Unlock()
	hdr, err := headersRun(ctx, p.CustomHeadersHelper)
	if err != nil {
		h.header, h.ok = nil, false
		return nil, err
	}
	h.header, h.ok, h.at = hdr, true, now
	return hdr.Clone(), nil
}
