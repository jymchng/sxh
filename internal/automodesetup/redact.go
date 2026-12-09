package automodesetup

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const unparseableRemote = "(unparseable remote URL redacted)"

var (
	scpRemoteRE   = regexp.MustCompile(`^[\w.~/][\w.:/~-]*$`)
	scpDashRE     = regexp.MustCompile(`[:/@]-`)
	pathSegmentRE = regexp.MustCompile(`^[\w.][\w.-]*$`)
	urlHostRE     = regexp.MustCompile(`^[\w.\[][\w.:\[\]-]*$`)
	hostNameRE    = regexp.MustCompile(`^[a-zA-Z0-9.][a-zA-Z0-9.-]*$`)
	leadingHostRE = regexp.MustCompile(`^([a-zA-Z0-9.][a-zA-Z0-9.-]*)`)
	// userinfoRE strips "user:secret@" from anything URL-shaped in the
	// finished recon block.
	userinfoRE = regexp.MustCompile(`://[^/\s\\]*@`)
)

// odd reports a character a remote URL must not have: a space, a
// control or non-ASCII character, a backslash or a percent sign.
func odd(s string) bool {
	for _, r := range s {
		if r <= ' ' || r > '~' || r == '\\' || r == '%' {
			return true
		}
	}
	return false
}

// RedactRemoteURL keeps the host and the last two path segments of a
// git remote URL and drops everything else (userinfo, query, tokens).
func RedactRemoteURL(raw string) string {
	if len(raw) > 2048 || odd(raw) {
		return unparseableRemote
	}
	if strings.HasPrefix(raw, "//") && strings.Contains(raw, "@") {
		out := RedactRemoteURL("redacted:" + raw)
		return strings.TrimPrefix(out, "redacted:")
	}
	if !strings.Contains(raw, "://") {
		if i := strings.Index(raw, "@"); i != -1 {
			rest := raw[i+1:]
			if strings.Contains(rest, "@") {
				return unparseableRemote
			}
			raw = rest
		}
		if scpRemoteRE.MatchString(raw) && !scpDashRE.MatchString(raw) {
			return raw
		}
		return unparseableRemote
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return unparseableRemote
	}
	var keep []string
	for _, seg := range strings.Split(u.Path, "/") {
		if seg != "" && pathSegmentRE.MatchString(seg) {
			keep = append(keep, seg)
		}
	}
	if len(keep) > 2 {
		keep = keep[len(keep)-2:]
	}
	if !urlHostRE.MatchString(u.Host) {
		return unparseableRemote
	}
	out := strings.ToLower(u.Scheme) + "://" + u.Host
	if len(keep) > 0 {
		out += "/" + strings.Join(keep, "/")
	}
	return out
}

// remoteHost is the host of a redacted remote, when it is a plain name.
func remoteHost(redacted string) string {
	var host string
	if i := strings.Index(redacted, "://"); i != -1 {
		rest := redacted[i+3:]
		if j := strings.Index(rest, "/"); j > 0 {
			host = rest[:j]
		}
	} else if i := strings.Index(redacted, ":"); i > 1 {
		host = redacted[:i]
	}
	if host != "" && safeToken(host) {
		return host
	}
	return ""
}

var wordCharRE = regexp.MustCompile(`\w`)

// safeToken is an owner, repository or host name that can be shown.
func safeToken(s string) bool {
	return len(s) > 0 && len(s) <= 100 && pathSegmentRE.MatchString(s) && wordCharRE.MatchString(s)
}

// knownVCSHosts are the hosts whose owner/repo shape is understood.
var knownVCSHosts = []string{"github.com", "gitlab.com", "bitbucket.org"}

var dotGitRE = regexp.MustCompile(`(?i)\.git/?$`)

// HostOwnerRepo reads "host/owner/repo" from a remote URL on a known
// host (or on extraHost, this repository's own); "" otherwise. A URL
// with a password, a port or an unexpected user is refused.
func HostOwnerRepo(raw, extraHost string) string {
	if odd(raw) {
		return ""
	}
	hosts := append([]string(nil), knownVCSHosts...)
	if extraHost != "" && safeToken(extraHost) {
		hosts = append(hosts, strings.ToLower(extraHost))
	}
	var host, path string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		if _, has := u.User.Password(); has {
			return ""
		}
		user := u.User.Username()
		switch strings.ToLower(u.Scheme) {
		case "https":
			if u.User != nil {
				return ""
			}
		case "ssh", "git":
			if user != "" && user != "git" {
				return ""
			}
		default:
			return ""
		}
		if u.Port() != "" {
			return ""
		}
		host, path = u.Hostname(), u.Path
	} else {
		i := strings.Index(raw, ":")
		if i <= 0 {
			return ""
		}
		head := raw[:i]
		if !strings.HasPrefix(head, "git@") {
			return ""
		}
		host = head[4:]
		path = raw[i+1:]
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
	}
	if !oneOf(strings.ToLower(host), hosts) {
		return ""
	}
	path = strings.TrimSuffix(dotGitRE.ReplaceAllString(path, ""), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 3 || parts[0] != "" || !safeToken(parts[1]) || !safeToken(parts[2]) {
		return ""
	}
	return strings.ToLower(host) + "/" + parts[1] + "/" + parts[2]
}

// isGitHub reports github.com itself.
func isGitHub(host string) bool { return strings.EqualFold(host, "github.com") }

var oddLineRE = regexp.MustCompile("[\r\n\v\f\u0085\u2028\u2029]")

// showName returns a name fit for a markdown line, or a marker.
func showName(s string) string {
	t := strings.TrimSpace(s)
	if len(t) > 0 && len(t) <= 120 && !oddLineRE.MatchString(s) && !strings.Contains(s, "`") &&
		!strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "-") && !strings.HasPrefix(t, ">") && !strings.HasPrefix(t, "<<<") {
		return s
	}
	return "(unusual name redacted)"
}

// offerable is a permissions.allow rule that can be shown verbatim and
// so offered for removal.
func offerable(rule string) bool {
	return showName(rule) == rule && strings.TrimSpace(rule) == rule && userinfoRE.ReplaceAllString(rule, "://") == rule
}

// escapeMarkers keeps line separators and backticks of quoted content
// from breaking out of its block.
func escapeMarkers(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\u2028', '\u2029', '\u0085', '`':
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// hostOfURL is the host of an http(s) URL seen in a command or a
// config file; "" when it carries credentials or is not a plain name.
func hostOfURL(raw string) string {
	rest := raw
	for _, p := range []string{"https://", "http://", "HTTPS://", "HTTP://"} {
		if len(rest) >= len(p) && strings.EqualFold(rest[:len(p)], p) {
			rest = rest[len(p):]
			break
		}
	}
	if !strings.Contains(rest, "@") {
		return leadingHostRE.FindString(rest)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.User != nil {
		tail := ""
		if i := strings.IndexAny(rest, "/?#"); i != -1 {
			tail = rest[i+1:]
		}
		if strings.Contains(tail, "@") || !strings.Contains(u.Hostname(), ".") {
			return ""
		}
	}
	if h := u.Hostname(); h != "" && hostNameRE.MatchString(h) {
		return h
	}
	return ""
}
