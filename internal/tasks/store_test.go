package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TOOL-95: the files are Claude Code's: <id>.json pretty-printed with two
// spaces, an empty .lock, a .highwatermark that keeps deleted ids from
// coming back (captured: docs/cc-parity/captures/tasks/003-task-file-1.json).
func TestStoreLayout(t *testing.T) {
	s := New(t.TempDir())
	id, err := s.Create("sess:1", Task{Subject: "Write a", Description: "Write a."})
	if err != nil || id != "1" {
		t.Fatalf("create: %q %v", id, err)
	}
	dir := s.Dir("sess:1")
	if filepath.Base(dir) != "sess-1" {
		t.Fatalf("dir %s", dir)
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".lock")); err != nil || len(b) != 0 {
		t.Fatalf(".lock: %q %v", b, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "1.json"))
	want := "{\n  \"id\": \"1\",\n  \"subject\": \"Write a\",\n  \"description\": \"Write a.\",\n  \"status\": \"pending\",\n  \"blocks\": [],\n  \"blockedBy\": []\n}"
	if string(b) != want {
		t.Fatalf("file:\n%s\nwant\n%s", b, want)
	}
	cc, err := os.ReadFile(filepath.Join("..", "..", "docs", "cc-parity", "captures", "tasks", "003-task-file-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Replace(string(b), `"pending"`, `"completed"`, 1); got != string(cc) {
		t.Fatalf("not Claude Code's shape:\n%s\n%s", got, cc)
	}

	s.Create("sess:1", Task{Subject: "b", Description: "b"})
	if ok, _ := s.Delete("sess:1", "2"); !ok {
		t.Fatal("delete")
	}
	if m, _ := os.ReadFile(filepath.Join(dir, ".highwatermark")); string(m) != "2" {
		t.Fatalf("mark %q", m)
	}
	if id, _ := s.Create("sess:1", Task{Subject: "c", Description: "c"}); id != "3" {
		t.Fatalf("id after delete %s", id)
	}
}

func TestStoreDependenciesAndReset(t *testing.T) {
	s := New(t.TempDir())
	for _, n := range []string{"a", "b", "c"} {
		s.Create("L", Task{Subject: n, Description: n})
	}
	if ok, _ := s.Block("L", "1", "2"); !ok {
		t.Fatal("block")
	}
	if ok, _ := s.Block("L", "1", "9"); ok {
		t.Fatal("block of a missing task")
	}
	if a, b := s.Get("L", "1"), s.Get("L", "2"); len(a.Blocks) != 1 || b.BlockedBy[0] != "1" {
		t.Fatalf("%+v %+v", a, b)
	}
	s.Delete("L", "1")
	if b := s.Get("L", "2"); len(b.BlockedBy) != 0 {
		t.Fatalf("blocker kept: %+v", b)
	}
	if s.Reset("L") {
		t.Fatal("reset with open tasks")
	}
	for _, id := range []string{"2", "3"} {
		s.Update("L", id, func(t *Task) { t.Status = Completed })
	}
	if !s.Reset("L") || len(s.List("L")) != 0 {
		t.Fatal("reset")
	}
	if id, _ := s.Create("L", Task{Subject: "d", Description: "d"}); id != "4" {
		t.Fatalf("ids restart after reset: %s", id)
	}
	var changed []string
	s.Subscribe(func(l string) { changed = append(changed, l) })
	s.Update("L", "4", func(t *Task) { t.Owner = "me"; t.Status = InProgress })
	if got := s.Unassign("L", "me"); len(got) != 1 || s.Get("L", "4").Owner != "" || s.Get("L", "4").Status != Pending {
		t.Fatalf("unassign %+v", got)
	}
	if len(changed) != 2 {
		t.Fatalf("changes %v", changed)
	}
}

// A task set to block itself keeps both lists (Claude Code 2.1.358, live).
func TestBlockItself(t *testing.T) {
	s := New(t.TempDir())
	id, err := s.Create("L", Task{Subject: "a", Description: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Block("L", id, id); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	got := s.Get("L", id)
	if got == nil || len(got.Blocks) != 1 || len(got.BlockedBy) != 1 {
		t.Fatalf("%+v", got)
	}
}
