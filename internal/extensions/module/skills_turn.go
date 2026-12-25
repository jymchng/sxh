package extmodule

import (
	"context"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// What a skill sets for the turn that runs it (Claude Code 2.1.339,
// captured from `claude -p /skill`): the frontmatter's model is the
// model of the turn's requests, its allowed-tools are allowed without a
// prompt and its disallowed-tools denied while the turn runs. The same
// holds from the moment the model loads a skill with the Skill tool
// (its contextModifier), for the rest of that turn.

// turnSkill is what a running turn's skills set.
type turnSkill struct {
	// resolved: the turn's own command (turn.submit {command}) was
	// looked up.
	resolved    bool
	model       string
	allow, deny []string
	// trusted: those of allow that hold under
	// allowManagedPermissionRulesOnly (managed_grants.go).
	trusted []string
}

// addTurnSkill applies a skill of a session's view to a running turn.
func (m *Module) addTurnSkill(snap *snapshot, turnID string, sk extensions.Skill) {
	trusted := m.trustedGrants(snap, sk)
	if turnID == "" || (sk.Model == "" && len(sk.AllowedTools) == 0 && len(sk.DisallowedTools) == 0) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := m.turnSkillLocked(turnID)
	if sk.Model != "" {
		ts.model = sk.Model
	}
	ts.allow = append(ts.allow, sk.AllowedTools...)
	ts.trusted = append(ts.trusted, trusted...)
	ts.deny = append(ts.deny, sk.DisallowedTools...)
}

func (m *Module) turnSkillLocked(turnID string) *turnSkill {
	if m.turnSkills == nil {
		m.turnSkills = map[string]*turnSkill{}
	}
	ts := m.turnSkills[turnID]
	if ts == nil {
		ts = &turnSkill{}
		m.turnSkills[turnID] = ts
	}
	return ts
}

func (m *Module) clearTurnSkill(turnID string) {
	m.mu.Lock()
	delete(m.turnSkills, turnID)
	m.mu.Unlock()
}

// turnSkillOf returns what the skills of a turn set, looking up the
// turn's own command the first time.
func (m *Module) turnSkillOf(ctx context.Context, sessionID, turnID string) turnSkill {
	if turnID == "" || sessionID == "" {
		return turnSkill{}
	}
	m.mu.Lock()
	ts := m.turnSkillLocked(turnID)
	resolved := ts.resolved
	ts.resolved = true
	cur := *ts
	m.mu.Unlock()
	if resolved {
		return cur
	}
	tr, err := m.app.TurnLookup(ctx, turnID)
	if err != nil || tr.SessionID != sessionID || tr.Status.Terminal() {
		if err != nil || tr.Status.Terminal() {
			m.clearTurnSkill(turnID)
		}
		return cur
	}
	name, _, ok := tr.Command()
	if !ok {
		return cur
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return cur
	}
	sk, found := snap.skill(name)
	if !found {
		for _, c := range commandSkills(snap) {
			if c.Name == name {
				sk, found = c, true
			}
		}
		for _, c := range snap.commands {
			if !found && c.Name == name {
				sk, found = extensions.Skill{Name: c.Name, Model: c.Model, AllowedTools: c.AllowedTools, Withheld: c.Withheld, WithheldReason: c.WithheldReason,
					Scope: c.Scope, Source: c.Source, Untrusted: c.Untrusted}, true
			}
		}
	}
	if !found || sk.Fork {
		return cur
	}
	m.noteWithheld(sessionID, sk.Name, sk.Scope, sk.Source, sk.Withheld, sk.WithheldReason)
	m.addTurnSkill(snap, turnID, sk)
	m.mu.Lock()
	defer m.mu.Unlock()
	return *m.turnSkillLocked(turnID)
}

// turnRules implements permissions.TurnRulesFunc.
func (m *Module) turnRules(ctx context.Context, sessionID, turnID string) permissions.TurnRules {
	ts := m.turnSkillOf(ctx, sessionID, turnID)
	return permissions.TurnRules{Allow: ts.allow, Deny: ts.deny, Trusted: ts.trusted}
}

// skillModelHook sends the turn's requests to the model its skill
// names.
func (m *Module) skillModelHook(ctx context.Context, cs *agent.CallState) error {
	ts := m.turnSkillOf(ctx, cs.SessionID, cs.TurnID)
	if ts.model == "" {
		return nil
	}
	if model := m.app.SkillModel(ctx, cs.SessionID, ts.model); model != "" {
		cs.Request.Model = model
	}
	return nil
}
