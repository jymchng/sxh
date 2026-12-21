package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// Claude Code 2.1.353 (D353-73, captures/cc-2.1.353/links-cjk): a URL
// that ends with a port stops at the port when CJK text follows it; a
// path or a query keeps the text that follows.
func TestLinkBeforeCJKText(t *testing.T) {
	cellOf := func(line, sub string) int {
		i := strings.Index(line, sub)
		if i < 0 {
			t.Fatalf("%q not in %q", sub, line)
		}
		return ansi.StringWidth(line[:i])
	}
	for _, c := range []struct{ line, at, want string }{
		{"開発サーバーはhttp://localhost:3000で起動します。", "localhost", "http://localhost:3000"},
		{"See http://localhost:3000を開く and more", "localhost", "http://localhost:3000"},
		{"See http://localhost:3000を開く and more", "3000", "http://localhost:3000"},
		{"and http://127.0.0.1:5173，然后 and", "127", "http://127.0.0.1:5173"},
		{"and http://[::1]:5173，然后 and", "::1", "http://[::1]:5173"},
		// The text after the port holds no link.
		{"See http://localhost:3000を開く and more", "開", ""},
		{"開発サーバーはhttp://localhost:3000で起動します。", "開発", ""},
		// A path or a query: the text is part of the link, as in Claude Code.
		{"and https://example.com/docsです and", "example", "https://example.com/docs%E3%81%A7%E3%81%99"},
		{"and http://localhost:8080/path한국어 and", "8080", "http://localhost:8080/path%ED%95%9C%EA%B5%AD%EC%96%B4"},
		{"and https://example.com/a?b=c。次", "example", "https://example.com/a?b=c。次"},
		// Plain ASCII after a port is unchanged.
		{"open (http://localhost:3000). now", "localhost", "http://localhost:3000"},
		{"open http://localhost:3000/x now", "localhost", "http://localhost:3000/x"},
	} {
		if got := linkAt(c.line, cellOf(c.line, c.at)); got != c.want {
			t.Errorf("linkAt(%q at %q) = %q, want %q", c.line, c.at, got, c.want)
		}
	}
	// Ctrl+click reads the same token.
	line := "See http://localhost:3000を開く and more"
	if got := tokenAt(line, cellOf(line, "localhost")); got != "http://localhost:3000" {
		t.Errorf("tokenAt = %q", got)
	}
	if got := tokenAt(line, cellOf(line, "開")); got != "" {
		t.Errorf("tokenAt on the text after the port = %q, want none", got)
	}
	if got := tokenAt("see (docs/x.md), ok", 6); got != "docs/x.md" {
		t.Errorf("tokenAt of a path = %q", got)
	}
}
