package config

import (
	"fmt"
	"strings"
)

// AutoMode configures the classifier of the "auto" permission mode. It
// mirrors Claude Code's autoMode settings block; the settings files
// (autoMode.*) add to it, this file being the lowest layer.
//
// The four lists are plain sentences the classifier reads. A list that
// is not set uses the built-in rules; a list that is set replaces them,
// unless it holds the entry "$defaults", which stands for the built-in
// entries at that position.
type AutoMode struct {
	// Allow lists exceptions: actions that run although a soft_deny rule
	// matches.
	Allow []string `json:"allow,omitempty"`
	// SoftDeny lists destructive or irreversible actions, blocked unless
	// the user asked for them.
	SoftDeny []string `json:"soft_deny,omitempty"`
	// HardDeny lists security boundaries, blocked whatever the user said.
	HardDeny []string `json:"hard_deny,omitempty"`
	// Environment describes the setup: trusted repositories, domains,
	// buckets and services.
	Environment []string `json:"environment,omitempty"`
	// ClassifyAllShell: no allow rule answers for a shell command in
	// auto mode; every command that is not read-only is reviewed.
	ClassifyAllShell bool `json:"classify_all_shell,omitempty"`
	// UseDuringPlan: plan mode sends what it would ask about to the
	// classifier (default true; Claude Code's useAutoModeDuringPlan).
	UseDuringPlan *bool `json:"use_during_plan,omitempty"`
	// Provider and Model select the classifier model; empty means the
	// session's provider and model.
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// Timeout bounds one review, both stages together (default 60s).
	Timeout Duration `json:"timeout,omitempty"`
}

// PlanUsesAuto reports the use_during_plan setting (default true).
func (a AutoMode) PlanUsesAuto() bool { return a.UseDuringPlan == nil || *a.UseDuringPlan }

func init() { RegisterValidator("auto_mode", validateAutoMode) }

func validateAutoMode(c *Config) error {
	for name, list := range map[string][]string{
		"allow": c.AutoMode.Allow, "soft_deny": c.AutoMode.SoftDeny,
		"hard_deny": c.AutoMode.HardDeny, "environment": c.AutoMode.Environment,
	} {
		for i, e := range list {
			if strings.TrimSpace(e) == "" {
				return fmt.Errorf("auto_mode.%s[%d] is empty", name, i)
			}
		}
	}
	if c.AutoMode.Timeout.D() < 0 {
		return fmt.Errorf("auto_mode.timeout must not be negative")
	}
	return nil
}
