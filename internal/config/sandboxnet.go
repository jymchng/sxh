package config

import (
	"encoding/json"
	"runtime"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/sandbox"
)

// sandbox.network.deny, ask and allow (Claude Code 2.1.354). On Linux
// (live: docs/cc-parity/captures/cc-2.1.354/sandbox-network) a deny of a
// whole domain is the same as deniedDomains, in any settings file, and
// nothing else in the three lists counts: an entry about some requests
// closes nothing, a yes to an ask is never needed, an allow opens nothing.
// On macOS, by the words of its settings schema (not measured), a rule on
// some requests refuses its whole domain unless HTTPS inspection is set
// up, which sxh does not have, and an ask beats an allow. sxh reads deny
// and ask that way there; its allow and yesCovers open nothing, so what
// they would open is asked about.

// networkRuleKeys are the keys of sandbox.network read here or accepted
// without effect.
var networkRuleKeys = []string{"deny", "ask", "allow", "covers", "trustGitOverSsh"}

// sandboxGOOS is the platform whose rules count (replaced in tests).
var sandboxGOOS = runtime.GOOS

// takeNetworkRules moves the rules of a "network" object into its lists.
func takeNetworkRules(cfg *Config, keys []string, values map[string]json.RawMessage) []string {
	read := func(name string) []string {
		var v any
		if json.Unmarshal(values[name], &v) != nil {
			return nil
		}
		return parseNetworkRules(v, name == "ask", sandboxGOOS == "darwin")
	}
	deny, ask := read("deny"), []string(nil)
	if sandboxGOOS == "darwin" {
		ask = read("ask")
	}
	cfg.Sandbox.Network.AskDomains = ask
	kept := keys[:0:0]
	for _, k := range keys {
		if slices.Contains(networkRuleKeys, k) {
			delete(values, k)
			continue
		}
		kept = append(kept, k)
	}
	if len(deny) == 0 {
		return kept
	}
	var list []string
	if raw, has := values["deniedDomains"]; has && json.Unmarshal(raw, &list) != nil {
		return kept // reported when the list itself is read
	}
	if _, has := values["deniedDomains"]; !has {
		kept = append(kept, "deniedDomains")
	}
	values["deniedDomains"], _ = json.Marshal(UnionStrings(list, deny))
	return kept
}

// parseNetworkRules lists the domains the entries of deny or ask close
// as a whole. An entry that cannot be read closes its domain, and every
// domain when it names none. narrowToo: entries about some requests of a
// domain close it too.
func parseNetworkRules(v any, ask, narrowToo bool) (out []string) {
	if v == nil {
		return nil
	}
	items, isList := v.([]any)
	if !isList {
		items = []any{v}
	}
	for _, it := range items {
		domains, whole := []any{it}, true
		if m, isObj := it.(map[string]any); isObj {
			list, many := m["domain"].([]any)
			if domains = list; !many {
				domains = []any{m["domain"]}
			}
			whole = narrowToo || !narrowRule(m, ask)
		}
		if len(domains) == 0 {
			domains = []any{nil}
		}
		for _, d := range domains {
			if whole {
				out = append(out, ruleDomain(d))
			}
		}
	}
	return out
}

// narrowRule reports a valid entry about some requests of its domains.
func narrowRule(m map[string]any, ask bool) bool {
	if len(asList(m["domain"])) == 0 || m["domain"] == nil {
		return false
	}
	narrow := false
	text := func(v any) bool { s, ok := v.(string); return ok && s != "" }
	for k, v := range m {
		switch k {
		case "domain":
			for _, d := range asList(v) {
				if ruleDomain(d) == "*" && d != "*" {
					return false
				}
			}
		case "reason":
			if _, ok := v.(string); !ok {
				return false
			}
		case "access":
			if v != "write" {
				return false
			}
			narrow = true
		case "path":
			paths := asList(v)
			for _, p := range paths {
				if s, ok := p.(string); !ok || !strings.HasPrefix(s, "/") || strings.ContainsAny(s, "?#") {
					return false
				}
			}
			narrow = len(paths) > 0
			if !narrow {
				return false
			}
		case "when":
			if !text(v) {
				return false
			}
			narrow = true
		case "unless":
			if _, ok := v.([]any); !ok {
				return false
			}
			narrow = true
		case "yesLasts", "yesCovers":
			if !ask {
				return false
			}
		default:
			return false
		}
	}
	return narrow
}

func asList(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return []any{v}
}

// ruleDomain is the pattern of one domain; "*" when it cannot be read.
// An address counts for its host ("http://a.test/").
func ruleDomain(v any) string {
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if _, rest, ok := strings.Cut(s, "://"); ok {
		s = rest
	}
	s, _, _ = strings.Cut(s, "/")
	if s == "" || sandbox.ValidDomain(s, true) != nil {
		return "*"
	}
	return s
}

// listNetworkRules writes a sandbox.network.deny or ask that is no list as
// a list of one, so that merging the settings files keeps every entry.
func listNetworkRules(top map[string]any) {
	sb, _ := top[KeySandbox].(map[string]any)
	n, _ := sb["network"].(map[string]any)
	for _, k := range []string{"deny", "ask"} {
		if v, has := n[k]; has && v != nil {
			n[k] = asList(v)
		}
	}
}
