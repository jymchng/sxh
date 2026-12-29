package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TestSelectedTabColours: the selected tab of a tabbed dialog, as Claude
// Code 2.1.358 draws it in each theme and colour depth (captures
// cc-2.1.358/colours/screens/*/cmd-status): bold, the inverse text on
// the suggestion colour.
func TestSelectedTabColours(t *testing.T) {
	for _, c := range []struct {
		name string
		true bool
		want string
	}{
		{"dark", false, "1;38;5;16;48;5;153"},
		{"dark", true, "1;38;2;0;0;0;48;2;177;185;249"},
		{"light", false, "1;38;5;231;48;5;63"},
		{"light", true, "1;38;2;255;255;255;48;2;76;76;238"},
		{"dark-daltonized", false, "1;38;5;16;48;5;153"},
		{"dark-daltonized", true, "1;38;2;0;0;0;48;2;153;204;255"},
		{"light-daltonized", false, "1;38;5;231;48;5;27"},
		{"light-daltonized", true, "1;38;2;255;255;255;48;2;25;76;248"},
		{"dark-ansi", false, "1;30;104"},
		{"dark-ansi", true, "1;30;104"},
		{"light-ansi", false, "1;37;44"},
		{"light-ansi", true, "1;37;44"},
	} {
		th, ok := theme.BuiltinFor(c.name, c.true)
		if !ok {
			t.Fatalf("no theme %s", c.name)
		}
		tabs := Tabs{Labels: []string{"Status", "Config"}}
		if got := tabs.selectedTab(th, " Status "); !strings.HasPrefix(got, "\x1b["+c.want+"m Status ") {
			t.Errorf("%s (24 bits: %v): %q, want SGR %s", c.name, c.true, got, c.want)
		}
	}
}
