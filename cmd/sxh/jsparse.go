package main

import "github.com/sxh-io/sxh/internal/jsjson"

// jsonParseError is the text of the error Claude Code's runtime
// (JavaScriptCore's JSON.parse) gives for text that is not JSON, as its
// flag errors quote it ("JSON Parse error: Expected '}'"); "" for valid
// JSON.
func jsonParseError(text string) string { return jsjson.ParseError(text) }
