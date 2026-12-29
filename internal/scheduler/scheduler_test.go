package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type memStore struct {
	mu     sync.Mutex
	rows   map[string]Schedule
	events []Event
	// conflictOnce makes the next Update fail with ErrConflict after
	// applying hook (a concurrent writer).
	conflictHook func(rows map[string]Schedule)
}

func newMemStore() *memStore { return &memStore{rows: map[string]Schedule{}} }

func (m *memStore) Insert(_ context.Context, s *Schedule, evs ...Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[s.ID] = *s
	m.events = append(m.events, evs...)
	return nil
}

func (m *memStore) Update(_ context.Context, s *Schedule, evs ...Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if hook := m.conflictHook; hook != nil {
		m.conflictHook = nil
		hook(m.rows)
	}
	cur, ok := m.rows[s.ID]
	if !ok {
		return ErrNotFound
	}
	if cur.Version != s.Version {
		return ErrConflict
	}
	s.Version++
	m.rows[s.ID] = *s
	m.events = append(m.events, evs...)
	return nil
}

func (m *memStore) Delete(_ context.Context, s *Schedule, evs ...Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[s.ID]; !ok {
		return ErrNotFound
	}
	delete(m.rows, s.ID)
	m.events = append(m.events, evs...)
	return nil
}

func (m *memStore) Get(_ context.Context, id string) (*Schedule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &s, nil
}

