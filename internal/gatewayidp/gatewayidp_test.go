package gatewayidp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, bad := range []string{`{}`, `{"clientId":"x"}`, `{"clientId":"x","authorizationUrl":"https://a"}`, `{"issuer":"https://i"}`} {
		if _, err := Parse(json.RawMessage(bad)); err == nil || err.Error() != ErrNeedsClient {
			t.Errorf("Parse(%s) = %v", bad, err)
		}
	}
	if _, err := Parse(json.RawMessage(`{"clientId":"x","issuer":"http://idp.example.com"}`)); err == nil {
		t.Error("an http issuer was accepted")
	}
	if _, err := Parse(json.RawMessage(`{"clientId":"x","issuer":"https://i","bearerTokenType":"jwt"}`)); err == nil {
		t.Error("an unknown bearerTokenType was accepted")
	}
	c, err := Parse(json.RawMessage(`{"clientId":"x","issuer":"https://i","scopes":["profile"],"appendOfflineAccess":true}`))
	if err != nil || c.scopes() != "openid profile offline_access" {
		t.Fatalf("Parse = %+v %v", c, err)
	}
	if err := CheckBaseURL(""); err == nil || err.Error() != ErrNeedsBaseURL {
		t.Errorf("CheckBaseURL(\"\") = %v", err)
	}
	if err := CheckBaseURL("http://gw.example.com"); err == nil {
		t.Error("an http gateway was accepted")
	}
	if CheckBaseURL("https://gw.example.com") != nil || CheckBaseURL("http://127.0.0.1:4000") != nil {
		t.Error("a good gateway was refused")
	}
}

// D347-05: the sign-in runs the authorization code flow with PKCE on
// http://127.0.0.1:<port>/gateway-sign-in/callback and keeps the ID token
// (or the access token) and its refresh token.
func TestSignInFlow(t *testing.T) {
	var gotForm url.Values
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{"issuer": idp.URL, "authorization_endpoint": idp.URL + "/authorize", "token_endpoint": idp.URL + "/token"})
		case "/token":
			_ = r.ParseForm()
			gotForm = r.PostForm
			w.Header().Set("Content-Type", "application/json")
			if r.PostForm.Get("grant_type") == "refresh_token" {
				_, _ = w.Write([]byte(`{"access_token":"at2","id_token":"id2","expires_in":3600}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"at1","id_token":"id1","refresh_token":"rt1","expires_in":3600}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()
	c := Config{ClientID: "cli", Issuer: idp.URL, Scopes: []string{"email"}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := Start(ctx, idp.Client(), c)
	if err != nil {
		t.Fatal(err)
	}
	au, _ := url.Parse(s.AuthURL())
	q := au.Query()
	if !strings.HasPrefix(s.AuthURL(), idp.URL+"/authorize?") || q.Get("client_id") != "cli" || q.Get("code_challenge_method") != "S256" ||
		q.Get("scope") != "openid email" || !strings.HasPrefix(q.Get("redirect_uri"), "http://127.0.0.1:") || !strings.HasSuffix(q.Get("redirect_uri"), CallbackPath) {
		t.Fatalf("authorization URL %s", s.AuthURL())
	}
	// A redirect for another sign-in is refused.
	if resp, err := http.Get(q.Get("redirect_uri") + "?code=x&state=other"); err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("foreign state: %v %v", resp, err)
	}
	go func() { _, _ = http.Get(q.Get("redirect_uri") + "?code=abc&state=" + url.QueryEscape(q.Get("state"))) }()
	tok, err := s.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Bearer(c) != "id1" || tok.RefreshToken != "rt1" || gotForm.Get("code") != "abc" || gotForm.Get("code_verifier") == "" || gotForm.Get("redirect_uri") != q.Get("redirect_uri") {
		t.Fatalf("token %+v form %v", tok, gotForm)
	}
	back, err := DecodeToken(tok.Encode())
	if err != nil || back.IDToken != "id1" {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	nt, err := Refresh(ctx, idp.Client(), c, tok)
	if err != nil || nt.Bearer(c) != "id2" || nt.RefreshToken != "rt1" || gotForm.Get("refresh_token") != "rt1" {
		t.Fatalf("refresh: %+v %v", nt, err)
	}
	if (&Token{AccessToken: "a"}).Bearer(Config{BearerTokenType: "access_token"}) != "a" {
		t.Fatal("access_token bearer")
	}
}
