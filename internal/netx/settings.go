package netx

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
)

// Settings is the resolved network configuration of the process.
type Settings struct {
	// Proxy is the proxy every request goes through (nil = direct), and
	// ProxySource names where it came from ("HTTPS_PROXY",
	// "network.proxy", ...).
	Proxy       *url.URL
	ProxySource string
	// NoProxy is the raw bypass list (see Bypass).
	NoProxy string
	// ProxyRefused: the environment names a proxy that is not an http
	// or https URL (a SOCKS proxy, or a host:port left unrepaired with
	// CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR). As in Claude Code,
	// nothing fails at start: every request that would go through the
	// proxy is refused with ErrProxyNotHTTP, and requests NO_PROXY
	// covers go direct.
	ProxyRefused bool

	// ExtraCACerts is a PEM file of certificates trusted besides the
	// system store; ExtraCASource names its variable.
	ExtraCACerts  string
	ExtraCASource string
	// CertStore is the comma-separated list of trust sources ("bundled",
	// "system"); sxh has only the system store, so both mean it.
	CertStore string

	// ClientCert, ClientKey and ClientKeyPassphrase configure mutual TLS.
	ClientCert          string
	ClientKey           string
	ClientKeyPassphrase string
	// ClientCertNoReload keeps the pair read at start for the life of
	// the process: the files are not read again when they change
	// (CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION).
	ClientCertNoReload bool

	// InsecureSkipVerify turns server certificate checks off
	// (NODE_TLS_REJECT_UNAUTHORIZED=0).
	InsecureSkipVerify bool
	// DisableResponseCompression asks servers for uncompressed responses
	// (CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION).
	DisableResponseCompression bool

	// ProxyAuthHelper is the command that prints the Proxy-Authorization
	// value of the proxy ("" = none), ProxyAuthTTL how long a value is
	// kept (proxyauth.go).
	ProxyAuthHelper string
	ProxyAuthTTL    time.Duration

	// Warnings are problems that did not stop the configuration (an
	// unreadable CA file, a repaired proxy URL). The daemon logs them.
	Warnings []string
}

// Config is the daemon configuration's network section, the fallback for
// what the environment does not set (internal/config fills it).
type Config struct {
	Proxy                  string
	NoProxy                string
	ExtraCACerts           string
	CertStore              string
	ClientCert             string
	ClientKey              string
	ClientKeyPassphraseEnv string
	// ProxyAuthHelper is the top-level "proxyAuthHelper" of the daemon's
	// settings (user, flag, managed): a shell command that prints the
	// Proxy-Authorization value. It runs only when
	// CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER is true.
	ProxyAuthHelper string
}

// Lookup reads one environment variable (os.LookupEnv in production).
type Lookup func(string) (string, bool)

// Aliased resolves the SXH_ / Claude Code name pairs of envx over lookup
// (nil = the process environment): asking for either name of a pair
// returns the SXH_ name's value when set, else the Claude Code name's.
func Aliased(lookup Lookup) Lookup {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	return Lookup(envx.Aliased(envx.Source(lookup)))
}

// proxyVars is the order in which Claude Code picks its proxy.
var proxyVars = []string{"https_proxy", "HTTPS_PROXY", "http_proxy", "HTTP_PROXY"}

