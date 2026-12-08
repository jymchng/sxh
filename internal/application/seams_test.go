package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// funcModule is a Module whose Init is a closure.
type funcModule struct {
	name string
	init func(*application.Services) error
}

func (m funcModule) Name() string                       { return m.name }
func (m funcModule) Init(s *application.Services) error { return m.init(s) }
func (m funcModule) Recover(context.Context) error      { return nil }
func (m funcModule) Close(context.Context) error        { return nil }
func modWith(f func(*application.Services) error) funcModule {
	return funcModule{name: "seam", init: f}
}

func waitTurn(t *testing.T, app *application.Services, sessionID, turnID string) *turn.Turn {
	t.Helper()
	var tr *turn.Turn
	waitForApp(t, 10*time.Second, "turn "+turnID+" terminal", func() bool {
		got, err := app.TurnGet(context.Background(), sessionID, turnID)
		if err == nil {
			tr = got
		}
		return err == nil && got.Status.Terminal()
	})
	return tr
}

// Usage/cost seam: AfterModelCall runs before usage.recorded is emitted
// (it can adjust Usage), and a commit hook enriches the payload and
// writes its own row in the same transaction; a failing hook aborts the
// commit.
func TestCommitHookAndUsageOrdering(t *testing.T) {
	var commits atomic.Int64
	app := newServicesWith(t, nil, modWith(func(s *application.Services) error {
		s.AddHooks(&agent.Hooks{AfterModelCall: []func(context.Context, *agent.CallState, *agent.ModelResult){
			func(_ context.Context, _ *agent.CallState, res *agent.ModelResult) {
				if res.Usage != nil {
					res.Usage.OutputTokens = 999
				}
			},
		}})
		s.Events().RegisterCommitHook(event.UsageRecorded, func(ctx context.Context, r sqlite.Runner, sessionID string, p map[string]any) error {
			out, err := p["output_tokens"].(json.Number).Int64()
			if err != nil {
				return err
			}
			if _, err := r.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS seam_usage(session_id TEXT, output INTEGER)`); err != nil {
				return err
			}
			if _, err := r.ExecContext(ctx, `INSERT INTO seam_usage VALUES(?,?)`, sessionID, out); err != nil {
				return err
			}
			commits.Add(1)
			p["cost_micro_usd"] = out * 2
			p["priced"] = true
			return nil
		})
		s.Events().RegisterCommitHook("test.abort", func(context.Context, sqlite.Runner, string, map[string]any) error {
			return errors.New("refused")
		})
		return nil
	}))
	ctx := context.Background()
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"hi"}, Usage: providers.Usage{InputTokens: 10, OutputTokens: 5}})
	sess, _ := app.SessionCreate(ctx, "usage", filepath.Join(t.TempDir(), "ws"), "")
	tr, err := app.TurnSubmit(ctx, sess.ID, "go", "")
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, app, sess.ID, tr.ID)
	evs := eventsOf(t, app, sess.ID, event.UsageRecorded)
	if len(evs) != 1 {
		t.Fatalf("usage.recorded: %+v", evs)
	}
	u := evs[0]
	if u["output_tokens"] != float64(999) || u["cost_micro_usd"] != float64(1998) || u["priced"] != true || u["item_id"] == "" {
		t.Fatalf("usage payload not enriched after AfterModelCall: %+v", u)
	}
	var rows int
	if err := app.DB().SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM seam_usage WHERE session_id = ? AND output = 999`, sess.ID).Scan(&rows); err != nil || rows != 1 || commits.Load() != 1 {
		t.Fatalf("hook row: %d %v (commits %d)", rows, err, commits.Load())
	}

	before := len(eventsOf(t, app, sess.ID))
	if err := app.Events().Durable(ctx, sess.ID, "test.abort", map[string]any{"x": 1}); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("aborting hook: %v", err)
	}
	if after := len(eventsOf(t, app, sess.ID)); after != before {
		t.Fatalf("aborted commit appended events: %d -> %d", before, after)
	}
}

// Effort levels are an extension point (xhigh accepted by default) and
// validators see the whole change set and the caller.
func TestConfigureEffortCrossKeyAndCaller(t *testing.T) {
	var mu sync.Mutex
	var seen []application.Caller
	app := newServicesWith(t, nil, modWith(func(s *application.Services) error {
		s.RegisterEffortLevel("ultra")
		s.RegisterConfigValidator(application.ConfigModel, func(ctx context.Context, c application.ConfigCheck) error {
			if caller, ok := application.CallerFrom(ctx); ok {
				mu.Lock()
				seen = append(seen, caller)
				mu.Unlock()
			}
			if c.Value == "deep-model" && c.Effective(application.ConfigEffort) != "max" {
				return fmt.Errorf("deep-model needs effort max (effective %q)", c.Effective(application.ConfigEffort))
			}
			return nil
		})
		return nil
	}))
	ctx := context.Background()
	sess, _ := app.SessionCreate(ctx, "cfg", filepath.Join(t.TempDir(), "ws"), "")
	for _, lvl := range []string{"xhigh", "ultra", "low"} {
		if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"effort": lvl}, "me"); err != nil {
			t.Fatalf("effort %s: %v", lvl, err)
		}
	}
	if got := app.EffortLevels(); strings.Join(got, ",") != "low,medium,high,xhigh,max,ultra" {
		t.Fatalf("effort levels: %v", got)
	}
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{"model": "deep-model"}, "me"); !errors.Is(err, application.ErrInvalidConfig) {
		t.Fatalf("cross-key check against current effort must reject: %v", err)
	}
	cctx := application.WithCaller(ctx, application.Caller{ClientID: "cli-1", Role: attachment.Admin, SessionID: sess.ID})
	got, err := app.SessionConfigure(cctx, sess.ID, map[string]string{"model": "deep-model", "effort": "max"}, "me")
	if err != nil || got.Config["model"] != "deep-model" {
		t.Fatalf("same-call effort must satisfy the model validator: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0].ClientID != "cli-1" || seen[0].Role != attachment.Admin {
		t.Fatalf("validator caller: %+v", seen)
	}
}

// Turn-start hooks can block a turn (no trace in history) or add
// context that reaches the model with the user message.
func TestTurnStartHookBlocksAndAddsContext(t *testing.T) {
	app := newServicesWith(t, nil, modWith(func(s *application.Services) error {
		s.RegisterTurnStartHook(func(_ context.Context, ts application.TurnStart) (application.TurnStartDecision, error) {
			switch ts.Input {
			case "forbidden":
				return application.TurnStartDecision{Block: true, Reason: "policy says no"}, nil
			case "explode":
				return application.TurnStartDecision{}, errors.New("hook crashed")
			}
			return application.TurnStartDecision{AdditionalContext: "context for " + ts.Input + " from " + ts.Source}, nil
		})
		return nil
	}))
	ctx := context.Background()
	f := fakeOf(t, app)
	sess, _ := app.SessionCreate(ctx, "tsh", filepath.Join(t.TempDir(), "ws"), "")

	blocked, err := app.TurnSubmit(ctx, sess.ID, "forbidden", "")
	if err != nil {
		t.Fatal(err)
	}
	if tr := waitTurn(t, app, sess.ID, blocked.ID); tr.Status != turn.Cancelled || tr.Error != "blocked: policy says no" {
		t.Fatalf("blocked turn: %s %q", tr.Status, tr.Error)
	}
	failed, _ := app.TurnSubmit(ctx, sess.ID, "explode", "")
	if tr := waitTurn(t, app, sess.ID, failed.ID); tr.Status != turn.Failed || !strings.Contains(tr.Error, "hook crashed") {
		t.Fatalf("hook error turn: %s %q", tr.Status, tr.Error)
	}
	if msgs := userMessages(t, app, sess.ID); len(msgs) != 0 {
		t.Fatalf("blocked/failed turns left user messages: %v", msgs)
	}

	ok, err := app.TurnSubmit(ctx, sess.ID, "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	if tr := waitTurn(t, app, sess.ID, ok.ID); tr.Status != turn.Completed {
		t.Fatalf("allowed turn: %s %q", tr.Status, tr.Error)
	}
	items, _ := app.ConversationList(ctx, sess.ID, 0, 0)
	var types []string
	for _, it := range items {
		types = append(types, string(it.Type))
	}
	if len(types) < 2 || types[0] != string(conversation.UserMessage) || types[1] != string(conversation.Context) {
		t.Fatalf("items: %v", types)
	}
	reqs := f.Requests()
	// The turn input comes first, then the hook's context block.
	last := reqs[len(reqs)-1].Messages[0]
	n := len(last.Blocks)
	if last.Role != providers.RoleUser || n < 2 {
		t.Fatalf("model request user message: %+v", last)
	}
	if tb, _ := last.Blocks[n-1].(providers.TextBlock); tb.Text != "context for hello from user" {
		t.Fatalf("context block: %+v", last.Blocks[n-1])
	}
}

// Event listeners see committed durable events; create checks gate
// session creation with coded errors.
func TestEventListenerAndSessionCreateCheck(t *testing.T) {
	created := make(chan events.Envelope, 4)
	app := newServicesWith(t, nil, modWith(func(s *application.Services) error {
		s.OnEvent(event.SessionCreated, func(_ context.Context, env events.Envelope) { created <- env })
		s.RegisterSessionCreateCheck(func(_ context.Context, o application.CreateOptions) error {
			if strings.Contains(o.WorkspacePath, "untrusted") {
				return application.NewCodedError(-32006, "untrusted_workspace", map[string]any{"path": o.WorkspacePath})
			}
			return nil
		})
		return nil
	}))
	ctx := context.Background()
	_, err := app.SessionCreate(ctx, "no", filepath.Join(t.TempDir(), "untrusted"), "")
	var coded *application.CodedError
	if !errors.As(err, &coded) || coded.Code != -32006 {
		t.Fatalf("create check: %v", err)
	}
	sess, err := app.SessionCreate(ctx, "yes", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case env := <-created:
		if env.SessionID != sess.ID || env.Type != event.SessionCreated {
			t.Fatalf("listener got %+v", env)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listener never saw session.created")
	}
	select {
	case env := <-created:
		t.Fatalf("rejected session reached listeners: %+v", env)
	case <-time.After(100 * time.Millisecond):
	}
}

var registeredInits sync.Map

func init() {
	application.RegisterModule("zz-test-registered", func() application.Module {
		return funcModule{name: "zz-test-registered", init: func(s *application.Services) error {
			registeredInits.Store(s, true)
			return nil
		}}
	})
}

// Modules in their own packages register a factory from init().
func TestRegisteredModuleFactories(t *testing.T) {
	app := newServicesWith(t, nil)
	if app.Module("zz-test-registered") == nil {
		t.Fatal("registered module not initialized")
	}
	if _, ok := registeredInits.Load(app); !ok {
		t.Fatal("factory module Init not called with this daemon's services")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate RegisterModule must panic")
		}
	}()
	application.RegisterModule("zz-test-registered", func() application.Module { return nil })
}
