package server_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/pkg/client"
)

// Jobs that come due at the same time run as one turn with one text per
// job, as Claude Code 2.1.358 (live, knowledge 06 "In the terminal"):
// sxh ran one turn per job.
func TestE1JobsDueTogetherAreOneTurn(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Schedules.Tick = config.Duration(time.Hour) // the test ticks
	})
	ctx := context.Background()
	for _, p := range []string{"zjob one", "zjob two", "zjob three"} {
		if _, err := e.c.ScheduleCreate(ctx, e.sid, p, client.ScheduleCreateOptions{DelayMS: 250}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(400 * time.Millisecond)
	if n := application.SchedulerOf(e.d.App).Tick(ctx); n != 3 {
		t.Fatalf("%d jobs fired, want 3", n)
	}
	e.waitIdle()
	var ran int
	for _, tr := range e.turnsFrom("schedule") {
		if tr.Status.String() == "COMPLETED" {
			ran++
		} else if tr.Status.String() != "CANCELLED" || tr.Error != application.ErrDeliveredMidTurn {
			t.Fatalf("a job's turn: %s %q", tr.Status, tr.Error)
		}
	}
	if ran != 1 {
		t.Fatalf("%d turns ran, want 1 for the three jobs", ran)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	got := requestText(reqs[0])
	one, two, three := strings.Index(got, "zjob one"), strings.Index(got, "zjob two"), strings.Index(got, "zjob three")
	if one < 0 || two < one || three < two {
		t.Fatalf("the request does not hold the three jobs in order:\n%s", got)
	}
	// One user message per job, in order; the provider sends them as
	// the texts of one message.
	var texts []string
	for _, m := range reqs[0].Messages {
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && m.Role == providers.RoleUser && strings.HasPrefix(tb.Text, "zjob") {
				texts = append(texts, tb.Text)
			}
		}
	}
	if want := []string{"zjob one", "zjob two", "zjob three"}; !slices.Equal(texts, want) {
		t.Fatalf("texts %q, want %q", texts, want)
	}
	if n := e.eventTypes("schedule.fired"); n["schedule.fired"] != 3 {
		t.Fatalf("schedule.fired: %v", n)
	}
}
