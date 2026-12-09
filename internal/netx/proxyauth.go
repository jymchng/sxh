package netx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// The proxy auth helper (Claude Code's proxyAuthHelper setting, with
// CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER and
// CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS). Best guess
// (docs/differences-from-cc.md): the bundle gives the setting ("Shell
// command that outputs a Proxy-Authorization header value"), the two
// variables and the failure texts. The command runs with sh -c; its
// trimmed stdout is the Proxy-Authorization value of every CONNECT to
// the proxy and of every plain-HTTP request through it, kept for the
// TTL (default 5 minutes, as apiKeyHelper's).

// Proxy auth helper variables (envx aliases SXH_...).
const (
	EnvEnableProxyAuthHelper = "CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER"
	EnvProxyAuthHelperTTL    = "CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS"
	DefaultProxyAuthTTL      = 5 * time.Minute
	proxyAuthTimeout         = 30 * time.Second
	proxyAuthMaxValue        = 16 << 10
)

type proxyAuth struct {
	command string
	ttl     time.Duration
	run     func(ctx context.Context, command string) (string, error)

	mu     sync.Mutex
	value  string
	expiry time.Time
	warned bool
}

func newProxyAuth(command string, ttl time.Duration) *proxyAuth {
	return &proxyAuth{command: command, ttl: ttl, run: runProxyAuthHelper}
}

// runProxyAuthHelper runs the command and checks its value.
func runProxyAuthHelper(ctx context.Context, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, proxyAuthTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("proxyAuthHelper did not finish within %d s, so requests through the proxy go without its Proxy-Authorization header. If the helper starts a background process, send that process's output elsewhere (for example, `cmd > /dev/null 2>&1 &`).", int(proxyAuthTimeout.Seconds()))
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("exited with code %d", ee.ExitCode())
		}
		return "", err
	}
	v := strings.TrimSpace(string(out))
	switch {
	case v == "":
		return "", errors.New("proxy authorization source returned an empty value")
	case len(v) > proxyAuthMaxValue:
		return "", fmt.Errorf("proxy authorization value exceeds %d bytes", proxyAuthMaxValue)
	case strings.ContainsAny(v, "\r\n\x00"):
		return "", errors.New("proxy authorization value must be a single header line (control characters such as CR/LF are not allowed)")
	}
	return v, nil
}

// header returns the current value, running the helper when the kept
// one expired. A failure is logged once until the helper works again,
// and the request goes without the header.
func (p *proxyAuth) header(ctx context.Context) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.value != "" && time.Now().Before(p.expiry) {
		return p.value
	}
	v, err := p.run(context.WithoutCancel(ctx), p.command)
	if err != nil {
		if !p.warned {
			slog.Warn("proxyAuthHelper could not be run: " + err.Error() + ". Requests through the proxy may go without a Proxy-Authorization header until it runs.")
			p.warned = true
		}
		return ""
	}
	p.value, p.expiry, p.warned = v, time.Now().Add(p.ttl), false
	return v
}

func (p *proxyAuth) connectHeader(ctx context.Context, _ *url.URL, _ string) (http.Header, error) {
	h := http.Header{}
	if v := p.header(ctx); v != "" {
		h.Set("Proxy-Authorization", v)
	}
	return h, nil
}

// proxyAuthRT adds the value to plain-HTTP requests that go through the
// proxy (HTTPS requests get it on the CONNECT).
type proxyAuthRT struct {
	next     http.RoundTripper
	pa       *proxyAuth
	settings Settings
}

func (r proxyAuthRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme == "http" && req.Header.Get("Proxy-Authorization") == "" && r.settings.ProxyFor(req.URL) != nil {
		if v := r.pa.header(req.Context()); v != "" {
			req = req.Clone(req.Context())
			req.Header.Set("Proxy-Authorization", v)
		}
	}
	return r.next.RoundTrip(req)
}
