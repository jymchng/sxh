package extmodule

import (
	"testing"

	"github.com/sxh-io/sxh/internal/extensions"
)

// TestOverrideOfEitherName: a skillOverrides value written for a skill's
// frontmatter name (its only name before the folder named it) keeps its
// hold; of two values the one that hides more applies.
func TestOverrideOfEitherName(t *testing.T) {
	sk := extensions.Skill{Name: "dp", Aliases: []string{"deploy-prod"}}
	for _, c := range []struct {
		overrides map[string]string
		want      string
	}{
		{map[string]string{"dp": "off"}, "off"},
		{map[string]string{"deploy-prod": "off"}, "off"},
		{map[string]string{"deploy-prod": "user-invocable-only"}, "user-invocable-only"},
		{map[string]string{"dp": "on", "deploy-prod": "off"}, "off"},
		{map[string]string{"dp": "off", "deploy-prod": "on"}, "off"},
		{map[string]string{"dp": "name-only", "deploy-prod": "user-invocable-only"}, "user-invocable-only"},
		{map[string]string{"dp": "on", "deploy-prod": "on"}, "on"},
		{map[string]string{"other": "off"}, ""},
	} {
		if got := overrideOf(c.overrides, sk); got != c.want {
			t.Errorf("%v: %q, want %q", c.overrides, got, c.want)
		}
	}
}
