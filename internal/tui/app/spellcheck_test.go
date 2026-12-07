package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// CONF-179: spellcheck: the words worth checking skip code, paths,
// identifiers and capitalised words.
func TestSpellWords(t *testing.T) {
	var got []string
	for _, w := range spellWords([]rune("Fix teh parser in `main.go` and ./src/teh.go, see fooBar NASA don't --flag")) {
		got = append(got, w.word)
	}
	if strings.Join(got, ",") != "Fix,teh,parser,in,and,see,don't" {
		t.Fatalf("words %v", got)
	}
}

// CONF-179: spellcheck runs the checker in pipe mode and underlines the
// misspelled words of the draft.
func TestSpellcheckUnderlines(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
echo "@(#) International Ispell Version 3.1.20 (but really Aspell 0.60.8)"
while IFS= read -r line; do
  case "$line" in
    "!") ;;
    "^"*) for w in ${line#^}; do [ "$w" = teh ] && echo "& teh 1 0: the"; done; echo ;;
  esac
done
`
	if err := os.WriteFile(filepath.Join(dir, "aspell"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.prefs = f.m.prefs.With(prefs.Spellcheck, map[string]any{"enabled": true, "color": "magenta"})
	f.typeText("fix teh bug ")
	f.advance(300 * time.Millisecond)
	st := spellUI(f.m)
	defer func() {
		if st.proc != nil {
			st.proc.close()
		}
	}()
	if !st.verdicts["teh"] || st.verdicts["fix"] {
		t.Fatalf("verdicts %v", st.verdicts)
	}
	marks := f.m.spellMarks([]rune(f.m.comp.Value()))
	if len(marks) != 1 || marks[0].Start != 4 || marks[0].End != 7 || marks[0].Spec == nil || !marks[0].Spec.Underline {
		t.Fatalf("marks %+v", marks)
	}
}
