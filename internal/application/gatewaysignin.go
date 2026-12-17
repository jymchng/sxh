package application

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/gatewayidp"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// gatewayAuth supplies the sign-in's token to the providers that send to
// the managed gateway (config.GatewaySignIn): "Authorization: Bearer"
// with the ID token (or the access token), refreshed when it expires or
// the gateway answers 401 or 403. It is their only credential.
type gatewayAuth struct {
	cfg  *config.GatewaySignIn
	keys *keyStore
	mu   sync.Mutex
	tok  *gatewayidp.Token // the latest token, ahead of the store's cache
}

func newGatewayAuth(cfg *config.Config, keys *keyStore) *gatewayAuth {
	if !cfg.GatewaySignIn.Usable() {
		return nil
	}
	return &gatewayAuth{cfg: cfg.GatewaySignIn, keys: keys}
}

func (g *gatewayAuth) notSignedIn() error {
	return fmt.Errorf("You are not signed in to %s. Run `sxh auth login` in a terminal to sign in through your organization's identity provider.", g.cfg.BaseURL)
}

// token returns a usable token; renew forces a refresh.
func (g *gatewayAuth) token(ctx context.Context, renew bool) (*gatewayidp.Token, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	tok := g.tok
	if st := g.keys.Lookup(ctx, gatewayidp.StoreName, renew); st.Key != "" {
		if t, err := gatewayidp.DecodeToken(st.Key); err == nil && (tok == nil || renew || t.Encode() != tok.Encode() && !t.Expired(time.Now())) {
			tok = t
		}
	} else if renew {
		tok = nil // signed out
	}
	if tok == nil || tok.Gateway != g.cfg.BaseURL {
		g.tok = nil
		return nil, g.notSignedIn()
	}
	if renew || tok.Expired(time.Now()) {
		nt, err := gatewayidp.Refresh(ctx, netx.ClientFor(ctx, 0), g.cfg.IdP, tok)
		if err != nil {
			return nil, fmt.Errorf("the gateway sign-in could not be renewed (%v): run `sxh auth login`", err)
		}
		if g.keys != nil {
			_, _, _ = g.keys.open().Set(ctx, gatewayidp.StoreName, nt.Encode(), g.cfg.BaseURL)
		}
		tok = nt
	}
	g.tok = tok
	return tok, nil
}

// key is the providers' key function: no key, or the sign-in's error.
func (g *gatewayAuth) key() providers.KeyFunc {
	return func(ctx context.Context, _ bool) (string, error) {
		if _, err := g.token(ctx, false); err != nil {
			return "", err
		}
		return "", nil
	}
}

// headers is the providers' header helper: the bearer token.
func (g *gatewayAuth) headers(ctx context.Context, refresh bool) (http.Header, error) {
	tok, err := g.token(ctx, refresh)
	if err != nil {
		return nil, err
	}
	return http.Header{"Authorization": {"Bearer " + tok.Bearer(g.cfg.IdP)}}, nil
}