// FromEnv resolves the settings from the environment, falling back to
// cfg. An unusable proxy (a SOCKS URL, a URL that does not parse) is an
// error naming its variable, so the daemon refuses to start with it.
func FromEnv(lookup Lookup, cfg Config) (Settings, error) {
	lookup = Aliased(lookup)
	get := func(names ...string) (string, string) {
		for _, n := range names {
			if v, ok := lookup(n); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v), n
			}
		}
		return "", ""
	}
	var s Settings

	raw, src := get(proxyVars...)
	if raw == "" && strings.TrimSpace(cfg.Proxy) != "" {
		raw, src = strings.TrimSpace(cfg.Proxy), "network.proxy"
	}
	if raw != "" && src != "network.proxy" && (isSOCKS(raw) || !strings.Contains(raw, "://") && envTruthy(lookup, EnvDisableProxySchemeRepair)) {
		// Claude Code refuses such a proxy per request, not at start.
		s.ProxyRefused, s.ProxySource = true, src
		s.Warnings = append(s.Warnings, fmt.Sprintf("%s is not an http or https URL: requests that would go through the proxy are not sent", src))
		raw = ""
	}
	if raw != "" {
		u, repaired, err := ParseProxyURL(raw)
		if err != nil {
			return Settings{}, fmt.Errorf("%s: %w", src, err)
		}
		if repaired {
			s.Warnings = append(s.Warnings, fmt.Sprintf("%s has no scheme; using %s (write the proxy as a full URL)", src, Redact(u)))
		}
		s.Proxy, s.ProxySource = u, src
		if v, _ := get(EnvEnableProxyAuthHelper); truthy(v) && strings.TrimSpace(cfg.ProxyAuthHelper) != "" {
			if repaired {
				s.Warnings = append(s.Warnings, "proxyAuthHelper was not run: HTTPS_PROXY (or https_proxy) was set as host:port, with no http:// or https://, when sxh started, so its credential would go to the proxy unencrypted. Requests may fail with 407. Set the variable to a full URL and restart sxh: https://host:port if the proxy takes TLS on that port; http://host:port sends the proxy credential unencrypted.")
			} else {
				s.ProxyAuthHelper, s.ProxyAuthTTL = strings.TrimSpace(cfg.ProxyAuthHelper), DefaultProxyAuthTTL
				if d, ok := Millis(lookup, EnvProxyAuthHelperTTL); ok && d > 0 {
					s.ProxyAuthTTL = d
				}
			}
		}
	}
	s.NoProxy = mergeNoProxy(lookup, cfg.NoProxy)

	s.ExtraCACerts, s.ExtraCASource = get("SXH_EXTRA_CA_CERTS", "NODE_EXTRA_CA_CERTS")
	if s.ExtraCACerts == "" && cfg.ExtraCACerts != "" {
		s.ExtraCACerts, s.ExtraCASource = cfg.ExtraCACerts, "network.extra_ca_certs"
	}
	s.CertStore, _ = get("CLAUDE_CODE_CERT_STORE")
	if s.CertStore == "" {
		s.CertStore = cfg.CertStore
	}
	if err := checkCertStore(s.CertStore); err != nil {
		return Settings{}, err
	}

	s.ClientCert, _ = get("CLAUDE_CODE_CLIENT_CERT")
	if s.ClientCert == "" {
		s.ClientCert = cfg.ClientCert
	}
	s.ClientKey, _ = get("CLAUDE_CODE_CLIENT_KEY")
	if s.ClientKey == "" {
		s.ClientKey = cfg.ClientKey
	}
	s.ClientCertNoReload = envTruthy(lookup, EnvDisableMTLSReload)
	// The passphrase is not trimmed: spaces may be part of it.
	for _, n := range []string{"CLAUDE_CODE_CLIENT_KEY_PASSPHRASE", cfg.ClientKeyPassphraseEnv} {
		if n == "" {
			continue
		}
		if v, ok := lookup(n); ok && v != "" {
			s.ClientKeyPassphrase = v
			break
		}
	}
	if (s.ClientCert == "") != (s.ClientKey == "") {
		s.Warnings = append(s.Warnings, "mTLS: a client certificate needs both a certificate and a key file; no client certificate is sent")
	}

	if v, _ := get("SXH_TLS_REJECT_UNAUTHORIZED", "NODE_TLS_REJECT_UNAUTHORIZED"); v == "0" {
		s.InsecureSkipVerify = true
		s.Warnings = append(s.Warnings, "TLS certificate verification is disabled (NODE_TLS_REJECT_UNAUTHORIZED=0): connections can be intercepted")
	}
	if v, _ := get("CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION"); truthy(v) {
		s.DisableResponseCompression = true
	}
	return s, nil
}

// mergeNoProxy joins no_proxy and NO_PROXY when both are set and differ
// (Claude Code reads both); "*" in either wins. cfg is the fallback.
func mergeNoProxy(lookup Lookup, cfg string) string {
	lower, _ := lookup("no_proxy")
	upper, _ := lookup("NO_PROXY")
	lower, upper = strings.TrimSpace(lower), strings.TrimSpace(upper)
	switch {
	case lower == "*" || upper == "*":
		return "*"
	case lower != "" && upper != "" && lower != upper:
		return lower + "," + upper
	case lower != "":
		return lower
	case upper != "":
		return upper
	}
	return strings.TrimSpace(cfg)
}

