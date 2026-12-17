package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/gatewayidp"
)

// D347-05: the providers of the managed gateway send the sign-in's token
// as a Bearer, ask for `sxh auth login` without one, and refresh an
// expired one with its refresh token.
func TestGatewayAuth(t *testing.T) {
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.URL.Path != "/token" || r.PostForm.Get("refresh_token") != "rt" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"id_token":"fresh","expires_in":3600}`))
	}))
	defer idp.Close()
	file := credstore.NewFile(filepath.Join(t.TempDir(), "credentials.json"))
	store := &credstore.Store{Primary: file}
	keys := newKeyStore(func() *credstore.Store { return store })
	cfg := &config.Config{GatewaySignIn: &config.GatewaySignIn{
		IdP:     gatewayidp.Config{ClientID: "c", AuthorizationURL: idp.URL + "/authorize", TokenURL: idp.URL + "/token"},
		BaseURL: "https://gw.example.com",
	}}
	g := newGatewayAuth(cfg, keys)
	ctx := context.Background()
	if _, err := g.key()(ctx, false); err == nil || !strings.Contains(err.Error(), "sxh auth login") {
		t.Fatalf("signed out: %v", err)
	}
	tok := &gatewayidp.Token{IDToken: "old", RefreshToken: "rt", ExpiresAt: time.Now().Add(-time.Hour), Gateway: "https://gw.example.com"}
	if _, _, err := store.Set(ctx, gatewayidp.StoreName, tok.Encode(), ""); err != nil {
		t.Fatal(err)
	}
	h, err := g.headers(ctx, true)
	if err != nil || h.Get("Authorization") != "Bearer fresh" {
		t.Fatalf("headers %v %v", h, err)
	}
	if k, err := g.key()(ctx, false); err != nil || k != "" {
		t.Fatalf("key %q %v", k, err)
	}
	got, _, _ := file.Get(ctx, gatewayidp.StoreName)
	if back, err := gatewayidp.DecodeToken(got); err != nil || back.IDToken != "fresh" || back.RefreshToken != "rt" {
		t.Fatalf("stored %q %v", got, err)
	}
	// A token for another gateway is not sent.
	other := &gatewayidp.Token{IDToken: "x", Gateway: "https://elsewhere.example.com"}
	_, _, _ = store.Set(ctx, gatewayidp.StoreName, other.Encode(), "")
	if _, err := g.headers(ctx, true); err == nil {
		t.Fatal("a token for another gateway was sent")
	}
}
