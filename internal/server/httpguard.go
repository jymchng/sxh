package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
)

// FeatureHTTPAuthToken is advertised in runtime.capabilities: the HTTP
// and WebSocket transports require a bearer token, and without
// auth.tokens the daemon generates one in <data_dir>/http.token.
const FeatureHTTPAuthToken = "http_auth_token"

func init() { RegisterFeatures(FeatureHTTPAuthToken) }

// httpGuard is the security gate in front of every HTTP and WebSocket
// request (docs/protocol/transport.md). It checks, in order: the Host
// header (DNS-rebinding guard), the Origin header (cross-site requests)
// and the bearer token. It runs before any handler, so a refused request
// never reaches the protocol core.
type httpGuard struct {
	log            *slog.Logger
	auth           *Authorizer
	listenHost     string // host of a specific (non-wildcard) listen address
	allowedHosts   map[string]bool
	allowedOrigins map[string]bool
	insecure       bool   // http.insecure_no_auth
	token          string // generated token; empty with auth.tokens or insecure
	tokenPath      string // file of the generated token ("" when none)
	refusals       refusalLog
}

// newHTTPGuard builds the gate for a listen address. It refuses
// configurations that would expose an unauthenticated or
// generated-token listener beyond loopback, and prepares the generated
// token when no auth.tokens are configured.
func newHTTPGuard(log *slog.Logger, auth *Authorizer, cfg *config.Config, addr string) (*httpGuard, error) {
	if err := config.ValidateHTTPListen(addr, cfg.HTTP, cfg.Auth); err != nil {
		return nil, err
	}
	g := &httpGuard{
		log:            log,
		auth:           auth,
		allowedHosts:   map[string]bool{},
		allowedOrigins: map[string]bool{},
		insecure:       cfg.HTTP.InsecureNoAuth,
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		if ip := net.ParseIP(host); host != "" && (ip == nil || !ip.IsUnspecified()) {
			g.listenHost = normalizeHost(host)
		}
	}
	for _, h := range cfg.HTTP.AllowedHosts {
		g.allowedHosts[strings.ToLower(strings.TrimSpace(h))] = true
	}
	for _, o := range cfg.HTTP.AllowedOrigins {
		g.allowedOrigins[strings.TrimSpace(o)] = true
	}
	tokenPath := config.HTTPTokenPath(cfg.DataDir)
	switch {
	case g.insecure:
		// A stale generated token would make local clients send a
		// credential nobody checks; remove it.
		_ = os.Remove(tokenPath)
		log.Warn("HTTP TRANSPORT AUTHENTICATION IS DISABLED (http.insecure_no_auth): "+
			"every local user and process can control this daemon and run code as its user",
			"listen", addr)
	case auth.Enabled():
		// auth.tokens are authoritative; a generated token from an
		// earlier run is no longer valid.
		_ = os.Remove(tokenPath)
	default:
		tok, err := LoadOrCreateHTTPToken(tokenPath)
		if err != nil {
			return nil, fmt.Errorf("http token: %w", err)
		}
		g.token, g.tokenPath = tok, tokenPath
	}
	return g, nil
}

// normalizeHost lowercases a host and strips IPv6 brackets and a
// trailing dot.
func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	return strings.TrimSuffix(h, ".")
}

// hostAllowed implements the DNS-rebinding guard: the Host header must
// name loopback, the listen address or an http.allowed_hosts entry.
func (g *httpGuard) hostAllowed(hostHeader string) bool {
	hostHeader = strings.ToLower(strings.TrimSpace(hostHeader))
	if hostHeader == "" {
		return false
	}
	if g.allowedHosts[hostHeader] {
		return true
	}
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	}
	host = normalizeHost(host)
	if host == "" {
		return false
	}
	if config.IsLoopbackHost(host) || (g.listenHost != "" && host == g.listenHost) {
		return true
	}
	return g.allowedHosts[host] || g.allowedHosts["["+host+"]"]
}

type httpRoleKey struct{}

// httpRole returns the transport role the guard resolved for a request.
// ok=false means the request did not pass the guard.
func httpRole(r *http.Request) (attachment.Role, bool) {
	role, ok := r.Context().Value(httpRoleKey{}).(attachment.Role)
	return role, ok
}

