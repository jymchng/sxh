// Package domain holds the sxh domain model: aggregates, value objects
// and the explicit state machines that govern their lifecycle. Domain
// packages are independent of infrastructure: they never import storage,
// transport or provider code.
//
// This root package contributes only the identifier scheme shared by every
// aggregate. The aggregates themselves live in sub-packages, each with its
// own state machine where one applies:
//
//   - [github.com/sxh-io/sxh/internal/domain/session]: the durable session
//     aggregate (CREATED ... ARCHIVED).
//   - [github.com/sxh-io/sxh/internal/domain/turn]: one user request and its
//     execution (PENDING ... COMPLETED/FAILED/CANCELLED).
//   - [github.com/sxh-io/sxh/internal/domain/conversation]: typed history
//     items.
//   - [github.com/sxh-io/sxh/internal/domain/permission]: durable approval
//     requests.
//   - [github.com/sxh-io/sxh/internal/domain/attachment]: client-to-session
//     relationships and their roles.
//   - [github.com/sxh-io/sxh/internal/domain/worker]: execution capacity.
//   - [github.com/sxh-io/sxh/internal/domain/event]: canonical event type
//     names.
//   - [github.com/sxh-io/sxh/internal/domain/agent]: agent-loop stage and
//     phase labels.
//
// # Identifiers
//
// Every entity is identified by an opaque string of the form
// prefix + "_" + 24 lowercase hex characters (12 random bytes from
// crypto/rand), for example "ses_9f2c...". The prefix makes an identifier
// self-describing in logs, events and on the wire. The prefixes are the
// Prefix* constants ([PrefixSession], [PrefixTurn], [PrefixItem],
// [PrefixEvent], [PrefixApproval], [PrefixWorker], [PrefixExecution],
// [PrefixLease], [PrefixAttachment], [PrefixArtifact], [PrefixCheckpoint]
// and [PrefixIdempotency]).
//
// [NewID] generates an identifier for any prefix; [NewSessionID],
// [NewTurnID] and friends are shorthands for the standard kinds. (There is
// no shorthand for [PrefixIdempotency].) NewID panics if the system random
// source is unavailable. [ValidID] checks the prefix, the length and the
// hex alphabet of an identifier and is used by the aggregates' Validate
// methods and at protocol boundaries.
//
// # Conventions shared by the aggregates
//
//   - Aggregates are plain structs; they are not safe for concurrent
//     mutation. Ownership is by convention: the session actor (see
//     internal/application) or a repository transaction owns an aggregate
//     while mutating it, and hands out copies (see session.Session.Clone).
//   - State machines are encoded as transition tables with a
//     CanTransition function and a Transition method that returns an error
//     for an invalid move; callers never assign Status directly.
//   - Timestamps are UTC.
//   - Each status or role type has a ParseXxx function converting a
//     protocol string, returning an error for unknown values.
//
// # Example
//
//	s := session.New("fix-bug", "/work/repo")
//	if err := s.Transition(session.Active); err != nil {
//		return err // invalid transition
//	}
//	t := turn.New(s.ID, "run the tests")
package domain
