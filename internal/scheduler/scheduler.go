// Package scheduler runs scheduled and loop turns: durable schedules
// (fixed interval, cron expression, or a one-shot wake-up) that inject
// their prompt into a session when due. Schedules are daemon-owned: they
// fire with no client attached and survive daemon restarts.
//
// The package is independent of the application and storage layers: it
// talks to them through Store (records + durable events in one
// transaction) and Deps (turn injection).
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// PrefixSchedule is the id prefix of schedules.
const PrefixSchedule = "sch"

// Schedule kinds.
const (
	KindRecurring = "recurring"
	KindOnce      = "once" // fires once after a delay (ScheduleWakeup)
)

// Who created a schedule.
const (
	CreatedByUser  = "user"
	CreatedByAgent = "agent"
	// CreatedByAgentDurable: a job the agent created with CronCreate's
	// durable: true. A cron job of CreatedByAgent is session-only, as in
	// Claude Code (it "dies when Claude exits"): it ends when the daemon
	// restarts (Recover).
	CreatedByAgentDurable = "agent_durable"
)

// DetailSessionOnly is the end detail of a session-only cron job the
// daemon's restart ended.
const DetailSessionOnly = "session-only job: gone with the daemon restart"

// SessionOnly reports a job of CronCreate without durable: true.
func (s *Schedule) SessionOnly() bool { return s.CreatedBy == CreatedByAgent && s.Cron != "" }

// End reasons (Schedule.EndReason, schedule.ended {reason}).
const (
	EndCompleted = "completed" // max_runs reached (a one-shot fired)
	EndExpired   = "expired"   // expires_at passed
	EndFailed    = "failed"    // the session cannot take inputs any more
	EndMissed    = "missed"    // a one-shot came due while the daemon was down
	EndCancelled = "cancelled" // a pending wake-up the user's interrupt cancelled
)

// DetailInterrupt is the end detail of a wake-up cancelled by an
// interrupt of its session (Esc, turn.cancel, schedule.wakeups.cancel).
const DetailInterrupt = "interrupt"

// Schedule is the durable record of one schedule.
type Schedule struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Prompt    string `json:"prompt"`
	Kind      string `json:"kind"`
	// Exactly one of Cron and IntervalMS is set for recurring schedules.
	Cron       string     `json:"cron,omitempty"`
	IntervalMS int64      `json:"interval_ms,omitempty"`
	NextRunAt  *time.Time `json:"next_run_at,omitempty"`
	Enabled    bool       `json:"enabled"`
	CreatedBy  string     `json:"created_by"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	// MaxRuns ends the schedule after this many fires (0 = unlimited).
	MaxRuns  int `json:"max_runs,omitempty"`
	RunCount int `json:"run_count"`
	// SkippedCount counts due times that did not fire because the
	// previous run of this schedule was still waiting in the queue.
	SkippedCount int        `json:"skipped_count,omitempty"`
	LastRunAt    *time.Time `json:"last_run_at,omitempty"`
	LastTurnID   string     `json:"last_turn_id,omitempty"`
	// EndReason is empty while the schedule is live.
	EndReason string     `json:"end_reason,omitempty"`
	EndDetail string     `json:"end_detail,omitempty"`
	Version   int64      `json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

// Ended reports whether the schedule can never fire again.
func (s *Schedule) Ended() bool { return s.EndReason != "" }

// Wakeup reports a wake-up the agent set for itself (ScheduleWakeup):
// Claude Code's dynamic /loop wake-up (a session cron task of kind
// "loop"), as opposed to the schedules of /loop <interval> and the cron
// tools.
func (s *Schedule) Wakeup() bool { return s.Kind == KindOnce && s.CreatedBy == CreatedByAgent }

// Event is a durable event committed together with a record change.
type Event struct {
	Type    string
	Payload map[string]any
}

// Durable event type names of this area.
const (
	EventCreated = "schedule.created"
	EventUpdated = "schedule.updated"
	EventDeleted = "schedule.deleted"
	EventFired   = "schedule.fired"
	EventEnded   = "schedule.ended"
)

// Store persists schedules. Writes commit the record change and the
// given durable events in ONE transaction. Update is a compare-and-swap
// on Version (ErrConflict when the row changed since it was read) and
// increments it.
type Store interface {
	Insert(ctx context.Context, s *Schedule, evs ...Event) error
	Update(ctx context.Context, s *Schedule, evs ...Event) error
	Delete(ctx context.Context, s *Schedule, evs ...Event) error
	Get(ctx context.Context, id string) (*Schedule, error)
	// List returns a session's schedules, oldest first; an empty
	// sessionID lists every session.
	List(ctx context.Context, sessionID string) ([]*Schedule, error)
	// Due returns the live (not ended) schedules that need attention at
	// now: enabled with next_run_at <= now, or with expires_at <= now.
	Due(ctx context.Context, now time.Time) ([]*Schedule, error)
	// PruneEnded deletes ended schedules that ended before cutoff.
	PruneEnded(ctx context.Context, cutoff time.Time) (int, error)
}

