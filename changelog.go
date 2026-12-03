// Package sxh is the module root. It exists to embed files that live at
// the repository root: go:embed cannot reach parent directories, so the
// changelog is embedded here and imported by the packages that show it
// (sxh-tui's /release-notes).
package sxh

import _ "embed"

// Changelog is CHANGELOG.md as of the build.
//
//go:embed CHANGELOG.md
var Changelog string