func (m *memStore) List(_ context.Context, sessionID string) ([]*Schedule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Schedule
	for _, s := range m.rows {
		if sessionID == "" || s.SessionID == sessionID {
			s := s
			out = append(out, &s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memStore) Due(ctx context.Context, now time.Time) ([]*Schedule, error) {
	all, _ := m.List(ctx, "")
	var out []*Schedule
	for _, s := range all {
		if s.Ended() {
			continue
		}
		if (s.Enabled && s.NextRunAt != nil && !s.NextRunAt.After(now)) || (s.ExpiresAt != nil && !s.ExpiresAt.After(now)) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memStore) PruneEnded(_ context.Context, cutoff time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, s := range m.rows {
		if s.Ended() && s.EndedAt != nil && s.EndedAt.Before(cutoff) {
			delete(m.rows, id)
			n++
		}
	}
	return n, nil
}

func (m *memStore) eventsOf(typ string) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Event
	for _, e := range m.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

type fired struct {
	session, input, source string
	meta                   map[string]string
	turnID                 string
}

type harness struct {
	t      *testing.T
	svc    *Service
	store  *memStore
	mu     sync.Mutex
	now    time.Time
	fired  []fired
	queued map[string]bool
	enqErr error
	// beforeEnqueue, when set, runs at the start of every Enqueue.
	beforeEnqueue func()
}

func newHarness(t *testing.T, mut func(*Config)) *harness {
	t.Helper()
	h := &harness{t: t, store: newMemStore(), queued: map[string]bool{}, now: time.Date(2026, 12, 2, 10, 0, 30, 0, time.UTC)}
	cfg := Config{}
	if mut != nil {
		mut(&cfg)
	}
	svc, err := New(cfg, Deps{
		Store: h.store,
		Now: func() time.Time {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.now
		},
		Enqueue: func(_ context.Context, sessionID, input, source string, meta map[string]string) (string, error) {
			if h.beforeEnqueue != nil {
				h.beforeEnqueue()
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.enqErr != nil {
				return "", h.enqErr
			}
			id := fmt.Sprintf("trn_%d", len(h.fired)+1)
			h.fired = append(h.fired, fired{sessionID, input, source, meta, id})
			return id, nil
		},
		TurnQueued: func(_ context.Context, turnID string) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.queued[turnID]
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	return h
}

func (h *harness) advance(d time.Duration) int {
	h.mu.Lock()
	h.now = h.now.Add(d)
	h.mu.Unlock()
	return h.svc.Tick(context.Background())
}

func (h *harness) firedCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.fired)
}

func (h *harness) get(id string) *Schedule {
	h.t.Helper()
	s, err := h.svc.Get(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return s
}

func TestIntervalScheduleFires(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	sch, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "  check the deploy  ", IntervalMS: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	if sch.Kind != KindRecurring || !sch.Enabled || sch.CreatedBy != CreatedByUser || sch.Prompt != "check the deploy" {
		t.Fatalf("record: %+v", sch)
	}
	// Default expiry: 30 days.
	if sch.ExpiresAt == nil || sch.ExpiresAt.Sub(sch.CreatedAt) != 30*24*time.Hour {
		t.Fatalf("default expiry: %v", sch.ExpiresAt)
	}
	if sch.NextRunAt == nil || sch.NextRunAt.Sub(sch.CreatedAt) != time.Minute {
		t.Fatalf("first run: %v", sch.NextRunAt)
	}
	if n := h.advance(59 * time.Second); n != 0 {
		t.Fatalf("fired %d before the interval elapsed", n)
	}
	if n := h.advance(time.Second); n != 1 {
		t.Fatalf("fired %d at the due time, want 1", n)
	}
	if n := h.svc.Tick(ctx); n != 0 {
		t.Fatalf("the same due time fired twice (%d)", n)
	}
	f := h.fired[0]
	if f.session != "ses_1" || f.input != "check the deploy" || f.source != SourceSchedule || f.meta[MetaScheduleID] != sch.ID || f.meta[MetaKind] != KindScheduled {
		t.Fatalf("injected input: %+v", f)
	}
	cur := h.get(sch.ID)
	if cur.RunCount != 1 || cur.LastTurnID != "trn_1" || cur.LastRunAt == nil || cur.NextRunAt.Sub(*cur.LastRunAt) != time.Minute {
		t.Fatalf("after first run: %+v", cur)
	}
	ev := h.store.eventsOf(EventFired)
	if len(ev) != 1 || ev[0].Payload["schedule_id"] != sch.ID || ev[0].Payload["turn_id"] != "trn_1" || ev[0].Payload["run_count"] != 1 {
		t.Fatalf("schedule.fired: %v", ev)
	}
	if n := h.advance(time.Minute); n != 1 || h.get(sch.ID).RunCount != 2 {
		t.Fatalf("second run: fired=%d %+v", n, h.get(sch.ID))
	}
	// A long outage is one catch-up run, not one per missed interval.
	if n := h.advance(10 * time.Hour); n != 1 {
		t.Fatalf("catch-up fired %d, want 1", n)
	}
	if n := h.svc.Tick(ctx); n != 0 {
		t.Fatalf("catch-up burst: %d", n)
	}
}

func TestRunNowMaxRunsAndCompletion(t *testing.T) {
	h := newHarness(t, nil)
	sch, err := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 30_000, MaxRuns: 2, RunNow: true})
	if err != nil {
		t.Fatal(err)
	}
	// run_now fires during Create: the result names the turn.
	if h.firedCount() != 1 || sch.RunCount != 1 || sch.LastTurnID != "trn_1" || sch.NextRunAt == nil ||
		!sch.NextRunAt.Equal(h.now.Add(30*time.Second)) {
		t.Fatalf("run_now: fired %d, %+v", h.firedCount(), sch)
	}
	if n := h.svc.Tick(context.Background()); n != 0 {
		t.Fatalf("run_now fired again on the next tick: %d", n)
	}
	if n := h.advance(30 * time.Second); n != 1 {
		t.Fatalf("second run fired %d", n)
	}
	cur := h.get(sch.ID)
	if !cur.Ended() || cur.EndReason != EndCompleted || cur.Enabled || cur.NextRunAt != nil || cur.RunCount != 2 {
		t.Fatalf("after max_runs: %+v", cur)
	}
	if n := h.advance(time.Hour); n != 0 {
		t.Fatalf("an ended schedule fired %d", n)
	}
	ended := h.store.eventsOf(EventEnded)
	if len(ended) != 1 || ended[0].Payload["reason"] != EndCompleted {
		t.Fatalf("schedule.ended: %v", ended)
	}
	// Ended schedules are hidden from the default list and pruned later.
	if l, _ := h.svc.List(context.Background(), "ses_1", false); len(l) != 0 {
		t.Fatalf("live list: %+v", l)
	}
	if l, _ := h.svc.List(context.Background(), "ses_1", true); len(l) != 1 {
		t.Fatalf("full list: %+v", l)
	}
	en := true
	if _, err := h.svc.Update(context.Background(), sch.ID, UpdateSpec{Enabled: &en}); !errors.Is(err, ErrConflict) {
		t.Fatalf("re-enabling an ended schedule: %v", err)
	}
	h.advance(25 * time.Hour)
	if l, _ := h.svc.List(context.Background(), "ses_1", true); len(l) != 0 {
		t.Fatalf("ended schedule not pruned: %+v", l)
	}
}

func TestExpiry(t *testing.T) {
	h := newHarness(t, nil)
	exp := h.now.Add(90 * time.Second)
	sch, err := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000, ExpiresAt: &exp})
	if err != nil {
		t.Fatal(err)
	}
	if n := h.advance(time.Minute); n != 1 {
		t.Fatalf("fired %d before expiry", n)
	}
	if n := h.advance(time.Minute); n != 0 {
		t.Fatalf("fired %d after expiry", n)
	}
	cur := h.get(sch.ID)
	if cur.EndReason != EndExpired || cur.Enabled || cur.RunCount != 1 {
		t.Fatalf("expired record: %+v", cur)
	}
	past := h.now.Add(-time.Second)
	if _, err := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000, ExpiresAt: &past}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expires_at in the past: %v", err)
	}
	// Expiry also ends a paused schedule.
	exp2 := h.now.Add(time.Minute)
	paused, _ := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000, ExpiresAt: &exp2})
	off := false
	if _, err := h.svc.Update(context.Background(), paused.ID, UpdateSpec{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	h.advance(2 * time.Minute)
	if cur := h.get(paused.ID); cur.EndReason != EndExpired {
		t.Fatalf("paused schedule past expiry: %+v", cur)
	}
}

func TestPauseResumeDelete(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	sch, _ := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000})
	off, on := false, true
	got, err := h.svc.Update(ctx, sch.ID, UpdateSpec{Enabled: &off})
	if err != nil || got.Enabled {
		t.Fatalf("pause: %+v %v", got, err)
	}
	if n := h.advance(5 * time.Minute); n != 0 {
		t.Fatalf("a paused schedule fired %d", n)
	}
	got, err = h.svc.Update(ctx, sch.ID, UpdateSpec{Enabled: &on})
	if err != nil || !got.Enabled || got.NextRunAt.Sub(h.now) != time.Minute {
		t.Fatalf("resume computes the next run from now: %+v %v", got, err)
	}
	if n := h.svc.Tick(ctx); n != 0 {
		t.Fatalf("resume must not make up missed runs (%d)", n)
	}
	// No-op updates commit nothing.
	before := len(h.store.eventsOf(EventUpdated))
	if _, err := h.svc.Update(ctx, sch.ID, UpdateSpec{Enabled: &on}); err != nil {
		t.Fatal(err)
	}
	if after := len(h.store.eventsOf(EventUpdated)); after != before || before != 2 {
		t.Fatalf("schedule.updated events: %d -> %d", before, after)
	}
	prompt := "new prompt"
	if got, err := h.svc.Update(ctx, sch.ID, UpdateSpec{Prompt: &prompt}); err != nil || got.Prompt != prompt {
		t.Fatalf("prompt update: %+v %v", got, err)
	}
	if _, err := h.svc.Update(ctx, sch.ID, UpdateSpec{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty update: %v", err)
	}
	if _, err := h.svc.Delete(ctx, sch.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Get(ctx, sch.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if _, err := h.svc.Delete(ctx, sch.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if n := h.advance(time.Hour); n != 0 || len(h.store.eventsOf(EventDeleted)) != 1 {
		t.Fatalf("a deleted schedule fired %d", n)
	}
}

func TestCronSchedule(t *testing.T) {
	h := newHarness(t, nil)
	sch, err := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", Cron: " */5  * * * * "})
	if err != nil {
		t.Fatal(err)
	}
	if sch.Cron != "*/5 * * * *" {
		t.Fatalf("cron not normalized: %q", sch.Cron)
	}
	// Created at 10:00:30 -> first run at the next 5-minute boundary.
	if want := time.Date(2026, 12, 2, 10, 5, 0, 0, time.UTC); !sch.NextRunAt.Equal(want) {
		t.Fatalf("next run = %s, want %s", sch.NextRunAt, want)
	}
	if n := h.advance(4*time.Minute + 29*time.Second); n != 0 {
		t.Fatalf("fired early: %d", n)
	}
	if n := h.advance(time.Second); n != 1 {
		t.Fatalf("fired %d at the boundary", n)
	}
	if want := time.Date(2026, 12, 2, 10, 10, 0, 0, time.UTC); !h.get(sch.ID).NextRunAt.Equal(want) {
		t.Fatalf("next run after firing = %s", h.get(sch.ID).NextRunAt)
	}
}

func TestWakeup(t *testing.T) {
	h := newHarness(t, nil)
	sch, err := h.svc.Wakeup(context.Background(), "ses_1", 90*time.Second, "check the build again")
	if err != nil {
		t.Fatal(err)
	}
	if sch.Kind != KindOnce || sch.MaxRuns != 1 || sch.CreatedBy != CreatedByAgent || sch.ExpiresAt != nil {
		t.Fatalf("wake-up record: %+v", sch)
	}
	if n := h.advance(89 * time.Second); n != 0 {
		t.Fatalf("woke early: %d", n)
	}
	if n := h.advance(time.Second); n != 1 {
		t.Fatalf("wake-up fired %d", n)
	}
	f := h.fired[0]
	if f.input != "check the build again" || f.meta[MetaKind] != KindWakeup {
		t.Fatalf("wake-up input: %+v", f)
	}
	if cur := h.get(sch.ID); cur.EndReason != EndCompleted || cur.RunCount != 1 {
		t.Fatalf("after wake-up: %+v", cur)
	}
	if n := h.advance(time.Hour); n != 0 {
		t.Fatalf("a wake-up fired again: %d", n)
	}
	if _, err := h.svc.Wakeup(context.Background(), "ses_1", 25*time.Hour, "p"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("delay over the cap: %v", err)
	}
}

func TestSkipWhilePreviousRunIsQueued(t *testing.T) {
	h := newHarness(t, nil)
	sch, _ := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000})
	h.advance(time.Minute)
	h.mu.Lock()
	h.queued["trn_1"] = true
	h.mu.Unlock()
	if n := h.advance(time.Minute); n != 0 {
		t.Fatalf("fired %d while the previous run is still queued", n)
	}
	cur := h.get(sch.ID)
	if cur.SkippedCount != 1 || cur.RunCount != 1 || !cur.NextRunAt.After(h.now) {
		t.Fatalf("after skip: %+v", cur)
	}
	h.mu.Lock()
	h.queued = map[string]bool{}
	h.mu.Unlock()
	if n := h.advance(time.Minute); n != 1 {
		t.Fatalf("fired %d once the queue drained", n)
	}
}

func TestEndsWhenSessionCannotTakeInput(t *testing.T) {
	h := newHarness(t, nil)
	sch, _ := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000})
	h.mu.Lock()
	h.enqErr = errors.New("session ses_1 is ARCHIVED")
	h.mu.Unlock()
	if n := h.advance(time.Minute); n != 0 {
		t.Fatalf("counted a failed injection as fired (%d)", n)
	}
	cur := h.get(sch.ID)
	if cur.EndReason != EndFailed || !strings.Contains(cur.EndDetail, "ARCHIVED") || cur.Enabled {
		t.Fatalf("record: %+v", cur)
	}
	if len(h.store.eventsOf(EventFired)) != 0 || len(h.store.eventsOf(EventEnded)) != 1 {
		t.Fatalf("events: fired=%v ended=%v", h.store.eventsOf(EventFired), h.store.eventsOf(EventEnded))
	}
	if n := h.advance(time.Hour); n != 0 {
		t.Fatal("a failed schedule must not retry forever")
	}
}

