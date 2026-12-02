package outputstyles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(styles []Style) []string {
	out := []string{}
	for _, s := range styles {
		out = append(out, s.Name+"/"+s.Source)
	}
	return out
}

func TestBuiltins(t *testing.T) {
	styles, problems := List(Dirs{})
	if got := strings.Join(names(styles), ","); got != "default/builtin,explanatory/builtin,learning/builtin" {
		t.Fatalf("builtins: %s", got)
	}
	if len(problems) != 0 || problems == nil {
		t.Fatalf("problems: %v", problems)
	}
	for _, s := range styles {
		if s.Description == "" {
			t.Errorf("%s has no description", s.Name)
		}
		if (s.Name == Default) != (s.Section() == "") {
			t.Errorf("%s: only default has an empty section", s.Name)
		}
	}
	if s, ok := Get(Dirs{}, "Explanatory"); !ok || !strings.Contains(s.Section(), "# Output style: explanatory") || !strings.Contains(s.Section(), "Insight") {
		t.Fatalf("explanatory: %v %q", ok, s.Section())
	}
	if s, ok := Get(Dirs{}, "learning"); !ok || !strings.Contains(s.Prompt, "TODO(human)") {
		t.Fatalf("learning: %v", ok)
	}
	if s, ok := Get(Dirs{}, ""); !ok || s.Name != Default {
		t.Fatalf("empty name is default: %v %+v", ok, s)
	}
	if _, ok := Get(Dirs{}, "nope"); ok {
		t.Fatal("unknown style found")
	}
}

func TestCustomStyles(t *testing.T) {
	ws, user := t.TempDir(), t.TempDir()
	d := Dirs{WorkspaceRoot: ws, UserDir: user}
	write(t, filepath.Join(user, "output-styles", "terse.md"), "---\nname: Terse\ndescription: Short   answers\n  only\n---\n\nAnswer in one sentence.\n")
	write(t, filepath.Join(user, "output-styles", "shared.md"), "---\nname: shared\ndescription: user version\n---\nUSER PROMPT")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "shared.md"), "---\nname: Shared\ndescription: project version\n---\nPROJECT PROMPT")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "pirate-speak.md"), "Talk like a pirate.") // no frontmatter
	write(t, filepath.Join(ws, ".sxh", "output-styles", "explanatory.md"), "---\ndescription: house explanatory\n---\nHOUSE EXPLANATORY")
	// Skipped files, each with a reported problem.
	write(t, filepath.Join(ws, ".sxh", "output-styles", "default.md"), "hijack the default style")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "empty.md"), "---\nname: empty\n---\n")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "bad.md"), "---\nname: \"bad/name\"\n---\nbody")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "big.md"), strings.Repeat("x", MaxPromptBytes+1))
	write(t, filepath.Join(ws, ".sxh", "output-styles", "zdup.md"), "---\nname: pirate speak\n---\nduplicate of pirate-speak")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "binary.md"), "a\x00b")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "notes.txt"), "ignored: not markdown")
	if err := os.Symlink("/etc/passwd", filepath.Join(ws, ".sxh", "output-styles", "link.md")); err != nil {
		t.Fatal(err)
	}

	styles, problems := List(d)
	got := strings.Join(names(styles), ",")
	want := "default/builtin,explanatory/project,learning/builtin,pirate-speak/project,Shared/project,Terse/user"
	if got != want {
		t.Fatalf("styles:\n got %s\nwant %s", got, want)
	}
	if len(problems) != 7 {
		t.Fatalf("problems (%d): %+v", len(problems), problems)
	}
	for _, p := range problems {
		if filepath.Base(p.Path) == "notes.txt" || p.Message == "" {
			t.Errorf("unexpected problem: %+v", p)
		}
	}

	s, ok := Get(d, "terse")
	if !ok || s.Description != "Short answers" || s.Prompt != "Answer in one sentence." || s.Source != SourceUser ||
		s.Path != filepath.Join(user, "output-styles", "terse.md") {
		t.Fatalf("terse: %v %+v", ok, s)
	}
	// Project beats user on a name clash; lookups ignore case and spaces.
	if s, _ := Get(d, "SHARED"); s.Prompt != "PROJECT PROMPT" || s.Description != "project version" {
		t.Fatalf("shared: %+v", s)
	}
	if s, ok := Get(d, "Pirate Speak"); !ok || s.Prompt != "Talk like a pirate." || s.Name != "pirate-speak" {
		t.Fatalf("file-name style: %v %+v", ok, s)
	}
	if s, _ := Get(d, "explanatory"); s.Prompt != "HOUSE EXPLANATORY" || s.Source != SourceProject {
		t.Fatalf("a custom style may replace a built-in: %+v", s)
	}
	if s, _ := Get(d, "default"); s.Prompt != "" || s.Source != SourceBuiltin {
		t.Fatalf("default must stay the built-in: %+v", s)
	}
	for _, name := range []string{"empty", "bad/name", "big", "link", "binary"} {
		if _, ok := Get(d, name); ok {
			t.Errorf("invalid style %q is selectable", name)
		}
	}

	// Styles are read on every lookup: an edit applies at once.
	write(t, filepath.Join(user, "output-styles", "terse.md"), "---\nname: Terse\n---\nUpdated prompt.")
	if s, _ := Get(d, "terse"); s.Prompt != "Updated prompt." {
		t.Fatalf("edit not picked up: %+v", s)
	}
	if err := os.Remove(filepath.Join(user, "output-styles", "terse.md")); err != nil {
		t.Fatal(err)
	}
	if _, ok := Get(d, "terse"); ok {
		t.Fatal("deleted style still found")
	}
}

func TestKey(t *testing.T) {
	if Key("  My Style ") != "my-style" || Key("DEFAULT") != Default {
		t.Fatal("Key")
	}
}
