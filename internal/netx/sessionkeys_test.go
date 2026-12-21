package netx

import "testing"

// OWN-100: a session's shell keys sit between the process environment
// and the settings layers, stay out of the overlay (what commands and
// diagnostics see) and change the environment's Key, not its network.
func TestEnvsForKeys(t *testing.T) {
	base := func(k string) (string, bool) {
		if k == "GW_KEY" || k == "OTHER_KEY" {
			return "daemon", true
		}
		return "", false
	}
	def := New(Settings{})
	envs := NewEnvs(Config{}, base, func() *Network { return def })
	settingsLayer := []EnvLayer{{Label: "project", Values: map[string]string{"OTHER_KEY": "settings"}}}
	plain, _ := envs.For(settingsLayer)
	e, _ := envs.ForKeys(settingsLayer, map[string]string{"GW_KEY": "shell", "OTHER_KEY": "shell"})
	if v, _ := e.Lookup()("GW_KEY"); v != "shell" {
		t.Fatalf("GW_KEY = %q, want the shell's over the daemon's", v)
	}
	if v, _ := e.Lookup()("OTHER_KEY"); v != "settings" {
		t.Fatalf("OTHER_KEY = %q, want the settings env's over the shell's", v)
	}
	if vals, _ := e.Overlay(); len(vals) != 1 || vals["GW_KEY"] != "" {
		t.Fatalf("the overlay holds a shell key: %v", vals)
	}
	if e.Key() == "" || e.Key() == plain.Key() || e.Network() != plain.Network() {
		t.Fatalf("key %q (plain %q), network shared %v", e.Key(), plain.Key(), e.Network() == plain.Network())
	}
	bare, _ := envs.ForKeys(nil, map[string]string{"GW_KEY": "shell"})
	if bare.Key() == "" || bare.Network() != def {
		t.Fatalf("keys alone: key %q, network %p", bare.Key(), bare.Network())
	}
}