func TestClaimLosesToConcurrentDelete(t *testing.T) {
	h := newHarness(t, nil)
	sch, _ := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000})
	h.mu.Lock()
	h.now = h.now.Add(time.Minute)
	h.mu.Unlock()
	// The schedule is deleted between the due query and the claim.
	h.store.conflictHook = func(rows map[string]Schedule) { delete(rows, sch.ID) }
	if n := h.svc.Tick(context.Background()); n != 0 || h.firedCount() != 0 {
		t.Fatalf("a deleted schedule fired (%d)", n)
	}
	// A concurrent pause wins as a whole: the retried claim sees it.
	sch2, _ := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000})
	h.mu.Lock()
	h.now = h.now.Add(time.Minute)
	h.mu.Unlock()
	h.store.conflictHook = func(rows map[string]Schedule) {
		r := rows[sch2.ID]
		r.Enabled = false
		r.Version++
		rows[sch2.ID] = r
	}
	if n := h.svc.Tick(context.Background()); n != 0 || h.firedCount() != 0 {
		t.Fatalf("a schedule paused concurrently fired (%d)", n)
	}
}

func TestCreateValidationAndLimit(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.MaxPerSession = 2 })
	ctx := context.Background()
	for name, spec := range map[string]CreateSpec{
		"no session":      {Prompt: "p", IntervalMS: 60_000},
		"no prompt":       {SessionID: "s", Prompt: " ", IntervalMS: 60_000},
		"no trigger":      {SessionID: "s", Prompt: "p"},
		"two triggers":    {SessionID: "s", Prompt: "p", IntervalMS: 60_000, Cron: "* * * * *"},
		"short interval":  {SessionID: "s", Prompt: "p", IntervalMS: 500},
		"bad cron":        {SessionID: "s", Prompt: "p", Cron: "61 * * * *"},
		"negative runs":   {SessionID: "s", Prompt: "p", IntervalMS: 60_000, MaxRuns: -1},
		"bad creator":     {SessionID: "s", Prompt: "p", IntervalMS: 60_000, CreatedBy: "root"},
		"once + run_now":  {SessionID: "s", Prompt: "p", DelayMS: 1000, RunNow: true},
		"negative delay":  {SessionID: "s", Prompt: "p", DelayMS: -5},
		"huge interval":   {SessionID: "s", Prompt: "p", IntervalMS: int64(400 * 24 * time.Hour / time.Millisecond)},
		"once + expiry":   {SessionID: "s", Prompt: "p", DelayMS: 1000, ExpiresAt: func() *time.Time { x := h.now.Add(time.Hour); return &x }()},
		"impossible cron": {SessionID: "s", Prompt: "p", Cron: "0 0 31 2 *"},
	} {
		if _, err := h.svc.Create(ctx, spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000}); !errors.Is(err, ErrLimit) {
		t.Fatalf("want ErrLimit, got %v", err)
	}
	if len(h.store.eventsOf(EventCreated)) != 2 {
		t.Fatalf("schedule.created events: %d", len(h.store.eventsOf(EventCreated)))
	}
	h.svc.DeleteSession(ctx, "ses_1")
	if l, _ := h.svc.List(ctx, "ses_1", true); len(l) != 0 {
		t.Fatalf("after DeleteSession: %+v", l)
	}
}

