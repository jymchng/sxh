package shellenv

import "strings"

// KeyEnvFor picks, from environ (KEY=VALUE entries), the provider key
// variables the daemon named (shell.status key_env) that are set to a
// usable value: the keys of this shell that a new session takes
// (session.keys.set, OWN-100). The result is never empty-valued; it is
// an empty map when none is set.
func KeyEnvFor(environ []string, names []string) map[string]string {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		if ValidName(n) {
			want[n] = true
		}
	}
	out := map[string]string{}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !want[k] || strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\x00\r\n") {
			continue
		}
		out[k] = v
	}
	return out
}

// InsideSessionEnv reports whether an environment is a session's own
// (SXH_SESSION_ID, SXHCODE=1 or CLAUDECODE=1): a client started by a
// session's command, whose environment a project's settings may fill.
// Such a client never sends its keys to sxh-daemon (security review
// 2026-12-11; the daemon refuses them from a session's processes too).
func InsideSessionEnv(environ []string) bool {
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case k == "SXH_SESSION_ID" && v != "":
			return true
		case (k == "SXHCODE" || k == "CLAUDECODE") && v == "1":
			return true
		}
	}
	return false
}
