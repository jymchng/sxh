package commands

import (
	"testing"
)

func register(t *testing.T) {
	t.Helper()
	mu.Lock()
	registry, aliases = map[string]*Command{}, map[string]string{}
	mu.Unlock()
	Register(&Command{Name: "help", Description: "Show help"})
	Register(&Command{Name: "clear", Aliases: []string{"new", "reset"}, Description: "New session"})
	Register(&Command{Name: "model", Gate: "model_switch", Description: "Switch model"})
	Register(&Command{Name: "rename", Planned: true, Requires: "coming soon"})
	Register(&Command{Name: "debug", Hidden: true})
}

func TestLookupByNameAndAlias(t *testing.T) {
	register(t)
	for _, n := range []string{"clear", "/clear", "NEW", "reset"} {
		if c, ok := Lookup(n); !ok || c.Name != "clear" {
			t.Fatalf("Lookup(%q) = %v %v", n, c, ok)
		}
	}
	if _, ok := Lookup("nope"); ok {
		t.Fatal("unknown command found")
	}
}

func TestAvailability(t *testing.T) {
	register(t)
	model, _ := Lookup("model")
	if got := Availability(model, nil); got != "needs sxhd model_switch support" {
		t.Fatalf("closed gate: %q", got)
	}
	if got := Availability(model, func(g string) bool { return g == "model_switch" }); got != "" {
		t.Fatalf("open gate: %q", got)
	}
	planned, _ := Lookup("rename")
	if got := Availability(planned, func(string) bool { return true }); got != "coming soon" {
		t.Fatalf("planned: %q", got)
	}
	var names []string
	for _, e := range Entries(nil) {
		names = append(names, e.Name)
	}
	if len(names) != 4 || names[0] != "clear" || names[3] != "rename" {
		t.Fatalf("entries (sorted, hidden excluded) = %v", names)
	}
}

func TestRegisterRejectsDuplicates(t *testing.T) {
	register(t)
	for _, c := range []*Command{{Name: "help"}, {Name: "new"}, {Name: "x", Aliases: []string{"reset"}}, {Name: "y", Aliases: []string{"help"}}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("duplicate %+v accepted", c)
				}
			}()
			Register(c)
		}()
	}
}

func TestParse(t *testing.T) {
	for _, c := range []struct {
		in, name, args string
		ok             bool
	}{
		{"/help", "help", "", true},
		{"/Model  gpt-6 ", "model", "gpt-6", true},
		{"/clear\nmore", "clear", "more", true},
		{"/ nope", "", "", false},
		{"//comment", "", "", false},
		{"hello /help", "", "", false},
		{"/", "", "", false},
	} {
		name, args, ok := Parse(c.in)
		if name != c.name || args != c.args || ok != c.ok {
			t.Fatalf("Parse(%q) = %q %q %v", c.in, name, args, ok)
		}
	}
}

func TestSuggest(t *testing.T) {
	register(t)
	for in, want := range map[string]string{"hlep": "help", "cle": "clear", "modle": "model", "res": "clear", "zzzzzz": "", "debug": ""} {
		if got := Suggest(in); got != want {
			t.Fatalf("Suggest(%q) = %q, want %q", in, got, want)
		}
	}
}

// A planned command never blames the daemon for a feature it advertises.
func TestAvailabilityPlannedGated(t *testing.T) {
	register(t)
	Register(&Command{Name: "diff", Gate: "workspace_git", Planned: true})
	diff, _ := Lookup("diff")
	if got := Availability(diff, nil); got != "needs sxhd workspace_git support" {
		t.Fatalf("planned, gate closed: %q", got)
	}
	if got := Availability(diff, func(g string) bool { return g == "workspace_git" }); got != "not yet in sxh-tui" {
		t.Fatalf("planned, gate open: %q", got)
	}
}
