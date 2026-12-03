package statusline

import "time"

// Notices is a notification queue with Claude Code 2.1.335's semantics
// (docs/cc-parity/research/agents-panel-live.md §7): one notice shows at
// a time and the rest wait in a queue. Each notice leaves after its own
// timeout (DefaultNoticeTimeout when it sets none), and the next one
// shows. An immediate notice replaces the one on screen at once (a
// replaced notice that was not immediate waits again at the head of the
// queue); others wait their turn, highest priority first, in arrival
// order. A notice whose key is already shown or queued is dropped unless
// it folds into that one. Invalidates drops listed keys. Pinned notices
// stay until removed and show only while nothing else does.
//
// Views stay pure: they read At(now); the owner arms a frame at
// Deadline(now) so the screen changes when a notice leaves.
type Notices struct {
	cur    *Notice
	until  time.Time // zero while cur waits for a key (Timeout < 0)
	queue  []Notice
	pinned []Notice
}

// DefaultNoticeTimeout is Claude Code's HRo (8 s).
const DefaultNoticeTimeout = 8 * time.Second

// longNotice is Claude Code's gt (1 h): a queued notice this long only
// shows when nothing shorter waits.
const longNotice = time.Hour

// NoticePriority orders the queue (Claude Code's r3t).
type NoticePriority uint8

// Priorities, most urgent first.
const (
	NoticeImmediate NoticePriority = iota
	NoticeHigh
	NoticeMedium
	NoticeLow
)

// Notice is one notification.
type Notice struct {
	Key  string
	Text string
	// Priority defaults to NoticeImmediate (the zero value): feedback on
	// the user's own action, as Claude Code files it.
	Priority NoticePriority
	// Timeout is how long it shows: 0 = DefaultNoticeTimeout, < 0 = until
	// the next key (KeyPressed).
	Timeout time.Duration
	// Fold merges a notice into a shown or queued one with the same key
	// (the shown one restarts its timeout).
	Fold func(old, new Notice) Notice
	// Invalidates lists keys this notice drops from the screen and queue.
	Invalidates []string
	// Pinned notices stay until Remove.
	Pinned bool
	// Tag is free for the owner (for example a colour role).
	Tag int
}

func (n Notice) timeout() time.Duration {
	if n.Timeout == 0 {
		return DefaultNoticeTimeout
	}
	return n.Timeout
}

func (n Notice) long() bool { return n.Priority != NoticeImmediate && n.timeout() >= longNotice }

func (n Notice) invalidates(key string) bool {
	for _, k := range n.Invalidates {
		if k == key {
			return true
		}
	}
	return false
}

// Add files a notice at now.
func (q *Notices) Add(n Notice, now time.Time) {
	q.Advance(now)
	if n.Pinned {
		for _, p := range q.pinned {
			if p.Key == n.Key {
				return
			}
		}
		q.pinned = append(q.pinned, n)
		return
	}
	if n.Priority == NoticeImmediate {
		var head []Notice
		if q.cur != nil && q.cur.Priority != NoticeImmediate && q.cur.Key != n.Key {
			head = []Notice{*q.cur}
		}
		var rest []Notice
		for _, o := range append(head, q.queue...) {
			if o.Priority != NoticeImmediate && !n.invalidates(o.Key) && o.Key != n.Key {
				rest = append(rest, o)
			}
		}
		q.queue = rest
		q.show(n, now)
		return
	}
	if n.Fold != nil {
		if q.cur != nil && q.cur.Key == n.Key {
			q.show(n.Fold(*q.cur, n), now)
			return
		}
		for i := range q.queue {
			if q.queue[i].Key == n.Key {
				q.queue[i] = n.Fold(q.queue[i], n)
				return
			}
		}
	}
	if q.cur != nil && q.cur.Key == n.Key {
		return
	}
	for _, o := range q.queue {
		if o.Key == n.Key {
			return
		}
	}
	if q.cur != nil && n.invalidates(q.cur.Key) {
		q.cur = nil
	}
	var rest []Notice
	for _, o := range q.queue {
		if !n.invalidates(o.Key) {
			rest = append(rest, o)
		}
	}
	q.queue = append(rest, n)
	q.Advance(now)
}

