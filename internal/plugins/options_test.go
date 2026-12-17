package plugins

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// memSettings is a settings file in memory (the user scope only).
type memSettings struct {
	rec map[string]map[string]json.RawMessage
}

func (m *memSettings) Record(scope, key string) map[string]json.RawMessage {
	if scope != "user" {
		return nil
	}
	return m.rec[key]
}

func (m *memSettings) SetEntry(scope, key, entry string, value any) error {
	if m.rec == nil {
		m.rec = map[string]map[string]json.RawMessage{}
	}
	if m.rec[key] == nil {
		m.rec[key] = map[string]json.RawMessage{}
	}
	if value == nil {
		delete(m.rec[key], entry)
		return nil
	}
	b, err := json.Marshal(value)
	m.rec[key][entry] = b
	return err
}

// memSecrets is a credential store in memory.
type memSecrets struct{ all map[string]map[string]string }

func (m *memSecrets) PluginSecrets(context.Context) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	for k, v := range m.all {
		c := map[string]string{}
		for a, b := range v {
			c[a] = b
		}
		out[k] = c
	}
	return out, nil
}

func (m *memSecrets) SetPluginSecrets(_ context.Context, all map[string]map[string]string) (string, error) {
	m.all = all
	return "", nil
}

const optpSchema = `{
  "api_token":{"type":"string","title":"API token","description":"The service token","sensitive":true,"required":true},
  "region":{"type":"string","title":"Region","required":true},
  "level":{"type":"number","title":"Level","default":3,"min":1,"max":9},
  "verbose":{"type":"boolean","title":"Verbose"}}`

// The userConfig schema keeps its declared order; values typed as text
// are coerced and checked with Claude Code's words (capture
// cc-2.1.351/r2-plugopts/install-optp.txt, configure-optp.txt).
func TestOptionSchemaCoerceAndValidate(t *testing.T) {
	s := ParseOptionSchema([]byte(optpSchema))
	if !reflect.DeepEqual(s.Keys, []string{"api_token", "region", "level", "verbose"}) {
		t.Fatalf("keys %v", s.Keys)
	}
	if _, err := s.Fields["level"].Coerce("abc"); err != ErrNotNumber {
		t.Fatalf("abc: %v", err)
	}
	if _, err := s.Fields["verbose"].Coerce("maybe"); err != ErrNotBool {
		t.Fatalf("maybe: %v", err)
	}
	for in, want := range map[string]bool{"yes": true, "OFF": false, "1": true, "false": false} {
		if v, err := s.Fields["verbose"].Coerce(in); err != nil || v != want {
			t.Fatalf("%s: %v %v", in, v, err)
		}
	}
	v, _ := s.Fields["level"].Coerce("12")
	if err := s.Fields["level"].Check("level", v); err == nil || err.Error() != "Level must be at most 9" {
		t.Fatalf("12: %v", err)
	}
	if err := s.Validate(map[string]any{"api_token": "x"}); err == nil || err.Error() != "Region is required but not provided" {
		t.Fatalf("validate: %v", err)
	}
	if err := s.Validate(map[string]any{"api_token": "x", "region": "eu"}); err != nil {
		t.Fatal(err)
	}
	unset, req := s.Unset(map[string]any{"verbose": false})
	if !reflect.DeepEqual(unset, []string{"api_token", "region", "level"}) || req != 2 {
		t.Fatalf("unset %v %d", unset, req)
	}
	b, _ := json.Marshal(s)
	if !strings.HasPrefix(string(b), `{"api_token":`) || !strings.Contains(string(b), `"level":{"type":"number","title":"Level","default":3,"min":1,"max":9}`) {
		t.Fatalf("json %s", b)
	}
}

