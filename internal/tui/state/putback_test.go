package state

import "testing"

// turn.queued_put_back drops the prompt's item from the mirror and
// keeps the items after it (the record of the stop).
func TestQueuedPutBackDropsItem(t *testing.T) {
	s := loaded(t, 0)
	applyAll(t, s,
		withItem(durable(1, "message.created", obj{"turn_id": "trn_1"}), userItem("itm_1", "trn_1", 1, "first")),
		withItem(durable(2, "message.created", obj{"turn_id": "trn_1"}), userItem("itm_2", "trn_1", 2, "sent meanwhile")),
		withItem(durable(3, "message.created", obj{"turn_id": "trn_1"}), assistantItem("itm_3", "trn_1", 3, "after")),
	)
	if ch := s.Apply(durable(4, "turn.queued_put_back", obj{"turn_id": "trn_1", "item_id": "itm_9"})); ch.Session {
		t.Fatalf("an unknown item changed the mirror: %+v", ch)
	}
	ch := s.Apply(durable(5, "turn.queued_put_back", obj{"turn_id": "trn_1", "from_turn_id": "trn_q", "queued_turn_id": "trn_n", "item_id": "itm_2"}))
	items := s.Items()
	if !ch.Session || len(items) != 2 || items[0].ID != "itm_1" || items[1].ID != "itm_3" {
		t.Fatalf("change %+v, items %+v", ch, items)
	}
}
