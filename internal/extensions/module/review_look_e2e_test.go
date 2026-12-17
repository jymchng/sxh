package extmodule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// D348-58, W-10 (Claude Code 2.1.349, live 2.1.351): in a terminal
// session on Opus 5.5, the forked /code-review takes a second look once
// its first list is in, and the parent reads the final list without
// nits and pre-existing bugs (a security finding stays); the skill
// listing has the filter sentence.
func TestCodeReviewSecondLook(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	model := "claude-opus-5-5"
	if _, err := e.c.SessionConfigure(ctx, sid, client.ConfigureOptions{Model: &model}); err != nil {
		t.Fatal(err)
	}
	first := "```json\n[{\"file\":\"a.go\",\"line\":3,\"summary\":\"Bug one.\",\"failure_scenario\":\"s\",\"severity\":\"important\"}," +
		"{\"file\":\"b.go\",\"line\":4,\"summary\":\"Old bug.\",\"failure_scenario\":\"s\",\"severity\":\"pre_existing\"}]\n```"
	second := "```json\n[{\"file\":\"a.go\",\"line\":3,\"summary\":\"Bug one.\",\"failure_scenario\":\"s\",\"severity\":\"important\"}," +
		"{\"file\":\"b.go\",\"line\":4,\"summary\":\"Old bug.\",\"failure_scenario\":\"s\",\"severity\":\"pre_existing\"}," +
		"{\"file\":\"c.go\",\"line\":5,\"summary\":\"Tiny.\",\"failure_scenario\":\"s\",\"severity\":\"nit\"}," +
		"{\"file\":\"d.go\",\"line\":6,\"summary\":\"Leak.\",\"failure_scenario\":\"s\",\"severity\":\"nit\",\"category\":\"security\"}]\n```"
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "look", Match: "The first list is in", Steps: []fake.ScriptStep{{Text: []string{second}}}},
		{Name: "review", Match: "effort", Steps: []fake.ScriptStep{{Text: []string{first}}}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if txt := reqText(e.d.Fake().RequestsFor("rest")[0]); !strings.Contains(txt, codereview.FilterDescription) {
		t.Fatal("the terminal listing lacks the filter sentence")
	}
	run, err := e.c.SkillsRun(ctx, sid, "code-review", "medium")
	if err != nil || run.ChildSessionID == "" {
		t.Fatalf("skills.run = %+v, %v", run, err)
	}
	var report string
	waitFor(t, "the filtered report", func() bool {
		for _, rq := range e.d.Fake().RequestsFor("rest") {
			if txt := reqText(rq); strings.Contains(txt, "Leak.") {
				report = txt
				return true
			}
		}
		return false
	})
	if len(e.d.Fake().RequestsFor("look")) != 1 {
		t.Fatalf("second look requests: %d", len(e.d.Fake().RequestsFor("look")))
	}
	for _, s := range []string{"Bug one.", "Leak.", `\"category\": \"security\"`} {
		if !strings.Contains(report, s) && !strings.Contains(report, strings.ReplaceAll(s, `\"`, `"`)) {
			t.Errorf("report lacks %s", s)
		}
	}
	for _, s := range []string{"Old bug.", "Tiny."} {
		if strings.Contains(report, s) {
			t.Errorf("report shows the hidden finding %s", s)
		}
	}
}
