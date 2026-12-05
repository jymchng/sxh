package config

import (
	"strings"
	"testing"
	"time"
)

// NET-MCP-02: MCP_TIMEOUT / MCP_TOOL_TIMEOUT (milliseconds) and the SXH_
// names map onto mcp.startup_timeout and mcp.call_timeout.
func TestApplyMCPEnv(t *testing.T) {
	cases := []struct {
		env               map[string]string
		startup, callTime time.Duration
	}{
		{map[string]string{"MCP_TIMEOUT": "10000", "MCP_TOOL_TIMEOUT": "500"}, 10 * time.Second, time.Second},
		{map[string]string{"SXH_MCP_STARTUP_TIMEOUT": "1m", "MCP_TIMEOUT": "10000", "SXH_MCP_CALL_TIMEOUT": "90s"}, time.Minute, 90 * time.Second},
		{map[string]string{"MCP_TOOL_TIMEOUT": "120000"}, 0, 2 * time.Minute},
	}
	for i, c := range cases {
		for _, k := range []string{"MCP_TIMEOUT", "MCP_TOOL_TIMEOUT", "SXH_MCP_STARTUP_TIMEOUT", "SXH_MCP_CALL_TIMEOUT"} {
			t.Setenv(k, "")
		}
		for k, v := range c.env {
			t.Setenv(k, v)
		}
		var cfg Config
		applyMCPEnv(&cfg)
		if cfg.MCP.StartupTimeout.D() != c.startup || cfg.MCP.CallTimeout.D() != c.callTime {
			t.Errorf("case %d: %v/%v", i, cfg.MCP.StartupTimeout.D(), cfg.MCP.CallTimeout.D())
		}
	}
}

// NET-PROXY-04: a bad proxy (config or environment) stops startup with
// a message naming it; SOCKS is refused as in Claude Code.
func TestValidateNetwork(t *testing.T) {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(k, "")
	}
	neg := -1
	cases := []struct {
		mut  func(*Config)
		env  map[string]string
		want string
	}{
		{func(c *Config) {}, nil, ""},
		{func(c *Config) { c.Network.Proxy = "proxy.corp:8080" }, nil, ""},
		{func(c *Config) { c.Network.Proxy = "socks5://p:1080" }, nil, "SOCKS"},
		{func(c *Config) { c.Network.MaxRetries = &neg }, nil, "max_retries"},
		{func(c *Config) {}, map[string]string{"HTTPS_PROXY": "socks5h://p:1"}, "HTTPS_PROXY"},
	}
	for i, c := range cases {
		for k, v := range c.env {
			t.Setenv(k, v)
		}
		cfg := Default()
		c.mut(&cfg)
		err := validateNetwork(&cfg)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("case %d: %v, want %q", i, err, c.want)
		}
		for k := range c.env {
			t.Setenv(k, "")
		}
	}
}

// NET-API-01: Claude Code's ANTHROPIC_* variables fill unset fields of
// anthropic-type providers; configured values win.
func TestApplyAnthropicEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "https://gw.example")
	t.Setenv("ANTHROPIC_API_KEY", "sk-x")
	t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-Team: a")
	c := Config{}
	c.Providers.Registry = map[string]ProviderConfig{
		"a": {Type: "anthropic"},
		"b": {Type: "anthropic", BaseURL: "https://mine", APIKeyEnv: "MY_KEY", CustomHeadersEnv: "MINE"},
		"o": {Type: "openai"},
	}
	applyAnthropicEnv(&c)
	a, b, o := c.Providers.Registry["a"], c.Providers.Registry["b"], c.Providers.Registry["o"]
	if a.BaseURL != "https://gw.example" || a.APIKeyEnv != "ANTHROPIC_API_KEY" || a.CustomHeadersEnv != "ANTHROPIC_CUSTOM_HEADERS" {
		t.Errorf("a = %+v", a)
	}
	if b.BaseURL != "https://mine" || b.APIKeyEnv != "MY_KEY" || b.CustomHeadersEnv != "MINE" {
		t.Errorf("b = %+v", b)
	}
	if o.BaseURL != "" || o.APIKeyEnv != "" {
		t.Errorf("openai provider changed: %+v", o)
	}
}
