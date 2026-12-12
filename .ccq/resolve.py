import re

CONF = re.compile(r'<<<<<<< HEAD\n(.*?)=======\n(.*?)>>>>>>> origin/main\n', re.S)


def resolve(p, fn):
    s = open(p).read()
    s, n = CONF.subn(lambda m: fn(m.group(1), m.group(2)), s)
    assert '<<<<<<<' not in s and n > 0, p
    open(p, 'w').write(s)
    print(p, n)


def sub(p, old, new):
    s = open(p).read()
    assert s.count(old) == 1, (p, old, s.count(old))
    open(p, 'w').write(s.replace(old, new))


# linear: main moved the item switch to items.go
resolve('internal/tui/linear/linear.go', lambda ours, theirs: theirs)
sub('internal/tui/linear/items.go', '''	case state.ItemUser:
		p.line("you:", it.Text())''', '''	case state.ItemUser:
		if tr := s.Turn(it.TurnID); tr != nil && !tr.FromUser() {
			// An input the daemon delivered itself, not the user's.
			p.line("notice:", firstLine(it.Text()))
			break
		}
		p.line("you:", it.Text())''')

# view: main draws queued prompts with transcript.UserPrompt
resolve('internal/tui/app/view.go', lambda ours, theirs: '''			// The pointer is on the first queued prompt, or on the
			// selected one while a selection is active (queue.go).
			st := transcript.UserPromptStyle{Glyph: i == 0 && sel < 0 || i == sel, Dim: i != sel, Selected: i == sel, MaxLines: 2}
			out = append(out, transcript.UserPrompt(q, w, m.trOptions(), st)...)
''')
sub('internal/tui/transcript/items.go', '''	Dim bool
''', '''	Dim bool
	// Selected draws the text and glyph in the suggestion colour (the
	// queued prompt chosen with Up, COMP-36).
	Selected bool
''')
sub('internal/tui/transcript/items.go', '''	prompt := theme.Spec{}
	if th.NoColor {
		prompt.Bold = true
	}
''', '''	prompt := theme.Spec{}
	if th.NoColor {
		prompt.Bold = true
	}
	if st.Selected {
		if fg := th.Spec(theme.Suggestion).FG; fg != nil {
			band.FG, prompt.FG = fg, fg
		}
		band.Bold = th.NoColor
	}
''')


# requirements: abbreviations keep both; counts are regenerated
def req(ours, theirs):
    if 'CK §n' in ours:
        return ours + theirs
    return theirs


resolve('docs/tui/research/requirements.md', req)
