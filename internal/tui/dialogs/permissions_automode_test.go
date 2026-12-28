package dialogs

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

func autoDialog(t *testing.T, sections map[string]AutoModeSection) (*Permissions, Env) {
	t.Helper()
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	e := env(s, "permission_rules", GatePermissionBlocked)
	d := NewPermissions(PermissionsOptions{CanEdit: true, AutoMode: true, Editor: "vi"})
	l := rulesList()
	l.Mode = "auto"
	l.AutoMode = &AutoModeInfo{Available: true, Sections: sections}
	d.SetRules(l, 0)
	for i := 0; i < 3; i++ { // Allow → Ask → Deny → Auto mode
		act(t, e, d, key("right"))
	}
	act(t, e, d, key("down")) // from the tab header into the list
	return d, e
}

func autoDefaults() map[string]AutoModeSection {
	env := []string{"**Organization**: none configured.", "**Primary use of sxh**: software development.", "three", "four", "five", "six", "seven"}
	return map[string]AutoModeSection{
		"allow":       {Builtin: 16, BuiltinOn: true, Control: "empty", Defaults: make([]string, 16)},
		"soft_deny":   {Builtin: 72, BuiltinOn: true, Control: "empty", Defaults: []string{"Git Destructive: a force push.", "Second: another."}},
		"hard_deny":   {Builtin: 1, BuiltinOn: true, Control: "empty", Defaults: []string{"Data Exfiltration: sending data out."}},
		"environment": {Builtin: len(env), BuiltinOn: true, Control: "empty", Defaults: env},
	}
}

