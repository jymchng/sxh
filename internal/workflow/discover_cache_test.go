package workflow

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// PERF-DMN-05: Discover is answered from its cache while the folders are
// unchanged, and sees a new, edited, replaced or removed workflow at the
// next call, as when it read every file each time.
func TestDiscoverCacheFollowsEdits(t *testing.T) {
	config := t.TempDir()
	ws := t.TempDir()
	user := filepath.Join(config, "workflows")
	proj := filepath.Join(ws, ".claude", "workflows")
	for _, d := range []string{user, proj} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := func(name, desc string) []byte {
		return []byte("export const meta = {name: '" + name + "', description: '" + desc + "'}\nlog('hi')\n")
	}
	write := func(p string, b []byte) {
		t.Helper()
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	descs := func() map[string]string {
		t.Helper()
		got, _ := Discover(config, ws, true, false)
		fresh, _ := discover(config, ws, true, false)
		if len(got) != len(fresh) {
			t.Fatalf("cached %d workflows, fresh %d", len(got), len(fresh))
		}
		out := map[string]string{}
		for i, n := range got {
			if n.Name != fresh[i].Name || n.Script != fresh[i].Script || n.Source != fresh[i].Source {
				t.Fatalf("cached %+v, fresh %+v", n, fresh[i])
			}
			out[n.Name] = n.Description
		}
		return out
	}
	write(filepath.Join(user, "a.js"), script("alpha", "one"))
	if d := descs(); d["alpha"] != "one" {
		t.Fatalf("first: %v", d)
	}
	// Reused: the cache answers (the entry is the same one).
	k := discoverKey{config, ws, true, false}
	discoverCache.mu.Lock()
	e := discoverCache.entries[k]
	discoverCache.mu.Unlock()
	descs()
	discoverCache.mu.Lock()
	same := discoverCache.entries[k] == e
	discoverCache.mu.Unlock()
	if !same {
		t.Fatal("an unchanged folder is read again")
	}
	// Added in the project, overriding.
	write(filepath.Join(proj, "a.js"), script("alpha", "two"))
	if d := descs(); d["alpha"] != "two" {
		t.Fatalf("project override: %v", d)
	}
	// Edited in place, the same size, a later modification time.
	p := filepath.Join(proj, "a.js")
	write(p, script("alpha", "TWO"))
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if d := descs(); d["alpha"] != "TWO" {
		t.Fatalf("edit: %v", d)
	}
	// Replaced by a rename.
	tmp := filepath.Join(ws, "tmp.js")
	write(tmp, script("alpha", "six"))
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	if d := descs(); d["alpha"] != "six" {
		t.Fatalf("rename: %v", d)
	}
	// Removed: the user's copy is back.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if d := descs(); d["alpha"] != "one" {
		t.Fatalf("removed: %v", d)
	}
	// A whole folder removed.
	if err := os.RemoveAll(user); err != nil {
		t.Fatal(err)
	}
	if d := descs(); len(d) != 0 {
		t.Fatalf("no folders: %v", d)
	}
}
