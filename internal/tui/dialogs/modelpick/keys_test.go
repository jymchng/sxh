package modelpick

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// AUTH-05: /model shows a reason line under a provider whose models
// cannot be listed for lack of a key or because its key was refused:
// in the provider's header when the picker groups by provider, as a
// line below the list otherwise.
func TestKeyHintLines(t *testing.T) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	hint := "no API key · run `sxh auth set gw`"
	// gw lists no model: no header row, so the line is below the list.
	p := New(Options{
		Models:          []state.ModelInfo{{Provider: "main", Model: "m-1"}},
		Providers:       []Provider{{Name: "main", Default: true}, {Name: "gw", KeyHint: hint}},
		DefaultProvider: "main", DefaultModel: "m-1",
	})
	view := term.StripANSI(strings.Join(p.View(env, 100, 30), "\n"))
	if !strings.Contains(view, "gw: "+hint) {
		t.Fatalf("no reason line:\n%s", view)
	}
	// Two providers with models: the header carries the hint, once.
	p = New(Options{
		Models:          []state.ModelInfo{{Provider: "main", Model: "m-1"}, {Provider: "gw", Model: "g-1"}},
		Providers:       []Provider{{Name: "main", Default: true}, {Name: "gw", KeyHint: "the API key was refused (401) · run `sxh auth set gw`"}},
		DefaultProvider: "main", DefaultModel: "m-1",
	})
	view = term.StripANSI(strings.Join(p.View(env, 120, 30), "\n"))
	if n := strings.Count(view, "the API key was refused (401)"); n != 1 {
		t.Fatalf("hint shown %d times:\n%s", n, view)
	}
}
