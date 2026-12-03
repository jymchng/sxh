package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolicy(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, PolicyFileName)
	write := func(s string) Policy {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return LoadPolicy(file)
	}

	// No file, no policy.
	if p := LoadPolicy(file); p.Active() {
		t.Fatalf("missing file: %+v", p)
	}
	if p := LoadPolicy(""); p.Active() {
		t.Fatalf("empty path: %+v", p)
	}
	if ok, _ := (Policy{}).Check("anything", "d"); !ok {
		t.Fatal("the zero policy allows everything")
	}

	// An absent allow-list key restricts nothing; the block-list still applies.
	p := write(`{"blockedPlugins":["leaky"]}`)
	if !p.Active() || p.Strict {
		t.Fatalf("block-list only: %+v", p)
	}
	if ok, _ := p.Check("fine", "d"); !ok {
		t.Fatal("block-list only: an unlisted plugin is allowed")
	}
	if ok, reason := p.Check("leaky", "d"); ok || !strings.Contains(reason, "blockedPlugins") || !strings.Contains(reason, file) {
		t.Fatalf("blocked: %v %q", ok, reason)
	}

	// The allow-list: names and name@digest pins; the block-list wins.
	p = write(`{"strictKnownPlugins":["toolkit","deploy@abc123","leaky"],"blockedPlugins":["leaky"]}`)
	if !p.Strict || strings.Join(p.AllowedNames(), ",") != "deploy@abc123,leaky,toolkit" {
		t.Fatalf("allow-list: %+v", p)
	}
	if ok, _ := p.Check("toolkit", "whatever"); !ok {
		t.Fatal("a listed plugin is allowed with any digest")
	}
	if ok, _ := p.Check("deploy", "abc123"); !ok {
		t.Fatal("a pinned plugin is allowed with its digest")
	}
	if ok, reason := p.Check("deploy", "other"); ok || !strings.Contains(reason, "different content digest") || !strings.Contains(reason, file) {
		t.Fatalf("pinned with another digest: %v %q", ok, reason)
	}
	if ok, reason := p.Check("unlisted", "d"); ok || !strings.Contains(reason, "not on the managed allow-list") ||
		!strings.Contains(reason, "strictKnownPlugins") || !strings.Contains(reason, file) {
		t.Fatalf("unlisted: %v %q", ok, reason)
	}
	if ok, _ := p.Check("leaky", "d"); ok {
		t.Fatal("the block-list wins over the allow-list")
	}

	// An empty allow-list locks plugins down.
	p = write(`{"strictKnownPlugins":[]}`)
	if ok, _ := p.Check("toolkit", "d"); ok || !p.Strict {
		t.Fatalf("lockdown: %+v", p)
	}

	// A broken policy file fails closed and says why.
	for _, bad := range []string{`{not json`, `{"strictKnownPlugins":["Bad Name"]}`, `{"blockedPlugins":["../x"]}`} {
		p = write(bad)
		if ok, reason := p.Check("toolkit", "d"); ok || p.Err == "" || !strings.Contains(reason, "cannot be read") {
			t.Fatalf("%s: %v %q %+v", bad, ok, reason, p)
		}
	}
}
