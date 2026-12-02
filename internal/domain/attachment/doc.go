// Package attachment defines the client-to-session relationship. An
// attachment is independent of the transport connection and of the session
// lifetime: disconnecting a client must never terminate the session or any
// running execution.
//
// # Roles
//
// A [Role] is one of [Observer], [Controller], [Approver] or [Admin],
// ordered from least to most privileged ([Role.Level] returns 0 to 3, and
// -1 for an unknown role). Each higher role includes the capabilities of
// the lower ones:
//
//   - [Role.CanObserve]: any valid role (reading events and state);
//   - [Role.CanControl]: submit and cancel turns (Controller and above);
//   - [Role.CanApprove]: resolve permission requests (Approver and above);
//   - [Role.CanAdmin]: session administration such as archive and delete
//     (Admin only).
//
// [ParseRole] converts a protocol string and rejects unknown values.
//
// # Attachment
//
// An [Attachment] binds a ClientID to a SessionID with a Role. [New]
// validates the role, allocates an "att_" identifier (see
// [github.com/sxh-io/sxh/internal/domain.NewAttachmentID]) and returns an
// active attachment; [Attachment.Detach] sets DetachedAt and is idempotent,
// and [Attachment.Active] reports whether DetachedAt is unset.
// [Attachment.Validate] checks the identifiers, a non-empty client ID and
// the role. The type is a plain struct with no internal locking.
//
// This package only models roles and the relationship. Enforcement lives in
// the application and server layers: reads are gated by the transport,
// mutations require an attachment whose role covers the operation, and
// attaching obeys transport-role dominance (a client whose transport role
// is below Admin cannot attach with a higher role than its own; with
// authentication disabled, local transports act as Admin). See
// internal/application, internal/server and docs/architecture.md.
//
// # Example
//
//	att, err := attachment.New(sessionID, "client-1", attachment.Controller)
//	if err != nil {
//		return err
//	}
//	if att.Role.CanApprove() {
//		// false: Controller is below Approver
//	}
//	att.Detach()
package attachment
