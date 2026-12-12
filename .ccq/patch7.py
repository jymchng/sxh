def sub(p, old, new, count=1):
    s = open(p).read()
    assert s.count(old) == count, (p, old, s.count(old))
    open(p, 'w').write(s.replace(old, new))


# state: source of a turn
sub('internal/tui/state/types.go', '''	Usage        Usage  `json:"-"`
	Rev          int64  `json:"-"`
}
''', '''	Usage        Usage  `json:"-"`
	Rev          int64  `json:"-"`
}

// SourceUser is the source of a turn the user submitted.
const SourceUser = "user"

// Source is who produced the turn's input (metadata "source"): "user"
// (also when the daemon does not say), or "monitor", "message",
// "schedule", "system", "subagent" for inputs the daemon enqueued itself.
func (t *Turn) Source() string {
	if s := t.Metadata["source"]; s != "" {
		return s
	}
	return SourceUser
}

// FromUser reports a turn whose input the user typed. Only those are the
// user's to see as queued prompts, edit, remove or send now.
func (t *Turn) FromUser() bool { return t.Source() == SourceUser }

// noteSource records the source an event payload carries when the turn
// itself came without metadata.
func (t *Turn) noteSource(src string) {
	if src == "" || t.Metadata["source"] != "" {
		return
	}
	if t.Metadata == nil {
		t.Metadata = map[string]string{}
	}
	t.Metadata["source"] = src
}
''')
sub('internal/tui/state/reduce_turn.go', '''	var p struct {
		TurnID string `json:"turn_id"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	t := s.mergeFetchedTurn(e)
	if t == nil {
		t = s.ensureTurn(p.TurnID, e.At())
	}
	if !IsTerminalTurn(t.Status) {
		t.Status = TurnRunning
	}''', '''	var p struct {
		TurnID string `json:"turn_id"`
		Source string `json:"source"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	t := s.mergeFetchedTurn(e)
	if t == nil {
		t = s.ensureTurn(p.TurnID, e.At())
	}
	t.noteSource(p.Source)
	if !IsTerminalTurn(t.Status) {
		t.Status = TurnRunning
	}''')
sub('internal/tui/state/reduce_turn.go', '''		TurnID   string `json:"turn_id"`
		Position int    `json:"position"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	t := s.mergeFetchedTurn(e)
	if t == nil {
		t = s.ensureTurn(p.TurnID, e.At())
	}
''', '''		TurnID   string `json:"turn_id"`
		Position int    `json:"position"`
		Source   string `json:"source"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	t := s.mergeFetchedTurn(e)
	if t == nil {
		t = s.ensureTurn(p.TurnID, e.At())
	}
	t.noteSource(p.Source)
''')
sub('internal/tui/state/session.go', '''// Approval returns one approval.''', '''// QueuedUserTurns returns the daemon-queued turns the user submitted, by
// queue position. Inputs the daemon enqueued itself (a subagent's
// completion notice, monitor and process notices, wakeups, messages) wait
// in the same queue but are not the user's queued prompts: they are never
// listed, edited, removed or sent now from the composer.
func (s *Session) QueuedUserTurns() []*Turn {
	var out []*Turn
	for _, t := range s.QueuedTurns() {
		if t.FromUser() {
			out = append(out, t)
		}
	}
	return out
}

// Approval returns one approval.''')

# app
p = 'internal/tui/app/queue.go'
s = open(p).read()
assert s.count('m.s.QueuedTurns()') == 3, s.count('m.s.QueuedTurns()')
s = s.replace('m.s.QueuedTurns()', 'm.s.QueuedUserTurns()')
old = '''// queuedCount is the number of prompts waiting (daemon and local).'''
assert old in s
s = s.replace(old, '''// queuedCount is the number of the user's prompts waiting (daemon and
// local). Inputs the daemon queued itself (state.Turn.FromUser) are not
// counted, shown or touched anywhere in this file.''')
open(p, 'w').write(s)
sub('internal/tui/app/cmd_steer.go', 'qs := m.s.QueuedTurns()', 'qs := m.s.QueuedUserTurns()')
sub('internal/tui/app/view.go', '''	for _, t := range m.s.QueuedTurns() {
		queued = append(queued, t.Input)''', '''	for _, t := range m.s.QueuedUserTurns() { // never the daemon's own notices
		queued = append(queued, t.Input)''')
sub('internal/tui/app/host.go', 'if q := len(m.s.QueuedTurns()) + len(m.queue); q > 0 {', 'if q := m.queuedCount(); q > 0 {')
sub('internal/tui/app/composer_setup.go', '''		if it.Type != state.ItemUser {
			continue
		}''', '''		if it.Type != state.ItemUser {
			continue
		}
		if tr := m.s.Turn(it.TurnID); tr != nil && !tr.FromUser() {
			continue // a notice the daemon delivered, not a prompt
		}''')
sub('internal/tui/hub/rows.go', '''		if hasInbound(c.S, t.ID) {
			return nil, true
		}
	}
	return nil, false
}''', '''		if hasInbound(c.S, t.ID) {
			return nil, true
		}
	}
	if !t.FromUser() {
		// Any other input the daemon delivered by itself is never a user
		// prompt: one dim line.
		head, _ := noticeBody(text)
		return []string{bullet(c, theme.Subtle) + c.O.Theme.Render(theme.Subtle, term.TruncateWith(clean(head), c.W-2, c.O.Glyphs.Ellipsis))}, true
	}
	return nil, false
}''')
sub('internal/tui/linear/linear.go', '''		case state.ItemUser:
			p.line("you:", it.Text())''', '''		case state.ItemUser:
			if tr := s.Turn(it.TurnID); tr != nil && !tr.FromUser() {
				p.line("notice:", firstLine(it.Text()))
				break
			}
			p.line("you:", it.Text())''')