// Errors returned by the service.
var (
	ErrNotFound = errors.New("scheduler: not found")
	ErrConflict = errors.New("scheduler: conflict")
	ErrInvalid  = errors.New("scheduler: invalid request")
	ErrLimit    = errors.New("scheduler: limit reached")
	// ErrShuttingDown is what Deps.Enqueue returns (wrapped) when the
	// daemon is stopping: the run is then given back, not counted, and
	// the schedule does not end.
	ErrShuttingDown = errors.New("scheduler: the daemon is shutting down")
)

// Config tunes the service. Zero values select the defaults.
type Config struct {
	// Tick is the due-check period (default 1s).
	Tick time.Duration
	// MinInterval is the smallest allowed interval (default 10s).
	MinInterval time.Duration
	// DefaultExpiry ends a recurring schedule this long after creation
	// when the caller gives no expires_at (default 30 days).
	DefaultExpiry time.Duration
	// MaxPerSession caps live schedules per session (default 50).
	MaxPerSession int
	// MaxWakeup caps the delay of a one-shot wake-up (default 24h).
	MaxWakeup time.Duration
	// KeepEnded is how long ended schedules stay listed (default 24h).
	KeepEnded time.Duration
}

func (c Config) withDefaults() Config {
	if c.Tick <= 0 {
		c.Tick = time.Second
	}
	if c.MinInterval <= 0 {
		c.MinInterval = 10 * time.Second
	}
	if c.DefaultExpiry <= 0 {
		c.DefaultExpiry = 30 * 24 * time.Hour
	}
	if c.MaxPerSession <= 0 {
		c.MaxPerSession = 50
	}
	if c.MaxWakeup <= 0 {
		c.MaxWakeup = 24 * time.Hour
	}
	if c.KeepEnded <= 0 {
		c.KeepEnded = 24 * time.Hour
	}
	return c
}

// Deps are the service's connections to the rest of the daemon.
type Deps struct {
	Store Store
	// Enqueue injects an input into a session (Services.EnqueueInput):
	// a turn starts when the session is idle, otherwise it is queued.
	// While the daemon stops it returns an error wrapping
	// ErrShuttingDown.
	Enqueue func(ctx context.Context, sessionID, input, source string, meta map[string]string) (turnID string, err error)
	// Batch, when set, is called around the runs of one tick: the
	// inputs enqueued until done() is called start together, as one
	// turn per session (Claude Code runs the jobs due at the same time
	// as one turn). May be nil.
	Batch func(ctx context.Context) (done func())
	// TurnQueued reports whether a turn is still waiting in the queue.
	// May be nil.
	TurnQueued func(ctx context.Context, turnID string) bool
	// SessionBusy reports a turn of the session running or waiting in
	// its queue. A due wake-up is held while it is true. May be nil.
	SessionBusy func(ctx context.Context, sessionID string) bool
	// Notice durably holds a notice for the session's agent, delivered
	// with its next user-initiated turn (never a turn of its own). May be
	// nil.
	Notice func(ctx context.Context, sessionID, kind, text string) error
	// Expand turns a fired prompt into the input delivered (the /loop
	// sentinels such as <<autonomous-loop>>, expanded at fire time). May
	// be nil.
	Expand func(ctx context.Context, sessionID, prompt string) string
	// Disabled reports a session whose scheduled tasks are off (Claude
	// Code's CLAUDE_CODE_DISABLE_CRON): nothing of it fires; its
	// schedules stay and can be listed and deleted. May be nil.
	Disabled func(ctx context.Context, sessionID string) bool
	// Now is the clock (default time.Now). Tests inject a fake.
	Now    func() time.Time
	Logger *slog.Logger
}

// Input source and metadata used with Deps.Enqueue.
const (
	SourceSchedule = "schedule"
	MetaScheduleID = "schedule_id"
	MetaKind       = "trigger" // not "kind": turn.MetaKind selects a turn runner (BE-B)
	KindScheduled  = "schedule"
	KindWakeup     = "ScheduleWakeup"
)

// Service owns the schedules of one daemon.
type Service struct {
	cfg  Config
	deps Deps
	log  *slog.Logger

	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	tickMu  sync.Mutex // one Tick at a time
	lastGC  time.Time
	stopped bool
}

