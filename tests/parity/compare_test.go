package parity

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/parity/stub"
)

func rec(t *testing.T, beta, body string) stub.Record {
	t.Helper()
	return stub.Record{Method: "POST", Path: "/v1/messages", Rule: "main", Status: 200,
		Headers: map[string]string{"anthropic-beta": beta, "user-agent": "x", "content-length": "9"}, Body: json.RawMessage(body)}
}

func TestCompareFindsRequestDifferences(t *testing.T) {
	cc := &Result{Program: ClaudeCode, Run: "r.json", Workspace: "/w/cc/ws", Home: "/w/cc/home", Records: []stub.Record{
		rec(t, "b,a", `{"model":"m","max_tokens":10,"system":[{"type":"text","text":"You are Claude Code in /w/cc/ws on 2026-12-09"}],"tools":[{"name":"Bash","description":"run"},{"name":"Read","description":"read"}],"messages":[{"role":"user","content":"hi"}]}`),
	}}
	sx := &Result{Program: Sxh, Run: "r.json", Workspace: "/w/sx/ws", Home: "/w/sx/home", Records: []stub.Record{
		rec(t, "a,c", `{"model":"m","max_tokens":20,"system":[{"type":"text","text":"You are sxh in /w/sx/ws on 2026-12-10"}],"tools":[{"name":"Bash","description":"run!"}],"messages":[{"role":"user","content":"hi"}],"extra":true}`),
		{Method: "GET", Path: "/v1/models", Status: 200, Headers: map[string]string{}},
	}}
	ds := Compare(ShapeOf(cc, ModeJSON), ShapeOf(sx, ModeJSON))
	got := map[string]Diff{}
	for _, d := range ds {
		got[d.Field] = d
	}
	want := []string{"header.anthropic-beta", "body.max_tokens", "body.tools(names)", "body.tools[Bash].description", "body.extra", "count[GET /v1/models]"}
	for _, f := range want {
		if _, ok := got[f]; !ok {
			t.Errorf("no difference %s; got %v", f, keysOf(got))
		}
	}
	if d := got["header.anthropic-beta"]; !strings.Contains(d.Detail, "only Claude Code: b; only sxh: c") {
		t.Errorf("beta detail: %q", d.Detail)
	}
	if _, ok := got["body.system[0].text"]; ok {
		t.Errorf("product name, workspace and date are normalized: %+v", got["body.system[0].text"])
	}
	if _, ok := got["header.content-length"]; ok {
		t.Error("content-length is not compared")
	}

	known := []*Known{{ID: "k1", Field: `^body\.max_tokens$`, Class: "a", Title: "max"}}
	for _, k := range known {
		k.field = mustRe(k.Field)
	}
	for _, d := range Classify(ds, known) {
		if d.Field == "body.max_tokens" && (d.Class != "a" || d.Known != "k1") {
			t.Errorf("classify: %+v", d)
		}
		if d.Field == "body.extra" && d.Class != "" {
			t.Errorf("unmatched difference classified: %+v", d)
		}
	}
}

func TestStreamJSONComparedByMessageKind(t *testing.T) {
	cc := &Result{Program: ClaudeCode, Stdout: `{"type":"system","subtype":"init","session_id":"a"}
{"type":"assistant","message":{"content":[{"type":"text","text":"hi"}]}}
{"type":"result","subtype":"success","is_error":false,"duration_ms":5}`}
	sx := &Result{Program: Sxh, Stdout: `{"type":"system","subtype":"init","session_id":"b"}
{"type":"result","subtype":"success","is_error":true,"duration_ms":7}`}
	ds := Compare(ShapeOf(cc, ModeStreamJSON), ShapeOf(sx, ModeStreamJSON))
	fields := map[string]bool{}
	for _, d := range ds {
		fields[d.Field] = true
	}
	if !fields["stdout.sequence"] || !fields["stdout[result/success#1].is_error"] || fields["stdout[result/success#1].duration_ms"] || fields["stdout[system/init#1].session_id"] {
		t.Errorf("fields: %v", keysOf(fields))
	}
}

func mustRe(s string) *regexp.Regexp { return regexp.MustCompile(s) }

