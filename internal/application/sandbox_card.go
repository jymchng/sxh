package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/internal/settings"
)

// The sandbox network card (Claude Code 2.1.349, D349-43): a sandboxed
// command that tries a host nobody allowed fails at once
// (sandbox.network_blocked); after the turn the terminal shows a card,
// and Ctrl+X O allows the host for the session, Ctrl+X Y always (a
// WebFetch(domain:<host>) rule in the project's local settings, the
// rule the mid-command prompt's "don't ask again" writes). Claude then
// goes on: it is told the network filter allows the host and may retry
// what it blocked.
//
// The texts the model reads are Claude Code's 2.1.351 strings ("The
// network filter now allows ", "reach this site. You may retry what it
// blocked. Part of a command may have run already."); how they join is
// inferred from the string table, not captured.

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

// SandboxNetworkAllowText is what the model reads after the card's
// answer.
func SandboxNetworkAllowText(host, scope string) string {
	where := "for the rest of this session"
	if scope == "local" {
		where = "in this project"
	}
	return "The network filter now allows " + host + " " + where + ", so commands can reach this site. You may retry what it blocked. Part of a command may have run already."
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
		raw, _ := json.Marshal([]string{"WebFetch(domain:" + host + ")"})
		if _, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: sess.ID, Scope: string(settings.ScopeLocal),
			Key: settings.KeyAllow, Op: string(settings.OpAdd), Value: raw, By: by}); err != nil {
			return nil, err
		}
	}
	// In force at once, for the session's next commands.
	s.shellMod().sb.session(sess.ID).allowHost(host)
	res := &SandboxNetworkAllowResult{Host: host, Scope: scope}
	if retry {
		id, err := s.deliverNotice(ctx, sess.ID, SandboxNetworkAllowText(host, scope), SourceSystem,
			map[string]string{MetaTrigger: TriggerSandboxNetworkAllow})
		if err != nil {
			return res, fmt.Errorf("the host is allowed, but Claude was not told: %w", err)
		}
		res.TurnID = id
	}
	return res, nil
}
