// Package example holds the annotated example of sxh's user settings
// file, embedded in the binary so that `sxh config init` can write it
// next to the user's settings.json without the source repository.
//
// settings.example.jsonc here is a copy of docs/settings.example.jsonc,
// the canonical text (go:embed cannot reach outside the package); a
// test fails when the two differ. After editing the canonical file:
//
//	cp docs/settings.example.jsonc internal/settings/example/
package example

import _ "embed"

// FileName is the name `sxh config init` writes the example under.
const FileName = "settings.example.jsonc"

// JSONC is the annotated example: every key with a comment. sxh never
// reads the file it is written to.
//
//go:embed settings.example.jsonc
var JSONC []byte
