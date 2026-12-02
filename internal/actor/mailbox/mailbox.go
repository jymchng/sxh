// Package mailbox implements the bounded, policy-controlled actor mailbox.
//
// Semantics (normative):
//   - Accepted messages are delivered FIFO (single slice deque under one
//     mutex; there is no reordering anywhere in the enqueue/wait path).
//   - Enqueue is context-aware; the Block policy waits for capacity or
//     context cancellation, the Fail policy returns ErrFull immediately,
//     and the Drop policy discards the incoming message (counted, with an
//     optional hook) and reports success.
//   - Close is deterministic: no new messages are accepted, blocked
//     producers are released with ErrClosed, queued messages remain
//     drainable until the mailbox is empty, and blocked consumers are
//     released. Concurrent senders observe ErrClosed without panics.
//   - No unbounded internal buffering exists anywhere in this package.
//
// Implementation note: a bare buffered channel cannot satisfy "Close
// releases blocked producers" (a send on a closed channel panics, and a
// producer parked on a full channel is only released by a consumer). The
// mailbox therefore uses a mutex + condition-variable deque. Context
// cancellation uses a transient watcher goroutine that broadcasts the
// condition; the watcher lives only as long as the blocked wait itself,
// so no per-message goroutines and no leaks are introduced.
package mailbox

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/actor/message"
)

// ErrFull is returned by the Fail policy when the mailbox is at capacity.
var ErrFull = errors.New("mailbox: full")

// ErrClosed is returned when enqueueing into a closed mailbox, and to
// blocked Block-policy producers when Close releases them.
var ErrClosed = errors.New("mailbox: closed")

// Policy selects the behaviour when the mailbox is full.
type Policy int

const (
	// PolicyBlock applies backpressure to the producer.
	PolicyBlock Policy = iota
	// PolicyFail rejects the message with ErrFull.
	PolicyFail
	// PolicyDrop silently discards the message (ephemeral traffic only).
	PolicyDrop
)

func (p Policy) String() string {
	switch p {
	case PolicyBlock:
		return "block"
	case PolicyFail:
		return "fail"
	case PolicyDrop:
		return "drop"
	default:
		return "unknown"
	}
}

// ParsePolicy converts a configuration string into a Policy.
func ParsePolicy(s string) (Policy, error) {
	switch s {
	case "block":
		return PolicyBlock, nil
	case "fail":
		return PolicyFail, nil
	case "drop":
		return PolicyDrop, nil
	default:
		return PolicyBlock, fmt.Errorf("mailbox: unknown policy %q", s)
	}
}

// Stats is a point-in-time mailbox snapshot.
type Stats struct {
	Capacity int
	Depth    int
	Enqueued int64
	Rejected int64 // failed enqueues (ErrFull / ctx canceled / closed)
	Dropped  int64 // messages discarded under the Drop policy
}

// Mailbox is a bounded FIFO queue for actor messages.
type Mailbox struct {
	mu    sync.Mutex
	space *sync.Cond // broadcast when capacity frees up or on close
	ready *sync.Cond // broadcast when a message arrives or on close

	queue []message.Message
	head  int

	capacity int
	closed   bool

	policy Policy
	onDrop func(message.Message)

	enqueued atomic.Int64
	rejected atomic.Int64
	dropped  atomic.Int64
}

// New creates a mailbox with the given capacity and policy. Capacity is
// forced to at least 1; an onDrop hook may be nil.
func New(capacity int, policy Policy, onDrop func(message.Message)) *Mailbox {
	if capacity < 1 {
		capacity = 1
	}
	m := &Mailbox{
		capacity: capacity,
		policy:   policy,
		onDrop:   onDrop,
	}
	m.space = sync.NewCond(&m.mu)
	m.ready = sync.NewCond(&m.mu)
	return m
}

// waitCond parks the caller on c until a real signal or ctx cancellation.
// It must be called with m.mu held (standard sync.Cond usage: Wait releases
// the lock). The transient watcher goroutine broadcasts the condition when
// ctx fires; it terminates as soon as the wait completes.
func (m *Mailbox) waitCond(ctx context.Context, c *sync.Cond) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	release := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(release) }) }
	defer stop()
	go func() {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			c.Broadcast()
			m.mu.Unlock()
		case <-release:
		}
	}()
	c.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func (m *Mailbox) lenLocked() int { return len(m.queue) - m.head }

func (m *Mailbox) pushLocked(msg message.Message) {
	m.queue = append(m.queue, msg)
}

func (m *Mailbox) popLocked() message.Message {
	msg := m.queue[m.head]
	m.queue[m.head] = nil
	m.head++
	if m.head == len(m.queue) {
		m.queue = m.queue[:0]
		m.head = 0
	} else if m.head > 64 && m.head*2 >= len(m.queue) {
		remaining := copy(m.queue, m.queue[m.head:])
		m.queue = m.queue[:remaining]
		m.head = 0
	}
	return msg
}

// Enqueue submits a message honouring the mailbox policy and ctx. It never
// blocks indefinitely: Block policy callers are released by cancellation or
// by Close (ErrClosed).
func (m *Mailbox) Enqueue(ctx context.Context, msg message.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		m.rejected.Add(1)
		return ErrClosed
	}
	switch m.policy {
	case PolicyFail:
		if m.lenLocked() >= m.capacity {
			m.rejected.Add(1)
			return ErrFull
		}
	case PolicyDrop:
		if m.lenLocked() >= m.capacity {
			m.dropped.Add(1)
			if m.onDrop != nil {
				m.onDrop(msg)
			}
			return nil
		}
	default: // PolicyBlock
		for m.lenLocked() >= m.capacity && !m.closed {
			if err := m.waitCond(ctx, m.space); err != nil {
				m.rejected.Add(1)
				return err
			}
		}
		if m.closed {
			m.rejected.Add(1)
			return ErrClosed
		}
	}
	m.pushLocked(msg)
	m.enqueued.Add(1)
	m.ready.Signal()
	return nil
}

// Dequeue receives the next message. It returns ok=false when the mailbox
// is closed and fully drained, or when ctx is cancelled while waiting.
// After Close, buffered messages keep being delivered until empty.
func (m *Mailbox) Dequeue(ctx context.Context) (message.Message, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for m.lenLocked() == 0 && !m.closed {
		if err := m.waitCond(ctx, m.ready); err != nil {
			return nil, false
		}
	}
	if m.lenLocked() == 0 {
		return nil, false // closed and drained
	}
	msg := m.popLocked()
	m.space.Signal()
	return msg, true
}

// Close rejects further enqueues, releases blocked producers with ErrClosed
// and releases blocked consumers. It is idempotent and safe for concurrent
// use with Enqueue and Dequeue.
func (m *Mailbox) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	m.space.Broadcast()
	m.ready.Broadcast()
}

// Stats returns the current mailbox statistics.
func (m *Mailbox) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Stats{
		Capacity: m.capacity,
		Depth:    m.lenLocked(),
		Enqueued: m.enqueued.Load(),
		Rejected: m.rejected.Load(),
		Dropped:  m.dropped.Load(),
	}
}

// Policy exposes the configured policy.
func (m *Mailbox) Policy() Policy { return m.policy }

// Closed reports whether Close has been called.
func (m *Mailbox) Closed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}
