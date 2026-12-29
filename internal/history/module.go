package history

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/artifacts"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// ModuleName is the application module name of the history area.
const ModuleName = "history"

// Session config keys (session.configure) overriding history.auto_compact
// and history.auto_compact_ratio.
const (
	ConfigAutoCompact      = "auto_compact"
	ConfigAutoCompactRatio = "auto_compact_ratio"
)

func init() {
	application.RegisterModule(ModuleName, func() application.Module { return New() })
}

// Module is the history area: compaction (manual, ranged, automatic),
// context accounting, file pre-image snapshots, rewind and fork, change
// listings, export, side questions, live tool-output tails and the
// session.snapshot assembly. Its state is in SQLite (migrations 0006 and
// 0007); the in-memory parts (tails, calibration, running side queries)
// are caches that a restart may lose.
type Module struct {
	svc   *application.Services
	cfg   config.History
	snap  *Snapshotter
	tails *TailStore

	hist   sqlite.HistoryRepo
	snaps  sqlite.SnapshotRepo
	inputs sqlite.InputRepo

	mu sync.Mutex
	// pending maps "turn/call" to the snapshot rows awaiting their post
	// state (set by the AfterToolCall hook).
	pending map[string][]pendingSnap
	// calib is the last provider-reported context size per session.
	calib map[string]calibration
	// anchors are the usage anchors of the last two responses per
	// session (readroom.go).
	anchors map[string]anchorPair
	// counts keeps the answers of /context's token counts by what was
	// counted (context_count.go).
	counts map[string]int
	// autoAt remembers the iteration of the last automatic compaction per
	// turn (at most one per model call).
	autoAt map[string]int
	// track is the automatic compaction state of each running turn.
	track map[string]*autoTrack
	// queries are the running side queries by id.
	queries map[string]*sideQuery
	// pre is the background compaction summary held per session
	// (precompute.go); idle the armed idle compaction per session
	// (idle.go); closed is set by Close.
	pre    map[string]*precomputed
	idle   map[string]*idleTimer
	closed bool
	// reqAt is the time of each session's latest model request.
	reqAt map[string]time.Time
	// loads is what loads with every request of each session since its
	// last compaction (loadraise.go).
	loads map[string]loadTrack
	// raiseTold is the raised window last told to each session
	// (session.context_window_raised), until its next compaction.
	raiseTold map[string]int64
	// push is the pushed context level (context_push.go).
	push *contextPusher
}

type pendingSnap struct {
	id, rel string
}

// responseAnchor is what a response's usage says of the context: its
// prompt and output tokens, and how many messages its request had.
type responseAnchor struct {
	total    int64
	messages int
}

// anchorPair keeps the anchors of a session's last two responses
// (readroom.go: the calls of a response are measured from the response
// before it).
type anchorPair struct {
	last, prev       responseAnchor
	hasLast, hasPrev bool
}

// calibration is the real input size of a session's last model call and
// the estimate of the request that produced it.
type calibration struct {
	real     int64
	estimate int64
	turnID   string
}

// New builds an unattached module (Init wires it).
func New() *Module {
	return &Module{
		pending: map[string][]pendingSnap{},
		calib:   map[string]calibration{},
		anchors: map[string]anchorPair{},
		autoAt:  map[string]int{},
		track:   map[string]*autoTrack{},
		queries: map[string]*sideQuery{},
		pre:     map[string]*precomputed{},
		idle:    map[string]*idleTimer{},
		reqAt:   map[string]time.Time{},
	}
}

// Name implements application.Module.
func (m *Module) Name() string { return ModuleName }

