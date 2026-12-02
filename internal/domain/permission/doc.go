// Package permission defines the durable permission-request (approval)
// aggregate. Approval requests survive daemon restarts: they are persisted
// before they are published and resolved by authorised approvers only.
//
// The policy that decides whether a tool call needs an approval at all
// lives in internal/permissions; this package models only the record and
// its lifecycle.
//
// # Request
//
// A [Request] records which Tool wants to perform which Operation on which
// Resource, in which session and turn, who requested it, its [State], the
// resolver and an optional resolution note, and the creation, update,
// resolution and expiry times. [NewRequest] creates a PENDING request with
// an "apr_" identifier and ExpiresAt = now + ttl. [Request.Validate]
// requires well-formed identifiers and non-empty Tool and Operation.
// [Request.Expired] reports whether a still-pending request is past its
// deadline.
//
// # State machine
//
//	PENDING -> APPROVED | DENIED | EXPIRED | CANCELLED
//
// All four target states are terminal ([State.Terminal] is true for every
// state except [Pending]) and have no outgoing transitions, so a request
// is decided exactly once. [CanTransition] exposes the table and
// [Request.Resolve] applies it, recording ResolvedBy, ResolutionNote and
// ResolvedAt. Resolving an already-resolved request returns an error, which
// is how a duplicate decision (double approval) is rejected; the service
// layer surfaces it as a conflict. [ParseState] converts a protocol string.
//
// # Durability and authorization
//
// Callers persist a new request and its permission.requested event in one
// transaction before waiting for a decision, so a PENDING approval survives
// a restart; an execution interrupted by shutdown leaves its approval
// PENDING, while an explicit turn cancellation resolves it to CANCELLED.
// Only attachments with at least the Approver role may approve or deny
// (see [github.com/sxh-io/sxh/internal/domain/attachment]). A [Request] is
// a plain struct with no locking; the service that owns it serialises
// mutation.
package permission