// A known entry with cc_only/sxh_only classifies a text by the lines
// only one side has: another changed line in the same text is left
// unclassified.
func TestKnownByDifferingLines(t *testing.T) {
	k := &Known{ID: "init", Class: "b", Field: `^body\.x$`, CCOnly: `^- init: Initialize a new CLAUDE\.md file`, SxhOnly: `^- init: Initialize a new AGENTS\.md file`}
	k.field, k.ccOnly, k.sxhOnly = mustRe(k.Field), mustRe(k.CCOnly), mustRe(k.SxhOnly)
	cc := "a\n- init: Initialize a new CLAUDE.md file with codebase documentation\nb"
	for _, c := range []struct {
		sxh  string
		want bool
	}{
		{"a\n- init: Initialize a new AGENTS.md file with codebase documentation\nb", true},
		{"a\n- init: Initialize a new AGENTS.md file with codebase documentation\nB", false},
		{"a\n- init: Initialize a new AGENTS.md file with codebase documentation\nb\nextra", false},
		{"b\n- init: Initialize a new CLAUDE.md file with codebase documentation\na", false},
	} {
		if got := k.matches(Diff{Field: "body.x", CC: cc, Sxh: c.sxh}); got != c.want {
			t.Errorf("%q: matches %v, want %v", c.sxh, got, c.want)
		}
	}
	only := &Known{ID: "attr", Class: "b", CCOnly: `^Attribution`}
	only.ccOnly = mustRe(only.CCOnly)
	if !only.matches(Diff{CC: "Attribution x\nsame", Sxh: "same"}) || only.matches(Diff{CC: "Attribution x\nsame", Sxh: "same\nmore"}) {
		t.Error("an empty sxh_only allows no line only sxh has")
	}
}

// A plan file's two random words are not compared; the prompt's words
// in its name are.
func TestPlanFileWordsNormalized(t *testing.T) {
	n := &normalizer{}
	a := n.text("create your plan at <home>/.claude/plans/parity-model-which-model-vivid-shore.md using the Write tool.")
	b := n.text("create your plan at <home>/.sxh/plans/parity-model-which-model-foamy-pebble.md using the Write tool.")
	if a != b || !strings.Contains(a, "/plans/parity-model-which-model-<words>.md") {
		t.Fatalf("%q / %q", a, b)
	}
	if c := n.text("<home>/.sxh/plans/other-words-foamy-pebble.md"); c == a {
		t.Fatal("the prompt's words are compared")
	}
	a = n.text("<home>/.claude/plans/parity-teams-start-a-concurrent-backus-agent-amate-9f9225dbb5fc1b4f.md")
	b = n.text("<home>/.sxh/plans/parity-teams-start-a-abstract-karp-agent-ses_71916a5847a70ce0bb5069bc.md")
	if a != b || !strings.Contains(a, "/plans/parity-teams-start-a-<words>-agent-<id>.md") {
		t.Fatalf("an agent's plan file: %q / %q", a, b)
	}
}

// A screen difference is one per differing stretch of rows, so the
// logo, a word and a timer are classified each on its own.
func TestScreenHunks(t *testing.T) {
	cc := "\n logo1\n logo2\nsame\n▎ lets Claude handle\nsame2\n◐ medium · /effort\nrule"
	sx := "\nsxh1\nsxh2\nsame\n▎ lets sxh handle\nsame2\nrule\nextra"
	got := screenHunks(cc, sx)
	want := [][2]string{
		{" logo1\n logo2", "sxh1\nsxh2"},
		{"▎ lets Claude handle", "▎ lets sxh handle"},
		{"◐ medium · /effort", ""},
		{"", "extra"},
	}
	if len(got) != len(want) {
		t.Fatalf("hunks %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("hunk %d: %q, want %q", i, got[i], want[i])
		}
	}
	ds := Compare(&Shape{Run: "r.tui", Screens: map[string]string{"s": cc}}, &Shape{Run: "r.tui", Screens: map[string]string{"s": sx}})
	if len(ds) != 4 || ds[0].Field != "screen.s" || ds[1].CC != "▎ lets Claude handle" {
		t.Fatalf("diffs %+v", ds)
	}
}

// TestNormalizeScreenTimers: spinner verbs (accented ones too), the turn's
// time after them and a background agent's run time are timers.
func TestNormalizeScreenTimers(t *testing.T) {
	for in, want := range map[string]string{
		"✻ Sautéed for 3s":                      "✻ <verb> for <elapsed>",
		"✻ Worked for 1m 5s":                    "✻ <verb> for <elapsed>",
		"● Agent \"Look around\" finished · 1s": "● Agent \"Look around\" finished · <elapsed>",
	} {
		if got := normalizeScreen(in); got != want {
			t.Errorf("normalizeScreen(%q) = %q, want %q", in, got, want)
		}
	}
}

