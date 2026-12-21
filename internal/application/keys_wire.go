package application

// Wire types of runtime.keys and the env of runtime.restart
// (docs/protocol/keys.md); they live here because dto imports this
// package:
// where each provider's credentials come from and which credential
// variables sxh-daemon's environment holds. Never a value: a client
// that wants to compare its own values sends salted hashes
// (credstore.EnvHash) and gets booleans back.

// RuntimeKeysParams are the params of runtime.keys.
type RuntimeKeysParams struct {
	// Salt and Hashes compare the caller's values without sending them:
	// Hashes maps a variable name to EnvHash(Salt, name, value) of the
	// caller's value. Each variable of the result then has Match.
	Salt   string            `json:"salt,omitempty"`
	Hashes map[string]string `json:"hashes,omitempty"`
	// SessionID, when set, reports the providers' sources for that
	// session's requests: its settings env and the key variables of the
	// shell that started it (session.keys.set) count too.
	SessionID string `json:"session_id,omitempty"`
}

// RuntimeKeysResult is the result of runtime.keys.
type RuntimeKeysResult struct {
	// Store is the backend `sxh auth set` writes to on the daemon's
	// machine: "keychain", "secret-tool" or "file".
	Store string `json:"store"`
	// Default is the default provider.
	Default   string        `json:"default"`
	Providers []KeyProvider `json:"providers"`
	// Variables are the credential variables of the configuration
	// (what `sxh daemon restart` may carry), sorted by name.
	Variables []KeyVariable `json:"variables"`
}

// KeyProvider is where one provider's key comes from, for the daemon's
// own requests (a session's settings env may still supply another).
type KeyProvider struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// Source is what the next request without a session env uses, in
	// precedence order: "headers" (an authorization header from
	// headerEnv or customHeadersEnv), "env" (apiKeyEnv in the daemon's
	// environment), "helper" (apiKeyHelper), "stored" (`sxh auth set`)
	// or "none".
	Source string `json:"source"`
	// Env is the provider's apiKeyEnv and EnvSet whether the daemon's
	// environment holds it.
	Env    string `json:"env,omitempty"`
	EnvSet bool   `json:"env_set"`
	Helper bool   `json:"helper,omitempty"`
	// Stored: a key is stored for the provider; StoredIn names the
	// backend that holds it.
	Stored   bool   `json:"stored"`
	StoredIn string `json:"stored_in,omitempty"`
	// Origin is the origin (scheme, host, port) the provider's key goes
	// to under the daemon's environment ("" when the base URL cannot be
	// parsed); StoredOrigin the origin the stored key was stored for.
	// OriginMismatch: the stored key is not sent there.
	Origin         string `json:"origin,omitempty"`
	StoredOrigin   string `json:"stored_origin,omitempty"`
	OriginMismatch bool   `json:"origin_mismatch,omitempty"`
	// Unbound: the stored key was stored before keys were bound to an
	// origin; it is sent wherever the provider points.
	Unbound bool `json:"unbound,omitempty"`
	// Shell: with session_id, the key in use is the launching shell's
	// (session.keys.set, OWN-100); Source is then "env".
	Shell bool `json:"shell,omitempty"`
	// Headers: the header settings may carry the credentials.
	Headers bool `json:"headers,omitempty"`
	// KeyID is 8 hex digits of a hash of the key in use (env or
	// stored) salted with the install's private salt, as Claude Code
	// shows a key's suffix: never a part of the key, and useless to
	// check a guess without the salt.
	KeyID string `json:"key_id,omitempty"`
}

// KeyVariable is one credential variable.
type KeyVariable struct {
	Name string `json:"name"`
	// Role: api_key, header, custom_headers, web_search or detect.
	Role      string   `json:"role"`
	Providers []string `json:"providers,omitempty"`
	// Set: sxh-daemon's environment holds a non-empty value.
	Set bool `json:"set"`
	// Source of a set variable: "launch" (the environment the daemon
	// was started with) or "restart" (carried by `sxh daemon restart`
	// or the terminal's offer from the caller's environment).
	Source string `json:"source,omitempty"`
	// Match is present for a variable the request sent a hash of: true
	// when the daemon holds the same value.
	Match *bool `json:"match,omitempty"`
}

// RuntimeRestartParams are the params of runtime.restart.
type RuntimeRestartParams struct {
	DrainMs *int64 `json:"drain_ms,omitempty"`
	// Env sets credential variables in the new daemon's environment
	// (admin only): names outside RuntimeKeysResult.Variables are
	// ignored (and listed in the result's ignored_env). Every other
	// variable is kept from the old daemon.
	Env map[string]string `json:"env,omitempty"`
}
