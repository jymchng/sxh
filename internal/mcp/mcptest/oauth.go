package mcptest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// OAuth is a test authorization server in front of an MCP handler. It
// serves protected resource metadata, authorization server metadata,
// dynamic client registration, an /authorize endpoint and a /token
// endpoint (authorization_code with PKCE S256, refresh_token). The
// protected handler answers 401 with a resource_metadata challenge to
// requests without a valid bearer token.
//
// /authorize does not show a page: it redirects at once to the
// redirect_uri with a code (what a browser would do after the user
// approves). Tests follow AuthorizeURL with an HTTP client.
type OAuth struct {
	// Base is the server's URL (set by the test after httptest starts).
	Base string
	// Inner is the protected MCP handler.
	Inner http.Handler
	// Deny makes /authorize redirect with error=access_denied.
	Deny bool
	// Revocation advertises a revocation_endpoint (/revoke, RFC 7009);
	// RevokeNeedsBearer makes it answer 401 to a request without a
	// valid access token as Bearer authorization.
	Revocation, RevokeNeedsBearer bool
	// Revocations records what /revoke was asked, in order.
	Revocations []Revocation

	mu        sync.Mutex
	clients   map[string]string // client_id -> redirect_uri
	codes     map[string]codeGrant
	access    map[string]bool
	refresh   map[string]bool
	n         int
	Issued    int // access tokens issued
	Refreshed int // refresh grants served
	Resources []string
}

type codeGrant struct{ client, redirect, challenge string }

// Revocation is one request to /revoke: the token, its type hint, the
// form's client_id and the Authorization header.
type Revocation struct{ Token, Hint, ClientID, Authorization string }

// NewOAuth wraps inner.
func NewOAuth(inner http.Handler) *OAuth {
	return &OAuth{Inner: inner, clients: map[string]string{}, codes: map[string]codeGrant{},
		access: map[string]bool{}, refresh: map[string]bool{}}
}

// Revoke invalidates every access token (refresh tokens stay valid).
func (o *OAuth) Revoke() {
	o.mu.Lock()
	o.access = map[string]bool{}
	o.mu.Unlock()
}

// RevokeAll invalidates every access and refresh token.
func (o *OAuth) RevokeAll() {
	o.mu.Lock()
	o.access, o.refresh = map[string]bool{}, map[string]bool{}
	o.mu.Unlock()
}

func (o *OAuth) next(prefix string) string {
	o.n++
	return fmt.Sprintf("%s-%d", prefix, o.n)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (o *OAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource":
		writeJSON(w, 200, map[string]any{"resource": o.Base + "/mcp", "authorization_servers": []string{o.Base}})
		return
	case "/.well-known/oauth-authorization-server":
		meta := map[string]any{
			"issuer": o.Base, "authorization_endpoint": o.Base + "/authorize", "token_endpoint": o.Base + "/token",
			"registration_endpoint": o.Base + "/register", "code_challenge_methods_supported": []string{"S256"},
		}
		if o.Revocation {
			meta["revocation_endpoint"] = o.Base + "/revoke"
		}
		writeJSON(w, 200, meta)
		return
	case "/revoke":
		_ = r.ParseForm()
		f := r.PostForm
		o.mu.Lock()
		defer o.mu.Unlock()
		auth := r.Header.Get("Authorization")
		o.Revocations = append(o.Revocations, Revocation{f.Get("token"), f.Get("token_type_hint"), f.Get("client_id"), auth})
		if o.RevokeNeedsBearer && !o.access[strings.TrimPrefix(auth, "Bearer ")] {
			writeJSON(w, 401, map[string]any{"error": "invalid_client"})
			return
		}
		delete(o.access, f.Get("token"))
		delete(o.refresh, f.Get("token"))
		w.WriteHeader(200)
		return
	case "/register":
		var req struct {
			RedirectURIs []string `json:"redirect_uris"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.RedirectURIs) != 1 {
			writeJSON(w, 400, map[string]any{"error": "invalid_redirect_uri"})
			return
		}
		o.mu.Lock()
		id := o.next("client")
		o.clients[id] = req.RedirectURIs[0]
		o.mu.Unlock()
		writeJSON(w, 201, map[string]any{"client_id": id})
		return
	case "/authorize":
		q := r.URL.Query()
		o.mu.Lock()
		redirect, ok := o.clients[q.Get("client_id")]
		o.mu.Unlock()
		if !ok || redirect != q.Get("redirect_uri") || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
			http.Error(w, "bad authorization request", 400)
			return
		}
		u, _ := url.Parse(redirect)
		back := url.Values{"state": {q.Get("state")}}
		if o.Deny {
			back.Set("error", "access_denied")
		} else {
			o.mu.Lock()
			code := o.next("code")
			o.codes[code] = codeGrant{q.Get("client_id"), redirect, q.Get("code_challenge")}
			o.Resources = append(o.Resources, q.Get("resource"))
			o.mu.Unlock()
			back.Set("code", code)
		}
		u.RawQuery = back.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
		return
	case "/token":
		_ = r.ParseForm()
		f := r.PostForm
		o.mu.Lock()
		defer o.mu.Unlock()
		switch f.Get("grant_type") {
		case "authorization_code":
			g, ok := o.codes[f.Get("code")]
			delete(o.codes, f.Get("code"))
			sum := sha256.Sum256([]byte(f.Get("code_verifier")))
			if !ok || g.client != f.Get("client_id") || g.redirect != f.Get("redirect_uri") ||
				base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
				writeJSON(w, 400, map[string]any{"error": "invalid_grant"})
				return
			}
		case "refresh_token":
			if !o.refresh[f.Get("refresh_token")] {
				writeJSON(w, 400, map[string]any{"error": "invalid_grant", "error_description": "refresh token revoked"})
				return
			}
			o.Refreshed++
		default:
			writeJSON(w, 400, map[string]any{"error": "unsupported_grant_type"})
			return
		}
		at, rt := o.next("access"), o.next("refresh")
		o.access[at], o.refresh[rt] = true, true
		o.Issued++
		writeJSON(w, 200, map[string]any{"access_token": at, "refresh_token": rt, "token_type": "Bearer", "expires_in": 3600})
		return
	}
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	o.mu.Lock()
	ok := o.access[tok]
	o.mu.Unlock()
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="mcp", resource_metadata="`+o.Base+`/.well-known/oauth-protected-resource/mcp"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	o.Inner.ServeHTTP(w, r)
}
