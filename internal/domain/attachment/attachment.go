// Package attachment defines the client-to-session relationship. An
// attachment is independent of the transport connection and of the session
// lifetime: disconnecting a client must never terminate the session or any
// running execution.
package attachment

import (
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// Role enumerates the client attachment roles, ordered from least to most
// privileged.
type Role string

const (
	Observer   Role = "observer"
	Controller Role = "controller"
	Approver   Role = "approver"
	Admin      Role = "admin"
)

// ParseRole converts a protocol string into a Role.
func ParseRole(s string) (Role, error) {
	switch Role(s) {
	case Observer, Controller, Approver, Admin:
		return Role(s), nil
	}
	return "", fmt.Errorf("attachment: unknown role %q", s)
}

// Level maps roles onto a comparable privilege level.
func (r Role) Level() int {
	switch r {
	case Observer:
		return 0
	case Controller:
		return 1
	case Approver:
		return 2
	case Admin:
		return 3
	}
	return -1
}

// CanObserve is true for every role.
func (r Role) CanObserve() bool { return r.Level() >= 0 }

// CanControl allows submitting and cancelling turns.
func (r Role) CanControl() bool { return r.Level() >= Controller.Level() }

// CanApprove allows resolving permission requests.
func (r Role) CanApprove() bool { return r.Level() >= Approver.Level() }

// CanAdmin allows session administration (archive/delete/shutdown).
func (r Role) CanAdmin() bool { return r.Level() >= Admin.Level() }

// Attachment is one client's relationship with one session.
type Attachment struct {
	ID         string
	SessionID  string
	ClientID   string
	Role       Role
	AttachedAt time.Time
	DetachedAt *time.Time
}

// New creates an active attachment.
func New(sessionID, clientID string, role Role) (*Attachment, error) {
	if _, err := ParseRole(string(role)); err != nil {
		return nil, err
	}
	return &Attachment{
		ID:         domain.NewAttachmentID(),
		SessionID:  sessionID,
		ClientID:   clientID,
		Role:       role,
		AttachedAt: time.Now().UTC(),
	}, nil
}

// Active reports whether the attachment is currently attached.
func (a *Attachment) Active() bool { return a.DetachedAt == nil }

// Detach marks the attachment inactive. Detaching is idempotent.
func (a *Attachment) Detach() {
	if a.DetachedAt != nil {
		return
	}
	now := time.Now().UTC()
	a.DetachedAt = &now
}

// Validate checks identifiers and role.
func (a *Attachment) Validate() error {
	if err := domain.ValidID(domain.PrefixAttachment, a.ID); err != nil {
		return err
	}
	if err := domain.ValidID(domain.PrefixSession, a.SessionID); err != nil {
		return err
	}
	if a.ClientID == "" {
		return fmt.Errorf("attachment: client_id is required")
	}
	if _, err := ParseRole(string(a.Role)); err != nil {
		return err
	}
	return nil
}
