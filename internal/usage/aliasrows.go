package usage

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers"
)

// SourceAlias is the source of a model.list row that stands for one of
// Claude Code's family aliases (feature model_aliases): its model is the
// alias ("opus"), resolved the model id it names now.
const SourceAlias = "alias"

// familyBlurbs are the descriptions of Claude Code 2.1.351's /model
// family rows (live picker, 2026-12-18: "Opus 5.5 · For complex work
// and everyday tasks · $4/$20 per Mtok").
var familyBlurbs = map[string]string{
	"opus":   "For complex work and everyday tasks",
	"fable":  "For your toughest challenges",
	"sonnet": "Most efficient for simpler tasks",
	"haiku":  "Fastest for quick answers",
}

// familyLabel is a family's name in the picker ("Opus").
func familyLabel(family string) string {
	return strings.ToUpper(family[:1]) + family[1:]
}

// familyRows are the /model rows of Claude Code's family aliases on a
// provider that serves them from Claude Code's table
// (Catalog.ClaudeFamilies), in Claude Code's order: Opus, Fable,
// Sonnet, Haiku. A row names its model as Claude Code 2.1.351 does:
//
//   - the built-in model: "Opus", "Opus 5.5 · For complex work and
//     everyday tasks";
//   - a model ANTHROPIC_DEFAULT_<FAMILY>_MODEL pins: its Claude name and
//     "Custom Sonnet model (claude-sonnet-4-6)", or its id and "Custom
//     Opus model"; ANTHROPIC_DEFAULT_<FAMILY>_MODEL_NAME and
//     _DESCRIPTION replace the two.
//
// def is the provider's default model: the Opus row stands for it when
// it is opus or opus[1m] (Claude Code's "default").
func (m *Module) familyRows(ctx context.Context, provider, def string, levels []string) []dto.Model {
	lookup := netx.LookupFor(ctx)
	get := func(name string) string {
		v, _ := lookup(name)
		return strings.TrimSpace(v)
	}
	var out []dto.Model
	for _, fam := range claudemodel.Families {
		id, ok := m.catalog.ResolveAlias(ctx, provider, fam, false)
		if !ok || id == "" {
			continue
		}
		info, _, _ := m.catalog.Resolve(ctx, provider, id)
		d := modelDTO(info, def == id || (fam == "opus" && def == id+claudemodel.Long), levels)
		d.Model, d.Resolved, d.Source = fam, id, SourceAlias
		d.Aliases = []string{fam}
		name := id
		if cm, ok := ccprompt.LookupClaudeModel(id); ok {
			name = cm.Name
		}
		if id == claudemodel.FamilyModel(fam) {
			d.Display = familyLabel(fam)
			d.Description = name + " · " + familyBlurbs[fam]
		} else {
			d.Display = name
			d.Description = "Custom " + familyLabel(fam) + " model"
			if name != id {
				d.Description += " (" + id + ")"
			}
		}
		env := claudemodel.FamilyEnv(fam)
		if get(env) != "" {
			if v := get(env + "_NAME"); v != "" {
				d.Display = v
			}
			if v := get(env + "_DESCRIPTION"); v != "" {
				d.Description = v
			}
		}
		out = append(out, d)
	}
	return out
}

// withFamilyRows puts a provider's family rows first and leaves out the
// default model's own row, which they and the default row stand for
// (Claude Code lists Default, Opus, Fable, Sonnet, Haiku).
func withFamilyRows(rows []dto.Model, ms []providers.ModelInfo, def string, levels []string) []dto.Model {
	out := append([]dto.Model(nil), rows...)
	for _, mi := range ms {
		if mi.Source == providers.SourceDefault {
			continue
		}
		out = append(out, modelDTO(mi, mi.ID == def || hasAlias(mi, def), levels))
	}
	return out
}
