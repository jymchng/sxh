package composer

import (
	"strings"
	"testing"
)

func TestCaretRow(t *testing.T) {
	m := New(Options{})
	if r, n := m.CaretRow(40); r != 0 || n != 1 {
		t.Fatalf("empty: %d/%d", r, n)
	}
	m.SetValue("one\ntwo\nthree")
	if r, n := m.CaretRow(40); r != 2 || n != 3 {
		t.Fatalf("three lines: %d/%d", r, n)
	}
	m.SetCursor(0)
	if r, _ := m.CaretRow(40); r != 0 {
		t.Fatalf("start: %d", r)
	}
	m.SetValue(strings.Repeat("word ", 20)) // 100 cells soft-wrap at 40
	r, n := m.CaretRow(40)
	if n < 3 || r != n-1 {
		t.Fatalf("wrapped: %d/%d", r, n)
	}
	if got, _, _ := m.View(40, 10); len(got) != n {
		t.Fatalf("View drew %d rows, CaretRow says %d", len(got), n)
	}
}