func TestRecoverEndsHalfFiredWakeup(t *testing.T) {
	h := newHarness(t, nil)
	sch, _ := h.svc.Wakeup(context.Background(), "ses_1", time.Minute, "p")
	// Simulate a crash after the claim and before the record step.
	h.store.mu.Lock()
	r := h.store.rows[sch.ID]
	r.NextRunAt, r.RunCount = nil, 1
	h.store.rows[sch.ID] = r
	h.store.mu.Unlock()
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if cur := h.get(sch.ID); cur.EndReason != EndCompleted || cur.Enabled {
		t.Fatalf("recovered record: %+v", cur)
	}
}

func TestRunLoopFiresOnRealClock(t *testing.T) {
	store := newMemStore()
	var mu sync.Mutex
	var got []string
	svc, err := New(Config{Tick: 10 * time.Millisecond, MinInterval: 20 * time.Millisecond}, Deps{
		Store: store,
		Enqueue: func(_ context.Context, sessionID, input, _ string, _ map[string]string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, input)
			return fmt.Sprintf("trn_%d", len(got)), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "tick", IntervalMS: 30}); err != nil {
		t.Fatal(err)
	}
	svc.Run()
	svc.Run() // idempotent
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the scheduler goroutine fired %d times, want >= 3", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := svc.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	n := len(got)
	mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != n {
		t.Fatalf("fired after Close: %d -> %d", n, len(got))
	}
}