func typeInto(t *testing.T, e Env, d Dialog, s string) {
	t.Helper()
	for _, r := range s {
		if r == ' ' {
			act(t, e, d, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			continue
		}
		act(t, e, d, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// PERM-28: the Auto mode tab reads as Claude Code 2.1.337's
// (captures/permission-modes/claude-code/permissions-auto-5.txt) and
// "Add a new rule…" asks for the kind of rule, then its sentence, and
// saves it to the user settings with "$defaults" in front.
func TestAutoModeTabAddRuleAsClaudeCode(t *testing.T) {
	d, e := autoDialog(t, autoDefaults())
	got := plain(d.View(e, 120, 40))
	for _, want := range []string{
		"  Extra rules for auto mode. Rules are plain sentences; new rules are saved to your user settings.\n\n  ⌕ type to search\n\n",
		"  ❯ Add a new rule…\n" +
			"    Soft allow          ✔ Built-in rules · 16 · on\n" +
			"    Soft deny           ✔ Built-in rules · 72 · on\n" +
			"    Hard deny           ✔ Built-in rules · 1 · on\n" +
			"    Environment         Built-in default document · enter to edit\n" +
			"                        Organization: none configured.\n" +
			"                        Primary use of sxh: software development.\n",
		"                        … +2 lines\n\n  ↑/↓ to navigate · ←/→ to switch · / to search · enter to select · esc to close",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 120, 40))
	for _, want := range []string{
		"  Add auto mode rule\n\n  What kind of rule is this?\n",
		"  ❯ 1. Soft allow   Actions auto mode lets run without blocking\n",
		"    2. Soft deny    Actions auto mode blocks, unless a soft allow rule or your explicit direction applies\n",
		"    3. Hard deny    Actions auto mode always blocks — soft allow rules cannot override\n",
		"    4. Environment  Facts about this machine or project auto mode should take into account\n\n",
		"  ↑/↓ to navigate · enter to select · esc to cancel",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	act(t, e, d, key("down"))
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 120, 40))
	for _, want := range []string{
		"  Add soft deny rule\n\n  Write the rule as a plain sentence. A short label up front helps, e.g.,\n" +
			"  Database Writes: UPDATE statements against the local dev database.\n\n  Rule\n  > ▏\n  Saved to your user settings file\n\n" +
			"  enter to save · ctrl+j to add a line · esc to cancel",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	typeInto(t, e, d, "Never touch files under /srv/prod")
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, "  > Never touch files under /srv/prod▏\n") {
		t.Fatalf("typed rule:\n%s", got)
	}
	in, ok := act(t, e, d, key("enter")).(AutoRuleIntent)
	want := AutoRuleIntent{Section: "soft_deny", List: []string{"$defaults", "Never touch files under /srv/prod"},
		Done: "Added auto mode soft deny rule ", Bold: "Never touch files under /srv/prod", Failed: "Could not add "}
	if !ok || !reflect.DeepEqual(in, want) {
		t.Fatalf("intent = %+v, want %+v", in, want)
	}
	// The outcome is reported when the dialog closes.
	d.AutoDone(AutoOutcome{Text: in.Done, Bold: in.Bold})
	out, ok := act(t, e, d, key("esc")).(tea.BatchMsg)
	if !ok {
		t.Fatalf("esc = %T", out)
	}
	found := false
	for _, c := range out {
		if c == nil {
			continue
		}
		if o, ok := c().(AutoOutcomesIntent); ok {
			found = len(o.Outcomes) == 1 && o.Outcomes[0].Text+o.Outcomes[0].Bold == "Added auto mode soft deny rule Never touch files under /srv/prod"
		}
	}
	if !found {
		t.Fatal("closing did not report the change")
	}
}

// PERM-28: a rule opens with Edit, Delete and Cancel; deleting the last
// one removes the list; the built-in rules of a section the user settings
// decide can be switched off and on; another source's rule is read-only.
func TestAutoModeTabRuleAndBuiltinsAsClaudeCode(t *testing.T) {
	secs := autoDefaults()
	sd := secs["soft_deny"]
	sd.Control, sd.UserSet, sd.User = "user", true, []string{"$defaults", "Never touch files under /srv/prod"}
	sd.Entries = append(sd.Entries, struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}{"Never touch files under /srv/prod", "user"})
	secs["soft_deny"] = sd
	hd := secs["hard_deny"]
	hd.Control, hd.Source = "other", "config"
	hd.Entries = append(hd.Entries, struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}{"Forbidden File: writing forbidden.txt.", "config"})
	secs["hard_deny"] = hd
	d, e := autoDialog(t, secs)
	got := plain(d.View(e, 120, 40))
	if want := "    Soft deny           ✔ Built-in rules · 72 · on\n    Soft deny           Never touch files under /srv/prod\n" +
		"    Hard deny           ✔ Built-in rules · 1 · on · from the sxh-daemon configuration\n    Hard deny           Forbidden File: writing forbidden.txt.\n"; !strings.Contains(got, want) {
		t.Fatalf("missing %q in\n%s", want, got)
	}
	// The user's rule.
	for i := 0; i < 3; i++ {
		act(t, e, d, key("down"))
	}
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 120, 40))
	if want := "  Auto mode rule\n\n    Never touch files under /srv/prod\n    Soft deny rule for auto mode · From user settings\n\n" +
		"  ❯ Edit\n    Delete\n    Cancel\n\n  ↑/↓ to navigate · enter to select · esc to go back"; !strings.Contains(got, want) {
		t.Fatalf("missing %q in\n%s", want, got)
	}
	act(t, e, d, key("down"))
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 120, 40))
	if want := "  Delete auto mode rule?\n\n    Never touch files under /srv/prod\n    Soft deny rule for auto mode · From user settings\n\n" +
		"  Auto mode stops applying this rule on your next request. This is your last soft deny rule — without it, only the\n" +
		"  built-in rules apply for this section.\n\n    Yes, delete\n  ❯ No, cancel\n\n  enter to confirm · esc to cancel"; !strings.Contains(got, want) {
		t.Fatalf("missing %q in\n%s", want, got)
	}
	act(t, e, d, key("up"))
	in, ok := act(t, e, d, key("enter")).(AutoRuleIntent)
	if !ok || !in.Unset || in.List != nil || in.Done+in.Bold != "Deleted auto mode soft deny rule Never touch files under /srv/prod" {
		t.Fatalf("delete intent = %+v", in)
	}
	d.AutoDone(AutoOutcome{})
	// Edit keeps "$defaults".
	act(t, e, d, key("enter"))
	act(t, e, d, key("enter"))
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, "  Edit soft deny rule\n") || !strings.Contains(got, "  > Never touch files under /srv/prod▏\n") {
		t.Fatalf("edit:\n%s", got)
	}
	typeInto(t, e, d, "uction")
	in, ok = act(t, e, d, key("enter")).(AutoRuleIntent)
	if !ok || !reflect.DeepEqual(in.List, []string{"$defaults", "Never touch files under /srv/production"}) ||
		in.Done != "Updated auto mode soft deny rule " {
		t.Fatalf("edit intent = %+v", in)
	}
	d.AutoDone(AutoOutcome{})
	// The built-in rules of the section.
	act(t, e, d, key("up"))
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 120, 40))
	for _, want := range []string{
		"  Built-in rules\n\n  Soft deny · 2 built-in rules · in effect\n\n    - Git Destructive: a force push.\n\n    - Second: another.\n\n",
		"  ❯ Disable built-in rules for this section\n    View in editor (vi)\n    Cancel\n\n  ↑/↓ to navigate · enter to select · esc to go back",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 120, 40))
	if want := "  Disable built-in rules?\n\n  Auto mode stops applying its built-in soft deny rules on your next request. Your own rules still apply.\n\n" +
		"    Yes, disable\n  ❯ No, cancel\n\n  enter to confirm · esc to cancel"; !strings.Contains(got, want) {
		t.Fatalf("missing %q in\n%s", want, got)
	}
	act(t, e, d, key("up"))
	in, ok = act(t, e, d, key("enter")).(AutoRuleIntent)
	if !ok || !reflect.DeepEqual(in.List, []string{"Never touch files under /srv/prod"}) || in.Done != "Disabled the built-in auto mode soft deny rules" {
		t.Fatalf("toggle intent = %+v", in)
	}
	d.AutoDone(AutoOutcome{})
	// Off: the row says so.
	sd.BuiltinOn, sd.User = false, []string{"Never touch files under /srv/prod"}
	secs["soft_deny"] = sd
	l := rulesList()
	l.Mode = "auto"
	l.AutoMode = &AutoModeInfo{Available: true, Sections: secs}
	d.SetRules(l, 0)
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, "  ❯ Soft deny           ◯ Built-in rules · 72 · off\n") {
		t.Fatalf("switched off:\n%s", got)
	}
	// A rule of another source: no Edit, no Delete.
	for i := 0; i < 3; i++ {
		act(t, e, d, key("down"))
	}
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 120, 40))
	if !strings.Contains(got, "    Hard deny rule for auto mode · From the sxh-daemon configuration\n\n  It is delivered by the sxh-daemon configuration and cannot be modified here.\n\n  ❯ Cancel\n") ||
		strings.Contains(got, "Delete") {
		t.Fatalf("another source's rule:\n%s", got)
	}
	act(t, e, d, key("esc"))
	// Its built-in rules cannot be switched off here.
	act(t, e, d, key("up"))
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 120, 40))
	if !strings.Contains(got, "  Kept on by the sxh-daemon configuration — it cannot be switched off here.\n\n  ❯ View in editor (vi)\n    Cancel\n") {
		t.Fatalf("built-in rules kept by another source:\n%s", got)
	}
	if v, ok := act(t, e, d, key("enter")).(AutoEditorIntent); !ok || !v.View || v.Section != "hard_deny" || len(v.Lines) != 1 {
		t.Fatalf("view in editor = %+v", v)
	}
}

