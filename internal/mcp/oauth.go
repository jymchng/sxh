package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// OAuth for remote MCP servers (MCP authorization spec 2025-06-18):
// protected resource metadata (RFC 9728), authorization server metadata
// (RFC 8414, OpenID discovery as fallback), dynamic client registration
// (RFC 7591), authorization code with PKCE S256, resource indicators
// (RFC 8707) and refresh tokens. Grants are kept in a TokenStore (a
// 0600 file in the daemon's data directory).

// AuthRequiredError is a server's refusal (HTTP 401, or 403) of a
// request that carried no token or a token it no longer accepts.
type AuthRequiredError struct {
	ServerURL string
	// ResourceMetadata is the protected resource metadata URL from the
	// WWW-Authenticate header ("" when the server named none).
	ResourceMetadata string
	// Scope is the scope the server asked for, if any.
	Scope string
}

func (e *AuthRequiredError) Error() string {
	return "the server needs authentication (HTTP 401)"
}

// IsAuthRequired reports whether err is (or wraps) an AuthRequiredError.
func IsAuthRequired(err error) bool {
	var a *AuthRequiredError
	return errors.As(err, &a)
}

// unauthorized builds the error for a 401 response.
func unauthorized(resp *http.Response, serverURL string) error {
	e := &AuthRequiredError{ServerURL: serverURL}
	for _, h := range resp.Header.Values("WWW-Authenticate") {
		params := authParams(h)
		if v := params["resource_metadata"]; v != "" {
			e.ResourceMetadata = v
		}
		if v := params["scope"]; v != "" {
			e.Scope = v
		}
	}
	return e
}

// authParams parses the auth-params of a WWW-Authenticate challenge
// (`Bearer realm="x", resource_metadata="https://…"`).
func authParams(h string) map[string]string {
	out := map[string]string{}
	if i := strings.IndexByte(h, ' '); i >= 0 && !strings.Contains(h[:i], "=") {
		h = h[i+1:]
	}
	for len(h) > 0 {
		h = strings.TrimLeft(h, " ,")
		eq := strings.IndexByte(h, '=')
		if eq <= 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(h[:eq]))
		h = h[eq+1:]
		var val string
		if strings.HasPrefix(h, `"`) {
			end := 1
			for end < len(h) && h[end] != '"' {
				if h[end] == '\\' {
					end++
				}
				end++
			}
			val = strings.ReplaceAll(h[1:min(end, len(h))], `\"`, `"`)
			h = h[min(end+1, len(h)):]
		} else {
			end := strings.IndexByte(h, ',')
			if end < 0 {
				end = len(h)
			}
			val, h = strings.TrimSpace(h[:end]), h[end:]
		}
		out[key] = val
	}
	return out
}

// Token is a stored OAuth grant for one server.
type Token struct {
	AccessToken   string    `json:"access_token"`
	RefreshToken  string    `json:"refresh_token,omitempty"`
	TokenType     string    `json:"token_type,omitempty"`
	Scope         string    `json:"scope,omitempty"`
	ExpiresAt     time.Time `json:"expires_at,omitzero"`
	ClientID      string    `json:"client_id"`
	ClientSecret  string    `json:"client_secret,omitempty"`
	TokenEndpoint string    `json:"token_endpoint"`
	Resource      string    `json:"resource,omitempty"`
	ServerURL     string    `json:"server_url"`
	ObtainedAt    time.Time `json:"obtained_at"`
}

// expired reports whether the access token is (about to be) unusable.
func (t *Token) expired(now time.Time) bool {
	return !t.ExpiresAt.IsZero() && now.Add(30*time.Second).After(t.ExpiresAt)
}

// TokenStore keeps grants by key (TokenKey).
type TokenStore interface {
	Load(key string) (*Token, error)
	Save(key string, t *Token) error
	Delete(key string) error
}