func TestCron(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct{ expr, from, want string }{
		{"* * * * *", "2026-12-02 10:00", "2026-12-02 10:01"},
		{"*/15 * * * *", "2026-12-02 10:46", "2026-12-02 11:00"},
		{"0 9 * * *", "2026-12-02 09:00", "2026-12-03 09:00"},
		{"30 8 * * 1-5", "2026-12-04 08:30", "2026-12-07 08:30"}, // Friday -> Monday
		{"0 0 1 * *", "2026-12-02 10:00", "2027-01-01 00:00"},
		{"0 0 29 2 *", "2026-12-02 10:00", "2028-02-29 00:00"}, // leap day
		{"0 12 * * sun", "2026-12-02 10:00", "2026-12-06 12:00"},
		{"0 12 * * 7", "2026-12-02 10:00", "2026-12-06 12:00"},
		{"0 0 13 * fri", "2026-12-02 10:00", "2026-12-04 00:00"}, // day-of-month OR day-of-week
		{"5,35 10-11 * dec *", "2026-12-02 10:35", "2026-12-02 11:05"},
		{"10/20 * * * *", "2026-12-02 10:11", "2026-12-02 10:30"},
		{"@hourly", "2026-12-02 10:11", "2026-12-02 11:00"},
		{"@daily", "2026-12-31 10:11", "2027-01-01 00:00"},
		{"0 0 * jan mon", "2026-12-02 10:00", "2027-01-04 00:00"},
	} {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Errorf("%q: %v", c.expr, err)
			continue
		}
		if got := cr.Next(at(c.from)); !got.Equal(at(c.want)) {
			t.Errorf("%q after %s = %s, want %s", c.expr, c.from, got.Format("2006-01-02 15:04"), c.want)
		}
	}
	for _, bad := range []string{"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "*/0 * * * *", "5-1 * * * *", "a * * * *", "1,,2 * * * *", "@reboot", "0 0 30 2 *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
	// A half-hour time zone keeps minute alignment across the hour jump.
	ist := time.FixedZone("IST", 5*3600+1800)
	cr, _ := ParseCron("0 9 * * *")
	from := time.Date(2026, 12, 2, 7, 20, 0, 0, ist)
	if got, want := cr.Next(from), time.Date(2026, 12, 2, 9, 0, 0, 0, ist); !got.Equal(want) {
		t.Errorf("half-hour zone: got %s, want %s", got, want)
	}
}

