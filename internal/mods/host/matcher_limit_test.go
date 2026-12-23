package host

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// A text that the matcher's expression cannot finish on runs the hook.
func TestMatcherPastTheRegexpLimitMatches(t *testing.T) {
	m, err := CompileMatcher(jsrt.NewObject("command", &jsrt.RegExp{Source: `^(?=(a+)+$)`}))
	if err != nil {
		t.Fatal(err)
	}
	if m.Match(jsrt.NewObject("command", "b")) {
		t.Fatal("another text matches")
	}
	if !m.Match(jsrt.NewObject("command", strings.Repeat("a", 40)+"b")) {
		t.Fatal("the hook was passed over")
	}
}