// TokenKey identifies a server's grant: its name and URL, so a grant is
// never sent to a different URL under the same name.
func TokenKey(cfg ServerConfig) string {
	sum := sha256.Sum256([]byte(cfg.URL))
	return cfg.Name + "@" + hex.EncodeToString(sum[:8])
}

// ClientSecretKey is the store entry of a server's OAuth client secret
// ("mcp add --client-secret"): a Token that carries only ClientID,
// ClientSecret and ServerURL.
func ClientSecretKey(cfg ServerConfig) string { return "client-secret:" + TokenKey(cfg) }

// FileTokenStore is a TokenStore in one JSON file, readable only by the
// user (0600).
type FileTokenStore struct {
	Path string
	mu   sync.Mutex
}

func (s *FileTokenStore) read() (map[string]*Token, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]*Token{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]*Token{}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", s.Path, err)
	}
	return out, nil
}

func (s *FileTokenStore) write(all map[string]*Token) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// Load implements TokenStore (nil, nil when there is no grant).
func (s *FileTokenStore) Load(key string) (*Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return nil, err
	}
	return all[key], nil
}

// Save implements TokenStore.
func (s *FileTokenStore) Save(key string, t *Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		all = map[string]*Token{}
	}
	all[key] = t
	return s.write(all)
}

// Delete implements TokenStore.
func (s *FileTokenStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return err
	}
	if _, ok := all[key]; !ok {
		return nil
	}
	delete(all, key)
	return s.write(all)
}

// authState is a transport's view of a server's grant: it adds the
// bearer token to requests and refreshes it when it expires.
type authState struct {
	store  TokenStore
	key    string
	client *http.Client

	mu  sync.Mutex
	tok *Token
	// stale is an expired access token whose refresh failed: it is not
	// sent.
	stale string
}

func newAuthState(store TokenStore, key string, client *http.Client) *authState {
	if store == nil {
		return nil
	}
	if client == nil {
		client = netx.Client(0)
	}
	a := &authState{store: store, key: key, client: client}
	a.tok, _ = store.Load(key)
	return a
}

// apply sets the Authorization header (nil-safe).
func (a *authState) apply(req *http.Request) {
	if a == nil {
		return
	}
	a.mu.Lock()
	t, stale := a.tok, a.stale
	a.mu.Unlock()
	if t != nil && t.AccessToken != "" && stale != t.AccessToken {
		req.Header.Set("Authorization", "Bearer "+t.AccessToken)
	}
}

// prepare refreshes an expired token before a request (nil-safe).
func (a *authState) prepare(ctx context.Context) {
	if a == nil {
		return
	}
	a.mu.Lock()
	t := a.tok
	a.mu.Unlock()
	if t != nil && t.expired(time.Now()) && t.RefreshToken != "" {
		if a.refresh(ctx, t) != nil {
			// The expired token could not be renewed: the request goes
			// without it, as in Claude Code (the server then says
			// whether it needs a sign-in).
			a.mu.Lock()
			a.stale = t.AccessToken
			a.mu.Unlock()
		}
	}
}

// retryAfter401 refreshes the grant after the server refused it and
// reports whether the request is worth sending again.
func (a *authState) retryAfter401(ctx context.Context) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	t := a.tok
	a.mu.Unlock()
	if t == nil || t.RefreshToken == "" {
		return false
	}
	return a.refresh(ctx, t) == nil
}

func (a *authState) refresh(ctx context.Context, t *Token) error {
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.RefreshToken}, "client_id": {t.ClientID}}
	if t.Resource != "" {
		form.Set("resource", t.Resource)
	}
	nt, err := tokenRequest(ctx, a.client, t.TokenEndpoint, form, t.ClientSecret)
	if err != nil {
		return err
	}
	nt.ClientID, nt.ClientSecret, nt.TokenEndpoint, nt.Resource, nt.ServerURL = t.ClientID, t.ClientSecret, t.TokenEndpoint, t.Resource, t.ServerURL
	if nt.RefreshToken == "" {
		nt.RefreshToken = t.RefreshToken // the old one stays valid
	}
	a.mu.Lock()
	a.tok = nt
	a.mu.Unlock()
	return a.store.Save(a.key, nt)
}

