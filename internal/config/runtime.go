package config

import "path/filepath"

// LegacySocketPath is where the socket was before it moved to the
// runtime directory: <data_dir>/sxh.sock. Clients still look there for a
// daemon started by an older version.
func LegacySocketPath(dataDir string) string { return filepath.Join(dataDir, "sxh.sock") }

// RuntimeInfo records how the socket's directory was chosen. The
// runtimedir package fills it in; runtime.capabilities reports it.
type RuntimeInfo struct {
	// Dir is the directory of the socket. Source says where it comes
	// from: SXH_RUNTIME_DIR, XDG_RUNTIME_DIR, tmp, data_dir, or explicit
	// when the user set the socket path.
	Dir    string
	Source string
	// Refused lists the candidate directories that failed verification.
	Refused []RuntimeRefusal
}

// RuntimeRefusal is one runtime directory that was not used, and why.
type RuntimeRefusal struct {
	Dir, Source, Reason string
}
