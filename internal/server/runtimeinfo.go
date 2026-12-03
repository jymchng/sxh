package server

import "github.com/sxh-io/sxh/internal/config"

// FeatureRuntimeDir is advertised in runtime.capabilities: the result
// carries "runtime", the directory of the daemon's socket and how it was
// chosen (ARCH-13, docs/protocol/transport.md "Runtime directory").
const FeatureRuntimeDir = "runtime_dir"

func init() { RegisterFeatures(FeatureRuntimeDir) }

// runtimeInfo is the "runtime" object of runtime.capabilities.
func runtimeInfo(cfg *config.Config) map[string]any {
	refused := []map[string]any{}
	if cfg == nil {
		return map[string]any{"dir": "", "source": "", "socket": "", "refused": refused}
	}
	for _, r := range cfg.Runtime.Refused {
		refused = append(refused, map[string]any{"dir": r.Dir, "source": r.Source, "reason": r.Reason})
	}
	return map[string]any{
		"dir":     cfg.Runtime.Dir,
		"source":  cfg.Runtime.Source,
		"socket":  cfg.Socket.Path,
		"refused": refused,
	}
}
