package client

import (
	"context"
	"time"
)

// SandboxCapability is the "sandbox" entry of runtime.capabilities.
type SandboxCapability struct {
	Enabled bool `json:"enabled"`
	// Available: with Probed the sandbox started once; without it only
	// the required programs were found.
	Available bool     `json:"available"`
	Probed    bool     `json:"probed"`
	Platform  string   `json:"platform"`
	Backend   string   `json:"backend"`
	Tested    bool     `json:"tested"`
	Missing   []string `json:"missing"`
	Errors    []string `json:"errors"`
}

// SandboxDependency is one external program the sandbox uses.
type SandboxDependency struct {
	Name     string `json:"name"`
	Path     string `json:"path,omitempty"`
	Found    bool   `json:"found"`
	Required bool   `json:"required"`
	Version  string `json:"version,omitempty"`
	Purpose  string `json:"purpose"`
	Install  string `json:"install,omitempty"`
}

// SandboxBlocked is a host the sandbox's network proxy refused.
type SandboxBlocked struct {
	Host   string    `json:"host"`
	Port   int       `json:"port"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	Count  int       `json:"count"`
}

// SandboxStatus is the result of sandbox.status (docs/protocol/sandbox.md).
type SandboxStatus struct {
	Platform                 string              `json:"platform"`
	Backend                  string              `json:"backend"`
	Available                bool                `json:"available"`
	Tested                   bool                `json:"tested"`
	Dependencies             []SandboxDependency `json:"dependencies"`
	Errors                   []string            `json:"errors"`
	Warnings                 []string            `json:"warnings"`
	Enabled                  bool                `json:"enabled"`
	Active                   bool                `json:"active"`
	Missing                  []string            `json:"missing"`
	AutoAllow                bool                `json:"auto_allow"`
	AllowUnsandboxedCommands bool                `json:"allow_unsandboxed_commands"`
	FailIfUnavailable        bool                `json:"fail_if_unavailable"`
	ExcludedCommands         []string            `json:"excluded_commands"`
	Network                  struct {
		Mode           string           `json:"mode"`
		AllowedDomains []string         `json:"allowed_domains"`
		DeniedDomains  []string         `json:"denied_domains"`
		Proxy          string           `json:"proxy,omitempty"`
		Blocked        []SandboxBlocked `json:"blocked"`
		// Asks: a host off the allow list is put to the user;
		// SessionHosts are the hosts allowed for the named session.
		Asks         bool     `json:"asks"`
		SessionHosts []string `json:"session_hosts,omitempty"`
	} `json:"network"`
	Filesystem struct {
		AllowWrite []string `json:"allow_write"`
		Protected  []string `json:"protected"`
		Hidden     []string `json:"hidden"`
	} `json:"filesystem"`
	SessionID    string   `json:"session_id,omitempty"`
	WritableDirs []string `json:"writable_dirs,omitempty"`
	Tmpdir       string   `json:"tmpdir,omitempty"`
	// Violations are the named session's last sandbox violations (at
	// most 100) and ViolationsTotal their count since the session began.
	Violations      []SandboxViolation `json:"violations,omitempty"`
	ViolationsTotal int                `json:"violations_total,omitempty"`
}

// SandboxViolation is one operation the sandbox refused: "deny
// network-outbound example.com:443 (user denied)", "deny openat /etc/x".
type SandboxViolation struct {
	Line    string    `json:"line"`
	Command string    `json:"command,omitempty"`
	At      time.Time `json:"at"`
}

// SandboxStatus reports the command sandbox; with a session id also
// where that session's sandboxed commands may write.
func (c *Client) SandboxStatus(ctx context.Context, sessionID string) (*SandboxStatus, error) {
	params := map[string]any{}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	var out SandboxStatus
	if err := c.Do(ctx, "sandbox.status", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
