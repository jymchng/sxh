package shellenv

import (
	"strings"
	"testing"
)

func TestLaunchEnvFor(t *testing.T) {
	environ := []string{
		"PATH=/usr/bin:relative::/opt/bin", "VIRTUAL_ENV=/v", "LC_ALL=C", "MY_TOOL=1", "OTHER=x",
		"LD_PRELOAD=/evil.so", "SXH_TOKEN=t", "EMPTY=", "TERM=xterm",
	}
	// The daemon's list, as shell.status gives it (extra MY_TOOL; a
	// refused name that slipped into a list still never passes).
	got := LaunchEnvFor(environ, []string{"PATH", "VIRTUAL_ENV", "LC_*", "MY_TOOL", "LD_PRELOAD", "EMPTY"})
	want := map[string]string{"PATH": "/usr/bin:/opt/bin", "VIRTUAL_ENV": "/v", "LC_ALL": "C", "MY_TOOL": "1"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	// nil: the built-in list.
	if b := LaunchEnvFor(environ, nil); b["TERM"] != "xterm" || b["MY_TOOL"] != "" || b["LD_PRELOAD"] != "" {
		t.Fatalf("built-in list: %v", b)
	}
	// Within the daemon's limits whatever the environment holds: PATH is
	// kept first.
	var big []string
	big = append(big, "PATH=/usr/bin")
	allow := []string{"PATH", "V*"}
	for i := 0; i < 200; i++ {
		big = append(big, "V"+strings.Repeat("X", i%5)+string(rune('A'+i%26))+strings.Repeat("Y", i/26)+"="+strings.Repeat("v", 2000))
	}
	b := LaunchEnvFor(big, allow)
	if b["PATH"] != "/usr/bin" || len(b) > MaxClientEnvKeys {
		t.Fatalf("limits: %d keys, PATH %q", len(b), b["PATH"])
	}
	total := 0
	for k, v := range b {
		total += len(k) + len(v)
	}
	if total > MaxClientEnvTotal {
		t.Fatalf("total %d exceeds the daemon limit", total)
	}
}
