package builtin

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code 2.1.351 runs the read-only Bash calls of one response at
// the same time (knowledge/03-tools.md): Bash says so call by call.
func TestShellConcurrencySafeCall(t *testing.T) {
	var sh tools.Tool = &executeShell{cfg: ShellConfig{Runner: stubRunner{}}}
	cc, ok := sh.(tools.ConcurrentCaller)
	if !ok {
		t.Fatal("Bash does not implement tools.ConcurrentCaller")
	}
	if sh.Definition().ConcurrencySafe {
		t.Fatal("Bash is concurrency-safe whatever its command")
	}
	for in, want := range map[string]bool{
		`{"command":"echo two-a"}`:                          true,
		`{"command":"ls -la && git status"}`:                true,
		`{"command":"cat a.txt | grep x"}`:                  true,
		`{"command":"echo x > f.txt"}`:                      false, // writes
		`{"command":"touch f.txt"}`:                         false,
		`{"command":"python3 -c 'print(1)'"}`:               false,
		`{"command":"cd sub && ls"}`:                        false, // moves the session's shell
		`{"command":"echo two-a","run_in_background":true}`: false,
		`{"command":"  "}`:                                  false,
		`{"command":"echo $(date)"}`:                        false, // not checkable
		`not json`:                                          false,
	} {
		if got := cc.ConcurrencySafeCall(json.RawMessage(in)); got != want {
			t.Errorf("ConcurrencySafeCall(%s) = %v, want %v", in, got, want)
		}
	}
}