// New builds a service. Call Run to start the scheduler goroutine.
func New(cfg Config, deps Deps) (*Service, error) {
	if deps.Store == nil || deps.Enqueue == nil {
		return nil, fmt.Errorf("scheduler: store and enqueue are required")
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	return &Service{cfg: cfg.withDefaults(), deps: deps, log: deps.Logger}, nil
}

func (s *Service) now() time.Time { return s.deps.Now().UTC() }

// EmptyPromptText is what the run of a schedule without a prompt sends
// (Claude Code 2.1.358, live: a CronCreate job with prompt "" fires as
// the user text "(no content)").
const EmptyPromptText = "(no content)"

// CreateSpec describes a schedule to create.
type CreateSpec struct {
	SessionID string
	Prompt    string
	// Exactly one of IntervalMS, Cron and DelayMS is set. DelayMS creates
	// a one-shot schedule.
	IntervalMS int64
	Cron       string
	DelayMS    int64
	ExpiresAt  *time.Time
	MaxRuns    int
	CreatedBy  string
	// RunNow also fires the schedule once, during Create (it counts as a
	// run and the returned schedule carries its LastTurnID). /loop uses
	// it: the prompt runs now and then on the interval.
	RunNow bool
	// EmptyPrompt allows a schedule without a prompt (the CronCreate
	// tool's, as Claude Code's): its run sends EmptyPromptText.
	EmptyPrompt bool
	// ID, when set, is the schedule's id (the cron tools give Claude
	// Code's 8 hexadecimal characters); otherwise one is generated.
	ID string
}

// Create validates and stores a schedule (durable schedule.created).
func (s *Service) Create(ctx context.Context, spec CreateSpec) (*Schedule, error) {
	spec.Prompt = strings.TrimSpace(spec.Prompt)
	set := 0
	for _, v := range []bool{spec.IntervalMS != 0, spec.Cron != "", spec.DelayMS != 0} {
		if v {
			set++
		}
	}
	switch {
	case spec.SessionID == "":
		return nil, fmt.Errorf("%w: session_id is required", ErrInvalid)
	case spec.Prompt == "" && !spec.EmptyPrompt:
		return nil, fmt.Errorf("%w: prompt is required", ErrInvalid)
	case len(spec.Prompt) > 64<<10:
		return nil, fmt.Errorf("%w: prompt is longer than 64 KiB", ErrInvalid)
	case set != 1:
		return nil, fmt.Errorf("%w: give exactly one of interval_ms, cron and delay_ms", ErrInvalid)
	case spec.MaxRuns < 0:
		return nil, fmt.Errorf("%w: max_runs must not be negative", ErrInvalid)
	}
	if spec.CreatedBy == "" {
		spec.CreatedBy = CreatedByUser
	}
	if spec.CreatedBy != CreatedByUser && spec.CreatedBy != CreatedByAgent && spec.CreatedBy != CreatedByAgentDurable {
		return nil, fmt.Errorf("%w: unknown created_by %q", ErrInvalid, spec.CreatedBy)
	}
	now := s.now()
	id := spec.ID
	if id == "" {
		id = domain.NewID(PrefixSchedule)
	} else if _, err := s.deps.Store.Get(ctx, id); err == nil {
		return nil, fmt.Errorf("%w: schedule %s exists", ErrConflict, id)
	}
	sch := &Schedule{
		ID: id, SessionID: spec.SessionID, Prompt: spec.Prompt,
		Kind: KindRecurring, Enabled: true, CreatedBy: spec.CreatedBy, MaxRuns: spec.MaxRuns,
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	switch {
	case spec.DelayMS != 0:
		d := time.Duration(spec.DelayMS) * time.Millisecond
		if d < 0 || d > s.cfg.MaxWakeup {
			return nil, fmt.Errorf("%w: delay must be between 0 and %s", ErrInvalid, s.cfg.MaxWakeup)
		}
		if spec.RunNow {
			return nil, fmt.Errorf("%w: run_now does not apply to a one-shot schedule", ErrInvalid)
		}
		sch.Kind, sch.MaxRuns = KindOnce, 1
		next := now.Add(d)
		sch.NextRunAt = &next
	case spec.IntervalMS != 0:
		d := time.Duration(spec.IntervalMS) * time.Millisecond
		if d < s.cfg.MinInterval {
			return nil, fmt.Errorf("%w: interval must be at least %s", ErrInvalid, s.cfg.MinInterval)
		}
		if d > 366*24*time.Hour {
			return nil, fmt.Errorf("%w: interval must be at most one year", ErrInvalid)
		}
		sch.IntervalMS = spec.IntervalMS
	default:
		if _, err := ParseCron(spec.Cron); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		sch.Cron = strings.Join(strings.Fields(spec.Cron), " ")
	}
	if sch.Kind == KindRecurring {
		exp := now.Add(s.cfg.DefaultExpiry)
		if spec.ExpiresAt != nil {
			exp = spec.ExpiresAt.UTC()
		}
		if !exp.After(now) {
			return nil, fmt.Errorf("%w: expires_at is in the past", ErrInvalid)
		}
		sch.ExpiresAt = &exp
		if spec.RunNow {
			sch.NextRunAt = &now
		} else {
			sch.NextRunAt = s.nextRun(sch, now)
		}
	} else if spec.ExpiresAt != nil {
		return nil, fmt.Errorf("%w: expires_at does not apply to a one-shot schedule", ErrInvalid)
	}
	existing, err := s.deps.Store.List(ctx, spec.SessionID)
	if err != nil {
		return nil, err
	}
	live := 0
	for _, e := range existing {
		if !e.Ended() {
			live++
		}
	}
	if live >= s.cfg.MaxPerSession {
		return nil, fmt.Errorf("%w: %d schedules exist in this session", ErrLimit, live)
	}
	if spec.RunNow {
		// Insert, fire and read under the tick lock: no tick can claim
		// the due row first, and the result shows this run (not a later
		// tick's) however slow the call is.
		s.tickMu.Lock()
		defer s.tickMu.Unlock()
	}
	if err := s.deps.Store.Insert(ctx, sch, Event{Type: EventCreated, Payload: map[string]any{
		"schedule_id": sch.ID, "session_id": sch.SessionID, "schedule": sch,
	}}); err != nil {
		return nil, err
	}
	if spec.RunNow {
		s.fire(ctx, sch.ID, s.now())
		if cur, err := s.deps.Store.Get(ctx, sch.ID); err == nil {
			return cur, nil
		}
	}
	return sch, nil
}

// Wakeup creates a one-shot schedule set by the agent for itself.
func (s *Service) Wakeup(ctx context.Context, sessionID string, delay time.Duration, prompt string) (*Schedule, error) {
	if delay < time.Second {
		delay = time.Second
	}
	return s.Create(ctx, CreateSpec{
		SessionID: sessionID, Prompt: prompt, DelayMS: delay.Milliseconds(), CreatedBy: CreatedByAgent,
	})
}

// nextRun computes the first run strictly after from. nil when the
// schedule has no future run.
func (s *Service) nextRun(sch *Schedule, from time.Time) *time.Time {
	var next time.Time
	switch {
	case sch.IntervalMS > 0:
		next = from.Add(time.Duration(sch.IntervalMS) * time.Millisecond)
	case sch.Cron != "":
		c, err := ParseCron(sch.Cron)
		if err != nil {
			return nil
		}
		// Cron fields are evaluated in the daemon's local time zone.
		next = c.Next(from.In(time.Local)).UTC()
		if next.IsZero() {
			return nil
		}
		if sch.Jittered() {
			next = jitter(sch, c, from, next)
		}
	default:
		return nil
	}
	return &next
}

// Get returns one schedule.
func (s *Service) Get(ctx context.Context, id string) (*Schedule, error) {
	return s.deps.Store.Get(ctx, id)
}

// List returns a session's schedules, oldest first. Ended schedules are
// included only with includeEnded.
func (s *Service) List(ctx context.Context, sessionID string, includeEnded bool) ([]*Schedule, error) {
	all, err := s.deps.Store.List(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]*Schedule, 0, len(all))
	for _, sch := range all {
		if includeEnded || !sch.Ended() {
			out = append(out, sch)
		}
	}
	return out, nil
}

// UpdateSpec changes a schedule. Nil fields are left alone.
type UpdateSpec struct {
	Enabled *bool
	Prompt  *string
}

// Update pauses, resumes or re-words a schedule (durable
// schedule.updated). Resuming computes the next run from now: runs
// missed while paused are not made up.
func (s *Service) Update(ctx context.Context, id string, spec UpdateSpec) (*Schedule, error) {
	if spec.Enabled == nil && spec.Prompt == nil {
		return nil, fmt.Errorf("%w: nothing to update", ErrInvalid)
	}
	// Under the tick lock: a run claimed by a tick in flight is injected
	// before the update commits, so once a pause returns no new run of
	// this schedule starts (a claim committed just before the pause used
	// to inject its turn after it).
	s.tickMu.Lock()
	defer s.tickMu.Unlock()
	return s.mutate(ctx, id, func(sch *Schedule) ([]Event, error) {
		if sch.Ended() {
			return nil, fmt.Errorf("%w: schedule %s has ended (%s)", ErrConflict, sch.ID, sch.EndReason)
		}
		changed := map[string]any{}
		if spec.Prompt != nil {
			p := strings.TrimSpace(*spec.Prompt)
			if p == "" || len(p) > 64<<10 {
				return nil, fmt.Errorf("%w: prompt must be 1 byte to 64 KiB", ErrInvalid)
			}
			if p != sch.Prompt {
				sch.Prompt = p
				changed["prompt"] = p
			}
		}
		if spec.Enabled != nil && *spec.Enabled != sch.Enabled {
			sch.Enabled = *spec.Enabled
			changed["enabled"] = sch.Enabled
			if sch.Enabled && sch.Kind == KindRecurring {
				sch.NextRunAt = s.nextRun(sch, s.now())
			}
		}
		if len(changed) == 0 {
			return nil, errNoChange
		}
		payload := map[string]any{"schedule_id": sch.ID, "session_id": sch.SessionID, "changed": changed}
		if sch.NextRunAt != nil {
			payload["next_run_at"] = sch.NextRunAt.Format(time.RFC3339Nano)
		}
		return []Event{{Type: EventUpdated, Payload: payload}}, nil
	})
}

// Delete removes a schedule (durable schedule.deleted).
func (s *Service) Delete(ctx context.Context, id string) (*Schedule, error) {
	s.tickMu.Lock() // as Update: no run of a deleted schedule starts afterwards
	defer s.tickMu.Unlock()
	sch, err := s.deps.Store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Store.Delete(ctx, sch, Event{Type: EventDeleted, Payload: map[string]any{
		"schedule_id": sch.ID, "session_id": sch.SessionID,
	}}); err != nil {
		return nil, err
	}
	return sch, nil
}

// Move hands a live schedule to another session, keeping everything
// else: its id (so a job of the cron tools keeps its jitter), timing,
// prompt, author, run count, expiry and pause. Claude Code's loops are
// process state and survive /clear; the TUI moves them to the session
// /clear starts. Durable schedule.deleted in the old session (with
// moved_to) and schedule.created in the new one.
func (s *Service) Move(ctx context.Context, id, toSessionID string) (*Schedule, error) {
	if toSessionID == "" {
		return nil, fmt.Errorf("%w: session_id is required", ErrInvalid)
	}
	s.tickMu.Lock() // no run starts between the delete and the insert
	defer s.tickMu.Unlock()
	sch, err := s.deps.Store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if sch.SessionID == toSessionID {
		return sch, nil
	}
	if sch.Ended() {
		return nil, fmt.Errorf("%w: schedule %s has ended (%s)", ErrConflict, sch.ID, sch.EndReason)
	}
	existing, err := s.deps.Store.List(ctx, toSessionID)
	if err != nil {
		return nil, err
	}
	live := 0
	for _, e := range existing {
		if !e.Ended() {
			live++
		}
	}
	if live >= s.cfg.MaxPerSession {
		return nil, fmt.Errorf("%w: %d schedules exist in this session", ErrLimit, live)
	}
	from := sch.SessionID
	if err := s.deps.Store.Delete(ctx, sch, Event{Type: EventDeleted, Payload: map[string]any{
		"schedule_id": sch.ID, "session_id": from, "moved_to": toSessionID,
	}}); err != nil {
		return nil, err
	}
	moved := *sch
	moved.SessionID, moved.Version, moved.UpdatedAt = toSessionID, 1, s.now()
	if err := s.deps.Store.Insert(ctx, &moved, Event{Type: EventCreated, Payload: map[string]any{
		"schedule_id": moved.ID, "session_id": moved.SessionID, "schedule": &moved, "moved_from": from,
	}}); err != nil {
		// Put it back where it was.
		sch.Version = 1
		if rerr := s.deps.Store.Insert(ctx, sch, Event{Type: EventCreated, Payload: map[string]any{
			"schedule_id": sch.ID, "session_id": from, "schedule": sch,
		}}); rerr != nil {
			s.log.Warn("scheduler: a schedule lost in a move", "schedule", sch.ID, "err", rerr)
		}
		return nil, err
	}
	return &moved, nil
}

// CancelWakeups ends every pending wake-up the agent set for itself in
// the session (reason cancelled, detail DetailInterrupt; durable
// schedule.ended) and returns them. Claude Code 2.1.337 does this when
// the user interrupts (Esc or Ctrl+C on a running turn, or on the idle
// session): "[loop/dynamic] cancelled N pending loop wakeup(s) on user
// abort". Schedules of /loop <interval>, the cron tools and
// schedule.create are not wake-ups and stay.
func (s *Service) CancelWakeups(ctx context.Context, sessionID string) ([]*Schedule, error) {
	s.tickMu.Lock() // as Delete: no run of a cancelled wake-up starts afterwards
	defer s.tickMu.Unlock()
	list, err := s.deps.Store.List(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var out []*Schedule
	for _, sch := range list {
		if sch.Ended() || !sch.Wakeup() || sch.NextRunAt == nil {
			continue // NextRunAt nil: claimed, its turn exists
		}
		now := s.now()
		cur, err := s.mutate(ctx, sch.ID, func(cur *Schedule) ([]Event, error) {
			if cur.Ended() || cur.NextRunAt == nil {
				return nil, errNoChange
			}
			return []Event{s.end(cur, EndCancelled, DetailInterrupt, now)}, nil
		})
		if err != nil {
			if !errors.Is(err, ErrNotFound) {
				s.log.Warn("scheduler: cancel wake-up", "schedule", sch.ID, "err", err)
			}
			continue
		}
		if cur.EndReason == EndCancelled {
			out = append(out, cur)
		}
	}
	return out, nil
}

// DeleteSession removes every schedule of a session (session archived).
func (s *Service) DeleteSession(ctx context.Context, sessionID string) {
	list, err := s.deps.Store.List(ctx, sessionID)
	if err != nil {
		return
	}
	for _, sch := range list {
		_, _ = s.Delete(ctx, sch.ID)
	}
}

var errNoChange = errors.New("no change")

// mutate applies fn to the current row and commits it with the returned
// events, retrying when a concurrent writer got in between.
func (s *Service) mutate(ctx context.Context, id string, fn func(*Schedule) ([]Event, error)) (*Schedule, error) {
	for attempt := 0; ; attempt++ {
		sch, err := s.deps.Store.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		evs, err := fn(sch)
		if errors.Is(err, errNoChange) {
			return sch, nil
		}
		if err != nil {
			return nil, err
		}
		sch.UpdatedAt = s.now()
		err = s.deps.Store.Update(ctx, sch, evs...)
		if err == nil {
			return sch, nil
		}
		if !errors.Is(err, ErrConflict) || attempt >= 4 {
			return nil, err
		}
	}
}

// Recover reconciles the schedules after a daemon start. Call it once
// before Run. A daemon restart never starts a model turn, so nothing
// that came due while the daemon was down fires now:
//   - a live one-shot with no next run was claimed before a crash (it
//     fired, or was about to; a graceful stop gives an undelivered run
//     back instead): it is ended (completed);
//   - a one-shot whose due time passed ends with reason missed, and a
//     notice is held for the agent's next user-initiated turn;
//   - a recurring schedule whose due time passed skips to its next
//     future due time (skipped_count + 1).
func (s *Service) Recover(ctx context.Context) error {
	all, err := s.deps.Store.List(ctx, "")
	if err != nil {
		return fmt.Errorf("scheduler: recover: %w", err)
	}
	now := s.now()
	for _, sch := range all {
		if !sch.Ended() && sch.SessionOnly() {
			// Claude Code's session-only jobs die with its process.
			_, err := s.mutate(ctx, sch.ID, func(cur *Schedule) ([]Event, error) {
				if cur.Ended() {
					return nil, errNoChange
				}
				return []Event{s.end(cur, EndCancelled, DetailSessionOnly, now)}, nil
			})
			if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, errNoChange) {
				return fmt.Errorf("scheduler: recover %s: %w", sch.ID, err)
			}
			continue
		}
		if sch.Ended() || !sch.Enabled {
			continue
		}
		if sch.NextRunAt != nil && sch.NextRunAt.After(now) {
			continue
		}
		missedOnce := false
		_, err := s.mutate(ctx, sch.ID, func(cur *Schedule) ([]Event, error) {
			missedOnce = false
			switch {
			case cur.Ended() || !cur.Enabled || (cur.NextRunAt != nil && cur.NextRunAt.After(now)):
				return nil, errNoChange
			case cur.NextRunAt == nil:
				return []Event{s.end(cur, EndCompleted, "recovered after a daemon restart", now)}, nil
			case cur.ExpiresAt != nil && !cur.ExpiresAt.After(now):
				return []Event{s.end(cur, EndExpired, "", now)}, nil
			case cur.Kind == KindOnce:
				missedOnce = true
				return []Event{s.end(cur, EndMissed, "due at "+cur.NextRunAt.Format(time.RFC3339)+" while the daemon was down", now)}, nil
			default:
				cur.SkippedCount++
				s.advance(cur, now)
				payload := map[string]any{
					"schedule_id": cur.ID, "session_id": cur.SessionID,
					"changed": map[string]any{"skipped_count": cur.SkippedCount},
					"reason":  "due while the daemon was down; not run after the restart",
				}
				if cur.NextRunAt != nil {
					payload["next_run_at"] = cur.NextRunAt.Format(time.RFC3339Nano)
				}
				return []Event{{Type: EventUpdated, Payload: payload}}, nil
			}
		})
		if err != nil && !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("scheduler: recover %s: %w", sch.ID, err)
		}
		if err == nil && missedOnce && s.deps.Notice != nil {
			what := "One-shot schedule"
			if sch.CreatedBy == CreatedByAgent {
				what = "Your scheduled wake-up"
			}
			due := "its due time"
			if sch.NextRunAt != nil {
				due = sch.NextRunAt.Format(time.RFC3339)
			}
			text := fmt.Sprintf("[scheduler] %s %s (due %s) came due while the sxh daemon was down and did not run. Its prompt was: %s",
				what, sch.ID, due, oneLine(sch.Prompt, 500))
			if err := s.deps.Notice(ctx, sch.SessionID, EndMissed, text); err != nil {
				s.log.Warn("scheduler: hold missed notice", "schedule", sch.ID, "err", err)
			}
		}
	}
	return nil
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}

