package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/interactions"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Capability strings of questions and plan approval
// (docs/protocol/interactions.md).
const (
	FeatureQuestions = "questions"
	FeaturePlanMode  = "plan_mode"
	FeaturePlanFiles = "plan_files"
	// FeatureEnterPlanMode: the model can ask to enter plan mode
	// (EnterPlanMode, TOOL-37).
	FeatureEnterPlanMode = "EnterPlanMode"
	// FeatureQuestionPreviews: AskUserQuestion options carry a
	// preview, and a question answer takes annotations (TOOL-60, TOOL-61).
	FeatureQuestionPreviews = "question_previews"
	// FeatureExtendedQuestions: question payloads may carry Claude Code's
	// extended questions (title; kind text/number), answers may leave a
	// question unanswered with annotation unanswered, and previews may be
	// HTML (preview_format) (TOOL-78, TOOL-79).
	FeatureExtendedQuestions = "extended_questions"
	// FeatureQuestionAFKTimeout: a question answer may carry
	// afk_timeout_ms (the client's dialog continued by itself, Claude
	// Code's askUserQuestionTimeout) and then be partial or empty
	// (TOOL-80).
	FeatureQuestionAFKTimeout = "question_afk_timeout"
	// FeatureQuestionPartialAnswer: a question answer may carry
	// partial: true and then leave questions out, or answer them with
	// [], with no annotation (the SDK host's answers, HEAD-45).
	FeatureQuestionPartialAnswer = "question_partial_answer"
)

func init() {
	RegisterRoutes("interactions", interactionRoutes)
	RegisterFeatures(FeatureQuestions, FeaturePlanMode, FeaturePlanFiles, FeatureEnterPlanMode, FeatureQuestionPreviews, FeatureExtendedQuestions, FeatureQuestionAFKTimeout, FeatureQuestionPartialAnswer)
}

func interactionsModule(s *Server) (*interactions.Module, *jsonrpc.Error) {
	m, ok := s.app.Module(interactions.ModuleName).(*interactions.Module)
	if !ok || m == nil {
		return nil, jsonrpc.Unavailable("interactions are not enabled in this daemon")
	}
	return m, nil
}

