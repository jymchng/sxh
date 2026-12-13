package permissions

// permissions.webFetchAllowRulesSkipAsk (managed settings, Claude Code
// 2.1.345): "Claude then fetches the sites that you allow without
// asking, even if a rule makes it ask about all others." Without it the
// settings rules are read in the fixed order deny, ask, allow, so an
// ask rule on WebFetch asks for every site, the allowed ones included.
// With it a WebFetch(domain:…) allow rule that covers the call's host
// answers before the ask rules. Deny rules still come first, and an
// allow rule on the whole tool ("WebFetch") names no site and lifts
// nothing.

// webFetchAllowSkipsAsk returns the settings allow rule that answers a
// WebFetch call before the ask rules (nil when the setting is off, the
// call is not a fetch, or no domain rule allows its host).
func webFetchAllowSkipsAsk(q Query, rs RuleSet) *PolicyRule {
	if !q.WebFetchAllowSkipAsk || !webDomainTools[q.Tool] {
		return nil
	}
	for i := range rs.Settings {
		r := &rs.Settings[i]
		if r.Effect == Allow && r.Match == MatchDomain && r.ResourcePattern != "" && ruleMatches(*r, q) {
			return r
		}
	}
	return nil
}
