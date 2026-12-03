// Package sandbox confines shell commands at the operating-system level
// (docs/protocol/sandbox.md): a sandboxed command reads the whole file
// system but writes only below the directories it is given, and reaches
// the network not at all or only through the daemon's filtering proxy.
//
// Linux uses bubblewrap (bwrap): a read-only view of /, writable binds
// for the session roots and a private temporary directory, a private
// network namespace and a private PID namespace. When domains are
// allowed, a small bridge inside the sandbox (this binary, re-executed)
// listens on 127.0.0.1 and forwards to the daemon's proxy over a Unix
// socket bound into the sandbox; no socat is needed.
//
// macOS uses sandbox-exec with a generated profile. That backend is
// compiled only on darwin and has never been run: treat it as untested.
//
// The package knows nothing about sessions or configuration; the
// application layer (internal/application/sandbox.go) decides per call
// whether a command is sandboxed and builds the [Spec].
package sandbox