// authenticate resolves the role of a request. The token comes from the
// Authorization header; the WebSocket endpoint also accepts a "token"
// query parameter, because browsers cannot set headers on an upgrade.
func (g *httpGuard) authenticate(r *http.Request) (attachment.Role, string) {
	if g.insecure {
		return attachment.Admin, ""
	}
	token := BearerToken(r.Header.Get("Authorization"))
	if token == "" && r.URL.Path == "/ws" {
		token = r.URL.Query().Get("token")
	}
	if token == "" {
		return "", "bearer token required"
	}
	if g.auth.Enabled() {
		if role, ok := g.auth.RoleFor(token); ok {
			return role, ""
		}
		return "", "invalid token"
	}
	if g.token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(g.token)) == 1 {
		return attachment.Admin, ""
	}
	return "", "invalid token"
}

// wrap puts the gate in front of next.
func (g *httpGuard) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.hostAllowed(r.Host) {
			g.refuse(w, r, http.StatusForbidden, "host not allowed")
			return
		}
		// Browsers attach Origin to every cross-site request that can
		// change state (and to every WebSocket upgrade); non-browser
		// clients send none. Any Origin that is not listed is refused.
		if origins, present := r.Header["Origin"]; present {
			if len(origins) != 1 || !g.allowedOrigins[origins[0]] {
				g.refuse(w, r, http.StatusForbidden, "origin not allowed")
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origins[0])
			w.Header().Add("Vary", "Origin")
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				// CORS preflight, granted to listed origins only. It
				// carries no credentials; the real request is
				// authenticated below.
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Sxh-Client")
				w.Header().Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		role, reason := g.authenticate(r)
		if reason != "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="sxh"`)
			g.refuse(w, r, http.StatusUnauthorized, reason)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), httpRoleKey{}, role)))
	})
}

// isJSONContentType reports whether a Content-Type header names
// application/json (parameters such as charset are allowed).
func isJSONContentType(header string) bool {
	mt, _, err := mime.ParseMediaType(header)
	return err == nil && mt == "application/json"
}

// refuse answers a rejected request with a short reason and logs it
// (rate-limited). The reason never contains request credentials.
func (g *httpGuard) refuse(w http.ResponseWriter, r *http.Request, status int, reason string) {
	if ok, suppressed := g.refusals.allow(time.Now()); ok {
		g.log.Info("http request refused", "status", status, "reason", reason,
			"method", r.Method, "path", r.URL.Path, "remote", r.RemoteAddr,
			"suppressed", suppressed)
	}
	writeJSON(w, status, map[string]any{"error": reason, "status": status})
}

// refusalLog rate-limits refusal log lines: a burst of refusalBurst,
// then one line per refusalInterval. Suppressed refusals are counted and
// reported with the next line.
type refusalLog struct {
	mu         sync.Mutex
	tokens     int
	last       time.Time
	suppressed int
	started    bool
}

const (
	refusalBurst    = 5
	refusalInterval = 10 * time.Second
)

func (l *refusalLog) allow(now time.Time) (ok bool, suppressed int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.started {
		l.started, l.tokens, l.last = true, refusalBurst, now
	}
	if n := int(now.Sub(l.last) / refusalInterval); n > 0 {
		l.tokens += n
		if l.tokens > refusalBurst {
			l.tokens = refusalBurst
		}
		l.last = l.last.Add(time.Duration(n) * refusalInterval)
	}
	if l.tokens == 0 {
		l.suppressed++
		return false, 0
	}
	l.tokens--
	suppressed, l.suppressed = l.suppressed, 0
	return true, suppressed
}

// minHTTPTokenLen is the shortest generated token accepted from an
// existing token file.
const minHTTPTokenLen = 32

// LoadOrCreateHTTPToken returns the generated HTTP bearer token stored
// at path. A valid existing file (regular, readable by its owner only)
// is reused, so the token survives daemon restarts; otherwise a new
// random token is written atomically with mode 0600.
func LoadOrCreateHTTPToken(path string) (string, error) {
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o077 == 0 {
		if b, err := os.ReadFile(path); err == nil {
			if tok := strings.TrimSpace(string(b)); validHTTPToken(tok) {
				return tok, nil
			}
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := base64.RawURLEncoding.EncodeToString(buf)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// os.CreateTemp creates the file with mode 0600 and O_EXCL.
	tmp, err := os.CreateTemp(dir, ".http.token-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = tmp.Close(); _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return "", err
	}
	if _, err := tmp.WriteString(tok + "\n"); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return tok, nil
}

func validHTTPToken(tok string) bool {
	if len(tok) < minHTTPTokenLen {
		return false
	}
	for _, c := range tok {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
