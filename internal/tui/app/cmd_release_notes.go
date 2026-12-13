package app

import (
	"encoding/json"
	"flag"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	sxh "github.com/sxh-io/sxh"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs/changelog"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
	"github.com/sxh-io/sxh/internal/version"
)

// testingRun reports a test binary (the go test flags are registered),
// without importing the testing package into the client.
func testingRun() bool { return flag.Lookup("test.v") != nil }

// /changelog (alias /release-notes) as Claude Code 2.1.346's (D345-34,
// live: docs/cc-parity/captures/cc-2.1.346/changelog): the "Changelog"
// dialog of internal/tui/dialogs/changelog, with the search field, one
// row per version with its counts, `Everything new` and the `You
// updated from X` separator after an update, and a version's items
// under Features, Other changes and Fixes. Nothing is added to the
// conversation. With no notes the notice is "See the full changelog at:
// <url>".
//
// The notes are the repository's CHANGELOG.md, embedded at build time by
// the module root package (CMD-43). Claude Code's parser reads "## "
// sections, the version before " - " (sxh's headings use " — " and a "v"
// prefix, both handled), and the "- " lines as items; sxh's bullets wrap,
// so a bullet's continuation lines are joined to it.
//
// ~/.sxh.json keeps Claude Code's two keys: lastReleaseNotesSeen (the
// version whose notes were shown) and versionBeforeUpdate (the version
// before the last update, which the separator names). Claude Code moves
// them at start; sxh moves them when the dialog first opens after an
// update, and that sxh process offers `Everything new`.

// releaseNotes is the changelog text (tests replace it).
var releaseNotes = sxh.Changelog

// releaseNotesURL is sxh's full changelog.
const releaseNotesURL = "https://github.com/jymchng/sxh/blob/main/CHANGELOG.md"

// changelogSeen is what ~/.sxh.json says about the notes: the version
// the user updated from, and whether this process saw the update.
// Tests set it.
var changelogSeen = func() (previous string, updated bool) {
	if testingRun() && !sxhhome.Overridden() {
		return "", false
	}
	l := sxhhome.Default()
	if !l.Valid() {
		return "", false
	}
	previous, updated, _ = l.RecordReleaseNotesSeen(version.String())
	return previous, updated
}

// changelogUpdated remembers, for this process, that the dialog opened
// right after an update: `Everything new` stays offered until exit.
var changelogUpdated bool

func init() {
	commands.Register(&commands.Command{
		Name:        "changelog",
		Aliases:     []string{"release-notes"},
		Description: "View release notes",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			previous, updated := changelogSeen()
			changelogUpdated = changelogUpdated || updated
			notes := parseReleaseNotes(releaseNotes)
			if len(notes) == 0 {
				m.addGlyphNotice("See the full changelog at: " + releaseNotesURL)
				return nil
			}
			vs := make([]changelog.Version, len(notes))
			for i, n := range notes {
				vs[i] = changelog.Version{Version: n.version, Items: n.items}
			}
			return m.Push(changelog.New(changelog.Options{
				Versions: vs, Previous: previous, EverythingNew: changelogUpdated, Less: versionLess,
			}))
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
