// Package version exposes the sxh build identity: [Version], [Commit] and
// [Date]. The defaults describe a source build ("0.1.0", "none",
// "unknown"); they are plain variables so they can be overridden at link
// time:
//
//	go build -ldflags "-X github.com/sxh-io/sxh/internal/version.Version=1.2.3" ./cmd/sxh-daemon
//
// [String] returns the semantic version and [Full] a human-readable
// multi-field description. The daemon reports the version through
// runtime.health and runtime.capabilities, and both commands print it for
// their version output. The variables are written only at link time and
// are safe to read concurrently.
package version
