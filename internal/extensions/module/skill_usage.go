package extmodule

import (
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Skill usage, as Claude Code keeps it in its global state file:
// "skillUsage": {"<name>": {"usageCount": n, "lastUsedAt": <unix ms>}}.
// /skills shows it ("never used", "2× today").

const skillUsageKey = "skillUsage"

// SkillUsage is one skill's entry.
type SkillUsage struct {
	UsageCount int   `json:"usageCount"`
	LastUsedAt int64 `json:"lastUsedAt"`
}

// noteSkillUsed counts one run of a skill.
func (m *Module) noteSkillUsed(name string) {
	if name == "" || !m.Home.Valid() {
		return
	}
	err := m.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		usage := map[string]SkillUsage{}
		_ = json.Unmarshal(g.Raw(skillUsageKey), &usage)
		u := usage[name]
		u.UsageCount++
		u.LastUsedAt = time.Now().UnixMilli()
		usage[name] = u
		raw, err := json.Marshal(usage)
		if err != nil {
			return err
		}
		g.SetRaw(skillUsageKey, raw)
		return nil
	})
	if err != nil {
		m.app.Logger().Debug("extensions: skill usage not recorded", "skill", name, "err", err)
	}
}

// skillUsage reads the usage of every skill.
func (m *Module) skillUsage() map[string]SkillUsage {
	usage := map[string]SkillUsage{}
	if !m.Home.Valid() {
		return usage
	}
	if g, err := m.Home.ReadGlobal(); err == nil && g != nil {
		_ = json.Unmarshal(g.Raw(skillUsageKey), &usage)
	}
	return usage
}
