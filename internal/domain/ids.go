// Package domain holds the sxh domain model: aggregates, value objects
// and the explicit state machines that govern their lifecycle. Domain
// packages are independent of infrastructure: they never import storage,
// transport or provider code.
package domain

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

// ID prefixes used across the system. Prefixes make identifiers
// self-describing in logs, events and on the wire.
const (
	PrefixSession     = "ses"
	PrefixTurn        = "trn"
	PrefixItem        = "itm"
	PrefixEvent       = "evt"
	PrefixApproval    = "apr"
	PrefixWorker      = "wrk"
	PrefixExecution   = "exe"
	PrefixLease       = "lse"
	PrefixAttachment  = "att"
	PrefixArtifact    = "art"
	PrefixCheckpoint  = "chk"
	PrefixIdempotency = "idm"
)

// NewID returns prefix + "_" + 24 hex characters of cryptographic
// randomness. Identifiers are globally unique for practical purposes and
// safe to use as primary keys.
func NewID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("domain: crypto/rand unavailable: " + err.Error())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

// Convenience constructors for the standard identifier kinds.
func NewSessionID() string    { return NewID(PrefixSession) }
func NewTurnID() string       { return NewID(PrefixTurn) }
func NewItemID() string       { return NewID(PrefixItem) }
func NewEventID() string      { return NewID(PrefixEvent) }
func NewApprovalID() string   { return NewID(PrefixApproval) }
func NewWorkerID() string     { return NewID(PrefixWorker) }
func NewExecutionID() string  { return NewID(PrefixExecution) }
func NewLeaseID() string      { return NewID(PrefixLease) }
func NewAttachmentID() string { return NewID(PrefixAttachment) }
func NewArtifactID() string   { return NewID(PrefixArtifact) }
func NewCheckpointID() string { return NewID(PrefixCheckpoint) }

// ValidID reports whether id is a well-formed identifier with the given
// prefix. It is used at protocol boundaries and in repository tests.
func ValidID(prefix, id string) error {
	want := prefix + "_"
	if !strings.HasPrefix(id, want) {
		return fmt.Errorf("domain: id %q must start with %q", id, want)
	}
	hexPart := strings.TrimPrefix(id, want)
	if len(hexPart) != 24 {
		return fmt.Errorf("domain: id %q must carry 24 hex characters", id)
	}
	if _, err := hex.DecodeString(hexPart); err != nil {
		return fmt.Errorf("domain: id %q is not hex: %w", id, err)
	}
	return nil
}
