package memory

import (
	"path/filepath"
	"testing"
)

func TestExpandDirectory(t *testing.T) {
	home := "/home/u"
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"~/notes", "/home/u/notes", true},
		{"/var/mem/", "/var/mem", true},
		{"relative/dir", "", false},
		{"~/../etc", "", false},
		{"/a", "", false},
		{"", "", false},
		{"//server/share", "", false},
	} {
		got, ok := ExpandDirectory(c.in, home)
		if ok != c.ok || got != c.want {
			t.Errorf("ExpandDirectory(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestWithProjectRoot(t *testing.T) {
	m := NewManager(t.TempDir())
	s := m.Store("repo")
	dir := filepath.Join(t.TempDir(), "custom")
	c := s.WithProjectRoot(dir)
	if c.Root(ScopeProject) != dir || c.Root(ScopeUser) != s.Root(ScopeUser) || s.Root(ScopeProject) == dir {
		t.Fatalf("roots: %v / %v", c.roots, s.roots)
	}
	if _, _, err := c.Write(ScopeProject, "a.md", "x", WriteCreate); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ScopeProject, "a.md"); err != nil {
		t.Fatal(err)
	}
}
