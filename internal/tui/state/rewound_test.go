package state

import "testing"

// session.rewound drops the items after its boundary from the mirror
// (COMP-32: a turn cancelled before any output leaves the transcript;
// also any conversation rewind). A code-only rewind drops nothing.
func TestSessionRewoundDropsItems(t *testing.T) {
	s := loaded(t, 0)
	applyAll(t, s,
		withItem(durable(1, "message.created", obj{"turn_id": "trn_1"}), userItem("itm_1", "trn_1", 1, "first")),
		withItem(durable(2, "message.created", obj{"turn_id": "trn_1"}), assistantItem("itm_2", "trn_1", 2, "answer")),
		withItem(durable(3, "message.created", obj{"turn_id": "trn_2"}), userItem("itm_3", "trn_2", 3, "drop me")),
	)
	if n := len(s.Items()); n != 3 {
		t.Fatalf("items = %d", n)
	}
	if ch := s.Apply(durable(4, "session.rewound", obj{"mode": "code", "boundary_seq": 2})); ch.Session || len(s.Items()) != 3 {
		t.Fatalf("a code rewind changed the items: %+v", ch)
	}
	ch := s.Apply(durable(5, "session.rewound", obj{"mode": "conversation", "boundary_seq": 2, "reason": "cancelled_before_output", "to_turn_id": "trn_2"}))
	if !ch.Session || len(s.Items()) != 2 {
		t.Fatalf("change %+v, items %d", ch, len(s.Items()))
	}
	for _, it := range s.Items() {
		if it.TurnID == "trn_2" {
			t.Fatalf("the rewound item is still there: %+v", it)
		}
	}
}