func TestRecoverNeverFiresMissedRuns(t *testing.T) {
	h := newHarness(t, nil)
	var notices []string
	h.svc.deps.Notice = func(_ context.Context, sessionID, kind, text string) error {
		notices = append(notices, sessionID+"|"+kind+"|"+text)
		return nil
	}
	ctx := context.Background()
	rec, _ := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "every minute", IntervalMS: 60_000})
	wake, _ := h.svc.Wakeup(ctx, "ses_1", time.Minute, "check the build")
	future, _ := h.svc.Wakeup(ctx, "ses_1", 3*time.Hour, "later")
	// The daemon was down for two hours.
	h.mu.Lock()
	h.now = h.now.Add(2 * time.Hour)
	h.mu.Unlock()
	if err := h.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if n := h.svc.Tick(ctx); n != 0 || h.firedCount() != 0 {
		t.Fatalf("a restart fired %d schedule(s)", h.firedCount())
	}
	r := h.get(rec.ID)
	if r.Ended() || r.SkippedCount != 1 || r.NextRunAt == nil || !r.NextRunAt.Equal(h.now.Add(time.Minute)) {
		t.Fatalf("recurring after restart: %+v", r)
	}
	w := h.get(wake.ID)
	if w.EndReason != EndMissed || w.RunCount != 0 {
		t.Fatalf("missed wake-up: %+v", w)
	}
	if f := h.get(future.ID); f.Ended() {
		t.Fatalf("a future wake-up was touched: %+v", f)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "ses_1|missed|") || !strings.Contains(notices[0], "check the build") {
		t.Fatalf("notices: %q", notices)
	}
	// The recurring schedule fires again on its own time.
	if n := h.advance(time.Minute); n != 1 {
		t.Fatalf("recurring did not resume: %d", n)
	}
}

