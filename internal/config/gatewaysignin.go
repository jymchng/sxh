package config

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/gatewayidp"
)

// GatewaySignIn is company sign-in through device management (Claude
// Code 2.1.347): the managed settings' inferenceIdpOidc and the
// ANTHROPIC_BASE_URL of the same managed settings' env. People sign in
// with `sxh auth login`; the identity provider's token is then the only
// credential sent to that gateway (internal/gatewayidp).
type GatewaySignIn struct {
	IdP     gatewayidp.Config
	BaseURL string
	// Err says why the configuration cannot be used ("" = usable).
	Err string
}

// GatewaySignInFrom reads inferenceIdpOidc from the managed sources only
// (Claude Code: "Honored only from MDM or managed-settings.json; ignored
// in user, project and remote-delivered settings"), with the
// ANTHROPIC_BASE_URL of the managed env; a policy helper's output is
// not read for it. nil when no managed source sets it.
func GatewaySignInFrom(sources []Source) *GatewaySignIn {
	var raw json.RawMessage
	base := ""
	for _, s := range sources {
		if s.Label != SourceManaged || s.PolicyHelper {
			continue
		}
		var doc struct {
			IdP json.RawMessage   `json:"inferenceIdpOidc"`
			Env map[string]string `json:"env"`
		}
		if json.Unmarshal(s.Doc, &doc) != nil {
			continue
		}
		if len(doc.IdP) > 0 && string(doc.IdP) != "null" {
			raw = doc.IdP
		}
		if v, ok := doc.Env["ANTHROPIC_BASE_URL"]; ok {
			base = strings.TrimSpace(v)
		}
	}
	if raw == nil {
		return nil
	}
	g := &GatewaySignIn{BaseURL: strings.TrimSuffix(base, "/")}
	idp, err := gatewayidp.Parse(raw)
	if err != nil {
		g.Err = err.Error()
		return g
	}
	g.IdP = idp
	if err := gatewayidp.CheckBaseURL(base); err != nil {
		g.Err = err.Error()
	}
	return g
}

// Usable reports a configuration people can sign in with.
func (g *GatewaySignIn) Usable() bool { return g != nil && g.Err == "" }

// markGatewaySignIn makes the Anthropic providers that send to the
// gateway use the sign-in, and, with no provider configured, makes the
// default provider the gateway's.
func markGatewaySignIn(c *Config) {
	g := c.GatewaySignIn
	if !g.Usable() {
		return
	}
	for name, pc := range c.Providers.Registry {
		if pc.Type == "anthropic" && strings.TrimSuffix(pc.BaseURLFrom(nil), "/") == g.BaseURL {
			pc.GatewaySignIn = true
			c.Providers.Registry[name] = pc
		}
	}
}
