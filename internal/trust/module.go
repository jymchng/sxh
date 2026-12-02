package trust

import (
	"context"
	"errors"

	"github.com/sxh-io/sxh/internal/application"
)

// ModuleName is the application module name of workspace trust. Other
// modules ask it whether a workspace is trusted without importing this
// package:
//
//	if t, ok := app.Module("trust").(interface {
//		Trusted(ctx context.Context, path string) (bool, error)
//	}); ok { ... }
const ModuleName = "trust"

// CodeUntrustedWorkspace is the protocol error of session.create on an
// untrusted workspace when workspace.require_trust is on. Its message is
// "untrusted_workspace" and its data {path}.
const CodeUntrustedWorkspace = -32006

func init() {
	application.RegisterModule(ModuleName, func() application.Module { return &Module{} })
}

// Module is the workspace trust application module.
type Module struct {
	svc      *Service
	required bool
}

// Name implements application.Module.
func (m *Module) Name() string { return ModuleName }

// Init implements application.Module. With workspace.require_trust,
// session.create on a workspace no trust decision covers fails with
// CodeUntrustedWorkspace.
func (m *Module) Init(s *application.Services) error {
	m.svc = New(s.DB())
	m.required = s.Config().Workspace.RequireTrust
	if m.required {
		s.RegisterSessionCreateCheck(m.checkCreate)
	}
	return nil
}

// Recover implements application.Module.
func (m *Module) Recover(context.Context) error { return nil }

// Close implements application.Module.
func (m *Module) Close(context.Context) error { return nil }

// Service returns the trust service.
func (m *Module) Service() *Service { return m.svc }

// Required reports whether the daemon refuses sessions in untrusted
// workspaces (workspace.require_trust).
func (m *Module) Required() bool { return m.required }

// Trusted reports whether a trust decision covering path trusts it.
func (m *Module) Trusted(ctx context.Context, path string) (bool, error) {
	return m.svc.Trusted(ctx, path)
}

func (m *Module) checkCreate(ctx context.Context, opts application.CreateOptions) error {
	st, err := m.svc.Get(ctx, opts.WorkspacePath)
	if errors.Is(err, ErrBadPath) {
		return nil // the session layer reports the bad path itself
	}
	if err != nil {
		return err
	}
	if !st.Trusted {
		return application.NewCodedError(CodeUntrustedWorkspace, "untrusted_workspace", map[string]any{"path": st.Path})
	}
	return nil
}
