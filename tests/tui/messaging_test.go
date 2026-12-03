package tui

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// MSG-16 (PART-X): a message sent to an idle session without wake is not
// delivered yet; the TUI viewing that session draws it above the
// composer with the count and when it will be read.
func TestInboxShowsUndeliveredMessage(t *testing.T) {
	harness.Require(t)
	f := newFixture(t)
	term := f.start(normal)
	id := f.sessionID()

	c := f.d.Dial("e2e-sender")
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	if _, err := c.SessionAttach(ctx, id, "controller"); err != nil {
		t.Fatalf("session.attach: %v", err)
	}
	var res struct {
		Outcome string `json:"outcome"`
	}
	if err := c.Do(ctx, "session.send_message", map[string]any{
		"to_session_id": id, "text": "e2e inbox ping", "summary": "inbox-summary-marker",
	}, &res); err != nil || res.Outcome != "queued" {
		t.Fatalf("send_message: %+v %v", res, err)
	}
	term.WaitFlat("inbox-summary-marker")
	term.WaitFlat("1 message waiting · read when this session next runs")
	term.Checkpoint("inbox")

	if n := len(f.turnStatuses(id)); n != 0 {
		t.Fatalf("a message without wake started %d turn(s)", n)
	}
}
