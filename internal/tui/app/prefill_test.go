package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// CONF-58: --prefill puts its text in the prompt box without submitting
// it; an observer gets nothing.
func TestPrefillFillsThePromptBox(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{opts: func(o *Options) { o.Prefill = "fix the parser" }})
	if got := f.m.comp.Value(); got != "fix the parser" {
		t.Fatalf("prompt box = %q", got)
	}
	if n := len(f.link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("the prefill was submitted (%d calls)", n)
	}
	o := newFixtureWith(t, fixtureOpts{role: daemonlink.RoleObserver, opts: func(o *Options) { o.Prefill = "x" }})
	if got := o.m.comp.Value(); got != "" {
		t.Fatalf("observer prompt box = %q", got)
	}
}
