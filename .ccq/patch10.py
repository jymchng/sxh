p = 'internal/tui/app/compq_test.go'
s = open(p).read()
a = s.index('	rows := strings.Join(f.m.liveArea(80, false), "\\n")\n	for _, want := range []string{f.m.th.Render(theme.Suggestion')
b = s.index('}\n', s.index('t.Fatalf("queue view lacks', a))
b = s.index('}\n', b + 2) + 2
s = s[:a] + '''	rows := strings.Join(f.m.liveArea(80, false), "\\n")
	o := f.m.trOptions()
	sel := transcript.UserPrompt("fix b", 80, o, transcript.UserPromptStyle{Glyph: true, Selected: true, MaxLines: 2})[0]
	other := transcript.UserPrompt("fix a", 80, o, transcript.UserPromptStyle{Dim: true, MaxLines: 2})[0]
	fg := f.m.th.Spec(theme.Suggestion).FG
	if fg == nil || !strings.Contains(sel, f.m.th.Render(theme.Suggestion, f.m.g.Prompt)) {
		t.Fatalf("the selected row is not in the suggestion colour: %q", sel)
	}
	if strings.Contains(other, f.m.g.Prompt) {
		t.Fatalf("an unselected row keeps the pointer: %q", other)
	}
	for _, want := range []string{sel, other} {
		if !strings.Contains(rows, want) {
			t.Fatalf("queue view lacks %q:\\n%q", want, rows)
		}
	}
''' + s[b:]
s = s.replace('''	"github.com/sxh-io/sxh/internal/tui/theme"
)''', '''	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)''', 1)
open(p, 'w').write(s)
