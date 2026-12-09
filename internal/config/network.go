package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// Network configures sxh's outbound connections (internal/netx). Every
// field is a fallback: the environment variables Claude Code reads
// (HTTPS_PROXY, NO_PROXY, NODE_EXTRA_CA_CERTS, CLAUDE_CODE_CLIENT_CERT,
// API_TIMEOUT_MS, CLAUDE_CODE_MAX_RETRIES, ...) and their SXH_*
// equivalents win when they are set, as a launch-environment variable
// wins over a settings file in Claude Code. See docs/configuration.md
// ("network") and docs/cc-parity/networking.md.
type Network struct {
	// Proxy is the http:// or https:// proxy of every outbound request
	// (HTTPS_PROXY).
	Proxy string `json:"proxy,omitempty"`
	// NoProxy lists hosts reached directly (NO_PROXY syntax).
	NoProxy string `json:"no_proxy,omitempty"`
	// ExtraCACerts is a PEM file of extra trusted CAs
	// (NODE_EXTRA_CA_CERTS).
	ExtraCACerts string `json:"extra_ca_certs,omitempty"`
	// CertStore lists the trust sources, "bundled" and "system"
	// (CLAUDE_CODE_CERT_STORE); sxh uses the system store for both.
	CertStore string `json:"cert_store,omitempty"`
	// ClientCert and ClientKey are the mutual-TLS pair
	// (CLAUDE_CODE_CLIENT_CERT, CLAUDE_CODE_CLIENT_KEY);
	// ClientKeyPassphraseEnv names the variable holding the key's
	// passphrase (besides CLAUDE_CODE_CLIENT_KEY_PASSPHRASE).
	ClientCert             string `json:"client_cert,omitempty"`
	ClientKey              string `json:"client_key,omitempty"`
	ClientKeyPassphraseEnv string `json:"client_key_passphrase_env,omitempty"`

	// MaxRetries is the number of retries of a failed model request
	// (CLAUDE_CODE_MAX_RETRIES; default 10, at most 15).
	MaxRetries *int `json:"max_retries,omitempty"`
	// APITimeout bounds the wait for a model response's headers
	// (API_TIMEOUT_MS; default 10m, "0" = no limit). A provider's own
	// timeout wins over it.
	APITimeout *Duration `json:"api_timeout,omitempty"`
	// StreamIdleTimeout aborts a model response stream that delivers no
	// bytes for this long (default 5m, at most 30m; "0" disables it).
	StreamIdleTimeout *Duration `json:"stream_idle_timeout,omitempty"`
	// ProxyAuthHelper is the top-level "proxyAuthHelper" of the
	// settings (user, flag, managed; not a key of this section).
	ProxyAuthHelper string `json:"-"`
}

// NetxConfig is the netx fallback configuration of the section.
func (n Network) NetxConfig() netx.Config {
	return netx.Config{
		Proxy: n.Proxy, NoProxy: n.NoProxy, ExtraCACerts: n.ExtraCACerts, CertStore: n.CertStore,
		ClientCert: n.ClientCert, ClientKey: n.ClientKey, ClientKeyPassphraseEnv: n.ClientKeyPassphraseEnv,
		ProxyAuthHelper: n.ProxyAuthHelper,
	}
}

func init() { RegisterValidator("network", validateNetwork) }

// applyMCPEnv reads the MCP timeouts of the environment: the SXH_*
// durations, else Claude Code's millisecond variables (MCP_TIMEOUT for
// the start-up, MCP_TOOL_TIMEOUT for one call, at least one second).
func applyMCPEnv(c *Config) {
	// Claude Code's tool search switches (ToolSearchMode).
	if v, ok := os.LookupEnv("ENABLE_TOOL_SEARCH"); ok {
		c.MCP.ToolSearchEnv = v
	}
	if v, ok := os.LookupEnv("CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			c.MCP.DisableBetas = true
		}
	}
	if d, ok := netx.Duration(os.LookupEnv, "SXH_MCP_STARTUP_TIMEOUT"); ok && d > 0 {
		c.MCP.StartupTimeout = Duration(d)
	} else if d, ok := netx.Millis(os.LookupEnv, "MCP_TIMEOUT"); ok && d > 0 {
		c.MCP.StartupTimeout = Duration(d)
	}
	// Claude Code's connection switches: MCP_CONNECT_TIMEOUT_MS (a
	// positive millisecond count), MCP_CONNECTION_NONBLOCKING (on unless
	// set to a false value) and the two batch sizes (positive integers).
	if d, ok := netx.Millis(os.LookupEnv, "MCP_CONNECT_TIMEOUT_MS"); ok && d > 0 {
		c.MCP.ConnectWait = Duration(d)
	}
	if v, ok := os.LookupEnv("MCP_CONNECTION_NONBLOCKING"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "0", "false", "no", "off":
			c.MCP.Blocking = true
		}
	}
	for name, dst := range map[string]*int{"MCP_SERVER_CONNECTION_BATCH_SIZE": &c.MCP.LocalBatch, "MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE": &c.MCP.RemoteBatch} {
		if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && n > 0 {
			*dst = n
		}
	}
	if d, ok := netx.Duration(os.LookupEnv, "SXH_MCP_CALL_TIMEOUT"); ok && d > 0 {
		c.MCP.CallTimeout = Duration(d)
	} else if d, ok := netx.Millis(os.LookupEnv, "MCP_TOOL_TIMEOUT"); ok && d > 0 {
		c.MCP.CallTimeout = Duration(max(d, time.Second))
	}
}

func validateNetwork(c *Config) error {
	n := c.Network
	if strings.TrimSpace(n.Proxy) != "" {
		if _, _, err := netx.ParseProxyURL(n.Proxy); err != nil {
			return fmt.Errorf("proxy: %w", err)
		}
	}
	if n.MaxRetries != nil && *n.MaxRetries < 0 {
		return fmt.Errorf("max_retries must not be negative")
	}
	if n.APITimeout != nil && n.APITimeout.D() < 0 {
		return fmt.Errorf("api_timeout must not be negative")
	}
	if n.StreamIdleTimeout != nil && n.StreamIdleTimeout.D() < 0 {
		return fmt.Errorf("stream_idle_timeout must not be negative")
	}
	if env := n.ClientKeyPassphraseEnv; env != "" && strings.ContainsAny(env, "= \t") {
		return fmt.Errorf("client_key_passphrase_env: %q is not a variable name", env)
	}
	// The environment is checked too, so a bad proxy variable stops the
	// daemon at start-up with its name (Claude Code refuses to launch).
	if _, err := netx.FromEnv(os.LookupEnv, n.NetxConfig()); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	return nil
}
