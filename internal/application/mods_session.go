package application

// The session events of mods (session.state, session.stop,
// session.attach, session.detach, session.receive, session.compact,
// session.measure), the prompt.context event and the agent events
// (agent.spawn, agent.report), raised from one-line seams in the
// daemon's hot files. Each first checks that the session's mods hook the
// event (Hooked), so a session without mods runs as before.

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/jsrt"
	modev "github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// modsHooked returns the open host of a session's tree when it hooks
// event (nil otherwise), and the agent id of a child session.
func (s *Services) modsHooked(ctx context.Context, sessionID, name string) (*modRoot, string) {
	r, agentID := s.modRoot(ctx, sessionID, false)
	if r == nil || r.h == nil || !r.h.Hooked(name) {
		return nil, ""
	}
	return r, agentID
}

// --- session.state ---------------------------------------------------

// sessionStateOf maps a daemon event to session.state: status and what
// the session waits on.
var sessionStateOf = map[string][2]string{
	event.TurnStarted:          {"busy", ""},
	event.TurnResumed:          {"busy", ""},
	event.PermissionApproved:   {"busy", ""},
	event.PermissionDenied:     {"busy", ""},
	event.InteractionAnswered:  {"busy", ""},
	event.InteractionCancelled: {"busy", ""},
	event.PermissionRequested:  {"waiting", "permission prompt"},
	event.InteractionRequested: {"waiting", "input needed"},
	event.TurnCompleted:        {"idle", ""},
	event.TurnFailed:           {"idle", ""},
	event.TurnCancelled:        {"idle", ""},
	event.TurnInterrupted:      {"idle", ""},
}

var lastState sync.Map // root session id -> "status/waitingFor"

func (m *modsModule) subscribeState() {
	for typ := range sessionStateOf {
		typ := typ
		m.s.OnEvent(typ, func(ctx context.Context, env events.Envelope) { m.stateChanged(ctx, env, typ) })
	}
}

func (m *modsModule) stateChanged(ctx context.Context, env events.Envelope, typ string) {
	st := sessionStateOf[typ]
	r, agentID := m.s.modsHooked(ctx, env.SessionID, "session.state")
	if r == nil || agentID != "" {
		return
	}
	if st[0] == "idle" {
		// A turn ended while others wait in the queue: still busy.
		if sess, err := m.s.SessionGet(ctx, r.sid()); err == nil && sess.CurrentTurnID != "" {
			return
		}
	}
	key := st[0] + "/" + st[1]
	if prev, ok := lastState.Load(r.sid()); ok && prev == key {
		return
	}
	lastState.Store(r.sid(), key)
	_, _ = r.h.Dispatch(ctx, host.Event{Name: "session.state", Input: modev.SessionState(st[0], st[1]),
		Core: func(_ context.Context, e host.Value) (host.Value, error) {
			return jsrt.NewObject("status", jsrt.StringField(e, "status")), nil
		}})
}

// --- session.attach / session.detach ---------------------------------

// modsAttached raises session.attach or session.detach for a client of
// a root session.
func (s *Services) modsAttached(ctx context.Context, sessionID, clientID string, attached bool) {
	name := "session.detach"
	if attached {
		name = "session.attach"
	}
	r, agentID := s.modsHooked(ctx, sessionID, name)
	if r == nil || agentID != "" {
		return
	}
	surface := "terminal"
	if r.headless {
		surface = "sdk"
	}
	e := modev.SessionAttach(surface, clientID)
	if !attached {
		e = modev.SessionDetach(surface, clientID, "detach")
	}
	_, _ = r.h.Dispatch(ctx, host.Event{Name: name, Input: e})
}

// --- session.stop ----------------------------------------------------

// modsStop raises session.stop when the person stops a running turn;
// core stops it. It reports whether the stop goes on (a hook that
// answers without next(e) keeps the turn running).
func (s *Services) modsStop(ctx context.Context, sessionID string, stop func() error) error {
	r, agentID := s.modsHooked(ctx, sessionID, "session.stop")
	if r == nil || agentID != "" {
		return stop()
	}
	var stopErr error
	_, err := r.h.Dispatch(ctx, host.Event{Name: "session.stop", Input: modev.SessionStop(true, "user", "client"),
		Core: func(context.Context, host.Value) (host.Value, error) {
			stopErr = stop()
			return jsrt.NewObject("isTurnRunning", stopErr != nil), stopErr
		}})
	if stopErr != nil {
		return stopErr
	}
	return err
}

