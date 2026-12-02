# Agent prompt: build sxh-tui with Claude Code parity

```text
Build `sxh-tui`: a production-ready terminal interface for sxh with 100% feature and UI/UX parity with Claude Code, guided by the research under `docs/cc-parity/`.

Use subagents extensively. Start by assigning parallel workstreams for:

1. Auditing `docs/cc-parity/` and turning its feature inventory and parity matrix into a traceable requirements checklist.
2. Auditing the sxh codebase, daemon protocol, SDK, and existing commands to map each requirement to existing support or required backend work.
3. Designing the TUI architecture, visual system, input model, and accessibility behavior from the supplied research and terminal captures.
4. Planning test coverage, including unit, protocol, terminal/PTY, resize, reconnect, permission, and end-to-end scenarios.

Integrate their findings into one implementation plan before coding. Delegate implementation in bounded areas with clear interfaces, dependencies, acceptance criteria, and file ownership. Keep an integration owner responsible for reconciling changes, reviewing subagent work, running the full checks, and maintaining the requirements checklist. Do not have subagents independently change the same files without coordination.

Read `docs/cc-parity/README.md` first, then study the entire applicable contents of `docs/cc-parity/`: the parity matrix, feature inventory, UX and animation research, hub, subagent, messaging and memory research, handoff notes, and terminal captures. Treat the captures and research as evidence about Claude Code behavior. Distinguish observed, documented, inferred, and unverified behavior. Some documents describe a different project and contain historical paths or names; adapt their findings to sxh’s Go architecture rather than assuming those paths or APIs exist.

Audit the current sxh implementation before designing. Preserve its headless daemon and multi-client model. The TUI must use the public protocol and SDK; authoritative sessions, turns, approvals, events, and agent work belong in the daemon. Implement any missing protocol, storage, authorization, event, or lifecycle support needed for real parity. Never present an unimplemented feature as working or substitute UI-only simulations for backend behavior.

Deliver a complete, integrated `sxh-tui` with Claude Code parity across applicable features and UI/UX: onboarding, workspaces, durable session create/list/resume, conversation rendering and streaming, multiline composer, slash commands, keyboard shortcuts, history and search, tools and diffs, permission prompts, cancellation, model/provider and context status, memory, plan and permission modes, subagents, background work, agent hub, messaging, tasks, branching/forking, themes, accessibility, terminal resizing, reconnect and recovery, and the other features catalogued in the parity research. Clearly identify and implement required sxh-specific adaptations.

Use `docs/cc-parity/captures/` to guide visual hierarchy, spacing, colors, dialogs, status lines, animations, and interaction flows. Support constrained terminals, Unicode width, reduced motion, accessibility, safe terminal restoration, and untrusted model/tool output. Make daemon-side authorization authoritative for all protected operations. Never fabricate usage, completion, permissions, or agent state.

Maintain a requirements traceability matrix mapping every applicable parity item to implementation, tests, and status. Resolve all applicable items before claiming 100% parity. If a capability cannot be implemented, document the concrete reason, impact, and remaining work; do not call the result 100% complete.

Add meaningful tests for TUI state and key handling, terminal layout and resize, streaming and event replay, reconnection, concurrent clients, authorization, approvals, persistence, agent lifecycle, messaging, and all new backend behavior. Add terminal-driven end-to-end scenarios for normal and small terminal sizes. Run formatting, vet, build, unit, integration, and end-to-end checks; report the commands and results. Update the project documentation with installation, launch, keybindings, configuration, troubleshooting, accessibility, supported features, and known gaps.

Work autonomously through implementation and integration. Use subagents for parallel research and bounded implementation, review and integrate their changes, and continue until the application is working and the parity matrix is backed by implementation and test evidence.
```
