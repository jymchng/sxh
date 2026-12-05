// Package agent implements the agent execution loop for one turn: context
// assembly from durable history, provider streaming, tool-call
// orchestration with permission gating, checkpointing and durable
// lifecycle events.
//
// The loop belongs to the execution plane. The application layer builds a
// [Loop] per turn and runs it on a worker goroutine supplied by
// [github.com/sxh-io/sxh/internal/workers]; it is not an actor and never
// runs inside one, so a long model call cannot block actor mailboxes. The
// loop talks to the rest of the daemon only through the interfaces in this
// package, which keeps it testable with the fake provider
// ([github.com/sxh-io/sxh/internal/providers/fake]).
//
// # Key types
//
//   - [Loop] executes turns; [New] builds one from a provider
//     ([github.com/sxh-io/sxh/internal/providers.Provider]), a tool registry
//     and executor ([github.com/sxh-io/sxh/internal/tools]), a [Store], an
//     optional [ArtifactSink] and a [Config].
//   - [Store] is the loop's durable-side facade, satisfied in the daemon by
//     the application event service: read history, commit a message
//     together with its message.created event, record a checkpoint, append
//     a durable event or publish an ephemeral progress signal.
//   - [ArtifactSink] stores oversized tool output out of band and returns a
//     reference (content-addressed, see
//     [github.com/sxh-io/sxh/internal/artifacts]).
//   - [Config] bounds the loop (iterations, provider retries, backoff,
//     model-visible output size); [DefaultConfig] holds the documented
//     defaults (no iteration limit, 2 retries, 300ms backoff, 16 KiB
//     output). MaxIterations 0 means no limit; zero retry settings take
//     the defaults.
//   - [TurnRequest] names the session, turn, workspace, model, optional
//     system prompt and optional token limit of one execution.
//   - [HistoryToMessages] and [ToolDefs] convert durable conversation items
//     and the tool registry into provider messages and tool definitions.
//
// # What [Loop.Run] does
//
// Run appends a durable agent.started event, loads the conversation and
// then iterates:
//
//  1. check the iteration limit (when one is set) and the context; a context error is
//     returned as is (cancellation is honoured at every iteration and
//     before every tool call);
//  2. write a "model" checkpoint and call the provider, forwarding text
//     deltas as ephemeral message.delta events; retryable provider errors
//     (see [github.com/sxh-io/sxh/internal/providers.AsError]) are retried
//     with a fixed backoff up to the configured attempts, other errors fail
//     the turn;
//  3. persist the assistant text, if any, as a durable item with its
//     message.created event;
//  4. with no tool calls, write a "complete" checkpoint and finish;
//  5. otherwise, for each tool call in order: write a "tools" checkpoint,
//     publish an ephemeral agent.progress event, persist the tool call
//     item, execute it through the [github.com/sxh-io/sxh/internal/tools]
//     executor (which consults the permission gate and may wait for an
//     approval), persist the tool result item and append call and result to
//     the in-memory transcript; the next iteration sends them to the model.
//
// Run finishes with a durable agent.completed event and returns the final
// assistant text. On exhausted iterations or provider failure it appends a
// durable agent.failed event and returns the error. A tool that returns an
// error is not a loop failure: the error text becomes an error result that
// the model can react to. Tool output longer than [Config.MaxOutput] is
// stored through the [ArtifactSink] and the model sees a truncated excerpt
// plus a reference; without a sink, or if storing fails, the output is only
// truncated.
//
// # Invariants
//
//   - Everything a client may need to reconstruct state is durable and goes
//     through [Store] (items, checkpoints, lifecycle events); only progress
//     signals (message.delta, agent.progress) are ephemeral and droppable.
//   - Checkpoint writes are best effort: a failed checkpoint does not stop
//     the loop. Checkpoints record progress for diagnosis. A turn cut off
//     by a daemon restart or crash is resumed from its committed items,
//     not from checkpoints ([TurnRequest].Resume, [ProgressOf]; see
//     [github.com/sxh-io/sxh/internal/application]).
//   - The loop does not decide the turn's final status. The caller, which
//     owns the turn state machine, maps Run's result (success, context
//     cancellation, error) onto COMPLETED, CANCELLED, INTERRUPTED or FAILED.
//   - A [Loop] holds no per-turn state, so a single value may serve
//     concurrent calls to Run as long as its collaborators do. Each Run
//     keeps its transcript on its own stack.
//
// # Usage
//
//	reg, _ := builtin.RegistryFor(ws, builtin.ShellConfig{})
//	exec := tools.NewExecutor(reg, gate, time.Minute, logger, metrics)
//	loop := agent.New(prov, "fake", reg, exec, store, nil, agent.DefaultConfig(), logger)
//	final, err := loop.Run(ctx, agent.TurnRequest{
//		SessionID: sid, TurnID: tid, WorkspacePath: root, Model: "sxh-fake-1",
//	})
//
// # Extension points
//
// See hooks.go. Config.Resolve re-selects provider, model, system prompt
// and effort before every model call; Config.Hooks adds context builders,
// model and tool call hooks, tool filters, turn-end observers and item
// mappers for history reconstruction. Feature modules register hooks
// through the application layer (docs/architecture.md, "Extension seams").
package agent
