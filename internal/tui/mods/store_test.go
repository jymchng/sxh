package mods

import "testing"

// MOD-103: while a site is redrawn with new props (focus, isWorking),
// its last drawing stands in, so the band neither blinks out nor loses
// its focus stop.
func TestAnswerStandsInDuringRefetch(t *testing.T) {
	s := NewStore()
	old := SiteKey{Component: "AbovePrompt", RequestID: "band", Props: "a"}
	s.Put(old, &Answer{})
	next := old
	next.Props = "b"
	if a, fresh, ask := s.Answer(next); a == nil || fresh || !ask {
		t.Fatalf("before the request: a=%v fresh=%v ask=%v", a, fresh, ask)
	}
	s.Asked(next)
	if a, fresh, ask := s.Answer(next); a == nil || fresh || ask {
		t.Fatalf("in flight: a=%v fresh=%v ask=%v", a, fresh, ask)
	}
	n := &Answer{}
	s.Put(next, n)
	if a, fresh, ask := s.Answer(next); a != n || !fresh || ask {
		t.Fatalf("answered: a=%v fresh=%v ask=%v", a, fresh, ask)
	}
	if _, ok := s.cache[old]; ok {
		t.Fatal("the old drawing was kept after the new one came")
	}
}
