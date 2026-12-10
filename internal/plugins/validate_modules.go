package plugins

import (
	"path/filepath"

	"github.com/sxh-io/sxh/internal/modjs"
)

// ModuleValidation is what `plugin validate` reports about a plugin's
// hooks module: the static scan's report lines (Claude Code's notes
// under "Validating hooks: <hooks.json>") and its refusals.
type ModuleValidation struct {
	HooksFile string   `json:"file"`
	Module    string   `json:"module"` // "./register.tsx", as hooks.json writes it
	Notes     []string `json:"notes"`
	Errors    []string `json:"errors"`
	// Uses is what plugin.register hears about the module.
	Uses *modjs.Report `json:"-"`
}

// ValidateModule scans p's hooks module; nil when p has none.
func ValidateModule(p *Plugin) *ModuleValidation {
	mod, err := HooksModule(p)
	hooksFile := filepath.Join(p.Dir, "hooks", "hooks.json")
	if err != nil {
		return &ModuleValidation{HooksFile: hooksFile, Errors: []string{err.Error()}}
	}
	if mod == "" {
		return nil
	}
	rel, _ := filepath.Rel(filepath.Dir(hooksFile), mod)
	label := "./" + filepath.ToSlash(rel)
	v := &ModuleValidation{HooksFile: hooksFile, Module: label, Notes: []string{}, Errors: []string{}}
	r := modjs.Scan(p.Dir, mod)
	v.Uses = r
	for _, is := range r.Issues {
		v.Errors = append(v.Errors, label+": "+is.String())
	}
	if len(r.Issues) == 0 {
		v.Notes = r.Lines(label)
	}
	return v
}

func hasHooksModule(p *Plugin) bool {
	m, err := HooksModule(p)
	return m != "" || err != nil
}
