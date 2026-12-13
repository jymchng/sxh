package envx

import (
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// NET-22: every pair of the table follows the naming rule and resolves
// identically whichever name is asked, with the SXH_ name winning.
func TestAliasTable(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range Aliases {
		for _, n := range []string{a.SXH, a.Claude} {
			if seen[n] {
				t.Errorf("%s appears twice in the alias table", n)
			}
			seen[n] = true
		}
		if want := expectedSXH(a.Claude); want != a.SXH {
			t.Errorf("%s: SXH name %s, the naming rule gives %s", a.Claude, a.SXH, want)
		}
		if a.Kind != Read && a.Kind != Set {
			t.Errorf("%s: kind %q", a.Claude, a.Kind)
		}
		if a.Note == "" {
			t.Errorf("%s: no note", a.Claude)
		}

		// Only the Claude Code name set: both names read it.
		claudeOnly := Aliased(Map(map[string]string{a.Claude: "c"}))
		// Only the SXH_ name set.
		sxhOnly := Aliased(Map(map[string]string{a.SXH: "s"}))
		// Both set: SXH_ wins.
		both := Aliased(Map(map[string]string{a.Claude: "c", a.SXH: "s"}))
		// SXH_ set empty: the Claude Code value is used.
		empty := Aliased(Map(map[string]string{a.Claude: "c", a.SXH: ""}))
		for _, ask := range []string{a.SXH, a.Claude} {
			check(t, ask, claudeOnly, "c")
			check(t, ask, sxhOnly, "s")
			check(t, ask, both, "s")
			check(t, ask, empty, "c")
			if v, ok := Aliased(Map(nil))(ask); ok || v != "" {
				t.Errorf("%s: unset pair reads %q, %v", ask, v, ok)
			}
		}
		if got := Pair(a.Claude, "v"); strings.Join(got, " ") != a.SXH+"=v "+a.Claude+"=v" {
			t.Errorf("Pair(%s) = %v", a.Claude, got)
		}
		if got := Pair(a.SXH, "v"); strings.Join(got, " ") != a.SXH+"=v "+a.Claude+"=v" {
			t.Errorf("Pair(%s) = %v", a.SXH, got)
		}
	}
}

func expectedSXH(claude string) string {
	switch {
	case strings.HasPrefix(claude, "_CLAUDE_CODE_"): // internal switch
		return "SXH_" + strings.TrimPrefix(claude, "_CLAUDE_CODE_")
	case strings.HasPrefix(claude, "CLAUDE_CODE_"):
		return "SXH_" + strings.TrimPrefix(claude, "CLAUDE_CODE_")
	case claude == "CLAUDE_TMPDIR": // SXH_TMPDIR is CLAUDE_CODE_TMPDIR's name
		return "SXH_SANDBOX_TMPDIR"
	case strings.HasPrefix(claude, "CLAUDE_"):
		return "SXH_" + strings.TrimPrefix(claude, "CLAUDE_")
	case strings.HasPrefix(claude, "ANTHROPIC_"):
		return "SXH_" + claude
	case strings.HasPrefix(claude, "DISABLE_"), claude == "IS_SANDBOX", claude == "IS_DEMO", claude == "MAX_THINKING_TOKENS": // Claude Code's unprefixed switches (DISABLE_COMPACT, IS_SANDBOX)
		return "SXH_" + claude
	}
	return "?"
}

func check(t *testing.T, name string, src Source, want string) {
	t.Helper()
	if v, ok := src(name); !ok || v != want {
		t.Errorf("%s = %q, %v; want %q", name, v, ok, want)
	}
}

// NET-22: the process environment is read through the table.
func TestLookupProcessEnv(t *testing.T) {
	t.Setenv("CLAUDE_CODE_MAX_RETRIES", "3")
	if Get("SXH_MAX_RETRIES") != "3" || Get("CLAUDE_CODE_MAX_RETRIES") != "3" {
		t.Fatal("Claude Code name not read under both names")
	}
	t.Setenv("SXH_MAX_RETRIES", "5")
	if Get("CLAUDE_CODE_MAX_RETRIES") != "5" {
		t.Fatal("SXH_ name does not win")
	}
	t.Setenv("SXH_ENVX_UNALIASED", "u")
	if Get("SXH_ENVX_UNALIASED") != "u" {
		t.Fatal("unaliased name not read")
	}
}

// NET-23: a pair resolves layer by layer: a higher layer that sets the
// Claude Code name overrides a lower layer's SXH_ name.
func TestLayered(t *testing.T) {
	process := Map(map[string]string{"SXH_MAX_RETRIES": "1", "HTTPS_PROXY": "http://p0"})
	project := Map(map[string]string{"CLAUDE_CODE_MAX_RETRIES": "7", "HTTPS_PROXY": ""})
	l := Layered(project, nil, process)
	check(t, "SXH_MAX_RETRIES", l, "7")
	check(t, "CLAUDE_CODE_MAX_RETRIES", l, "7")
	// An empty value set by a higher layer overrides (a project can
	// clear the proxy).
	check(t, "HTTPS_PROXY", l, "")
	if _, ok := l("NOT_SET_ANYWHERE"); ok {
		t.Fatal("unset name reported set")
	}
	// Aliased over Layered changes nothing.
	check(t, "SXH_MAX_RETRIES", Aliased(l), "7")
}

var nameTables = map[string]bool{
	"../../internal/settings/env_names.go":     true,
	"../../internal/settings/env.go":           true,
	"../../internal/settings/schema_table.go":  true,
	"../../internal/settings/status.go":        true,
	"../../internal/hooks/credential_names.go": true,
	"../../internal/envx/scrub_names.go":       true,
}

var claudeName = regexp.MustCompile(`\b(?:CLAUDE_[A-Z0-9_]*[A-Z0-9]|ANTHROPIC_[A-Z0-9_]*[A-Z0-9]|CLAUDECODE)\b`)

// NET-22: every Claude Code variable name in a string literal of the
// production source (internal, cmd, pkg) has an entry in the table, so a
// new one cannot be read or set without its SXH_ equivalent.
func TestSourceNamesHaveAliases(t *testing.T) {
	root := filepath.Join("..", "..")
	missing := map[string][]string{}
	for _, dir := range []string{"internal", "cmd", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			// Tables of Claude Code's names as data (the variables project
			// files may not set, schema texts, key notes): not reads.
			if nameTables[filepath.ToSlash(path)] {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, lit := range stringLiterals(src) {
				for _, n := range claudeName.FindAllString(lit, -1) {
					if _, ok := Counterparts[n]; ok {
						continue // not an alias: sxh has its own variable
					}
					if _, ok := Find(n); !ok {
						rel, _ := filepath.Rel(root, path)
						missing[n] = append(missing[n], rel)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(missing) > 0 {
		names := make([]string, 0, len(missing))
		for n := range missing {
			names = append(names, n+" ("+strings.Join(missing[n], ", ")+")")
		}
		sort.Strings(names)
		t.Fatalf("Claude Code variables without an SXH_ alias in envx.Aliases:\n  %s", strings.Join(names, "\n  "))
	}
}

// The scan must see the names in use (guards against a scan that
// silently finds nothing).
func TestSourceScanFindsKnownNames(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "netx", "settings.go"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, lit := range stringLiterals(src) {
		if claudeName.MatchString(lit) {
			found = true
		}
	}
	if !found {
		t.Fatal("the scan finds no Claude Code name in internal/netx/settings.go")
	}
}

func stringLiterals(src []byte) []string {
	var s scanner.Scanner
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	s.Init(file, src, nil, 0)
	var out []string
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return out
		}
		if tok == token.STRING {
			if v, err := strconv.Unquote(lit); err == nil {
				out = append(out, v)
			} else {
				out = append(out, lit)
			}
		}
	}
}

// docs/daemon-settings.md lists every pair.
func TestDocumented(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "daemon-settings.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range Aliases {
		row := "| `" + a.SXH + "` | `" + a.Claude + "` |"
		if !strings.Contains(string(doc), row) {
			t.Errorf("docs/daemon-settings.md has no row %q", row)
		}
	}
	for claude, c := range Counterparts {
		row := "| `" + c.SXH + "` | `" + claude + "` | counterpart |"
		if !strings.Contains(string(doc), row) {
			t.Errorf("docs/daemon-settings.md has no row %q", row)
		}
		if _, ok := Find(claude); ok {
			t.Errorf("%s is both an alias and a counterpart", claude)
		}
		if _, ok := Find(c.SXH); ok {
			t.Errorf("%s is both an alias and a counterpart", c.SXH)
		}
	}
}
