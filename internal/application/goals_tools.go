package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Model-proposed goals (setting modelProposedGoals, Claude Code
// 2.1.337): the model's SetGoal, GetGoal and PauseGoal tools
// (Claude Code's names). Claude Code 2.1.346 offers them neither inline
// nor deferred: they sit behind a server flag (tengu_hazel_trellis),
// off without its server. sxh keeps them behind goals.model_tools, off
// by default. With it on they are offered to the main thread of
// an interactive session unless the setting is "disabled". "auto" (the
// default) lets the model set a goal directly with ask_user false when
// no goal is active; "alwaysAsk" sends every proposal through the
// approval dialog. The setting is read from trusted sources only (user,
// flag, managed); when only a project or local file sets it, proposals
// are always asked. /goal works under every value.

// Values of modelProposedGoals.
const (
	GoalsAuto      = "auto"
	GoalsAlwaysAsk = "alwaysAsk"
	GoalsDisabled  = "disabled"
)

// GoalApprover asks the user to approve a goal the model proposes (the
// interactions module installs it). It reports the decision.
type GoalApprover func(ctx context.Context, sessionID, turnID, callID, condition string) (bool, error)

// SetGoalApprover installs the approval dialog of model-proposed goals.
func (s *Services) SetGoalApprover(a GoalApprover) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.goalApprover = a
}

func (s *Services) goalApproverFn() GoalApprover {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return s.ext.goalApprover
}

// modelProposedGoals resolves the setting for a session.
func (s *Services) modelProposedGoals(ctx context.Context, sess *session.Session) string {
	snap := s.sessionSettings(ctx, sess.ID, sess.WorkspacePath)
	if v, _ := snap.String("modelProposedGoals"); v != "" {
		return v
	}
	if snap != nil {
		for _, d := range snap.Diagnostics {
			if d.Key == "modelProposedGoals" && (d.Scope == settings.ScopeProject || d.Scope == settings.ScopeLocal) {
				return GoalsAlwaysAsk // set where it is not read: ask
			}
		}
	}
	return GoalsAuto
}

func (m *GoalsModule) goalToolsProvider(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if !m.s.cfg.Goals.ModelTools {
		return nil, nil // gated off, as Claude Code's flag without its server
	}
	if info.SessionID == "" {
		return builtin.NewGoalTools(nil), nil // tools.list
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := m.s.SessionGet(ctx, info.SessionID)
	if err != nil || sess.Kind == session.KindSubagent || sess.Metadata[MetaInteractive] != "true" {
		return nil, nil
	}
	if m.s.modelProposedGoals(ctx, sess) == GoalsDisabled {
		return nil, nil
	}
	return builtin.NewGoalTools(&goalOps{m: m, sessionID: sess.ID}), nil
}

// pauseTool names PauseGoal where the session's model is offered it.
func (m *GoalsModule) pauseTool(_ context.Context, sessionID string) string {
	if ts, err := m.goalToolsProvider(nil, builtin.SessionInfo{SessionID: sessionID}); err == nil && len(ts) > 0 {
		return builtin.ToolPauseGoal
	}
	return ""
}

type goalOps struct {
	m         *GoalsModule
	sessionID string
}

func (o *goalOps) GoalGet(ctx context.Context) (*builtin.GoalState, error) {
	g, err := o.m.svc.Get(ctx, o.sessionID)
	if errors.Is(err, goals.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st := &builtin.GoalState{Condition: g.Condition, LastReason: g.LastReason, Paused: g.Paused()}
	if cc, ok := tools.CallFrom(ctx); ok && g.Evaluations == 0 && g.Iterations == 0 && g.SetBy == "model:"+cc.TurnID {
		st.Unchecked = true
	}
	return st, nil
}

func (o *goalOps) GoalSet(ctx context.Context, condition string, askUser bool) (bool, bool, error) {
	s := o.m.s
	sess, err := s.SessionGet(ctx, o.sessionID)
	if err != nil {
		return false, false, err
	}
	if mode, _, err := s.PermissionMode(ctx, sess.ID); err == nil && mode == permissions.ModePlan {
		return false, false, errors.New("Plan mode is active, so a goal cannot be proposed yet. Keep planning; propose the goal after the plan is approved.")
	}
	setting := s.modelProposedGoals(ctx, sess)
	if setting == GoalsDisabled {
		return false, false, errors.New("The user has disabled model-proposed goals in their settings. Do not propose goals; the user can set one themselves with /goal.")
	}
	active, err := o.m.svc.Get(ctx, sess.ID)
	if err != nil && !errors.Is(err, goals.ErrNotFound) {
		return false, false, err
	}
	ask := setting == GoalsAlwaysAsk || askUser || active != nil
	cc, _ := tools.CallFrom(ctx)
	if ask {
		approve := s.goalApproverFn()
		if approve == nil {
			return false, true, errors.New("Goal proposals need an interactive session to render the approval prompt; none is available here.")
		}
		ok, err := approve(ctx, sess.ID, cc.TurnID, cc.CallID, condition)
		if err != nil {
			return false, true, err
		}
		if !ok {
			return false, true, nil
		}
		// The setting may have changed while the dialog was open.
		if s.modelProposedGoals(ctx, sess) == GoalsDisabled {
			return false, true, errors.New("Goal not set · Claude-proposed goals are now off")
		}
	}
	if _, err := o.m.svc.Set(ctx, goals.SetSpec{SessionID: sess.ID, Condition: condition, SetBy: "model:" + cc.TurnID, NoStart: true}); err != nil {
		return false, ask, errors.New(strings.TrimPrefix(err.Error(), "goals: "))
	}
	return true, ask, nil
}

func (o *goalOps) GoalPause(ctx context.Context, reason string) error {
	_, err := o.m.svc.Pause(ctx, o.sessionID, reason)
	switch {
	case errors.Is(err, goals.ErrNotFound):
		return errors.New("No session goal is active, so there is nothing to pause.")
	case errors.Is(err, goals.ErrAlreadyPaused):
		return errors.New("The goal is already paused.")
	}
	return err
}