// Run starts the scheduler goroutine. It returns immediately; Close
// stops it.
func (s *Service) Run() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil || s.stopped {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.done = cancel, make(chan struct{})
	go func() {
		defer close(s.done)
		t := time.NewTicker(s.cfg.Tick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.Tick(ctx)
			}
		}
	}()
}

// Close stops the scheduler goroutine and waits for a tick in flight.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.cancel, s.stopped = nil, true
	s.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Tick fires every due schedule once and returns the number fired. The
// scheduler goroutine calls it every Config.Tick; tests call it directly
// with a fake clock.
func (s *Service) Tick(ctx context.Context) int {
	s.tickMu.Lock()
	defer s.tickMu.Unlock()
	now := s.now()
	due, err := s.deps.Store.Due(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("scheduler: list due schedules", "err", err)
		}
		return 0
	}
	fired := 0
	done := func() {}
	if s.deps.Batch != nil && len(due) > 1 {
		done = s.deps.Batch(ctx)
	}
	for _, sch := range due {
		if ctx.Err() != nil {
			break
		}
		if s.fire(ctx, sch.ID, now) {
			fired++
		}
	}
	done()
	if now.Sub(s.lastGC) >= time.Hour || s.lastGC.After(now) {
		s.lastGC = now
		if _, err := s.deps.Store.PruneEnded(ctx, now.Add(-s.cfg.KeepEnded)); err != nil && ctx.Err() == nil {
			s.log.Warn("scheduler: prune ended schedules", "err", err)
		}
	}
	return fired
}

