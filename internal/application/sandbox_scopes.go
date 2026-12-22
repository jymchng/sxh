package application

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
)

// Which settings files may set which sandbox key, as Claude Code 2.1.337
// (the notes of its settings schema). The project's files (project and
// local scope) are the untrusted ones: a repository must not loosen the
// sandbox its commands run in.

func sandboxUntrusted(sc settings.Scope) bool {
	return sc == settings.ScopeLocal || sc == settings.ScopeProject
}

func sandboxTrusted(sc settings.Scope) bool { return !sandboxUntrusted(sc) }

func sandboxManagedScope(sc settings.Scope) bool { return sc == settings.ScopeManaged }

// sandboxScopes reads sandbox keys scope by scope.
type sandboxScopes struct{ snap *settings.Snapshot }

// at is the value of the highest kept scope that sets key.
func (s sandboxScopes) at(key string, keep func(settings.Scope) bool) (any, bool) {
	e := s.snap.Entry(key)
	if e == nil || !e.Set {
		return nil, false
	}
	for _, sc := range append(append([]settings.Scope(nil), settings.Precedence...), settings.ScopeSystem) {
		if v, ok := e.ByScope[sc]; ok && v != nil && keep(sc) {
			return v, true
		}
	}
	return nil, false
}

func (s sandboxScopes) boolAt(key string, keep func(settings.Scope) bool) (value, set bool) {
	v, ok := s.at(key, keep)
	b, isBool := v.(bool)
	return b, ok && isBool
}

