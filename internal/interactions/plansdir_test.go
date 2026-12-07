package interactions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/domain"
)

func TestPlansDirIn(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		v    string
		want string
		ok   bool
	}{
		{"docs/plans", filepath.Join(root, "docs", "plans"), true},
		{".", root, true},
		{filepath.Join(root, "p"), filepath.Join(root, "p"), true},
		{"../elsewhere", "", false},
		{"/tmp", "", false},
		{`a\b`, "", false},
		{".claude/skills/plans", "", false},
		{".claude/plans", filepath.Join(root, ".claude", "plans"), true},
		{"escape/plans", "", false},
	} {
		got, ok := PlansDirIn(root, c.v)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("PlansDirIn(%q) = %q, %v; want %q, %v", c.v, got, ok, c.want, c.ok)
		}
	}
}

func TestPlanStoreDirFor(t *testing.T) {
	def, custom := t.TempDir(), filepath.Join(t.TempDir(), "plans")
	p := NewPlanStore(def)
	p.DirFor = func(string) string { return custom }
	sid := domain.PrefixSession + "_0123456789abcdef01234567"
	w, err := p.Write(sid, "# plan")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(w.Path) != custom {
		t.Fatalf("plan written to %s, want in %s", w.Path, custom)
	}
	if _, err := os.Stat(filepath.Join(custom, sid+".md")); err != nil {
		t.Fatal(err)
	}
}
