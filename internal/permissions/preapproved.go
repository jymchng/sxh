package permissions

import (
	"strings"
	"sync"
)

// Preapproved resources (Claude Code's WebFetch "Preapproved host"): a
// tool may register a predicate naming resources that are allowed
// without asking once no rule or mode decided otherwise. Deny and ask
// rules, grants and allow rules still come first; dontAsk and plan mode
// see an allow.

var (
	preapprovedMu sync.RWMutex
	preapproved   = map[string]func(resource string) bool{}
)

// RegisterPreapproved sets the preapproval predicate of a tool (nil
// removes it).
func RegisterPreapproved(tool string, fn func(resource string) bool) {
	preapprovedMu.Lock()
	defer preapprovedMu.Unlock()
	if fn == nil {
		delete(preapproved, tool)
		return
	}
	preapproved[tool] = fn
}

func isPreapproved(q Query) bool {
	preapprovedMu.RLock()
	fn := preapproved[q.Tool]
	preapprovedMu.RUnlock()
	return fn != nil && q.Resource != "" && fn(q.Resource)
}

// domainGrantPrefix marks a grant whose resource pattern is a host name
// (Claude Code's WebFetch(domain:host) rule): "domain:example.com".
const domainGrantPrefix = "domain:"

// webDomainTools are the tools whose "don't ask again" grant is the
// host of the call's URL.
var webDomainTools = map[string]bool{"web_fetch": true}

// hostOf is the lower-case host of a URL resource ("" if none).
func hostOf(resource string) string {
	raw := strings.TrimSpace(resource)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	i := strings.Index(raw, "://") + 3
	rest := raw[i:]
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		rest = rest[:j]
	}
	if at := strings.LastIndexByte(rest, '@'); at >= 0 {
		rest = rest[at+1:]
	}
	if strings.HasPrefix(rest, "[") {
		if j := strings.IndexByte(rest, ']'); j >= 0 {
			return strings.ToLower(rest[1:j])
		}
	}
	if j := strings.LastIndexByte(rest, ':'); j >= 0 {
		rest = rest[:j]
	}
	return strings.ToLower(rest)
}
