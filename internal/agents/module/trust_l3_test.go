package module_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// fakeTrust stands in for the runtime "trust" module (permissions
// workstream) when this binary links none.
type fakeTrust struct{}

var (
	trustedMu    sync.Mutex
	trustedPaths = map[string]bool{}
	fakeLinked   bool
)

func (fakeTrust) Name() string                     { return "trust" }
func (fakeTrust) Init(*application.Services) error { return nil }
func (fakeTrust) Recover(context.Context) error    { return nil }
func (fakeTrust) Close(context.Context) error      { return nil }
func (fakeTrust) Trusted(_ context.Context, path string) (bool, error) {
	trustedMu.Lock()
	defer trustedMu.Unlock()
	return trustedPaths[path], nil
}

func init() {
	if !slices.Contains(application.RegisteredModules(), "trust") {
		application.RegisterModule("trust", func() application.Module { return fakeTrust{} })
		fakeLinked = true
	}
}

// With a trust module loaded, it alone decides whether project agent
// definitions are read; the config fallback is ignored.
func TestTrustModuleDecidesProjectDefinitions(t *testing.T) {
	if !fakeLinked {
		t.Skip("a real trust module is linked; its own tests cover trust decisions")
	}
	userDir := t.TempDir()
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Agents.UserDir = userDir
		c.Agents.TrustProjectDefinitions = true // must not matter
	}})
	ctx := context.Background()
	c := d.Client(t, client.Options{ClientID: "owner"})
	list := func(ws string) *client.AgentDefinitions {
		t.Helper()
		dir := filepath.Join(ws, ".claude", "agents")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		def := "---\nname: proj\ndescription: Project agent.\n---\nbody\n"
		if err := os.WriteFile(filepath.Join(dir, "proj.md"), []byte(def), 0o644); err != nil {
			t.Fatal(err)
		}
		created, err := c.SessionCreate(ctx, "s", ws, "")
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.AgentDefinitions(ctx, created["id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	trusted, untrusted := filepath.Join(d.Dir, "trusted"), filepath.Join(d.Dir, "untrusted")
	trustedMu.Lock()
	trustedPaths[trusted] = true
	trustedMu.Unlock()

	if got := list(trusted); !got.WorkspaceTrusted || got.ProjectSkipped || !hasDef(got, "proj") {
		t.Fatalf("trusted workspace: %+v", got)
	}
	if got := list(untrusted); got.WorkspaceTrusted || !got.ProjectSkipped || hasDef(got, "proj") {
		t.Fatalf("untrusted workspace: %+v", got)
	}
}

func hasDef(l *client.AgentDefinitions, name string) bool {
	for _, d := range l.Definitions {
		if d.Name == name {
			return true
		}
	}
	return false
}