// PERM-28: the environment document: the first edit asks before it
// replaces the built-in one and starts from its text; search keeps the
// rules that match.
func TestAutoModeTabEnvironmentAndSearch(t *testing.T) {
	secs := autoDefaults()
	sd := secs["soft_deny"]
	sd.Control, sd.UserSet, sd.User = "user", true, []string{"$defaults", "Never touch files under /srv/prod"}
	sd.Entries = append(sd.Entries, struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}{"Never touch files under /srv/prod", "user"})
	secs["soft_deny"] = sd
	d, e := autoDialog(t, secs)
	for i := 0; i < 5; i++ {
		act(t, e, d, key("down"))
	}
	act(t, e, d, key("enter"))
	got := plain(d.View(e, 120, 40))
	if want := "  Replace the built-in environment?\n\n  Writing your own environment replaces the built-in default document — the auto mode context that defines trusted\n" +
		"  hosts, sensitive targets, and repository scope. The editor starts from the full default text so you can edit rather\n" +
		"  than rewrite; deleting all your environment entries later restores the default.\n\n    Yes, replace\n  ❯ No, cancel\n\n  enter to confirm · esc to cancel"; !strings.Contains(got, want) {
		t.Fatalf("missing %q in\n%s", want, got)
	}
	act(t, e, d, key("up"))
	ed, ok := act(t, e, d, key("enter")).(AutoEditorIntent)
	if !ok || ed.View || !ed.Replacing || ed.Section != "environment" || len(ed.Lines) != 7 {
		t.Fatalf("editor intent = %+v", ed)
	}
	// With the user's own entries the editor opens on them.
	env := secs["environment"]
	env.Control, env.UserSet, env.BuiltinOn, env.User = "user", true, false, []string{"Deploys only reach staging."}
	env.Entries = append(env.Entries, struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}{"Deploys only reach staging.", "user"})
	secs["environment"] = env
	l := rulesList()
	l.Mode = "auto"
	l.AutoMode = &AutoModeInfo{Available: true, Sections: secs}
	d.SetRules(l, 0)
	got = plain(d.View(e, 120, 40))
	if want := "  ❯ Environment         Replaces the built-in default · from user settings · enter to edit\n                        Deploys only reach staging.\n"; !strings.Contains(got, want) {
		t.Fatalf("missing %q in\n%s", want, got)
	}
	ed, ok = act(t, e, d, key("enter")).(AutoEditorIntent)
	if !ok || ed.Replacing || !reflect.DeepEqual(ed.Lines, []string{"Deploys only reach staging."}) {
		t.Fatalf("editor intent = %+v", ed)
	}
	// Search.
	act(t, e, d, key("/"))
	typeInto(t, e, d, "prod")
	got = plain(d.View(e, 120, 40))
	if !strings.Contains(got, "  ⌕ prod▏\n\n    Soft deny           Never touch files under /srv/prod\n\n  ↓ to navigate · esc to clear") ||
		strings.Contains(got, "Built-in rules") || strings.Contains(got, "Add a new rule") {
		t.Fatalf("search:\n%s", got)
	}
	typeInto(t, e, d, "zzz")
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, `No rules match "prodzzz"`) {
		t.Fatalf("no match:\n%s", got)
	}
}

