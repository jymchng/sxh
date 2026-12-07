package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// CONF-179: footerLinksRegexes turns matches in the turn output into
// footer badges (named groups fill the URL, encoded; the origin must be
// literal); prUrlTemplate rewrites the pull request badge's link.
func TestFooterLinks(t *testing.T) {
	rules := []footLinkRule{
		{Type: "regex", Pattern: `TICKET-(?<id>\d+)`, URL: "https://track.example/t/{id}", Label: "T{id}"},
		{Type: "regex", Pattern: `deploy (?<d>\S+)`, URL: "https://{d}/x"},       // origin not literal
		{Type: "regex", Pattern: `job (?<j>\S+)`, URL: "ftp://jobs.example/{j}"}, // scheme refused
	}
	got := matchFooterLinks(rules, "see TICKET-12 and TICKET-7, deploy evil.example, job 1")
	if len(got) != 2 || got[0].label != "T12" || got[0].url != "https://track.example/t/12" || got[1].label != "T7" {
		t.Fatalf("links %+v", got)
	}
	if l := matchFooterLinks([]footLinkRule{{Type: "regex", Pattern: `id=(?<v>\S+)`, URL: "https://a.example/{v}"}}, "id=a/../b"); len(l) != 1 || l[0].url != "https://a.example/a%2F..%2Fb" {
		t.Fatalf("encoded %+v", l)
	}
	merged := mergeFooterLinks(nil, got)
	if merged[0].label != "T7" {
		t.Fatalf("newest first: %+v", merged)
	}
	if u := prLink("https://github.com/o/r/pull/9", "https://reviews.example/{owner}/{repo}/pull/{number}"); u != "https://reviews.example/o/r/pull/9" {
		t.Fatalf("prLink %s", u)
	}

	f := newFixture(t, daemonlink.RoleApprover)
	f.m.prefs = f.m.prefs.With(prefs.FooterLinksRegexes, []map[string]any{{"type": "regex", "pattern": `TICKET-(?<id>\d+)`, "url": "https://track.example/t/{id}"}})
	f.turnStarted("turn-1", "go")
	msg := f.ev("message.created", map[string]any{"item_id": "it-a", "turn_id": "turn-1", "type": state.ItemAssistant})
	msg.Item = item("it-a", "turn-1", state.ItemAssistant, 5, map[string]any{"text": "Filed TICKET-42."})
	f.emit(msg, f.ev("turn.completed", map[string]any{"turn_id": "turn-1"}))
	if s := f.screen(); !strings.Contains(s, "TICKET-42") || !strings.Contains(f.m.footerLinksText(), "TICKET-42") {
		t.Fatalf("no badge:\n%s", s)
	}
	f.m.setPRBadge(prStatusMsg{number: 3, url: "https://github.com/o/r/pull/3", rv: "APPROVED", ok: true})
	if txt := f.m.footerLinksText(); !strings.Contains(txt, "PR") || !strings.Contains(txt, "#3") || strings.Index(txt, "#3") > strings.Index(txt, "TICKET-42") {
		t.Fatalf("PR badge first: %q", txt)
	}
}
