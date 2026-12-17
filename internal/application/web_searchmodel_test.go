package application

import (
	"context"
	"path/filepath"
	"testing"
)

// D349-04 (Claude Code 2.1.349): CLAUDE_CODE_WEB_SEARCH_MODEL chooses
// the model that runs web searches.
func TestEnvWebSearchModel(t *testing.T) {
	s := svcForActors(t)
	var w *WebModule
	for _, m := range s.moduleList() {
		if x, ok := m.(*WebModule); ok {
			w = x
		}
	}
	if w == nil {
		t.Fatal("no web module")
	}
	sess, err := s.SessionCreate(context.Background(), "web", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := w.envSearchModel(sess); got != "" {
		t.Fatalf("unset: %q", got)
	}
	t.Setenv(EnvWebSearchModel, "search-model-x")
	if got := w.envSearchModel(sess); got != "search-model-x" {
		t.Fatalf("set: %q", got)
	}
}
