package app

import (
	"reflect"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// The UI loop's mailbox (OWN-121, docs/perf/results/hub-open.md "A key
// typed at the first frame"): work done, not wall time (PERF-GUARD-03's
// share of the start). teaSim stands for Bubble Tea: one queue, first
// in first out, a command per goroutine, a View after every Update.
type teaSim struct {
	t *testing.T
	u *uiLoop

	mu   sync.Mutex
	line []tea.Msg
	busy int // commands still running
}

func newTeaSim(t *testing.T, m *Model) *teaSim {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	s := &teaSim{t: t, u: newUILoop(m, done)}
	s.u.send = s.send
	return s
}

func (s *teaSim) send(msg tea.Msg) {
	s.mu.Lock()
	s.line = append(s.line, msg)
	s.mu.Unlock()
}

// exec runs a command as Bubble Tea does: off the loop, its message to
// the back of the queue; a batch runs its commands side by side, a
// sequence one after the other.
func (s *teaSim) exec(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	s.mu.Lock()
	s.busy++
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.busy--
			s.mu.Unlock()
		}()
		s.deliver(cmd())
	}()
}

func (s *teaSim) deliver(msg tea.Msg) {
	switch msg := msg.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			s.exec(c)
		}
	default:
		if v := reflect.ValueOf(msg); v.Kind() == reflect.Slice && v.Type().Elem() == cmdType {
			for i := 0; i < v.Len(); i++ {
				if c, _ := v.Index(i).Interface().(tea.Cmd); c != nil {
					s.deliver(c())
				}
			}
			return
		}
		s.send(msg)
	}
}

// step handles the message at the head of the queue.
func (s *teaSim) step() bool {
	s.mu.Lock()
	if len(s.line) == 0 {
		s.mu.Unlock()
		return false
	}
	msg := s.line[0]
	s.line = s.line[1:]
	s.mu.Unlock()
	_, cmd := s.u.Update(msg)
	s.exec(cmd)
	s.u.View()
	return true
}

// settle runs the loop until the queue is empty and no command runs.
func (s *teaSim) settle() {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if s.step() {
			continue
		}
		s.mu.Lock()
		idle := s.busy == 0 && len(s.line) == 0
		s.mu.Unlock()
		if idle {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatal("the loop did not settle")
		}
		time.Sleep(time.Millisecond)
	}
}

// mailed waits until n messages wait in the mailbox.
func (s *teaSim) mailed(n int) {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s.u.mu.Lock()
		got := len(s.u.q)
		s.u.mu.Unlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("mailbox holds %d messages, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

func (s *teaSim) queue() []tea.Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tea.Msg(nil), s.line...)
}

// result is a start-up answer: a command whose message applies fn.
func result(fn func(m *Model)) tea.Cmd {
	return async(func() func(*Model) tea.Cmd {
		return func(m *Model) tea.Cmd { fn(m); return nil }
	})
}

