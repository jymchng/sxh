package chromalex

import (
	"fmt"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2"
	upstream "github.com/alecthomas/chroma/v2/lexers"
)

// PERF-BOOT-09: the registry is not built at package init. (The first
// test of the package: no test built it before.)
func TestRegistryNotBuiltAtInit(t *testing.T) {
	if registry != nil {
		t.Fatal("the registry was built at init")
	}
	if len(pending) == 0 {
		t.Fatal("no lexer of the Go files is pending")
	}
}

// PERF-BOOT-09: the lazy registry equals chroma's own: the same lexers
// in the same order, the same lookups by name, alias and file name, and
// the same tokens for sample code of every lexer.
func TestLazyRegistryMatchesChroma(t *testing.T) {
	ours, theirs := globalRegistry(), upstream.GlobalLexerRegistry
	if len(ours.Lexers) != len(theirs.Lexers) {
		t.Fatalf("%d lexers, chroma has %d", len(ours.Lexers), len(theirs.Lexers))
	}
	for i := range theirs.Lexers {
		if a, b := ours.Lexers[i].Config().Name, theirs.Lexers[i].Config().Name; a != b {
			t.Fatalf("lexer %d: %q, chroma has %q", i, a, b)
		}
	}
	if a, b := strings.Join(Names(true), ","), strings.Join(upstream.Names(true), ","); a != b {
		t.Errorf("names differ")
	}
	name := func(l chroma.Lexer) string {
		if l == nil {
			return "<nil>"
		}
		return l.Config().Name
	}
	// Names and aliases (map lookups) for every lexer; file names (a
	// scan of every lexer's patterns, ~50 ms each) for a sample.
	for _, l := range theirs.Lexers {
		c := l.Config()
		for _, q := range append([]string{c.Name, strings.ToLower(c.Name)}, c.Aliases...) {
			if a, b := name(globalRegistry().Get(q)), name(theirs.Get(q)); a != b {
				t.Errorf("Get(%q) = %s, chroma %s", q, a, b)
			}
		}
	}
	for _, q := range []string{"main.go", "Makefile", "x.tsx", "README.md", "a.yaml", "Dockerfile", "x.py", "x.rs",
		"x.php", "x.erb", "x.svelte", "x.raku", "x.hx", "Caddyfile", "x.sql", "x.zed", "x.el", "x.lisp", "x.rst",
		"x.gmi", "x.mdx", "a.html", "x.sh", "x.c", "x.unknownext"} {
		if a, b := name(Match(q)), name(upstream.Match(q)); a != b {
			t.Errorf("Match(%q) = %s, chroma %s", q, a, b)
		}
		if a, b := name(Get(q)), name(upstream.Get(q)); a != b {
			t.Errorf("Get(%q) = %s, chroma %s", q, a, b)
		}
	}
	samples := []string{
		"package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(`hi`, 42) } // c\n",
		"def f(x):\n    return x * 2  # c\n",
		"SELECT `a`, [b] FROM t WHERE x = 'y';\n",
		"<html><body class=\"a\"><?php echo $x; ?></body></html>\n",
		"# Title\n\n```go\nx := 1\n```\n\n- item\n",
		"definition user {\n  relation viewer: user\n  permission view = viewer\n}\n",
		"@ IN SOA ns1 admin 1 2 3 4 5\n",
		"key: value\nlist:\n  - {{ jinja }}\n",
	}
	// Tokens: every lexer of the Go files (the ones this copy changed
	// how they register) and the common languages of a transcript.
	langs := []string{"go", "python", "bash", "javascript", "typescript", "tsx", "json", "yaml", "toml", "rust",
		"java", "c", "cpp", "ruby", "sql", "mysql", "diff", "dockerfile", "makefile", "markdown", "html", "css",
		"php", "dns", "zed", "erb", "svelte", "http", "rst", "raku", "haxe", "caddyfile", "common-lisp",
		"emacs-lisp", "gemtext", "genshi", "markless", "typoscript", "yaml+jinja", "plaintext"}
	for _, lang := range langs {
		if upstream.Get(lang) == nil {
			t.Errorf("chroma has no lexer %q", lang)
			continue
		}
		for i, src := range samples {
			if a, b := tokens(t, Get(lang), src), tokens(t, upstream.Get(lang), src); a != b {
				t.Errorf("%s, sample %d: tokens differ:\n%s\nchroma:\n%s", lang, i, a, b)
			}
		}
	}
	for i, src := range samples {
		if a, b := name(Analyse(src)), name(upstream.Analyse(src)); a != b {
			t.Errorf("Analyse(sample %d) = %s, chroma %s", i, a, b)
		}
	}
}

func tokens(t *testing.T, l chroma.Lexer, src string) string {
	t.Helper()
	it, err := chroma.Coalesce(l).Tokenise(nil, src)
	if err != nil {
		return "error: " + err.Error()
	}
	var b strings.Builder
	for tok := it(); tok != chroma.EOF; tok = it() {
		fmt.Fprintf(&b, "%s%q ", tok.Type, tok.Value)
	}
	return b.String()
}
