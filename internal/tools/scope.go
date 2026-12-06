package tools

import (
	"context"
	"encoding/json"
)

// Path scope (Claude Code parity, docs/cc-parity/tool-scope.md): the
// file tools accept any path, relative to the workspace root or
// absolute. A path inside the session's working directories (the
// workspace root and its additional roots) is used as before; a path
// outside them is not refused by the tool but goes through the
// permission gate, which asks, allows or denies by mode and rules. The
// executor learns what a call touches from a PathScoper before it asks
// the gate.

// PathInfo describes the file path one call touches, as the tool
// resolves it.
type PathInfo struct {
	// Given is the path as written in the call ("" = the default, the
	// workspace root).
	Given string `json:"given"`
	// Abs is the absolute, cleaned path (relative paths are taken from
	// the workspace root). Real is Abs with the symbolic links of its
	// longest existing prefix resolved (equal to Abs when none).
	Abs  string `json:"abs"`
	Real string `json:"real"`
	// Write is true for a call that creates or changes the file.
	Write bool `json:"write,omitempty"`
	// Outside is true when Abs or Real lies outside every working
	// directory: the gate decides (see the permissions package).
	Outside bool `json:"outside,omitempty"`
	// Internal is true for a file the daemon keeps for the calling
	// session (a background command's log, a saved command output):
	// readable without asking although it is outside the working
	// directories.
	Internal bool `json:"internal,omitempty"`
}

// Scope is what a call touches, for the permission gate.
type Scope struct {
	// WorkingDirs are the session's working directories: the workspace
	// root first, then the additional roots (canonical paths).
	WorkingDirs []string
	// Path is the file path of a file tool call (nil for other tools).
	Path *PathInfo
}

// PathScoper is implemented by tools bound to a workspace. PathScope
// resolves the call's path (without touching the file) so the gate can
// tell a path inside the working directories from one outside them.
type PathScoper interface {
	PathScope(ctx context.Context, input json.RawMessage) Scope
}

// Gated reports whether the running call went through the permission
// gate (the executor had one). A tool reaches a path outside the
// working directories only then: without a gate nobody decided on it,
// and the tool keeps to the workspace.
func Gated(ctx context.Context) bool {
	cc, ok := CallFrom(ctx)
	return ok && cc.Gated
}
