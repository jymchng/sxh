package application

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/web"
)

func webModuleOf(t *testing.T, s *Services) *WebModule {
	t.Helper()
	for _, m := range s.moduleList() {
		if x, ok := m.(*WebModule); ok {
			return x
		}
	}
	t.Fatal("no web module")
	return nil
}

// The backends described in settings (OWN-087) are chosen by
// web.search.backend; auto keeps Claude Code's way.
func TestSearchBackendSelection(t *testing.T) {
	s := svcForActors(t)
	w := webModuleOf(t, s)
	sess, err := s.SessionCreate(context.Background(), "web", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(string) (string, bool) { return "", false }
	for backend, want := range map[string]string{"searxng": "searxng", "http": "http", "command": "command", "mcp": "mcp", "brave": "brave"} {
		s.cfg.Web.Search = config.WebSearch{Backend: backend, URL: "https://s.example", Command: "true",
			HTTP: &config.WebSearchHTTP{URL: "{url}/?q={query}", Results: "results"},
			MCP:  &config.WebSearchMCP{Server: "srv", Tool: "search"}}
		got := w.searcher(sess, lookup)
		if got == nil || got.Name() != want {
			t.Fatalf("%s: got %v", backend, got)
		}
	}
	s.cfg.Web.Search = config.WebSearch{Backend: "mcp", MCP: &config.WebSearchMCP{Server: "srv", Tool: "search"}}
	if m, ok := w.searcher(sess, lookup).(*web.MCPSearcher); !ok || m.Server != "srv" {
		t.Fatalf("mcp searcher %+v", m)
	}
	s.cfg.Web.Search = config.WebSearch{Backend: "off"}
	if got := w.searcher(sess, lookup); got != nil {
		t.Fatalf("off: %v", got)
	}
}

// The budget refills 100 searches an hour in an interactive session and
// none in another, as Claude Code 2.1.290+; the variable and the setting
// win.
func TestSearchRefillRate(t *testing.T) {
	s := svcForActors(t)
	w := webModuleOf(t, s)
	ctx := context.Background()
	ws := filepath.Join(t.TempDir(), "ws")
	plain, err := s.SessionCreate(ctx, "p", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	inter, err := s.SessionCreateWith(ctx, CreateOptions{Name: "i", WorkspacePath: ws, Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := w.refillRate(plain.ID); got != 0 {
		t.Fatalf("non-interactive: %d", got)
	}
	if got := w.refillRate(inter.ID); got != web.DefaultRefillsPerHour {
		t.Fatalf("interactive: %d", got)
	}
	five := 5
	s.cfg.Web.Search.RefillsPerHour = &five
	if got := w.refillRate(inter.ID); got != 5 {
		t.Fatalf("setting: %d", got)
	}
	t.Setenv("CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR", "7")
	if got := w.refillRate(plain.ID); got != 7 {
		t.Fatalf("Claude Code's variable: %d", got)
	}
	t.Setenv("SXH_WEB_SEARCH_REFILLS_PER_HOUR", "0")
	if got := w.refillRate(inter.ID); got != 0 {
		t.Fatalf("SXH_ wins: %d", got)
	}
}
