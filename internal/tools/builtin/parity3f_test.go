package builtin

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// schedMem is a scheduler.Store in memory.
type schedMem struct {
	mu   sync.Mutex
	rows map[string]scheduler.Schedule
}

func (m *schedMem) Insert(_ context.Context, s *scheduler.Schedule, _ ...scheduler.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[s.ID] = *s
	return nil
}
func (m *schedMem) Update(_ context.Context, s *scheduler.Schedule, _ ...scheduler.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.Version++
	m.rows[s.ID] = *s
	return nil
}
func (m *schedMem) Delete(_ context.Context, s *scheduler.Schedule, _ ...scheduler.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, s.ID)
	return nil
}
func (m *schedMem) Get(_ context.Context, id string) (*scheduler.Schedule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.rows[id]
	if !ok {
		return nil, scheduler.ErrNotFound
	}
	return &s, nil
}
func (m *schedMem) List(_ context.Context, sessionID string) ([]*scheduler.Schedule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*scheduler.Schedule
	for _, s := range m.rows {
		if sessionID == "" || s.SessionID == sessionID {
			out = append(out, &s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}
func (m *schedMem) Due(context.Context, time.Time) ([]*scheduler.Schedule, error) { return nil, nil }
func (m *schedMem) PruneEnded(context.Context, time.Time) (int, error)            { return 0, nil }

func newSched(t *testing.T) *scheduler.Service {
	t.Helper()
	svc, err := scheduler.New(scheduler.Config{}, scheduler.Deps{
		Store:   &schedMem{rows: map[string]scheduler.Schedule{}},
		Enqueue: func(context.Context, string, string, string, map[string]string) (string, error) { return "trn_1", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// BG-23: ScheduleWakeup's result carries Claude Code's output fields
// (scheduledFor in Unix milliseconds, clampedDelaySeconds, wasClamped;
// on stop also stopped and cancelledWakeups).
func TestScheduleWakeupResultShape(t *testing.T) {
	svc := newSched(t)
	w := &scheduleWakeup{svc: svc, sessionID: "ses_1"}
	before := time.Now()
	res, err := w.Execute(context.Background(), []byte(`{"delaySeconds":5,"reason":"r","prompt":"check"}`))
	if err != nil || res.IsError {
		t.Fatalf("%+v %v", res, err)
	}
	at, _ := res.Data["scheduledFor"].(int64)
	want := before.Add(60 * time.Second).UnixMilli()
	if at < want-1000 || at > want+5000 || res.Data["clampedDelaySeconds"] != int64(60) || res.Data["wasClamped"] != true {
		t.Fatalf("data: %+v (want scheduledFor near %d)", res.Data, want)
	}
	if !strings.Contains(res.Output, " (clamped to 60s from your requested value)") {
		t.Fatalf("output: %s", res.Output)
	}
	res, _ = w.Execute(context.Background(), []byte(`{"delaySeconds":90,"reason":"r","prompt":"check"}`))
	if res.Data["clampedDelaySeconds"] != int64(90) || res.Data["wasClamped"] != false {
		t.Fatalf("unclamped data: %+v", res.Data)
	}
	res, _ = w.Execute(context.Background(), []byte(`{"stop":true}`))
	if res.Data["scheduledFor"] != int64(0) || res.Data["clampedDelaySeconds"] != int64(0) || res.Data["wasClamped"] != false ||
		res.Data["stopped"] != true || res.Data["cancelledWakeups"] != 1 {
		t.Fatalf("stop data: %+v", res.Data)
	}
}

// BG-22: the cron tools give Claude Code's 8-character job ids, the
// job's shifted next run, and Claude Code's output fields.
func TestCronToolIDsAndJitter(t *testing.T) {
	svc := newSched(t)
	c := &cronCreate{cronBase{svc: svc, sessionID: "ses_1"}}
	res, err := c.Execute(context.Background(), []byte(`{"cron":"7 * * * *","prompt":"check the build"}`))
	if err != nil || res.IsError {
		t.Fatalf("%+v %v", res, err)
	}
	id, _ := res.Data["id"].(string)
	if !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(id) {
		t.Fatalf("job id %q is not 8 hexadecimal characters", id)
	}
	sch, err := svc.Get(context.Background(), id)
	if err != nil || sch.NextRunAt == nil {
		t.Fatalf("%+v %v", sch, err)
	}
	// Up to half the hour late, by the id's fraction.
	shift := time.Duration(sch.NextRunAt.In(time.Local).Minute()-7)*time.Minute + time.Duration(sch.NextRunAt.Second())*time.Second
	want := time.Duration(scheduler.JitterFrac(id) * 0.5 * float64(time.Hour))
	if (shift - want).Abs() > time.Second {
		t.Fatalf("shift %s, want %s (id %s)", shift, want, id)
	}
	if res.Data["nextFireAt"] != sch.NextRunAt.UnixMilli() || res.Data["humanSchedule"] == nil || res.Data["maxAgeMs"] != int64(2592000000) {
		t.Fatalf("data: %+v", res.Data)
	}
	if !strings.Contains(res.Output, "Scheduled recurring job "+id+" (") || !strings.Contains(res.Output, " Next run: ") {
		t.Fatalf("output: %s", res.Output)
	}
}

// CLAUDE_CODE_DISABLE_CRON: CronCreate is not offered; CronList and
// CronDelete stay while the session has a job, and CronList says the
// jobs will not run.
func TestCronToolsDisabled(t *testing.T) {
	svc := newSched(t)
	off := false
	opts := ScheduleToolOptions{Disabled: func(context.Context, string) bool { return off }}
	names := func() string {
		var out []string
		for _, tl := range ScheduleTools(svc, SessionInfo{SessionID: "ses_1"}, opts) {
			out = append(out, tl.Definition().Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(); got != "ScheduleWakeup CronCreate CronList CronDelete" {
		t.Fatalf("tools: %s", got)
	}
	off = true
	if got := names(); got != "ScheduleWakeup" {
		t.Fatalf("tools with the switch and no job: %s", got)
	}
	// S346-30: ScheduleWakeup stays offered and refuses with Claude Code's text.
	wake := ScheduleTools(svc, SessionInfo{SessionID: "ses_1"}, opts)[0]
	if res, err := wake.Execute(context.Background(), []byte(`{"delaySeconds":120,"reason":"r","prompt":"check"}`)); err != nil || !res.IsError ||
		res.Output != "Scheduled tasks are turned off in this session, so no wakeup was scheduled. Reminders and timed check-ins aren't available here." {
		t.Fatalf("ScheduleWakeup with scheduled tasks off: %v %+v", err, res)
	}
	if list, _ := svc.List(context.Background(), "ses_1", false); len(list) != 0 {
		t.Fatalf("a wakeup was scheduled: %v", list)
	}
	if res, _ := wake.Execute(context.Background(), []byte(`{"stop":true}`)); res.IsError {
		t.Fatalf("stop with scheduled tasks off: %+v", res)
	}
	if _, err := svc.Create(context.Background(), scheduler.CreateSpec{SessionID: "ses_1", Prompt: "p", Cron: "7 * * * *", CreatedBy: scheduler.CreatedByAgent, ID: "0a0b0c0d"}); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "ScheduleWakeup CronList CronDelete" {
		t.Fatalf("tools with the switch and a job: %s", got)
	}
	l := &cronList{cronBase{svc: svc, sessionID: "ses_1", disabled: opts.Disabled}}
	res, _ := l.Execute(context.Background(), []byte(`{}`))
	if !strings.HasPrefix(res.Output, "Scheduled tasks are turned off in this session, so these jobs will not run here. CronDelete can remove them.\n0a0b0c0d — ") ||
		strings.Contains(res.Output, "next run") {
		t.Fatalf("CronList: %s", res.Output)
	}
}

// CLAUDE_CODE_DISABLE_BACKGROUND_TASKS: Bash has no run_in_background,
// runs a call that sends it in the foreground, and blocks no sleep.
func TestBashWithoutBackgroundTasks(t *testing.T) {
	sh := &executeShell{cfg: ShellConfig{Runner: stubRunner{}, NoBackground: true}}
	def := sh.Definition()
	if strings.Contains(def.Description, "run_in_background") || strings.Contains(string(def.InputSchema), "run_in_background") {
		t.Fatalf("run_in_background is still offered:\n%s\n%s", def.Description, def.InputSchema)
	}
	in, _ := json.Marshal(map[string]any{"command": "sleep 30"})
	if got := sh.Validate(context.Background(), in); got != "" {
		t.Fatalf("sleep blocked: %s", got)
	}
}

// BG-07, BG-08: in a session nobody watches the Bash tool states the
// background time limit with Claude Code's sentences.
func TestBashBackgroundLimitTexts(t *testing.T) {
	sh := &executeShell{cfg: ShellConfig{Runner: stubRunner{}, BackgroundLimit: 30 * time.Minute, BackgroundMax: 2 * time.Hour}}
	def := sh.Definition()
	if !strings.Contains(def.Description, "re-invokes you when it exits. With it, `timeout` is how long the command may run in the background (default 1800000, max 7200000); at that limit it is stopped and you are re-invoked. No `&` needed.") {
		t.Fatalf("description:\n%s", def.Description)
	}
	if !strings.Contains(string(def.InputSchema), "Set to true to run this command in the background. With it, `timeout` limits how long the command may run in the background before it is stopped (default 1800000 ms, max 7200000 ms). A longer `timeout` is cut to the max. If a command needs longer, say so before starting it, or run it as steps that each fit. The user can raise the longest `timeout` allowed with BASH_MAX_TIMEOUT_MS in Claude Code's environment or settings; exporting it in a shell command has no effect.") {
		t.Fatalf("schema:\n%s", def.InputSchema)
	}
	if d := (&executeShell{cfg: ShellConfig{Runner: stubRunner{}}}).Definition(); strings.Contains(d.Description, "how long the command may run in the background") {
		t.Fatal("a watched session states a background limit")
	}
	bg := &BackgroundProcess{ID: "bash_1", LogPath: "/tmp/x.output", Limit: 30 * time.Minute, After: time.Second, Auto: true, Timeout: time.Second}
	if got := backgroundedText(bg, ""); !strings.Contains(got, "You will be notified when it completes. If it is still running after 30m in the background, it will be stopped and you will be notified.") {
		t.Fatalf("moved text: %s", got)
	}
	bg.ForMessage, bg.Auto = true, false
	if got := backgroundedText(bg, ""); !strings.Contains(got, "If it is still running after 30m in the background (plus the timeout it was started with, up to the background maximum), it will be stopped and you will be notified.") {
		t.Fatalf("moved-for-message text: %s", got)
	}
}

// BG-07: a background command whose `timeout` is over the background
// maximum runs with the maximum, and its result says so in Claude Code
// 2.1.341's backgroundTimeoutCutToMs; a timeout within it sets nothing.
func TestBashBackgroundTimeoutCut(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sh := &executeShell{ws: ws, cfg: ShellConfig{Runner: stubRunner{}, BackgroundLimit: 30 * time.Minute, BackgroundMax: 2 * time.Hour}}
	ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_1", CallID: "c1"})
	for timeout, want := range map[float64]any{9000000: int64(7200000), 60000: nil} {
		in, _ := json.Marshal(map[string]any{"command": "true", "run_in_background": true, "timeout": timeout})
		res, err := sh.Execute(ctx, in)
		if err != nil || res.IsError {
			t.Fatalf("timeout %v: %v %+v", timeout, err, res)
		}
		if got := res.Data["backgroundTimeoutCutToMs"]; got != want {
			t.Errorf("timeout %v: backgroundTimeoutCutToMs = %v, want %v", timeout, got, want)
		}
	}
}
