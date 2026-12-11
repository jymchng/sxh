package app

import (
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/transcript"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	sxh "github.com/sxh-io/sxh"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/version"
)

// /release-notes as Claude Code 2.1.337's (module 63749272): a "Release
// notes" picker whose first row is "All versions" (meta "N versions"),
// then one "Version X" row per version, newest first (meta "N items").
// Choosing adds a notice to the conversation, "Version X:" and one
// "· item" line per note; "All versions" adds every version, oldest
// first, separated by blank lines. Esc adds nothing. With no notes the
// notice is "See the full changelog at: <url>".
//
// The notes are the repository's CHANGELOG.md, embedded at build time by
// the module root package (CMD-43). Claude Code's parser reads "## "
// sections, the version before " - " (sxh's headings use " — " and a "v"
// prefix, both handled), and the "- " lines as items; sxh's bullets wrap,
// so a bullet's continuation lines are joined to it.

// releaseNotes is the changelog text (tests replace it).
var releaseNotes = sxh.Changelog

// releaseNotesURL is sxh's full changelog.
const releaseNotesURL = "https://github.com/jymchng/sxh/blob/main/CHANGELOG.md"

const releaseNotesID = "release-notes"

func init() {
	commands.Register(&commands.Command{
		Name:        "release-notes",
		Description: "View release notes",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			// ~/.sxh.json remembers the version whose notes were shown
			// (lastReleaseNotesSeen), as Claude Code does.
			if !testing.Testing() || sxhhome.Overridden() {
				if l := sxhhome.Default(); l.Valid() {
					_ = l.RecordReleaseNotesSeen(version.String())
				}
			}
			notes := parseReleaseNotes(releaseNotes)
			if len(notes) == 0 {
				m.addGlyphNotice("See the full changelog at: " + releaseNotesURL)
				return nil
			}
			return m.Push(releaseNotesPicker(m, notes))
		},
	})
}

// releaseVersion is one version's notes.
type releaseVersion struct {
	version string
	items   []string
}

// parseReleaseNotes reads a changelog into versions, newest first.
func parseReleaseNotes(text string) []releaseVersion {
	var out []releaseVersion
	seen := map[string]bool{}
	sections := strings.Split("\n"+text, "\n## ")
	for _, sec := range sections[1:] {
		lines := strings.Split(strings.TrimSpace(sec), "\n")
		head := lines[0]
		for _, sep := range []string{" — ", " - "} {
			if i := strings.Index(head, sep); i >= 0 {
				head = head[:i]
			}
		}
		v := strings.TrimPrefix(strings.TrimSpace(head), "v")
		if v == "" || seen[v] || !versionLike(v) {
			continue
		}
		var items []string
		cur := -1
		for _, l := range lines[1:] {
			t := strings.TrimSpace(l)
			switch {
			case strings.HasPrefix(t, "- "):
				items = append(items, strings.TrimSpace(t[2:]))
				cur = len(items) - 1
			case t == "" || strings.HasPrefix(t, "#"):
				cur = -1
			case cur >= 0 && l != t: // an indented continuation line
				items[cur] += " " + t
			}
		}
		if len(items) == 0 {
			continue
		}
		seen[v] = true
		out = append(out, releaseVersion{version: v, items: items})
	}
	// Newest first (semantic version order).
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && versionLess(out[j-1].version, out[j].version); j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}

// versionLike reports a "1.2.3"-style version.
func versionLike(v string) bool {
	parts := strings.Split(strings.SplitN(v, "-", 2)[0], ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if _, err := strconv.Atoi(p); err != nil {
			return false
		}
	}
	return true
}

// versionLess orders versions numerically.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(strings.SplitN(a, "-", 2)[0], "."), strings.Split(strings.SplitN(b, "-", 2)[0], ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// releaseVersionText is Claude Code's "Version X:\n· item" block.
func releaseVersionText(v releaseVersion) string {
	lines := []string{"Version " + v.version + ":"}
	for _, it := range v.items {
		lines = append(lines, "· "+it)
	}
	return strings.Join(lines, "\n")
}

func countOf(n int, word string) string { return fmt.Sprintf("%d %s", n, plural(n, word)) }

func releaseNotesPicker(m *Model, notes []releaseVersion) dialogs.Dialog {
	opts := []dialogs.Option{{Label: "All versions", Detail: countOf(len(notes), "version"), Value: "all"}}
	for i, v := range notes {
		opts = append(opts, dialogs.Option{Label: "Version " + v.version, Detail: countOf(len(v.items), "item"), Value: strconv.Itoa(i)})
	}
	sel := dialogs.NewSelect(opts)
	sel.HideIndexes = true
	// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-rn-*):
	// the counts in a dim column three cells after the longest label,
	// the list windowed to the pane with "↓ N more".
	sel.DetailColumn, sel.DetailGap = true, 3
	return &kit.Menu{
		PaneID: releaseNotesID, Heading: "Release notes", Sel: sel, Scroll: true,
		Hint: "↑/↓ to navigate · enter to view · esc to close",
		Choose: func(o dialogs.Option) tea.Cmd {
			var text string
			if o.Value == "all" {
				var parts []string
				for i := len(notes) - 1; i >= 0; i-- { // oldest first
					parts = append(parts, releaseVersionText(notes[i]))
				}
				text = strings.Join(parts, "\n\n")
			} else if i, err := strconv.Atoi(o.Value); err == nil && i < len(notes) {
				text = releaseVersionText(notes[i])
			}
			if text != "" {
				// "∷ Version X:" and the "· item" lines under it, dim
				// italics (Claude Code's notice row).
				m.addGlyphNotice(text)
			}
			return dialogs.Close(releaseNotesID, "")
		},
	}
}

// addNotice appends a notice to the conversation, as Claude Code's
// applyMessageOp(append, notice) does: shown in this client, not sent to
// the model.
func (m *Model) addNotice(text string) { m.addNoticeLevel(text, "notice") }

// addGlyphNotice adds Claude Code's "∷ <text>" notice row.
func (m *Model) addGlyphNotice(text string) { m.addNoticeLevel(text, transcript.LevelGlyphNotice) }

func (m *Model) addNoticeLevel(text, level string) {
	var seq int64
	if items := m.s.Items(); len(items) > 0 {
		seq = items[len(items)-1].Seq
	}
	content, _ := json.Marshal(map[string]string{"text": term.Sanitize(text, term.ToolOutput), "level": level})
	it := state.Item{ID: "notice-" + newQueryID(), SessionID: m.sid(), Type: state.ItemSystem,
		Content: content, Seq: seq, CreatedAt: m.now}
	m.tr.Sync(m.s, m.s.PutLocalItem(&it))
}