// checkTokenEndpoint refuses to send credentials to a token endpoint
// that is neither https nor on this machine (Claude Code: "Refusing to
// send credentials to non-https token endpoint").
func checkTokenEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("token endpoint %q: %w", endpoint, err)
	}
	if strings.EqualFold(u.Scheme, "https") {
		return nil
	}
	h := strings.ToLower(u.Hostname())
	if strings.EqualFold(u.Scheme, "http") && (h == "localhost" || h == "127.0.0.1" || h == "::1") {
		return nil
	}
	return fmt.Errorf("refusing to send credentials to non-https token endpoint %s", u.Redacted())
}

// tokenRequest posts a form to a token endpoint and decodes the grant.
func tokenRequest(ctx context.Context, client *http.Client, endpoint string, form url.Values, secret string) (*Token, error) {
	if err := checkTokenEndpoint(endpoint); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if secret != "" {
		req.SetBasicAuth(url.QueryEscape(form.Get("client_id")), url.QueryEscape(secret))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		AccessToken  string      `json:"access_token"`
		RefreshToken string      `json:"refresh_token"`
		TokenType    string      `json:"token_type"`
		ExpiresIn    json.Number `json:"expires_in"`
		Scope        string      `json:"scope"`
		Error        string      `json:"error"`
		Description  string      `json:"error_description"`
	}
	_ = json.Unmarshal(body, &r)
	if r.AccessToken == "" && webPage(resp.Header.Get("Content-Type"), body) {
		return nil, signInPageError(resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || r.AccessToken == "" {
		msg := r.Error
		if r.Description != "" {
			msg += ": " + r.Description
		}
		if msg == "" {
			msg = strings.TrimSpace(string(body[:min(len(body), 200)]))
		}
		return nil, fmt.Errorf("token endpoint: HTTP %d: %s", resp.StatusCode, msg)
	}
	t := &Token{AccessToken: r.AccessToken, RefreshToken: r.RefreshToken, TokenType: r.TokenType, Scope: r.Scope, ObtainedAt: time.Now()}
	if n, err := r.ExpiresIn.Int64(); err == nil && n > 0 {
		t.ExpiresAt = t.ObtainedAt.Add(time.Duration(n) * time.Second)
	}
	return t, nil
}

// AuthServerMetadata is the part of RFC 8414 metadata sxh uses.
type AuthServerMetadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint,omitempty"`
	ScopesSupported       []string `json:"scopes_supported,omitempty"`
	CodeChallengeMethods  []string `json:"code_challenge_methods_supported,omitempty"`
	// RevocationEndpoint (RFC 7009) and the client authentication it
	// takes: Clear authentication revokes the grant there.
	RevocationEndpoint          string   `json:"revocation_endpoint,omitempty"`
	RevocationEndpointAuthMeths []string `json:"revocation_endpoint_auth_methods_supported,omitempty"`
}

// revocationMetadata reads the authorization server metadata of a
// server for Clear authentication: from its oauth.authServerMetadataUrl,
// else by discovery. ok is false when no metadata was found (the
// discovery's default endpoints do not count).
func revocationMetadata(ctx context.Context, client *http.Client, serverURL, metadataURL string) (AuthServerMetadata, bool) {
	var meta AuthServerMetadata
	if metadataURL != "" {
		return meta, getJSON(ctx, client, metadataURL, &meta) == nil
	}
	meta, _, _, err := discover(ctx, client, serverURL, "")
	if err != nil {
		return AuthServerMetadata{}, false
	}
	// discover's fallback (no metadata document) names no revocation
	// endpoint, which reads as a server that does not revoke.
	return meta, true
}

// revokeGrant asks the authorization server to revoke a stored grant
// (RFC 7009), as Claude Code's Clear authentication does: the refresh
// token first (it would mint new access tokens), then the access token,
// each with its token_type_hint; best effort, every failure is only
// logged. logf receives Claude Code's debug lines.
func revokeGrant(ctx context.Context, client *http.Client, meta AuthServerMetadata, t *Token, logf func(string)) {
	if t == nil || (t.AccessToken == "" && t.RefreshToken == "") {
		logf("No tokens to revoke")
		return
	}
	endpoint := meta.RevocationEndpoint
	if endpoint == "" {
		logf("Server does not support token revocation")
		return
	}
	if u, err := url.Parse(endpoint); err != nil || (!strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http")) {
		logf("The revocation endpoint is not http(s), so no token is revoked there")
		return
	}
	logf("Revoking tokens via " + endpoint)
	if t.RefreshToken != "" {
		if err := revokeToken(ctx, client, endpoint, meta.RevocationEndpointAuthMeths, t, t.RefreshToken, "refresh_token", logf); err != nil {
			logf("Failed to revoke refresh token: " + err.Error())
		}
	}
	if t.AccessToken != "" {
		if err := revokeToken(ctx, client, endpoint, meta.RevocationEndpointAuthMeths, t, t.AccessToken, "access_token", logf); err != nil {
			logf("Failed to revoke access token: " + err.Error())
		}
	}
}

// revokeToken posts one RFC 7009 revocation. A confidential client
// authenticates with HTTP Basic (or in the form, when the server takes
// only client_secret_post); a public client sends its client_id. A 401
// is retried once with the access token as Bearer authorization.
func revokeToken(ctx context.Context, client *http.Client, endpoint string, methods []string, t *Token, token, hint string, logf func(string)) error {
	form := url.Values{"token": {token}, "token_type_hint": {hint}}
	basic := false
	switch {
	case t.ClientID != "" && t.ClientSecret != "":
		if !slices.Contains(methods, "client_secret_basic") && slices.Contains(methods, "client_secret_post") {
			form.Set("client_id", t.ClientID)
			form.Set("client_secret", t.ClientSecret)
		} else {
			basic = true
		}
	case t.ClientID != "":
		form.Set("client_id", t.ClientID)
	default:
		logf("No client_id available for " + hint + " revocation - server may reject")
	}
	post := func(form url.Values, auth func(*http.Request)) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		auth(req)
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return resp.StatusCode, nil
	}
	status, err := post(form, func(req *http.Request) {
		if basic {
			req.SetBasicAuth(url.QueryEscape(t.ClientID), url.QueryEscape(t.ClientSecret))
		}
	})
	if status == http.StatusUnauthorized && t.AccessToken != "" {
		logf("Got 401, retrying " + hint + " revocation with Bearer auth")
		form.Del("client_id")
		form.Del("client_secret")
		_, err = post(form, func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+t.AccessToken) })
	}
	if err != nil {
		return err
	}
	logf("Successfully revoked " + hint)
	return nil
}

