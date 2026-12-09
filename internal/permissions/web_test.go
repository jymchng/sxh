package permissions

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// WebFetch: a preapproved host is allowed once nothing else decided;
// deny and ask rules still win; the "don't ask again" grant is the host
// (Claude Code's WebFetch(domain:host)).
func TestWebFetchPermissions(t *testing.T) {
	RegisterPreapproved("WebFetch", func(r string) bool { return strings.HasPrefix(r, "https://docs.python.org/") })
	defer RegisterPreapproved("WebFetch", nil)
	q := func(url string) Query {
		return Query{Tool: "WebFetch", Resource: url, Effects: []string{EffectClassRead, EffectClassNetwork}, Mode: ModeDefault}
	}
	if v := Evaluate(q("https://docs.python.org/3/"), RuleSet{}); v.Effect != Allow || v.Reason != "Preapproved host" {
		t.Fatalf("preapproved: %+v", v)
	}
	if v := Evaluate(q("https://example.com/"), RuleSet{}); v.Effect != Ask {
		t.Fatalf("other host: %+v", v)
	}
	deny, err := ParseRule("WebFetch(domain:docs.python.org)", Deny, RuleContext{})
	if err != nil {
		t.Fatal(err)
	}
	if v := Evaluate(q("https://docs.python.org/3/"), RuleSet{Settings: deny}); v.Effect != Deny {
		t.Fatalf("deny rule: %+v", v)
	}
	// Plan mode allows WebFetch (read-only).
	pq := q("https://docs.python.org/3/")
	pq.Mode = ModePlan
	if v := Evaluate(pq, RuleSet{}); v.Effect != Allow {
		t.Fatalf("plan mode: %+v", v)
	}

	// Claude Code 2.1.339: one answer, WebFetch(domain:<host>) in the
	// project's local settings file.
	opts := GrantOptions(q("https://example.com/a/b?c=1"))
	if len(opts) != 2 || opts[0].Label != "Yes" || opts[1].Scope != ScopeLocal ||
		opts[1].Label != "Yes, and don't ask again for example.com" ||
		len(opts[1].SettingsRules) != 1 || opts[1].SettingsRules[0] != "WebFetch(domain:example.com)" {
		t.Fatalf("options %+v", opts)
	}
	saved, err := ParseRule(opts[1].SettingsRules[0], Allow, RuleContext{})
	if err != nil || len(saved) == 0 || !ruleMatches(saved[0], q("https://example.com/other")) {
		t.Fatalf("the saved rule does not cover the host: %v %+v", err, saved)
	}
	g := grantRule(&sqlite.Grant{ID: "g", Scope: sqlite.GrantScopeWorkspace, ToolPattern: "WebFetch", ResourcePattern: "domain:example.com", Effect: string(Allow)})
	if !ruleMatches(g, q("https://example.com/other")) || ruleMatches(g, q("https://evil.com/?x=example.com")) {
		t.Fatalf("domain grant matching")
	}
	if TitleFor(Query{Tool: "WebSearch", Effects: []string{EffectClassRead, EffectClassNetwork}}) != "Web Search" ||
		TitleFor(q("https://x.org")) != "Fetch" {
		t.Fatal("titles")
	}
	for in, want := range map[string]string{
		"https://Example.com:8443/x": "example.com", "http://u:p@a.b.org/": "a.b.org", "https://[::1]:80/": "::1", "": "",
	} {
		if got := hostOf(in); got != want {
			t.Errorf("hostOf(%q) = %q", in, got)
		}
	}
}