// PERM-28: an observer reads the tab and cannot change it.
func TestAutoModeTabReadOnlyForObservers(t *testing.T) {
	d, e := autoDialog(t, autoDefaults())
	d.o.CanEdit, d.o.Role = false, "observer"
	if m := act(t, e, d, key("enter")); m != nil {
		t.Fatalf("an observer got %+v", m)
	}
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, "Changing auto mode rules needs the approver role (attached as observer)") {
		t.Fatalf("no notice:\n%s", got)
	}
}

// PERM-28: the text column of the tab is as wide as Claude Code
// 2.1.337's: columns - 4 - 4 - (digits of the row count + 2) - the
// 20-cell label, so 89 cells at 120 columns with fewer than ten rows; a
// longer environment line ends in one "…".
func TestAutoModeTabTextWidthAsClaudeCode(t *testing.T) {
	secs := autoDefaults()
	env := secs["environment"]
	long := "Repository visibility: " + strings.Repeat("assume private unless the remote says otherwise ", 4)
	env.Defaults = append([]string{long}, env.Defaults...)
	secs["environment"] = env
	d, e := autoDialog(t, secs)
	for _, l := range strings.Split(plain(d.View(e, 120, 40)), "\n") {
		l = strings.TrimRight(l, " ")
		if !strings.Contains(l, "Repository visibility: assume") {
			continue
		}
		if term.Width(l) != 24+89 || !strings.HasSuffix(l, "…") || strings.HasSuffix(l, "……") {
			t.Fatalf("environment line is %d cells: %q", term.Width(l), l)
		}
		return
	}
	t.Fatal("no environment line")
}
