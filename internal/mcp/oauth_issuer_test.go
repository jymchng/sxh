package mcp

import (
	"net/url"
	"strings"
	"testing"
)

// TestOAuthIssuerResponseCheck (08-mcp, Claude Code 2.1.346): a redirect
// whose iss names another authorization server ends the sign-in;
// MCP_SDK_GENERATION=v1 keeps the older, relaxed behaviour, and an
// invalid value is the default (v2).
func TestOAuthIssuerResponseCheck(t *testing.T) {
	flow := func() *Flow {
		return &Flow{state: "s1", meta: AuthServerMetadata{Issuer: "https://as.example"}, result: make(chan callbackResult, 1)}
	}
	q := func(iss string) url.Values {
		v := url.Values{"state": {"s1"}, "code": {"c1"}}
		if iss != "" {
			v.Set("iss", iss)
		}
		return v
	}
	for _, iss := range []string{"", "https://as.example"} {
		if res, err := flow().decide(q(iss)); err != nil || res.err != nil || res.code != "c1" {
			t.Fatalf("iss %q: %+v, %v", iss, res, err)
		}
	}
	res, err := flow().decide(q("https://evil.example"))
	if err != nil || res.err == nil || res.code != "" ||
		res.err.Error() != "Issuer mismatch in authorization response (expected https://as.example, received https://evil.example)" {
		t.Fatalf("mismatch: %+v, %v", res, err)
	}
	t.Setenv("MCP_SDK_GENERATION", "bogus")
	if SDKGeneration() != "v2" {
		t.Fatal("an invalid MCP_SDK_GENERATION is not the default")
	}
	if negotiationAuto() != true {
		t.Fatal("v2 does not probe")
	}
	t.Setenv("MCP_SDK_GENERATION", "v1")
	if SDKGeneration() != "v1" || negotiationAuto() {
		t.Fatal("v1 keeps the probe")
	}
	if res, err := flow().decide(q("https://evil.example")); err != nil || res.err != nil || res.code != "c1" {
		t.Fatalf("v1 tolerates the mismatch: %+v, %v", res, err)
	}
	if !strings.HasPrefix(errStdoutOverflow.Error(), "wrote >16MB") {
		t.Fatal(errStdoutOverflow)
	}
}
