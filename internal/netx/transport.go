package netx

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/version"
)

// Network is a configured set of outbound settings with the transport
// built from them. It is safe for concurrent use.
type Network struct {
	settings Settings
	base     *http.Transport
	rt       http.RoundTripper
	warnings []string
	// roots is the TLS root pool, filled on the first request
	// (PERF-BOOT-03).
	roots *lazyRoots
}

// New builds the transport for s. Problems that do not stop the network
// from working (an unreadable CA file) are returned by Warnings.
func New(s Settings) *Network {
	tlsCfg, roots, _, tlsWarnings := buildTLS(s)
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	t := &http.Transport{
		Proxy:                 func(r *http.Request) (*url.URL, error) { return s.proxyFunc(r.URL) },
		DialContext:           dialer.DialContext,
		TLSClientConfig:       tlsCfg,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   30 * time.Second,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    s.DisableResponseCompression,
	}
	var rt http.RoundTripper = userAgent{t}
	if s.ProxyAuthHelper != "" && s.Proxy != nil {
		pa := newProxyAuth(s.ProxyAuthHelper, s.ProxyAuthTTL)
		t.GetProxyConnectHeader = pa.connectHeader
		rt = proxyAuthRT{next: rt, pa: pa, settings: s}
	}
	rt = lazyTLS{next: rt, roots: roots}
	n := &Network{settings: s, base: t, rt: rt, roots: roots}
	n.warnings = append(append([]string{}, s.Warnings...), tlsWarnings...)
	return n
}

// Settings returns the settings the network was built from.
func (n *Network) Settings() Settings { return n.settings }

// Warnings lists the configuration problems met while building, and the
// system certificate store's once it was read (on the first request).
func (n *Network) Warnings() []string {
	out := append([]string(nil), n.warnings...)
	if n.roots != nil {
		if _, w := n.roots.state(); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// lazyTLS fills the root pool before the first request goes out.
type lazyTLS struct {
	next  http.RoundTripper
	roots *lazyRoots
}

func (l lazyTLS) RoundTrip(r *http.Request) (*http.Response, error) {
	l.roots.load()
	return l.next.RoundTrip(r)
}

// Transport is the shared round tripper: proxy, TLS, keep-alive pool and
// the sxh User-Agent.
func (n *Network) Transport() http.RoundTripper { return n.rt }

// HTTPTransport is the underlying *http.Transport (for callers that need
// to clone it). Its root pool is filled first: the caller may use the TLS
// configuration directly.
func (n *Network) HTTPTransport() *http.Transport {
	n.roots.load()
	return n.base
}

// Client returns a client on the shared transport. timeout bounds a
// whole exchange, body included (0 = none); callers that stream use
// contexts instead.
func (n *Network) Client(timeout time.Duration) *http.Client {
	return &http.Client{Transport: n.rt, Timeout: timeout}
}

// ProxyFor returns the proxy a request to u goes through, or nil.
func (n *Network) ProxyFor(u *url.URL) *url.URL { return n.settings.ProxyFor(u) }

// LogWarnings writes the configuration warnings and a summary line.
func (n *Network) LogWarnings(logger *slog.Logger) {
	if logger == nil {
		return
	}
	if n.roots != nil {
		// The system store is read on the first request: its warning is
		// logged then (or now, when that already happened).
		n.roots.mu.Lock()
		if n.roots.loaded {
			if w := n.roots.warning; w != "" {
				logger.Warn("network: " + w)
			}
		} else {
			n.roots.onWarning = func(w string) { logger.Warn("network: " + w) }
		}
		n.roots.mu.Unlock()
	}
	for _, w := range n.warnings {
		logger.Warn("network: " + w)
	}
	s := n.settings
	attrs := []any{}
	if s.Proxy != nil {
		attrs = append(attrs, "proxy", Redact(s.Proxy), "proxy_source", s.ProxySource)
	}
	if s.NoProxy != "" {
		attrs = append(attrs, "no_proxy", s.NoProxy)
	}
	if s.ExtraCACerts != "" {
		attrs = append(attrs, "extra_ca_certs", s.ExtraCACerts)
	}
	if s.ClientCert != "" && s.ClientKey != "" {
		attrs = append(attrs, "client_cert", s.ClientCert)
	}
	if len(attrs) > 0 {
		logger.Info("network: outbound configuration", attrs...)
	}
}

// UserAgent is the User-Agent of sxh's own requests, shaped like Claude
// Code's "claude-cli/<version> (external, cli)".
func UserAgent() string { return "sxh/" + version.String() + " (external, daemon)" }

type userAgent struct{ next http.RoundTripper }

func (u userAgent) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") == "" {
		r = r.Clone(r.Context())
		r.Header.Set("User-Agent", UserAgent())
	}
	return u.next.RoundTrip(r)
}

var (
	defaultOnce sync.Once
	current     atomic.Pointer[Network]
)

// Configure installs n as the process's network (the daemon calls it at
// start-up, after reading its configuration).
func Configure(n *Network) {
	defaultOnce.Do(func() {})
	current.Store(n)
}

// Default returns the configured network, or one built from the
// environment alone when Configure was not called (tools, tests). An
// unusable proxy variable then means direct connections.
func Default() *Network {
	defaultOnce.Do(func() {
		s, err := FromEnv(nil, Config{})
		if err != nil {
			s = Settings{Warnings: []string{err.Error() + "; connecting directly"}}
		}
		current.Store(New(s))
	})
	return current.Load()
}

// Client is Default().Client(timeout).
func Client(timeout time.Duration) *http.Client { return Default().Client(timeout) }

// DialVia opens a TCP tunnel to addr ("host:port") through the HTTP proxy
// u with CONNECT, sending the URL's credentials as Basic proxy
// authorization. An https:// proxy is reached over TLS.
func (n *Network) DialVia(ctx context.Context, u *url.URL, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	paddr := u.Host
	if u.Port() == "" {
		paddr = net.JoinHostPort(u.Hostname(), defaultPort(u.Scheme))
	}
	conn, err := d.DialContext(ctx, "tcp", paddr)
	if err != nil {
		return nil, fmt.Errorf("proxy %s: %w", Redact(u), err)
	}
	if u.Scheme == "https" {
		n.roots.load()
		cfg := n.base.TLSClientConfig.Clone()
		cfg.ServerName = u.Hostname()
		tc := tls.Client(conn, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("proxy %s: %w", Redact(u), err)
		}
		conn = tc
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	req := "CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n"
	if u.User != nil {
		pass, _ := u.User.Password()
		req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+pass)) + "\r\n"
	}
	req += "User-Agent: " + UserAgent() + "\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s: %w", Redact(u), err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s refused CONNECT %s: %s", Redact(u), addr, strings.TrimSpace(resp.Status))
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
