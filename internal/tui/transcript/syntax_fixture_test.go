package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The fixtures under testdata/cc-2.1.358-syntax are what Claude Code
// 2.1.358 drew for a snippet of each language (live, dark theme, 256
// colours; docs/cc-parity/captures/cc-2.1.358/colours/syntax): after
// each source line (S), the colour of every cell in an answer's code
// block (A: K bright blue, B cyan, T dim cyan, G green, S red, F
// yellow, M bright black) and in a written file (D: k 204, s 81, g 148,
// l 141, q 186, p 208, c 246) and in a written file on the light theme
// (L: k 125, b 25, q 18, t 61, c 241); a dot is the text's colour.
//
// different.txt lists the cells sxh still colours otherwise: what the
// chroma lexers do not tell apart. The test fails on a difference that
// is not listed and on a listed one that is gone.

func fenceLetter(sp theme.Spec) byte {
	switch sp.FG {
	case nil:
		return '.'
	case ansi.BrightBlue:
		return 'K'
	case ansi.Cyan:
		if sp.Faint {
			return 'T'
		}
		return 'B'
	case ansi.Green:
		return 'G'
	case ansi.Red:
		return 'S'
	case ansi.Yellow:
		return 'F'
	case ansi.BrightBlack:
		return 'M'
	}
	return '?'
}

func diffLetter(c ansi.Color) byte {
	switch c {
	case nil:
		return '.'
	case ix(204):
		return 'k'
	case ix(81):
		return 's'
	case ix(148):
		return 'g'
	case ix(141):
		return 'l'
	case ix(186):
		return 'q'
	case ix(208):
		return 'p'
	case ix(246):
		return 'c'
	}
	return '?'
}

func lightLetter(c ansi.Color) byte {
	switch c {
	case nil:
		return '.'
	case ix(125):
		return 'k'
	case ix(25):
		return 'b'
	case ix(18):
		return 'q'
	case ix(61):
		return 't'
	case ix(241):
		return 'c'
	}
	return '?'
}

func lettersOf(row []span, f func(span) byte) string {
	var b strings.Builder
	for _, s := range row {
		l := f(s)
		for _, r := range s.text {
			if r == ' ' || r == '\t' {
				b.WriteByte(' ')
			} else {
				b.WriteByte(l)
			}
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func TestSyntaxAsClaudeCode(t *testing.T) {
	th, _ := theme.BuiltinFor("dark", false)
	files, _ := filepath.Glob("testdata/cc-2.1.358-syntax/*.txt")
	var got []string
	langs := 0
	for _, f := range files {
		if filepath.Base(f) == "different.txt" {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(f), ".txt")
		var file, lang string
		var src []string
		wantA, wantD, wantL := map[int]string{}, map[int]string{}, map[int]string{}
		for _, l := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
			switch {
			case strings.HasPrefix(l, "#"):
			case strings.HasPrefix(l, "file "):
				file = l[5:]
			case strings.HasPrefix(l, "lang "):
				lang = l[5:]
			case strings.HasPrefix(l, "S"):
				src = append(src, strings.TrimPrefix(l[1:], " "))
			case strings.HasPrefix(l, "A "):
				wantA[len(src)-1] = l[2:]
			case strings.HasPrefix(l, "D "):
				wantD[len(src)-1] = l[2:]
			case strings.HasPrefix(l, "L "):
				wantL[len(src)-1] = l[2:]
			}
		}
		langs++
		fence := highlight(strings.Join(src, "\n"), lang, th)
		hunk, ok := hunkSpans(src, file, th)
		if !ok {
			t.Errorf("%s: no highlighting of %s", name, file)
			continue
		}
		cmp := func(kind string, i int, want, have string) {
			for len(have) < len(want) {
				have += " "
			}
			for len(want) < len(have) {
				want += " "
			}
			line := []rune(src[i])
			for c := 0; c < len(want) && c < len(line); {
				if want[c] == have[c] {
					c++
					continue
				}
				e := c
				for e < len(want) && e < len(line) && want[e] != have[e] && want[e] == want[c] && have[e] == have[c] {
					e++
				}
				got = append(got, fmt.Sprintf("%s %s %d:%d %q cc=%c sxh=%c", name, kind, i+1, c+1, string(line[c:e]), want[c], have[c]))
				c = e
			}
		}
		for i := range src {
			if w, ok := wantA[i]; ok {
				cmp("A", i, w, lettersOf(fence[i], func(s span) byte { return fenceLetter(scopeSpec(s.scope, th)) }))
			}
			if w, ok := wantD[i]; ok {
				cmp("D", i, w, lettersOf(hunk[i], func(s span) byte { return diffLetter(diffDark.color(s.scope, ' ')) }))
			}
			if w, ok := wantL[i]; ok {
				cmp("L", i, w, lettersOf(hunk[i], func(s span) byte { return lightLetter(diffLight.color(s.scope, ' ')) }))
			}
		}
	}
	if langs < 17 {
		t.Fatalf("only %d language fixtures", langs)
	}
	sort.Strings(got)
	const list = "testdata/cc-2.1.358-syntax/different.txt"
	if *update {
		if err := os.WriteFile(list, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := os.ReadFile(list)
	want := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l != "" {
			want[l] = true
		}
	}
	for _, g := range got {
		if !want[g] {
			t.Errorf("differs from Claude Code: %s", g)
		}
		delete(want, g)
	}
	for w := range want {
		t.Errorf("listed as different, and is not: %s", w)
	}
	per := map[string]int{}
	for _, g := range got {
		per[strings.Fields(g)[0]]++
	}
	t.Logf("%d known differences: %v", len(got), per)
}
