package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/sxh-io/sxh/internal/credstore"
)

// Provider keys and the daemon's environment (docs/protocol/keys.md,
// feature restart_env).

// KeyProvider is where one provider's key comes from in sxh-daemon:
// Source is "headers", "env", "helper", "stored" or "none".
type KeyProvider struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Source   string `json:"source"`
	Env      string `json:"env,omitempty"`
	EnvSet   bool   `json:"env_set"`
	Helper   bool   `json:"helper,omitempty"`
	Stored   bool   `json:"stored"`
	StoredIn string `json:"stored_in,omitempty"`
	Headers  bool   `json:"headers,omitempty"`
	// KeyID is 8 hex digits of a hash of the key in use salted with
	// the install's private salt, never a part of it.
	KeyID string `json:"key_id,omitempty"`
	// Origin is where the provider's key goes (scheme, host, port; ""
	// when the base URL cannot be parsed); StoredOrigin the origin the
	// stored key was stored for; OriginMismatch: the stored key is not
	// sent there.
	Origin         string `json:"origin,omitempty"`
	StoredOrigin   string `json:"stored_origin,omitempty"`
	OriginMismatch bool   `json:"origin_mismatch,omitempty"`
	// Unbound: the stored key has no recorded origin (stored before
	// keys were bound to one) and goes wherever the provider points.
	Unbound bool `json:"unbound,omitempty"`
	// Shell: asked with a session, the key in use is the variable of
	// the shell that started the session (session.keys.set).
	Shell bool `json:"shell,omitempty"`
}

// KeyVariable is a credential variable of the daemon's configuration.
// Set: the daemon's environment holds it; Source "launch" or "restart".
// Match is set when the request compared a value: true when the daemon
// holds the same one.
type KeyVariable struct {
	Name      string   `json:"name"`
	Role      string   `json:"role"`
	Providers []string `json:"providers,omitempty"`
	Set       bool     `json:"set"`
	Source    string   `json:"source,omitempty"`
	Match     *bool    `json:"match,omitempty"`
}

// KeyStatus is the result of runtime.keys.
type KeyStatus struct {
	Store     string        `json:"store"`
	Default   string        `json:"default"`
	Providers []KeyProvider `json:"providers"`
	Variables []KeyVariable `json:"variables"`
}

// Keys calls runtime.keys. compare holds values of the caller's own
// environment to compare with the daemon's: only salted hashes are sent
// (a fresh random salt per call), never the values.
func (c *Client) Keys(ctx context.Context, compare map[string]string) (KeyStatus, error) {
	var out KeyStatus
	err := c.Do(ctx, "runtime.keys", KeysParams(compare), &out)
	return out, err
}

// KeysParams are the params of runtime.keys comparing compare's values:
// a fresh random salt and the salted hash of each non-empty value
// (credstore.EnvHash), never a value.
func KeysParams(compare map[string]string) map[string]any {
	params := map[string]any{}
	if len(compare) == 0 {
		return params
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	s := hex.EncodeToString(salt)
	hashes := map[string]string{}
	for name, v := range compare {
		if v != "" {
			hashes[name] = credstore.EnvHash(s, name, v)
		}
	}
	params["salt"], params["hashes"] = s, hashes
	return params
}

// RestartResult is the result of runtime.restart.
type RestartResult struct {
	PID int `json:"pid"`
	// CarriedEnv and IgnoredEnv name the variables of env the new daemon
	// gets and those it refused (not credential variables).
	CarriedEnv []string `json:"carried_env"`
	IgnoredEnv []string `json:"ignored_env"`
}

// Restart calls runtime.restart (admin): the daemon restarts in place
// after letting running turns finish for up to drain (<0: the daemon's
// default), and the new daemon's environment gets env's credential
// variables. Send only the variables KeyStatus.Variables names.
func (c *Client) Restart(ctx context.Context, drain time.Duration, env map[string]string) (RestartResult, error) {
	params := map[string]any{}
	if drain >= 0 {
		params["drain_ms"] = drain.Milliseconds()
	}
	if len(env) > 0 {
		params["env"] = env
	}
	var out RestartResult
	err := c.Do(ctx, "runtime.restart", params, &out)
	return out, err
}

// CallerKeyEnv returns the values lookup holds for the variables of st
// (the caller's environment: os.LookupEnv), skipping unset and empty
// ones: what Restart may carry.
func CallerKeyEnv(st KeyStatus, lookup func(string) (string, bool)) map[string]string {
	out := map[string]string{}
	for _, v := range st.Variables {
		if val, ok := lookup(v.Name); ok && val != "" {
			out[v.Name] = val
		}
	}
	return out
}

// KeyEnvDiffers lists the credential variables the caller holds that
// the daemon lacks or holds with another value (st from Keys with the
// caller's values).
func KeyEnvDiffers(st KeyStatus) []string {
	var out []string
	for _, v := range st.Variables {
		if v.Match != nil && !*v.Match {
			out = append(out, v.Name)
		}
	}
	return out
}
