package server_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/server"
)

// CMD-43: runtime.heapdump writes the daemon's heap profile and its
// diagnostics where the daemon decides, and is advertised as heap_dump.
func TestRuntimeHeapdump(t *testing.T) {
	dir := t.TempDir()
	restore := server.SetHeapdumpDirForTest(func() string { return dir })
	t.Cleanup(restore)
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	caps, err := c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range caps.Features {
		found = found || f == "heap_dump"
	}
	if !found {
		t.Fatalf("heap_dump is not advertised: %v", caps.Features)
	}
	var r struct {
		HeapPath    string         `json:"heap_path"`
		DiagPath    string         `json:"diag_path"`
		Report      string         `json:"report"`
		Diagnostics map[string]any `json:"diagnostics"`
	}
	// The name is a label: it cannot leave the folder.
	if err := c.Do(ctx, "runtime.heapdump", map[string]any{"name": "../ses-1"}, &r); err != nil {
		t.Fatal(err)
	}
	if r.HeapPath != filepath.Join(dir, ".._ses-1-sxh-daemon.heap.pprof") || r.DiagPath != filepath.Join(dir, ".._ses-1-sxh-daemon-diagnostics.json") {
		t.Fatalf("paths %q %q", r.HeapPath, r.DiagPath)
	}
	for _, p := range []string{r.HeapPath, r.DiagPath} {
		if fi, err := os.Stat(p); err != nil || fi.Size() == 0 || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if !strings.HasPrefix(r.Report, "RSS ") || r.Diagnostics["process"] != "sxh-daemon" {
		t.Fatalf("report %q diagnostics %v", r.Report, r.Diagnostics)
	}
}
