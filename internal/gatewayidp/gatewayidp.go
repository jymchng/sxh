// Package gatewayidp is company sign-in through device management:
// Claude Code 2.1.347's inferenceIdpOidc ("Added company sign-in through
// device management: set inferenceIdpOidc and ANTHROPIC_BASE_URL in
// managed settings, and people sign in through your identity provider
// with no apiKeyHelper script").
//
// The managed settings name an OpenID Connect provider; `sxh auth login`
// signs in there with the authorization code flow and PKCE, answering on
// http://127.0.0.1:<port>/gateway-sign-in/callback; the provider's token
// (the ID token unless bearerTokenType says "access_token") is then the
// only credential sent to the gateway that the managed ANTHROPIC_BASE_URL
// names, as "Authorization: Bearer", in place of an API key, auth token
// or apiKeyHelper. It is refreshed with its refresh token when it
// expires or the gateway answers 401.
package gatewayidp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Key is the settings key.
const Key = "inferenceIdpOidc"

// StoreName is the stored credential's name: the token is kept like a
// provider's key (Keychain, secret service or ~/.sxh/credentials.json).
const StoreName = "gateway-sign-in"

// CallbackPath is the path of the sign-in's redirect URI (not Claude
// Desktop's address: the provider must allow it).
const CallbackPath = "/gateway-sign-in/callback"

// Claude Code 2.1.351's messages.
const (
	ErrNeedsClient  = "inferenceIdpOidc needs clientId, and issuer or both authorizationUrl and tokenUrl"
	ErrNeedsBaseURL = "inferenceIdpOidc needs ANTHROPIC_BASE_URL beside it, in env, set to the https address of your gateway"
)

// Config is the value of inferenceIdpOidc (Claude Desktop's shape).
type Config struct {
	ClientID         string   `json:"clientId"`
	Issuer           string   `json:"issuer,omitempty"`
	AuthorizationURL string   `json:"authorizationUrl,omitempty"`
	TokenURL         string   `json:"tokenUrl,omitempty"`
	Scopes           []string `json:"scopes,omitempty"`
	// BearerTokenType is "id_token" (the default) or "access_token".
	BearerTokenType     string `json:"bearerTokenType,omitempty"`
	AppendOfflineAccess bool   `json:"appendOfflineAccess,omitempty"`
	Resource            string `json:"resource,omitempty"`
	RedirectHost        string `json:"redirectHost,omitempty"`
	// RedirectPort fixes the callback port (0: a new one each sign-in).
	RedirectPort int `json:"redirectPort,omitempty"`
}

// Parse reads and checks a value of inferenceIdpOidc.
func Parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return Config{}, fmt.Errorf("inferenceIdpOidc: %v", err)
	}
	c.ClientID = strings.TrimSpace(c.ClientID)
	if c.ClientID == "" || (c.Issuer == "" && (c.AuthorizationURL == "" || c.TokenURL == "")) {
		return Config{}, errors.New(ErrNeedsClient)
	}
	switch c.BearerTokenType {
	case "", "id_token", "access_token":
	default:
		return Config{}, fmt.Errorf("inferenceIdpOidc: bearerTokenType must be \"id_token\" or \"access_token\", not %q", c.BearerTokenType)
	}
	for _, u := range []string{c.Issuer, c.AuthorizationURL, c.TokenURL} {
		if u != "" {
			if err := checkHTTPS(u); err != nil {
				return Config{}, fmt.Errorf("inferenceIdpOidc: %v", err)
			}
		}
	}
	if c.RedirectPort < 0 || c.RedirectPort > 65535 {
		return Config{}, fmt.Errorf("inferenceIdpOidc: redirectPort %d is not a port", c.RedirectPort)
	}
	return c, nil
}

// CheckBaseURL checks the gateway address beside inferenceIdpOidc: an
// https URL (http only for a loopback host).
func CheckBaseURL(base string) error {
	base = strings.TrimSpace(base)
	if base == "" || checkHTTPS(base) != nil {
		return errors.New(ErrNeedsBaseURL)
	}
	return nil
}

