package permissions

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// web_fetch: a preapproved host is allowed once nothing else decided;
// deny and ask rules still win; the "don't ask again" grant is the host
// (Claude Code's WebFetch(domain:host)).
func TestWebFetchPermissions(t *testing.T) {
	RegisterPreapproved("web_fetch", func(r string) bool { return strings.HasPrefix(r, "https://docs.python.org/") })
	defer RegisterPreapproved("web_fetch", nil)
	q := func(url string) Query {
		return Query{Tool: "web_fetch", Resource: url, Effects: []string{EffectClassRead, EffectClassNetwork}, Mode: ModeDefault}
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
	// Plan mode allows web_fetch (read-only).
	pq := q("https://docs.python.org/3/")
	pq.Mode = ModePlan
	if v := Evaluate(pq, RuleSet{}); v.Effect != Allow {
		t.Fatalf("plan mode: %+v", v)
	}

	opts := GrantOptions(q("https://example.com/a/b?c=1"))
	var labels []string
	for _, o := range opts {
		labels = append(labels, o.Label)
		if o.Rule != nil && o.Rule.ResourcePattern != "domain:example.com" {
			t.Fatalf("grant pattern %q", o.Rule.ResourcePattern)
		}
	}
	if strings.Join(labels, "|") != "Yes|Yes, and don't ask again this session for example.com|Yes, and don't ask again for example.com" {
		t.Fatalf("labels %q", labels)
	}
	g := grantRule(&sqlite.Grant{ID: "g", Scope: sqlite.GrantScopeWorkspace, ToolPattern: "web_fetch", ResourcePattern: "domain:example.com", Effect: string(Allow)})
	if !ruleMatches(g, q("https://example.com/other")) || ruleMatches(g, q("https://evil.com/?x=example.com")) {
		t.Fatalf("domain grant matching")
	}
	if TitleFor(Query{Tool: "web_search", Effects: []string{EffectClassRead, EffectClassNetwork}}) != "Web Search" ||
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
