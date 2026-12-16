package application

import (
	"context"
	"github.com/sxh-io/sxh/internal/envx"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/bundledskills"
	extpkg "github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/pages"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Artifacts (docs/configuration.md, "Artifacts"): Claude Code's Artifact
// tool on sxh's own page store (internal/pages), under
// <data_dir>/pages. The daemon's HTTP server serves the pages at
// /artifact/<id>/; with artifacts.publishDir the pages are also copied
// there for a static host at artifacts.baseUrl.
//
// Offer, as Claude Code 2.1.337 gates it (docs/differences-from-cc.md):
// Claude Code offers Artifact when the feature is available (a claude.ai
// login on a surface that has it, its rollout flag and the org's
// allow_cobalt_plinth policy) and then defaults it ON (enableArtifact
// unset = on; defaultOn true). sxh's equivalent of "the feature is
// available" is "sxh can serve a page": the daemon's HTTP server is on,
// or artifacts.publishDir is set. enableArtifact false (any scope),
// disableArtifact true and CLAUDE_CODE_DISABLE_ARTIFACT turn it off.

// PagesModuleName names the artifact pages module.
const PagesModuleName = "pages"

func init() { RegisterModule(PagesModuleName, func() Module { return &PagesModule{} }) }

// Settings keys of the Artifact tool.
const (
	settingEnableArtifact  = "enableArtifact"
	settingDisableArtifact = "disableArtifact"
	settingArtifacts       = "artifacts"
)

// PagesModule owns the page store.
type PagesModule struct {
	s     *Services
	store *pages.Store

	mu       sync.Mutex
	httpBase string
	sessions map[string]*pages.Session
}

// PagesOf returns the daemon's pages module (nil when not loaded).
func PagesOf(s *Services) *PagesModule {
	for _, m := range s.moduleList() {
		if p, ok := m.(*PagesModule); ok {
			return p
		}
	}
	return nil
}

// Name implements Module.
func (m *PagesModule) Name() string { return PagesModuleName }

// Init implements Module.
func (m *PagesModule) Init(s *Services) error {
	m.s = s
	m.sessions = map[string]*pages.Session{}
	dir := filepath.Join(s.cfg.DataDir, "pages")
	if s.cfg.DataDir == "" {
		dir = filepath.Join(os.TempDir(), "sxh-pages")
	}
	m.store = &pages.Store{Dir: dir}
	s.RegisterToolProvider(m.toolProvider)
	// Claude Code's Artifact companions, offered with the tool (their
	// isEnabled is the Artifact gate).
	for _, sk := range []extpkg.Skill{bundledskills.ArtifactDesign(), bundledskills.ArtifactDiagramming()} {
		extpkg.RegisterBundledSkill(extpkg.BundledSkill{Skill: sk, Enabled: m.Offered})
	}
	return nil
}

// Available reports whether the feature is available to a session:
// sxh can serve its pages (Claude Code's availability, which shows the
// /config row), whatever its enableArtifact setting.
func (m *PagesModule) Available(ctx context.Context, sessionID string) bool {
	return m.Linker(m.settings(ctx, sessionID)) != nil
}

// Offered reports whether a session is offered the Artifact tool.
func (m *PagesModule) Offered(ctx context.Context, sessionID string) bool {
	ps := m.settings(ctx, sessionID)
	return !ps.Disabled && m.Linker(ps) != nil
}

// Recover implements Module.
func (m *PagesModule) Recover(context.Context) error { return nil }

// Close implements Module.
func (m *PagesModule) Close(context.Context) error { return nil }

// Store is the page store.
func (m *PagesModule) Store() *pages.Store { return m.store }

// Handler serves the pages (mounted at pages.RoutePrefix).
func (m *PagesModule) Handler() http.Handler { return m.store.Handler() }

// SetHTTPAddr records the address the daemon's HTTP server listens on
// (after it started): pages link there.
func (m *PagesModule) SetHTTPAddr(addr string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	m.mu.Lock()
	m.httpBase = "http://" + net.JoinHostPort(host, port)
	m.mu.Unlock()
	if m.s != nil {
		m.s.BumpPromptState() // the Artifact skill is offered from now on
	}
}

// PagesSettings is the artifacts setting of a session.
type PagesSettings struct {
	PublishDir, BaseURL string
	Disabled            bool
}

func (m *PagesModule) settings(ctx context.Context, sessionID string) PagesSettings {
	var out PagesSettings
	if v := envx.Get("CLAUDE_CODE_DISABLE_ARTIFACT"); truthyEnv(v) {
		out.Disabled = true
	}
	if sessionID == "" {
		return out
	}
	snap, err := m.s.SettingsForSession(ctx, sessionID)
	if err != nil || snap == nil {
		return out
	}
	// Claude Code 2.1.337: enableArtifact false in any scope wins (project
	// and local can only turn it off); the deprecated disableArtifact true
	// still turns it off; unset is on once the feature is available.
	if snap.AnyBool(settingEnableArtifact, false) || snap.AnyBool(settingDisableArtifact, true) {
		out.Disabled = true
	}
	if v, ok := snap.Lookup(settingArtifacts, "publishDir"); ok {
		if s, _ := v.(string); s != "" {
			out.PublishDir = expandHome(s)
		}
	}
	if v, ok := snap.Lookup(settingArtifacts, "baseUrl"); ok {
		out.BaseURL, _ = v.(string)
	}
	return out
}

// Linker returns how a session links pages ("" link function when no
// server can serve them).
func (m *PagesModule) Linker(ps PagesSettings) func(id string) string {
	m.mu.Lock()
	httpBase := m.httpBase
	m.mu.Unlock()
	switch {
	case ps.PublishDir != "" && ps.BaseURL != "":
		base := strings.TrimRight(ps.BaseURL, "/")
		return func(id string) string { return base + "/" + id + "/" }
	case ps.PublishDir != "":
		dir := ps.PublishDir
		return func(id string) string { return "file://" + filepath.ToSlash(filepath.Join(dir, id, pages.PageFile)) }
	case ps.BaseURL != "":
		return func(id string) string { return pages.URLOf(ps.BaseURL, id) }
	case httpBase != "":
		return func(id string) string { return pages.URLOf(httpBase, id) }
	}
	return nil
}

// Link is a page's link for a session's settings ("" when no server
// can serve it).
func (m *PagesModule) Link(ctx context.Context, sessionID, id string) string {
	if l := m.Linker(m.settings(ctx, sessionID)); l != nil {
		return l(id)
	}
	return ""
}

func (m *PagesModule) session(id string) *pages.Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		s = pages.NewSession()
		m.sessions[id] = s
	}
	return s
}

func (m *PagesModule) toolProvider(ws *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if t := m.SessionTool(ws, info.SessionID); t != nil {
		return []tools.Tool{t}, nil
	}
	return nil, nil
}

// SessionTool is the Artifact tool of a session (nil when it is not
// offered: no server can serve a page, or the settings turn it off).
func (m *PagesModule) SessionTool(ws *workspace.Workspace, sessionID string) *pages.Tool {
	if sessionID == "" {
		return nil
	}
	ps := m.settings(context.Background(), sessionID)
	link := m.Linker(ps)
	if ps.Disabled || link == nil {
		return nil
	}
	return &pages.Tool{
		Store: m.store, Link: link, MirrorDir: ps.PublishDir,
		Workspace: ws, SessionID: sessionID,
		CacheDir: filepath.Join(m.store.Dir, ".sessions", sessionID),
		Session:  m.session(sessionID),
	}
}
