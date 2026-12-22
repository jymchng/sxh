package config

import (
	"encoding/json"
	"reflect"
	"testing"
)

// sandbox.network.deny and ask (Claude Code 2.1.354, live on Linux:
// captures cc-2.1.354/sandbox-network; macOS by the words of its schema).
func TestSandboxNetworkRules(t *testing.T) {
	defer func(g string) { sandboxGOOS = g }(sandboxGOOS)
	for _, c := range []struct {
		network    string
		linux, mac []string
		ask        []string
	}{
		{network: `{"deny": ["a.test", {"domain": "b.test"}, {"domain": ["c.test", "*.d.test"], "reason": "Y"}]}`, linux: []string{"a.test", "b.test", "c.test", "*.d.test"}, mac: []string{"a.test", "b.test", "c.test", "*.d.test"}},
		{network: `{"deniedDomains": ["z.test"], "deny": ["a.test"]}`, linux: []string{"z.test", "a.test"}, mac: []string{"z.test", "a.test"}},
		{network: `{"deny": [{"domain": "a.test", "path": "/x"}, {"domain": "b.test", "access": "write"}, {"domain": "c.test", "when": "true"}, {"domain": "d.test", "unless": ["/y"]}]}`,
			mac: []string{"a.test", "b.test", "c.test", "d.test"}},
		{network: `{"deny": "a.test"}`, linux: []string{"a.test"}, mac: []string{"a.test"}},
		{network: `{"deny": ["http://a.test/x"]}`, linux: []string{"a.test"}, mac: []string{"a.test"}},
		{network: `{"deny": [{"domain": "a.test", "bogus": 1}]}`, linux: []string{"a.test"}, mac: []string{"a.test"}},
		{network: `{"deny": [{"domain": "a.test", "access": "read"}]}`, linux: []string{"a.test"}, mac: []string{"a.test"}},
		{network: `{"deny": [{"path": "/x"}]}`, linux: []string{"*"}, mac: []string{"*"}},
		{network: `{"deny": [7]}`, linux: []string{"*"}, mac: []string{"*"}},
		{network: `{"deny": [{"domain": []}]}`, linux: []string{"*"}, mac: []string{"*"}},
		{network: `{"ask": ["a.test", {"domain": "b.test", "path": "/x", "yesCovers": "x"}], "allow": ["c.test"], "covers": "commands"}`, ask: []string{"a.test", "b.test"}},
	} {
		for goos, want := range map[string][]string{"linux": c.linux, "darwin": c.mac} {
			sandboxGOOS = goos
			got, err := SandboxWith(Sandbox{}, json.RawMessage(`{"network": `+c.network+`}`))
			if err != nil {
				t.Errorf("%s %s: %v", goos, c.network, err)
				continue
			}
			ask := c.ask
			if goos == "linux" {
				ask = nil
			}
			if !reflect.DeepEqual(got.Network.DeniedDomains, want) || !reflect.DeepEqual(got.Network.AskDomains, ask) || len(got.Network.AllowedDomains) != 0 {
				t.Errorf("%s %s: denied %v ask %v allowed %v", goos, c.network, got.Network.DeniedDomains, got.Network.AskDomains, got.Network.AllowedDomains)
			}
		}
	}
	// Merging files keeps a deny that is no list.
	top := map[string]any{"sandbox": map[string]any{"network": map[string]any{"deny": "a.test"}}}
	RepairSandboxAsk(top)
	if d := top["sandbox"].(map[string]any)["network"].(map[string]any)["deny"]; !reflect.DeepEqual(d, []any{"a.test"}) {
		t.Errorf("deny = %v", d)
	}
}
