package daemonlink

import "github.com/sxh-io/sxh/pkg/client"

// Provider keys of sxh-daemon (runtime.keys, feature restart_env): /status
// reads where each provider's key comes from. The keys of this terminal
// reach the sessions it starts with session.keys.set (launchenv.go,
// OWN-100); the start-up offer to restart sxh-daemon with them (AUTH-06)
// is gone with that.

// KeyStatus is the result of runtime.keys.
type KeyStatus = client.KeyStatus

// FeatureRestartEnv is the feature of runtime.keys and runtime.restart's
// env.
const FeatureRestartEnv = "restart_env"
