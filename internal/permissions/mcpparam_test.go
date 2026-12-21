package permissions

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The 28 probe calls of Claude Code 2.1.352 (D352-02,
// docs/cc-parity/captures/cc-2.1.353/mcp-param-rules/NOTES.md): a deny
// rule on one parameter of mcp__gh__create.
func TestMCPParamRuleMatching(t *testing.T) {
	cases := []struct {
		spec, input string
		want        bool
	}{
		{"repo:acme*", `{"repo":"acme-x"}`, true},
		{"repo:acme*", `{"repo":"acme"}`, true},
		{"repo:acme*", `{"repo":"ACME-x"}`, true},
		{"repo:acme*", `{"repo":"xacme-y"}`, false},
		{"repo:acme*", `{"repo":"other"}`, false},
		{"repo:acme*", `{"repo":""}`, false},
		{"n:5", `{"n":5}`, true},
		{"n:5", `{"n":5.0}`, true},
		{"n:5", `{"n":1}`, false},
		{"n:5", `{"n":50}`, false},
		{"n:null", `{"n":null}`, false},
		{"flag:true", `{"flag":true}`, true},
		{"flag:true", `{"flag":"TRUE"}`, true},
		{"repo:a b", `{"repo":"a b"}`, true},
		{"repo:pad", `{"repo":"  pad  "}`, true},
		{"repo:*acme", `{"repo":"line1\nacme"}`, true},
		{"repo:q?z", `{"repo":"qaz"}`, false},
		{`repo:lit\*x`, `{"repo":"lit*x"}`, false},
		{`repo:lit\*x`, `{"repo":"litZZx"}`, false},
		{"repo:*", `{"repo":"x"}`, true},
		{"repo:*", `{"repo":""}`, true},
		{"missing:*", `{"repo":"x"}`, false},
		{"tags:t1", `{"tags":["t1","t2"]}`, true},
		{"tags:zzz", `{"tags":["t1","t2"]}`, false},
		{"obj:deep", `{"obj":{"a":"deep"}}`, true},
		{"obj:*deep*", `{"obj":{"a":"deep"}}`, true},
		{"obj:deep", `{"obj":{"a":["zz"]}}`, true},
		// The text is split at the first colon.
		{"a:b:c", `{"a":"b:c"}`, true},
		{"a:b:c", `{"a":"b"}`, false},
		// Literal characters of a regular expression.
		{"repo:a.c", `{"repo":"abc"}`, false},
		{"repo:q?z", `{"repo":"q?z"}`, true},
		{"flag:false", `{"flag":false}`, true},
		{"n:1.5", `{"n":1.5}`, true},
	}
	for _, c := range cases {
		text := "mcp__gh__create(" + c.spec + ")"
		rules, err := ParseRule(text, Deny, testRC)
		if err != nil || len(rules) != 1 {
			t.Fatalf("ParseRule(%q) = %v, %v", text, rules, err)
		}
		r := rules[0]
		if r.Match != MatchParam || r.ToolPattern != "mcp__gh__create" || r.Text != text {
			t.Fatalf("%s: rule = %+v", text, r)
		}
		q := Query{Tool: "mcp__gh__create", Input: json.RawMessage(c.input)}
		if got := ruleMatches(r, q); got != c.want {
			t.Errorf("%s on %s: match = %v, want %v", text, c.input, got, c.want)
		}
		// Another tool of the server, and a call without input, are
		// not covered.
		if ruleMatches(r, Query{Tool: "mcp__gh__delete", Input: json.RawMessage(c.input)}) {
			t.Errorf("%s matches another tool", text)
		}
		if ruleMatches(r, Query{Tool: "mcp__gh__create"}) {
			t.Errorf("%s matches a call without input", text)
		}
	}
}

// A deny rule on a parameter refuses the matching call and lets the
// others through; an ask rule asks in every mode, bypassPermissions
// included.
func TestMCPParamRuleEvaluate(t *testing.T) {
	deny, err := ParseRule("mcp__gh__create(repo:acme*)", Deny, testRC)
	if err != nil {
		t.Fatal(err)
	}
	ask, err := ParseRule("mcp__gh__create(repo:ask*)", Ask, testRC)
	if err != nil {
		t.Fatal(err)
	}
	rs := RuleSet{Settings: append(deny, ask...), Default: Ask}
	q := Query{Tool: "mcp__gh__create", Mode: ModeBypass, Input: json.RawMessage(`{"repo":"acme-x"}`)}
	v := Evaluate(q, rs)
	if v.Effect != Deny || !strings.HasSuffix(v.Reason, "settings rule mcp__gh__create(repo:acme*)") {
		t.Fatalf("deny verdict = %+v", v)
	}
	q.Input = json.RawMessage(`{"repo":"ask-me"}`)
	if v := Evaluate(q, rs); v.Effect != Ask || !v.UserAsk {
		t.Fatalf("ask verdict in bypassPermissions = %+v", v)
	}
	q.Input = json.RawMessage(`{"repo":"other"}`)
	if v := Evaluate(q, rs); v.Effect != Allow {
		t.Fatalf("uncovered call in bypassPermissions = %+v", v)
	}
}

// Claude Code 2.1.352's answers for the parentheses it cannot use.
func TestMCPParamRuleValidation(t *testing.T) {
	const why = "Parentheses in an MCP rule work only in deny and ask rules on one tool, as in mcp__server__tool(param:value). "
	const oneTool = `Use "mcp__gh__create" without parentheses. For all tools of a server, use "mcp__gh__*" for the server "gh", or "mcp__gh__create__*" for a server named "gh__create"`
	for _, text := range []string{"mcp__gh__create_pull_request(repo:acme*)", "mcp__gh__y(repo:)", "mcp__gh__z(a:b:c)"} {
		for _, eff := range []Effect{Deny, Ask} {
			if got := MCPParamRuleProblem(text, eff); got != "" {
				t.Errorf("%s %s: %q", eff, text, got)
			}
			if _, err := ParseRule(text, eff, testRC); err != nil {
				t.Errorf("%s %s: %v", eff, text, err)
			}
		}
	}
	bad := []struct {
		text   string
		effect Effect
		want   string
	}{
		{"mcp__gh__create(repo:acme*)", Allow, why + oneTool},
		{"mcp__gh__create(acme*)", Deny, why + oneTool},
		{"mcp__gh__create(*)", Ask, why + oneTool},
		{"mcp__gh(repo:a)", Deny, why + `Use "mcp__gh" without parentheses, or use "mcp__gh__*" for all tools`},
		{"mcp__gh__*(repo:x)", Deny, why + `Use "mcp__gh__*" without parentheses, or use "mcp__gh__*" for all tools`},
	}
	for _, c := range bad {
		if got := MCPParamRuleProblem(c.text, c.effect); got != c.want {
			t.Errorf("%s %s:\n got %q\nwant %q", c.effect, c.text, got, c.want)
		}
		_, err := ParseRule(c.text, c.effect, testRC)
		if !errors.Is(err, ErrBadRule) || strings.TrimPrefix(err.Error(), ErrBadRule.Error()+": ") != c.want {
			t.Errorf("ParseRule(%s %s) = %v", c.effect, c.text, err)
		}
	}
	for _, text := range []string{"mcp__gh__create", "mcp__gh", "Bash(ls *)", "mcp__gh__create(repo:x"} {
		if got := MCPParamRuleProblem(text, Allow); got != "" {
			t.Errorf("%s: %q", text, got)
		}
	}
}
