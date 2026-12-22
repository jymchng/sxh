package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/trust"
)

// FeatureWorkspaceTrust is the capability string of workspace trust
// (docs/protocol/permissions.md).
const FeatureWorkspaceTrust = "workspace_trust"

// FeatureSessionCreateUntrusted: session.create takes untrusted: "allow"
// from a client that cannot ask its user (TOOL-83).
const FeatureSessionCreateUntrusted = "session_create_untrusted"

func init() {
	RegisterRoutes("trust", trustRoutes)
	RegisterFeatures(FeatureWorkspaceTrust, FeatureSessionCreateUntrusted, FeatureTrustDisclosures, FeatureRepositoryTrust, FeatureInheritedTrustRules, FeatureTrustAdds, FeatureExternalImports)
}

// FeatureExternalImports: workspace.imports.get and workspace.imports.set
// (Claude Code 2.1.354's "Allow external CLAUDE.md file imports?"). Until
// the user allows them, files outside the workspace that its instruction
// files import are not loaded.
const FeatureExternalImports = "external_imports"

// FeatureTrustAdds: workspace.trust.get disclosures.adds lists what else
// the folder brings once trusted (skills, agents, plugins, MCP servers,
// the memory folder), Claude Code 2.1.351's "⚠ This folder adds skills
// or plugins…" line.
const FeatureTrustAdds = "trust_adds"

// FeatureInheritedTrustRules: in a folder trusted only through the
// decision of a folder above it (workspace.trust.get inherited: true),
// the project and local settings load without permissions.allow and
// permissions.additionalDirectories until the folder itself is trusted
// (Claude Code 2.1.341); clients ask about them (disclosures).
const FeatureInheritedTrustRules = "inherited_trust_rules"

// FeatureTrustDisclosures: workspace.trust.get reports repo_root and
// disclosures (Claude Code's directory trust prompt of /cd and /add-dir).
const FeatureTrustDisclosures = "trust_disclosures"

// FeatureRepositoryTrust: trust is recorded for a git repository's root
// and covers its folders and linked worktrees (Claude Code 2.1.341);
// workspace.trust.get reports repo_root as the repository (main
// worktree), repo_trusted, repo_holds_home and repo_higher_up, and
// workspace.trust.set accepts the root of a repository that holds the
// home folder.
const FeatureRepositoryTrust = "repository_trust"

// allowUntrusted reads the untrusted parameter of session.create and
// session.create_worktree. "allow" waives the trust question for a
// workspace nobody decided about; it counts only on an admin connection,
// the role that may trust the folder (workspace.trust.set), so it gives no
// client more than it already has. Elsewhere it is ignored and the create
// fails with -32006 as usual.
func allowUntrusted(ctx context.Context, v string) (bool, *jsonrpc.Error) {
	switch v {
	case "":
		return false, nil
	case "allow":
		return transportRole(connFrom(ctx)).CanAdmin(), nil
	}
	return false, jsonrpc.InvalidParams(`untrusted must be "allow" when given`)
}

func trustModule(s *Server) (*trust.Module, *jsonrpc.Error) {
	m, ok := s.app.Module(trust.ModuleName).(*trust.Module)
	if !ok || m == nil {
		return nil, jsonrpc.Unavailable("workspace trust is not enabled in this daemon")
	}
	return m, nil
}

func trustErr(err error) *jsonrpc.Error {
	if errors.Is(err, trust.ErrBadPath) || errors.Is(err, trust.ErrHomeFolder) {
		return jsonrpc.InvalidParams(err.Error())
	}
	return appErr(err)
}

func trustDTO(st trust.Status, required bool) *dto.Trust {
	out := &dto.Trust{
		Path: st.Path, Trusted: st.Trusted, Decided: st.Decided, DecidedPath: st.DecidedPath,
		DecidedBy: st.DecidedBy, Inherited: st.Inherited(), Required: required, Home: st.Home, Loads: []dto.TrustEntry{},
	}
	if st.Decided && !st.DecidedAt.IsZero() {
		t := st.DecidedAt
		out.DecidedAt = &t
	}
	for _, e := range trust.Listing(st.Path) {
		out.Loads = append(out.Loads, dto.TrustEntry{Kind: e.Kind, Path: e.Path, Detail: e.Detail})
	}
	if st.Repo != "" && st.Repo != st.Path {
		out.RepoRoot = st.Repo
	}
	out.RepoTrusted, out.RepoHoldsHome = st.RepoTrusted, st.RepoHoldsHome
	out.RepoHigherUp = trust.HigherUp(st.Path)
	d := trust.Disclose(st.Path)
	out.Disclosures = &d
	return out
}

func trustRoutes(s *Server) []RouteSpec {
	imports := func(ctx context.Context, m *trust.Module, path string) *dto.ExternalImports {
		out := &dto.ExternalImports{Path: path, Files: s.app.ExternalImports(ctx, path)}
		out.Approved, out.Asked = m.Service().ExternalImports(path)
		if out.Files == nil {
			out.Files = []string{}
		}
		return out
	}
	return []RouteSpec{
		{Method: methods.WorkspaceImportsGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Path string `json:"path"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := trustModule(s)
			if rerr != nil {
				return nil, rerr
			}
			path, err := trust.Canonical(p.Path)
			if err != nil {
				return nil, trustErr(err)
			}
			return imports(ctx, m, path), nil
		}},
		// The answer lets a project's file bring files of the machine
		// into the prompt: like trust, a decision of the machine's owner.
		{Method: methods.WorkspaceImportsSet, Transport: attachment.Admin, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Path     string `json:"path"`
				Approved *bool  `json:"approved"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Approved == nil {
				return nil, jsonrpc.InvalidParams("approved is required")
			}
			m, rerr := trustModule(s)
			if rerr != nil {
				return nil, rerr
			}
			path, err := trust.Canonical(p.Path)
			if err == nil {
				err = m.Service().SetExternalImports(path, *p.Approved)
			}
			if err != nil {
				return nil, trustErr(err)
			}
			return imports(ctx, m, path), nil
		}},
		{Method: methods.WorkspaceTrustGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Path string `json:"path"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := trustModule(s)
			if rerr != nil {
				return nil, rerr
			}
			st, err := m.Service().Get(ctx, p.Path)
			if err != nil {
				return nil, trustErr(err)
			}
			return trustDTO(st, m.Required()), nil
		}},
		// Trusting a folder lets project configuration run code: it is a
		// decision of the machine's owner, so it needs an admin
		// connection (local connections are admin without auth tokens).
		{Method: methods.WorkspaceTrustSet, Transport: attachment.Admin, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Path    string `json:"path"`
				Trusted *bool  `json:"trusted"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Trusted == nil {
				return nil, jsonrpc.InvalidParams("trusted is required")
			}
			m, rerr := trustModule(s)
			if rerr != nil {
				return nil, rerr
			}
			by := clientOf(ctx)
			st, err := m.Service().Set(ctx, p.Path, *p.Trusted, by)
			if err != nil {
				return nil, trustErr(err)
			}
			// The settings follow the decision at once.
			s.app.WorkspaceTrustChanged()
			return trustDTO(st, m.Required()), nil
		}},
	}
}
