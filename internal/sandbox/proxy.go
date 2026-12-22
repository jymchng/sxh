package sandbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// Domain patterns ("sandbox.network.allowed_domains"): a host name
// ("github.com"), a wildcard for its subdomains ("*.npmjs.org", which
// does not match npmjs.org itself), an IP literal or "localhost", each
// with an optional ":port" that restricts the entry to that port.

// ValidDomain checks one pattern. A bare "*" is accepted only where deny
// is set (deny everything); allowing every host would be no filter.
func ValidDomain(pattern string, deny bool) error {
	host, port := splitPattern(pattern)
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("%q: %s is not a port", pattern, port)
		}
	}
	switch {
	case host == "":
		return fmt.Errorf("%q: empty host", pattern)
	case host == "*":
		if !deny {
			return fmt.Errorf("%q: a bare * is not accepted in an allow list", pattern)
		}
		return nil
	case strings.ContainsAny(host, "/ \t@") || strings.Contains(host, "://"):
		return fmt.Errorf("%q: give a host name, not a URL", pattern)
	}
	rest := strings.TrimPrefix(host, "*.")
	if strings.Contains(rest, "*") && !deny {
		return fmt.Errorf("%q: a wildcard is only accepted as a leading \"*.\"", pattern)
	}
	if rest == "" || strings.HasPrefix(rest, ".") || strings.HasSuffix(rest, ".") {
		return fmt.Errorf("%q: not a host name", pattern)
	}
	return nil
}

// splitPattern separates an optional ":port" from a pattern. IPv6
// literals are written in brackets when they carry a port.
func splitPattern(pattern string) (host, port string) {
	p := strings.ToLower(strings.TrimSpace(pattern))
	if strings.HasPrefix(p, "[") {
		if h, pt, err := net.SplitHostPort(p); err == nil {
			return h, pt
		}
		return strings.Trim(p, "[]"), ""
	}
	if strings.Count(p, ":") == 1 {
		i := strings.IndexByte(p, ':')
		return p[:i], p[i+1:]
	}
	return p, ""
}

