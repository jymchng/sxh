// Package tools implements the extensible tool registry: named tools with
// typed JSON inputs, structured outputs, execution timeouts, cancellation,
// error normalisation, permission gating and audit hooks. Built-in tools
// (filesystem, shell, git) enforce workspace boundaries via
// internal/workspace.
//
// # Role
//
// Tools are the agent's hands. The agent loop (internal/runtime/agent)
// advertises the registry's [Definition] list to the model, and for each
// tool call the model emits it calls [Executor.Execute]. The concrete
// tools live in [github.com/sxh-io/sxh/internal/tools/builtin]; the
// permission engine (internal/permissions) plugs in as the [Gate]; the
// application layer wires [Audit] to the durable event system. See
// docs/tools.md for the developer guide.
//
// # Tool model
//
// A [Tool] has a [Definition] (name, description and a JSON Schema for the
// input, which is also what tools.list returns on the wire) and an Execute
// method that takes the raw JSON input and returns a [Result]: model-facing
// Output text, structured Data, an IsError flag and the Duration measured
// by the executor. Implementations must honour context cancellation and
// return promptly. Failures the model can react to should be reported as
// Result{IsError: true}; a Go error is reserved for aborting the call.
//
// # Registry
//
// A [Registry] holds tools by unique name: [NewRegistry], [Registry.Register]
// (rejects empty names and duplicates with [ErrDuplicate]),
// [Registry.Unregister], [Registry.Get] (unknown names return
// [ErrNotFound]), [Registry.List] (definitions sorted by name) and
// [Registry.Names]. It is guarded by a read/write mutex and is safe for
// concurrent use.
//
// # Executor
//
// [NewExecutor] builds an [Executor] over a registry, an optional [Gate]
// (see [Executor.SetGate]), a per-call timeout (default 120s when <= 0), a
// logger and an optional metrics registry. [Executor.Execute] guarantees:
//
//   - an unknown tool becomes an error [Result]; the turn continues;
//   - if a gate is set, it is consulted first with a [CheckRequest]
//     (Operation "execute"; Resource is the "path" field of the input when
//     there is one, otherwise empty). A denial or a gate failure becomes an
//     error Result and the tool is never run;
//   - the tool runs under a context with the executor's timeout; a timeout
//     becomes an error Result ("timed out"), while a tool error becomes an
//     error Result ("failed: ...");
//   - if the caller's own context is cancelled, Execute returns the
//     context error, which is the only case in which the returned error is
//     non-nil (it should abort the turn);
//   - every result gets Data["tool"] and Data["duration_ms"], and the
//     Audit hook, when set, receives tool.execution.started and then
//     tool.execution.completed or tool.execution.failed (a denied call
//     reports failed without started);
//   - counters and latency go to the metrics registry when one was given.
//
// A [Gate] decides whether a call may proceed: it either answers at once
// (policy allow/deny) or blocks on a durable approval until someone
// decides or the context ends; the tools package deliberately knows nothing
// about how the decision is made.
//
// # Concurrency
//
// The Registry is safe for concurrent use. An Executor holds no mutable
// state besides the Gate, Audit and Timeout settings: install the gate and
// the Audit hook before the executor is shared (SetGate and the exported
// fields are not synchronised). Execute may then be called from many
// goroutines, each call running its tool in the caller's goroutine, so the
// tool implementations themselves must be safe for concurrent use.
//
// # Example
//
//	reg := tools.NewRegistry()
//	_ = reg.Register(myTool)
//	ex := tools.NewExecutor(reg, gate, 30*time.Second, logger, metrics)
//	ex.Audit = func(typ, sessionID, turnID, tool string, meta map[string]any) {
//		// persist typ as a durable event
//	}
//	res, err := ex.Execute(ctx, sessionID, turnID, "agent",
//		"read_file", json.RawMessage(`{"path":"main.go"}`))
package tools
