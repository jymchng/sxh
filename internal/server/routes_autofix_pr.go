package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// FeatureAutofixPR: agent.autofix_pr (/autofix-pr: a background agent
// of the session watches the branch's PR with gh and pushes fixes).
// docs/protocol/agents.md, Autofix PR.
const FeatureAutofixPR = "autofix_pr"

func init() {
	RegisterRoutes("autofix_pr", autofixPRRoutes)
	RegisterFeatures(FeatureAutofixPR)
}

func autofixPRRoutes(s *Server) []RouteSpec {
	app := s.app
	return []RouteSpec{
		{Method: methods.AgentAutofixPR, Role: attachment.Controller, Session: SessionParam, Concurrent: true, Timeout: 2 * time.Minute,
			Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
				var p struct {
					SessionID string `json:"session_id"`
					Prompt    string `json:"prompt"`
				}
				if err := DecodeParams(params, &p); err != nil {
					return nil, err
				}
				res, err := app.AutofixPRStart(ctx, p.SessionID, p.Prompt)
				if err != nil {
					return nil, appErr(err)
				}
				return res, nil
			}},
	}
}
