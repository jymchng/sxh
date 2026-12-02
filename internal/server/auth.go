package server

import (
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
)

// Authorizer maps bearer tokens to transport roles. When no tokens are
// configured, authentication is disabled and local connections are
// trusted as admin (documented default for local development).
type Authorizer struct {
	tokens  map[string]attachment.Role
	enabled bool
}

// NewAuthorizer builds the authorizer from configuration.
func NewAuthorizer(cfg config.Auth) *Authorizer {
	a := &Authorizer{tokens: map[string]attachment.Role{}, enabled: len(cfg.Tokens) > 0}
	for tok, role := range cfg.Tokens {
		if r, err := attachment.ParseRole(role); err == nil {
			a.tokens[tok] = r
		}
	}
	return a
}

// Enabled reports whether token authentication is required.
func (a *Authorizer) Enabled() bool { return a.enabled }

// RoleFor resolves a bearer token. ok=false means unknown token.
func (a *Authorizer) RoleFor(token string) (attachment.Role, bool) {
	if !a.enabled {
		return attachment.Admin, true
	}
	if r, ok := a.tokens[token]; ok {
		return r, true
	}
	return attachment.Observer, false
}

// AnonymousRole is the role of an unauthenticated connection. With auth
// disabled this is admin (local trust); with auth enabled it is observer
// (upgrade via runtime.auth).
func (a *Authorizer) AnonymousRole() attachment.Role {
	if !a.enabled {
		return attachment.Admin
	}
	return attachment.Observer
}

// BearerToken extracts a bearer token from an Authorization header value.
func BearerToken(header string) string {
	h := strings.TrimSpace(header)
	const prefix = "Bearer "
	if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	return ""
}
