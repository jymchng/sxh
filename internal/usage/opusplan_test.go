package usage_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/usage"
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
	// The turn's prompt is built for the plan model too (Claude Code
	// 2.1.351, parity model/opusplan-plan: "You are powered by the model
	// named Opus 5.5" in plan mode).
	reqs := e.d.Fake().Requests()
	if b, _ := json.Marshal(reqs[len(reqs)-1]); !strings.Contains(string(b), "You are powered by the model fake-big.") {
		t.Fatalf("the plan turn's environment does not name fake-big:\n%s", b)
	}
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{PermissionMode: client.String("default")}); err != nil {
		t.Fatal(err)
	}
	e.runTurn(t, "work again", client.SubmitOptions{})
	if m := last(); m != "fake-mid" {
		t.Fatalf("after plan mode the model is %q, want fake-mid", m)
	}
}

func TestOpusPlanNeedsThePair(t *testing.T) {
	e := start(t, fakeModels)
	_, err := e.c.SessionConfigure(context.Background(), e.sid, client.ConfigureOptions{Model: client.String("opusplan")})
	if err == nil || !strings.Contains(err.Error(), `needs a model with the alias "opus"`) {
		t.Fatalf("err %v", err)
	}
}

// D345-28 (Claude Code 2.1.345): an `opusplan` row of modelPicker shows
// in the model list, with its label, and choosing it works.
func TestOpusPlanPickerRow(t *testing.T) {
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
	e.sessionSettings(t, map[string]any{"modelPicker": map[string]any{"options": []any{
		map[string]any{"model": "opusplan", "label": "Opus to plan", "description": "Opus plans, Sonnet does the work"},
	}}})
	l, err := usage.FromServices(e.d.App).ModelList(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if l.Picker == nil || len(l.Picker.Options) != 1 || l.Picker.Options[0].Model != "opusplan" {
		t.Fatalf("picker %+v", l.Picker)
	}
	row := l.Models[len(l.Models)-1]
	if row.Model != "opusplan" || row.Display != "Opus to plan" || row.Description != "Opus plans, Sonnet does the work" || row.Source != "picker" {
		t.Fatalf("row %+v", row)
	}
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String(row.Model)}); err != nil {
		t.Fatalf("choosing the row: %v", err)
	}
	e.runTurn(t, "work", client.SubmitOptions{})
	reqs := e.d.Fake().Requests()
	if m := reqs[len(reqs)-1].Model; m != "fake-mid" {
		t.Fatalf("the row runs %q outside plan mode, want fake-mid", m)
	}
}