// A run refused because the daemon is stopping is given back: the
// schedule neither ends nor counts it, and the restart then treats the
// due time as missed.
func TestShutdownGivesTheRunBack(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	rec, _ := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "loop", IntervalMS: 60_000})
	wake, _ := h.svc.Wakeup(ctx, "ses_1", time.Minute, "check")
	h.mu.Lock()
	h.enqErr = fmt.Errorf("%w: conflict", ErrShuttingDown)
	h.mu.Unlock()
	if n := h.advance(time.Minute); n != 0 {
		t.Fatalf("%d runs counted while stopping", n)
	}
	for _, id := range []string{rec.ID, wake.ID} {
		cur := h.get(id)
		if cur.Ended() || cur.RunCount != 0 || cur.LastRunAt != nil || cur.NextRunAt == nil || cur.NextRunAt.After(h.now) {
			t.Fatalf("after a refused run: %+v", cur)
		}
	}
	if n := len(h.store.eventsOf(EventEnded)); n != 0 {
		t.Fatalf("%d schedules ended by a shutdown", n)
	}
	// The next start: nothing fires; the one-shot is missed.
	h.mu.Lock()
	h.enqErr = nil
	h.now = h.now.Add(time.Second)
	h.mu.Unlock()
	if err := h.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if h.svc.Tick(ctx) != 0 || h.firedCount() != 0 {
		t.Fatal("a restart fired a schedule")
	}
	if w := h.get(wake.ID); w.EndReason != EndMissed {
		t.Fatalf("one-shot: %+v", w)
	}
	if r := h.get(rec.ID); r.Ended() || r.SkippedCount != 1 {
		t.Fatalf("recurring: %+v", r)
	}
}