// MatchDomain reports whether pattern covers host:port.
func MatchDomain(pattern, host string, port int) bool {
	ph, pp := splitPattern(pattern)
	if pp != "" && pp != strconv.Itoa(port) {
		return false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	switch {
	case ph == "*":
		return true
	case strings.HasPrefix(ph, "*."):
		if strings.Contains(ph[2:], "*") {
			break
		}
		return strings.HasSuffix(host, ph[1:]) && len(host) > len(ph)-1
	}
	if strings.Contains(ph, "*") {
		// Only a deny or ask entry has one elsewhere (ValidDomain).
		ok, _ := path.Match(ph, host)
		return ok
	}
	return host == ph
}

func matchAny(patterns []string, host string, port int) string {
	for _, p := range patterns {
		if MatchDomain(p, host, port) {
			return p
		}
	}
	return ""
}

// Blocked is one connection the proxy refused.
type Blocked struct {
	Host   string    `json:"host"`
	Port   int       `json:"port"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	Count  int       `json:"count"`
	// denied: a denied entry matched (else no allowed entry did).
	denied bool
	// why is the reason as Claude Code's violation line gives it ("host
	// is not on the allow list", "user denied").
	why string
}

// AskFunc decides a host that no list entry decides: the user is asked,
// or the session's permission mode answers (Claude Code's sandbox ask
// callback). reason says why a refusal was given ("" = "user denied");
// it ends up in the violation line.
type AskFunc func(ctx context.Context, host string, port int) (allow bool, reason string)

// Reasons of a refusal, as Claude Code 2.1.337's sandbox proxy writes
// them in "deny network-outbound host:port (reason)".
const (
	WhyDenyList     = "host is on the deny list"
	WhyNotAllowed   = "host is not on the allow list"
	WhyUserDenied   = "user denied"
	WhyPromptFailed = "permission prompt failed"
	// WhyAskedAfterTurn is Claude Code 2.1.353's reason for a host off
	// the lists that the user is asked about once the turn ends (live:
	// the stub's requests of captures cc-2.1.353/sandbox-site-prompt,
	// D353-100; 2.1.351/352 ended "Don't retry it outside the sandbox
	// or look for another way. Go on with what doesn't need it, or end
	// your turn").
	WhyAskedAfterTurn = "Not on the network sandbox's allowlist. The user is asked once your turn ends, and you're told if they allow it. Don't retry it outside the sandbox, look for another way or suggest they run it. Go on with what doesn't need it. If you need it, end with one line telling them to allow it on the sandbox prompt. A message after your turn closes that, and a rerun asks again"
)

// Rules supplies the current allow and deny lists.
type Rules func() (allowed, denied []string)

// Proxy is the daemon's filtering proxy for sandboxed commands. It
// serves CONNECT (HTTPS and anything else tunnelled), plain HTTP
// requests and SOCKS5 (socks.go) on one listener, and lets a connection
// through only when its host matches an allowed pattern and no denied
// one. It never reads request bodies or tunnelled bytes.
//
// When the daemon itself goes through a corporate proxy (HTTPS_PROXY,
// network.proxy; see internal/netx), allowed connections are tunnelled
// through it, as Claude Code's sandbox proxy does; NO_PROXY decides
// which destinations go direct. The local-address check is then left to
// the upstream proxy, which resolves the name.
type Proxy struct {
	rules    Rules
	askFirst func() (first, granted []string)
	// upstream returns the corporate proxy for a destination (nil =
	// direct). It defaults to the daemon's network (netx.Default).
	upstream func(*url.URL) *url.URL

	// ask decides hosts off the lists (nil: they are refused);
	// onViolation hears every refusal's violation line; runHosts are
	// the entries one run may reach beyond the allow list.
	ask         AskFunc
	onViolation func(line, run string)
	runHosts    func(run string) []string

	mu      sync.Mutex
	blocked []Blocked
	asking  map[string]*askCall
	servers []*http.Server
	client  *http.Client
	via     *http.Client
	dialer  *net.Dialer
}

// maxBlocked bounds the list of refused hosts kept for sandbox.status.
const maxBlocked = 50

// NewProxy returns a proxy reading its lists from rules on every request.
func NewProxy(rules Rules) *Proxy {
	p := &Proxy{rules: rules}
	p.dialer = &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	p.client = &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           p.dial,
			ResponseHeaderTimeout: 2 * time.Minute,
			// Every request is checked and dialled on its own: a pooled
			// connection must not outlive the rule that let it through.
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	// Plain HTTP through the upstream proxy: the proxy dials, so no
	// local-address check applies to the connection sxh makes.
	p.via = &http.Client{
		Transport: &http.Transport{
			Proxy:                 func(r *http.Request) (*url.URL, error) { return p.upstreamFor(r.URL), nil },
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:       netx.Default().HTTPTransport().TLSClientConfig,
			ResponseHeaderTimeout: 2 * time.Minute,
			DisableKeepAlives:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	p.upstream = func(u *url.URL) *url.URL { return netx.Default().ProxyFor(u) }
	return p
}

// SetAsk makes the proxy ask about a host that no allowed and no denied
// entry matches, instead of refusing it. Set it before the proxy
// listens.
func (p *Proxy) SetAsk(f AskFunc) { p.ask = f }

// OnViolation registers a listener of the violation lines ("deny
// network-outbound host:port (reason)") and of the run each belongs to
// ("" when unknown, see OpenRun). Set it before the proxy listens.
func (p *Proxy) OnViolation(f func(line, run string)) { p.onViolation = f }

// SetRunHosts gives the entries that one run may reach beyond the allow
// list. Set it before the proxy listens.
func (p *Proxy) SetRunHosts(f func(run string) []string) { p.runHosts = f }

type runKey struct{}

// RunOf is the run whose connection ctx belongs to ("" when unknown).
func RunOf(ctx context.Context) string {
	run, _ := ctx.Value(runKey{}).(string)
	return run
}

// OpenRun gives one command its own entrance to the proxy, so that what
// it asks for is told from what another command running at the same time
// asks for: a Unix socket at path, or a loopback port when path is "".
// shut closes the entrance; tunnels already open stay.
func (p *Proxy) OpenRun(run, path string) (port int, shut func(), err error) {
	var ln net.Listener
	if path != "" {
		_ = os.Remove(path)
		if ln, err = net.Listen("unix", path); err == nil {
			_ = os.Chmod(path, 0o600)
		}
	} else if ln, err = net.Listen("tcp", "127.0.0.1:0"); err == nil {
		port = ln.Addr().(*net.TCPAddr).Port
	}
	if err != nil {
		return 0, nil, err
	}
	srv := p.serve(ln, run)
	return port, func() {
		p.mu.Lock()
		p.servers = slices.DeleteFunc(p.servers, func(s *http.Server) bool { return s == srv })
		p.mu.Unlock()
		_ = srv.Close()
	}, nil
}

// askCall is one question in flight; connections to the same host wait
// for its answer (Claude Code asks once per host).
type askCall struct {
	done   chan struct{}
	allow  bool
	reason string
}

// askHost asks about host once, however many connections wait.
func (p *Proxy) askHost(ctx context.Context, host string, port int) (bool, string) {
	p.mu.Lock()
	if c := p.asking[host]; c != nil {
		p.mu.Unlock()
		select {
		case <-c.done:
			return c.allow, c.reason
		case <-ctx.Done():
			return false, WhyPromptFailed
		}
	}
	c := &askCall{done: make(chan struct{})}
	if p.asking == nil {
		p.asking = map[string]*askCall{}
	}
	p.asking[host] = c
	p.mu.Unlock()
	func() {
		defer func() {
			if recover() != nil {
				c.allow, c.reason = false, WhyPromptFailed
			}
		}()
		c.allow, c.reason = p.ask(ctx, host, port)
	}()
	if !c.allow && c.reason == "" {
		c.reason = WhyUserDenied
	}
	p.mu.Lock()
	delete(p.asking, host)
	p.mu.Unlock()
	close(c.done)
	return c.allow, c.reason
}

// decide is check, then the question about a host no entry decides.
// Every refusal is noted.
func (p *Proxy) decide(ctx context.Context, host string, port int) (ok, literal bool, reason string) {
	ok, literal, reason, why := p.check(RunOf(ctx), host, port)
	if ok {
		return true, literal, ""
	}
	if why == WhyNotAllowed && p.ask != nil {
		allow, askWhy := p.askHost(ctx, host, port)
		if allow {
			// The user named this host: as an entry written literally.
			return true, true, ""
		}
		why, reason = askWhy, "request blocked: "+askWhy+" ("+host+")"
	}
	p.note(RunOf(ctx), host, port, reason, why)
	return false, false, reason
}

// SetUpstream replaces the upstream proxy lookup (tests).
func (p *Proxy) SetUpstream(f func(*url.URL) *url.URL) { p.upstream = f }

func (p *Proxy) upstreamFor(u *url.URL) *url.URL {
	if p.upstream == nil || u == nil {
		return nil
	}
	return p.upstream(u)
}

// dialOut opens a connection to host:port for a CONNECT or SOCKS client:
// through the upstream proxy when one applies, else directly with the
// local-address check.
func (p *Proxy) dialOut(ctx context.Context, scheme, host string, port int) (net.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if up := p.upstreamFor(&url.URL{Scheme: scheme, Host: addr}); up != nil {
		return netx.Default().DialVia(ctx, up, addr)
	}
	return p.dial(ctx, "tcp", addr)
}

type literalKey struct{}

// dial connects to an allowed host. A host name that resolves to a
// loopback, link-local or unspecified address is refused: an allowed
// domain must not become a way to reach the machine's own services or a
// cloud metadata endpoint. An address written literally in the allow
// list ("localhost", "127.0.0.1") is the user's explicit choice.
func (p *Proxy) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	d := *p.dialer
	if lit, _ := ctx.Value(literalKey{}).(bool); !lit {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
				return fmt.Errorf("sandbox proxy: %s is a local address", host)
			}
			return nil
		}
	}
	return d.DialContext(ctx, network, addr)
}

// ListenUnix serves on a Unix socket (bound into Linux sandboxes).
func (p *Proxy) ListenUnix(path string) error {
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	_ = os.Chmod(path, 0o600)
	p.serve(ln, "")
	return nil
}

// ListenTCP serves on a loopback port and returns it (macOS).
func (p *Proxy) ListenTCP() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	p.serve(ln, "")
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func (p *Proxy) serve(raw net.Listener, run string) *http.Server {
	ctx := context.WithValue(context.Background(), runKey{}, run)
	ln := newMuxListener(ctx, raw, p)
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 30 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	p.mu.Lock()
	p.servers = append(p.servers, srv)
	p.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return srv
}

// Close stops the proxy.
func (p *Proxy) Close() {
	p.mu.Lock()
	servers := p.servers
	p.servers = nil
	p.mu.Unlock()
	for _, s := range servers {
		_ = s.Close()
	}
}

// Blocked lists the hosts refused so far, most recent first.
func (p *Proxy) Blocked() []Blocked {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Blocked, 0, len(p.blocked))
	for i := len(p.blocked) - 1; i >= 0; i-- {
		out = append(out, p.blocked[i])
	}
	return out
}

// ViolationsSince lists the connections refused at or after t as Claude
// Code 2.1.337's sandbox reports them to the model, in its
// <sandbox_violations> block: "deny network-outbound example.com:443
// (host is not on the allow list)".
func (p *Proxy) ViolationsSince(t time.Time) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, b := range p.blocked {
		if b.At.Before(t) {
			continue
		}
		out = append(out, violationLine(b.Host, b.Port, b.why))
	}
	return out
}

// violationLine is Claude Code's line of a refused connection.
func violationLine(host string, port int, why string) string {
	if why == "" {
		why = WhyNotAllowed
	}
	return "deny network-outbound " + net.JoinHostPort(host, strconv.Itoa(port)) + " (" + why + ")"
}

func (p *Proxy) note(run, host string, port int, reason, why string) {
	if f := p.onViolation; f != nil {
		defer f(violationLine(host, port, why), run)
	}
	denied := why == WhyDenyList
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, b := range p.blocked {
		if b.Host == host && b.Port == port {
			b.Count++
			b.At, b.Reason, b.denied, b.why = time.Now().UTC(), reason, denied, why
			p.blocked = append(append(p.blocked[:i:i], p.blocked[i+1:]...), b)
			return
		}
	}
	p.blocked = append(p.blocked, Blocked{Host: host, Port: port, Reason: reason, At: time.Now().UTC(), Count: 1, denied: denied, why: why})
	if len(p.blocked) > maxBlocked {
		p.blocked = p.blocked[len(p.blocked)-maxBlocked:]
	}
}

// BlockedBody is what a refused request reads, and BadGatewayBody what
// one reads whose destination could not be reached: the bodies of Claude
// Code 2.1.351's sandbox proxy (live: curl prints "Connection blocked by
// network allowlist" for a host on the deny list and for one off the
// allow list alike, and "Bad Gateway"). The reason goes to the
// violation line and to sandbox.status.
const (
	BlockedBody    = "Connection blocked by network allowlist"
	BadGatewayBody = "Bad Gateway"
)

// reasonDenied starts the reason of a host a denied entry matches.
const reasonDenied = "request blocked by policy: "

// SetAskFirst sets the hosts the user is asked about although an allowed
// entry covers them (sandbox.network.ask), and those an answer opened.
func (p *Proxy) SetAskFirst(f func() (first, granted []string)) { p.askFirst = f }

// check decides one destination by the lists. literal is set when the
// matching allow entry names the host exactly (no wildcard); why is the
// violation reason of a refusal (WhyDenyList, WhyNotAllowed).
func (p *Proxy) check(run, host string, port int) (ok, literal bool, reason, why string) {
	allowed, denied := p.rules()
	if p.runHosts != nil {
		allowed = append(append([]string(nil), p.runHosts(run)...), allowed...)
	}
	if e := matchAny(denied, host, port); e != "" {
		return false, false, reasonDenied + net.JoinHostPort(host, strconv.Itoa(port)) + " matches the denied entry " + e, WhyDenyList
	}
	if p.askFirst != nil {
		first, granted := p.askFirst()
		if p.runHosts != nil {
			granted = append(append([]string(nil), p.runHosts(run)...), granted...)
		}
		if matchAny(first, host, port) != "" && matchAny(granted, host, port) == "" {
			return false, false, "request blocked: host " + host + " needs the user's answer", WhyNotAllowed
		}
	}
	e := matchAny(allowed, host, port)
	if e == "" {
		return false, false, "request blocked: no rule or allowlist entry allows host " + host, WhyNotAllowed
	}
	ph, _ := splitPattern(e)
	return true, ph != "*" && !strings.HasPrefix(ph, "*."), "", ""
}

func hostPort(hostport, defaultPort string) (string, int, error) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = hostport, defaultPort
	}
	n, err := strconv.Atoi(port)
	if err != nil || host == "" {
		return "", 0, fmt.Errorf("bad destination %q", hostport)
	}
	return strings.Trim(host, "[]"), n, nil
}

// ServeHTTP implements the proxy.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.connect(w, r)
		return
	}
	if r.URL == nil || !r.URL.IsAbs() || r.URL.Scheme != "http" {
		http.Error(w, "sxh sandbox proxy: only proxied http requests and CONNECT are served", http.StatusBadRequest)
		return
	}
	host, port, err := hostPort(r.URL.Host, "80")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ok, literal, reason := p.decide(r.Context(), host, port)
	if !ok {
		_ = reason // noted by decide
		http.Error(w, BlockedBody, http.StatusForbidden)
		return
	}
	out := r.Clone(context.WithValue(r.Context(), literalKey{}, literal))
	out.RequestURI = ""
	for _, h := range []string{"Proxy-Connection", "Proxy-Authorization", "Connection", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade"} {
		out.Header.Del(h)
	}
	client := p.client
	if p.upstreamFor(r.URL) != nil {
		client = p.via
	}
	resp, err := client.Do(out)
	if err != nil {
		http.Error(w, BadGatewayBody, http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request) {
	host, port, err := hostPort(r.Host, "443")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ok, literal, reason := p.decide(r.Context(), host, port)
	if !ok {
		_ = reason // noted by decide
		http.Error(w, BlockedBody, http.StatusForbidden)
		return
	}
	ctx := context.WithValue(r.Context(), literalKey{}, literal)
	up, err := p.dialOut(ctx, "https", host, port)
	if err != nil {
		http.Error(w, BadGatewayBody, http.StatusBadGateway)
		return
	}
	hj, okh := w.(http.Hijacker)
	if !okh {
		_ = up.Close()
		http.Error(w, "sxh sandbox proxy: cannot tunnel", http.StatusInternalServerError)
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	_, _ = down.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	// Bytes the client sent right behind the CONNECT request.
	if n := buf.Reader.Buffered(); n > 0 {
		b, _ := buf.Reader.Peek(n)
		_, _ = up.Write(b)
	}
	go func() {
		defer down.Close()
		defer up.Close()
		pipe(down, up)
	}()
}
