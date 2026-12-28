package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRangeMatch(t *testing.T) {
	cases := []struct {
		r    string
		yes  []string
		no   []string
		fail bool
	}{
		{r: "~2.1.0", yes: []string{"2.1.0", "2.1.9"}, no: []string{"2.2.0", "2.0.9", "2.1.1-beta.1"}},
		{r: "^2.0", yes: []string{"2.0.0", "2.9.1"}, no: []string{"3.0.0", "1.9.9"}},
		{r: "^0.2.3", yes: []string{"0.2.3", "0.2.9"}, no: []string{"0.3.0"}},
		{r: "^0.0.3", yes: []string{"0.0.3"}, no: []string{"0.0.4"}},
		{r: ">=1.4", yes: []string{"1.4.0", "9.0.0"}, no: []string{"1.3.9"}},
		{r: "=2.1.0", yes: []string{"2.1.0"}, no: []string{"2.1.1"}},
		{r: "2.1.0", yes: []string{"2.1.0"}, no: []string{"2.1.1"}},
		{r: "1.x", yes: []string{"1.0.0", "1.9.0"}, no: []string{"2.0.0"}},
		{r: "*", yes: []string{"0.0.1", "5.0.0"}, no: []string{"5.0.0-rc.1"}},
		{r: "1.2.3 - 2.3", yes: []string{"1.2.3", "2.3.9"}, no: []string{"2.4.0", "1.2.2"}},
		{r: ">=1.0.0 <2.0.0 || ^3.1", yes: []string{"1.5.0", "3.2.0"}, no: []string{"2.5.0", "4.0.0"}},
		{r: "^2.0.0-0", yes: []string{"2.0.0-beta.1", "2.0.0", "2.5.0"}, no: []string{"2.1.0-beta.1", "3.0.0"}},
		{r: "<=1.2", yes: []string{"1.2.9"}, no: []string{"1.3.0"}},
		{r: ">1.2", yes: []string{"1.3.0"}, no: []string{"1.2.9"}},
		{r: "~1", yes: []string{"1.9.9"}, no: []string{"2.0.0"}},
		{r: "nope", fail: true},
	}
	for _, c := range cases {
		r, err := ParseRange(c.r)
		if c.fail {
			if err == nil {
				t.Errorf("ParseRange(%q) succeeded", c.r)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseRange(%q): %v", c.r, err)
		}
		for _, v := range c.yes {
			if pv, err := ParseVersion(v); err != nil || !r.Match(pv) {
				t.Errorf("%q should match %s (%v)", c.r, v, err)
			}
		}
		for _, v := range c.no {
			if pv, err := ParseVersion(v); err != nil || r.Match(pv) {
				t.Errorf("%q should not match %s (%v)", c.r, v, err)
			}
		}
	}
	a, _ := ParseRange("~2.1.0")
	b, _ := ParseRange(">=2.1.3")
	var vs []Version
	for _, s := range []string{"2.0.0", "2.1.2", "2.1.5", "2.1.4", "2.2.0"} {
		v, _ := ParseVersion(s)
		vs = append(vs, v)
	}
	if v, ok := Highest(vs, a, b); !ok || v.String() != "2.1.5" {
		t.Fatalf("Highest = %v %v", v, ok)
	}
	c, _ := ParseRange("^3")
	if _, ok := Highest(vs, a, c); ok {
		t.Fatal("conflicting ranges matched")
	}
}

func TestDependencyManifestAndCheck(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal([]byte(`{"name":"deploy-kit","dependencies":["audit-logger",{"name":"secrets-vault","version":"~2.1.0"},"x@other",{"name":"y","marketplace":"m2"}]}`), &m); err != nil {
		t.Fatal(err)
	}
	want := []Dependency{{Name: "audit-logger"}, {Name: "secrets-vault", Version: "~2.1.0"}, {Name: "x", Marketplace: "other"}, {Name: "y", Marketplace: "m2"}}
	if !reflect.DeepEqual(m.Dependencies, want) {
		t.Fatalf("deps = %+v", m.Dependencies)
	}
	if got := m.Dependencies[0].ID("mk"); got != "audit-logger@mk" {
		t.Fatal(got)
	}
	if got := m.Dependencies[2].ID("mk"); got != "x@other" {
		t.Fatal(got)
	}
	avail := map[string]DepState{
		"secrets-vault@mk": {Version: "2.2.0", Enabled: true},
		"x@other":          {Version: "1.0.0", Enabled: false},
	}
	errs := CheckDependencies("deploy-kit@mk", "mk", m.Dependencies, avail)
	var msgs []string
	for _, e := range errs {
		msgs = append(msgs, e.Type+": "+e.Message)
	}
	got := strings.Join(msgs, "\n")
	wantMsgs := "dependency-unsatisfied: Dependency \"audit-logger@mk\" is not installed — run `sxh plugin install audit-logger@mk`, or check that its marketplace is added\n" +
		"dependency-version-unsatisfied: Requires \"secrets-vault@mk\" ~2.1.0, installed 2.2.0\n" +
		"dependency-unsatisfied: Dependency \"x@other\" is disabled\n" +
		"dependency-unsatisfied: Dependency \"y@m2\" is not installed — run `sxh plugin install y@m2`, or check that its marketplace is added"
	if got != wantMsgs {
		t.Fatalf("errors:\n%s\nwant\n%s", got, wantMsgs)
	}
	// A plugin without a marketplace (--plugin-dir) takes its dependency
	// from any marketplace.
	if errs := CheckDependencies("local", "", []Dependency{{Name: "secrets-vault"}}, avail); len(errs) != 0 {
		t.Fatalf("errs = %+v", errs)
	}
}

func TestValidateDependencies(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".claude-plugin", "plugin.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(p, []byte(`{"name":"kit","dependencies":["Bad Name",{"name":"ok","version":"not a range"},"kit"],"experimental":{"evals":"quality/evals"}}`), 0o644)
	r := Validate(dir)
	joined := strings.Join(r.Errors, "\n")
	for _, w := range []string{`dependency "Bad Name" is not a valid plugin name`, `dependency "ok" has an invalid version requirement among: not a range`, `dependency "kit" names the plugin itself`} {
		if !strings.Contains(joined, w) {
			t.Errorf("missing %q in %s", w, joined)
		}
	}
	for _, w := range r.Warnings {
		if strings.Contains(w, "evals") {
			t.Errorf("experimental.evals warned: %s", w)
		}
	}
}

func TestUserPluginsDir(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PLUGIN_CACHE_DIR", "")
	t.Setenv("SXH_PLUGIN_CACHE_DIR", "")
	if got := UserPluginsDir("/u"); got != filepath.Join("/u", "plugins") {
		t.Fatal(got)
	}
	t.Setenv("CLAUDE_CODE_PLUGIN_CACHE_DIR", "/elsewhere/plugins")
	if got := UserPluginsDir("/u"); got != "/elsewhere/plugins" {
		t.Fatal(got)
	}
}
