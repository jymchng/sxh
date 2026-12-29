package mcp

import (
	"net/url"
	"regexp"
	"strings"
)

// Redacted stands for a secret value in what the mcp commands print.
const Redacted = "[REDACTED]"

// sensitiveKey is Claude Code 2.1.337's key-name test (bundle fkr,
// sensitiveKeyWord): a header or environment variable whose name holds
// one of these words has a secret value.
var sensitiveKey = regexp.MustCompile(`(?i)api[_-]?key|secret|token|password|passwd|credential|bearer|authorization|auth[_-]?header|memory[_-]?request[_-]?mac|cookie|session[_-]?(?:id|key)|connection[_-]?string|(?:private|ssh|encryption|signing|access|deploy|master|license)[_-]?key|client[_-]?secret`)

// SensitiveKey reports whether the value of a header or environment
// variable named key is shown as Redacted by "sxh mcp get" and "sxh mcp
// add" (Claude Code 2.1.346).
func SensitiveKey(key string) bool { return sensitiveKey.MatchString(key) }

// RedactValue is value as the mcp commands show it under key.
func RedactValue(key, value string) string {
	if SensitiveKey(key) {
		return Redacted
	}
	return value
}

// RedactObject is a copy of a headers or env object with the secret
// values replaced by Redacted.
func RedactObject(o Object) Object {
	out := make(Object, len(o))
	for i, f := range o {
		out[i] = f
		if SensitiveKey(f.Key) {
			out[i].Value = []byte(`"` + Redacted + `"`)
		}
	}
	return out
}

// urlInText finds the URLs of an error text.
var urlInText = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>]+`)

// RedactURLs is text with the secrets of its URLs replaced by Redacted:
// the user and password, and every value of the query (a server's URL
// can hold a key there, and Go's errors print the URL of the request
// that failed). A server's error goes to the conversation, the screens
// and the log, so it is stored redacted.
func RedactURLs(text string) string {
	return urlInText.ReplaceAllStringFunc(text, func(raw string) string {
		// Punctuation that ends the URL in a sentence stays outside.
		tail := ""
		for len(raw) > 0 && strings.ContainsRune(".,;:)]}", rune(raw[len(raw)-1])) {
			tail = raw[len(raw)-1:] + tail
			raw = raw[:len(raw)-1]
		}
		u, err := url.Parse(raw)
		if err != nil {
			i := strings.Index(raw, "://")
			return raw[:i+3] + Redacted + tail
		}
		if u.User == nil && u.RawQuery == "" {
			return raw + tail
		}
		var b strings.Builder
		b.WriteString(u.Scheme + "://")
		if u.User != nil {
			b.WriteString(Redacted + "@")
		}
		b.WriteString(u.Host + u.EscapedPath())
		if u.RawQuery != "" {
			b.WriteByte('?')
			for i, kv := range strings.Split(u.RawQuery, "&") {
				if i > 0 {
					b.WriteByte('&')
				}
				k, _, has := strings.Cut(kv, "=")
				b.WriteString(k)
				if has {
					b.WriteString("=" + Redacted)
				}
			}
		}
		if u.Fragment != "" {
			b.WriteString("#" + Redacted)
		}
		return b.String() + tail
	})
}
