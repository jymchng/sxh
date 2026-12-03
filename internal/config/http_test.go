package config

import (
	"strings"
	"testing"
)

// The HTTP transport is opt-in: the built-in defaults do not open a TCP
// listener, and nothing but an explicit setting turns it on.
func TestHTTPDisabledByDefault(t *testing.T) {
	def := Default()
	if def.HTTP.Enabled {
		t.Fatal("Default() enables the HTTP transport")
	}
	if def.HTTP.InsecureNoAuth || len(def.HTTP.AllowedHosts) != 0 || len(def.HTTP.AllowedOrigins) != 0 {
		t.Fatalf("unexpected http defaults: %+v", def.HTTP)
	}
	if !IsLoopbackListen(def.HTTP.Listen) {
		t.Fatalf("default listen address %q is not loopback", def.HTTP.Listen)
	}
	t.Setenv("SXH_DATA_DIR", t.TempDir())
	t.Setenv("SXH_HTTP_ENABLED", "")
	cfg, err := Load("", nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTP.Enabled {
		t.Fatal("a daemon without configuration enables the HTTP transport")
	}
}

func TestHTTPEnv(t *testing.T) {
	c := Default()
	t.Setenv("SXH_HTTP_ENABLED", "true")
	t.Setenv("SXH_HTTP_ALLOWED_HOSTS", "sxh.internal, box:7600")
	t.Setenv("SXH_HTTP_ALLOWED_ORIGINS", "https://app.example")
	t.Setenv("SXH_HTTP_INSECURE_NO_AUTH", "1")
	applyEnv(&c)
	if !c.HTTP.Enabled || !c.HTTP.InsecureNoAuth {
		t.Fatalf("env not applied: %+v", c.HTTP)
	}
	if len(c.HTTP.AllowedHosts) != 2 || c.HTTP.AllowedHosts[1] != "box:7600" || len(c.HTTP.AllowedOrigins) != 1 {
		t.Fatalf("lists not applied: %+v", c.HTTP)
	}
}

func TestIsLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:7600", "localhost:7600", "LOCALHOST:1", "[::1]:7600", "127.8.9.10:0"} {
		if !IsLoopbackListen(addr) {
			t.Errorf("%q should be loopback", addr)
		}
	}
	for _, addr := range []string{":7600", "0.0.0.0:7600", "[::]:7600", "192.168.1.5:7600", "example.com:7600", "localhost.evil.example:80", "127.0.0.1", ""} {
		if IsLoopbackListen(addr) {
			t.Errorf("%q should not be loopback", addr)
		}
	}
}

func TestValidateHTTP(t *testing.T) {
	valid := func(mutate func(*Config)) error {
		c := Default()
		c.HTTP.Enabled = true
		mutate(&c)
		return c.Validate()
	}
	bad := map[string]func(*Config){
		"non-loopback without tokens": func(c *Config) { c.HTTP.Listen = "0.0.0.0:7600" },
		"wildcard without tokens":     func(c *Config) { c.HTTP.Listen = ":7600" },
		"opt-out on non-loopback":     func(c *Config) { c.HTTP.Listen = "0.0.0.0:7600"; c.HTTP.InsecureNoAuth = true },
		"opt-out on non-loopback+auth": func(c *Config) {
			c.HTTP.Listen = "10.0.0.1:7600"
			c.HTTP.InsecureNoAuth = true
			c.Auth.Tokens = map[string]string{"t": "admin"}
		},
		"listen without port":   func(c *Config) { c.HTTP.Listen = "127.0.0.1" },
		"origin wildcard":       func(c *Config) { c.HTTP.AllowedOrigins = []string{"*"} },
		"origin with path":      func(c *Config) { c.HTTP.AllowedOrigins = []string{"https://app.example/"} },
		"origin without scheme": func(c *Config) { c.HTTP.AllowedOrigins = []string{"app.example"} },
		"host with scheme":      func(c *Config) { c.HTTP.AllowedHosts = []string{"http://box"} },
		"empty host":            func(c *Config) { c.HTTP.AllowedHosts = []string{" "} },
	}
	for name, m := range bad {
		if err := valid(m); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
	}
	good := map[string]func(*Config){
		"loopback, generated token": func(c *Config) {},
		"loopback opt-out":          func(c *Config) { c.HTTP.InsecureNoAuth = true },
		"non-loopback with tokens":  func(c *Config) { c.HTTP.Listen = "0.0.0.0:7600"; c.Auth.Tokens = map[string]string{"t": "admin"} },
		"hosts and origins": func(c *Config) {
			c.HTTP.AllowedHosts = []string{"sxh.internal", "box:7600"}
			c.HTTP.AllowedOrigins = []string{"https://app.example", "http://localhost:5173"}
		},
	}
	for name, m := range good {
		if err := valid(m); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A disabled transport is not checked.
	c := Default()
	c.HTTP.Listen = "0.0.0.0:7600"
	c.HTTP.InsecureNoAuth = true
	if err := c.Validate(); err != nil {
		t.Fatalf("disabled transport validated: %v", err)
	}
	// The refusal names the fix and never a token.
	err := valid(func(c *Config) { c.HTTP.Listen = "0.0.0.0:7600" })
	if err == nil || !strings.Contains(err.Error(), "auth.tokens") {
		t.Fatalf("unhelpful error: %v", err)
	}
}