// fire runs one due schedule: claim (advance the row), inject the input,
// record the result.
func (s *Service) fire(ctx context.Context, id string, now time.Time) bool {
	// 1. Claim. The compare-and-swap makes the claim exclusive: a
	// concurrent update, delete or second scheduler loses or wins as a
	// whole, so one due time fires at most once.
	claimed := false
	skipped := false
	final := false // the last run of an aged-out job of the cron tools
	var prevNext, prevLast *time.Time
	sch, err := s.mutate(ctx, id, func(sch *Schedule) ([]Event, error) {
		claimed, skipped, final = false, false, false
		prevNext, prevLast = sch.NextRunAt, sch.LastRunAt
		if sch.Ended() {
			return nil, errNoChange
		}
		if sch.ExpiresAt != nil && !sch.ExpiresAt.After(now) {
			if !sch.finalRun() {
				// Expiry also ends a paused schedule.
				return []Event{s.end(sch, EndExpired, "", now)}, nil
			}
			// A recurring job of the cron tools runs one last time at
			// its next due time, with a note, and ends then (Claude
			// Code 2.1.337).
			final = true
		}
		if !sch.Enabled || sch.NextRunAt == nil || sch.NextRunAt.After(now) {
			return nil, errNoChange
		}
		if s.deps.SessionOff(ctx, sch.SessionID) {
			// Scheduled tasks are off in this session: nothing fires.
			if final {
				return []Event{s.end(sch, EndExpired, "", now)}, nil
			}
			return nil, errNoChange
		}
		if sch.Wakeup() && s.deps.SessionBusy != nil && s.deps.SessionBusy(ctx, sch.SessionID) {
			// Claude Code 2.1.337 fires no scheduled task while a turn
			// runs (the scheduler's check returns at once while the
			// session is loading) and fires the due ones when the
			// session goes idle. A wake-up therefore stays pending, not
			// queued, during a turn: an interrupt of that turn cancels
			// it (CancelWakeups) instead of starting it.
			return nil, errNoChange
		}
		if sch.LastTurnID != "" && s.deps.TurnQueued != nil && s.deps.TurnQueued(ctx, sch.LastTurnID) {
			// The previous run has not even started: do not pile up.
			skipped = true
			sch.SkippedCount++
			s.advance(sch, now)
			return nil, nil
		}
		claimed = true
		sch.RunCount++
		sch.LastRunAt = &now
		s.advance(sch, now)
		return nil, nil
	})
	if err != nil {
		if !errors.Is(err, ErrNotFound) && ctx.Err() == nil {
			s.log.Warn("scheduler: claim", "schedule", id, "err", err)
		}
		return false
	}
	if !claimed || skipped {
		return false
	}

	// 2. Inject. No transaction is open here.
	prompt := sch.Prompt
	if s.deps.Expand != nil {
		prompt = s.deps.Expand(ctx, sch.SessionID, prompt)
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = EmptyPromptText
	}
	// The prompt is the turn's text as it is (Claude Code 2.1.354, live);
	// what started the turn is in its metadata.
	kind := KindScheduled
	if sch.Kind == KindOnce && sch.CreatedBy == CreatedByAgent {
		kind = KindWakeup
	}
	turnID, enqErr := s.deps.Enqueue(ctx, sch.SessionID, prompt, SourceSchedule, map[string]string{
		MetaKind: kind, MetaScheduleID: sch.ID,
	})
	if enqErr != nil && (errors.Is(enqErr, ErrShuttingDown) || ctx.Err() != nil) {
		// The daemon is stopping, which is not the schedule's fault: give
		// the run back so the next start sees it as due while the daemon
		// was down (a one-shot is missed with a notice, a recurring
		// schedule skips it) instead of ending the schedule.
		s.unclaim(ctx, id, sch.RunCount, prevNext, prevLast)
		return false
	}

	if final && enqErr == nil {
		if _, err := s.deps.Enqueue(ctx, sch.SessionID, FinalRunNotice(sch, s.cfg.DefaultExpiry), SourceSchedule, map[string]string{
			MetaKind: kind, MetaScheduleID: sch.ID,
		}); err != nil {
			s.log.Warn("scheduler: last-run note", "schedule", id, "err", err)
		}
	}

	// 3. Record the outcome with its durable event.
	_, err = s.mutate(ctx, id, func(cur *Schedule) ([]Event, error) {
		if enqErr != nil {
			if cur.Ended() {
				return nil, errNoChange
			}
			// The session cannot take inputs (archived, failed, paused):
			// a schedule nobody can run is ended, not retried forever.
			return []Event{s.end(cur, EndFailed, enqErr.Error(), now)}, nil
		}
		cur.LastTurnID = turnID
		payload := map[string]any{
			"schedule_id": cur.ID, "session_id": cur.SessionID, "turn_id": turnID, "run_count": cur.RunCount,
		}
		evs := []Event{{Type: EventFired, Payload: payload}}
		if final && !cur.Ended() {
			evs = append(evs, s.end(cur, EndExpired, DetailFinalRun, now))
		} else if !cur.Ended() && cur.MaxRuns > 0 && cur.RunCount >= cur.MaxRuns {
			evs = append(evs, s.end(cur, EndCompleted, "", now))
		} else if cur.NextRunAt != nil && !cur.Ended() {
			payload["next_run_at"] = cur.NextRunAt.Format(time.RFC3339Nano)
		}
		return evs, nil
	})
	if err != nil && !errors.Is(err, ErrNotFound) && ctx.Err() == nil {
		s.log.Warn("scheduler: record run", "schedule", id, "err", err)
	}
	if enqErr != nil {
		s.log.Info("scheduler: schedule ended, input not accepted", "schedule", id, "err", enqErr)
		return false
	}
	return true
}

