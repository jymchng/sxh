package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Knowledge 01:105: Claude Code's hint for a prompt the launch supplied.
func TestLaunchPromptHint(t *testing.T) {
	for _, c := range []struct {
		link bool
		n    int
		want string
	}{
		{true, 20, "Prompt from an external link · review before pressing Enter"},
		{false, 20, "Pre-filled prompt · review before pressing Enter"},
		{true, 1234, "Prompt from an external link (1,234 chars) · scroll to review it all before pressing Enter"},
		{false, 1000, "Pre-filled prompt · review before pressing Enter"},
	} {
		head, tail := LaunchPromptHint(c.link, c.n)
		if head+tail != c.want {
			t.Errorf("%v %d: %q", c.link, c.n, head+tail)
		}
	}
	old := LaunchPromptFromLink
	LaunchPromptFromLink = true
	defer func() { LaunchPromptFromLink = old }()
	f := newFixtureWith(t, fixtureOpts{opts: func(o *Options) { o.Prefill = "deploy the thing" }})
	f.mustContain("Prompt from an external link · review before pressing Enter")
	// Emptying the prompt box ends it.
	f.m.comp.SetValue("")
	f.send(tea.FocusMsg{}) // any update: the hint is checked after each one
	f.key("x")
	if v := f.screen(); strings.Contains(v, "Prompt from an external link") {
		t.Fatalf("the hint stayed:\n%s", v)
	}
}
