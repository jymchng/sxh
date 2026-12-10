package application

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/turn"
)

// turn.failed carries the turn's error_class (feature turn_error_class),
// so a client picks its placeholder without reading the message text.
func TestTurnFailedCarriesErrorClass(t *testing.T) {
	tr := &turn.Turn{ID: "trn_1", SessionID: "ses_1", Status: turn.Failed, Error: "raw",
		Metadata: map[string]string{MetaErrorMessage: "Credit balance is too low", MetaErrorClass: "billing_error", MetaErrorStatus: "400"}}
	ev := turnFinishedEvent(tr)
	var p map[string]any
	if err := json.Unmarshal(ev.payload, &p); err != nil {
		t.Fatal(err)
	}
	if ev.typ != "turn.failed" || p["error_class"] != "billing_error" || p["error_status"] != "400" {
		t.Fatalf("%s %v", ev.typ, p)
	}
}