// Forty answers wait when a key is typed: the key is handled first, the
// answers are applied in their order by one drain, and no frame is drawn
// between them.
func TestLoopKeyGoesAheadOfQueuedResultsAndTheyShareAFrame(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	s := newTeaSim(t, f.m)
	// The loop's clock stands still: the drain's time budget is the
	// business of TestLoopDrainBudget.
	at := time.Unix(1_800_000_000, 0)
	s.u.now = func() time.Time { return at }
	const n = 40
	f.m.View() // the frame on screen before the answers
	var (
		order        []int
		keyFirst     bool
		framesAt     = map[int]int{}
		drainsAt     = map[int]int{}
		rendersStart = f.m.frame.renders
	)
	for i := 0; i < n; i++ {
		s.exec(s.u.wrap(result(func(m *Model) {
			if len(order) == 0 {
				keyFirst = m.comp.Value() == "x"
			}
			order = append(order, i)
			framesAt[i] = m.frame.renders
			drainsAt[i] = s.u.Stats().Drains
		})))
		s.mailed(i + 1) // in this order
	}
	// One wake-up stands in Bubble Tea's queue for all of them.
	if q := s.queue(); len(q) != 1 || q[0] != (wakeMsg{}) {
		t.Fatalf("queue before the key = %#v, want one wake-up", q)
	}
	if f.m.frame.renders != rendersStart || len(order) != 0 {
		t.Fatal("answers were applied before the loop ran")
	}
	s.send(tea.KeyPressMsg{Code: 'x', Text: "x"})
	s.settle()

	if !keyFirst {
		t.Fatal("the queued answers were applied before the key")
	}
	if len(order) != n {
		t.Fatalf("%d answers applied, want %d", len(order), n)
	}
	for i, got := range order {
		if got != i {
			t.Fatalf("answers applied in the order %v", order)
		}
	}
	if framesAt[0] != framesAt[n-1] {
		t.Fatalf("%d frames were drawn between the answers, want 0", framesAt[n-1]-framesAt[0])
	}
	if drainsAt[0] != drainsAt[n-1] {
		t.Fatal("the answers were applied by more than one drain")
	}
	if st := s.u.Stats(); st.Mailed != n || st.Drains != 1 {
		t.Fatalf("stats %+v, want %d answers in 1 drain", st, n)
	}
	// One frame before the answers (the key's), then theirs.
	if got := framesAt[n-1] - rendersStart; got != 1 {
		t.Fatalf("%d frames drawn before the answers were in, want 1 (the key's)", got)
	}
	if got := f.m.frame.renders - framesAt[n-1]; got < 1 {
		t.Fatal("no frame was drawn after the answers")
	}
}

// A message on an idle loop is applied at once; after a drain the next
// one waits for the rest of drainGap, and what arrives meanwhile joins
// it.
func TestLoopPacesDrains(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	s := newTeaSim(t, f.m)
	now := time.Unix(1_800_000_000, 0)
	var (
		mu     sync.Mutex
		sleeps []time.Duration
	)
	s.u.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	s.u.sleep = func(d time.Duration, _ <-chan struct{}) { mu.Lock(); sleeps = append(sleeps, d); mu.Unlock() }
	applied := 0
	one := func() tea.Cmd { return s.u.wrap(result(func(*Model) { applied++ })) }

	s.exec(one())
	s.settle()
	if applied != 1 || len(sleeps) != 0 {
		t.Fatalf("first answer: applied %d, waits %v, want applied at once", applied, sleeps)
	}
	mu.Lock()
	now = now.Add(5 * time.Millisecond)
	mu.Unlock()
	s.exec(one())
	s.settle()
	if applied != 2 || len(sleeps) != 1 || sleeps[0] != drainGap-5*time.Millisecond {
		t.Fatalf("second answer: applied %d, waits %v, want one wait of %v", applied, sleeps, drainGap-5*time.Millisecond)
	}
	mu.Lock()
	now = now.Add(time.Second)
	mu.Unlock()
	s.exec(one())
	s.settle()
	if applied != 3 || len(sleeps) != 1 {
		t.Fatalf("an answer on an idle loop waited: %v", sleeps)
	}
}

// A drain over its budget stops and goes to the back of the queue; the
// order of the answers holds.
func TestLoopDrainBudget(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	s := newTeaSim(t, f.m)
	var (
		mu  sync.Mutex
		now = time.Unix(1_800_000_000, 0)
	)
	// Every reading of the clock is 3 ms later: a drain passes its
	// budget after a few answers.
	s.u.now = func() time.Time { mu.Lock(); defer mu.Unlock(); now = now.Add(3 * time.Millisecond); return now }
	s.u.sleep = func(time.Duration, <-chan struct{}) {}
	var order []int
	const n = 12
	for i := 0; i < n; i++ {
		s.exec(s.u.wrap(result(func(*Model) { order = append(order, i) })))
		s.mailed(i + 1)
	}
	s.settle()
	for i, got := range order {
		if got != i {
			t.Fatalf("order %v", order)
		}
	}
	if st := s.u.Stats(); len(order) != n || st.Drains < 2 || st.Mailed != n {
		t.Fatalf("applied %d, stats %+v: want %d answers in several drains", len(order), st, n)
	}
}

