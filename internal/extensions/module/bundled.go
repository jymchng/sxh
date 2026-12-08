package extmodule

import (
	"context"
	"os"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/extensions"
)

const keyDisableBundledSkills = "disableBundledSkills"

// withBundledSkills adds the bundled skills a session is offered
// (extensions/bundled.go) to its snapshot, after the user's and the
// project's skills: a skill of the same name there wins, except over a
// bundled skill closed to repositories, which a project skill cannot
// take. disableBundledSkills and CLAUDE_CODE_DISABLE_BUNDLED_SKILLS
// remove them all, as in Claude Code 2.1.337.
func (m *Module) withBundledSkills(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off || sessionID == "" || bundledOff() {
		return snap
	}
	if s := m.sessionSettings(ctx, sessionID); s != nil {
		if off, _ := s.Bool(keyDisableBundledSkills); off {
			return snap
		}
	}
	list := extensions.OfferedBundledSkills(ctx, sessionID)
	if len(list) == 0 {
		return snap
	}
	cp := *snap
	cp.skills = nil
	closed := map[string]bool{}
	for _, b := range list {
		if b.ClosedToRepositories {
			closed[b.Name] = true
		}
	}
	taken := map[string]bool{}
	for _, sk := range snap.skills {
		if closed[sk.Name] && sk.Scope == extensions.ScopeProject {
			continue
		}
		taken[sk.Name] = true
		cp.skills = append(cp.skills, sk)
	}
	for _, b := range list {
		if !taken[b.Name] {
			cp.skills = append(cp.skills, b)
		}
	}
	sort.SliceStable(cp.skills, func(i, j int) bool { return cp.skills[i].Name < cp.skills[j].Name })
	return &cp
}

func bundledOff() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CLAUDE_CODE_DISABLE_BUNDLED_SKILLS"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
