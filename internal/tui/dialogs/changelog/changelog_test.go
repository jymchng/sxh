package changelog

import "testing"

// TestClassify: Claude Code 2.1.346's sorting, measured live with
// made-up changelogs (docs/cc-parity/captures/cc-2.1.346/changelog).
func TestClassify(t *testing.T) {
	for item, want := range map[string]Kind{
		"Added a01 plain":                   Feature,
		"[VSCode] Added a02 bracket prefix": Feature,
		"Foo: Added a03 colon prefix":       Feature,
		"Added for mods: `a04` colon after": Feature,
		"Add a12 something":                 Feature,
		"Adds a17":                          Feature,
		"New a19 thing":                     Feature,
		"Added a27 Fixed both":              Feature,
		"Self-hosted runner: Added a15":     Feature,
		"[VSCode] Added a05 suggested tasks in the new look: Claude can suggest": Feature,
		"Fixed a07 plain":   Fix,
		"fixed a11 lower":   Fix,
		"Fix a13 something": Fix,
		"Fixes a18":         Fix,
		"Fixed a21 dialogs: a second sentence. Another.":   Fix,
		"Foo bar baz: Fixed a09":                           Fix,
		"[VSCode] Foo: Fixed a16":                          Fix,
		`[VSCode] Fixed "Resolve in Terminal": for screen`: Fix,
		"Improved a08 the Added thing":                     Other,
		"Changed a10 something that was Fixed":             Other,
		"Now Added a14 later":                              Other,
		"Removed a23":                                      Other,
		"Security: a25":                                    Other,
		"[VSCode] Fixed a06 dialogs: text typed":           Other,
		"Windows: Improved a22":                            Other,
		"[VSCode] Added suggested tasks in the new look: Claude can suggest": Other,
	} {
		if got := Classify(item); got != want {
			t.Errorf("Classify(%q) = %d, want %d", item, got, want)
		}
	}
}

func TestCounts(t *testing.T) {
	for _, c := range []struct {
		items []string
		want  string
	}{
		{[]string{"Added a", "Fixed b", "Fixed c", "Improved d"}, "1 feature · 2 fixes · 1 other change"},
		{[]string{"Improved d"}, "1 change"},
		{[]string{"Improved d", "Changed e"}, "2 changes"},
		{[]string{"Fixed b"}, "1 fix"},
		{[]string{"Added a", "Added b", "Changed c", "Changed d"}, "2 features · 2 other changes"},
	} {
		if got := Counts(c.items, "·"); got != c.want {
			t.Errorf("Counts(%v) = %q, want %q", c.items, got, c.want)
		}
	}
}