// Init registers the loop hooks, the compaction turn runner and the
// auto_compact session key.
func (m *Module) Init(s *application.Services) error {
	m.svc = s
	if cfg := s.Config(); cfg != nil {
		m.cfg = cfg.History
	}
	m.snap = &Snapshotter{Blobs: artifactBlobs{s.Artifacts()}, MaxFileBytes: m.cfg.EffectiveSnapshotMaxFileBytes()}
	m.tails = NewTailStore(m.cfg.TailBytes, m.cfg.TailCalls)

	s.AddHooks(&agent.Hooks{
		ItemMappers:     map[conversation.ItemType]agent.ItemMapper{ItemCompaction: MapCompaction},
		HistoryViews:    []agent.HistoryView{compactionView},
		BeforeModelCall: []func(context.Context, *agent.CallState) error{m.autoCompact},
		AfterModelCall:  []func(context.Context, *agent.CallState, *agent.ModelResult){m.recordCalibration, m.noteRequest},
		ReadRoom:        []func(context.Context, *agent.CallState) (int64, bool){m.readRoom},
		OnPromptTooLong: []func(context.Context, *agent.CallState, providers.TooLong, error) bool{m.reactiveCompact},
		BeforeToolCall:  []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){m.beforeTool},
		AfterToolCall:   []func(context.Context, *agent.ToolCallInfo, *tools.Result){m.afterTool},
		ToolEvents:      []agent.ToolEventHook{m.toolEvent},
		OnTurnEnd:       []func(context.Context, agent.TurnEnd){m.turnEnd, m.armIdle},
		Notices: []agent.Notice{
			{Kind: NoticeRestoredFiles, Order: agent.NoticeOrderRestoredFiles, Build: m.restoredFilesNotice},
			{Kind: NoticeRapidRefill, Order: agent.NoticeOrderRapidRefill, Build: m.rapidRefillNotice},
		},
	})
	m.initContextPush()
	s.RegisterTurnRunner(KindCompaction, m.runCompaction)
	s.SetAgentForker(m.copyForAgentFork)
	s.SetSessionBrancher(func(ctx context.Context, sessionID, atItemID string) (string, error) {
		res, err := m.Fork(ctx, ForkOptions{SessionID: sessionID, AtItemID: atItemID})
		if err != nil {
			return "", err
		}
		return res.Session.ID, nil
	})
	s.SetCompactionLookup(m.latestCompaction)
	s.RegisterConfigValidator(ConfigAutoCompact, func(_ context.Context, c application.ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf("auto_compact must be \"true\", \"false\" or \"\" (daemon default)")
	})
	s.RegisterConfigValidator(ConfigAutoCompactRatio, func(_ context.Context, c application.ConfigCheck) error {
		if c.Value == "" {
			return nil
		}
		if _, ok := parseRatio(c.Value); !ok {
			return fmt.Errorf("auto_compact_ratio must be a number in (0, 1], or \"\" (daemon default)")
		}
		return nil
	})
	return nil
}

// parseRatio reads a session's auto_compact_ratio ("0.8"; also "80%").
func parseRatio(v string) (float64, bool) {
	v = strings.TrimSpace(v)
	pct := strings.HasSuffix(v, "%")
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	if err != nil {
		return 0, false
	}
	if pct {
		f /= 100
	}
	return f, f > 0 && f <= 1
}

// Recover converts the steering input of turns a restart interrupted into
// queued turns (before queued turns drain).
func (m *Module) Recover(ctx context.Context) error {
	return m.svc.RecoverSteerInputs(ctx)
}

// Close cancels running side queries, background summaries and idle
// compaction timers.
func (m *Module) Close(context.Context) error {
	m.closeContextPush()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, q := range m.queries {
		q.cancel()
	}
	for _, p := range m.pre {
		p.cancel()
	}
	for _, t := range m.idle {
		t.timer.Stop()
	}
	return nil
}

// Tails exposes the live tool-output tails (tool.output_tail).
func (m *Module) Tails() *TailStore { return m.tails }

// From returns the history module of a daemon, or nil when it is not
// linked.
func From(s *application.Services) *Module {
	if s == nil {
		return nil
	}
	mod, _ := s.Module(ModuleName).(*Module)
	return mod
}

// compactionView is the loop's history view: the latest compactions
// replace the ranges they summarise.
func compactionView(_ context.Context, _ string, items []conversation.Item) ([]conversation.Item, error) {
	return View(items), nil
}

// artifactBlobs adapts the artifact store to BlobStore.
type artifactBlobs struct{ store *artifacts.Store }

func (b artifactBlobs) Put(ctx context.Context, sessionID string, data []byte, contentType string) (string, error) {
	if b.store == nil {
		return "", fmt.Errorf("history: no artifact store")
	}
	ref, err := b.store.Put(ctx, sessionID, data, contentType)
	if err != nil {
		return "", err
	}
	return ref.ID, nil
}

func (b artifactBlobs) Get(ctx context.Context, id string) ([]byte, error) {
	if b.store == nil {
		return nil, fmt.Errorf("history: no artifact store")
	}
	data, _, err := b.store.ReadAll(ctx, id)
	return data, err
}

func (m *Module) callKey(turnID, callID string) string { return turnID + "/" + callID }

// turnEnd forgets per-turn bookkeeping.
func (m *Module) turnEnd(_ context.Context, e agent.TurnEnd) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.autoAt, e.TurnID)
	delete(m.track, e.TurnID)
	prefix := e.TurnID + "/"
	for k := range m.pending {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			delete(m.pending, k)
		}
	}
}

// decodeMap reads a JSON object (nil on failure).
func decodeMap(raw json.RawMessage) map[string]any {
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}
