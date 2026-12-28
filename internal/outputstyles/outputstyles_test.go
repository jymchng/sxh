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
	if got := strings.Join(names(styles), ","); got != "default/builtin,Proactive/builtin,Concise/builtin,Explanatory/builtin,Learning/builtin" {
		t.Fatalf("builtins: %s", got)
	}
	if len(problems) != 0 || problems == nil {
		t.Fatalf("problems: %v", problems)
	}
	for _, s := range styles {
		// Claude Code 2.1.341: default has no description, the others
		// say what the model does.
		if (s.Description == "") != (s.Name == Default) || s.Name != Default && !strings.HasPrefix(s.Description, "The model ") {
			t.Errorf("%s description %q", s.Name, s.Description)
		}
		if !s.KeepCodingInstructions {
			t.Errorf("%s: every built-in keeps the coding instructions", s.Name)
		}
		if (s.Name == Default) != (s.Section() == "") {
			t.Errorf("%s: only default has an empty section", s.Name)
		}
	}
	if s, ok := Get(Dirs{}, "Explanatory"); !ok || !strings.Contains(s.Section(), "# Output Style: Explanatory") || !strings.Contains(s.Section(), "Insight") {
		t.Fatalf("explanatory: %v %q", ok, s.Section())
	}
	if s, ok := Get(Dirs{}, "learning"); !ok || !strings.Contains(s.Prompt, "TODO(human)") {
		t.Fatalf("learning: %v", ok)
	}
	if s, ok := Get(Dirs{}, "proactive"); !ok || !strings.Contains(s.Prompt, "# Proactive Style Active") || !strings.Contains(s.Prompt, "Prefer action over planning") {
		t.Fatalf("proactive: %v", ok)
	}
	if s, ok := Get(Dirs{}, "CONCISE"); !ok || !strings.Contains(s.Prompt, "# Concise Style Active") || !strings.Contains(s.Prompt, "Lead with the result") {
		t.Fatalf("concise: %v", ok)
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
	// Claude Code's order: built-ins, then user, then project styles as
	// read; a shadowing style keeps the place of the one it replaces.
	want := "default/builtin,Proactive/builtin,Concise/builtin,explanatory/project,Learning/builtin,Shared/project,Terse/user,pirate-speak/project"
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
	// A settings file's name finds a project's style as written only
	// (Claude Code 2.1.358, live: TestStyleFiles358).
	if _, ok := Configured(d, "SHARED"); ok {
		t.Fatal("a settings file found a project's style in another case")
	}
	if s, ok := Configured(d, "TERSE"); !ok || s.Name != "Terse" {
		t.Fatalf("the user's style in another case: %v %+v", ok, s)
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

func TestKeepCodingInstructions(t *testing.T) {
	ws := t.TempDir()
	d := Dirs{WorkspaceRoot: ws}
	write(t, filepath.Join(ws, ".sxh", "output-styles", "keeper.md"), "---\nkeep-coding-instructions: true\n---\nKEEP")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "writer.md"), "---\nkeep-coding-instructions: false\n---\nWRITE")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "plain.md"), "PLAIN")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "odd.md"), "---\nkeep-coding-instructions: maybe\n---\nODD")
	for name, want := range map[string]bool{"keeper": true, "writer": false, "plain": false} {
		s, ok := Get(d, name)
		if !ok || s.KeepCodingInstructions != want {
			t.Errorf("%s: ok=%v keep=%v, want %v", name, ok, s.KeepCodingInstructions, want)
		}
	}
	if _, ok := Get(d, "odd"); ok {
		t.Error("a style with an invalid keep-coding-instructions value is selectable")
	}
	_, problems := List(d)
	if len(problems) != 1 || !strings.Contains(problems[0].Message, "keep-coding-instructions") {
		t.Fatalf("problems: %+v", problems)
	}
}

func TestPluginStyles(t *testing.T) {
	ws, pdir := t.TempDir(), t.TempDir()
	write(t, filepath.Join(pdir, "output-styles", "haiku.md"), "---\nname: Haiku\ndescription: Seventeen syllables\nkeep-coding-instructions: true\n---\nAnswer in haiku.")
	write(t, filepath.Join(pdir, "output-styles", "plain.md"), "Plain plugin style.")
	write(t, filepath.Join(pdir, "output-styles", "empty.md"), "---\nname: empty\n---\n")
	write(t, filepath.Join(ws, ".sxh", "output-styles", "haiku.md"), "PROJECT HAIKU")
	d := Dirs{WorkspaceRoot: ws, Plugins: []PluginFile{
		{Plugin: "poet", Path: filepath.Join(pdir, "output-styles", "haiku.md")},
		{Plugin: "poet", Path: filepath.Join(pdir, "output-styles", "plain.md")},
		{Plugin: "poet", Path: filepath.Join(pdir, "output-styles", "empty.md")},
	}}
	styles, problems := List(d)
	got := strings.Join(names(styles), ",")
	// Plugin styles come before the user's and the project's (Claude
	// Code's Moo: plugin, user, project, managed).
	want := "default/builtin,Proactive/builtin,Concise/builtin,Explanatory/builtin,Learning/builtin,poet:Haiku/plugin,poet:plain/plugin,haiku/project"
	if got != want {
		t.Fatalf("styles:\n got %s\nwant %s", got, want)
	}
	if len(problems) != 1 || filepath.Base(problems[0].Path) != "empty.md" {
		t.Fatalf("problems: %+v", problems)
	}
	// A plugin style is namespaced: it never shadows (or is shadowed by)
	// a style of the same short name.
	s, ok := Get(d, "poet:haiku")
	if !ok || s.Plugin != "poet" || s.Source != SourcePlugin || s.Prompt != "Answer in haiku." || !s.KeepCodingInstructions ||
		s.Description != "Seventeen syllables" || !strings.Contains(s.Section(), "# Output Style: poet:Haiku") {
		t.Fatalf("plugin style: %v %+v", ok, s)
	}
	if s, _ := Get(d, "haiku"); s.Prompt != "PROJECT HAIKU" {
		t.Fatalf("project style: %+v", s)
	}
	if s, _ := Get(d, "poet:plain"); s.KeepCodingInstructions {
		t.Fatal("plugin styles do not keep the coding instructions by default")
	}
}

