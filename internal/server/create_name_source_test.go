package server_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// session.create {name_source: "user"} (sxh --name) records the name as
// the user's, as a rename does; another value is refused.
func TestSessionCreateNameSource(t *testing.T) {
	d, _ := startWS(t)
	c := d.Client(t)
	ctx := context.Background()
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	var s struct {
		ID       string            `json:"id"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := c.Do(ctx, "session.create", map[string]any{"name": "parser-work", "workspace_path": ws, "name_source": "user"}, &s); err != nil {
		t.Fatal(err)
	}
	if s.Metadata["name_source"] != "user" {
		t.Fatalf("metadata = %v", s.Metadata)
	}
	if err := c.Do(ctx, "session.create", map[string]any{"name": "x", "workspace_path": ws, "name_source": "auto"}, &s); err == nil {
		t.Fatal("name_source auto accepted")
	}
}
