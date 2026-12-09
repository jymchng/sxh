package codereview

import (
	"encoding/json"
	"os"
	"testing"
)

func TestZZCap(t *testing.T) {
	b, err := os.ReadFile(os.Getenv("CAPS"))
	if err != nil {
		t.Skip()
	}
	var caps map[string]struct{ Model, Args, Prompt string }
	if err := json.Unmarshal(b, &caps); err != nil {
		t.Fatal(err)
	}
	for n, c := range caps {
		for _, agent := range []bool{true, false} {
			got := Prompt(c.Args, Env{Model: c.Model, Agent: agent})
			if got == c.Prompt {
				t.Logf("%s agent=%v: SAME", n, agent)
				continue
			}
			i := 0
			for i < len(got) && i < len(c.Prompt) && got[i] == c.Prompt[i] {
				i++
			}
			lo := i - 80
			if lo < 0 {
				lo = 0
			}
			t.Logf("%s agent=%v: differs at %d\n got: %q\nwant: %q", n, agent, i, got[lo:min(len(got), i+200)], c.Prompt[lo:min(len(c.Prompt), i+200)])
		}
	}
}