// --- session.receive -------------------------------------------------

// ErrModsConsumed is a delivery a session.receive hook consumed.
var ErrModsConsumed = errors.New("consumed by a mod")

// modsReceive raises session.receive for a delivery that is about to be
// queued (a peer's message, a task notification, a scheduled prompt).
// It answers the text to queue; consumed when a hook took it.
func (s *Services) modsReceive(ctx context.Context, opts SubmitOptions) (string, error) {
	if opts.Source == SourceUser || opts.Source == "" || opts.Source == SourceShell || opts.Meta[MetaModsSubmitted] != "" {
		return opts.Input, nil
	}
	r, agentID := s.modsHooked(ctx, opts.SessionID, "session.receive")
	if r == nil {
		return opts.Input, nil
	}
	kind := promptOrigin(opts, r.headless).Kind
	switch kind {
	case "task-notification", "scheduled-trigger":
	case "peer":
		kind = "peer-send-message"
	default:
		kind = "unclassified"
	}
	res, err := r.h.Dispatch(ctx, host.Event{Name: "session.receive", Input: modev.SessionReceive(kind, opts.Input, agentID), AgentID: agentID,
		Core: func(_ context.Context, e host.Value) (host.Value, error) {
			return jsrt.NewObject("text", jsrt.StringField(e, "text")), nil
		}})
	if err != nil {
		return opts.Input, nil
	}
	text, consumed := modev.Received(res)
	if consumed {
		return "", ErrModsConsumed
	}
	return text, nil
}

// --- session.compact -------------------------------------------------

// modsCompaction raises session.compact ahead of a compaction, then the
// other compaction hooks (PreCompact): a hook's skip cancels it, and
// its instructions replace the summary instructions.
type modsCompaction struct {
	s    *Services
	next CompactionHooks
}

func (c modsCompaction) RunPreCompact(ctx context.Context, sessionID, turnID, trigger, instructions string) (string, bool, string) {
	if r, agentID := c.s.modsHooked(ctx, sessionID, "session.compact"); r != nil {
		msgs, _ := c.s.ModsMessages(ctx, sessionID, "")
		trig := trigger
		if trig == "" {
			trig = "manual"
		}
		res, err := r.h.Dispatch(ctx, host.Event{Name: "session.compact", Input: modev.SessionCompact(trig, agentID, instructions, msgs), AgentID: agentID,
			Core: func(_ context.Context, e host.Value) (host.Value, error) {
				o := jsrt.NewObject("messages", fieldOf(e, "messages"))
				if in := jsrt.StringField(e, "instructions"); in != "" {
					o.Set("instructions", in)
				}
				return o, nil
			}})
		if err == nil {
			if skip, _ := modev.CompactAnswer(res); skip != "" {
				return instructions, true, skip
			}
			if in := jsrt.StringField(res, "instructions"); in != "" {
				instructions = in
			}
		}
	}
	if c.next != nil {
		return c.next.RunPreCompact(ctx, sessionID, turnID, trigger, instructions)
	}
	return instructions, false, ""
}

func (c modsCompaction) RunPostCompact(ctx context.Context, sessionID, turnID, trigger, summary string) {
	if c.next != nil {
		c.next.RunPostCompact(ctx, sessionID, turnID, trigger, summary)
	}
}

// --- prompt.context --------------------------------------------------

