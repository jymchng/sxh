package app

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// The UI loop's mailbox (OWN-121).
//
// Bubble Tea has one queue: a key, the answer of a request and an event
// of the daemon wait in the same line, and each is handled with an
// Update and a View of its own. At start-up about forty answers arrive
// within a few hundred milliseconds of the first frame; a key typed then
// waited behind them, and each answer cost a frame nobody saw (the
// terminal is painted 30 times a second, PaintFPS).
//
// uiLoop sits between Bubble Tea and the Model. What the application
// itself produces (the results of commands, the event stream) goes to a
// mailbox instead of Bubble Tea's queue; what the terminal produces
// (keys, the mouse, pastes, resizes, replies to queries) and Bubble
// Tea's own messages go straight on. The rules:
//
//   - Order: the mailbox is first in, first out, and a sender waits
//     until its message is taken, as it waited in Bubble Tea's queue. So
//     results and events are applied in the order they were produced,
//     and a tea.Sequence still starts its next command after the
//     message of the one before was taken.
//   - One frame: a drain applies every waiting message with the Model's
//     Update, one after the other, and Bubble Tea then draws once.
//   - Pace: after a drain the next one starts no sooner than drainGap
//     later. A message that arrives on an idle loop is applied at once;
//     the ones of a burst are applied together.
//   - The terminal's answers to the start-up queries (its name, its
//     colours, its modes: report) are no input of the user; they wait in
//     the mailbox too, so the ten of them cost one frame.
//   - Keys first: the wake-up for a drain is itself a message in Bubble
//     Tea's queue, and the drain it asks for is sent to the back of that
//     queue again (drainMsg). A key that waited when the wake-up was
//     taken is handled before the mailbox. A drain that takes longer
//     than drainBudget stops and goes to the back of the queue too.
//
// Nothing is delayed before the first frame: the loop starts with the
// program, and the first View is drawn as before.
type uiLoop struct {
	m *Model

	mu    sync.Mutex
	q     []mailItem
	woken bool      // a wake-up or a drain is on its way
	last  time.Time // when the last drain ended

	// send puts a message in Bubble Tea's queue (Program.Send); done
	// closes when the program ends.
	send func(tea.Msg)
	done <-chan struct{}
	// now and sleep are the clock (tests replace them).
	now   func() time.Time
	sleep func(d time.Duration, done <-chan struct{})

	// stats: what the loop did (the start-up guard reads them).
	stats loopStats
}

// loopStats counts the loop's work.
type loopStats struct {
	// Drains is the number of drains that applied something, Mailed
	// the messages they applied, Direct the messages handled straight
	// from Bubble Tea's queue.
	Drains, Mailed, Direct int
}

type mailItem struct {
	msg   tea.Msg
	taken chan struct{}
}

// wakeMsg asks the loop for a drain; drainMsg is the drain, sent to the
// back of Bubble Tea's queue.
type (
	wakeMsg  struct{}
	drainMsg struct{}
)

const (
	// drainGap is the least time between two drains: half a paint
	// frame, so results reach the next paint.
	drainGap = time.Second / (2 * PaintFPS)
	// drainBudget and drainMax bound one drain, so that a key waits no
	// longer than this behind a long mailbox.
	drainBudget = 8 * time.Millisecond
	drainMax    = 256
)

func newUILoop(m *Model, done <-chan struct{}) *uiLoop {
	return &uiLoop{m: m, done: done, now: time.Now, sleep: sleepOrDone}
}

func sleepOrDone(d time.Duration, done <-chan struct{}) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-done:
	}
}

// Init implements tea.Model.
func (u *uiLoop) Init() tea.Cmd { return u.wrap(u.m.Init()) }

// View implements tea.Model.
func (u *uiLoop) View() tea.View { return u.m.View() }

// Update implements tea.Model.
func (u *uiLoop) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case wakeMsg:
		// To the back of the queue: what the terminal sent meanwhile
		// comes first. The Model is not touched, so the View that
		// follows is the cached frame.
		return u, yieldDrain
	case drainMsg:
		return u, u.drain()
	}
	if report(msg) {
		// The terminal's answer to a query: applied with the mailbox,
		// in its order, so a burst of them costs one frame.
		return u, u.hold(msg)
	}
	u.count(0, 1)
	_, cmd := u.m.Update(msg)
	return u, u.wrap(cmd)
}

// hold puts a message the loop itself received in the mailbox; nobody
// waits for it. The command it returns wakes the loop when no wake-up
// is on its way.
func (u *uiLoop) hold(msg tea.Msg) tea.Cmd {
	u.mu.Lock()
	u.q = append(u.q, mailItem{msg: msg})
	wake := !u.woken
	var wait time.Duration
	if wake {
		u.woken = true
		wait = u.last.Add(drainGap).Sub(u.now())
	}
	u.mu.Unlock()
	if !wake {
		return nil
	}
	return func() tea.Msg {
		if wait > 0 {
			u.sleep(wait, u.done)
		}
		return wakeMsg{}
	}
}

func yieldDrain() tea.Msg { return drainMsg{} }

