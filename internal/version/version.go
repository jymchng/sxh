// Package version exposes the sxh build identity. The variables are
// overridden at build time via -ldflags (see the Makefile release target).
package version

import "fmt"

// Build information. Defaults describe a source build.
var (
	Version = "0.1.0"
	Commit  = "none"
	Date    = "unknown"
)

// String returns the semantic version.
func String() string { return Version }

// Full returns a human-readable multi-field build description.
func Full() string {
	return fmt.Sprintf("sxh %s (commit=%s, built=%s)", Version, Commit, Date)
}
