package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Plugin dependencies (Claude Code 2.1.339; docs plugins/dependencies):
// plugin.json's "dependencies" lists other plugins this one needs, as a
// name ("audit-logger"), an id ("audit-logger@shared") or an object
// {"name", "version", "marketplace"}. Installing a plugin installs and
// enables its dependencies at the same scope; enabling one enables its
// installed dependencies; disabling a plugin another enabled plugin
// needs is refused; a plugin whose dependency is missing, disabled or
// at a version outside its range does not load.

// Dependency is one entry of plugin.json's dependencies.
type Dependency struct {
	Name string `json:"name"`
	// Version is a node-semver range ("" = any version).
	Version string `json:"version,omitempty"`
	// Marketplace is where the dependency is resolved ("" = the
	// dependent plugin's own marketplace).
	Marketplace string `json:"marketplace,omitempty"`
}

// UnmarshalJSON reads a string ("name" or "name@marketplace") or an
// object.
func (d *Dependency) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		name, mk, _ := strings.Cut(s, "@")
		*d = Dependency{Name: name, Marketplace: mk}
		return nil
	}
	type plain Dependency
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return errors.New("must be a plugin name or an object with \"name\"")
	}
	*d = Dependency(p)
	if d.Marketplace == "" {
		if name, mk, ok := strings.Cut(d.Name, "@"); ok {
			d.Name, d.Marketplace = name, mk
		}
	}
	return nil
}

// ID is the dependency's plugin id, resolved in marketplace own when it
// names none ("" for a plugin without a marketplace: the name alone).
func (d Dependency) ID(own string) string {
	mk := d.Marketplace
	if mk == "" {
		mk = own
	}
	if mk == "" {
		return d.Name
	}
	return d.Name + "@" + mk
}

// Check vets one entry: a valid name and a readable range.
func (d Dependency) Check() error {
	if !ValidName(d.Name) {
		return fmt.Errorf("dependency %q is not a valid plugin name", d.Name)
	}
	if d.Version != "" {
		if _, err := ParseRange(d.Version); err != nil {
			return fmt.Errorf("dependency %q has an invalid version requirement among: %s", d.Name, d.Version)
		}
	}
	return nil
}

// Dependency error types (plugin list --json errorDetails[].type, as
// Claude Code names them).
const (
	DepUnsatisfied        = "dependency-unsatisfied"
	DepVersionUnsatisfied = "dependency-version-unsatisfied"
)

// DepError is a dependency a plugin lacks.
type DepError struct {
	Plugin string `json:"plugin"`
	Type   string `json:"type"`
	// Dependency is the id of the dependency.
	Dependency string `json:"dependency"`
	Message    string `json:"message"`
	// Cause ("not-found") and Required (the version range) are the
	// members Claude Code 2.1.358 adds under `plugin list --json` (live).
	Cause    string `json:"cause,omitempty"`
	Required string `json:"required,omitempty"`
}

// DepState is what CheckDependencies knows of an available plugin.
type DepState struct {
	Version string
	Enabled bool
}

// CheckDependencies vets the dependencies of a plugin (id, marketplace
// mk) against the plugins there are: available maps an id to its state;
// an id absent from it is not installed. Messages are Claude Code's
// (docs plugins/troubleshooting, "Dependency errors").
func CheckDependencies(id, mk string, deps []Dependency, available map[string]DepState) []DepError {
	var out []DepError
	for _, d := range deps {
		did := d.ID(mk)
		st, ok := available[did]
		if !ok && d.Marketplace == "" && mk == "" {
			// A plugin without a marketplace takes a dependency of that
			// name from any marketplace.
			if s, id, found := byName(available, d.Name); found {
				st, did, ok = s, id, true
			}
		}
		switch {
		case !ok:
			// Claude Code 2.1.358 (live).
			out = append(out, DepError{Plugin: id, Type: DepUnsatisfied, Dependency: did, Cause: "not-found",
				Message: fmt.Sprintf("Dependency %q is not installed — run `sxh plugin install %s`, or check that its marketplace is added", did, did)})
		case !st.Enabled:
			out = append(out, DepError{Plugin: id, Type: DepUnsatisfied, Dependency: did, Message: fmt.Sprintf("Dependency %q is disabled", did)})
		case d.Version != "":
			r, err := ParseRange(d.Version)
			if err != nil {
				out = append(out, DepError{Plugin: id, Type: DepVersionUnsatisfied, Dependency: did, Message: fmt.Sprintf("Plugin %q has an invalid version requirement among: %s", id, d.Version)})
				continue
			}
			v, err := ParseVersion(st.Version)
			if err != nil || !r.Match(v) {
				out = append(out, DepError{Plugin: id, Type: DepVersionUnsatisfied, Dependency: did, Required: d.Version, Message: fmt.Sprintf("Requires %q %s, installed %s", did, d.Version, st.Version)})
			}
		}
	}
	return out
}

func byName(available map[string]DepState, name string) (DepState, string, bool) {
	ids := make([]string, 0, len(available))
	for id := range available {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if n, _, _ := strings.Cut(id, "@"); n == name {
			return available[id], id, true
		}
	}
	return DepState{}, "", false
}
