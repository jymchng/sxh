package instructions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedTextFromSettings(t *testing.T) {
	tr := newTree(t)
	managed := filepath.Join(tr.base, "etc", "instructions.md")
	write(t, managed, "managed file")
	write(t, filepath.Join(tr.base, "etc", "rules", "r.md"), "managed rule")
	write(t, filepath.Join(tr.ws, "CLAUDE.md"), "project")
	opts := tr.opts()
	opts.ManagedFile = managed
	opts.ManagedText = "  org policy text \n"
	opts.ExcludeFiles = []string{"**"} // never applies to managed memory
	b := Discover(opts)
	got := loaded(b)
	want := []string{managed, ManagedSettingsPath, filepath.Join(tr.base, "etc", "rules", "r.md")}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("loaded %v, want %v", got, want)
	}
	if b.Files[1].Content != "org policy text" || b.Files[1].Scope != ScopeManaged {
		t.Fatalf("managed text: %+v", b.Files[1])
	}
	r := b.Render()
	if !strings.Contains(r, `path="<managed-settings>" source="organization-managed policy instructions"`) {
		t.Fatalf("render: %s", r)
	}
}

func TestClaudeMdExcludes(t *testing.T) {
	tr := newTree(t)
	proj := filepath.Join(tr.ws, "CLAUDE.md")
	write(t, proj, "project @imported.md")
	write(t, filepath.Join(tr.ws, "imported.md"), "imported")
	local := filepath.Join(tr.ws, "CLAUDE.local.md")
	write(t, local, "local")
	rule := filepath.Join(tr.ws, ".claude", "rules", "x.md")
	write(t, rule, "rule")
	user := filepath.Join(tr.userDir, "AGENTS.md")
	write(t, user, "user")

	cases := []struct {
		name     string
		patterns []string
		gone     []string
	}{
		{"absolute path, imports follow", []string{proj}, []string{proj, filepath.Join(tr.ws, "imported.md")}},
		{"globstar", []string{"**/app/CLAUDE.local.md"}, []string{local}},
		{"rules folder", []string{"**/.claude/rules/**"}, []string{rule}},
		{"user file", []string{filepath.Join(tr.userDir, "*.md")}, []string{user}},
		{"bare name is not a basename match", []string{"CLAUDE.md"}, nil},
		{"star stays in one segment", []string{filepath.Dir(tr.ws) + "/*.md"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opts := tr.opts()
			opts.ExcludeFiles = c.patterns
			got := map[string]bool{}
			for _, p := range loaded(Discover(opts)) {
				got[p] = true
			}
			gone := map[string]bool{}
			for _, p := range c.gone {
				gone[p] = true
			}
			for _, p := range []string{proj, filepath.Join(tr.ws, "imported.md"), local, rule, user} {
				if got[p] == gone[p] {
					t.Errorf("%s: loaded=%v, want %v", p, got[p], !gone[p])
				}
			}
		})
	}
}

func TestClaudeMdExcludesThroughSymlink(t *testing.T) {
	tr := newTree(t)
	write(t, filepath.Join(tr.ws, "CLAUDE.md"), "project")
	link := filepath.Join(tr.base, "link")
	if err := os.Symlink(tr.repo, link); err != nil {
		t.Skip(err)
	}
	opts := tr.opts()
	opts.ExcludeFiles = []string{link + "/pkg/**/CLAUDE.md"}
	if got := loaded(Discover(opts)); len(got) != 0 {
		t.Fatalf("loaded %v, want nothing", got)
	}
}
