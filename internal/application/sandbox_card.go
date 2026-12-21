package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/internal/settings"
)

// The sandbox's question about a blocked site (Claude Code 2.1.349,
// D349-43; texts and rule as 2.1.353's, D353-100, live:
// docs/cc-parity/captures/cc-2.1.353/sandbox-site-prompt): a sandboxed
// command that tries a site nobody allowed fails at once
// (sandbox.network_blocked); after the turn the terminal asks, and
// Ctrl+X O allows the site for the session, Ctrl+X Y always: the allow
// rule SandboxNetworkAccess(domain:<host>) in the project's local
// settings. Claude then goes on: it is told that the network filter
// allows the site and that it may retry what was blocked.
//
// "Always" is the rule and nothing else (2.1.353, D353-101): the site
// is not also put on the session's own list, so deleting the rule in
// /permissions ends the allowance at once, with no restart. The
// sandbox reads the rule with the settings (sandboxWithRules).

// TriggerSandboxNetworkAllow is the MetaTrigger of the turn the card's
// answer starts.
const TriggerSandboxNetworkAllow = "sandbox_network_allow"

// SandboxNetworkAllowResult is the outcome of SandboxNetworkAllow.
type SandboxNetworkAllowResult struct {
	Host  string `json:"host"`
	Scope string `json:"scope"`
	// TurnID is the turn that tells Claude ("" without retry).
	TurnID string `json:"turn_id,omitempty"`
}

// SandboxNetworkRule is the allow rule "always" saves for a site.
func SandboxNetworkRule(host string) string { return "SandboxNetworkAccess(domain:" + host + ")" }

// SandboxNetworkAllowText is what the model reads after the answer, for
// either scope (Claude Code 2.1.352 and 2.1.353, from the request of the
// turn that follows the key).
func SandboxNetworkAllowText(host string) string {
	return `The network filter now allows "` + host + `". You may retry what it blocked. Part of a command may have run already.`
}

// SandboxNetworkAllow answers the card: scope "session" or "local".
func (s *Services) SandboxNetworkAllow(ctx context.Context, sessionID, host, scope string, retry bool, by string) (*SandboxNetworkAllowResult, error) {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" || strings.ContainsAny(host, "*/: ") {
		return nil, invalidParams("host must be a plain host name")
	}
	if err := sandbox.ValidDomain(host, false); err != nil {
		return nil, invalidParams("host: %v", err)
	}
	if scope != "session" && scope != "local" {
		return nil, invalidParams(`scope must be "session" or "local"`)
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if scope == "local" {
		raw, _ := json.Marshal([]string{SandboxNetworkRule(host)})
		if _, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: sess.ID, Scope: string(settings.ScopeLocal),
			Key: settings.KeyAllow, Op: string(settings.OpAdd), Value: raw, By: by}); err != nil {
			return nil, err
		}
	}
	if scope == "session" {
		// In force at once, for the session's next commands. A site
		// allowed always is in force through its rule alone, so that it
		// ends with the rule.
		s.shellMod().sb.session(sess.ID).allowHost(host)
	}
	res := &SandboxNetworkAllowResult{Host: host, Scope: scope}
	if retry {
		id, err := s.deliverNotice(ctx, sess.ID, SandboxNetworkAllowText(host), SourceSystem,
			map[string]string{MetaTrigger: TriggerSandboxNetworkAllow})
		if err != nil {
			return res, fmt.Errorf("the host is allowed, but Claude was not told: %w", err)
		}
		res.TurnID = id
	}
	return res, nil
}