func (q *Notices) show(n Notice, now time.Time) {
	q.cur = &n
	q.until = time.Time{}
	if t := n.timeout(); t > 0 {
		q.until = now.Add(t)
	}
}

// Advance retires the shown notices whose time is up, in order, and
// shows the next ones: a notice that follows an expired one starts when
// that one ended, so the state depends only on the clock.
func (q *Notices) Advance(now time.Time) {
	at := now
	for {
		if q.cur != nil && !q.until.IsZero() && !now.Before(q.until) {
			at = q.until
			q.cur = nil
		}
		if len(q.queue) == 0 {
			return
		}
		i := q.next()
		if q.cur != nil {
			// A long notice gives way to a short one and waits again.
			if !q.cur.long() || q.queue[i].long() {
				return
			}
			q.queue = append([]Notice{*q.cur}, q.queue...)
			i++
		}
		n := q.queue[i]
		q.queue = append(q.queue[:i:i], q.queue[i+1:]...)
		q.show(n, at)
		at = now
	}
}

// At is what Current returns after Advance(now), without changing q
// (for views).
func (q *Notices) At(now time.Time) (Notice, bool) {
	c := *q
	c.queue = append([]Notice(nil), q.queue...)
	c.Advance(now)
	return c.Current()
}

// next picks the queued notice to show (Claude Code's Q): the most
// urgent, first come first served, long ones only when nothing else
// waits.
func (q *Notices) next() int {
	best := -1
	for i, n := range q.queue {
		if n.long() {
			continue
		}
		if best < 0 || n.Priority < q.queue[best].Priority {
			best = i
		}
	}
	if best >= 0 {
		return best
	}
	for i, n := range q.queue {
		if best < 0 || n.Priority < q.queue[best].Priority {
			best = i
		}
	}
	return best
}

// Current is the notice on screen (a pinned one when nothing else
// shows); ok is false when there is none. Call Advance first.
func (q *Notices) Current() (Notice, bool) {
	if q.cur != nil {
		return *q.cur, true
	}
	if len(q.pinned) > 0 {
		return q.pinned[len(q.pinned)-1], true
	}
	return Notice{}, false
}

// Text is the current notice's text ("" when none).
func (q *Notices) Text() string {
	n, _ := q.Current()
	return n.Text
}

// Deadline is when the notice shown at now leaves (zero: none, or it
// waits for a key).
func (q *Notices) Deadline(now time.Time) time.Time {
	c := *q
	c.queue = append([]Notice(nil), q.queue...)
	c.Advance(now)
	if c.cur == nil {
		return time.Time{}
	}
	return c.until
}

// KeyPressed retires a notice that waits for the next key.
func (q *Notices) KeyPressed(now time.Time) {
	if q.cur != nil && q.until.IsZero() {
		q.cur = nil
		q.Advance(now)
	}
}

// Remove drops a notice by key wherever it is.
func (q *Notices) Remove(key string, now time.Time) {
	if q.cur != nil && q.cur.Key == key {
		q.cur = nil
	}
	var rest []Notice
	for _, o := range q.queue {
		if o.Key != key {
			rest = append(rest, o)
		}
	}
	q.queue = rest
	var pins []Notice
	for _, o := range q.pinned {
		if o.Key != key {
			pins = append(pins, o)
		}
	}
	q.pinned = pins
	q.Advance(now)
}

// Filter drops the shown and queued notices keep refuses.
func (q *Notices) Filter(keep func(Notice) bool, now time.Time) {
	if q.cur != nil && !keep(*q.cur) {
		q.cur = nil
	}
	var rest []Notice
	for _, o := range q.queue {
		if keep(o) {
			rest = append(rest, o)
		}
	}
	q.queue = rest
	q.Advance(now)
}

// Clear drops every notice that is shown or queued (pinned ones stay).
func (q *Notices) Clear() { q.cur, q.queue = nil, nil }

// Len counts the shown and queued notices (tests).
func (q *Notices) Len() int {
	n := len(q.queue)
	if q.cur != nil {
		n++
	}
	return n
}
