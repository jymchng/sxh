package config

import "path/filepath"

// LegacySocketPath is where the socket was before it moved to the
// runtime directory: <data_dir>/sxh.sock. Clients still look there for a
// daemon started by an older version.
func LegacySocketPath(dataDir string) string { return filepath.Join(dataDir, "sxh.sock") }

// PIDPath is the file sxh-daemon writes its process ID to: beside its
// socket, "<socket>.pid". The socket names the daemon to its clients
// (`sxh daemon stop -config/-socket` resolve the same path), so two
// daemons that share a data directory but listen on different sockets
// never share a pid file.
func PIDPath(socket string) string { return socket + ".pid" }

// SessionKeysPath is where sxh-daemon keeps the names (never the
// values) of the variables each session took from its launching shell,
// so that after a crash a session waits briefly for its client to send
// them again (application/sessionkeys.go).
func SessionKeysPath(socket string) string { return socket + ".keys" }

// LegacyPIDPath is where sxh-daemon wrote its process ID before PIDPath:
// <data_dir>/sxh.pid. It is no longer written or read; it stays among
// the paths the model's tools may not write.
func LegacyPIDPath(dataDir string) string { return filepath.Join(dataDir, "sxh.pid") }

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
