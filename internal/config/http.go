package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// HTTPTokenFile is the name, inside data_dir, of the file that holds the
// bearer token the daemon generates for the HTTP transport when no
// auth.tokens are configured.
const HTTPTokenFile = "http.token"

// HTTPTokenPath returns the generated-token file of a data directory.
func HTTPTokenPath(dataDir string) string { return filepath.Join(dataDir, HTTPTokenFile) }

// IsLoopbackHost reports whether host (no port) is a loopback name or
// address: "localhost", 127.0.0.0/8 or ::1.
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// IsLoopbackListen reports whether a listen address ("host:port") binds
// only a loopback interface. An empty or wildcard host (":7600",
// "0.0.0.0:7600") is not loopback.
func IsLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	return IsLoopbackHost(host)
}

func applyHTTPEnv(c *Config) {
	envList("SXH_HTTP_ALLOWED_HOSTS", &c.HTTP.AllowedHosts)
	envList("SXH_HTTP_ALLOWED_ORIGINS", &c.HTTP.AllowedOrigins)
	envBool("SXH_HTTP_INSECURE_NO_AUTH", &c.HTTP.InsecureNoAuth)
}

// envList reads a comma-separated list.
func envList(name string, dst *[]string) {
	v, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(v) == "" {
		return
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	*dst = out
}

// ValidateHTTPListen applies the rules that tie the listen address to
// authentication: a non-loopback address needs explicit auth.tokens and
// never accepts insecure_no_auth. The HTTP transport calls it again at
// start, so a configuration that skipped Validate is refused too.
func ValidateHTTPListen(listen string, h HTTP, a Auth) error {
	listen = strings.TrimSpace(listen)
	if listen == "" {
		return fmt.Errorf("config: http.listen is required when http is enabled")
	}
	if _, _, err := net.SplitHostPort(listen); err != nil {
		return fmt.Errorf("config: http.listen %q must be host:port", listen)
	}
	if IsLoopbackListen(listen) {
		return nil
	}
	if h.InsecureNoAuth {
		return fmt.Errorf("config: http.insecure_no_auth is refused on the non-loopback listen address %q", listen)
	}
	if len(a.Tokens) == 0 {
		return fmt.Errorf("config: http.listen %q is not a loopback address: configure auth.tokens (or SXH_AUTH_TOKEN), or listen on 127.0.0.1", listen)
	}
	return nil
}

// validateHTTP checks the HTTP transport settings. A disabled transport
// is not checked.
func validateHTTP(c *Config) error {
	if !c.HTTP.Enabled {
		return nil
	}
	if err := ValidateHTTPListen(c.HTTP.Listen, c.HTTP, c.Auth); err != nil {
		return err
	}
	for _, h := range c.HTTP.AllowedHosts {
		if strings.TrimSpace(h) == "" || strings.ContainsAny(h, "/ \t") {
			return fmt.Errorf("config: http.allowed_hosts entry %q must be a host or host:port", h)
		}
	}
	for _, o := range c.HTTP.AllowedOrigins {
		u, err := url.Parse(o)
		if err != nil || u.Scheme == "" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return fmt.Errorf("config: http.allowed_origins entry %q must be scheme://host[:port] (exact origin, no path, no wildcard)", o)
		}
	}
	return nil
}
