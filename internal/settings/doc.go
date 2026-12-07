// Package settings implements the layered settings files of sxh: session
// behaviour (permission rules and default mode, environment, default
// model, hooks, output style, ...) configured per scope, with the
// semantics of Claude Code's settings.json and sxh names. The reference
// is docs/config.md.
//
// Scopes, highest precedence first:
//
//	managed   /etc/sxh/managed-settings.json (read-only policy)
//	local     <workspace>/.sxh/settings.local.json (personal, git-ignored)
//	project   <workspace>/.sxh/settings.json (checked in)
//	user      ~/.sxh/settings.json ($SXH_CONFIG_DIR/settings.json)
//	system    the daemon configuration file (its permissions section)
//
// A scalar key takes the value of the highest scope that sets it; list
// keys (permission rules, directories) are the union of every scope; map
// keys (env) merge per entry. Project and local files load only for
// trusted workspaces.
//
// The package is mechanism only: Parse reads one file into validated
// values and diagnostics with file positions, Merge combines scopes into
// a Snapshot that records where every value comes from, and Store caches
// files, detects changes, keeps the last valid value of a key whose new
// value is invalid, and writes files atomically without losing keys it
// does not know. The daemon module (internal/application/settings.go)
// decides what trust means, feeds the snapshot into the permission
// service and the session defaults, and exposes it over the protocol
// (docs/protocol/settings.md). Clients never write these files.
package settings