// TestPauseWaitsForARunInFlight: a pause that commits while a tick has
// claimed a run but not yet injected it returns only after the injection,
// so no turn of a paused schedule starts after the pause returns (the
// TestE1SchedulePauseUpdateDelete flake).
func TestPauseWaitsForARunInFlight(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	sch, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.beforeEnqueue = func() {
		once.Do(func() { close(entered); <-release })
	}
	h.mu.Lock()
	h.now = h.now.Add(61 * time.Second)
	h.mu.Unlock()
	go h.svc.Tick(ctx)
	<-entered // the run is claimed and about to be injected

	off := false
	paused := make(chan int, 1)
	go func() {
		if _, err := h.svc.Update(ctx, sch.ID, UpdateSpec{Enabled: &off}); err != nil {
			t.Error(err)
		}
		paused <- h.firedCount()
	}()
	select {
	case <-paused:
		t.Fatal("the pause returned while a claimed run was still being injected")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if n := <-paused; n != 1 {
		t.Fatalf("%d runs injected when the pause returned, want 1", n)
	}
	if n := h.advance(5 * time.Minute); n != 0 || h.firedCount() != 1 {
		t.Fatalf("a paused schedule fired: tick=%d total=%d", n, h.firedCount())
	}
}

// TestExpandAtFire: Deps.Expand turns the fired prompt into the input
// (the bundled /loop's sentinels), for a wake-up after its prefix.
func TestExpandAtFire(t *testing.T) {
	h := newHarness(t, nil)
	h.svc.deps.Expand = func(_ context.Context, sessionID, prompt string) string {
		if prompt == "<<autonomous-loop>>" {
			return "EXPANDED for " + sessionID
		}
		return prompt
	}
	ctx := context.Background()
	if _, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "<<autonomous-loop>>", IntervalMS: 60_000}); err != nil {
		t.Fatal(err)
	}
	if n := h.advance(time.Minute); n != 1 {
		t.Fatalf("fired %d", n)
	}
	if got := h.fired[0].input; got != "EXPANDED for ses_1" {
		t.Fatalf("input %q", got)
	}
}

// Claude Code's CronCreate makes a session-only job unless durable is
// true ("dies when Claude exits"): such a job ends when the daemon
// restarts, a durable one stays.
func TestRecoverEndsSessionOnlyCronJobs(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	only, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "a", Cron: "*/5 * * * *", CreatedBy: CreatedByAgent})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "b", Cron: "*/5 * * * *", CreatedBy: CreatedByAgentDurable})
	if err != nil {
		t.Fatal(err)
	}
	user, _ := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "c", Cron: "*/5 * * * *"})
	wake, _ := h.svc.Wakeup(ctx, "ses_1", 3*time.Hour, "later")
	if !only.SessionOnly() || kept.SessionOnly() || user.SessionOnly() || wake.SessionOnly() {
		t.Fatalf("session-only: %v %v %v %v", only.SessionOnly(), kept.SessionOnly(), user.SessionOnly(), wake.SessionOnly())
	}
	if err := h.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if o := h.get(only.ID); o.EndReason != EndCancelled || o.EndDetail != DetailSessionOnly {
		t.Fatalf("session-only job after a restart: %+v", o)
	}
	for _, id := range []string{kept.ID, user.ID, wake.ID} {
		if s := h.get(id); s.Ended() {
			t.Fatalf("%s ended: %+v", id, s)
		}
	}
}

// A schedule may have no prompt when its maker allows it (the CronCreate
// tool, as Claude Code 2.1.358: live, auto-tui-cron); its run sends
// "(no content)". Other makers are still refused.
func TestEmptyPromptFiresNoContent(t *testing.T) {
	h := newHarness(t, nil)
	if _, err := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "  ", Cron: "* * * * *"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a schedule without a prompt was taken: %v", err)
	}
	sch, err := h.svc.Create(context.Background(), CreateSpec{SessionID: "ses_1", Prompt: "  ", Cron: "* * * * *", MaxRuns: 1, EmptyPrompt: true})
	if err != nil {
		t.Fatal(err)
	}
	if sch.Prompt != "" {
		t.Fatalf("prompt %q", sch.Prompt)
	}
	if n := h.advance(time.Minute); n != 1 {
		t.Fatalf("fired %d", n)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if got := h.fired[0].input; got != "(no content)" {
		t.Fatalf("sent %q", got)
	}
}