// EnvDisableProxySchemeRepair is Claude Code's
// CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR: a proxy variable written as
// host:port is not read as http://host:port.
const EnvDisableProxySchemeRepair = "CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR"

// EnvDisableMTLSReload is Claude Code's
// CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION. Claude Code
// 2.1.337 (`YWo`) reads the client certificate and key files again
// when a connection went stale or the server answered its page for a
// missing or refused client certificate, and sends the request once
// more ("Stale connection — reloaded rotated mTLS client material");
// with the variable set, or without CLAUDE_CODE_CLIENT_CERT, it does
// not. sxh reads the files again whenever they changed, at the next
// connection; with the variable set it keeps the pair it read first.
const EnvDisableMTLSReload = "CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION"

// ErrProxyNotHTTP refuses a request that would go through a proxy that
// is not an http or https URL, with Claude Code's text.
var ErrProxyNotHTTP = errors.New("The proxy setting (HTTPS_PROXY or ALL_PROXY) is not an http or https URL, so this request was not sent.")

func isSOCKS(raw string) bool {
	i := strings.Index(raw, "://")
	return i > 0 && strings.HasPrefix(strings.ToLower(raw[:i]), "socks")
}

func envTruthy(lookup Lookup, name string) bool {
	v, ok := lookup(name)
	return ok && truthy(v)
}

// ParseProxyURL checks a proxy setting. A value without a scheme gets
// http:// (repaired is then true). Only http and https proxies are
// supported.
func ParseProxyURL(raw string) (u *url.URL, repaired bool, err error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw, repaired = "http://"+raw, true
	}
	u, err = url.Parse(raw)
	if err != nil {
		return nil, false, fmt.Errorf("invalid proxy URL %q: %v", RedactString(raw), err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	case "socks", "socks4", "socks4a", "socks5", "socks5h":
		return nil, false, fmt.Errorf("%s proxies are not supported (Claude Code does not support SOCKS proxies either); use an http:// or https:// proxy", u.Scheme)
	default:
		return nil, false, fmt.Errorf("the proxy %q is not an http:// or https:// URL", RedactString(raw))
	}
	if u.Hostname() == "" {
		return nil, false, fmt.Errorf("the proxy %q names no host", RedactString(raw))
	}
	u.Scheme = strings.ToLower(u.Scheme)
	return u, repaired, nil
}

func checkCertStore(v string) error {
	if v == "" {
		return nil
	}
	for _, p := range strings.Split(v, ",") {
		switch strings.TrimSpace(strings.ToLower(p)) {
		case "bundled", "system", "":
		default:
			return fmt.Errorf("cert store %q: the sources are \"bundled\" and \"system\"", p)
		}
	}
	return nil
}

// Redact hides the password of a proxy URL for logs.
func Redact(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.Redacted()
}

// RedactString hides credentials in a URL-like string.
func RedactString(s string) string {
	if u, err := url.Parse(s); err == nil && u.User != nil {
		return u.Redacted()
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		if j := strings.Index(s, "://"); j >= 0 && j < i {
			return s[:j+3] + "***@" + s[i+1:]
		}
		return "***@" + s[i+1:]
	}
	return s
}

func truthy(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v != "" && v != "0" && v != "false" && v != "no" && v != "off"
}

// Millis reads a millisecond count of Claude Code's variables
// (API_TIMEOUT_MS, MCP_TIMEOUT, ...). ok is false when unset or invalid.
func Millis(lookup Lookup, name string) (d time.Duration, ok bool) {
	lookup = Aliased(lookup)
	v, set := lookup(name)
	if !set || strings.TrimSpace(v) == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return time.Duration(n * float64(time.Millisecond)), true
}

// Duration reads an sxh duration variable ("90s", "10m"), also accepting
// a bare number of milliseconds.
func Duration(lookup Lookup, name string) (d time.Duration, ok bool) {
	lookup = Aliased(lookup)
	v, set := lookup(name)
	v = strings.TrimSpace(v)
	if !set || v == "" {
		return 0, false
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return d, true
	}
	return Millis(lookup, name)
}
