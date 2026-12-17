package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/pages"
	"github.com/sxh-io/sxh/internal/version"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// maxRequestBytes bounds every inbound protocol message. It is Claude
// Code's request ceiling (32 MB, "Request too large (max 32MB)"): a
// prompt of a megabyte or more is accepted as Claude Code accepts it
// (D349-12, live probe of 2.1.351 with a 1 MiB -p prompt); it was
// 1 MiB, which closed the connection under such a prompt ("sxh-daemon
// connection lost"). A connection's read buffer grows only as far as
// the longest message it receives.
const maxRequestBytes = 32 << 20

// HTTPTransport serves POST /rpc, GET /healthz, GET /metrics and the
// WebSocket endpoint (see ws.go). HTTP carries single request/response
// exchanges; live event push uses the WebSocket transport, HTTP clients
// poll events.replay (documented transport note).
//
// Every request, including the WebSocket upgrade and the auxiliary
// endpoints, first passes the security gate (httpguard.go): Host check,
// Origin check and bearer token.
type HTTPTransport struct {
	srv   *Server
	http  *http.Server
	guard *httpGuard
	wg    sync.WaitGroup
	addr  string
}

// NewHTTPTransport builds the HTTP transport for a listen address. It
// fails when the address and the authentication settings do not fit
// (non-loopback without auth.tokens, or with http.insecure_no_auth) and
// when the generated token file cannot be written.
func NewHTTPTransport(srv *Server, addr string) (*HTTPTransport, error) {
	guard, err := newHTTPGuard(srv.log, srv.auth, srv.cfg, addr)
	if err != nil {
		return nil, err
	}
	t := &HTTPTransport{srv: srv, guard: guard}
	mux := http.NewServeMux()
	mux.HandleFunc("/rpc", t.handleRPC)
	mux.HandleFunc("/ws", t.srv.handleWS)
	mux.HandleFunc("/healthz", t.handleHealth)
	mux.HandleFunc("/metrics", t.handleMetrics)
	mux.HandleFunc("/", t.handleRoot)
	t.http = &http.Server{Addr: addr, Handler: t.withPages(guard.wrap(mux)), ReadHeaderTimeout: 10 * time.Second}
	return t, nil
}

// withPages serves the Artifact tool's pages (/artifact/<id>/...) ahead
// of the protocol's guard: a page's unguessable id is its access key,
// and a browser opening it carries no bearer token. The Host check
// still applies (DNS rebinding).
func (t *HTTPTransport) withPages(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, pages.RoutePrefix) {
			if pm := application.PagesOf(t.srv.App()); pm != nil {
				if !t.guard.hostAllowed(r.Host) {
					t.guard.refuse(w, r, http.StatusForbidden, "host not allowed")
					return
				}
				pm.Handler().ServeHTTP(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// TokenFile is the path of the generated bearer token, or "" when
// auth.tokens are configured or authentication is disabled.
func (t *HTTPTransport) TokenFile() string { return t.guard.tokenPath }

// Start begins listening.
func (t *HTTPTransport) Start() error {
	ln, err := net.Listen("tcp", t.http.Addr)
	if err != nil {
		return fmt.Errorf("http listen %s: %w", t.http.Addr, err)
	}
	t.addr = ln.Addr().String()
	if pm := application.PagesOf(t.srv.App()); pm != nil {
		pm.SetHTTPAddr(t.addr)
	}
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		if err := t.http.Serve(ln); err != nil && err != http.ErrServerClosed {
			t.srv.log.Warn("http server stopped", "err", err)
		}
	}()
	return nil
}

// Addr returns the bound address (after Start).
func (t *HTTPTransport) Addr() string { return t.addr }

// Stop drains connections.
func (t *HTTPTransport) Stop(ctx context.Context) error {
	err := t.http.Shutdown(ctx)
	t.wg.Wait()
	return err
}

func (t *HTTPTransport) clientIDOf(r *http.Request) string {
	if id := strings.TrimSpace(r.Header.Get("X-Sxh-Client")); id != "" {
		return id
	}
	return "http-" + observabilityRand()
}

func (t *HTTPTransport) handleRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	role, ok := httpRole(r)
	if !ok {
		t.guard.refuse(w, r, http.StatusUnauthorized, "bearer token required")
		return
	}
	// Browsers can send text/plain, form and multipart bodies across
	// origins without a preflight; application/json always needs one,
	// and the server grants it to http.allowed_origins only.
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		t.guard.refuse(w, r, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var raw json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		writeJSON(w, http.StatusBadRequest, jsonrpc.NewErrorResponse(nil, jsonrpc.ParseError(err.Error())))
		return
	}
	req, rerr := jsonrpc.ParseRequest(raw)
	if rerr != nil {
		writeJSON(w, http.StatusBadRequest, jsonrpc.NewErrorResponse(nil, rerr))
		return
	}
	ci := t.srv.newConnInfo(r.Context(), "http", t.clientIDOf(r), role, 1)
	ci.loopback = loopbackAddr(r.RemoteAddr)
	if t.srv.auth.Enabled() {
		ci.setPrincipalToken(BearerToken(r.Header.Get("Authorization")))
	}
	defer func() {
		ci.closeConn()
		t.srv.hub.remove(ci)
	}()
	resp := t.srv.Handle(r.Context(), ci, req)
	if resp == nil {
		writeJSON(w, http.StatusNoContent, nil)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (t *HTTPTransport) handleHealth(w http.ResponseWriter, r *http.Request) {
	h, err := t.srv.app.RuntimeHealth(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (t *HTTPTransport) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write([]byte(t.srv.app.Metrics().RenderText()))
}

func (t *HTTPTransport) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    "sxh",
		"version": version.String(),
		"endpoints": map[string]string{
			"/rpc":     "JSON-RPC 2.0 (POST)",
			"/ws":      "JSON-RPC over WebSocket",
			"/healthz": "health",
			"/metrics": "metrics (Prometheus text)",
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// observabilityRand is a tiny local random id source for ephemeral
// client IDs (crypto randomness is not needed here).
func observabilityRand() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

// ServeHTTP exposes the handler for tests (httptest).
func (t *HTTPTransport) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t.http.Handler.ServeHTTP(w, r)
}

var _ = jsonrpc.Version
var _ = attachment.Observer
