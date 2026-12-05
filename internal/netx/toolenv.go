package netx

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
)

// ToolProxyEnv returns the proxy variables of other tools derived from a
// command's HTTP_PROXY / HTTPS_PROXY (SXH_HTTP_PROXY / SXH_HTTPS_PROXY,
// then CLAUDE_CODE_HTTP_PROXY / CLAUDE_CODE_HTTPS_PROXY as a last resort) and NO_PROXY, as Claude Code
// adds them to its shell commands: Yarn, npm, global-agent, Electron,
// Docker, the Google Cloud SDK, fsspec and the JVM. A variable the
// command already has is left alone. env is the command's KEY=VALUE list
// (the last entry of a name wins); names it lacks are read with
// fallback (os.LookupEnv for the daemon's environment; nil = none).
func ToolProxyEnv(env []string, fallback Lookup) []string {
	vals := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			vals[k] = v
		}
	}
	get := func(k string) (string, bool) {
		if v, ok := vals[k]; ok {
			return v, true
		}
		if fallback != nil {
			return fallback(k)
		}
		return "", false
	}
	first := func(names ...string) string {
		for _, n := range names {
			if v, ok := get(n); ok && v != "" {
				return v
			}
		}
		return ""
	}
	httpP := first(append([]string{"HTTP_PROXY", "http_proxy"}, envx.Names("CLAUDE_CODE_HTTP_PROXY")...)...)
	httpsP := first(append([]string{"HTTPS_PROXY", "https_proxy"}, envx.Names("CLAUDE_CODE_HTTPS_PROXY")...)...)
	if httpP == "" && httpsP == "" {
		return nil
	}
	lower, _ := get("no_proxy")
	upper, _ := get("NO_PROXY")
	noProxy := upper
	switch {
	case lower != "" && upper != "" && lower != upper:
		noProxy = lower + "," + upper
	case lower != "":
		noProxy = lower
	}
	hp, sp := parseProxyParts(httpP), parseProxyParts(httpsP)
	if sp.host == "" {
		sp = hp
	}
	var out []string
	set := func(k, v string) {
		if v == "" {
			return
		}
		if _, ok := get(k); ok {
			return
		}
		out = append(out, k+"="+v)
	}
	set("YARN_HTTP_PROXY", httpP)
	set("YARN_HTTPS_PROXY", httpsP)
	set("npm_config_proxy", httpP)
	set("npm_config_https_proxy", httpsP)
	set("npm_config_noproxy", noProxy)
	set("GLOBAL_AGENT_HTTP_PROXY", httpP)
	set("GLOBAL_AGENT_HTTPS_PROXY", httpsP)
	set("GLOBAL_AGENT_NO_PROXY", noProxy)
	set("ELECTRON_GET_USE_PROXY", "1")
	set("DOCKER_HTTP_PROXY", httpP)
	set("DOCKER_HTTPS_PROXY", httpsP)
	if sp.host != "" {
		set("CLOUDSDK_PROXY_TYPE", "http")
		set("CLOUDSDK_PROXY_ADDRESS", sp.host)
		set("CLOUDSDK_PROXY_PORT", sp.port)
		set("CLOUDSDK_PROXY_USERNAME", sp.user)
		set("CLOUDSDK_PROXY_PASSWORD", sp.pass)
	}
	set("FSSPEC_GCS", `{"session_kwargs": {"trust_env": true}}`)
	if sp.host != "" {
		cur, _ := get("JAVA_TOOL_OPTIONS")
		if !strings.Contains(cur, "-Dhttps.proxyHost=") {
			opts := javaProxyOptions(hp, sp, noProxy)
			if cur != "" {
				opts = cur + " " + opts
			}
			if len(opts) <= maxJavaToolOptions {
				out = append(out, "JAVA_TOOL_OPTIONS="+opts)
			}
		}
	}
	return out
}

// maxJavaToolOptions bounds JAVA_TOOL_OPTIONS (Claude Code: 98304 bytes).
const maxJavaToolOptions = 98304

type proxyParts struct{ host, port, user, pass string }

func parseProxyParts(raw string) proxyParts {
	if raw == "" {
		return proxyParts{}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return proxyParts{}
	}
	p := proxyParts{host: u.Hostname(), port: u.Port()}
	if p.port == "" {
		p.port = defaultPort(u.Scheme)
	}
	if u.User != nil {
		p.user = u.User.Username()
		p.pass, _ = u.User.Password()
	}
	return p
}

var javaUnsafe = regexp.MustCompile(`[ \t\n\v\f\r'"]`)

func javaProxyOptions(h, s proxyParts, noProxy string) string {
	var opts []string
	add := func(k, v string) {
		if v != "" && !javaUnsafe.MatchString(v) {
			opts = append(opts, "-D"+k+"="+v)
		}
	}
	add("http.proxyHost", h.host)
	add("http.proxyPort", h.port)
	add("https.proxyHost", s.host)
	add("https.proxyPort", s.port)
	add("http.proxyUser", h.user)
	add("http.proxyPassword", h.pass)
	add("https.proxyUser", s.user)
	add("https.proxyPassword", s.pass)
	if noProxy != "" {
		add("http.nonProxyHosts", javaNonProxyHosts(noProxy))
	}
	opts = append(opts, "-Djdk.http.auth.tunneling.disabledSchemes=", "-Djdk.http.auth.proxying.disabledSchemes=")
	return strings.Join(opts, " ")
}

// javaNonProxyHosts converts NO_PROXY to http.nonProxyHosts: ".x"
// becomes "*.x" and an IPv4 CIDR block of /8 to /24 becomes wildcards.
func javaNonProxyHosts(noProxy string) string {
	var out []string
	for _, e := range strings.FieldsFunc(noProxy, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		if strings.HasPrefix(e, ".") {
			out = append(out, "*"+e)
			continue
		}
		out = append(out, cidrWildcards(e)...)
	}
	return strings.Join(out, "|")
}

func cidrWildcards(e string) []string {
	addr, bits, ok := strings.Cut(e, "/")
	if !ok {
		return []string{e}
	}
	parts := strings.Split(addr, ".")
	n, err := strconv.Atoi(bits)
	if len(parts) != 4 || err != nil {
		return []string{e}
	}
	oct := make([]int, 4)
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || v > 255 {
			return []string{e}
		}
		oct[i] = v
	}
	if n < 8 || n > 24 {
		return []string{e}
	}
	whole, rest := n/8, n%8
	join := func(o []int) string {
		s := make([]string, len(o))
		for i, v := range o {
			s[i] = strconv.Itoa(v)
		}
		return strings.Join(s, ".")
	}
	if rest == 0 {
		return []string{join(oct[:whole]) + ".*"}
	}
	span := 1 << (8 - rest)
	if span > 16 {
		return []string{e}
	}
	start := oct[whole] - oct[whole]%span
	var out []string
	for v := start; v < start+span; v++ {
		out = append(out, join(append(append([]int{}, oct[:whole]...), v))+".*")
	}
	return out
}
