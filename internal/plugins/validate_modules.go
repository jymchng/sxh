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
	// Findings are the errors as the report lists them.
	Findings []Finding `json:"-"`
	// Uses is what plugin.register hears about the module.
	Uses *modjs.Report `json:"-"`
}

// ValidateModule scans p's hooks module; nil when p has none.
func ValidateModule(p *Plugin) *ModuleValidation {
	mod, err := HooksModule(p)
	hooksFile := filepath.Join(p.Dir, "hooks", "hooks.json")
	if err != nil {
		return &ModuleValidation{HooksFile: hooksFile, Errors: []string{err.Error()}, Findings: []Finding{newFinding("modules", err.Error())}}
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
		v.Findings = append(v.Findings, newFinding("modules."+label, p.Name+": "+is.String()))
	}
	if len(r.Issues) == 0 {
		v.Notes = r.Lines(label)
	}
	return v
}

// addModuleReport lists the hooks module's scan with the checked files,
// as Claude Code 2.1.358 does (live, capture
// cc-2.1.358/extensions-runtime, cases md1 and md2): under "Validating
// hooks: <hooks.json>", an error as `modules.<path>: <plugin>: <text>`.
func addModuleReport(r *Report, p *Plugin) {
	m := r.Module
	entry := -1
	for i, c := range r.Contents {
		if c.File == m.HooksFile && c.Type == "hooks" {
			entry = i
		}
	}
	if entry < 0 {
		r.Contents = append(r.Contents, FileReport{File: m.HooksFile, Type: "hooks", Errors: []Finding{}, Warnings: []Finding{}, Notes: []string{}})
		entry = len(r.Contents) - 1
	}
	c := &r.Contents[entry]
	c.Errors = append(c.Errors, m.Findings...)
	c.Notes = append(c.Notes, m.Notes...)
	c.Module = m
}

func hasHooksModule(p *Plugin) bool {
	m, err := HooksModule(p)
	return m != "" || err != nil
}