// Non-sensitive values go to the user settings' pluginConfigs, sensitive
// ones to the plugin secrets ("<id>" and "<id>/<server>"); Delete
// removes both (capture install-mbp.txt, uninstall-reinstall-optp.txt).
func TestOptionStoreSaveAndDelete(t *testing.T) {
	ctx := context.Background()
	set, sec := &memSettings{}, &memSecrets{}
	st := &OptionStore{Settings: set, Secrets: sec}
	s := ParseOptionSchema([]byte(optpSchema))
	if _, err := st.Save(ctx, "optp@optm", "", s, map[string]any{"api_token": "sekret1", "region": "us", "verbose": true}); err != nil {
		t.Fatal(err)
	}
	bs := ParseOptionSchema([]byte(`{"greeting":{"type":"string","required":true},"secret":{"type":"string","sensitive":true}}`))
	if _, err := st.Save(ctx, "optp@optm", "bunsrv", bs, map[string]any{"greeting": "hi", "secret": "s3"}); err != nil {
		t.Fatal(err)
	}
	got := string(set.rec[KeyPluginConfigs]["optp@optm"])
	if got != `{"mcpServers":{"bunsrv":{"greeting":"hi"}},"options":{"region":"us","verbose":true}}` {
		t.Fatalf("settings %s", got)
	}
	if !reflect.DeepEqual(sec.all, map[string]map[string]string{"optp@optm": {"api_token": "sekret1"}, "optp@optm/bunsrv": {"secret": "s3"}}) {
		t.Fatalf("secrets %v", sec.all)
	}
	v, _ := st.Values(ctx, "optp@optm", "")
	if v["api_token"] != "sekret1" || v["region"] != "us" {
		t.Fatalf("values %v", v)
	}
	// Saving the plugin's options again keeps its servers' values.
	if _, err := st.Save(ctx, "optp@optm", "", s, map[string]any{"region": "eu"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := sec.all["optp@optm"]; ok {
		t.Fatalf("secret kept: %v", sec.all)
	}
	if got := string(set.rec[KeyPluginConfigs]["optp@optm"]); !strings.Contains(got, `"bunsrv"`) {
		t.Fatalf("server values lost: %s", got)
	}
	if err := st.Delete(ctx, "optp@optm"); err != nil {
		t.Fatal(err)
	}
	if len(set.rec[KeyPluginConfigs]) != 0 || len(sec.all) != 0 {
		t.Fatalf("left: %v %v", set.rec, sec.all)
	}
}

// plugin.json mcpServers is read in addition to .mcp.json, plugin.json
// winning a name both declare; ${user_config.KEY} takes the saved
// value (a secret included), and a server naming an unset option is
// left out with Claude Code's message (capture mcp-list-optp-*.txt).
func TestPluginServersMergeAndUserConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "optp")
	write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"optp","userConfig":`+optpSchema+`,
 "mcpServers":{"both":{"command":"python3","args":["from-plugin-json"],"env":{"TOK":"${user_config.api_token}","REG":"${user_config.region}","LVL":"${user_config.level}"}},
               "pj":{"command":"python3","args":["pj"]}}}`, 0o644)
	write(t, filepath.Join(dir, ".mcp.json"), `{"mcpServers":{"both":{"command":"python3","args":["from-mcp-json"]},"mj":{"command":"python3","args":["mj"]}}}`, 0o644)
	p, err := Load(dir, ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	p.Marketplace = "optm"
	var names []string
	for _, s := range p.MCPServers {
		names = append(names, s.Name)
	}
	if !reflect.DeepEqual(names, []string{"plugin_optp_both", "plugin_optp_pj", "plugin_optp_mj"}) || p.MCPServers[0].Args[0] != "from-plugin-json" {
		t.Fatalf("servers %v %+v", names, p.MCPServers)
	}
	servers, probs := ResolveServers(p, map[string]any{}, map[string]map[string]string{})
	if len(servers) != 2 || len(probs) != 1 || !strings.Contains(probs[0].Message, `Plugin option "api_token" isn't set. Open /plugin manage to configure it`) {
		t.Fatalf("unset: %d %v", len(servers), probs)
	}
	cfgs := map[string]any{"optp@optm": map[string]any{"options": map[string]any{"region": "ap"}}}
	servers, probs = ResolveServers(p, cfgs, map[string]map[string]string{"optp@optm": {"api_token": "tok1"}})
	if len(probs) != 0 || len(servers) != 3 {
		t.Fatalf("set: %v", probs)
	}
	env := servers[0].Env
	if env["TOK"] != "tok1" || env["REG"] != "ap" || env["LVL"] != "3" || len(servers[0].Missing) != 0 {
		t.Fatalf("env %v missing %v", env, servers[0].Missing)
	}
	// mcpServers naming .mcp.json itself reads it once.
	write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"optp","mcpServers":"./.mcp.json"}`, 0o644)
	if p, err = Load(dir, ScopeUser); err != nil || len(p.MCPServers) != 2 {
		t.Fatalf("%v %+v", err, p.MCPServers)
	}
}

// ${user_config.KEY} outside MCP servers, as Claude Code 2.1.351
// (capture cc-2.1.351/r2-plugopts/hooks-skills.txt): skill and agent
// content get plain values and defaults, a sensitive one a placeholder,
// an unset one stays; hooks get the saved values only (sensitive ones
// included); a monitor that names an option is not started.
func TestOptionsInContentHooksAndMonitors(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "optp")
	write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"optp","userConfig":`+optpSchema+`}`, 0o644)
	write(t, filepath.Join(dir, "monitors", "monitors.json"), `[{"name":"regmon","command":"echo ${user_config.region}","description":"r"},{"name":"ok","command":"echo ok","description":"o"}]`, 0o644)
	p, err := Load(dir, ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	p.Marketplace = "optm"
	if len(p.Monitors) != 1 || p.Monitors[0].Name != "ok" || len(p.Problems) != 1 ||
		!strings.Contains(p.Problems[0], `failed to resolve monitor "regmon": Monitor "regmon" from plugin optp references ${user_config.*} in its command. The substituted value would be passed to a shell. Monitor commands cannot safely reference ${user_config.*}; have the monitor script read the value from a config file or prompt instead.`) {
		t.Fatalf("monitors %+v problems %+v", p.Monitors, p.Problems)
	}
	cfgs := map[string]any{"optp@optm": map[string]any{"options": map[string]any{"region": "eu", "verbose": true}}}
	got := SubstContent("region=${user_config.region} level=${user_config.level} verbose=${user_config.verbose} tok=${user_config.api_token} nope=${user_config.nope}", ContentOptions(p, cfgs))
	if want := "region=eu level=3 verbose=true tok=[sensitive option 'api_token' not available in skill content] nope=${user_config.nope}"; got != want {
		t.Fatalf("content = %q", got)
	}
	defer func(f func() map[string]map[string]string) { LoadSecrets = f; forgetSecrets() }(LoadSecrets)
	LoadSecrets = func() map[string]map[string]string {
		return map[string]map[string]string{"optp@optm": {"api_token": "tok1"}}
	}
	forgetSecrets()
	if h := HookOptions(p, cfgs); !reflect.DeepEqual(h, map[string]string{"region": "eu", "verbose": "true", "api_token": "tok1"}) {
		t.Fatalf("hook options = %v", h)
	}
}
