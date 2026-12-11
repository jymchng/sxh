package daemonlink

import "github.com/sxh-io/sxh/pkg/client"

// Provider keys of sxh-daemon (runtime.keys, feature restart_env): the
// TUI compares this terminal's provider key variables with the daemon's
// by salted hash, and restarts the daemon with them when the person
// accepts (internal/tui/app/daemon_keys.go).

// KeyStatus is the result of runtime.keys.
type KeyStatus = client.KeyStatus

// FeatureRestartEnv is the feature of runtime.keys and runtime.restart's
// env.
const FeatureRestartEnv = "restart_env"

// KeysParams are runtime.keys params that compare values by salted hash.
func KeysParams(values map[string]string) map[string]any { return client.KeysParams(values) }

// CallerKeyEnv is the values lookup holds for st's variables.
func CallerKeyEnv(st KeyStatus, lookup func(string) (string, bool)) map[string]string {
	return client.CallerKeyEnv(st, lookup)
}

// KeyEnvDiffers lists the compared variables the daemon lacks or holds
// with another value.
func KeyEnvDiffers(st KeyStatus) []string { return client.KeyEnvDiffers(st) }
