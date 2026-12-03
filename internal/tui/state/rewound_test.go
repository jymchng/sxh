package state

import "testing"

// session.rewound drops the items after boundary_seq (and their call
// links); a code-only rewind keeps them.
func TestRewoundHidesItems(t *testing.T) {
	s := New()
	s.Apply(withItem(durable(1, "message.created", obj{"item_id": "u1"}), userItem("u1", "t1", 1, "keep")))
	s.Apply(withItem(durable(2, "message.created", obj{"item_id": "a1"}), assistantItem("a1", "t1", 2, "ok")))
	s.Apply(withItem(durable(3, "message.created", obj{"item_id": "u2"}), userItem("u2", "t2", 3, "drop")))
	s.Apply(withItem(durable(4, "message.created", obj{"item_id": "c1"}), callItem("c1", "t2", 4, "call-1", "execute_shell")))
	if len(s.Items()) != 4 {
		t.Fatalf("setup: %d items", len(s.Items()))
	}
	if ch := s.Apply(durable(5, "session.rewound", obj{"mode": "code", "boundary_seq": 2})); ch.Session || len(s.Items()) != 4 {
		t.Fatalf("a code rewind hid items: %d", len(s.Items()))
	}
	ch := s.Apply(durable(6, "session.rewound", obj{"mode": "conversation", "boundary_seq": 2, "reason": "cancelled_before_output"}))
	if !ch.Session || len(s.Items()) != 2 || s.Item("u2") != nil || s.ToolCallItem("call-1") != nil || s.Item("a1") == nil {
		t.Fatalf("after the rewind: %d items, change %+v", len(s.Items()), ch)
	}
}