func getJSON(ctx context.Context, client *http.Client, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// wellKnown inserts a well-known suffix between origin and path
// (RFC 8414 §3.1, RFC 9728 §3.1).
func wellKnown(base *url.URL, suffix string) string {
	p := strings.TrimSuffix(base.EscapedPath(), "/")
	return base.Scheme + "://" + base.Host + "/.well-known/" + suffix + p
}

// discover finds the authorization server of a protected resource and
// returns its metadata and the resource identifier.
func discover(ctx context.Context, client *http.Client, serverURL, resourceMetadata string) (AuthServerMetadata, string, []string, error) {
	su, err := url.Parse(serverURL)
	if err != nil {
		return AuthServerMetadata{}, "", nil, err
	}
	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}
	candidates := []string{}
	if resourceMetadata != "" {
		candidates = append(candidates, resourceMetadata)
	}
	candidates = append(candidates, wellKnown(su, "oauth-protected-resource"), su.Scheme+"://"+su.Host+"/.well-known/oauth-protected-resource")
	issuer := ""
	for _, c := range candidates {
		if getJSON(ctx, client, c, &prm) == nil && len(prm.AuthorizationServers) > 0 {
			issuer = prm.AuthorizationServers[0]
			break
		}
	}
	resource := prm.Resource
	if resource == "" {
		resource = serverURL
	}
	if issuer == "" {
		// 2025-03-26 servers: the authorization server is the MCP
		// server's origin.
		issuer = su.Scheme + "://" + su.Host
	}
	iu, err := url.Parse(issuer)
	if err != nil {
		return AuthServerMetadata{}, "", nil, fmt.Errorf("invalid authorization server %q: %w", issuer, err)
	}
	urls := []string{wellKnown(iu, "oauth-authorization-server"), wellKnown(iu, "openid-configuration")}
	if p := strings.TrimSuffix(iu.EscapedPath(), "/"); p != "" {
		urls = append(urls, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration")
	}
	var meta AuthServerMetadata
	for _, u := range urls {
		meta = AuthServerMetadata{}
		if getJSON(ctx, client, u, &meta) == nil && meta.AuthorizationEndpoint != "" && meta.TokenEndpoint != "" {
			return meta, resource, prm.ScopesSupported, nil
		}
	}
	// Default endpoints (2025-03-26 fallback).
	origin := iu.Scheme + "://" + iu.Host
	return AuthServerMetadata{Issuer: origin, AuthorizationEndpoint: origin + "/authorize",
		TokenEndpoint: origin + "/token", RegistrationEndpoint: origin + "/register"}, resource, prm.ScopesSupported, nil
}

// webPage reports an answer that is an HTML page: a proxy's or a
// firewall's, not the authorization server's.
func webPage(contentType string, body []byte) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "text/html") {
		return true
	}
	head := strings.ToLower(string(bytes.TrimSpace(body[:min(len(body), 256)])))
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html")
}