// sxh's "Starting sxh-daemon…" line does not make a warning that both
// programs print a difference; alone it stays (known.json names it).
func TestDaemonStartLineBesideAWarning(t *testing.T) {
	zero := 0
	cc := &Shape{Run: "r", ExitCode: &zero, Stderr: "Warning: x"}
	sx := &Shape{Run: "r", ExitCode: &zero, Stderr: "Starting <product>-daemon…\nWarning: x"}
	if d := Compare(cc, sx); len(d) != 0 {
		t.Fatalf("differences: %+v", d)
	}
	sx.Stderr = "Warning: x\nStarting <product>-daemon…"
	if d := Compare(cc, sx); len(d) != 0 {
		t.Fatalf("differences: %+v", d)
	}
	// Another text stays whole, the line included.
	for _, other := range []string{"", "Warning: y"} {
		cc.Stderr = other
		d := Compare(cc, sx)
		if len(d) != 1 || d[0].Field != "stderr" || !strings.Contains(d[0].Sxh, "Starting") {
			t.Fatalf("differences: %+v", d)
		}
	}
}

// The tag of the unrecognized-model signal line names the program.
func TestSignalTagNormalized(t *testing.T) {
	n := &normalizer{}
	a := n.text(`[claude-code:unrecognized_model] {"model":"gpt-4","query_source":"sdk"}`)
	b := n.text(`[sxh:unrecognized_model] {"model":"gpt-4","query_source":"sdk"}`)
	if a != b || !strings.HasPrefix(a, "[<product>:unrecognized_model]") {
		t.Fatalf("%q / %q", a, b)
	}
}

// TestRunZone: no run crosses midnight in its own time zone.
func TestRunZone(t *testing.T) {
	for at, want := range map[string]string{
		"2026-12-28T12:00:00Z": "UTC", "2026-12-28T23:44:00Z": "UTC", "2026-12-28T23:46:00Z": "Etc/GMT+6",
		"2026-12-28T23:59:59Z": "Etc/GMT+6", "2026-12-29T00:00:00Z": "UTC",
	} {
		now, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		z := runZone(now)
		if z != want {
			t.Errorf("%s: zone %s, want %s", at, z, want)
		}
		loc, err := time.LoadLocation(z)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := now.In(loc), now.In(loc).Add(15*time.Minute); a.Day() != b.Day() {
			t.Errorf("%s: midnight falls into the run in %s", at, z)
		}
	}
}

// CronCreate's result names the job's random id and its next run, a
// minute that depends on when the run reached the call: neither is
// compared, the words around them are.
func TestCronResultNormalized(t *testing.T) {
	n := &normalizer{}
	a := n.text("Scheduled one-shot task ce9e7c63 (* * * * *). Next run: Dec 29 9:38am. Session-only (x). It will fire once then auto-delete.")
	b := n.text("Scheduled one-shot task a462bc50 (* * * * *). Next run: Dec 9 12:39pm. Session-only (x). It will fire once then auto-delete.")
	if a != b || !strings.Contains(a, "task <job> (* * * * *). Next run: <when>. Session-only") {
		t.Errorf("%q\n%q", a, b)
	}
	if c := n.text("Scheduled recurring task a462bc50 (*/5 * * * *). Next run: Dec 9 12:39pm."); c == b || !strings.Contains(c, "recurring task <job> (*/5") {
		t.Errorf("another schedule reads the same: %q", c)
	}
}

// TestScreenJoinsACutFolderPath: the trust dialog of a run in a long
// folder shows the path over two rows behind a bar (parity run
// oddrefuse/main-tuiset with a long -out). It compares equal to a path
// that fits; anything else behind a bar is still a difference.
func TestScreenJoinsACutFolderPath(t *testing.T) {
	const folder = "/out/claude-code/run.tui/ws"
	shape := func(screen string) string {
		return ShapeOf(&Result{Workspace: folder, Screens: map[string]string{"trust": screen}}, ModeTUI).Screens["trust"]
	}
	want := shape(" Trust this folder?\n\n " + folder + "\n\n Files")
	if got := shape(" Trust this folder?\n\n │ /out/claude-code/run.t  \n │ ui/ws\n\n Files"); got != want {
		t.Errorf("cut path:\n%s\nwant\n%s", got, want)
	}
	for name, screen := range map[string]string{
		"a character lost": " Trust this folder?\n\n │ /out/claude-code/run.t\n │ i/ws\n\n Files",
		"another folder":   " Trust this folder?\n\n │ /out/claude-code/other.t\n │ ui/ws\n\n Files",
		"text before it":   " Trust this folder?\n\n │ in\n │ /out/claude-code/run.t\n │ ui/ws x\n\n Files",
	} {
		if got := shape(screen); got == want || !strings.Contains(got, "│") {
			t.Errorf("%s is hidden:\n%s", name, got)
		}
	}
}
