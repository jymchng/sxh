package application

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
)

// Claude Code 2.1.351's note before a prompt that starts with a slash
// command it has no command for (live probes 2026-12-18: the default
// session, without the bundled skills, with --disable-slash-commands).
func TestUnknownCommandNote(t *testing.T) {
	tail := " Treat the message as a plain request and do the task with the tools you have. If the task needs that command, tell the user it is not installed in this session. The user can add it as an organization plugin or a project skill. Do not give installation steps you are not sure of. Do not say the command ran."
	head := "The user's message starts with the slash command /no-such-command, but no command with that name is available in this session, so it did not run."
	for _, tc := range []struct {
		named []string
		more  int
		want  string
	}{
		{[]string{"dataviz", "update-config", "code-review", "simplify", "fewer-permission-prompts", "loop", "claude-api", "workflow-authoring", "run", "plugin-authoring", "init", "security-review"}, 28,
			" Slash commands available in this session: /dataviz, /update-config, /code-review, /simplify, /fewer-permission-prompts, /loop, /claude-api, /workflow-authoring, /run, /plugin-authoring, /init, /security-review, and 28 more."},
		{[]string{"plugin-authoring", "init", "security-review"}, 23, " Slash commands available in this session: /plugin-authoring, /init, /security-review, and 23 more."},
		{nil, 0, " No slash commands are available in this session."},
	} {
		if got := UnknownCommandNote("no-such-command", tc.named, tc.more); got != head+tc.want+tail {
			t.Errorf("got  %q\nwant %q", got, head+tc.want+tail)
		}
	}
	for _, name := range []string{"commit", "design", "skill-doctor", "theme"} {
		if got := UnknownCommandNote(name, nil, 0); !strings.HasSuffix(got, " tell the user it is not available in this session. Do not say the command ran.") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := skillListingNames("intro\n- dataviz: charts\n  more\n- init: Initialize\n- dataviz: again"); len(got) != 2 || got[0] != "dataviz" || got[1] != "init" {
		t.Errorf("listing names = %q", got)
	}
	// A skill listed with its display name is named by it (Claude Code
	// 2.1.358, live).
	got := skillListingNames("- named (other-name): x\n- d03 (a:b): y\n- plain: z")
	if len(got) != 3 {
		t.Fatalf("listing names = %q", got)
	}
	for i, want := range [][2]string{{"named", "other-name"}, {"d03", "a:b"}, {"plain", "plain"}} {
		if name, shown := listedAs(got[i]); name != want[0] || shown != want[1] {
			t.Errorf("listedAs(%q) = %q, %q", got[i], name, shown)
		}
	}
}

// text_provenance after a local command record: the authors app and
// other before the typed one (Claude Code 2.1.351 after /model).
func TestProvenanceWithLocalCommandRecord(t *testing.T) {
	m := &requestMetaModule{}
	sess := &session.Session{ID: "s1", Config: map[string]string{}}
	plain := []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}}
	if p := m.provenance(sess, plain, false); len(p.Authors) != 1 || p.Authors[0].Author != "typed" {
		t.Fatalf("plain: %+v", p)
	}
	rec := []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
		providers.TextBlock{Text: localCommandCaveat + "\n"}, providers.TextBlock{Text: "hi"}}}}
	p := m.provenance(sess, rec, false)
	if len(p.Authors) != 3 || p.Authors[0].Author != "app" || p.Authors[1].Author != "other" || p.Authors[2].Author != "typed" ||
		p.Typed[0] != p.Authors[2].ID || p.Authors[0].ID == p.Authors[1].ID || p.Authors[0].ID == p.Typed[0] {
		t.Fatalf("after a record: %+v", p)
	}
	// OWN-122 (Claude Code 2.1.358, live, parity run
	// autocompact/failed-tui): a compaction's summary request names the
	// conversation's prompts as typed, not its own prompt, and no authors.
	sum := []providers.Message{plain[0], {Role: providers.RoleUser, Blocks: []providers.ContentBlock{
		providers.TextBlock{Text: summaryPromptHead + "\n\nYour task is to create a detailed summary"}}}}
	if p := m.provenance(sess, sum, false); len(p.Typed) != 2 || len(p.Authors) != 2 {
		t.Fatalf("a text that opens like the summary prompt in an ordinary request: %+v", p)
	}
	if p := m.provenance(sess, sum, true); len(p.Typed) != 1 || p.Typed[0] != textID("hi") || p.Authors == nil || len(p.Authors) != 0 {
		t.Fatalf("summary request: %+v", p)
	}
}

// Claude Code 2.1.358 (live, cases sk2, sk3 and sk15): a named command
// within two edits is offered as the closest, capitals counted, the
// first in the list of two as near.
func TestUnknownCommandClosest(t *testing.T) {
	named := []string{"uskill", "Has_Upper", "a.b", "pskill", "pc", "aaa", "zzz", "plug:psk", "init"}
	for name, want := range map[string]string{
		"psk": "pc", "pcmd": "pc", "has_upper": "Has_Upper", "zz": "zzz", "aab": "a.b",
		"hel": "", "modle": "", "inner": "", "upper": "",
	} {
		got := UnknownCommandNote(name, named, 3)
		sentence := "so it did not run. The closest available command is /" + want + ". Ask the user before running it. Slash commands available in this session: /uskill,"
		if want == "" {
			sentence = "so it did not run. Slash commands available in this session: /uskill,"
		}
		if !strings.Contains(got, sentence) {
			t.Errorf("/%s: want %q in:\n%s", name, sentence, got)
		}
	}
}
