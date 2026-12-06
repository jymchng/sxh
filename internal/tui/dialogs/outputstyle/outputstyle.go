// Package outputstyle holds the output_style.list result of /output-style
// (requirements CMD-34, TOOL-65) and the text Claude Code 2.1.336 prints
// for /output-style without an argument: the current style, the styles
// with their descriptions, and the usage line. There is no picker, as in
// Claude Code (docs/cc-parity/local-command-records.md). Data:
// output_style.list (docs/protocol/workspace.md).
package outputstyle

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
)

// Default is the name that clears the session's style.
const Default = "default"

// Style is one entry of output_style.list.
type Style struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Path        string `json:"path"`
}

// List is the output_style.list result.
type List struct {
	Styles         []Style       `json:"styles"`
	Current        string        `json:"current"`
	CurrentMissing bool          `json:"current_missing"`
	Problems       []kit.Problem `json:"problems"`
}

// Normalize is how sxh-daemon compares style names: case-insensitively, with
// spaces as dashes. An empty name is the default style.
func Normalize(name string) string {
	name = strings.ToLower(strings.Join(strings.Fields(name), "-"))
	if name == "" {
		return Default
	}
	return name
}

// Find returns the listed style called name.
func (l List) Find(name string) (Style, bool) {
	for _, s := range l.Styles {
		if Normalize(s.Name) == Normalize(name) {
			return s, true
		}
	}
	return Style{}, false
}

// CurrentName is the listed spelling of the current style ("default"
// when none is set).
func (l List) CurrentName() string {
	if s, ok := l.Find(l.Current); ok {
		return s.Name
	}
	if strings.TrimSpace(l.Current) == "" {
		return Default
	}
	return l.Current
}

// Names lists the style names, as Claude Code's "Available styles: a, b".
func (l List) Names() string {
	names := make([]string, len(l.Styles))
	for i, s := range l.Styles {
		names[i] = kit.Clean(s.Name)
	}
	return strings.Join(names, ", ")
}

// Listing is Claude Code's /output-style output without an argument:
//
//	Output style: <current>
//
//	Available styles:
//	- <name> (current): <description>
//	- <name>: <description>
//
//	Usage: /output-style <style>
//
// sxh adds what Claude Code has no counterpart for: a configured style
// whose file is gone, and the style files sxh-daemon skipped.
func (l List) Listing() string {
	current := Normalize(l.Current)
	head := "Output style: " + kit.Clean(l.CurrentName())
	if l.CurrentMissing {
		head += " (missing: its file was removed, so no style is applied)"
	}
	out := []string{head, "", "Available styles:"}
	for _, s := range l.Styles {
		line := "- " + kit.Clean(s.Name)
		if !l.CurrentMissing && Normalize(s.Name) == current {
			line += " (current)"
		}
		if d := kit.FirstLine(s.Description); d != "" {
			line += ": " + kit.Clean(d)
		}
		out = append(out, line)
	}
	if len(l.Styles) == 0 {
		out = append(out, "(none)")
	}
	if len(l.Problems) > 0 {
		out = append(out, "", "Skipped style files:")
		for _, p := range l.Problems {
			out = append(out, "- "+kit.Clean(p.Path)+": "+kit.Clean(p.Message))
		}
	}
	return strings.Join(append(out, "", "Usage: /output-style <style>"), "\n")
}