func (s sandboxScopes) intAt(key string, keep func(settings.Scope) bool) (int, bool) {
	v, ok := s.at(key, keep)
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case int64:
		return int(n), true
	case int:
		return n, true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

// list is base and the elements the kept scopes add to a list key.
func (s sandboxScopes) list(key string, base []string, keep func(settings.Scope) bool) []string {
	l, _ := s.snap.StringsFrom(key, keep)
	return config.UnionStrings(base, l)
}

// ports is base and the TCP ports the kept scopes list under key, in
// order, each once (1 to 65535; anything else is left out).
func (s sandboxScopes) ports(key string, base []int, keep func(settings.Scope) bool) []int {
	var out []int
	seen := map[int]bool{}
	add := func(p int) {
		if p >= 1 && p <= 65535 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range base {
		add(p)
	}
	e := s.snap.Entry(key)
	if e == nil || !e.Set {
		return out
	}
	for _, sc := range append(append([]settings.Scope(nil), settings.Precedence...), settings.ScopeSystem) {
		v, ok := e.ByScope[sc]
		if !ok || v == nil || !keep(sc) {
			continue
		}
		var l []any
		if json.Unmarshal(settingsJSON(v), &l) != nil {
			continue
		}
		for _, it := range l {
			if n, ok := it.(float64); ok && n == float64(int(n)) {
				add(int(n))
			}
		}
	}
	return out
}

// settingsJSON is a value of a snapshot as JSON: it holds a list that is
// not of strings that way.
func settingsJSON(v any) []byte {
	switch t := v.(type) {
	case nil:
		return nil
	case json.RawMessage:
		return t
	case []byte:
		return t
	case string:
		return []byte(t)
	}
	raw, _ := json.Marshal(v)
	return raw
}

// sets reports whether a kept scope sets key.
func (s sandboxScopes) sets(key string, keep func(settings.Scope) bool) bool {
	_, ok := s.at(key, keep)
	return ok
}

// trustedBool is a key only the trusted scopes may set.
func (s sandboxScopes) trustedBool(key string, base bool) bool {
	if v, ok := s.boolAt(key, sandboxTrusted); ok {
		return v
	}
	return base
}

// trueFromTrusted is a key whose true the project's files may not set
// (their false still applies): cur is the merged value.
func (s sandboxScopes) trueFromTrusted(key string, cur, base bool) bool {
	e := s.snap.Entry(key)
	if !cur || e == nil || !e.Set || !sandboxUntrusted(e.Scope) {
		return cur
	}
	return s.trustedBool(key, base)
}

// applySandboxScopes corrects out, the daemon's sandbox configuration
// (base) with the merged settings applied, for the keys that only some
// settings files may set.
func applySandboxScopes(base, out config.Sandbox, snap *settings.Snapshot) config.Sandbox {
	s := sandboxScopes{snap}
	n, f := &out.Network, &out.Filesystem
	managedTrue := func(key string, base bool) bool {
		v, _ := s.boolAt(key, sandboxManagedScope)
		return v || base
	}

	// The managed-only switches count from the managed settings alone.
	n.AllowManagedDomainsOnly = managedTrue("sandbox.network.allowManagedDomainsOnly", base.Network.AllowManagedDomainsOnly)
	f.AllowManagedReadPathsOnly = managedTrue("sandbox.filesystem.allowManagedReadPathsOnly", base.Filesystem.AllowManagedReadPathsOnly)
	out.AllowManagedExcludedCommandsOnly = managedTrue("sandbox.allowManagedExcludedCommandsOnly", base.AllowManagedExcludedCommandsOnly)

	// Keys the project's files never set.
	n.StrictAllowlist = s.trustedBool("sandbox.network.strictAllowlist", base.Network.StrictAllowlist)
	out.AllowAppleEvents = s.trustedBool("sandbox.allowAppleEvents", base.AllowAppleEvents)
	out.AllowNestedUserNamespaces = s.trueFromTrusted("sandbox.allowNestedUserNamespaces", out.AllowNestedUserNamespaces, base.AllowNestedUserNamespaces)
	if e := snap.Entry("sandbox.network.tlsTerminate"); e != nil && e.Set && sandboxUntrusted(e.Scope) {
		n.TLSTerminate = base.Network.TLSTerminate
	}
	// filesystem.disabled: trusted scopes only, and the managed settings
	// alone once they configure the file system or deny a credential
	// file ("an admin who deployed filesystem restrictions must not have
	// them switched off by a user-writable file").
	disabledFrom := sandboxTrusted
	for _, key := range []string{"allowWrite", "denyWrite", "denyRead", "allowRead", "allow", "deny", "ask", "allowManagedReadPathsOnly", "disabled"} {
		if s.sets("sandbox.filesystem."+key, sandboxManagedScope) {
			disabledFrom = sandboxManagedScope
		}
	}
	if v, ok := s.at("sandbox.credentials.files", sandboxManagedScope); ok {
		if raw, err := json.Marshal(v); err == nil && strings.Contains(string(raw), `"deny"`) {
			disabledFrom = sandboxManagedScope
		}
	}
	// credentials.preset: trusted scopes only; "standard" in the
	// managed settings also keeps filesystem.disabled to them (2.1.341).
	out.Credentials.Preset = base.Credentials.Preset
	if v, ok := s.at("sandbox.credentials.preset", sandboxTrusted); ok {
		if str, _ := v.(string); str == "none" {
			out.Credentials.Preset = "none"
		} else {
			out.Credentials.Preset = "standard"
		}
	}
	if v, ok := s.at("sandbox.credentials.preset", sandboxManagedScope); ok && v != "none" {
		disabledFrom = sandboxManagedScope
	}
	f.Disabled = base.Filesystem.Disabled
	if v, ok := s.boolAt("sandbox.filesystem.disabled", disabledFrom); ok {
		f.Disabled = v
	}

	// The strict sandbox (allowUnsandboxedCommands false in the managed
	// or --settings scope) and allowManagedDomainsOnly: the project's
	// lists are ignored, and so is a true of its switches.
	strict := sandboxStrict(snap)
	locked := strict || n.AllowManagedDomainsOnly
	if locked {
		f.AllowWrite = s.list("sandbox.filesystem.allowWrite", base.Filesystem.AllowWrite, sandboxTrusted)
		out.ExcludedCommands = s.list("sandbox.excludedCommands", base.ExcludedCommands, sandboxTrusted)
		n.AllowedDomains = s.list("sandbox.network.allowedDomains", base.Network.AllowedDomains, sandboxTrusted)
		n.AllowUnixSockets = s.list("sandbox.network.allowUnixSockets", base.Network.AllowUnixSockets, sandboxTrusted)
		n.AllowMachLookup = s.list("sandbox.network.allowMachLookup", base.Network.AllowMachLookup, sandboxTrusted)
		out.IgnoreViolations = s.ignoreViolations(base.IgnoreViolations, sandboxTrusted)
		n.AllowAllUnixSockets = s.trueFromTrusted("sandbox.network.allowAllUnixSockets", n.AllowAllUnixSockets, base.Network.AllowAllUnixSockets)
		n.AllowLocalBinding = s.trueFromTrusted("sandbox.network.allowLocalBinding", n.AllowLocalBinding, base.Network.AllowLocalBinding)
		out.EnableWeakerNestedSandbox = s.trueFromTrusted("sandbox.enableWeakerNestedSandbox", out.EnableWeakerNestedSandbox, base.EnableWeakerNestedSandbox)
		out.EnableWeakerNetworkIsolation = s.trueFromTrusted("sandbox.enableWeakerNetworkIsolation", out.EnableWeakerNetworkIsolation, base.EnableWeakerNetworkIsolation)
	}
	// allowLocalPorts (2.1.352, D352-05): every scope adds its ports;
	// "Read from managed settings alone under strictAllowlist,
	// allowManagedDomainsOnly or a managed allowLocalBinding of false."
	portsOf := func(settings.Scope) bool { return true }
	if v, ok := s.boolAt("sandbox.network.allowLocalBinding", sandboxManagedScope); n.StrictAllowlist || n.AllowManagedDomainsOnly || (ok && !v) {
		portsOf = sandboxManagedScope
	}
	n.AllowLocalPorts = s.ports("sandbox.network.allowLocalPorts", base.Network.AllowLocalPorts, portsOf)
	// The allow list: with strictAllowlist the project's domains are
	// left out; with allowManagedDomainsOnly only the managed ones count.
	if n.StrictAllowlist {
		n.AllowedDomains = s.list("sandbox.network.allowedDomains", base.Network.AllowedDomains, sandboxTrusted)
	}
	if n.AllowManagedDomainsOnly {
		n.AllowedDomains = s.list("sandbox.network.allowedDomains", base.Network.AllowedDomains, sandboxManagedScope)
	}
	if out.AllowManagedExcludedCommandsOnly {
		out.ExcludedCommands = s.list("sandbox.excludedCommands", base.ExcludedCommands, sandboxManagedScope)
	}
	// The user's own proxies: not from the project once a policy
	// restricts the network, and from the managed settings alone with
	// allowManagedDomainsOnly.
	policy := func(sc settings.Scope) bool { return sc == settings.ScopeManaged || sc == settings.ScopeFlag }
	policyDenies := s.sets("sandbox.network.deniedDomains", policy) || s.sets("sandbox.network.deny", policy)
	if denies, _ := snap.StringsFrom("permissions.deny", policy); !policyDenies {
		for _, r := range denies {
			policyDenies = policyDenies || strings.HasPrefix(r, "WebFetch(domain:")
		}
	}
	portsFrom := func(settings.Scope) bool { return true }
	switch {
	case n.AllowManagedDomainsOnly:
		portsFrom = sandboxManagedScope
	case strict || policyDenies || n.StrictAllowlist:
		portsFrom = sandboxTrusted
	}
	n.HTTPProxyPort, n.SocksProxyPort = base.Network.HTTPProxyPort, base.Network.SocksProxyPort
	if v, ok := s.intAt("sandbox.network.httpProxyPort", portsFrom); ok {
		n.HTTPProxyPort = v
	}
	if v, ok := s.intAt("sandbox.network.socksProxyPort", portsFrom); ok {
		n.SocksProxyPort = v
	}

	// Read paths: with allowManagedReadPathsOnly only the managed
	// allowRead counts. A path of the project's files that would open
	// what the trusted settings deny reading is ignored, as is a glob
	// there; so is a project allowWrite at or under such a path.
	if f.AllowManagedReadPathsOnly {
		f.AllowRead = s.list("sandbox.filesystem.allowRead", base.Filesystem.AllowRead, sandboxManagedScope)
	}
	denied := s.list("sandbox.filesystem.denyRead", base.Filesystem.DenyRead, sandboxTrusted)
	if out.Credentials.HidesStores() {
		// A project allowRead that names a credential store is ignored.
		home, _ := os.UserHomeDir()
		stores, _ := config.CredentialStores(home)
		denied = config.UnionStrings(denied, stores)
	}
	var closed []string
	f.Deny, closed = denyEntries(base.Filesystem.Deny, snap)
	denied = append(denied, closed...)
	allow, projectAllow := allowEntries(base.Filesystem.Allow, snap)
	if locked {
		projectAllow = nil
	}
	f.Ask = askEntries(base.Filesystem.Ask, snap)
	for _, a := range f.Ask {
		if !a.Project {
			denied = append(denied, a.Path)
		}
	}
	if len(denied) > 0 {
		// By name, and by where the links on the way lead.
		var places []string
		for _, d := range denied {
			l := locateAsk(d, snap.Workspace)
			places = append(append(append(places, filepath.Clean(expandHome(d))), l.targets...), l.names...)
		}
		opens := func(p string) bool {
			if strings.ContainsAny(p, "*?[") {
				return true
			}
			// Every place the entry may stand for: by name, and as the
			// system walks its ".." and links from the workspace.
			at := locateAsk(p, snap.Workspace)
			return slices.ContainsFunc(append(append(at.targets, at.names...), filepath.Clean(expandHome(p))),
				func(q string) bool { return within(q, places) })
		}
		drop := func(list, project []string) []string {
			kept := list[:0:0]
			for _, p := range list {
				if containsString(project, p) && opens(p) {
					continue
				}
				kept = append(kept, p)
			}
			return kept
		}
		projectRead, _ := snap.StringsFrom("sandbox.filesystem.allowRead", sandboxUntrusted)
		trustedRead, _ := snap.StringsFrom("sandbox.filesystem.allowRead", sandboxTrusted)
		f.AllowRead = drop(f.AllowRead, without(projectRead, trustedRead))
		projectWrite, _ := snap.StringsFrom("sandbox.filesystem.allowWrite", sandboxUntrusted)
		trustedWrite, _ := snap.StringsFrom("sandbox.filesystem.allowWrite", sandboxTrusted)
		f.AllowWrite = drop(f.AllowWrite, without(projectWrite, trustedWrite))
		projectAllow = drop(projectAllow, projectAllow)
	}
	f.Allow = append(allow, projectAllow...)
	return out
}

// ignoreViolations is sandbox.ignoreViolations of the kept scopes over
// base.
func (s sandboxScopes) ignoreViolations(base map[string][]string, keep func(settings.Scope) bool) map[string][]string {
	out := map[string][]string{}
	for k, v := range base {
		out[k] = v
	}
	e := s.snap.Entry("sandbox.ignoreViolations")
	if e != nil && e.Set {
		for sc, v := range e.ByScope {
			if !keep(sc) || v == nil {
				continue
			}
			raw, err := json.Marshal(v)
			if err != nil {
				continue
			}
			var m map[string][]string
			if json.Unmarshal(raw, &m) != nil {
				continue
			}
			for k, list := range m {
				out[k] = config.UnionStrings(out[k], list)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// without is the elements of a that are not in b.
func without(a, b []string) []string {
	var out []string
	for _, v := range a {
		if !containsString(b, v) {
			out = append(out, v)
		}
	}
	return out
}

// sandboxViolationIgnored is Claude Code's filter of sandbox violations
// (sandbox.ignoreViolations): a violation is left unreported when a
// text listed under "*" occurs in it, or one listed under a pattern the
// command contains.
func sandboxViolationIgnored(line, command string, ignore map[string][]string) bool {
	for pattern, texts := range ignore {
		if pattern != "*" && (command == "" || !strings.Contains(command, pattern)) {
			continue
		}
		for _, t := range texts {
			if t != "" && strings.Contains(line, t) {
				return true
			}
		}
	}
	return false
}

// sandboxWithRules adds what the permission rules of the settings files
// say to the sandbox's lists, as Claude Code 2.1.337 merges them:
// WebFetch(domain:...) allow rules with network.allowedDomains and deny
// rules with deniedDomains (and SandboxNetworkAccess(domain:...) rules,
// which "always" on the sandbox's site prompt saves since 2.1.353,
// D353-100/D353-101), Edit(...) allow rules with
// filesystem.allowWrite and deny rules with denyWrite, Read(...) deny
// rules with denyRead. The allowing rules of the project's files are
// left out where the project's own lists are (applySandboxScopes), and
// only the managed ones count with allowManagedDomainsOnly.
func sandboxWithRules(cfg config.Sandbox, snap *settings.Snapshot) config.Sandbox {
	locked := sandboxStrict(snap) || cfg.Network.AllowManagedDomainsOnly
	add := func(list []string, v string) []string { return config.UnionStrings(list, []string{v}) }
	for _, r := range snap.Rules {
		if r.NotInEffect || r.ResourcePattern == "" || (r.Effect != permissions.Allow && r.Effect != permissions.Deny) {
			continue
		}
		scope := settings.Scope(r.Scope)
		allow := r.Effect == permissions.Allow
		switch {
		case r.ToolPattern == permissions.SandboxNetworkTool && r.Match != permissions.MatchDomain:
			// SandboxNetworkAccess(file:<path>): askRules.
		case r.Match == permissions.MatchDomain && (r.ToolPattern == "WebFetch" || r.ToolPattern == permissions.SandboxNetworkTool):
			switch {
			case !allow:
				cfg.Network.DeniedDomains = add(cfg.Network.DeniedDomains, r.ResourcePattern)
			case cfg.Network.AllowManagedDomainsOnly && scope != settings.ScopeManaged:
			case (locked || cfg.Network.StrictAllowlist) && sandboxUntrusted(scope):
			default:
				cfg.Network.AllowedDomains = add(cfg.Network.AllowedDomains, r.ResourcePattern)
			}
		case r.Match == permissions.MatchPath:
			p, ok := sandboxRulePath(r.ResourcePattern)
			if !ok {
				continue
			}
			switch {
			case r.ToolPattern == "Edit" && allow:
				if !(locked && sandboxUntrusted(scope)) {
					cfg.Filesystem.AllowWrite = add(cfg.Filesystem.AllowWrite, p)
				}
			case r.ToolPattern == "Edit":
				cfg.Filesystem.DenyWrite = add(cfg.Filesystem.DenyWrite, p)
			case r.ToolPattern == "Read" && !allow:
				cfg.Filesystem.DenyRead = add(cfg.Filesystem.DenyRead, p)
			}
		}
	}
	cfg.Filesystem.AskAllowed, cfg.Filesystem.AskDenied = askRules(snap, cfg.Filesystem.AllowManagedReadPathsOnly)
	return cfg
}

// askRules are the paths of filesystem.ask the SandboxNetworkAccess(file:…)
// rules always allow and deny. Each settings file is read by itself: a
// project's rule opens nothing, nor does it take the place of the same
// rule of the user. Only the managed rules allow where the managed
// settings alone say what may be read or allowed.
func askRules(snap *settings.Snapshot, managedOnly bool) (allowed, denied []string) {
	if v, _ := snap.Bool(KeyManagedRulesOnlyPerm); v {
		managedOnly = true
	}
	read := func(key string, keep func(settings.Scope) bool) (out []string) {
		e := snap.Entry(key)
		if e == nil {
			return nil
		}
		for sc, v := range e.ByScope {
			var list []string
			if !keep(sc) || json.Unmarshal(settingsJSON(v), &list) != nil {
				continue
			}
			for _, text := range list {
				if p, ok := sandboxPathOfRule(text); ok {
					out = append(out, p)
				}
			}
		}
		return out
	}
	from := sandboxTrusted
	if managedOnly {
		from = sandboxManagedScope
	}
	return read(settings.KeyAllow, from), read("permissions.deny", func(settings.Scope) bool { return true })
}

// sandboxRulePath is the path a file rule's anchored pattern names for
// the sandbox: the pattern itself, or the directory of "dir/**". A
// pattern with "**" elsewhere has no single path and is left to the
// permission check.
func sandboxRulePath(pattern string) (string, bool) {
	p := strings.TrimSuffix(strings.TrimSuffix(pattern, "/**"), "/*")
	if !filepath.IsAbs(p) || p == "/" || strings.Contains(p, "**") {
		return "", false
	}
	return p, true
}
