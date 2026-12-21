package plugincli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/plugins"
)

// copyCase copies testdata/validate353/cases/<name> into a folder with
// no git repository above it (the plugin directory checks look for one)
// and returns the folder that holds the copy.
func copyCase(t *testing.T, name string) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("testdata", "validate353", "cases", name)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		dst := filepath.Join(root, name, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// sxhWords turns Claude Code's words into sxh's where sxh's output
// substitutes them.
func sxhWords(s string) string {
	return strings.ReplaceAll(s, "Claude Code loads plugins with files in bin/", "sxh loads plugins with files in bin/")
}

// Claude Code 2.1.353's `plugin validate` of each case, as captured
// (testdata/validate353/want, made with the 2.1.353 binary; see
// docs/cc-parity/captures/cc-2.1.353/plugin-validate-more/NOTES.md):
// schema errors in its words and order, unknown fields with "did you
// mean" and where they are commonly seen, missing paths, a JSON syntax
// error, the per-file sections, Provides/Runs/Hosts, the plugin
// directory checks with "About these checks", the README advice, a
// folder with no plugin.json, and the verdict and exit status.
func TestPluginValidateMatchesClaudeCode353(t *testing.T) {
	for _, tc := range []string{"prov", "content", "dym", "se8", "se1", "pn", "bj", "nm", "ic9", "icmiss", "good", "kebab", "undecided-profile", "wfl"} {
		t.Run(tc, func(t *testing.T) {
			name, args := tc, []string{"validate"}
			if n, ok := strings.CutSuffix(tc, "-profile"); ok {
				name, args = n, append(args, "--profile", "directory")
			}
			root := copyCase(t, name)
			var out, errb bytes.Buffer
			code := Run(append(args, filepath.Join(root, name)), &out, &errb)
			got := strings.ReplaceAll(out.String()+errb.String(), root, "<CASES>") + fmt.Sprintf("[exit %d]\n", code)
			b, err := os.ReadFile(filepath.Join("testdata", "validate353", "want", tc+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			if want := sxhWords(string(b)); got != want {
				t.Errorf("output differs from Claude Code's.\n--- got\n%s\n--- want\n%s", got, want)
			}
		})
	}
}

// The --json report has Claude Code's shape and values.
func TestPluginValidateJSONMatchesClaudeCode353(t *testing.T) {
	for _, name := range []string{"prov", "content", "nm", "dym", "se8", "good", "wfl"} {
		t.Run(name, func(t *testing.T) {
			root := copyCase(t, name)
			var out, errb bytes.Buffer
			Run([]string{"validate", "--json", filepath.Join(root, name)}, &out, &errb)
			var got, want any
			if err := json.Unmarshal([]byte(strings.ReplaceAll(out.String(), root, "<CASES>")), &got); err != nil {
				t.Fatalf("%v\n%s%s", err, out.String(), errb.String())
			}
			b, err := os.ReadFile(filepath.Join("testdata", "validate353", "want", name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(sxhWords(string(b))), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				g, _ := json.MarshalIndent(got, "", "  ")
				w, _ := json.MarshalIndent(want, "", "  ")
				t.Errorf("--json differs from Claude Code's.\n--- got\n%s\n--- want\n%s", g, w)
			}
		})
	}
}

// `/plugin validate <path>` in a Claude Code 2.1.353 session (tmux
// capture, 120 columns): the report without Provides, Runs and the
// hosts lines, "•" bullets. The screen wraps lines, so words are
// compared.
func TestSessionValidationTextMatchesClaudeCode353(t *testing.T) {
	for _, name := range []string{"se8", "prov"} {
		t.Run(name, func(t *testing.T) {
			root := copyCase(t, name)
			r := plugins.Validate(filepath.Join(root, name))
			got := strings.Fields(strings.ReplaceAll(SessionValidationText(r), root, "<CASES>"))
			b, err := os.ReadFile(filepath.Join("testdata", "validate353", "want", "tui-"+name+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Fields(strings.ReplaceAll(sxhWords(string(b)), "run claude plugin validate", "run sxh plugin validate"))
			want = want[slices.Index(want, "⎿")+1:] // after "❯ /plugin validate <path>"
			if !slices.Equal(got, want) {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, " "), strings.Join(want, " "))
			}
		})
	}
}
