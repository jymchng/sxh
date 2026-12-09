package usage

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/settings"
)

// applyPickerSettings shapes a session's model.list as Claude Code
// 2.1.337 shapes its /model picker: models the settings do not allow
// (availableModels, deniedModels) are left out, and modelPicker's rows
// follow the built-in list in their order, with their labels, or replace
// it (replaceBuiltInOptions: only the default row stays). availableModels
// applies to the rows too.
func (m *Module) applyPickerSettings(ctx context.Context, out *dto.ModelListResult, snap *settings.Snapshot) {
	kept := out.Models[:0]
	for _, mod := range out.Models {
		isDef := mod.Provider == out.Default.Provider && mod.Model == out.Default.Model
		if mod.SupportsEffort {
			mod.MaxEffort = snap.MaxEffort(mod.Model)
		}
		if ok, _ := snap.ModelAllowed(mod.Model, isDef); ok {
			kept = append(kept, mod)
		}
	}
	out.Models = kept
	raw, _ := snap.Lookup("modelPicker")
	pk, ok := raw.(map[string]any)
	if !ok {
		return
	}
	picker := &dto.ModelPicker{Options: []dto.ModelPickerOption{}}
	picker.ReplaceBuiltIn, _ = pk["replaceBuiltInOptions"].(bool)
	opts, _ := pk["options"].([]any)
	var rows []dto.Model
	for _, o := range opts {
		row, _ := o.(map[string]any)
		ref, _ := row["model"].(string)
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		p, id := m.catalog.ResolveRef(ctx, out.Default.Provider, ref)
		if p == "" || id == "" {
			continue
		}
		info, _, _ := m.catalog.Resolve(ctx, p, id)
		if info.ID != "" {
			id = info.ID
		}
		if ok, _ := snap.ModelAllowed(id, false); !ok {
			continue
		}
		opt := dto.ModelPickerOption{Model: ref, Provider: p, Resolved: id}
		opt.Label, _ = row["label"].(string)
		opt.Description, _ = row["description"].(string)
		opt.BehavesAs, _ = row["behavesAs"].(string)
		picker.Options = append(picker.Options, opt)
		md := dto.Model{Provider: p, Model: id}
		for _, have := range out.Models {
			if have.Provider == p && have.Model == id {
				md = have
				break
			}
		}
		md.Default = false
		if opt.Label != "" {
			md.Display = opt.Label
		}
		md.Description, md.BehavesAs, md.Source = opt.Description, opt.BehavesAs, "picker"
		rows = append(rows, md)
	}
	out.Picker = picker
	// A built-in entry a row names is shown once, as the row.
	inRows := map[string]bool{}
	for _, r := range rows {
		inRows[r.Provider+"/"+r.Model] = true
	}
	builtIn := out.Models[:0]
	for _, mod := range out.Models {
		isDef := mod.Provider == out.Default.Provider && mod.Model == out.Default.Model
		if !inRows[mod.Provider+"/"+mod.Model] && (isDef || !picker.ReplaceBuiltIn) {
			builtIn = append(builtIn, mod)
		}
	}
	out.Models = append(builtIn, rows...)
}
