package application

import (
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/settings"
)

// D352-05 (Claude Code 2.1.352): sandbox.network.allowLocalPorts adds up
// over the settings files, and is "Read from managed settings alone
// under strictAllowlist, allowManagedDomainsOnly or a managed
// allowLocalBinding of false".
func TestSandboxAllowLocalPortsScopes(t *testing.T) {
	ports := func(files map[settings.Scope]string) []int {
		return sandboxFromSettings(config.Sandbox{}, presetSnap(files)).Network.AllowLocalPorts
	}
	user := `{"sandbox":{"network":{"allowLocalPorts":[5432,3000]}}}`
	project := `{"sandbox":{"network":{"allowLocalPorts":[3000,8080,0,70000]}}}`
	if got := ports(map[settings.Scope]string{settings.ScopeUser: user, settings.ScopeProject: project}); !reflect.DeepEqual(got, []int{3000, 8080, 5432}) {
		t.Fatalf("merged: %v", got)
	}
	for name, managed := range map[string]string{
		"strictAllowlist":         `{"sandbox":{"network":{"strictAllowlist":true,"allowLocalPorts":[9000]}}}`,
		"allowManagedDomainsOnly": `{"sandbox":{"network":{"allowManagedDomainsOnly":true,"allowLocalPorts":[9000]}}}`,
		"allowLocalBinding false": `{"sandbox":{"network":{"allowLocalBinding":false,"allowLocalPorts":[9000]}}}`,
	} {
		got := ports(map[settings.Scope]string{settings.ScopeManaged: managed, settings.ScopeUser: user, settings.ScopeProject: project})
		if !reflect.DeepEqual(got, []int{9000}) {
			t.Errorf("%s: %v, want the managed ports alone", name, got)
		}
	}
	// A managed allowLocalBinding of true locks nothing.
	got := ports(map[settings.Scope]string{settings.ScopeManaged: `{"sandbox":{"network":{"allowLocalBinding":true}}}`, settings.ScopeUser: user})
	if !reflect.DeepEqual(got, []int{5432, 3000}) {
		t.Errorf("managed allowLocalBinding true: %v", got)
	}
	if _, ok := settings.LookupKey("sandbox.network.allowLocalPorts"); !ok {
		t.Error("no settings row for sandbox.network.allowLocalPorts")
	}
}

// "A local address in network.deniedDomains closes the port."
func TestOpenLocalPorts(t *testing.T) {
	all := []int{3000, 5432}
	for _, c := range []struct {
		denied []string
		want   []int
	}{
		{nil, all},
		{[]string{"example.com", "example.com:3000"}, all},
		{[]string{"localhost:3000"}, []int{5432}},
		{[]string{"127.0.0.1:5432"}, []int{3000}},
		{[]string{"[::1]:3000"}, []int{5432}},
		{[]string{"localhost"}, nil},
		{[]string{"127.0.0.1"}, nil},
	} {
		if got := openLocalPorts(all, c.denied); !reflect.DeepEqual(got, c.want) {
			t.Errorf("denied %v: %v, want %v", c.denied, got, c.want)
		}
	}
}