// drain applies the waiting messages in order, within the budget.
func (u *uiLoop) drain() tea.Cmd {
	start := u.now()
	var cmds []tea.Cmd
	n := 0
	for {
		u.mu.Lock()
		if len(u.q) == 0 {
			u.woken = false
			u.last = u.now()
			u.mu.Unlock()
			break
		}
		if n >= drainMax || (n > 0 && u.now().Sub(start) > drainBudget) {
			u.mu.Unlock()
			cmds = append(cmds, yieldDrain)
			break
		}
		it := u.q[0]
		u.q[0] = mailItem{}
		u.q = u.q[1:]
		u.mu.Unlock()
		if it.taken != nil {
			close(it.taken)
		}
		_, cmd := u.m.Update(it.msg)
		if c := u.wrap(cmd); c != nil {
			cmds = append(cmds, c)
		}
		n++
	}
	u.count(n, 0)
	return tea.Batch(cmds...)
}

func (u *uiLoop) count(mailed, direct int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if mailed > 0 {
		u.stats.Drains++
		u.stats.Mailed += mailed
	}
	u.stats.Direct += direct
}

// Stats reports what the loop did so far.
func (u *uiLoop) Stats() loopStats {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.stats
}

// post puts msg in the mailbox and waits until the loop takes it (or the
// program ends). The first message of a batch wakes the loop, after the
// pace of the last drain.
func (u *uiLoop) post(msg tea.Msg) {
	it := mailItem{msg: msg, taken: make(chan struct{})}
	u.mu.Lock()
	u.q = append(u.q, it)
	wake := !u.woken
	var wait time.Duration
	if wake {
		u.woken = true
		wait = u.last.Add(drainGap).Sub(u.now())
	}
	u.mu.Unlock()
	if wake {
		if wait > 0 {
			u.sleep(wait, u.done)
		}
		u.send(wakeMsg{})
	}
	select {
	case <-it.taken:
	case <-u.done:
	}
}

// Send implements daemonlink.Sender for the event stream and the
// program's inbox: the application's messages go through the mailbox.
func (u *uiLoop) Send(msg tea.Msg) {
	if mailable(msg) {
		u.post(msg)
		return
	}
	u.send(msg)
}

// wrap makes the result of cmd go through the mailbox.
func (u *uiLoop) wrap(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		msg := cmd()
		if msg == nil {
			return nil
		}
		if b, ok := msg.(tea.BatchMsg); ok {
			out := make(tea.BatchMsg, len(b))
			for i, c := range b {
				out[i] = u.wrap(c)
			}
			return out
		}
		if seq, ok := u.wrapSequence(msg); ok {
			return seq
		}
		if !mailable(msg) {
			return msg // Bubble Tea's own (quit, clear screen, a query, …)
		}
		u.post(msg)
		return nil
	}
}

var cmdType = reflect.TypeOf(tea.Cmd(nil))

// wrapSequence wraps the commands of a tea.Sequence message, whose type
// Bubble Tea does not export (a slice of commands).
func (u *uiLoop) wrapSequence(msg tea.Msg) (tea.Msg, bool) {
	v := reflect.ValueOf(msg)
	if v.Kind() != reflect.Slice || v.Type().Elem() != cmdType {
		return nil, false
	}
	out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
	for i := 0; i < v.Len(); i++ {
		if c, _ := v.Index(i).Interface().(tea.Cmd); c != nil {
			out.Index(i).Set(reflect.ValueOf(u.wrap(c)))
		}
	}
	return out.Interface(), true
}

// modulePath is where the application's own message types live.
const modulePath = "github.com/sxh-io/sxh/"

// mailable reports a message of the application: Bubble Tea handles its
// own types itself before Update (quit, the window size, the answers to
// its queries, clear screen, exec), and what the terminal sends must not
// wait behind the mailbox.
func mailable(msg tea.Msg) bool {
	t := reflect.TypeOf(msg)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t != nil && strings.HasPrefix(t.PkgPath(), modulePath)
}

// teaPath is Bubble Tea's package.
var teaPath = reflect.TypeOf(tea.KeyPressMsg{}).PkgPath()

// report reports a message of the terminal or of Bubble Tea that is no
// input of the user and that Bubble Tea has already acted on: the
// answers to the start-up queries (the terminal's name, its colours,
// its modes, the keyboard protocol), the environment, and Bubble Tea's
// internal requests, which it also hands to Update. Keys, the mouse,
// pastes, focus, the window size and the colour profile are not: they
// are handled at once.
func report(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.EnvMsg, tea.ModeReportMsg, tea.TerminalVersionMsg, tea.BackgroundColorMsg, tea.ForegroundColorMsg,
		tea.CursorColorMsg, tea.KeyboardEnhancementsMsg, tea.CapabilityMsg, tea.RawMsg:
		return true
	}
	// Bubble Tea's unexported request messages (query the terminal's
	// version, its background colour, …): the Model cannot name them.
	t := reflect.TypeOf(msg)
	if t == nil || t.PkgPath() != teaPath {
		return false
	}
	name := t.Name()
	return name != "" && name[0] >= 'a' && name[0] <= 'z'
}

// programDone closes when ctx ends.
func programDone(ctx context.Context) <-chan struct{} { return ctx.Done() }