// checkHTTPS accepts https URLs and http ones on a loopback host.
func checkHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%q is not a URL", raw)
	}
	if u.Scheme == "https" || u.Scheme == "http" && loopback(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("%q must be an https address", raw)
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Endpoints are the provider's authorization and token endpoints.
type Endpoints struct {
	Authorization, Token string
}

// Discover returns the endpoints: the configured ones, or those of the
// issuer's OpenID configuration.
func Discover(ctx context.Context, client *http.Client, c Config) (Endpoints, error) {
	if c.AuthorizationURL != "" && c.TokenURL != "" {
		return Endpoints{c.AuthorizationURL, c.TokenURL}, nil
	}
	u := strings.TrimSuffix(c.Issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Endpoints{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Endpoints{}, fmt.Errorf("could not read the identity provider's configuration (%s): %w", u, err)
	}
	defer resp.Body.Close()
	var doc struct {
		Issuer                string `json:"issuer"`
		AuthorizationEndpoint string `json:"authorization_endpoint"`
		TokenEndpoint         string `json:"token_endpoint"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc) != nil {
		return Endpoints{}, fmt.Errorf("could not read the identity provider's configuration (%s): HTTP %d", u, resp.StatusCode)
	}
	e := Endpoints{Authorization: doc.AuthorizationEndpoint, Token: doc.TokenEndpoint}
	if c.AuthorizationURL != "" {
		e.Authorization = c.AuthorizationURL
	}
	if c.TokenURL != "" {
		e.Token = c.TokenURL
	}
	if e.Authorization == "" || e.Token == "" {
		return Endpoints{}, fmt.Errorf("the identity provider's configuration (%s) names no authorization or token endpoint", u)
	}
	for _, x := range []string{e.Authorization, e.Token} {
		if err := checkHTTPS(x); err != nil {
			return Endpoints{}, err
		}
	}
	return e, nil
}

// Token is a sign-in's grant.
type Token struct {
	AccessToken  string    `json:"access_token,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
	// Gateway is the base URL the token is for.
	Gateway string `json:"gateway,omitempty"`
}

// Bearer is the token sent to the gateway.
func (t *Token) Bearer(c Config) string {
	if c.BearerTokenType == "access_token" {
		return t.AccessToken
	}
	return t.IDToken
}

// Expired reports a token that ends within a minute.
func (t *Token) Expired(now time.Time) bool {
	return !t.ExpiresAt.IsZero() && now.Add(time.Minute).After(t.ExpiresAt)
}

// Encode is the token as one line (it is stored like a key).
func (t *Token) Encode() string {
	b, _ := json.Marshal(t)
	return string(b)
}

// DecodeToken reads a stored token.
func DecodeToken(s string) (*Token, error) {
	var t Token
	if err := json.Unmarshal([]byte(s), &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// scopes are the requested scopes: openid and the configured ones, with
// offline_access when appendOfflineAccess is set.
func (c Config) scopes() string {
	out := []string{"openid"}
	for _, s := range c.Scopes {
		if s = strings.TrimSpace(s); s != "" && s != "openid" {
			out = append(out, s)
		}
	}
	if c.AppendOfflineAccess {
		out = append(out, "offline_access")
	}
	return strings.Join(out, " ")
}

// SignIn is one sign-in waiting for the provider's redirect.
type SignIn struct {
	cfg      Config
	ends     Endpoints
	client   *http.Client
	ln       net.Listener
	srv      *http.Server
	redirect string
	verifier string
	state    string
	authURL  string
	done     chan result
}

type result struct {
	code string
	err  error
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Start discovers the endpoints and listens for the redirect.
func Start(ctx context.Context, client *http.Client, c Config) (*SignIn, error) {
	if client == nil {
		client = http.DefaultClient
	}
	ends, err := Discover(ctx, client, c)
	if err != nil {
		return nil, err
	}
	host := c.RedirectHost
	if host == "" {
		host = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(c.RedirectPort)))
	if err != nil {
		return nil, fmt.Errorf("could not listen for the sign-in's answer on %s port %d: %w", host, c.RedirectPort, err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	s := &SignIn{cfg: c, ends: ends, client: client, ln: ln, verifier: random(48), state: random(24), done: make(chan result, 1)}
	s.redirect = "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + CallbackPath
	sum := sha256.Sum256([]byte(s.verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {c.ClientID},
		"redirect_uri":          {s.redirect},
		"scope":                 {c.scopes()},
		"state":                 {s.state},
		"nonce":                 {random(16)},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	if c.Resource != "" {
		q.Set("resource", c.Resource)
	}
	sep := "?"
	if strings.Contains(ends.Authorization, "?") {
		sep = "&"
	}
	s.authURL = ends.Authorization + sep + q.Encode()
	mux := http.NewServeMux()
	mux.HandleFunc(CallbackPath, s.callback)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

// AuthURL is the address the person opens to sign in.
func (s *SignIn) AuthURL() string { return s.authURL }

// RedirectURI is the redirect URI the provider must allow.
func (s *SignIn) RedirectURI() string { return s.redirect }

func (s *SignIn) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var res result
	switch {
	case q.Get("state") != s.state:
		http.Error(w, "This sign-in answer is not for this sign-in.", http.StatusBadRequest)
		return
	case q.Get("error") != "":
		res.err = fmt.Errorf("the identity provider refused the sign-in: %s %s", q.Get("error"), q.Get("error_description"))
	case q.Get("code") == "":
		res.err = errors.New("the identity provider's answer holds no code")
	default:
		res.code = q.Get("code")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if res.err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "<html><body><h1>Sign-in failed</h1><p>Return to the terminal.</p></body></html>")
	} else {
		_, _ = io.WriteString(w, "<html><body><h1>Signed in</h1><p>You can close this window and return to the terminal.</p></body></html>")
	}
	select {
	case s.done <- res:
	default:
	}
}

// Wait waits for the redirect and exchanges its code for a token.
func (s *SignIn) Wait(ctx context.Context) (*Token, error) {
	defer s.Close()
	var res result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res = <-s.done:
	}
	if res.err != nil {
		return nil, res.err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {res.code},
		"redirect_uri":  {s.redirect},
		"client_id":     {s.cfg.ClientID},
		"code_verifier": {s.verifier},
	}
	if s.cfg.Resource != "" {
		form.Set("resource", s.cfg.Resource)
	}
	return tokenRequest(ctx, s.client, s.ends.Token, form, s.cfg)
}

// Close stops listening.
func (s *SignIn) Close() {
	if s.srv != nil {
		_ = s.srv.Close()
	}
}

// Refresh renews a token with its refresh token.
func Refresh(ctx context.Context, client *http.Client, c Config, t *Token) (*Token, error) {
	if t.RefreshToken == "" {
		return nil, errors.New("the gateway sign-in has expired: sign in again with `sxh auth login`")
	}
	if client == nil {
		client = http.DefaultClient
	}
	ends, err := Discover(ctx, client, c)
	if err != nil {
		return nil, err
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.RefreshToken}, "client_id": {c.ClientID}}
	if c.Resource != "" {
		form.Set("resource", c.Resource)
	}
	nt, err := tokenRequest(ctx, client, ends.Token, form, c)
	if err != nil {
		return nil, err
	}
	if nt.RefreshToken == "" {
		nt.RefreshToken = t.RefreshToken
	}
	if nt.IDToken == "" && c.BearerTokenType != "access_token" {
		nt.IDToken = t.IDToken
	}
	nt.Gateway = t.Gateway
	return nt, nil
}

func tokenRequest(ctx context.Context, client *http.Client, endpoint string, form url.Values, c Config) (*Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader([]byte(form.Encode())))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the identity provider's token endpoint: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		AccessToken  string      `json:"access_token"`
		IDToken      string      `json:"id_token"`
		RefreshToken string      `json:"refresh_token"`
		ExpiresIn    json.Number `json:"expires_in"`
		Error        string      `json:"error"`
		Description  string      `json:"error_description"`
	}
	_ = json.Unmarshal(body, &r)
	t := &Token{AccessToken: r.AccessToken, IDToken: r.IDToken, RefreshToken: r.RefreshToken}
	if resp.StatusCode != http.StatusOK || t.Bearer(c) == "" {
		msg := strings.TrimSpace(r.Error + " " + r.Description)
		if msg == "" && resp.StatusCode == http.StatusOK {
			msg = "no " + bearerName(c) + " in the answer"
		}
		return nil, fmt.Errorf("the identity provider's token endpoint: HTTP %d: %s", resp.StatusCode, msg)
	}
	if n, err := r.ExpiresIn.Int64(); err == nil && n > 0 {
		t.ExpiresAt = time.Now().Add(time.Duration(n) * time.Second)
	}
	return t, nil
}

func bearerName(c Config) string {
	if c.BearerTokenType == "access_token" {
		return "access_token"
	}
	return "id_token"
}
