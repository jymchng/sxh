package web

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/idna"
)

var (
	domainSchemeRE = regexp.MustCompile(`^(?i:https?:)?//`)
	domainHostRE   = regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)*$`)
	domainStarsRE  = regexp.MustCompile(`^/\*+$`)
	domainIDNA     = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(false))
)

// NormalizeDomain writes one entry of WebSearch's allowed_domains or
// blocked_domains as the search backends take it, as Claude Code
// 2.1.353 does before it sends the lists on (measured with 104 forms,
// docs/cc-parity/captures/cc-2.1.353/websearch-domains). Every entry
// is trimmed. An entry written as a URL (`https://`, `http://` or `//`
// first) or with a leading `*.` loses those, its host is put in lower
// case (Punycode for other scripts), its fragment goes, and its path
// stays as a URL parser writes it (`/`, `/*` and `/**` alone are
// dropped). Such an entry is left as written when it is not a plain
// host and path: with a port, credentials, a query, white space, a
// `..` segment, or a host that is not dot-separated labels.
func NormalizeDomain(entry string) string {
	entry = strings.TrimSpace(entry)
	rest := domainSchemeRE.ReplaceAllString(entry, "")
	rest = strings.TrimPrefix(rest, "*.")
	if rest == entry {
		return entry
	}
	if strings.ContainsAny(rest, " \t\r\n") {
		return entry
	}
	rest, _, _ = strings.Cut(rest, "#")
	if strings.Contains(rest, "?") {
		return entry
	}
	rest = strings.ReplaceAll(rest, `\`, "/")
	host, path := rest, ""
	if i := strings.Index(rest, "/"); i >= 0 {
		host, path = rest[:i], rest[i:]
	}
	if strings.ContainsAny(host, ":@") {
		return entry
	}
	if strings.IndexFunc(host, func(r rune) bool { return r > 0x7f }) >= 0 {
		ascii, err := domainIDNA.ToASCII(host)
		if err != nil {
			return entry
		}
		host = ascii
	}
	host = strings.ToLower(host)
	if !domainHostRE.MatchString(host) {
		return entry
	}
	path, ok := domainPath(path)
	if !ok {
		return entry
	}
	if path == "/" || domainStarsRE.MatchString(path) {
		path = ""
	}
	return host + path
}

// domainPath is a path as a URL parser writes it: `.` segments removed,
// the characters of the path percent-encode set encoded. ok is false
// for a path with a `..` segment.
func domainPath(path string) (string, bool) {
	if path == "" {
		return "", true
	}
	segs := strings.Split(path[1:], "/")
	out := make([]string, 0, len(segs))
	for i, seg := range segs {
		switch strings.ToLower(seg) {
		case "..", ".%2e", "%2e.", "%2e%2e":
			return "", false
		case ".", "%2e":
			if i == len(segs)-1 {
				out = append(out, "")
			}
			continue
		}
		out = append(out, seg)
	}
	var b strings.Builder
	for _, c := range []byte("/" + strings.Join(out, "/")) {
		if c <= 0x20 || c >= 0x7f || strings.IndexByte("\"<>^`{}", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String(), true
}

// normalizeDomains normalises a list and drops repeats.
func normalizeDomains(list []string) []string {
	if len(list) == 0 {
		return list
	}
	out := make([]string, len(list))
	for i, d := range list {
		out[i] = NormalizeDomain(d)
	}
	return dedupe(out)
}