// Bubble Tea's own messages are not mailed, and the commands of a batch
// and of a sequence are wrapped where they are.
func TestLoopLeavesBubbleTeaMessagesAlone(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	s := newTeaSim(t, f.m)
	if _, ok := s.u.wrap(tea.Quit)().(tea.QuitMsg); !ok {
		t.Fatal("tea.Quit did not come back as its own message")
	}
	if msg := s.u.wrap(func() tea.Msg { return tea.WindowSizeMsg{Width: 3} })(); msg != (tea.WindowSizeMsg{Width: 3}) {
		t.Fatalf("a window size came back as %#v", msg)
	}
	for _, msg := range []tea.Msg{tea.KeyPressMsg{}, tea.PasteMsg{}, tea.MouseWheelMsg{}, tea.FocusMsg{}, nil} {
		if mailable(msg) {
			t.Fatalf("%T would wait in the mailbox", msg)
		}
	}
	for _, msg := range []tea.Msg{asyncMsg{}, callMsg{}, daemonlink.EventsMsg{}, &rpcMsg{}} {
		if !mailable(msg) {
			t.Fatalf("%T would not go through the mailbox", msg)
		}
	}

	var order []string
	note := func(name string) tea.Cmd {
		return result(func(*Model) { order = append(order, name) })
	}
	seq := tea.Sequence(note("a"), note("b"), note("c"))
	wrapped := s.u.wrap(seq)()
	if reflect.TypeOf(wrapped) != reflect.TypeOf(seq()) {
		t.Fatalf("a sequence came back as %T", wrapped)
	}
	s.exec(func() tea.Msg { return wrapped })
	s.settle()
	s.exec(s.u.wrap(tea.Batch(note("d"), note("e"))))
	s.settle()
	if len(order) != 5 || order[0] != "a" || order[1] != "b" || order[2] != "c" {
		t.Fatalf("order %v, want a b c then d and e", order)
	}
	if st := s.u.Stats(); st.Mailed != 5 {
		t.Fatalf("stats %+v, want 5 mailed", st)
	}
}

// The terminal's answers to the start-up queries are no input: they are
// applied together, with one frame, and in their order; what the user
// does is never held.
func TestLoopTerminalReportsShareAFrame(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	s := newTeaSim(t, f.m)
	at := time.Unix(1_800_000_000, 0)
	s.u.now = func() time.Time { return at }
	for _, msg := range []tea.Msg{tea.KeyPressMsg{}, tea.KeyReleaseMsg{}, tea.PasteMsg{}, tea.MouseClickMsg{}, tea.MouseWheelMsg{},
		tea.FocusMsg{}, tea.BlurMsg{}, tea.WindowSizeMsg{}, tea.ColorProfileMsg{}, tea.QuitMsg{}, tea.ResumeMsg{}, asyncMsg{}, nil} {
		if report(msg) {
			t.Fatalf("%T would be held in the mailbox", msg)
		}
	}
	f.m.View()
	renders := f.m.frame.renders
	reports := []tea.Msg{tea.EnvMsg{}, tea.TerminalVersionMsg{Name: "term 1"}, tea.BackgroundColorMsg{},
		tea.ModeReportMsg{}, tea.KeyboardEnhancementsMsg{}, tea.RequestBackgroundColor()}
	for _, msg := range reports {
		if !report(msg) {
			t.Fatalf("%T is not held", msg)
		}
		s.send(msg)
	}
	s.settle()
	if st := s.u.Stats(); st.Mailed != len(reports) || st.Drains != 1 || st.Direct != 0 {
		t.Fatalf("stats %+v, want %d reports in 1 drain", st, len(reports))
	}
	if got := f.m.frame.renders - renders; got != 1 {
		t.Fatalf("%d frames for %d reports, want 1", got, len(reports))
	}
}
