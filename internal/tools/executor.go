package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/sxh-io/sxh/internal/observability"
)

// Gate authorises one tool execution before it runs; it is satisfied by
// the permission engine (allow/deny immediately) or the approval service
// (blocks until a decision or timeout). The tools package deliberately
// knows nothing about how the decision is reached.
type Gate interface {
	// Check returns (approved, reason). err signals infrastructure failure.
	Check(ctx context.Context, req CheckRequest) (bool, string, error)
}

// CheckRequest identifies the execution a gate decision covers.
type CheckRequest struct {
	SessionID   string
	TurnID      string
	Tool        string
	Operation   string
	Resource    string
	RequestedBy string
}

// Audit records tool lifecycle facts; wired to the durable event system.
type Audit func(eventType string, sessionID, turnID, tool string, meta map[string]any)

// Executor runs tools under timeout, gating and audit discipline.
type Executor struct {
	reg    *Registry
	gate   Gate
	logger *slog.Logger
	metric *observability.Registry
	// Audit, when set, receives tool lifecycle facts (started/completed/
	// failed) and is wired to the durable event system by the application
	// layer.
	Audit   Audit
	Timeout time.Duration
}

// NewExecutor builds an executor. gate may be nil (tests); timeout <= 0
// selects 120s.
func NewExecutor(reg *Registry, gate Gate, timeout time.Duration, logger *slog.Logger, m *observability.Registry) *Executor {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Executor{reg: reg, gate: gate, Timeout: timeout, logger: logger, metric: m}
}

// SetGate installs the permission gate.
func (e *Executor) SetGate(g Gate) { e.gate = g }

// Execute authorises (when gated) and runs a tool, normalising every
// failure into a Result with IsError set. The returned error is reserved
// for infrastructure failures that must abort the turn (e.g. unknown tool
// is NOT such a failure; it becomes an error result).
func (e *Executor) Execute(ctx context.Context, sessionID, turnID, requestedBy, name string, input json.RawMessage) (Result, error) {
	tool, err := e.reg.Get(name)
	if err != nil {
		return Result{Output: fmt.Sprintf("unknown tool %s", name), IsError: true}, nil
	}
	var args struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(input, &args)
	resource := args.Path

	start := time.Now()
	if e.metric != nil {
		e.metric.IncCounter("sxh_tool_executions_total", "tool", name)
	}
	audit := func(eventType string, meta map[string]any) {
		if e.Audit != nil {
			e.Audit(eventType, sessionID, turnID, name, meta)
		}
	}

	if e.gate != nil {
		approved, reason, err := e.gate.Check(ctx, CheckRequest{
			SessionID: sessionID, TurnID: turnID, Tool: name,
			Operation: "execute", Resource: resource, RequestedBy: requestedBy,
		})
		if err != nil {
			audit("tool.execution.failed", map[string]any{"reason": err.Error()})
			return Result{Output: "permission check failed: " + err.Error(), IsError: true}, nil
		}
		if !approved {
			audit("tool.execution.failed", map[string]any{"reason": "denied: " + reason})
			return Result{Output: "denied by permission policy: " + reason, IsError: true}, nil
		}
	}

	tctx, cancel := context.WithTimeout(ctx, e.Timeout)
	defer cancel()

	audit("tool.execution.started", map[string]any{"resource": resource})
	res, err := tool.Execute(tctx, input)
	res.Duration = time.Since(start)
	if err != nil {
		if tctx.Err() != nil && ctx.Err() == nil {
			res = Result{Output: fmt.Sprintf("tool %s timed out after %s", name, e.Timeout), IsError: true, Duration: res.Duration}
		} else if ctx.Err() != nil {
			return res, ctx.Err()
		} else {
			res = Result{Output: fmt.Sprintf("tool %s failed: %v", name, err), IsError: true, Duration: res.Duration}
		}
	}
	if res.Data == nil {
		res.Data = map[string]any{}
	}
	res.Data["tool"] = name
	res.Data["duration_ms"] = res.Duration.Milliseconds()
	if res.IsError {
		audit("tool.execution.failed", map[string]any{"reason": res.Output})
	} else {
		audit("tool.execution.completed", map[string]any{"resource": resource, "duration_ms": res.Duration.Milliseconds()})
	}
	if e.metric != nil {
		e.metric.Observe("sxh_tool_duration_seconds", res.Duration.Seconds(), "tool", name)
	}
	return res, nil
}
