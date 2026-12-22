package claudemodel

import (
	"slices"
	"testing"
)

func only(ids ...string) func(string) bool {
	return func(id string) bool {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
		return false
	}
}

// OWN-105: the model a family alias gives when its newest one is not
// allowed (Claude Code 2.1.354, captures/cc-2.1.354/model-allowlist).
func TestNewestAllowed(t *testing.T) {
	for _, c := range []struct{ name, allowed, any, long string }{
		{"sonnet", "claude-sonnet-5-5", "claude-sonnet-5-5", "claude-sonnet-5-5"},
		{"sonnet", "claude-sonnet-5", "claude-sonnet-5", "claude-sonnet-5"},
		{"Sonnet", "claude-sonnet-4-6", "claude-sonnet-4-6", ""}, // 200k tokens: not for a skill
		{"sonnet[1m]", "claude-sonnet-4-6", "claude-sonnet-4-6[1m]", "claude-sonnet-4-6[1m]"},
		{"sonnet", "claude-sonnet-4-5-20250929", "", ""}, // retired
		{"opus", "claude-opus-4-7", "claude-opus-4-7", "claude-opus-4-7"},
		{"opus[1m]", "claude-opus-4-7", "claude-opus-4-7", "claude-opus-4-7"},
		{"opus", "claude-opus-4-6", "claude-opus-4-6", ""},
		{"opus[1m]", "claude-opus-4-5-20251101", "claude-opus-4-5-20251101", ""},
		{"haiku", "claude-haiku-4-5-20251001", "claude-haiku-4-5-20251001", ""},
		{"fable", "claude-fable-5", "claude-fable-5", "claude-fable-5"},
		{"best", "claude-opus-5", "", ""},
		{"opusplan", "claude-sonnet-5", "", ""},
		{"claude-opus-5-5", "claude-opus-5", "", ""},
	} {
		if got := NewestAllowed(c.name, only(c.allowed)); got != c.any {
			t.Errorf("NewestAllowed(%s) with %s = %q, want %q", c.name, c.allowed, got, c.any)
		}
		if got := NewestAllowedLong(c.name, only(c.allowed)); got != c.long {
			t.Errorf("NewestAllowedLong(%s) with %s = %q, want %q", c.name, c.allowed, got, c.long)
		}
	}
}

func TestEntryModel(t *testing.T) {
	all := func(string) bool { return true }
	for entry, want := range map[string]string{
		"claude-sonnet-5": "claude-sonnet-5", "Claude-Sonnet-5-5": "claude-sonnet-5-5", "sonnet-4-6": "claude-sonnet-4-6",
		"claude-sonnet-4-6[1m]": "claude-sonnet-4-6[1m]", "claude-sonnet-5-5[1m]": "claude-sonnet-5-5",
		"sonnet": "claude-sonnet-5-5", "best": "claude-opus-5-5", "opusplan": "claude-sonnet-5-5",
		"default": "", "nonsense": "", "": "", "my-opus": "",
	} {
		if got := EntryModel(entry, all); got != want {
			t.Errorf("EntryModel(%q) = %q, want %q", entry, got, want)
		}
		if got := EntryModel(entry, only()); got != "" {
			t.Errorf("EntryModel(%q) with nothing allowed = %q", entry, got)
		}
	}
}

// The tables agree: each family's catalog starts with its model and the
// one it steps down to, and the default model has a replaced one.
func TestModelTablesAgree(t *testing.T) {
	for f, id := range familyModels {
		row := familyCatalog[f]
		if len(row) == 0 || row[0] != id {
			t.Errorf("%s: catalog %v does not start with %s", f, row, id)
		}
		if p := familyPrevious[f]; len(p) > 0 && !slices.Equal(row[1:1+len(p)], p) {
			t.Errorf("%s: catalog %v, previous models %v", f, row, p)
		}
	}
	def, _ := ResolveAlias("default", false, nil)
	if got := ReplacedDefault(def); got == "" || got != familyPrevious["opus"][0] {
		t.Errorf("the default %s replaced %q", def, got)
	}
}
