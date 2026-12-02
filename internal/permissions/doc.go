// Package permissions implements the policy engine and the durable approval
// workflow that gate every tool execution.
//
// For each tool call the engine answers one question: allow, deny or ask a
// human. When the answer is "ask", the service persists an approval request,
// publishes it, parks the calling execution until an authorised decision, a
// timeout or a cancellation arrives, and records the outcome durably. The
// tool executor in [github.com/sxh-io/sxh/internal/tools] calls the service
// through its Gate interface, which [Service] implements; the application
// layer ([github.com/sxh-io/sxh/internal/application]) wires the service to
// SQLite, the event service and the session actor.
//
// # Policy
//
// [Engine] is built from [github.com/sxh-io/sxh/internal/config.Permissions]
// by [NewEngine]. A rule maps a tool-name pattern to an [Effect] ([Allow],
// [Deny] or [Ask]). Patterns follow path.Match, so "*" matches any run of
// characters other than "/" and tool names are plain identifiers.
// [Engine.Evaluate] returns the effect of the first matching rule, in
// configuration order, or the configured default effect when nothing
// matches; the returned [Decision] carries a human-readable reason.
// Evaluation is pure and deterministic, and the engine is immutable after
// construction, so it is safe for concurrent use. Only the tool name takes
// part in matching: the resource argument is accepted by [Engine.Evaluate]
// but ignored. [DefaultEngine] allows everything except execute_shell,
// which asks.
//
// # Approval workflow
//
// [Service.Check] implements the gate. An "allow" or "deny" decision returns
// immediately. For "ask":
//
//  1. a pending approval and the durable permission.requested event are
//     inserted in one transaction, so the request is persisted before it is
//     published;
//  2. an ephemeral agent.progress event (phase awaiting_approval) is
//     published and the owning turn is moved to WAITING_FOR_APPROVAL
//     through the turn hook (in the daemon, via the session actor);
//  3. the caller blocks on an in-memory waiter until [Service.Decide]
//     resolves the approval, the approval timeout elapses, or the caller's
//     context ends.
//
// Outcomes: an approval returns allowed; a denial returns not allowed with
// the resolver and note in the reason; a timeout marks the approval EXPIRED
// (durable permission.expired event) and returns not allowed with "approval
// timed out"; cancellation of the caller's context (an explicit turn
// cancel) marks the approval CANCELLED, recorded with a permission.expired
// event, and returns the context error. In the resolved cases the turn hook
// moves the turn back to RUNNING. If instead the daemon is shutting down
// (see [Service.SetShutdown]) the approval is deliberately left PENDING so
// that it survives the restart, and the turn stays WAITING_FOR_APPROVAL.
//
// [Service.Decide] resolves an approval in one transaction together with
// its permission.approved or permission.denied event. Resolving an approval
// that is no longer pending (already decided, expired or cancelled) fails
// with [ErrAlreadyResolved]; an unknown ID fails with [ErrUnknownApproval].
// A decision wakes the waiting execution if it lives in this process; if the
// waiter is gone (after a restart) the decision is still recorded and
// audited.
//
// [Service.Recover] runs at daemon start: it republishes every pending
// approval as a durable permission.requested event so that newly attached
// approvers see it, then expires lapsed approvals with permission.expired
// events. [Service.List] and [Service.Get] read approvals.
//
// # Authorization and ownership
//
// This package does not authenticate anybody. Approval authority comes from
// the session attachment role (approver or admin), which the protocol layer
// ([github.com/sxh-io/sxh/internal/server]) checks against the approval's
// own session before calling [Service.Decide]; the resolver string is just
// the identity recorded for audit. A client connection is therefore never an
// authorisation boundary: approvals are bound to sessions, and disconnecting
// never resolves them.
//
// # Concurrency and guarantees
//
// [Service] is safe for concurrent use. Waiters are kept in a map guarded by
// a mutex and each waiter has a buffered channel of one decision; the
// durable state lives in SQLite, never in memory. Each resolution is
// transactional, so concurrent duplicate decisions yield exactly one winner.
// The turn hook is a plain function and must be installed with
// [Service.SetTurnHook] before the first call to [Service.Check].
//
// # Usage
//
//	engine, err := permissions.NewEngine(cfg.Permissions)
//	svc := permissions.NewService(engine, db, repos, sink, cfg.Workers.ApprovalWaitTimeout.D())
//	svc.SetTurnHook(hook)
//	executor := tools.NewExecutor(registry, svc, timeout, logger, metrics)
//
//	// from an approver's request:
//	req, err := svc.Decide(ctx, approvalID, clientID, true, "reviewed")
package permissions
