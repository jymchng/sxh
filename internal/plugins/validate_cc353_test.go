package plugins

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFile353(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Claude Code 2.1.353 (D353-50; captures/cc-2.1.353/plugin-validate):
// a file listed in commands, outputStyles or workflows that does not
// end in the lowercase extension is warned about and never loads; a
// missing path is an error; then come the unknown fields in the file's
// order and the version, description and author warnings.
func TestValidateListedFilesThatNeverLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "o1")
	writeFile353(t, filepath.Join(dir, ".claude-plugin", "plugin.json"),
		`{"zeta":1,"name":"o1","commands":["./x/cmd.txt","./nodir","./d"],"alpha":2,"outputStyles":"./x/style.txt","workflows":["./x/wf.txt","./x/ok.js","./x/up.JS"],"category":"c"}`)
	for _, f := range []string{"x/cmd.txt", "x/style.txt", "x/wf.txt", "x/ok.js", "x/up.JS", "d/keep"} {
		writeFile353(t, filepath.Join(dir, f), "x\n")
	}
	r := Validate(dir)
	wantErrors := []string{"commands[1]: Path not found: ./nodir. The runtime loader will report this as a load failure."}
	if !reflect.DeepEqual(r.Errors, wantErrors) {
		t.Errorf("errors:\n%s\nwant\n%s", strings.Join(r.Errors, "\n"), strings.Join(wantErrors, "\n"))
	}
	want := []string{
		"commands[0]: Entry is ignored; a file listed in commands must end in lowercase .md: ./x/cmd.txt",
		"outputStyles: Entry is ignored; a file listed in outputStyles must end in lowercase .md: ./x/style.txt",
		"workflows[0]: Entry is ignored; a file listed in workflows must end in lowercase .js: ./x/wf.txt",
		"workflows[2]: Entry is ignored; a file listed in workflows must end in lowercase .js: ./x/up.JS",
		"zeta: Unknown field 'zeta'. Claude Code ignores it at load time.",
		"alpha: Unknown field 'alpha'. Claude Code ignores it at load time.",
		"category: Field 'category' belongs in the marketplace entry (marketplace.json), not plugin.json. It's harmless here but unused — Claude Code ignores it at load time.",
		`version: No version specified. Consider adding a version following semver (e.g., "1.0.0")`,
		"description: No description provided. Adding a description helps users understand what your plugin does",
		"author: No author information provided. Consider adding author details for plugin attribution",
	}
	if !reflect.DeepEqual(r.Warnings, want) {
		t.Errorf("warnings:\n%s\nwant\n%s", strings.Join(r.Warnings, "\n"), strings.Join(want, "\n"))
	}
	if n := r.Counts[KindOutputStyle]; n != 0 {
		t.Errorf("the .txt output style loaded: %+v", r.Components)
	}
}

// The loader reads a listed output style file only when it ends in
// lowercase .md; a listed folder is read as before.
func TestLoadListedOutputStyleNeedsLowercaseMd(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "os1")
	writeFile353(t, filepath.Join(dir, "plugin.json"), `{"name":"os1","outputStyles":["./o/a.md","./o/b.Md","./o/c.txt","./styles"]}`)
	for _, f := range []string{"o/a.md", "o/b.Md", "o/c.txt", "styles/d.md", "styles/e.txt"} {
		writeFile353(t, filepath.Join(dir, f), "---\ndescription: s\n---\nbody\n")
	}
	p, err := Load(dir, ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range p.OutputStyles {
		names = append(names, c.Name)
	}
	if want := []string{"os1:a", "os1:d"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("output styles %v, want %v", names, want)
	}
}

// The plugin directory checks sxh has: README (missing, under 40
// words), licence (file or manifest field) and icon.
func TestValidateDirectoryChecks(t *testing.T) {
	codes := func(r Report) []string {
		var out []string
		for _, f := range r.Directory.Findings {
			out = append(out, f.Code)
		}
		return out
	}
	root := t.TempDir()
	bare := filepath.Join(root, "bare")
	writeFile353(t, filepath.Join(bare, ".claude-plugin", "plugin.json"), `{"name":"bare","version":"1.0.0","description":"d","author":{"name":"me"}}`)
	r := Validate(bare)
	if got, want := codes(r), []string{"README_MISSING", "LICENSE_MISSING", "ICON_MISSING"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bare: %v, want %v", got, want)
	}
	if r.Directory.Blocking() != 2 || r.Directory.Warnings() != 1 || !r.Valid || len(r.Warnings) != 0 {
		t.Fatalf("bare: %+v", r)
	}
	if f := r.Directory.Findings[2]; f.File != ".claude-plugin/plugin.json" || f.Field != "icon" || f.Blocking {
		t.Fatalf("icon finding: %+v", f)
	}

	short := filepath.Join(root, "short")
	writeFile353(t, filepath.Join(short, ".claude-plugin", "plugin.json"), `{"name":"short","version":"1.0.0","description":"d","author":{"name":"me"},"license":"MIT"}`)
	writeFile353(t, filepath.Join(short, "README.md"), "short readme\n")
	writeFile353(t, filepath.Join(short, "assets", "icon.png"), "not a picture, whatever it is named\n")
	r = Validate(short)
	if got, want := codes(r), []string{"README_TRIVIAL", "ICON_INVALID"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("short: %v, want %v", got, want)
	}
	if m := r.Directory.Findings[0].Message; m != "README has 2 words; at least 40 are required so the listing has a usable description." {
		t.Fatal(m)
	}

	full := filepath.Join(root, "full")
	writeFile353(t, filepath.Join(full, ".claude-plugin", "plugin.json"), `{"name":"full","version":"1.0.0","description":"d","author":{"name":"me"}}`)
	writeFile353(t, filepath.Join(full, "readme.md"), strings.Repeat("word ", 40))
	writeFile353(t, filepath.Join(full, "LICENSE.txt"), "x\n")
	writeFile353(t, filepath.Join(full, ".claude-plugin", "icon.png"), "\x89PNG\r\n\x1a\n"+strings.Repeat("\x00", 32))
	if got := codes(Validate(full)); len(got) != 0 {
		t.Fatalf("full: %v", got)
	}
}