// SessionFromInteraction resolves the session of params.interaction_id.
func SessionFromInteraction(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		InteractionID string `json:"interaction_id"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return "", err
	}
	if p.InteractionID == "" {
		return "", jsonrpc.InvalidParams("interaction_id is required")
	}
	m, rerr := interactionsModule(s)
	if rerr != nil {
		return "", rerr
	}
	in, err := m.Service().Get(ctx, p.InteractionID)
	if err != nil {
		return "", interactionErr(err)
	}
	return in.SessionID, nil
}

// interactionErr maps interaction errors onto protocol errors.
func interactionErr(err error) *jsonrpc.Error {
	switch {
	case errors.Is(err, interactions.ErrUnknown):
		return jsonrpc.NotFound(err.Error())
	case errors.Is(err, interactions.ErrAlreadyResolved):
		return jsonrpc.Conflict(err.Error())
	case errors.Is(err, interactions.ErrInvalid):
		return jsonrpc.InvalidParams(err.Error())
	}
	return appErr(err)
}

// requireInteractionRole checks the role an interaction kind needs: the
// route requires a controller attachment, a plan needs an approver.
func requireInteractionRole(ctx context.Context, in *sqlite.Interaction) *jsonrpc.Error {
	need := attachment.Role(interactions.RequiredRole(interactions.Kind(in.Kind)))
	c, _ := application.CallerFrom(ctx)
	if c.Role.Level() < need.Level() {
		return jsonrpc.Denied(string(need) + " role required to answer a " + in.Kind)
	}
	return nil
}

func interactionDTO(in *sqlite.Interaction) *dto.Interaction {
	if in == nil {
		return nil
	}
	out := &dto.Interaction{
		ID: in.ID, SessionID: in.SessionID, TurnID: in.TurnID, CallID: in.CallID, Kind: in.Kind,
		Payload: json.RawMessage("{}"), State: in.State, AnsweredBy: in.AnsweredBy, Note: in.Note,
		ItemID: in.ItemID, RequiredRole: interactions.RequiredRole(interactions.Kind(in.Kind)),
		CreatedAt: in.CreatedAt, ResolvedAt: in.ResolvedAt, ExpiresAt: in.ExpiresAt,
	}
	if len(in.Payload) > 0 && json.Valid(in.Payload) {
		out.Payload = in.Payload
	}
	if len(in.Answer) > 0 && json.Valid(in.Answer) {
		out.Answer = interactions.PublicAnswer(in.Answer)
	}
	return out
}

func planDTO(p interactions.Plan) *dto.Plan {
	out := &dto.Plan{SessionID: p.SessionID, Path: p.Path, Content: p.Content, Exists: p.Exists}
	if p.Exists && !p.UpdatedAt.IsZero() {
		t := p.UpdatedAt
		out.UpdatedAt = &t
	}
	return out
}

func interactionRoutes(s *Server) []RouteSpec {
	ctl := attachment.Controller
	return []RouteSpec{
		{Method: methods.InteractionList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				State     string `json:"state"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := interactionsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			list, err := m.Service().List(ctx, p.SessionID, strings.ToUpper(p.State))
			if err != nil {
				return nil, interactionErr(err)
			}
			out := make([]*dto.Interaction, 0, len(list))
			for _, in := range list {
				out = append(out, interactionDTO(in))
			}
			return map[string]any{"interactions": out}, nil
		}},
		{Method: methods.InteractionGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				InteractionID string `json:"interaction_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := interactionsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			in, err := m.Service().Get(ctx, p.InteractionID)
			if err != nil {
				return nil, interactionErr(err)
			}
			return interactionDTO(in), nil
		}},
		{Method: methods.InteractionAnswer, Role: ctl, Session: SessionFromInteraction, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				InteractionID  string          `json:"interaction_id"`
				Answer         json.RawMessage `json:"answer"`
				IdempotencyKey string          `json:"idempotency_key"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if len(p.Answer) == 0 {
				return nil, jsonrpc.InvalidParams("answer is required")
			}
			m, rerr := interactionsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			in, err := m.Service().Get(ctx, p.InteractionID)
			if err != nil {
				return nil, interactionErr(err)
			}
			if rerr := requireInteractionRole(ctx, in); rerr != nil {
				return nil, rerr
			}
			if in.Kind == string(interactions.KindQuestion) {
				// Images pasted into the question dialog (feature
				// question_images): inline data or uploads
				// (input.image.upload), checked and fitted as a prompt's.
				ans, rerr := resolveAnswerImages(in.SessionID, p.Answer)
				if rerr != nil {
					return nil, rerr
				}
				p.Answer = ans
			}
			out, err := m.Answer(ctx, p.InteractionID, clientOf(ctx), p.Answer, p.IdempotencyKey)
			if err != nil {
				return nil, interactionErr(err)
			}
			return interactionDTO(out), nil
		}},
		{Method: methods.InteractionCancel, Role: ctl, Session: SessionFromInteraction, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				InteractionID string `json:"interaction_id"`
				Reason        string `json:"reason"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := interactionsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			in, err := m.Service().Get(ctx, p.InteractionID)
			if err != nil {
				return nil, interactionErr(err)
			}
			if rerr := requireInteractionRole(ctx, in); rerr != nil {
				return nil, rerr
			}
			if len(p.Reason) > 2000 {
				return nil, jsonrpc.InvalidParams("reason is too long")
			}
			out, err := m.Service().Cancel(ctx, p.InteractionID, clientOf(ctx), p.Reason)
			if err != nil {
				return nil, interactionErr(err)
			}
			return interactionDTO(out), nil
		}},
		{Method: methods.PlanGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := interactionsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			plan, err := m.PlanGet(ctx, p.SessionID)
			if err != nil {
				return nil, interactionErr(err)
			}
			return planDTO(plan), nil
		}},
		{Method: methods.PlanUpdate, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string  `json:"session_id"`
				Content   *string `json:"content"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Content == nil {
				return nil, jsonrpc.InvalidParams("content is required")
			}
			m, rerr := interactionsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			plan, err := m.PlanUpdate(ctx, p.SessionID, *p.Content, clientOf(ctx))
			if err != nil {
				return nil, interactionErr(err)
			}
			return planDTO(plan), nil
		}},
	}
}
