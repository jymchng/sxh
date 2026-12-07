package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHelperKey (CONF-25): the command runs once per time to live, again
// on refresh, and its failures say what went wrong without its output,
// in Claude Code's words.
func TestHelperKey(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	cmd := "echo run >> " + count + "; printf ' key-%s\\n' \"$(wc -l < " + count + " | tr -d ' ')\""
	now := time.Unix(1_800_000_000, 0)
	helperClock = func() time.Time { return now }
	t.Cleanup(func() { helperClock = time.Now })
	p := ProviderConfig{APIKeyHelper: cmd, APIKeyHelperTTL: Duration(time.Minute)}
	ctx := context.Background()
	get := func(refresh bool) string {
		t.Helper()
		k, err := p.HelperKey(ctx, refresh)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	if k := get(false); k != "key-1" {
		t.Fatalf("first key = %q", k)
	}
	if k := get(false); k != "key-1" {
		t.Fatalf("within the time to live = %q", k)
	}
	// After the time to live the kept key is served while one run
	// replaces it in the background.
	now = now.Add(61 * time.Second)
	if k := get(false); k != "key-1" {
		t.Fatalf("stale key = %q, want the kept key while the command runs", k)
	}
	deadline := time.Now().Add(10 * time.Second)
	for get(false) != "key-2" {
		if time.Now().After(deadline) {
			t.Fatal("the background run did not replace the key")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if k := get(true); k != "key-3" {
		t.Fatalf("refresh = %q", k)
	}
	if k, err := (ProviderConfig{}).HelperKey(ctx, false); k != "" || err != nil {
		t.Fatalf("no helper: %q %v", k, err)
	}
	for cmd, want := range map[string]string{
		"echo secret-on-stdout; echo boom >&2; exit 3": "exited 3: boom",
		"true":              "did not return a value",
		"printf 'a\\nb\\n'": "cannot be used as an API key",
	} {
		_, err := ProviderConfig{APIKeyHelper: cmd}.HelperKey(ctx, false)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret-on-stdout") {
			t.Fatalf("%q: err = %v, want %q", cmd, err, want)
		}
	}
	if b, _ := os.ReadFile(count); strings.Count(string(b), "run") != 3 {
		t.Fatalf("command ran %d times, want 3", strings.Count(string(b), "run"))
	}
}