// signInPageError stands for a web page answered to a sign-in request
// with status (Claude Code 2.1.354's texts, D354-68; capture
// cc-2.1.354/mcp-sign-in): its HTML says nothing in a terminal.
func signInPageError(status int) error {
	switch {
	case status/100 == 2:
		return errors.New("Sign-in returned a web page. Check your proxy, and the URL and any API key in this server's config.")
	case status >= 500 || status == http.StatusTooManyRequests:
		return fmt.Errorf("Sign-in unavailable (HTTP %d). Check your proxy or firewall, or try again later.", status)
	}
	return fmt.Errorf("Sign-in unavailable (HTTP %d). Check your proxy or firewall, or ask the server's owner.", status)
}

// register performs dynamic client registration for a public client.
func register(ctx context.Context, client *http.Client, endpoint, clientName, redirectURI string) (id, secret string, err error) {
	body, _ := json.Marshal(map[string]any{
		"client_name":                clientName,
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	var r struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if webPage(resp.Header.Get("Content-Type"), b) {
		return "", "", signInPageError(resp.StatusCode)
	}
	if resp.StatusCode/100 != 2 {
		return "", "", fmt.Errorf("Dynamic Client Registration rejected (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(b[:min(len(b), 300)])))
	}
	if err := json.Unmarshal(b, &r); err != nil || r.ClientID == "" {
		return "", "", fmt.Errorf("client registration returned no client_id")
	}
	return r.ClientID, r.ClientSecret, nil
}

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// AuthOptions configures an authorization flow.
type AuthOptions struct {
	HTTPClient *http.Client
	ServerURL  string
	// ResourceMetadata and Scope come from the server's 401 challenge.
	ResourceMetadata string
	Scope            string
	// ClientID skips dynamic registration (the server's oauth.clientId).
	ClientID string
	// CallbackPort fixes the loopback redirect port (0 picks one).
	CallbackPort int
	ClientName   string
	// ClientSecret goes with ClientID (a confidential client: "mcp add
	// --client-secret").
	ClientSecret string
	// AuthServerMetadataURL is the server's oauth.authServerMetadataUrl:
	// the authorization server metadata is read there instead of being
	// discovered.
	AuthServerMetadataURL string
}

// Flow is one authorization in progress: the user opens AuthorizeURL,
// the authorization server redirects the browser to RedirectURI on the
// daemon's loopback listener, and Wait exchanges the code for a grant.
// Complete accepts the redirected URL pasted by a user whose browser
// cannot reach the daemon's loopback address.
type Flow struct {
	AuthorizeURL string
	RedirectURI  string

	client    *http.Client
	meta      AuthServerMetadata
	clientID  string
	secret    string
	resource  string
	serverURL string
	state     string
	verifier  string

	ln     net.Listener
	srv    *http.Server
	result chan callbackResult
	once   sync.Once
}

type callbackResult struct {
	// detail is the page's "error: description" of a refusal.
	detail string
	code   string
	err    error
}

// StartAuth discovers the authorization server, registers sxh as a
// client when needed, opens the loopback callback listener and builds
// the authorization URL.
func StartAuth(ctx context.Context, o AuthOptions) (*Flow, error) {
	client := o.HTTPClient
	if client == nil {
		client = netx.Client(30 * time.Second)
	}
	if o.ClientName == "" {
		o.ClientName = "sxh"
	}
	var meta AuthServerMetadata
	var resource string
	var scopes []string
	var err error
	if o.AuthServerMetadataURL != "" {
		if err := getJSON(ctx, client, o.AuthServerMetadataURL, &meta); err != nil {
			return nil, fmt.Errorf("authorization server metadata %s: %w", o.AuthServerMetadataURL, err)
		}
		if meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
			return nil, fmt.Errorf("authorization server metadata %s: no authorization or token endpoint", o.AuthServerMetadataURL)
		}
		resource = o.ServerURL
	} else {
		meta, resource, scopes, err = discover(ctx, client, o.ServerURL, o.ResourceMetadata)
		if err != nil {
			return nil, err
		}
	}
	ln, err := callbackListener(o.CallbackPort)
	if err != nil {
		return nil, fmt.Errorf("callback listener: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	f := &Flow{
		RedirectURI: fmt.Sprintf("http://localhost:%d/callback", port),
		client:      client, meta: meta, resource: resource, serverURL: o.ServerURL,
		state: randomString(24), verifier: randomString(48),
		ln: ln, result: make(chan callbackResult, 1),
	}
	f.clientID = o.ClientID
	if f.clientID != "" {
		f.secret = o.ClientSecret
	}
	if f.clientID == "" {
		if meta.RegistrationEndpoint == "" {
			_ = ln.Close()
			return nil, errors.New("the authorization server offers no client registration; set oauth.clientId in the server definition")
		}
		f.clientID, f.secret, err = register(ctx, client, meta.RegistrationEndpoint, o.ClientName, f.RedirectURI)
		if err != nil {
			_ = ln.Close()
			return nil, err
		}
	}
	sum := sha256.Sum256([]byte(f.verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {f.clientID},
		"redirect_uri":          {f.RedirectURI},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"state":                 {f.state},
		"resource":              {resource},
	}
	scope := o.Scope
	if scope == "" && len(scopes) > 0 {
		scope = strings.Join(scopes, " ")
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	sep := "?"
	if strings.Contains(meta.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	f.AuthorizeURL = meta.AuthorizationEndpoint + sep + q.Encode()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			writeCallbackPage(w, http.StatusNotFound, "Not found",
				"This is the sxh MCP OAuth callback listener. It only handles /callback. If your OAuth provider redirected here, the registered redirect_uri must be "+f.RedirectURI+".", "", false)
			return
		}
		res, err := f.decide(r.URL.Query())
		if callbackHook != nil {
			callbackHook()
		}
		// The page is written and flushed before the result goes to
		// Wait: Wait closes the listener, which must not cut the page.
		switch {
		case err != nil:
			msg := "Close this tab and try again from sxh."
			switch {
			case errors.Is(err, errStateMismatch):
				msg = "Invalid state parameter. " + msg
			case errors.Is(err, errAlreadyComplete):
				msg = "Sign-in is already finishing. You can close this tab."
			}
			writeCallbackPage(w, http.StatusBadRequest, "Authentication failed", msg, err.Error(), false)
		case res.err != nil:
			writeCallbackPage(w, http.StatusOK, "Authentication failed", "Close this tab and try again from sxh.", res.detail, false)
		default:
			writeCallbackPage(w, http.StatusOK, "Authentication successful", "You can close this tab and return to sxh.", "", true)
		}
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		if err == nil {
			f.result <- res
		}
	})
	f.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = f.srv.Serve(ln) }()
	return f, nil
}

var (
	errStateMismatch   = errors.New("the state does not match this sign-in")
	errAlreadyComplete = errors.New("this sign-in is already complete")
)

// decide checks the redirect's query and claims the sign-in for it (the
// first valid redirect wins). The caller hands the result to Wait.
func (f *Flow) decide(q url.Values) (callbackResult, error) {
	var res callbackResult
	switch {
	case q.Get("state") != f.state:
		return res, errStateMismatch
	case f.issuerMismatch(q):
		// RFC 9207: the response names another authorization server
		// than the one the sign-in went to.
		res.detail = "issuer mismatch"
		res.err = fmt.Errorf("Issuer mismatch in authorization response (expected %s, received %s)", f.meta.Issuer, q.Get("iss"))
	case q.Get("error") != "":
		msg := q.Get("error")
		res.detail = msg + ": " + q.Get("error_description")
		if d := q.Get("error_description"); d != "" {
			msg += ": " + d
		}
		res.err = fmt.Errorf("the authorization server refused: %s", msg)
	case q.Get("code") == "":
		return res, errors.New("the redirect carries no code")
	default:
		res.code = q.Get("code")
	}
	claimed := false
	f.once.Do(func() { claimed = true })
	if !claimed {
		return res, errAlreadyComplete
	}
	return res, nil
}

// issuerMismatch checks the redirect's iss parameter (RFC 9207) against
// the issuer of the authorization server's metadata: a response that
// names another issuer ends the sign-in (Claude Code 2.1.346's v2 MCP
// client). With MCP_SDK_GENERATION=v1 the mismatch is only logged, as
// Claude Code's v1 client did not check it. A response without iss
// passes: Claude Code refuses only a wrong one.
func (f *Flow) issuerMismatch(q url.Values) bool {
	iss := q.Get("iss")
	if iss == "" || f.meta.Issuer == "" || iss == f.meta.Issuer {
		return false
	}
	if SDKGeneration() == "v1" {
		fmt.Fprintf(os.Stderr, "Issuer mismatch in authorization response (expected %s, received %s). Sign-in continues: the selection of the v1 MCP client turns this check off.\n", f.meta.Issuer, iss)
		return false
	}
	return true
}

// SDKGeneration is MCP_SDK_GENERATION: "v2" (the default) or "v1".
// Claude Code 2.1.346 has only its v2 client; "v1" keeps the older
// handshake (initialize without the server/discover probe) and the
// relaxed sign-in checks. Any other value is ignored with a warning.
func SDKGeneration() string {
	switch v := strings.TrimSpace(os.Getenv("MCP_SDK_GENERATION")); v {
	case "", "v2":
		return "v2"
	case "v1":
		warnSDKv1.Do(func() {
			fmt.Fprintln(os.Stderr, "The v1 MCP client was selected, but this build has only the v2 client. It uses the older handshake and relaxed sign-in checks.")
		})
		return "v1"
	default:
		warnSDKGeneration.Do(func() {
			fmt.Fprintf(os.Stderr, "MCP_SDK_GENERATION=%s is invalid; expected 'v1' or 'v2' \u2014 ignoring\n", v)
		})
		return "v2"
	}
}

var warnSDKv1, warnSDKGeneration sync.Once

// deliver hands the redirect's query to Wait.
func (f *Flow) deliver(q url.Values) error {
	res, err := f.decide(q)
	if err != nil {
		return err
	}
	f.result <- res
	return res.err
}

// writeCallbackPage writes the page the browser shows after the
// redirect, with Claude Code's headings and messages. The title is the
// product's name whatever happened; the page of a finished sign-in
// closes itself where the browser lets it (Claude Code 2.1.354, live:
// captures cc-2.1.354/mcp-signin).
func writeCallbackPage(w http.ResponseWriter, status int, heading, message, detail string, done bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Connection", "close")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	var b strings.Builder
	fmt.Fprintf(&b, "<!DOCTYPE html><html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><title>sxh</title></head><body><h1>%s</h1><p>%s</p>",
		html.EscapeString(heading), html.EscapeString(message))
	if detail != "" {
		fmt.Fprintf(&b, "<pre>%s</pre>", html.EscapeString(detail))
	}
	if done {
		b.WriteString("<script>setTimeout(function(){try{window.close()}catch(e){}},1500)</script>")
	}
	b.WriteString("</body></html>\n")
	_, _ = io.WriteString(w, b.String())
}

// Matches reports whether a redirect URL belongs to this sign-in: its
// state is the one the sign-in sent.
func (f *Flow) Matches(callbackURL string) bool {
	u, err := url.Parse(strings.TrimSpace(callbackURL))
	return err == nil && u.Query().Get("state") == f.state
}

// Complete accepts the URL the browser was redirected to.
func (f *Flow) Complete(callbackURL string) error {
	u, err := url.Parse(strings.TrimSpace(callbackURL))
	if err != nil {
		return fmt.Errorf("invalid callback URL: %w", err)
	}
	return f.deliver(u.Query())
}

// Wait blocks until the redirect arrives (or ctx ends), then exchanges
// the code for a grant. It closes the listener.
func (f *Flow) Wait(ctx context.Context) (*Token, error) {
	defer f.Close()
	var res callbackResult
	select {
	case res = <-f.result:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if res.err != nil {
		return nil, res.err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {res.code},
		"redirect_uri":  {f.RedirectURI},
		"client_id":     {f.clientID},
		"code_verifier": {f.verifier},
		"resource":      {f.resource},
	}
	t, err := tokenRequest(ctx, f.client, f.meta.TokenEndpoint, form, f.secret)
	if err != nil {
		return nil, err
	}
	t.ClientID, t.ClientSecret, t.TokenEndpoint, t.Resource, t.ServerURL = f.clientID, f.secret, f.meta.TokenEndpoint, f.resource, f.serverURL
	return t, nil
}

// Close stops the callback listener gracefully: a page still being
// written to the browser is finished first (at most a few seconds).
func (f *Flow) Close() {
	if f.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if f.srv.Shutdown(ctx) != nil {
		_ = f.srv.Close()
	}
}

// callbackHook runs in the callback handler between the decision and
// the response (tests widen the window of the shutdown race with it).
var callbackHook func()

// callbackListener listens for the OAuth redirect on 127.0.0.1: on port
// when set (--callback-port, MCP_OAUTH_CALLBACK_PORT), otherwise on a
// free port drawn from 49152-65535 as Claude Code 2.1.341 picks it (live
// captures: 50436 … 64980, never the system's ephemeral range), and on a
// port the system picks when none of the tries is free.
func callbackListener(port int) (net.Listener, error) {
	if port != 0 {
		return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	}
	for range 20 {
		n, err := rand.Int(rand.Reader, big.NewInt(65535-49152+1))
		if err != nil {
			break
		}
		if ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(49152+int(n.Int64())))); err == nil {
			return ln, nil
		}
	}
	return net.Listen("tcp", "127.0.0.1:0")
}
