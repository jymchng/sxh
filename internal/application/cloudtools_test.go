package application

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	extpkg "github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

func cloudSession(t *testing.T, s *Services, settingsJSON string) (string, *workspace.Workspace) {
	t.Helper()
	work := t.TempDir()
	sess, err := s.SessionCreateWith(context.Background(), CreateOptions{Name: "c", WorkspacePath: work, AllowUntrusted: true,
		Config: map[string]string{ConfigSettings: settingsJSON}})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.New(work)
	if err != nil {
		t.Fatal(err)
	}
	return sess.ID, ws
}

// PUSH-01, ART-03, DSYNC-02: each tool is offered only when its setting
// (or, for Artifact, a server) is there.
func TestCloudToolsOffered(t *testing.T) {
	s := newPermissionSettingsServices(t)
	pm, am, dm := PushOf(s), PagesOf(s), DesignOf(s)
	if pm == nil || am == nil || dm == nil {
		t.Fatal("modules not loaded")
	}
	names := func(sid string, ws *workspace.Workspace) string {
		var out []any
		info := builtin.SessionInfo{SessionID: sid, WorkspacePath: ws.Root()}
		for _, p := range []func(*workspace.Workspace, builtin.SessionInfo) ([]any, error){
			wrap(pm.toolProvider), wrap(am.toolProvider), wrap(dm.toolProvider),
		} {
			ts, err := p(ws, info)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, ts...)
		}
		return strings.Join(toStrings(out), ",")
	}
	sid, ws := cloudSession(t, s, `{}`)
	if got := names(sid, ws); got != "" {
		t.Fatalf("offered without settings (HTTP off): %s", got)
	}
	if sks := extpkg.OfferedBundledSkills(context.Background(), sid); len(sks) != 0 {
		t.Fatalf("bundled skills without the tools: %v", sks)
	}
	pub := filepath.Join(t.TempDir(), "pub")
	sid, ws = cloudSession(t, s, `{"pushNotifications": {}, "artifacts": {"publishDir": "`+pub+`"}, "designSync": {}}`)
	if got := names(sid, ws); got != "PushNotification,Artifact,DesignSync" {
		t.Fatalf("with settings: %s", got)
	}
	// The companions follow the tools' gates (ART-13, DSYNC-07).
	bundled := func(sid string) string {
		var out []string
		for _, sk := range extpkg.OfferedBundledSkills(context.Background(), sid) {
			out = append(out, sk.Name)
		}
		return strings.Join(out, ",")
	}
	if got := bundled(sid); got != "artifact-design,artifact-diagramming,design-sync" {
		t.Fatalf("bundled skills: %s", got)
	}
	sid, ws = cloudSession(t, s, `{"artifacts": {"publishDir": "`+pub+`"}, "disableArtifact": true}`)
	if got := names(sid, ws); got != "" {
		t.Fatalf("disableArtifact: %s", got)
	}
	am.SetHTTPAddr("0.0.0.0:7655")
	sid, ws = cloudSession(t, s, `{}`)
	if tl := am.SessionTool(ws, sid); tl == nil || tl.Link("x") != "http://127.0.0.1:7655/artifact/x/" {
		t.Fatal("HTTP server link")
	}
}

// PUSH-05: "Push when actions required" reaches ntfy when the user is
// away, and not when the terminal has focus.
func TestInputNeededPush(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, r.URL.Path+" "+string(b))
		mu.Unlock()
	}))
	defer srv.Close()
	s := newPermissionSettingsServices(t)
	pm := PushOf(s)
	settings := `{"inputNeededNotifEnabled": true, "pushNotifications": {"ntfy": {"url": "` + srv.URL + `", "topic": "t"}}}`
	sid, _ := cloudSession(t, s, settings)
	pm.inputNeeded(context.Background(), sid, "k1", "Claude needs your permission", func(context.Context) bool { return true })
	mu.Lock()
	got := strings.Join(bodies, "|")
	mu.Unlock()
	if got != "/t Claude needs your permission" {
		t.Fatalf("pushed %q", got)
	}
	if _, err := s.SessionAttach(context.Background(), sid, "c1", "controller", attachment.Controller); err != nil {
		t.Fatal(err)
	}
	f := true
	pm.ReportPresence(sid, "c1", &f, false)
	pm.inputNeeded(context.Background(), sid, "k2", "Claude needs your input", func(context.Context) bool { return true })
	mu.Lock()
	n := len(bodies)
	mu.Unlock()
	if n != 1 {
		t.Fatal("pushed while the terminal had focus")
	}
}

func wrap[T any](f func(*workspace.Workspace, builtin.SessionInfo) ([]T, error)) func(*workspace.Workspace, builtin.SessionInfo) ([]any, error) {
	return func(ws *workspace.Workspace, info builtin.SessionInfo) ([]any, error) {
		ts, err := f(ws, info)
		out := make([]any, len(ts))
		for i, t := range ts {
			out[i] = t
		}
		return out, err
	}
}

func toStrings(ts []any) []string {
	var out []string
	for _, t := range ts {
		if d, ok := t.(interface{ Definition() tools.Definition }); ok {
			out = append(out, d.Definition().Name)
		}
	}
	return out
}