// modsPromptContext raises prompt.context over the instructions block
// (claudeMd) the model gets beside the conversation; the hooks rewrite,
// drop or add blocks. The answer is kept while the block is unchanged.
func (s *Services) modsPromptContext(ctx context.Context, sessionID, claudeMd string) string {
	r, agentID := s.modsHooked(ctx, sessionID, "prompt.context")
	if r == nil {
		return claudeMd
	}
	key := agentID + "\x00" + claudeMd
	r.mu.Lock()
	if r.contextIn == key {
		out := r.contextOut
		r.mu.Unlock()
		return out
	}
	r.mu.Unlock()
	var blocks []modev.ContextBlock
	if claudeMd != "" {
		blocks = append(blocks, modev.ContextBlock{Name: "claudeMd", Text: claudeMd})
	}
	res, err := r.h.Dispatch(ctx, host.Event{Name: "prompt.context", Input: modev.PromptContext(blocks), AgentID: agentID,
		Core: func(_ context.Context, e host.Value) (host.Value, error) {
			return jsrt.NewObject("blocks", fieldOf(e, "blocks")), nil
		}})
	if err != nil {
		return claudeMd
	}
	var parts []string
	for _, b := range modev.ReadBlocks(res) {
		if b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	out := strings.Join(parts, "\n\n")
	r.mu.Lock()
	r.contextIn, r.contextOut = key, out
	r.mu.Unlock()
	return out
}

// --- agent.spawn / agent.report --------------------------------------

// modsAgentSpawn raises agent.spawn before a subagent starts: hooks may
// rewrite its prompt and description, pick its model, or deny it.
func (s *Services) modsAgentSpawn(ctx context.Context, parentID, callID, parentModel string, req *builtin.TaskRequest) (deny string) {
	r, agentID := s.modsHooked(ctx, parentID, "agent.spawn")
	if r == nil {
		return ""
	}
	typ := req.SubagentType
	if typ == "" {
		typ = agents.GeneralPurpose
	}
	e := modev.AgentSpawn(modev.Spawn{ToolUseID: callID, Prompt: req.Prompt, Description: req.Description, SubagentType: typ,
		Model: req.Model, ParentModel: parentModel, ParentAgentID: agentID, Background: req.Background, Fork: typ == agents.Fork})
	var core host.Value
	res, err := r.h.Dispatch(ctx, host.Event{Name: "agent.spawn", Input: e, AgentID: agentID,
		Core: func(_ context.Context, e host.Value) (host.Value, error) {
			core = e
			m := jsrt.StringField(e, "model")
			if m == "" {
				m = parentModel
			}
			return jsrt.NewObject("model", m), nil
		}})
	if err != nil {
		return ""
	}
	model, deny := modev.SpawnAnswer(res)
	if deny != "" {
		return deny
	}
	if core != nil {
		if p := jsrt.StringField(core, "prompt"); p != "" {
			req.Prompt = p
		}
		if d := jsrt.StringField(core, "description"); d != "" {
			req.Description = d
		}
	}
	if model != "" && model != parentModel {
		req.Model = model
	}
	return ""
}

// modsAgentReport raises agent.report before a subagent's report reaches
// its parent; it answers the report as the parent gets it.
func (s *Services) modsAgentReport(ctx context.Context, parentID, childID, subagentType, status, text string) string {
	r, agentID := s.modsHooked(ctx, parentID, "agent.report")
	if r == nil {
		return text
	}
	st := map[string]string{agents.StatusCompleted: "completed", agents.StatusFailed: "failed"}[status]
	if st == "" {
		st = "stopped"
	}
	res, err := r.h.Dispatch(ctx, host.Event{Name: "agent.report",
		Input: modev.AgentReport(modev.Report{AgentID: childID, ParentAgentID: agentID, SubagentType: subagentType, Status: st, Text: text}),
		Core: func(_ context.Context, e host.Value) (host.Value, error) {
			return jsrt.NewObject("text", jsrt.StringField(e, "text"), "review", s.reportReview(ctx, parentID)), nil
		}})
	if err != nil {
		return text
	}
	out, warning, consumed, isConsumed := modev.ReportAnswer(res)
	if isConsumed {
		return consumed
	}
	if warning != "" {
		out = warning + "\n\n" + out
	}
	return out
}

// reportReview is the review agent.report's core answers: what auto
// mode's classifier made of the report (Claude Code 2.1.337: "off"
// where the session that gets the report is not in auto mode, "none"
// where it is and nothing was held against the report; its other
// verdicts, "cleared", "flagged", "refused" and "unavailable", come
// from the classifier's check of a report, which sxh's classifier does
// not make: it judges tool calls only).
func (s *Services) reportReview(ctx context.Context, parentID string) string {
	if mode, _, err := s.PermissionMode(ctx, parentID); err == nil && mode == permissions.ModeAuto {
		return "none"
	}
	return "off"
}

func fieldOf(v host.Value, k string) host.Value {
	x, _ := jsrt.Field(v, k)
	return x
}

// modelOf is a session's main-loop model.
func (s *Services) modelOf(sess *session.Session) string {
	_, m := s.ModelSelection(sess)
	return m
}

// modsForegroundReport is agent.report for a foreground subagent's
// report, read off its session.
func (s *Services) modsForegroundReport(ctx context.Context, childID, text string) string {
	child, err := s.SessionGet(ctx, childID)
	if err != nil || child.ParentSessionID == "" {
		return text
	}
	return s.modsAgentReport(ctx, child.ParentSessionID, childID, child.Metadata["subagent_type"], agents.StatusCompleted, text)
}
