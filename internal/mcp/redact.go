package mcp

import "regexp"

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
