package providers

import (
	"errors"
	"fmt"
	"strings"
)

// NoKeyError is the failure of a request for which no API key was found
// anywhere: not in the session's settings env or the daemon's
// environment (the provider's apiKeyEnv), not from an apiKeyHelper, and
// not stored with `sxh auth set`. A KeyFunc returns it.
//
// Keyless: the provider names a key variable that is unset, so the
// request is still sent without a key (a local endpoint may need none);
// the error replaces the endpoint's 401 or 403 answer. Otherwise the
// provider names no key source at all and the request is not sent.
type NoKeyError struct {
	Provider string
	// Env is the provider's apiKeyEnv ("" when it names none).
	Env     string
	Keyless bool
	// Status is the endpoint's refusal (401 or 403) of a keyless request.
	Status int
	// Withheld: a key is stored for the provider but not sent to this
	// request's origin (Origin; "" when its base URL cannot be parsed),
	// because it was stored for StoredOrigin.
	Withheld             bool
	StoredOrigin, Origin string
}

// Error names the fix for the person at the terminal: it is not an
// invitation to the model, and the commands refuse to carry or store
// keys from inside a session (security review 2026-12-11).
func (e *NoKeyError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "No API key for provider %q: ", e.Provider)
	if e.Withheld {
		if e.Origin == "" {
			b.WriteString("the provider's base URL cannot be parsed, so sxh does not send the stored key. ")
			b.WriteString("The user can correct the base URL in the settings.")
			return b.String()
		}
		fmt.Fprintf(&b, "the key stored for it was stored for %s, and this request goes to %s, so sxh does not send it. ", e.StoredOrigin, e.Origin)
		fmt.Fprintf(&b, "If that endpoint is right, the user can store the key again in their own terminal, outside sxh: `sxh auth set %s`.", e.Provider)
		return b.String()
	}
	if e.Env != "" {
		fmt.Fprintf(&b, "$%s is not set in the shell that started the session, sxh-daemon's environment or the session's settings env, and no key is stored. ", e.Env)
	} else {
		b.WriteString("no key is stored and the provider names no apiKeyEnv, apiKeyHelper or authorization header. ")
	}
	fmt.Fprintf(&b, "The user can fix this in their own terminal, outside sxh: `sxh auth set %s`", e.Provider)
	if e.Env != "" {
		fmt.Fprintf(&b, ", or export %s there and start sxh (or resume the session) from that shell", e.Env)
	}
	b.WriteString(" (these commands do not take keys from inside a session).")
	if e.Status != 0 {
		fmt.Fprintf(&b, " (The endpoint answered %d to the request sent without a key.)", e.Status)
	}
	return b.String()
}

// AsNoKey extracts a *NoKeyError from an error chain.
func AsNoKey(err error) (*NoKeyError, bool) {
	var nk *NoKeyError
	if errors.As(err, &nk) {
		return nk, true
	}
	return nil, false
}
