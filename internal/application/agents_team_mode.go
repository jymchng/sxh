package application

// A teammate's permission mode (Claude Code 2.1.337: functions Jto, ZVs,
// Wy, Bzn of its bundle; docs/cc-parity/knowledge/06-agents-and-background.md
// "Agent teams"). The rule is internal/teammode's. A teammate's session
// keeps three daemon-managed config keys: its own mode, whether a person
// picked it, and its lead's mode as last applied; its permission_mode is
// the mode in force, which every client and the permission checks read.
// It is worked out again when the lead's mode changes, when a person
// changes the teammate's mode, when its plan is approved, at its spawn
// and at each of its turns. Contract: docs/protocol/agents.md "Agent
// teams".

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/teammode"
	"github.com/sxh-io/sxh/internal/teams"
)

// FeatureTeammateMode is advertised in runtime.capabilities: a
// teammate's permission_mode follows its lead's, and its session config
// carries teammate_own_mode, teammate_mode_picked and teammate_lead_mode.
const FeatureTeammateMode = "teammate_mode_follow"

// initTeamMode registers the listeners that keep teammates' modes
// (called from initTeams).
func (m *AgentsModule) initTeamMode(s *Services) {
	s.OnEvent(event.SessionConfigChanged, m.onTeamLeadConfigChanged)
	s.OnEvent(event.TurnStarted, m.onTeammateTurnStarted)
}

// teammateModePicked makes mode, which a person or the teammate itself
// just set as config's permission_mode (prev before), the teammate's own
// mode. It returns the mode in force and leaves it in config; changed
// gains the keys that changed.
func teammateModePicked(config map[string]string, prev, mode string, changed map[string]any) string {
	if mode == "" {
		mode = PermissionModeDefault
	}
	eff := teammode.Change(config, mode, changed)
	if eff == mode && config[ConfigPermissionMode] == mode {
		return mode
	}
	config[ConfigPermissionMode] = eff
	if prev == "" {
		prev = PermissionModeDefault
	}
	if eff == prev {
		delete(changed, ConfigPermissionMode)
	} else {
		changed[ConfigPermissionMode] = eff
	}
	return eff
}

// spawnTeammateMode sets the mode keys of a new teammate's config: its
// spawn mode is its own, and it follows the lead from the start.
func (m *AgentsModule) spawnTeammateMode(ctx context.Context, lead *session.Session, cfg map[string]string) {
	own := cfg[ConfigPermissionMode]
	if own == "" {
		own = PermissionModeDefault
	}
	leadMode := PermissionModeDefault
	if mode, _, err := m.s.PermissionMode(ctx, lead.ID); err == nil {
		leadMode = string(mode)
	}
	cfg[teammode.KeyOwn] = own
	cfg[teammode.KeyLead] = leadMode
	delete(cfg, teammode.KeyPicked)
	cfg[ConfigPermissionMode] = teammode.Effective(own, leadMode, false)
}

// applyTeammateMode works out a teammate's mode in force again and
// stores it (session.config_changed by "team-lead" when it changed).
// own, when not empty, replaces the teammate's own mode first.
func (m *AgentsModule) applyTeammateMode(ctx context.Context, sess *session.Session, own string) {
	if sess == nil || sess.Config[ConfigTeammate] == "" || sess.ParentSessionID == "" || sess.Status.Terminal() {
		return
	}
	lead, _, err := m.s.PermissionMode(ctx, sess.ParentSessionID)
	if err != nil {
		return
	}
	if own == "" {
		own = sess.Config[teammode.KeyOwn]
	}
	if own == "" {
		// A teammate from before the keys existed: its mode was its own.
		own = sess.Config[ConfigPermissionMode]
	}
	if own == "" {
		own = PermissionModeDefault
	}
	eff := teammode.Effective(own, string(lead), sess.Config[teammode.KeyPicked] == "true")
	changes := map[string]string{teammode.KeyOwn: own, teammode.KeyLead: string(lead), ConfigPermissionMode: eff}
	same := true
	for k, v := range changes {
		same = same && sess.Config[k] == v
	}
	if same {
		return
	}
	err = m.s.sessionConfigureDaemon(ctx, sess.ID, changes, teams.LeadName)
	if err != nil && errors.Is(err, ErrInvalidConfig) && eff != PermissionModeDefault {
		// The mode is refused for this session (auto mode turned off,
		// say): it asks instead, and tries again at the next change.
		changes[ConfigPermissionMode] = PermissionModeDefault
		err = m.s.sessionConfigureDaemon(ctx, sess.ID, changes, teams.LeadName)
	}
	if err != nil && !errors.Is(err, ErrConflict) {
		m.s.log.Warn("teams: teammate mode", "session", sess.ID, "mode", eff, "err", err)
	}
}

// onTeamLeadConfigChanged passes a lead's change of mode (or of the
// settings that decide it) on to its teammates.
func (m *AgentsModule) onTeamLeadConfigChanged(ctx context.Context, env events.Envelope) {
	var p struct {
		Changed map[string]json.RawMessage `json:"changed"`
	}
	if json.Unmarshal(env.Payload, &p) != nil {
		return
	}
	relevant := false
	for k := range p.Changed {
		relevant = relevant || k == ConfigPermissionMode || k == ConfigSettings || k == ConfigManagedSettings
	}
	if !relevant {
		return
	}
	cfg, err := m.teamStore().Load(teams.Name(env.SessionID))
	if err != nil || cfg.LeadSessionID != env.SessionID {
		return // not a lead
	}
	for _, mem := range cfg.Members {
		if mem.SessionID == "" || mem.Name == teams.LeadName {
			continue
		}
		if sess, err := m.s.SessionGet(ctx, mem.SessionID); err == nil && sess.ParentSessionID == env.SessionID {
			m.applyTeammateMode(ctx, sess, "")
		}
	}
}

// onTeammateTurnStarted works a teammate's mode out again when it
// starts a turn: a change the daemon missed (a settings file that turned
// a mode off, a restart between a lead's change and its teammates') is
// applied before the turn's first tool call.
func (m *AgentsModule) onTeammateTurnStarted(ctx context.Context, env events.Envelope) {
	sess, err := m.s.SessionGet(ctx, env.SessionID)
	if err != nil || sess.Config[ConfigTeammate] == "" {
		return
	}
	m.applyTeammateMode(ctx, sess, "")
}
