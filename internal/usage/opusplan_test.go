package usage_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/pkg/client"
)

// HEAD-13: opusplan calls the plan model (alias opus) while the session
// is in plan mode and the execution model (alias sonnet) otherwise; a
// provider without the pair refuses it.
func TestOpusPlanSplit(t *testing.T) {
	e := start(t, func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		p.Models = []config.ModelConfig{
			{ID: "sxh-fake-1"},
			{ID: "fake-big", Aliases: []string{"opus"}},
			{ID: "fake-mid", Aliases: []string{"sonnet"}},
		}
		c.Providers.Registry["fake"] = p
	})
	ctx := context.Background()
	last := func() string {
		t.Helper()
		reqs := e.d.Fake().Requests()
		if len(reqs) == 0 {
			t.Fatal("no provider request")
		}
		return reqs[len(reqs)-1].Model
	}
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("opusplan")}); err != nil {
		t.Fatal(err)
	}
	e.runTurn(t, "work", client.SubmitOptions{})
	if m := last(); m != "fake-mid" {
		t.Fatalf("outside plan mode the model is %q, want fake-mid", m)
	}
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{PermissionMode: client.String("plan")}); err != nil {
		t.Fatal(err)
	}
	e.runTurn(t, "plan", client.SubmitOptions{})
	if m := last(); m != "fake-big" {
		t.Fatalf("in plan mode the model is %q, want fake-big", m)
	}
}

func TestOpusPlanNeedsThePair(t *testing.T) {
	e := start(t, fakeModels)
	_, err := e.c.SessionConfigure(context.Background(), e.sid, client.ConfigureOptions{Model: client.String("opusplan")})
	if err == nil || !strings.Contains(err.Error(), `needs a model with the alias "opus"`) {
		t.Fatalf("err %v", err)
	}
}
