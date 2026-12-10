package mods

import "testing"

// A pane the daemon's list names before its mods.pane event is seated by
// the width, as an open is (CI: an unasked pane docked at 120 columns
// when the list won the race).
func TestApplySeatsListedPanesByWidth(t *testing.T) {
	s := NewStore()
	s.Apply(Changed{Mods: []ModInfo{{Name: "probe"}}, Panes: []PaneSpec{{ID: "p1", Plugin: "probe"}, {ID: "p2", Plugin: "probe", IsPlaced: true}}})
	if p := s.Pane("p1"); p == nil || p.Seated {
		t.Fatalf("unasked pane seated before any width: %+v", p)
	}
	if p := s.Pane("p2"); p == nil || !p.Seated {
		t.Fatalf("placed pane not seated: %+v", p)
	}
	s.Reseat(120)
	if s.Pane("p1").Seated {
		t.Fatal("unasked pane seated at 120 columns")
	}
	s.Open(PaneSpec{ID: "p1", Plugin: "probe"}, 120, s.Pane("p1").Opened)
	if s.Pane("p1").Seated {
		t.Fatal("the mods.pane event after the list seated it at 120 columns")
	}
	s.Reseat(UnaskedMinWidth)
	if !s.Pane("p1").Seated {
		t.Fatalf("not seated at %d columns", UnaskedMinWidth)
	}
}
