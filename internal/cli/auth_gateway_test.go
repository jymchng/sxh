package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/gatewayidp"
)

// D347-05: `sxh auth login` signs in to the managed identity provider and
// stores the token for the gateway; without inferenceIdpOidc it stays
// unavailable.
func TestGatewayLogin(t *testing.T) {
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.URL.Path == "/token" && r.PostForm.Get("code") == "the-code" {
			_, _ = w.Write([]byte(`{"id_token":"idt","access_token":"at","refresh_token":"rt","expires_in":60}`))
			return
		}
		http.Error(w, "no", http.StatusBadRequest)
	}))
	defer idp.Close()
	file := credstore.NewFile(filepath.Join(t.TempDir(), "credentials.json"))
	oldStore, oldOpen := keyStore, openBrowser
	defer func() { keyStore, openBrowser = oldStore, oldOpen }()
	keyStore = func() *credstore.Store { return &credstore.Store{Primary: file} }
	openBrowser = func(target string) error {
		u, _ := url.Parse(target)
		q := u.Query()
		go func() {
			_, _ = http.Get(q.Get("redirect_uri") + "?code=the-code&state=" + url.QueryEscape(q.Get("state")))
		}()
		return nil
	}
	g := &config.GatewaySignIn{IdP: gatewayidp.Config{ClientID: "c", AuthorizationURL: idp.URL + "/authorize", TokenURL: idp.URL + "/token"}, BaseURL: "https://gw.example.com"}
	var out bytes.Buffer
	if err := gatewayLogin(context.Background(), &out, g); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Signed in to https://gw.example.com.") || !strings.Contains(out.String(), gatewayidp.CallbackPath) {
		t.Fatalf("output %q", out.String())
	}
	got, _, _ := file.Get(context.Background(), gatewayidp.StoreName)
	tok, err := gatewayidp.DecodeToken(got)
	if err != nil || tok.IDToken != "idt" || tok.Gateway != "https://gw.example.com" {
		t.Fatalf("stored %q", got)
	}
	g.Err = gatewayidp.ErrNeedsBaseURL
	if err := gatewayLogin(context.Background(), &out, g); err == nil || err.Error() != gatewayidp.ErrNeedsBaseURL {
		t.Fatalf("bad configuration: %v", err)
	}
}
