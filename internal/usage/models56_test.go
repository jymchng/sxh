package usage_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// Claude Code 2.1.354 (OWN-106, D354-01): the opus alias steps down
// twice, claude-opus-5-6 → claude-opus-5-5 → claude-opus-5. Only the
// model the latest step left is remembered as refused, and only after a
// last resort; a model that is not available clears it (capture
// cc-2.1.354/models56-step-down). want is what the later turns ask.
func TestStepDownTwoModels(t *testing.T) {
	for _, c := range []struct {
		name        string
		six, five   int
		first, then string
	}{
		{"both unavailable", 404, 404, "6 5 0", "6 5 0"},
		{"both refused", 403, 403, "6 5 0", "6 0"},
		{"unavailable, refused", 404, 403, "6 5 0", "6 0"},
		{"refused, unavailable", 403, 404, "6 5 0", "6 5 0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			status := map[string]int{"claude-opus-5-6": c.six, "claude-opus-5-5": c.five}
			g := &stepGateway{refuse: func(model string) (int, string, string) {
				switch status[model] {
				case 404:
					return 404, "not_found_error", "model: " + model
				case 403:
					return 403, "permission_error", "nope"
				}
				return 0, "", ""
			}}
			e := stepEnv(t, g)
			e.model(t, "opus")
			seen := 0
			for i, want := range []string{c.first, c.then, c.then} {
				tr := e.runTurn(t, "hello", client.SubmitOptions{})
				got := strings.Fields(g.asked())
				ids := strings.NewReplacer("claude-opus-5-6", "6", "claude-opus-5-5", "5", "claude-opus-5", "0").Replace(strings.Join(got[seen:], " "))
				seen = len(got)
				if tr.Status != "COMPLETED" || tr.Result != "served by claude-opus-5" || ids != want {
					t.Fatalf("turn %d = %s %q, asked %q, want %q", i+1, tr.Status, tr.Result, ids, want)
				}
			}
			if fbs := fallbackEvents(t, e); len(fbs) != 6 || fbs[5]["notice_named"] == nil || !strings.HasPrefix(fbs[5]["notice_named"].(string), "Switched to Opus 5 because Opus 5.5 ") {
				t.Fatalf("fallback events %v", fbs)
			}
		})
	}
}

// A model stepped down to counts as answered as well: its own later 403
// is the turn's error, not a reason to go to claude-opus-5 (Claude Code
// 2.1.354, same capture).
func TestNoStepBelowAnAnsweredModel(t *testing.T) {
	answered := false
	g := &stepGateway{}
	g.refuse = func(model string) (int, string, string) {
		switch {
		case model == "claude-opus-5-6":
			return 403, "permission_error", "nope"
		case model == "claude-opus-5-5" && answered:
			return 403, "permission_error", "nope"
		}
		return 0, "", ""
	}
	e := stepEnv(t, g)
	e.model(t, "opus")
	if tr := e.runTurn(t, "one", client.SubmitOptions{}); tr.Result != "served by claude-opus-5-5" {
		t.Fatalf("turn 1 = %s %q", tr.Status, tr.Result)
	}
	answered = true
	if tr := e.runTurn(t, "two", client.SubmitOptions{}); tr.Status == "COMPLETED" || g.asked() != "claude-opus-5-6 claude-opus-5-5 claude-opus-5-5" {
		t.Fatalf("turn 2 = %s %q, asked %q", tr.Status, tr.Result, g.asked())
	}
}

// Fast mode in 2.1.354 (OWN-106): Opus 5.6 has no fast output, so a
// session with the setting starts on claude-opus-5-5, which steps down
// to claude-opus-5; a session that names Opus 5.6 runs at standard
// speed, and /fast moves it to Opus 5.5.
func TestFastModeOpus55(t *testing.T) {
	g := &stepGateway{refuse: func(model string) (int, string, string) {
		if model == "claude-opus-5-5" {
			return 404, "not_found_error", "model: x"
		}
		return 0, "", ""
	}}
	e := stepEnv(t, g)
	e.model(t, "claude-opus-5-6")
	e.runTurn(t, "standard", client.SubmitOptions{})
	res := e.fast(t, "on")
	if !res.ModelSwitched || res.Model != "claude-opus-5-5" || !strings.HasPrefix(res.Text, "↯ Fast mode ON · model set to Opus 5.5") {
		t.Fatalf("on: %+v", res)
	}
	if g.asked() != "claude-opus-5-6" {
		t.Fatalf("asked %q", g.asked())
	}
	if res := e.fast(t, "off"); res.ModelSwitched || res.Text != "Fast mode OFF" {
		t.Fatalf("off: %+v", res)
	}
}