// unclaim reverts a claim whose input could not be delivered because
// the daemon is stopping.
func (s *Service) unclaim(ctx context.Context, id string, runCount int, next, last *time.Time) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := s.mutate(rctx, id, func(cur *Schedule) ([]Event, error) {
		if cur.Ended() || cur.RunCount != runCount {
			return nil, errNoChange
		}
		cur.RunCount--
		cur.NextRunAt, cur.LastRunAt = next, last
		return nil, nil
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.log.Warn("scheduler: give back a run at shutdown", "schedule", id, "err", err)
	}
}

// advance moves next_run_at past now. Runs missed while the daemon was
// down are not made up: the schedule fires once and continues from now.
func (s *Service) advance(sch *Schedule, now time.Time) {
	if sch.Kind == KindOnce {
		sch.NextRunAt = nil
		return
	}
	sch.NextRunAt = s.nextRun(sch, now)
}

// end marks the schedule ended and returns its durable event.
func (s *Service) end(sch *Schedule, reason, detail string, now time.Time) Event {
	sch.Enabled, sch.NextRunAt = false, nil
	sch.EndReason, sch.EndDetail, sch.EndedAt = reason, detail, &now
	payload := map[string]any{
		"schedule_id": sch.ID, "session_id": sch.SessionID, "reason": reason, "run_count": sch.RunCount,
	}
	if detail != "" {
		payload["detail"] = detail
	}
	return Event{Type: EventEnded, Payload: payload}
}
