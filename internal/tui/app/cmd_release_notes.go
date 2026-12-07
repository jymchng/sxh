package app

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	sxh "github.com/sxh-io/sxh"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/version"
)

// /release-notes: the repository's CHANGELOG.md, embedded at build time
// by the module root package (go:embed cannot reach parent directories),
// most recent sections first (CMD-43).

// releaseNotes is the changelog text (tests replace it).
var releaseNotes = sxh.Changelog

// releaseSections is how many `## ` sections are shown.
const releaseSections = 3

func init() {
	commands.Register(&commands.Command{
		Name:        "release-notes",
		Description: "Show what changed in recent versions",
		Run: func(h commands.Host, _ string) tea.Cmd {
			text := releaseNotes
			// ~/.sxh.json remembers the version whose notes were shown
			// (lastReleaseNotesSeen), as Claude Code does.
			if !testing.Testing() || sxhhome.Overridden() {
				if l := sxhhome.Default(); l.Valid() {
					_ = l.RecordReleaseNotesSeen(version.String())
				}
			}
			return h.Push(&kit.TextPane{
				PaneID: "release-notes", Heading: "Release notes",
				Render: func(env dialogs.Env, w int) []string { return releaseNoteLines(env, text, w) },
			})
		},
	})
}

// releaseNoteLines renders the first releaseSections sections of a
// changelog in Markdown: `## ` section titles, `### ` group titles,
// `- ` bullets (with continuation lines) and paragraphs.
func releaseNoteLines(env dialogs.Env, text string, w int) []string {
	th := env.Theme
	var out []string
	sections, hidden := 0, 0
	var para []string // pending bullet or paragraph lines
	bullet := false
	flush := func() {
		if len(para) == 0 {
			return
		}
		body := term.Sanitize(strings.Join(para, " "), term.Inline)
		first, cont := "  ", "  "
		if bullet {
			first, cont = "  - ", "    "
		}
		out = append(out, term.WrapIndent(body, w, first, cont)...)
		para, bullet = nil, false
	}
	blank := func() {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, " \r")
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "## "):
			flush()
			sections++
			if sections > releaseSections {
				hidden++
				continue
			}
			blank()
			out = append(out, "  "+th.Render(theme.Accent, term.Truncate(kit.Clean(strings.TrimPrefix(line, "## ")), max(w-2, 1))))
		case sections > releaseSections:
			// Past the sections shown.
		case strings.HasPrefix(line, "# "):
			flush() // the document title: the pane has its own
		case strings.HasPrefix(line, "### "):
			flush()
			blank()
			out = append(out, "  "+th.Render(theme.TextStrong, term.Truncate(kit.Clean(strings.TrimPrefix(line, "### ")), max(w-2, 1))))
		case strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "):
			flush()
			para, bullet = []string{trimmed[2:]}, true
		case trimmed == "":
			flush()
			if !bullet {
				blank()
			}
		default:
			para = append(para, trimmed)
		}
	}
	flush()
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return []string{"  " + kit.Dim(env, "This build has no release notes.")}
	}
	if hidden > 0 {
		word := "sections"
		if hidden == 1 {
			word = "section"
		}
		out = append(out, "", "  "+kit.Dim(env, fmt.Sprintf("%d earlier %s in CHANGELOG.md", hidden, word)))
	}
	return out
}
