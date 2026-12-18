package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// A11Y-04, design §6.3: colour is never the only carrier of state. The
// test greps every ANSI golden (this package's screens and the transcript
// package's) with styles stripped: each tool or group row's state is
// read from its text alone (status words, a result line), and two rows
// whose bullets differ in colour must differ in that text too. A state
// told apart only by colour shows up as one text signature drawn in two
// colours.

// cues are the words that carry a row's state in text.
var cues = []struct {
	name string
	re   *regexp.Regexp
}{
	{"error", regexp.MustCompile(`Error|Exit code|exit code|[Ff]ailed`)},
	{"rejected", regexp.MustCompile(`Not run|[Rr]ejected|[Dd]enied`)},
	{"interrupted", regexp.MustCompile(`Interrupted|[Cc]ancelled`)},
	{"waiting", regexp.MustCompile(`Waiting|waiting`)},
	// "Running… (12s)" under a tool, or a group header in the present
	// tense: "● Reading 1 file…", "● Running make slow · 12s".
	{"running", regexp.MustCompile(`Running…|^● [A-Z][a-z]+ing\b`)},
	{"expired", regexp.MustCompile(`[Ee]xpired|timed out`)},
	{"noresult", regexp.MustCompile(`[Nn]o result`)},
}

// toolRow matches a tool or group header after styles are stripped:
// `● Name(arg)` or `● Read 2 files` / `● Reading 1 file…`.
var toolRow = regexp.MustCompile(`^\s*● (?:[A-Z][A-Za-z0-9_]*\(|(?:Read|Reading|Listed|Listing|Ran|Running|Searched|Searching|Thought|Thinking)\b)`)

// bulletSGR is the SGR sequence right before the row's bullet.
var bulletSGR = regexp.MustCompile(`((?:\x1b\[[0-9;:]*m)+)●`)

type rowCue struct {
	file, row string
	colour    string
}

func goldenANSI(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, pat := range []string{
		filepath.Join("testdata", "golden", "*.ansi.golden"),
		filepath.Join("..", "transcript", "testdata", "golden", "TestGolden", "*-ansi_*.golden"),
	} {
		m, err := filepath.Glob(pat)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 20 {
		t.Fatalf("found only %d ANSI goldens", len(files))
	}
	sort.Strings(files)
	return files
}

// colourOnly reads tool and group rows from ANSI screens (name -> text)
// and returns one complaint per text signature drawn in more than one
// colour, plus the number of rows read.
func colourOnly(screens map[string]string) ([]string, int) {
	bySig := map[string]map[string]rowCue{} // signature -> colour -> example
	rows := 0
	var names []string
	for n := range screens {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		lines := strings.Split(screens[name], "\n")
		for i, l := range lines {
			plain := ansi.Strip(l)
			if !toolRow.MatchString(plain) {
				continue
			}
			m := bulletSGR.FindStringSubmatch(l)
			if m == nil {
				continue // drawn without colour (NO_COLOR)
			}
			// The row's block: the header and its indented lines.
			block := []string{strings.TrimSpace(plain)}
			result := false
			for _, n := range lines[i+1:] {
				p := ansi.Strip(n)
				if strings.TrimSpace(p) == "" || !strings.HasPrefix(p, "  ") || toolRow.MatchString(p) {
					break
				}
				if strings.Contains(p, "⎿") {
					result = true
				}
				block = append(block, strings.TrimSpace(p))
			}
			var sig []string
			for _, c := range cues {
				if c.re.MatchString(block[0]) || c.re.MatchString(strings.Join(block[1:], " ")) {
					sig = append(sig, c.name)
				}
			}
			if result {
				sig = append(sig, "result")
			}
			key := strings.Join(sig, "+")
			if bySig[key] == nil {
				bySig[key] = map[string]rowCue{}
			}
			if _, ok := bySig[key][m[1]]; !ok {
				bySig[key][m[1]] = rowCue{file: name, row: block[0], colour: m[1]}
			}
			rows++
		}
	}
	var out []string
	for sig, cols := range bySig {
		if len(cols) < 2 {
			continue
		}
		var ex []string
		for _, c := range cols {
			ex = append(ex, c.file+": "+c.row+" "+strings.ReplaceAll(c.colour, "\x1b", "ESC"))
		}
		sort.Strings(ex)
		out = append(out, fmt.Sprintf("text signature %q is drawn in %d colours, so colour alone tells the states apart:\n  %s",
			sig, len(cols), strings.Join(ex, "\n  ")))
	}
	sort.Strings(out)
	return out, rows
}

func TestNoColourOnlySignalsInGoldens(t *testing.T) {
	screens := map[string]string{}
	for _, f := range goldenANSI(t) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// The transcript package writes ESC as a literal `\e`.
		screens[filepath.Base(f)] = strings.ReplaceAll(string(b), `\e`, "\x1b")
	}
	bad, rows := colourOnly(screens)
	t.Logf("%d tool and group rows checked in %d ANSI goldens", rows, len(screens))
	if rows < 10 {
		t.Fatalf("only %d tool rows found in the goldens", rows)
	}
	for _, b := range bad {
		t.Error(b)
	}
}

// The check itself catches a state carried by colour alone: the same
// row and result line, green in one screen and red in another.
func TestColourOnlyCheckCatchesColourOnlyState(t *testing.T) {
	ok := "\x1b[38;5;114m●\x1b[m \x1b[1mBash\x1b[m(make)\n  ⎿ \u00a0done\n"
	bad := "\x1b[38;5;211m●\x1b[m \x1b[1mBash\x1b[m(make)\n  ⎿ \u00a0done\n"
	if got, _ := colourOnly(map[string]string{"a": ok, "b": bad}); len(got) != 1 {
		t.Fatalf("colour-only difference not caught: %v", got)
	}
	worded := "\x1b[38;5;211m●\x1b[m \x1b[1mBash\x1b[m(make)\n  ⎿ \u00a0Error: Exit code 2\n"
	if got, _ := colourOnly(map[string]string{"a": ok, "b": worded}); len(got) != 0 {
		t.Fatalf("a worded state was flagged: %v", got)
	}
}
