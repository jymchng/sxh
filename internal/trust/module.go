package trust

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/sxhhome"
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
	app      *application.Services
	required bool
}

// Name implements application.Module.
func (m *Module) Name() string { return ModuleName }

// Init implements application.Module. With workspace.require_trust (the
// default), session.create on a workspace no trust decision covers fails
// with CodeUntrustedWorkspace, unless the client says it cannot ask
// (application.CreateOptions.AllowUntrusted).
func (m *Module) Init(s *application.Services) error {
	m.svc, m.app = New(s.DB()), s
	if l := sxhhome.For(s.Config().DataDir); l.Valid() {
		m.svc.SetGlobalFile(l.GlobalFile())
	}
	m.required = s.Config().Workspace.RequireTrust
	if m.required {
		s.RegisterSessionCreateCheck(m.checkCreate)
	}
	if p := s.Perms(); p != nil {
		// git status, diff and log ask when the repository's top folder
		// is not trusted (Claude Code 2.1.349); without
		// workspace.require_trust every folder counts as trusted.
		p.SetTrustedDir(func(ctx context.Context, dir string) bool {
			if !m.required {
				return true
			}
			ok, err := m.svc.Trusted(ctx, dir)
			return err == nil && ok
		})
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

// TrustedHow reports whether path is trusted and whether only through
// the decision of a folder above it (Status.Inherited): then its own
// permission rules and additional directories wait for an explicit
// decision (Claude Code 2.1.341).
func (m *Module) TrustedHow(ctx context.Context, path string) (trusted, inherited bool, err error) {
	st, err := m.svc.Get(ctx, path)
	if err != nil {
		return false, false, err
	}
	return st.Trusted, st.Trusted && st.Inherited(), nil
}

// TrustFolder records path as trusted (by names who decided), and the
// settings follow at once, as workspace.trust.set does.
func (m *Module) TrustFolder(ctx context.Context, path, by string) error {
	if _, err := m.svc.Set(ctx, path, true, by); err != nil {
		return err
	}
	m.app.WorkspaceTrustChanged()
	return nil
}

func (m *Module) checkCreate(ctx context.Context, opts application.CreateOptions) error {
	if opts.Lineage.ParentSessionID != "" {
		// A subagent or a fork of a session that exists: the decision
		// was made (or waived) when its parent was created.
		return nil
	}
	st, err := m.svc.Get(ctx, gatedPath(opts))
	if errors.Is(err, ErrBadPath) {
		return nil // the session layer reports the bad path itself
	}
	if err != nil {
		return err
	}
	if !st.Trusted && !st.Decided && opts.AllowUntrusted {
		// A client that cannot ask (non-interactive, Claude Code's -p):
		// the session is created and the workspace stays untrusted, so
		// project-scope configuration is not loaded. A recorded "not
		// trusted" decision is still a refusal.
		return nil
	}
	if !st.Trusted {
		return application.NewCodedError(CodeUntrustedWorkspace, "untrusted_workspace", map[string]any{"path": st.Path})
	}
	return nil
}

// gatedPath is the directory whose trust decides a new session: its
// workspace, or for a session in a new git worktree (-w,
// session.create_worktree) the folder of the repository the worktree
// stands for, which is the one the user was asked about.
func gatedPath(opts application.CreateOptions) string {
	wt, repo := opts.Metadata[application.MetaWorktreePath], opts.Metadata[application.MetaWorktreeRepo]
	if wt == "" || repo == "" {
		return opts.WorkspacePath
	}
	// The session's workspace is the worktree or a folder inside it.
	rel, err := filepath.Rel(wt, opts.WorkspacePath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return opts.WorkspacePath
	}
	return filepath.Join(repo, rel)
}
