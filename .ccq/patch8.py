p = 'internal/tui/app/golden_test.go'
s = open(p).read()
old = '''	{name: "permission", role: daemonlink.RoleApprover, setup: func(f *fixture) {'''
assert s.count(old) == 1
s = s.replace(old, '''	// One prompt of the user and one notice the daemon queued itself (a
	// finished background subagent): only the prompt is a queued message.
	{name: "queued-notice", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		runningTurn(f)
		f.typeText("also add a docstring")
		f.key("enter")
		queuedNotice(f, "q-notice", 1)
	}},
''' + old)
open(p, 'w').write(s)

p = 'internal/tui/app/compq_test.go'
s = open(p).read()
s += '''
// ---- inputs the daemon queued itself are not the user's queued prompts ----

const subagentNotice = `<task_notification child_session="ses_child1" status="completed" subagent_type="Explore" description="Survey the parser">
This is an automated notice from sxh: the background agent finished.
Result: 3 files inspected.
</task_notification>`

// queuedNotice emits a queued turn the daemon enqueued for a finished
// background subagent (EnqueueInput, source "subagent").
func queuedNotice(f *fixture, id string, pos int) {
	q := f.ev("turn.queued", map[string]any{"turn_id": id, "position": pos, "source": "subagent"})
	q.Turn = &state.Turn{ID: id, SessionID: "ses-1", Input: subagentNotice, Status: state.TurnQueued, CreatedAt: f.clock.Now(),
		Metadata: map[string]string{"source": "subagent", "trigger": "task_notification", "child_session_id": "ses_child1", "status": "completed"}}
	f.emit(q)
}

// A queued system notice alone: no queued preview, no hint, and Up, send
// now and /unqueue leave it alone.
func TestQueuedNoticeIsNotAQueuedPrompt(t *testing.T) {
	for _, selectFlow := range []bool{false, true} {
		link := newScriptLink("turn_queue", "turn_steer")
		link.on("turn.queue.remove", ok(nil))
		link.on("turn.steer", ok(nil))
		f := newFixtureWith(t, fixtureOpts{link: link})
		queueUI(f.m).selectFlow = selectFlow
		queueUI(f.m).enterSends = true
		f.turnStarted("t1", "work")
		queuedNotice(f, "n1", 1)
		scr := f.screen()
		for _, bad := range []string{"task_notification", "automated notice", "Queued", "to send now", "Press up"} {
			if strings.Contains(scr, bad) {
				t.Fatalf("select=%v: a system notice shows as a queued prompt (%q):\\n%s", selectFlow, bad, scr)
			}
		}
		if f.m.comp.Placeholder() != "" || f.m.queuedCount() != 0 || len(f.m.queuedRefs()) != 0 {
			t.Fatalf("select=%v: placeholder %q count %d", selectFlow, f.m.comp.Placeholder(), f.m.queuedCount())
		}
		f.key("up")
		f.key("enter")
		if f.m.comp.Value() != "" || f.m.queueSelIndex() != -1 || removed(link) != "" {
			t.Fatalf("select=%v: Up touched the notice: draft %q removed %q", selectFlow, f.m.comp.Value(), removed(link))
		}
		f.key("alt+s")
		if n := len(link.callsTo("turn.steer")); n != 0 || removed(link) != "" {
			t.Fatalf("select=%v: send now sent the notice (%d steers, removed %q)", selectFlow, n, removed(link))
		}
		f.typeText("/unqueue")
		f.key("enter")
		if removed(link) != "" || !strings.Contains(f.toast(), "nothing is queued") {
			t.Fatalf("select=%v: /unqueue removed the notice: %q toast %q", selectFlow, removed(link), f.toast())
		}
	}
}

// A user prompt and a notice queued together: only the prompt is shown,
// counted, taken back, removed or sent now.
func TestQueuedNoticeBesideUserPrompt(t *testing.T) {
	link := newScriptLink("turn_queue", "turn_steer")
	link.on("turn.queue.remove", ok(nil))
	link.on("turn.steer", func(p map[string]any) (any, error) {
		return map[string]any{"input_id": "inp-1", "outcome": "pending"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	queuedNotice(f, "n1", 1)
	q := f.ev("turn.queued", map[string]any{"turn_id": "q1", "position": 2, "source": "user"})
	q.Turn = &state.Turn{ID: "q1", SessionID: "ses-1", Input: "fix a", Status: state.TurnQueued, CreatedAt: f.clock.Now(), Metadata: map[string]string{"source": "user"}}
	f.emit(q)
	queuedNotice(f, "n2", 3)
	scr := f.screen()
	if !strings.Contains(scr, f.m.g.Prompt+" fix a") || strings.Contains(scr, "task_notification") || strings.Count(scr, "Queued") != 1 {
		t.Fatalf("queued view:\\n%s", scr)
	}
	if f.m.queuedCount() != 1 || f.m.comp.Placeholder() != "Press up to edit queued messages" {
		t.Fatalf("count %d placeholder %q", f.m.queuedCount(), f.m.comp.Placeholder())
	}
	f.key("alt+s")
	calls := link.callsTo("turn.steer")
	if len(calls) != 1 || calls[0].params["input"] != "fix a" || removed(link) != "q1" {
		t.Fatalf("send now: %+v removed %q", calls, removed(link))
	}

	f, link = queueFixture(t, false)
	queuedNotice(f, "n1", 3)
	f.key("up")
	if got := f.m.comp.Value(); got != "fix a\\nfix b" || removed(link) != "q1,q2" {
		t.Fatalf("take-back with a notice queued: %q removed %q", got, removed(link))
	}

	f, link = queueFixture(t, true)
	queuedNotice(f, "n1", 3)
	f.key("up")
	if f.m.queueSelIndex() != 1 || f.m.queuedRefs()[1].id != "q2" {
		t.Fatalf("selection with a notice queued: sel %d", f.m.queueSelIndex())
	}
}

// The source may come with the event payload only (the turn itself was
// not fetched).
func TestQueuedNoticeSourceFromPayload(t *testing.T) {
	f, _ := queueFixture(t, false)
	q := f.ev("turn.queued", map[string]any{"turn_id": "n9", "position": 3, "source": "monitor"})
	q.Turn = &state.Turn{ID: "n9", SessionID: "ses-1", Input: "[monitor mon_1 \\"logs\\"] line", Status: state.TurnQueued, CreatedAt: f.clock.Now()}
	f.emit(q)
	if tr := f.m.s.Turn("n9"); tr == nil || tr.FromUser() || tr.Source() != "monitor" {
		t.Fatalf("source not taken from the payload: %+v", tr)
	}
	if f.m.queuedCount() != 2 || strings.Contains(f.screen(), "[monitor") {
		t.Fatalf("a monitor notice counts as a queued prompt:\\n%s", f.screen())
	}
}

// Once delivered, a notice is never a user prompt in the transcript and
// never enters the prompt history.
func TestDeliveredNoticeIsNotAUserPrompt(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	for i, n := range []struct{ id, source, trigger, text string }{
		{"n1", "subagent", "task_notification", subagentNotice},
		{"n2", "system", "some_future_notice", "[sxh automated notice] something happened\\nmore"},
	} {
		start := f.clock.Now()
		st := f.ev("turn.started", map[string]any{"turn_id": n.id, "source": n.source})
		st.Turn = &state.Turn{ID: n.id, SessionID: "ses-1", Input: n.text, Status: state.TurnRunning, StartedAt: &start, CreatedAt: start,
			Metadata: map[string]string{"source": n.source, "trigger": n.trigger}}
		user := f.ev("message.created", map[string]any{"item_id": "it-" + n.id, "turn_id": n.id, "type": state.ItemUser})
		user.Item = item("it-"+n.id, n.id, state.ItemUser, int64(i+1), map[string]any{"text": n.text})
		f.emit(st, user)
	}
	scr := f.screen()
	for _, bad := range []string{f.m.g.Prompt + " <task_notification", f.m.g.Prompt + " [sxh automated", "<task_notification"} {
		if strings.Contains(scr, bad) {
			t.Fatalf("a delivered notice renders as a user prompt (%q):\\n%s", bad, scr)
		}
	}
	if !strings.Contains(scr, `Agent "Survey the parser" finished`) || !strings.Contains(scr, "[sxh automated notice] something happened") {
		t.Fatalf("notice rows missing:\\n%s", scr)
	}
	for _, e := range f.m.sessionPrompts() {
		if strings.Contains(e.Text, "task_notification") || strings.Contains(e.Text, "automated notice") {
			t.Fatalf("a notice entered the prompt history: %q", e.Text)
		}
	}
}
'''
open(p, 'w').write(s)