// TestProjectFoldersAndManaged: the project folders are read farthest
// first, so a nearer folder's style wins a name, and the managed
// folder's wins over all (Claude Code 2.1.346, live and Moo).
func TestProjectFoldersAndManaged(t *testing.T) {
	root := t.TempDir()
	far, near, managed := filepath.Join(root, "far"), filepath.Join(root, "near"), filepath.Join(root, "managed")
	write(t, filepath.Join(far, "dup.md"), "---\nname: dup\ndescription: far\n---\nFAR")
	write(t, filepath.Join(far, "up.md"), "---\nname: up\ndescription: up\n---\nUP")
	write(t, filepath.Join(near, "dup.md"), "---\nname: dup\ndescription: near\n---\nNEAR")
	write(t, filepath.Join(near, "own.md"), "---\nname: own\ndescription: own\n---\nOWN")
	write(t, filepath.Join(managed, "own.md"), "---\nname: own\ndescription: managed\n---\nMGD")
	styles, _ := List(Dirs{ProjectDirs: []string{far, near}, ManagedDir: managed})
	var got []string
	for _, s := range styles[len(Builtins()):] {
		got = append(got, s.Name+"/"+s.Source+"/"+s.Description)
	}
	want := "dup/project/near,up/project/up,own/managed/managed"
	if strings.Join(got, ",") != want {
		t.Fatalf("styles:\n got %s\nwant %s", strings.Join(got, ","), want)
	}
}

// TestStyleFiles358: output styles from files as Claude Code 2.1.358
// reads them (live, capture cc-2.1.358/extensions-runtime, case os1).
func TestStyleFiles358(t *testing.T) {
	user, ws := t.TempDir(), t.TempDir()
	put := func(p, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(user, "output-styles/terse.md"), "---\nname: Terse\ndescription: Few words\n---\nTERSE-BODY\n")
	put(filepath.Join(user, "output-styles/clash.md"), "---\nname: Clash\n---\nUSER-CLASH\n")
	put(filepath.Join(user, "output-styles/broken.md"), "---\nname: [unclosed\ndescription: x\n---\nBROKEN-BODY\n")
	put(filepath.Join(user, "output-styles/sub/nested.md"), "---\nname: Nested\n---\nNESTED-BODY\n")
	put(filepath.Join(user, "output-styles/nodesc.md"), "---\nname: No Desc\n---\nNODESC-BODY\n")
	put(filepath.Join(user, "output-styles/notmd.txt"), "NOTMD\n")
	put(filepath.Join(ws, ".sxh/output-styles/proj.md"), "---\nname: Proj\n---\nPROJ-BODY\n")
	put(filepath.Join(ws, ".sxh/output-styles/clash.md"), "---\nname: Clash\n---\nPROJECT-CLASH\n")
	d := Dirs{UserDir: user, WorkspaceRoot: ws}
	for name, want := range map[string]string{
		"Terse": "TERSE-BODY", "terse": "TERSE-BODY", // the user's style in another case
		"Clash": "PROJECT-CLASH", "clash": "", // the project's wins, by its name as written only
		"Proj": "PROJ-BODY", "proj": "",
		"broken": "BROKEN-BODY", // a frontmatter that cannot be read: the file names the style
		"Nested": "NESTED-BODY", "nested": "NESTED-BODY", "sub:nested": "",
		"No Desc": "NODESC-BODY", "nodesc": "",
		"notmd": "", "nosuch": "",
		"explanatory": "built-in",
	} {
		s, ok := Configured(d, name)
		switch {
		case want == "" && ok:
			t.Errorf("%q found: %+v", name, s.Name)
		case want == "built-in":
			if !ok || s.Name != "Explanatory" {
				t.Errorf("%q: %+v, %v", name, s.Name, ok)
			}
		case want != "" && (!ok || s.Prompt != want):
			t.Errorf("%q: prompt %q, found %v", name, s.Prompt, ok)
		}
	}
}
